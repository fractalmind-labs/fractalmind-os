package isolatedrepair

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func reviewTask(sha, patch string, items ...ReviewItem) ReviewTask {
	return ReviewTask{Kind: ReviewKind, Repository: "acme/web", BaseSHA: sha, Version: 1, PatchSHA256: sum([]byte(patch)), Patch: patch, Rule: Rule{"go-format-review", 1}, Items: items}
}

var fullReview = []ReviewItem{{"applies", CheckApplies, nil}, {"scope", CheckScope, []string{"app"}}, {"format", CheckGoFormat, []string{"app/a.go", "app/b.go"}}}

func results(r Review) string {
	out := []string{r.Status}
	for _, i := range r.Items {
		out = append(out, i.ID+"="+i.Result)
	}
	return strings.Join(out, " ")
}

func madePatch(t *testing.T, dir, sha string, paths ...string) string {
	t.Helper()
	r, err := Repair(context.Background(), policy(dir, t.TempDir()), task(sha, paths...), allowed)
	if err != nil || r.Status != Patched {
		t.Fatalf("%+v %v", r, err)
	}
	return r.Patch.Text
}

// diffOf makes a patch in the clone, as any maker could, and undoes it there.
func diffOf(t *testing.T, dir, sha string, change func(work string)) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "w")
	gitIn(t, dir, "worktree", "add", "-q", "--detach", work, sha)
	defer gitIn(t, dir, "worktree", "remove", "--force", work)
	change(work)
	gitIn(t, work, "add", "-A")
	cmd := exec.Command("git", "diff", "--cached", "--no-renames", sha)
	cmd.Dir = work
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestReviewWorksOutEachItemFromItsOwnClone(t *testing.T) {
	maker, sha, _ := clone(t)
	own := filepath.Join(t.TempDir(), "own")
	gitIn(t, maker, "clone", "-q", "--no-hardlinks", maker, own)
	copies := t.TempDir()
	check := func(patch string, items ...ReviewItem) Review {
		t.Helper()
		r, err := ReviewPatch(context.Background(), Policy{Source: own, Copies: copies, MaxCalls: 20}, reviewTask(sha, patch, items...), allowed)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	before := snapshot(t, own)
	good := madePatch(t, maker, sha, "app/a.go")
	r := check(good, fullReview...)
	if results(r) != "passed applies=passed scope=passed format=passed" || len(r.Changed) != 1 || r.Changed[0] != "app/a.go" || !commitName.MatchString(r.Tree) || r.Used != 5 || r.Task.Patch != "" || r.Task.PatchSHA256 != sum([]byte(good)) || r.Environment.Git == "" || r.Environment.Go == "" {
		t.Fatalf("%+v", r)
	}
	if again := check(good, fullReview...); again.Tree != r.Tree {
		t.Fatal("the same patch on the same commit gave another tree")
	}

	// The maker formatted one file; the item asks for all of them.
	r = check(good, ReviewItem{"all", CheckGoFormat, []string{"app/a.go", "secret"}})
	if results(r) != "failed all=failed" || strings.Join(r.Items[0].Files, ",") != "secret/c.go" {
		t.Fatalf("%+v", r)
	}
	// Changing a file outside the allowed paths fails, whatever the maker said.
	r = check(madePatch(t, maker, sha, "app/a.go", "secret"), fullReview...)
	if results(r) != "failed applies=passed scope=failed format=passed" || r.Items[1].Files[0] != "secret/c.go" {
		t.Fatalf("%+v", r)
	}
	link := diffOf(t, maker, sha, func(work string) {
		if err := os.Symlink("/etc/passwd", filepath.Join(work, "app/p.go")); err != nil {
			t.Fatal(err)
		}
	})
	if r = check(link, fullReview...); results(r) != "failed applies=passed scope=failed format=failed" {
		t.Fatalf("a link counted as a plain file: %+v", r)
	}
	removed := diffOf(t, maker, sha, func(work string) { _ = os.Remove(filepath.Join(work, "app/a.go")) })
	if r = check(removed, fullReview...); results(r) != "passed applies=passed scope=passed format=passed" {
		t.Fatalf("%+v", r)
	}
	// Checks that cannot be done are never a pass.
	if r = check(good, append(fullReview, ReviewItem{"tests", "go-test", nil})...); results(r) != "incomplete applies=passed scope=passed format=passed tests=not_run" {
		t.Fatalf("%+v", r)
	}
	if r = check(good, ReviewItem{"docs", CheckGoFormat, []string{"docs"}}); results(r) != "incomplete docs=not_run" {
		t.Fatalf("no files counted as formatted: %+v", r)
	}
	for _, broken := range []string{strings.Replace(good, "-var A", "-var B", 1), "not a patch", strings.ReplaceAll(good, "app/a.go", "app/gone.go")} {
		if r = check(broken, fullReview...); results(r) != "failed applies=failed scope=not_run format=not_run" || r.Tree != "" {
			t.Fatalf("%q %+v", broken, r)
		}
	}
	if snapshot(t, own) != before {
		t.Error("the reviewer's clone changed")
	}
	if left, _ := os.ReadDir(copies); len(left) != 0 {
		t.Error("scratch was left behind", left)
	}
}

func TestReviewStopsWithoutAVerdict(t *testing.T) {
	dir, sha, copies := clone(t)
	patch := madePatch(t, dir, sha, "app/a.go")
	run := func(t ReviewTask, calls uint64, check func(context.Context) error) Review {
		r, err := ReviewPatch(context.Background(), Policy{Source: dir, Copies: copies, MaxCalls: calls}, t, check)
		if err != nil {
			panic(err)
		}
		return r
	}
	n := 0
	late := func(context.Context) error {
		if n++; n == 6 {
			return errStopped // after the last item, before delivery
		}
		return nil
	}
	for reason, r := range map[string]Review{
		"budget_exhausted":    run(reviewTask(sha, patch, fullReview...), 4, allowed),
		"stopped":             run(reviewTask(sha, patch, fullReview...), 20, late),
		"base_commit_missing": run(reviewTask(strings.Repeat("b", 40), patch, fullReview...), 20, allowed),
	} {
		if r.Status != Blocked || r.Reason != reason || len(r.Items) != 0 || r.Tree != "" {
			t.Errorf("%s: %+v", reason, r)
		}
	}
	if left, _ := os.ReadDir(copies); len(left) != 0 {
		t.Error("scratch was left behind", left)
	}
	if _, err := ReviewPatch(context.Background(), Policy{Source: dir, Copies: filepath.Join(dir, "in"), MaxCalls: 20}, reviewTask(sha, patch, fullReview...), allowed); err == nil {
		t.Error("scratch inside the clone accepted")
	}
}

func TestReviewTaskIsStrict(t *testing.T) {
	sha, patch := strings.Repeat("a", 40), "diff"
	good := reviewTask(sha, patch, fullReview...)
	raw, _ := json.Marshal(good)
	parsed, err := ParseReviewTask(string(raw))
	if err != nil || strings.Join(parsed.Boundary(), " ") != "github.com/acme/web@"+sha+"/app github.com/acme/web@"+sha+"/app/a.go github.com/acme/web@"+sha+"/app/b.go" {
		t.Fatal(parsed.Boundary(), err)
	}
	for name, change := range map[string]func(*ReviewTask){
		"another patch": func(t *ReviewTask) { t.Patch += " " },
		"no patch":      func(t *ReviewTask) { t.Patch, t.PatchSHA256 = "", sum(nil) },
		"long patch": func(t *ReviewTask) {
			t.Patch = strings.Repeat("x", maxReviewPatch+1)
			t.PatchSHA256 = sum([]byte(t.Patch))
		},
		"no items":         func(t *ReviewTask) { t.Items = nil },
		"no paths":         func(t *ReviewTask) { t.Items = []ReviewItem{{"applies", CheckApplies, nil}} },
		"scope of nothing": func(t *ReviewTask) { t.Items = []ReviewItem{{"scope", CheckScope, nil}, fullReview[2]} },
		"same item twice":  func(t *ReviewTask) { t.Items = []ReviewItem{fullReview[1], fullReview[1]} },
		"outside":          func(t *ReviewTask) { t.Items = []ReviewItem{{"scope", CheckScope, []string{"../x"}}} },
		"short commit":     func(t *ReviewTask) { t.BaseSHA = "abc" },
		"no version":       func(t *ReviewTask) { t.Version = 0 },
		"no rule":          func(t *ReviewTask) { t.Rule = Rule{} },
	} {
		bad := good
		change(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := ParseReviewTask(string(raw)); err == nil {
			t.Error(name, "accepted")
		}
	}
	if _, err := ParseReviewTask(strings.Replace(string(raw), `"version":1`, `"verdict":"passed","version":1`, 1)); err == nil {
		t.Error("the maker's own verdict was accepted as input")
	}
}
