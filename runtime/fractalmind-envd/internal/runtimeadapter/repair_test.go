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
