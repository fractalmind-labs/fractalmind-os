package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/isolatedrepair"
)

func TestRepairCommandMakesShowsAndDeletesOneCopy(t *testing.T) {
	clone, copies := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = clone
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(clone, "a.go"), []byte("package  x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "a.go")
	git("commit", "-qm", "x")
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runRepair(context.Background(), args, &out)
		return out.String(), err
	}
	out, err := run("make", "-repo", "acme/web", "-clone", clone, "-copies", copies, "-base", git("rev-parse", "HEAD"), "-paths", "a.go")
	var r isolatedrepair.Report
	if err != nil || json.Unmarshal([]byte(out), &r) != nil || r.Status != isolatedrepair.Patched {
		t.Fatal(out, err)
	}
	if out, err = run("show", "-copies", copies, "-copy", r.Copy, "-patch"); err != nil || out != r.Patch.Text {
		t.Fatal(out, err)
	}
	// A second person checks the same patch in a clone of their own.
	own, dir := filepath.Join(t.TempDir(), "own"), t.TempDir()
	git("clone", "-q", clone, own)
	task := `{"kind":"repair_review","repository":"acme/web","base_sha":"` + git("rev-parse", "HEAD") + `","version":1,"patch_sha256":"` + r.Patch.SHA256 + `","rule":{"name":"go-format-review","version":1},"items":[{"id":"format","check":"go-format","paths":["a.go"]}]}`
	for name, text := range map[string]string{"task.json": task, "p.patch": r.Patch.Text, "other.patch": r.Patch.Text + "\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var review isolatedrepair.Review
	if out, err = run("review", "-task", filepath.Join(dir, "task.json"), "-patch", filepath.Join(dir, "p.patch"), "-clone", own, "-copies", copies); err != nil || json.Unmarshal([]byte(out), &review) != nil || review.Status != isolatedrepair.Passed {
		t.Fatal(out, err)
	}
	if _, err = run("review", "-task", filepath.Join(dir, "task.json"), "-patch", filepath.Join(dir, "other.patch"), "-clone", own, "-copies", copies); err == nil {
		t.Fatal("checked another patch than the one named")
	}
	if _, err = run("clean", "-copies", copies, "-copy", r.Copy); err == nil {
		t.Fatal("deleted without the patch hash")
	}
	if _, err = run("clean", "-copies", copies, "-copy", r.Copy, "-patch-hash", r.Patch.SHA256); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{}, {"push"}, {"make", "-copies", "x"}, {"show", "-copies", copies, "-copy", ".."}, {"make", "-repo", "acme/web", "-clone", clone, "-copies", copies, "-base", "main", "-paths", "a.go"}} {
		if _, err := run(bad...); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
