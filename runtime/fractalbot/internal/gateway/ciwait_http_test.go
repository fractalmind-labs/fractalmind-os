package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/ciwait"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
)

type stubCI struct{}

func (stubCI) Run(context.Context, string, int64) (ciwait.Run, error) {
	return ciwait.Run{ID: 7, Attempt: 1, HeadSHA: strings.Repeat("1", 40)}, nil
}
func (stubCI) Failures(context.Context, string, int) ([]ciwait.Run, error) { return nil, nil }

type stubGoal struct{}

func (stubGoal) Goal(_ context.Context, id string, _ uint64) (ciwait.Goal, error) {
	return ciwait.Goal{ID: id, Allowed: true, ManagedAgent: "a", CheckedAtMS: 1}, nil
}

func TestCIWaitAPI(t *testing.T) {
	server, _, err := newTestServerWith(t)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	call := func(method, path, body string, edit ...func(*http.Request)) (int, ciWaitResponse) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/ci-waits"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		for _, e := range edit {
			e(req)
		}
		rec := httptest.NewRecorder()
		server.handleCIWaits(rec, req)
		var out ciWaitResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", rec.Body.String(), err)
		}
		return rec.Code, out
	}
	// Without a goal check there are no waits.
	if code, _ := call(http.MethodGet, "", ""); code != http.StatusServiceUnavailable || server.ciWaits != nil {
		t.Fatalf("on by default: %d", code)
	}
	store, err := ciwait.Open(filepath.Join(t.TempDir(), "w"))
	if err != nil {
		t.Fatal(err)
	}
	server.ciStore, server.ciWaits = store, ciwait.New(store, stubCI{}, stubGoal{}, server.router, time.Minute)

	rule := `{"agent":"ops","repository":"acme/app","run_id":7,"goal":"0x` + strings.Repeat("a", 64) + `","agreement_version":"2","prompt":"look","wakes":1,"expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`
	for name, edit := range map[string]func(*http.Request){
		"remote":   func(r *http.Request) { r.RemoteAddr = "10.0.0.9:1" },
		"web page": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"form":     func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
	} {
		if code, _ := call(http.MethodPost, "", rule, edit); code == http.StatusOK {
			t.Fatalf("%s may add a wait", name)
		}
	}
	if code, out := call(http.MethodPost, "", strings.Replace(rule, `"ops"`, `"nobody"`, 1)); code != http.StatusBadRequest {
		t.Fatalf("unknown agent: %d %+v", code, out)
	}
	if code, out := call(http.MethodPost, "/preview", rule); code != http.StatusOK || len(out.Preview.Says) < 5 {
		t.Fatalf("preview: %d %+v", code, out)
	}
	if _, out := call(http.MethodGet, "", ""); len(out.Rules) != 0 {
		t.Fatal("a preview was kept")
	}
	code, out := call(http.MethodPost, "", rule)
	if code != http.StatusOK || out.Rule.State != ciwait.Waiting {
		t.Fatalf("add: %d %+v", code, out)
	}
	id := out.Rule.ID
	if code, out = call(http.MethodPost, "/event", `{"repository":"acme/app","run_id":7}`); code != http.StatusOK || out.Matched != 1 {
		t.Fatalf("event: %d %+v", code, out)
	}
	// An event only makes the gateway look. It cannot claim a result.
	if code, _ = call(http.MethodPost, "/event", `{"repository":"acme/app","run_id":7,"conclusion":"success"}`); code != http.StatusBadRequest {
		t.Fatalf("an event brought its own result: %d", code)
	}
	if code, _ = call(http.MethodPost, "/stop", `{"id":"`+id+`"}`); code != http.StatusOK {
		t.Fatalf("stop: %d", code)
	}
	if _, out = call(http.MethodGet, "?agent=ops", ""); len(out.Rules) != 1 || out.Rules[0].State != ciwait.Stopped {
		t.Fatalf("list: %+v", out)
	}
	if code, _ = call(http.MethodPost, "/stop", `{"id":"none"}`); code != http.StatusNotFound {
		t.Fatalf("unknown wait: %d", code)
	}
}

func TestCIWaitConfigOpensItsStore(t *testing.T) {
	cfg := testConfig(t)
	cfg.CIWait = configv2.CIWait{Envd: "/bin/false", EnvdConfig: "/dev/null"}
	server, err := NewServer(cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if server.ciWaits == nil {
		t.Fatal("not set up")
	}
	if err := server.Stop(); err != nil {
		t.Fatal(err)
	}
	// The directory is free again for the next start.
	store, err := ciwait.Open(cfg.Paths().CIWaits())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
}
