package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

type stubRouteAdapter struct {
	name     string
	presence localruntime.Presence
	durable  bool
	prompts  []string
}

func (s *stubRouteAdapter) Name() string { return s.name }
func (s *stubRouteAdapter) Capabilities() localruntime.Capabilities {
	return localruntime.Capabilities{DurableQueue: s.durable, PresenceKnown: true}
}
func (s *stubRouteAdapter) Presence(context.Context, localruntime.Target) localruntime.Presence {
	return s.presence
}
func (s *stubRouteAdapter) Deliver(_ context.Context, _ localruntime.Target, req localruntime.Request) localruntime.Result {
	s.prompts = append(s.prompts, req.Prompt)
	st := localruntime.Delivered
	if s.durable {
		st = localruntime.Queued
	}
	return localruntime.Result{Status: st, EnvelopeID: req.Envelope.ID}
}

func newRouteTestServer(t *testing.T) (*Server, *stubRouteAdapter, *stubRouteAdapter) {
	t.Helper()
	home := t.TempDir()
	ws := filepath.Join(home, "trinity")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `version: 2
dataDir: ` + filepath.Join(home, "data") + `
channels:
  slack:
    main:
      botToken: secret:slack-bot
      appToken: secret:slack-app
agents:
  trinity:
    workspace: ` + ws + `
    channels: [slack.main]
    backends:
      - id: claude-cli
        runtime: agentManager
        session: main
        provider: claude
      - id: claude-desktop
        runtime: claudeDesktop
`
	p := configv2.HostPlatform()
	p.GOOS = "darwin"
	cfg, err := configv2.Parse([]byte(raw), p)
	if err != nil {
		t.Fatal(err)
	}
	am := &stubRouteAdapter{name: "agentManager", presence: localruntime.Online}
	cd := &stubRouteAdapter{name: "claudeDesktop", presence: localruntime.Online, durable: true}
	rt := router.New(cfg, map[string]localruntime.Adapter{
		configv2.RuntimeAgentManager:  am,
		configv2.RuntimeClaudeDesktop: cd,
	})
	srv, err := NewServer(cfg, Options{Router: rt})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Stop() })
	return srv, am, cd
}

func TestRouteHTTPAPIAndSecurityGuards(t *testing.T) {
	srv, _, cd := newRouteTestServer(t)

	// Reject non-loopback and Origin header.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/routes", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	srv.handleRoutes(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/routes/switch", strings.NewReader(`{"agent":"trinity","backend":"claude-desktop"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	srv.handleRouteSwitch(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Origin header, got %d", rec.Code)
	}

	// GET /api/v1/routes lists active backend.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/routes?agent=trinity", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	srv.handleRoutes(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/routes status=%d body=%s", rec.Code, rec.Body.String())
	}
	var statusResp routeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &statusResp); err != nil {
		t.Fatal(err)
	}
	if len(statusResp.Routes) != 1 || statusResp.Routes[0].ActiveBackend != "claude-cli" {
		t.Fatalf("unexpected routes response: %+v", statusResp)
	}

	// POST /api/v1/routes/switch hot-switches to claude-desktop without restarting gateway.
	body := bytes.NewBufferString(`{"agent":"trinity","backend":"claude-desktop","reason":"quota test"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/routes/switch", body)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	srv.handleRouteSwitch(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/routes/switch status=%d body=%s", rec.Code, rec.Body.String())
	}
	var swResp routeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &swResp); err != nil {
		t.Fatal(err)
	}
	if swResp.Route == nil || swResp.Route.ActiveBackend != "claude-desktop" || !swResp.Switch.BootstrapDelivered {
		t.Fatalf("unexpected switch response: %+v", swResp)
	}
	if len(cd.prompts) != 1 {
		t.Fatalf("expected 1 bootstrap delivery on claude-desktop, got %d", len(cd.prompts))
	}

	// GET /api/v1/routes/handoff returns the persisted handoff record.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/routes/handoff?agent=trinity", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	srv.handleRouteHandoff(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/routes/handoff status=%d body=%s", rec.Code, rec.Body.String())
	}
	var hoResp routeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &hoResp); err != nil {
		t.Fatal(err)
	}
	if hoResp.Handoff == nil || hoResp.Handoff.ToBackend != "claude-desktop" {
		t.Fatalf("unexpected handoff response: %+v", hoResp)
	}

	// POST /api/v1/routes/cooldown with failover=true switches back to claude-cli.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/routes/cooldown", bytes.NewBufferString(`{"agent":"trinity","backend":"claude-desktop","duration_seconds":600,"reason":"usage limit","failover":true}`))
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	srv.handleRouteCooldown(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/routes/cooldown status=%d body=%s", rec.Code, rec.Body.String())
	}
	var cdResp routeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cdResp); err != nil {
		t.Fatal(err)
	}
	if cdResp.Route == nil || cdResp.Route.ActiveBackend != "claude-cli" {
		t.Fatalf("expected failover back to claude-cli, got %+v", cdResp)
	}
}
