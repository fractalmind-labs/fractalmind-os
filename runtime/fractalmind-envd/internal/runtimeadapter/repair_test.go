package runtimeadapter

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/isolatedrepair"
)

func repairClone(t *testing.T) (string, string) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package x\n\nvar A   =  1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var sha string
	for _, args := range [][]string{{"init", "-q"}, {"add", "a.go"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "x"}, {"rev-parse", "HEAD"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		sha = strings.TrimSpace(string(out))
	}
	return dir, sha
}

func TestSignedRepairNeedsItsOwnBoundary(t *testing.T) {
	clone, sha := repairClone(t)
	place := "github.com/acme/web@" + sha + "/a.go"
	task := `{"kind":"repair_patch","type":"go-format","repository":"acme/web","base_sha":"` + sha + `","paths":["a.go"],"diagnosis":{"run_id":5,"attempt":1,"report_hash":"` + strings.Repeat("d", 64) + `"}}`
	for _, mode := range []string{"patch", "advice", "diagnosis boundary", "file boundary", "other commit", "other path", "wider path", "not configured", "no clone", "stopped", "small budget"} {
		t.Run(mode, func(t *testing.T) {
			a, probe, observer, id, dir := nativeFixture(t)
			copies := t.TempDir()
			paths, text, calls := map[string][]string{"repair.patch": {place}}, task, 10
			name := "acme/web"
			switch mode {
			case "advice":
				text = strings.Replace(task, "go-format", "rewrite", 1)
			case "diagnosis boundary":
				paths = map[string][]string{"ci.read": {"github.com/acme/web"}}
			case "file boundary":
				paths = map[string][]string{"file.write": {"."}, "file.read": {"."}}
			case "other commit":
				text = strings.Replace(task, sha, strings.Repeat("b", 40), 1)
			case "other path":
				text = strings.Replace(task, `"a.go"`, `"b.go"`, 1)
			case "wider path":
				text = strings.Replace(task, `"a.go"`, `"a.go","b.go"`, 1)
			case "no clone":
				name = "acme/other"
			case "small budget":
				calls = 2
			}
			if mode != "not configured" {
				if _, err := WithRepair(a, map[string]string{name: clone}, copies); err != nil {
					t.Fatal(err)
				}
			}
			request, command := nativeTask(t, probe, id, dir, text, paths, 10)
			if calls == 2 {
				request, command = nativeTask(t, probe, id, dir, text, paths, 2)
			}
			probe.run.ID = "0x" + strings.Repeat("6", 64)
			checkpoint := probe.run
			if mode == "stopped" {
				probe.run.StopRequested = true
			}
			response, err := a.runAuthorized(context.Background(), request, command, &checkpoint)
			if err != nil || response.Validate(request) != nil || observer.callCount() != 0 || len(a.active) != 0 {
				t.Fatalf("%+v %v", response, err)
			}
			var report isolatedrepair.Report
			if len(response.Result) > 0 {
				if err := json.Unmarshal(response.Result, &report); err != nil {
					t.Fatal(err)
				}
			}
			left, _ := os.ReadDir(copies)
			workspace, _ := os.ReadDir(dir)
			if len(workspace) != 0 {
				t.Error("the instance's workspace was written", workspace)
			}
			switch mode {
			case "patch":
				if !response.OK || report.Status != isolatedrepair.Patched || report.Copy != probe.run.ID || response.Spend.Amount != 4 || report.Task.Diagnosis.RunID != 5 || len(left) != 1 {
					t.Fatalf("%+v %+v", response, report)
				}
			case "advice":
				if !response.OK || report.Status != isolatedrepair.AdviceOnly || len(left) != 0 || response.Spend.Amount != 0 {
					t.Fatalf("%+v %+v", response, report)
				}
			case "small budget":
				if response.OK || response.Error.Code != "budget_exhausted" || report.Patch != nil || response.Spend.Amount != 2 {
					t.Fatalf("%+v %+v", response, report)
				}
			default:
				if response.OK || len(response.Result) != 0 || len(left) != 0 || mode != "stopped" && response.Error.Code != "boundary_denied" {
					t.Fatalf("%+v %v", response, left)
				}
			}
		})
	}
	for name, dir := range map[string]string{"acme": clone, "acme/web": "relative", "acme/gone": filepath.Join(clone, "nowhere")} {
		if _, err := NewRepairSource(map[string]string{name: dir}, t.TempDir()); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestDirectRequestMakesOrChecksAPatchByItsKind(t *testing.T) {
	clone, sha := repairClone(t)
	place := []string{"github.com/acme/web@" + sha + "/a.go"}
	make := `{"kind":"repair_patch","type":"go-format","repository":"acme/web","base_sha":"` + sha + `","paths":["a.go"]}`
	run := func(action, task, boundary string, stopAt int) (Response, *directNativeAuthority, string) {
		t.Helper()
		a, p, _, r, c, dir := directNativeFixtureIn(t, action, task, 20, map[string][]string{boundary: place})
		copies := t.TempDir()
		if _, err := WithRepair(a, map[string]string{"acme/web": clone}, copies); err != nil {
			t.Fatal(err)
		}
		p.run.ID, p.stopAt = "0x"+strings.Repeat("6", 64), stopAt
		response, err := a.runAuthorized(context.Background(), r, c, &p.run)
		if err != nil || response.Validate(r) != nil || len(a.active) != 0 {
			t.Fatalf("%+v %v", response, err)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Error("the instance's workspace was written", left)
		}
		return response, p, copies
	}
	made, _, _ := run("file.write", make, "repair.patch", 0)
	var patch isolatedrepair.Report
	if !made.OK || json.Unmarshal(made.Result, &patch) != nil || patch.Status != isolatedrepair.Patched {
		t.Fatalf("%+v", made)
	}
	raw, err := json.Marshal(isolatedrepair.ReviewTask{Kind: isolatedrepair.ReviewKind, Repository: "acme/web", BaseSHA: sha, Version: 1, PatchSHA256: patch.Patch.SHA256, Patch: patch.Patch.Text, Rule: isolatedrepair.Rule{Name: "go-format-review", Version: 1}, Items: []isolatedrepair.ReviewItem{{ID: "applies", Check: "applies"}, {ID: "scope", Check: "scope", Paths: []string{"a.go"}}, {ID: "format", Check: "go-format", Paths: []string{"a.go"}}}})
	if err != nil {
		t.Fatal(err)
	}
	check := string(raw)
	checked, p, copies := run("file.read", check, "repair.review", 0)
	var review isolatedrepair.Review
	if !checked.OK || json.Unmarshal(checked.Result, &review) != nil || review.Status != isolatedrepair.Passed || review.Task.PatchSHA256 != patch.Patch.SHA256 || checked.Spend.Amount != 5 || p.checks < 6 {
		t.Fatalf("%+v checks=%d", checked, p.checks)
	}
	if left, _ := os.ReadDir(copies); len(left) != 0 {
		t.Error("a review left files behind", left)
	}
	// A failed patch is a finished review, not a failed Run.
	failing := strings.Replace(check, sha, strings.Repeat("b", 40), 1)
	if r, _, _ := run("file.read", failing, "repair.review", 0); r.OK || r.Error.Code != "boundary_denied" {
		t.Fatalf("another commit than the approved one: %+v", r)
	}
	for name, c := range map[string][3]string{
		"a check signed as a write":              {"file.write", check, "repair.review"},
		"a patch signed as a read":               {"file.read", make, "repair.patch"},
		"a patch under a review's boundary":      {"file.write", make, "repair.review"},
		"a check under a patch's boundary":       {"file.read", check, "repair.patch"},
		"a verdict slipped into the signed task": {"file.read", strings.Replace(check, `"version":1`, `"verdict":"passed","version":1`, 1), "repair.review"},
	} {
		if r, _, _ := run(c[0], c[1], c[2], 0); r.OK || r.Error.Code != "boundary_denied" || len(r.Result) != 0 {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r, _, _ := run("file.read", check, "repair.review", 4); r.OK || r.Error.Code != "cancelled" {
		t.Errorf("stopped review: %+v", r)
	}
}
