package runtimeadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/cidiagnosis"
)

type github func(*http.Request) (int, string)

func (g github) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := g(r)
	res := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
	if status == http.StatusFound {
		res.Header.Set("Location", body)
	}
	return res, nil
}

const sha = "1111111111111111111111111111111111111111"

// One failed run with a failing Go test.
func fixtureGitHub(t *testing.T) github {
	return func(r *http.Request) (int, string) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		if r.URL.Host == "logs.blob.core.windows.net" {
			if r.Header.Get("Authorization") != "" {
				t.Error("credential sent to log storage")
			}
			return 200, "2027-01-01T00:00:01.0Z ##[group]Run go test\n2027-01-01T00:00:02.0Z --- FAIL: TestThing (0.00s)\n2027-01-01T00:00:02.1Z     thing_test.go:7: want 1\n2027-01-01T00:00:02.2Z ##[error]Process completed with exit code 1.\n"
		}
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Errorf("unexpected request %s", r.URL)
		}
		run := fmt.Sprintf(`{"id":5,"name":"CI","event":"pull_request","status":"completed","conclusion":"failure","head_sha":%q,"run_attempt":1,"repository":{"full_name":"acme/web"}}`, sha)
		switch strings.TrimPrefix(r.URL.Path, "/repos/acme/web/") {
		case "pulls/7":
			return 200, fmt.Sprintf(`{"number":7,"head":{"sha":%q},"base":{"repo":{"full_name":"acme/web"}}}`, sha)
		case "actions/runs":
			return 200, `{"workflow_runs":[` + run + `]}`
		case "actions/runs/5/attempts/1/jobs":
			return 200, fmt.Sprintf(`{"total_count":1,"jobs":[{"id":9,"run_id":5,"run_attempt":1,"head_sha":%q,"name":"test","conclusion":"failure","started_at":"2027-01-01T00:00:00Z","completed_at":"2027-01-01T00:00:03Z","steps":[{"number":3,"name":"Test","conclusion":"failure","started_at":"2027-01-01T00:00:01Z","completed_at":"2027-01-01T00:00:02Z"}]}]}`, sha)
		case "actions/jobs/9/logs":
			return 302, "https://logs.blob.core.windows.net/x?sig=private"
		case "pulls/7/files":
			return 200, `[{"filename":"pkg/thing_test.go"}]`
		}
		return 404, ""
	}
}

func TestSignedDiagnosisReadsOnlyItsRepositoryAndStoresAReport(t *testing.T) {
	task := `{"kind":"diagnose_ci_run","repository":"acme/web","pull_request":7}`
	boundary := map[string][]string{"ci.read": {"github.com/acme/web"}}
	t.Setenv("FM_CI_TEST_TOKEN", "test-only")
	for _, mode := range []string{"report", "with model", "model failure", "stopped during model", "not configured", "other repository", "file boundary", "small budget"} {
		t.Run(mode, func(t *testing.T) {
			a, probe, observer, id, dir := nativeFixture(t)
			paths, text, calls := boundary, task, 10
			repositories := []string{"acme/web"}
			switch mode {
			case "other repository":
				text = strings.Replace(task, "acme/web", "acme/secret", 1)
				repositories = append(repositories, "acme/secret")
			case "file boundary":
				paths = map[string][]string{"file.read": {"."}}
			case "small budget":
				calls = 2
			}
			if mode != "not configured" {
				if _, err := WithCIDiagnosis(a, "FM_CI_TEST_TOKEN", repositories); err != nil {
					t.Fatal(err)
				}
				a.ci.transport = fixtureGitHub(t)
			}
			if strings.Contains(mode, "model") {
				a.model, _ = modelFixture(t, func(input string) string {
					if strings.Contains(input, "sig=") || strings.Contains(input, "test-only") || !strings.Contains(input, "TestThing") {
						t.Errorf("model input %s", input)
					}
					if mode == "model failure" {
						return "HTTP_ERROR"
					}
					if mode == "stopped during model" {
						probe.run.StopRequested = true
					}
					return "Likely e1. Unproven."
				})
			}
			request, command := nativeTask(t, probe, id, dir, text, paths, 10)
			if calls != 10 {
				request, command = nativeTask(t, probe, id, dir, text, paths, 2)
			}
			response, err := a.runAuthorized(context.Background(), request, command, &probe.run)
			if err != nil || response.Validate(request) != nil || observer.callCount() != 0 || len(a.active) != 0 {
				t.Fatalf("%+v %v", response, err)
			}
			var report cidiagnosis.Report
			if len(response.Result) > 0 {
				if err := json.Unmarshal(response.Result, &report); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "report", "with model", "model failure":
				if !response.OK || report.Status != cidiagnosis.Located || report.Failure.Step != "Test" || response.Spend.Amount != 6 || !*report.Files[0].InPR || report.Identity.JobID != 9 {
					t.Fatalf("%+v %+v", response, report)
				}
				if (report.Model != nil) != (mode == "with model") || report.Model != nil && report.Model.Verified {
					t.Fatalf("%+v", report.Model)
				}
			case "stopped during model":
				if response.OK || response.Error.Code != "cancelled" || len(report.Evidence) != 0 || strings.Contains(string(response.Result), "Unproven") {
					t.Fatalf("%+v", response)
				}
			case "small budget":
				if response.OK || response.Error.Code != "budget_exhausted" || response.Spend.Amount != 2 {
					t.Fatalf("%+v", response)
				}
			default:
				if response.OK || response.Error.Code != "boundary_denied" || response.Spend.Amount != 0 {
					t.Fatalf("%+v", response)
				}
			}
		})
	}
	for _, bad := range [][]string{nil, {"acme"}, {"acme/web/x"}} {
		if _, err := NewCISource("", bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if _, err := NewCISource("FM_CI_NOT_SET", []string{"acme/web"}); err == nil {
		t.Error("missing credential accepted")
	}
}
