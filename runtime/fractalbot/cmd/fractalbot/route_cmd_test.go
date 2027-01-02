package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

func TestRouteCLICommandsAndRelayInPool(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "trinity")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	var gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/routes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"routes": []router.AgentRouteStatus{{
					Agent:         "trinity",
					ActiveBackend: "claude-cli",
					ActiveRuntime: "agentManager",
					Sticky:        true,
					Backends: []router.BackendStatus{
						{ID: "claude-cli", Runtime: "agentManager", Provider: "claude", Active: true, Presence: localruntime.Online, Health: localruntime.HealthHealthy},
						{ID: "claude-desktop", Runtime: "claudeDesktop", Active: false, Presence: localruntime.Offline, Health: localruntime.HealthUnavailable},
					},
				}},
			})
		case "/api/v1/routes/switch":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"route":  router.AgentRouteStatus{Agent: "trinity", ActiveBackend: "claude-desktop", ActiveRuntime: "claudeDesktop"},
				"switch": router.SwitchResult{Changed: true, HandoffMarkdownPath: filepath.Join(ws, "memory/handoff/last-switch.md"), BootstrapDelivered: true},
			})
		case "/api/v1/routes/cooldown":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"route":  router.AgentRouteStatus{Agent: "trinity", ActiveBackend: "claude-cli", ActiveRuntime: "agentManager"},
				"switch": router.SwitchResult{Changed: true},
			})
		case "/api/v1/routes/handoff":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  "ok",
				"handoff": router.HandoffRecord{Agent: "trinity", FromBackend: "claude-cli", FromRuntime: "agentManager", ToBackend: "claude-desktop", ToRuntime: "claudeDesktop", Reason: "quota", Trigger: "auto_failover"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)
	cfg := &configv2.Config{
		DataDir: filepath.Join(home, "data"),
		Gateway: configv2.Gateway{Bind: host, Port: port},
		Agents: map[string]configv2.Agent{
			"trinity": {
				Workspace: ws,
				Backends: []configv2.Backend{
					{ID: "claude-cli", Runtime: configv2.RuntimeAgentManager, Session: "main", Provider: "claude"},
					{ID: "claude-desktop", Runtime: configv2.RuntimeClaudeDesktop},
				},
			},
		},
	}

	var out bytes.Buffer
	logger := log.New(&out, "", 0)

	if code := runRouteCommand(context.Background(), cfg, []string{"status", "--agent", "trinity"}, &out, logger); code != 0 {
		t.Fatalf("route status failed (%d): %s", code, out.String())
	}
	if gotMethod != http.MethodGet || gotPath != "/api/v1/routes" || !strings.Contains(out.String(), "active=claude-cli") {
		t.Fatalf("unexpected status output: %s", out.String())
	}

	out.Reset()
	if code := runRouteCommand(context.Background(), cfg, []string{"switch", "--agent", "trinity", "--to", "claude-desktop", "--reason", "test"}, &out, logger); code != 0 {
		t.Fatalf("route switch failed (%d): %s", code, out.String())
	}
	if gotMethod != http.MethodPost || gotPath != "/api/v1/routes/switch" || !strings.Contains(out.String(), "Switched agent trinity to claude-desktop") {
		t.Fatalf("unexpected switch output: %s", out.String())
	}

	out.Reset()
	if code := runRouteCommand(context.Background(), cfg, []string{"cooldown", "--agent", "trinity", "--backend", "claude-desktop", "--duration", "30m", "--failover"}, &out, logger); code != 0 {
		t.Fatalf("route cooldown failed (%d): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "failed over to claude-cli") {
		t.Fatalf("unexpected cooldown output: %s", out.String())
	}

	out.Reset()
	if code := runRouteCommand(context.Background(), cfg, []string{"handoff", "--agent", "trinity"}, &out, logger); code != 0 {
		t.Fatalf("route handoff failed (%d): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "claude-cli (agentManager) -> claude-desktop (claudeDesktop)") {
		t.Fatalf("unexpected handoff output: %s", out.String())
	}

	// Verify `fractalbot relay --agent trinity` resolves claudeDesktop inside backends pool!
	name, backend, err := relayAgentBackend(cfg, "trinity", "")
	if err != nil {
		t.Fatalf("relayAgentBackend failed for pool agent: %v", err)
	}
	if name != "trinity" || backend.ID != "claude-desktop" || backend.Runtime != configv2.RuntimeClaudeDesktop {
		t.Fatalf("unexpected relay backend: name=%q backend=%+v", name, backend)
	}
}
