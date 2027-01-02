package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

func TestSessionCLICommandsListReadHandoffAndRedaction(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "trinity-claw")
	dataDir := filepath.Join(home, "data")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "state", "threads"), 0o700); err != nil {
		t.Fatal(err)
	}

	origHome := sessionHomeDirFn
	origNow := sessionNowFn
	t.Cleanup(func() {
		sessionHomeDirFn = origHome
		sessionNowFn = origNow
	})
	sessionHomeDirFn = func() (string, error) { return home, nil }
	sessionNowFn = func() time.Time { return time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC) }

	// Persist routes.json marking agy-cli active (gateway does not need to run).
	routesJSON := `{"version":1,"agents":{"trinity":{"active_backend":"agy-cli"}}}`
	if err := os.WriteFile(filepath.Join(dataDir, "state", "routes.json"), []byte(routesJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create Claude Code transcript with a compact summary and a secret token.
	wsResolved, _ := filepath.EvalSymlinks(ws)
	claudeFolder := "-" + strings.ReplaceAll(strings.TrimLeft(wsResolved, "/"), "/", "-")
	claudeDir := filepath.Join(home, ".claude", "projects", claudeFolder)
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, "48b4a615-test.jsonl")
	claudeContent := strings.Join([]string{
		`{"type":"user","timestamp":"2027-01-01T20:00:00Z","message":{"role":"user","content":"Review PR 5487"}}`,
		`{"type":"user","timestamp":"2027-01-01T20:10:00Z","isCompactSummary":true,"message":{"role":"user","content":"Compact summary with ghp_123456789012345678901234567890 and xoxb-1111111111-secretvalue"}}`,
		`{"type":"assistant","timestamp":"2027-01-01T20:15:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Reviewed PR 5487 cleanly."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(claudePath, []byte(claudeContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create Antigravity CLI transcript.
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "conv-active-1", ".system_generated", "logs")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyPath := filepath.Join(agyDir, "transcript_full.jsonl")
	agyContent := `{"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2027-01-02T03:00:00Z","content":"Active Workspaces:\n- ` + wsResolved + `"}` + "\n" +
		`{"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2027-01-02T03:30:00Z","content":"Add session CLI"}` + "\n" +
		`{"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2027-01-02T03:35:00Z","content":"Implementing fractalbot session read"}` + "\n"
	if err := os.WriteFile(agyPath, []byte(agyContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create handoff record.
	handoffDir := filepath.Join(ws, "memory", "handoff")
	if err := os.MkdirAll(handoffDir, 0o700); err != nil {
		t.Fatal(err)
	}
	handoff := router.HandoffRecord{
		SwitchedAt:  "2027-01-02T03:10:48Z",
		Agent:       "trinity",
		Trigger:     "auto_failover",
		Reason:      "quota_exhausted",
		FromBackend: "claude-cli",
		FromRuntime: "agentManager",
		ToBackend:   "agy-cli",
		ToRuntime:   "agentManager",
		PreviousContext: localruntime.ContextSnapshot{
			TranscriptPath: claudePath,
			RecentExcerpts: []string{"[assistant] Reviewed with sk-ant-abcdefghijklmnopqrstuvwx"},
		},
	}
	hBytes, _ := json.Marshal(handoff)
	if err := os.WriteFile(filepath.Join(handoffDir, "last-switch.json"), hBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := &configv2.Config{
		DataDir: dataDir,
		Agents: map[string]configv2.Agent{
			"trinity": {
				Workspace: ws,
				Backends: []configv2.Backend{
					{ID: "claude-cli", Runtime: configv2.RuntimeAgentManager, Session: "main", Provider: "claude"},
					{ID: "agy-cli", Runtime: configv2.RuntimeAgentManager, Session: "main-agy", Provider: "antigravity"},
				},
			},
		},
	}

	var out bytes.Buffer
	logger := log.New(&out, "", 0)

	// 1. `session list --json` infers sole agent when --agent is omitted.
	if code := runSessionCommand(context.Background(), cfg, []string{"list", "--json"}, &out, logger); code != 0 {
		t.Fatalf("session list failed (%d): %s", code, out.String())
	}
	var listResp struct {
		Status        string                     `json:"status"`
		Agent         string                     `json:"agent"`
		ActiveBackend string                     `json:"active_backend"`
		Sessions      []localruntime.SessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(out.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list JSON: %v (%s)", err, out.String())
	}
	if listResp.Status != "ok" || listResp.Agent != "trinity" || listResp.ActiveBackend != "agy-cli" || len(listResp.Sessions) < 2 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 2. `session read` without --backend defaults to active backend (agy-cli).
	out.Reset()
	if code := runSessionCommand(context.Background(), cfg, []string{"read", "--agent", "trinity"}, &out, logger); code != 0 {
		t.Fatalf("session read active failed (%d): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Implementing fractalbot session read") {
		t.Fatalf("expected active agy-cli output, got: %s", out.String())
	}

	// 3. `session history` alias + --backend claude-cli + --compacts + secret redaction.
	out.Reset()
	if code := runSessionCommand(context.Background(), cfg, []string{"history", "--agent", "trinity", "--backend", "claude-cli", "--compacts", "--json"}, &out, logger); code != 0 {
		t.Fatalf("session history compacts failed (%d): %s", code, out.String())
	}
	rawJSON := out.String()
	if strings.Contains(rawJSON, "ghp_123456") || strings.Contains(rawJSON, "xoxb-111111") {
		t.Fatalf("session output leaked credentials: %s", rawJSON)
	}
	var readResp struct {
		Status  string                      `json:"status"`
		Backend string                      `json:"backend"`
		Entries []localruntime.SessionEntry `json:"entries"`
	}
	if err := json.Unmarshal(out.Bytes(), &readResp); err != nil {
		t.Fatalf("decode read JSON: %v", err)
	}
	if readResp.Backend != "claude-cli" || len(readResp.Entries) != 1 || readResp.Entries[0].Kind != localruntime.SessionKindCompactSummary {
		t.Fatalf("unexpected compact read response: %+v", readResp)
	}

	// 4. Direct --file read with --session prefix filter isn't required; verify --since duration & --session prefix.
	out.Reset()
	if code := runSessionCommand(context.Background(), cfg, []string{"read", "--agent", "trinity", "--session", "48b4a615", "--role", "assistant", "--since", "24h"}, &out, logger); code != 0 {
		t.Fatalf("session read by prefix failed (%d): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Reviewed PR 5487 cleanly.") {
		t.Fatalf("unexpected prefix read output: %s", out.String())
	}

	// 5. Direct --file read works even with an empty agent map.
	out.Reset()
	if code := runSessionCommand(context.Background(), &configv2.Config{}, []string{"read", "--file", claudePath, "--limit", "1"}, &out, logger); code != 0 {
		t.Fatalf("session read --file failed (%d): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Reviewed PR 5487 cleanly.") {
		t.Fatalf("unexpected --file output: %s", out.String())
	}

	// 6. --source handoff reads and redacts last-switch.json.
	out.Reset()
	if code := runSessionCommand(context.Background(), cfg, []string{"read", "--agent", "trinity", "--source", "handoff"}, &out, logger); code != 0 {
		t.Fatalf("session read handoff failed (%d): %s", code, out.String())
	}
	if strings.Contains(out.String(), "sk-ant-") || !strings.Contains(out.String(), "claude-cli (agentManager) -> agy-cli (agentManager)") {
		t.Fatalf("unexpected handoff output: %s", out.String())
	}
}

func TestSessionUntilDateIncludesFullDayAndValidatesRange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dates.jsonl")
	content := strings.Join([]string{
		`{"type":"user","timestamp":"2026-12-31T23:59:59Z","message":{"role":"user","content":"prev day"}}`,
		`{"type":"user","timestamp":"2027-01-01T12:00:00Z","message":{"role":"user","content":"midday"}}`,
		`{"type":"assistant","timestamp":"2027-01-01T23:59:59Z","message":{"role":"assistant","content":"end of day"}}`,
		`{"type":"user","timestamp":"2027-01-02T00:00:00Z","message":{"role":"user","content":"next day"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	logger := log.New(&out, "", 0)
	if code := runSessionCommand(context.Background(), nil, []string{"read", "--file", path, "--since", "2027-01-01", "--until", "2027-01-01", "--json"}, &out, logger); code != 0 {
		t.Fatalf("same-day date range failed (%d): %s", code, out.String())
	}
	var resp struct {
		MatchedCount int                         `json:"matched_count"`
		Entries      []localruntime.SessionEntry `json:"entries"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if resp.MatchedCount != 2 || len(resp.Entries) != 2 || resp.Entries[0].Text != "midday" || resp.Entries[1].Text != "end of day" {
		t.Fatalf("expected midday + end of day only, got %+v", resp)
	}

	// Reversed range must be rejected.
	out.Reset()
	if code := runSessionCommand(context.Background(), nil, []string{"read", "--file", path, "--since", "2027-01-02", "--until", "2027-01-01"}, &out, logger); code == 0 {
		t.Fatalf("expected non-zero exit when --since > --until, got 0: %s", out.String())
	}
}

func TestSessionRedactionExtendedShapes(t *testing.T) {
	redact := buildSessionRedactor(nil)
	sample := strings.Join([]string{
		"aws=AKIAIOSFODNN7EXAMPLE",
		"age=AGE-SECRET-KEY-1QQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQ",
		"alchemy=https://eth-mainnet.g.alchemy.com/v2/AbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"chainstack=https://bsc-mainnet.core.chainstack.com/0123456789abcdef0123456789abcdef",
		"query=https://api.example.com/data?api_key=supersecretvalue123&ok=1",
		"header=Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"safe=https://github.com/fractalmind-labs/fractalmind-os/pull/190",
	}, "\n")

	got := redact(sample)
	for _, leaked := range []string{
		"AKIAIOSFODNN7EXAMPLE",
		"AGE-SECRET-KEY-1",
		"AbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"0123456789abcdef0123456789abcdef",
		"supersecretvalue123",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
	} {
		if strings.Contains(got, leaked) {
			t.Fatalf("secret %q was not redacted in:\n%s", leaked, got)
		}
	}
	if !strings.Contains(got, "https://github.com/fractalmind-labs/fractalmind-os/pull/190") {
		t.Fatalf("non-secret GitHub PR URL was unexpectedly mangled:\n%s", got)
	}
}

func TestSessionReadFileWorksWithoutConfigYAML(t *testing.T) {
	home := t.TempDir()
	origPlatform := v2Platform
	t.Cleanup(func() { v2Platform = origPlatform })
	v2Platform = func() configv2.Platform {
		p := configv2.HostPlatform()
		p.GOOS = "darwin"
		p.Home = home
		return p
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "standalone.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"assistant","timestamp":"2027-01-02T01:00:00Z","message":{"role":"assistant","content":"Standalone read with AKIAIOSFODNN7EXAMPLE"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Default config does not exist in isolated host temp home; --file must still succeed.
	var out bytes.Buffer
	code := runWithContext(context.Background(), []string{"session", "read", "--file", path, "--limit", "1"}, &out)
	if code != 0 {
		t.Fatalf("standalone --file read failed (%d): %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Standalone read with [redacted]") || strings.Contains(out.String(), "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("unexpected standalone output: %s", out.String())
	}

	// 2. Legacy v1 default config at ~/.config/fractalbot/config.yaml must not block standalone --file read.
	legacyDir := filepath.Join(home, ".config", "fractalbot")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "config.yaml"), []byte("enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runWithContext(context.Background(), []string{"session", "read", "--file", path, "--limit", "1"}, &out); code != 0 {
		t.Fatalf("standalone --file with legacy v1 default config failed (%d): %s", code, out.String())
	}

	// 3. Explicit --config pointing to a missing file must still report an error.
	out.Reset()
	if code := runWithContext(context.Background(), []string{"--config", "/no/such/config.yaml", "session", "read", "--file", path}, &out); code == 0 {
		t.Fatalf("explicit missing --config must fail, got 0: %s", out.String())
	}
}
