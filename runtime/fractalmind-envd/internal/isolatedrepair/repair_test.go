package isolatedrepair

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	ugly = "package x\n\nvar A   =  1\n"
	good = "package x\n\nvar B = 2\n"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// snapshot covers every byte of the clone, .git included.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(h, p, info.Mode(), info.ModTime().UnixNano())
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			h.Write(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// A clone with one badly formatted file in scope, one outside it, and work of
// the user's own that is not committed.
func clone(t *testing.T) (dir, sha, copies string) {
	dir, copies = t.TempDir(), t.TempDir()
	gitIn(t, dir, "init", "-q")
	put(t, dir, "app/a.go", ugly)
	put(t, dir, "app/b.go", good)
	put(t, dir, "app/notes.txt", "x   y")
	put(t, dir, "secret/c.go", ugly)
	if err := os.Symlink("../secret/c.go", filepath.Join(dir, "app/link.go")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "base")
	sha = gitIn(t, dir, "rev-parse", "HEAD")
	put(t, dir, "app/a.go", "package x // the user is editing this\n")
	put(t, dir, "app/new.go", ugly)
	return
}

func task(sha string, paths ...string) Task {
	return Task{Kind: TaskKind, Type: GoFormat, Repository: "acme/web", BaseSHA: sha, Paths: paths}
}
func allowed(context.Context) error { return nil }

const copyID = "local-0123456789abcdef"

func policy(dir, copies string) Policy {
	return Policy{Source: dir, Copies: copies, Copy: copyID, MaxCalls: 20}
}

func TestPatchComesFromTheCommitAndLeavesTheCloneAlone(t *testing.T) {
	dir, sha, copies := clone(t)
	// The clone's own configuration must not run anything.
	trap := filepath.Join(t.TempDir(), "ran")
	gitIn(t, dir, "config", "core.fsmonitor", "touch "+trap)
	gitIn(t, dir, "config", "diff.external", "touch "+trap)
	gitIn(t, dir, "config", "filter.x.smudge", "touch "+trap)
	put(t, dir, ".git/info/attributes", "*.go filter=x diff=x\n")
	before := snapshot(t, dir)
	r, err := Repair(context.Background(), policy(dir, copies), task(sha, "app"), allowed)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != Patched || len(r.Files) != 1 || r.Files[0].Path != "app/a.go" || r.Files[0].Before != sum([]byte(ugly)) || r.Pushed || r.Merged || r.Used != 4 {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.Patch.Text, "-var A   =  1\n+var A = 1\n") || !strings.Contains(r.Patch.Text, "--- a/app/a.go\n+++ b/app/a.go\n") || strings.Contains(r.Patch.Text, "secret") || sum([]byte(r.Patch.Text)) != r.Patch.SHA256 {
		t.Fatal(r.Patch.Text)
	}
	want := map[string]string{"go-format": Passed, "applies-to-base": Passed, "tests": NotRun}
	for _, c := range r.Checks {
		if want[c.Name] != c.Result {
			t.Errorf("%+v", c)
		}
		delete(want, c.Name)
	}
	if len(want) != 0 || len(r.Gaps) != 3 {
		t.Errorf("%v %v", want, r.Gaps)
	}
	if snapshot(t, dir) != before {
		t.Error("the clone changed")
	}
	if _, err := os.Stat(trap); err == nil {
		t.Error("the clone's configuration ran a command")
	}
	// A person can apply it to the commit it names.
	patch, err := ReadPatch(copies, r)
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	gitIn(t, other, "init", "-q")
	put(t, other, "app/a.go", ugly)
	put(t, other, "p", string(patch))
	gitIn(t, other, "apply", "p")
	if data, _ := os.ReadFile(filepath.Join(other, "app/a.go")); string(data) != "package x\n\nvar A = 1\n" {
		t.Errorf("%s", data)
	}
}

func TestSameRunIsNotRepeated(t *testing.T) {
	dir, sha, copies := clone(t)
	first, err := Repair(context.Background(), policy(dir, copies), task(sha, "app"), allowed)
	if err != nil {
		t.Fatal(err)
	}
	denied := func(context.Context) error { return errors.New("asked again") }
	again, err := Repair(context.Background(), policy(dir, copies), task(sha, "app"), denied)
	if err != nil || again.Patch.SHA256 != first.Patch.SHA256 || !again.StartedAt.Equal(first.StartedAt) {
		t.Fatalf("%+v %v", again, err)
	}
	if _, err := Repair(context.Background(), policy(dir, copies), task(sha, "secret"), allowed); !errors.Is(err, ErrBoundary) {
		t.Fatal("another task took over the run's copy", err)
	}
	// After a crash nothing says what happened, so nothing is repeated or deleted.
	crashed := Policy{Source: dir, Copies: copies, Copy: "local-ffffffffffffffff", MaxCalls: 20}
	put(t, copies, crashed.Copy+"/a/app/a.go", ugly)
	r, err := Repair(context.Background(), crashed, task(sha, "app"), allowed)
	if err != nil || r.Status != Blocked || r.Reason != "unfinished_copy" || r.Patch != nil {
		t.Fatalf("%+v %v", r, err)
	}
	if Clean(copies, crashed.Copy, "") == nil {
		t.Fatal("an unfinished copy was deleted")
	}
}

func TestStopsWithoutDeliveringAPatch(t *testing.T) {
	for name, want := range map[string]string{"budget": "budget_exhausted", "revoked at the start": "stopped", "revoked before delivery": "stopped", "missing commit": "base_commit_missing", "no go files": "no_supported_files"} {
		t.Run(name, func(t *testing.T) {
			dir, sha, copies := clone(t)
			p, paths, calls := policy(dir, copies), "app", 0
			check := func(context.Context) error {
				calls++
				if name == "revoked at the start" || name == "revoked before delivery" && calls == 5 {
					return errors.New("revoked")
				}
				return nil
			}
			switch name {
			case "budget":
				p.MaxCalls = 2
			case "missing commit":
				sha = strings.Repeat("ab", 20)
			case "no go files":
				paths = "app/notes.txt"
			}
			r, err := Repair(context.Background(), p, task(sha, paths), check)
			if err != nil || r.Status != Blocked || r.Reason != want || r.Patch != nil || len(r.Files) != 0 || r.Used > p.MaxCalls {
				t.Fatalf("%+v %v", r, err)
			}
			if r.Copy != "" {
				if kept, err := Load(copies, r.Copy); err != nil || kept.Reason != want {
					t.Fatalf("%+v %v", kept, err)
				}
				if err := Clean(copies, r.Copy, ""); err != nil {
					t.Fatal(err)
				}
			}
			if left, _ := os.ReadDir(copies); len(left) != 0 {
				t.Error("copies left behind", left)
			}
		})
	}
}

func TestUnsupportedRepairIsAdviceOnly(t *testing.T) {
	dir, sha, copies := clone(t)
	x := task(sha, "app")
	x.Type = "fix-tests"
	r, err := Repair(context.Background(), policy(dir, copies), x, allowed)
	if err != nil || r.Status != AdviceOnly || r.Patch != nil || r.Copy != "" || r.Used != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if left, _ := os.ReadDir(copies); len(left) != 0 {
		t.Error("something was written")
	}
}

func TestNothingToChangeAndUnparsableFiles(t *testing.T) {
	dir, _, copies := clone(t)
	put(t, dir, "ok/a.go", good)
	put(t, dir, "bad/a.go", "package {")
	put(t, dir, "bad/b.go", ugly)
	gitIn(t, dir, "add", "ok", "bad")
	gitIn(t, dir, "commit", "-qm", "more")
	sha := gitIn(t, dir, "rev-parse", "HEAD")
	r, err := Repair(context.Background(), policy(dir, copies), task(sha, "ok/a.go"), allowed)
	if err != nil || r.Status != NoChange || r.Patch != nil || r.Checks[0].Result != Passed {
		t.Fatalf("%+v %v", r, err)
	}
	p := policy(dir, copies)
	p.Copy = "local-1111111111111111"
	r, err = Repair(context.Background(), p, task(sha, "bad"), allowed)
	if err != nil || r.Status != Patched || len(r.Files) != 1 || r.Checks[0].Name != "go-format" || r.Checks[0].Result != Failed {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestCleanKeepsWhatItDidNotMake(t *testing.T) {
	dir, sha, copies := clone(t)
	r, err := Repair(context.Background(), policy(dir, copies), task(sha, "app"), allowed)
	if err != nil {
		t.Fatal(err)
	}
	if Clean(copies, copyID, "") == nil {
		t.Fatal("deleted without the patch hash")
	}
	put(t, copies, copyID+"/b/app/mine.go", good)
	if Clean(copies, copyID, r.Patch.SHA256) == nil {
		t.Fatal("deleted a file it did not make")
	}
	if err := os.Remove(filepath.Join(copies, copyID, "b/app/mine.go")); err != nil {
		t.Fatal(err)
	}
	put(t, copies, copyID+"/b/app/a.go", "edited by hand\n")
	if Clean(copies, copyID, r.Patch.SHA256) == nil {
		t.Fatal("deleted an edited file")
	}
	put(t, copies, copyID+"/b/app/a.go", "package x\n\nvar A = 1\n")
	if err := Clean(copies, copyID, r.Patch.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(copies, copyID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, name := range []string{"", "..", "../x", "app", copyID + "/.."} {
		if Clean(copies, name, "") == nil {
			t.Errorf("%q accepted", name)
		}
	}
}

func TestRefusesPathsOutsideTheApproval(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, p := range []string{"", ".", "..", "../x", "/etc", "a/../b", "a//b", ".git", "a/.GIT/config", "-rf", "a/-x", "a\\b", "c:x", "a.", "a\nb", strings.Repeat("a", 600)} {
		if task(sha, p).Validate() == nil {
			t.Errorf("%q accepted", p)
		}
	}
	for _, x := range []Task{task(sha), task(sha, "a", "a"), task("main", "a"), {Kind: TaskKind, Type: GoFormat, Repository: "acme/..", BaseSHA: sha, Paths: []string{"a"}}} {
		if x.Validate() == nil {
			t.Errorf("%+v accepted", x)
		}
	}
	if _, err := ParseTask(`{"kind":"repair_patch","type":"go-format","repository":"a/b","base_sha":"` + sha + `","paths":["x"],"push":true}`); err == nil {
		t.Error("unknown field accepted")
	}
	if got := task(sha, "x/y").Boundary(); got[0] != "github.com/acme/web@"+sha+"/x/y" {
		t.Error(got)
	}
	// Copies inside the clone would become the user's uncommitted files.
	dir, commit, _ := clone(t)
	inside := policy(dir, filepath.Join(dir, "copies"))
	if _, err := Repair(context.Background(), inside, task(commit, "app"), allowed); err == nil {
		t.Error("copies inside the clone accepted")
	}
}
