package router

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

type mockFailoverAdapter struct {
	name       string
	caps       localruntime.Capabilities
	mu         sync.Mutex
	deliveries []delivery
	health     map[string]localruntime.HealthReport
	presence   map[string]localruntime.Presence
	deliverErr map[string][]error // queue of errors per session (empty => success)
	started    []string
	quiesced   []string
	snapshots  map[string]localruntime.ContextSnapshot
}

func newMockFailoverAdapter(name string, caps localruntime.Capabilities) *mockFailoverAdapter {
	return &mockFailoverAdapter{
		name:       name,
		caps:       caps,
		health:     map[string]localruntime.HealthReport{},
		presence:   map[string]localruntime.Presence{},
		deliverErr: map[string][]error{},
		snapshots:  map[string]localruntime.ContextSnapshot{},
	}
}

func (m *mockFailoverAdapter) Name() string                            { return m.name }
func (m *mockFailoverAdapter) Capabilities() localruntime.Capabilities { return m.caps }

func (m *mockFailoverAdapter) Presence(_ context.Context, t localruntime.Target) localruntime.Presence {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.presence[t.Session]; ok {
		return p
	}
	return localruntime.Online
}

func (m *mockFailoverAdapter) CheckHealth(_ context.Context, t localruntime.Target) localruntime.HealthReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h, ok := m.health[t.Session]; ok {
		return h
	}
	return localruntime.HealthReport{State: localruntime.HealthHealthy}
}

func (m *mockFailoverAdapter) Start(_ context.Context, t localruntime.Target) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.started = append(m.started, t.Session)
	m.presence[t.Session] = localruntime.Online
	m.health[t.Session] = localruntime.HealthReport{State: localruntime.HealthHealthy}
	return nil
}

func (m *mockFailoverAdapter) Quiesce(_ context.Context, t localruntime.Target) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quiesced = append(m.quiesced, t.Session)
	m.presence[t.Session] = localruntime.Offline
	return nil
}

func (m *mockFailoverAdapter) ExportContext(_ context.Context, t localruntime.Target) (localruntime.ContextSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.snapshots[t.Session]; ok {
		return s, nil
	}
	return localruntime.ContextSnapshot{
		Runtime:        m.name,
		BackendID:      t.BackendID,
		Provider:       t.Provider,
		Session:        t.Session,
		TranscriptPath: "/tmp/mock-" + t.Session + ".jsonl",
		CapturedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (m *mockFailoverAdapter) Deliver(_ context.Context, t localruntime.Target, r localruntime.Request) localruntime.Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deliveries = append(m.deliveries, delivery{t, r})
	if q := m.deliverErr[t.Session]; len(q) > 0 {
		err := q[0]
		m.deliverErr[t.Session] = q[1:]
		if err != nil {
			return localruntime.Result{Status: localruntime.Failed, EnvelopeID: r.Envelope.ID, Err: err}
		}
	}
	status := localruntime.Delivered
	if m.caps.DurableQueue {
		status = localruntime.Queued
	}
	return localruntime.Result{Status: status, EnvelopeID: r.Envelope.ID, Location: m.name + ":" + t.Session}
}

func setupFailoverRouter(t *testing.T) (*Router, *configv2.Config, *mockFailoverAdapter, *mockFailoverAdapter, *time.Time) {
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
      - id: codex-cli
        runtime: agentManager
        session: codex-main
        provider: codex
      - id: agy-cli
        runtime: agentManager
        session: agy-main
        provider: antigravity
      - id: claude-desktop
        runtime: claudeDesktop
    failover:
      cooldownSeconds: 1800
      transientRetries: 1
`
	p := configv2.HostPlatform()
	p.GOOS = "darwin"
	cfg, err := configv2.Parse([]byte(raw), p)
	if err != nil {
		t.Fatal(err)
	}
	am := newMockFailoverAdapter("agentManager", localruntime.Capabilities{Start: true, HardStop: true, PresenceKnown: true})
	desktop := newMockFailoverAdapter("claudeDesktop", localruntime.Capabilities{DurableQueue: true, PresenceKnown: true})
	r := New(cfg, map[string]localruntime.Adapter{
		configv2.RuntimeAgentManager:  am,
		configv2.RuntimeClaudeDesktop: desktop,
	})
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	r.retryDelay = 1 * time.Millisecond
	return r, cfg, am, desktop, &now
}

func TestAutoFailoverStickyHandoffAndAntiFlapping(t *testing.T) {
	r, cfg, am, desktop, now := setupFailoverRouter(t)
	ctx := context.Background()

	// Turn 1: normal delivery on primary codex-cli + outbound reply recorded in thread ledger.
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C0AJJ7FTZFC", "thread_ts": "1798788670.016249",
		"user_id": "U08C93FU222", "message_id": "m1", "text": "Prepare Trinity failover rollout",
	})); err != nil {
		t.Fatal(err)
	}
	r.RecordOutbound("slack", "", "C0AJJ7FTZFC", "1798788670.016249", "trinity", "Started checking Trinity config and routes.")
	if got := r.ActiveBackend("trinity").ID; got != "codex-cli" {
		t.Fatalf("expected codex-cli active, got %q", got)
	}

	// Simulate codex-cli hitting quota exhaustion (with explicit reset time) and agy-cli currently stopped.
	resetAt := now.Add(2 * time.Hour)
	am.mu.Lock()
	am.health["codex-main"] = localruntime.HealthReport{
		State:   localruntime.HealthQuotaExhausted,
		Reason:  "quota_exhausted:usage limit reached",
		ResetAt: resetAt,
		Detail:  "You've reached your usage limit",
	}
	am.health["agy-main"] = localruntime.HealthReport{State: localruntime.HealthUnavailable, Reason: "session_not_running"}
	am.presence["agy-main"] = localruntime.Offline
	am.snapshots["codex-main"] = localruntime.ContextSnapshot{
		Runtime:        "agentManager",
		BackendID:      "codex-cli",
		Provider:       "codex",
		Session:        "codex-main",
		TranscriptPath: "/Users/apple/.codex/sessions/2027/01/02/rollout-codex.jsonl",
		PaneTail:       "Error: You've reached your usage limit",
		RecentExcerpts: []string{"[assistant] Audited configv2 schema"},
		CapturedAt:     now.Format(time.RFC3339),
	}
	am.mu.Unlock()

	// Turn 2: must auto-failover codex-cli -> agy-cli, quiesce codex-cli, start agy-cli, write last-switch.md, inject recovery header!
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C0AJJ7FTZFC", "thread_ts": "1798788670.016249",
		"user_id": "U08C93FU222", "message_id": "m2", "text": "Continue and open the PR",
	})); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveBackend("trinity").ID; got != "agy-cli" {
		t.Fatalf("expected failover to agy-cli, got %q", got)
	}
	am.mu.Lock()
	quiesced := append([]string(nil), am.quiesced...)
	started := append([]string(nil), am.started...)
	lastDeliv := am.deliveries[len(am.deliveries)-1]
	am.mu.Unlock()

	if len(quiesced) != 1 || quiesced[0] != "codex-main" {
		t.Fatalf("expected codex-main quiesced once, got %v", quiesced)
	}
	if len(started) != 1 || started[0] != "agy-main" {
		t.Fatalf("expected agy-main auto-started, got %v", started)
	}
	if lastDeliv.target.Session != "agy-main" {
		t.Fatalf("expected delivery to agy-main, got %q", lastDeliv.target.Session)
	}
	for _, want := range []string{
		"# Provider Failover Handoff",
		"rollout-codex.jsonl",
		"Do NOT blindly replay write operations",
		"Started checking Trinity config and routes.",
		"Continue and open the PR",
	} {
		if !strings.Contains(lastDeliv.req.Prompt, want) {
			t.Fatalf("handoff prompt missing %q:\n%s", want, lastDeliv.req.Prompt)
		}
	}

	// Verify workspace handoff files and session-history.jsonl were persisted.
	mdPath := filepath.Join(cfg.Agents["trinity"].Workspace, "memory", "handoff", "last-switch.md")
	mdRaw, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("missing last-switch.md: %v", err)
	}
	if !strings.Contains(string(mdRaw), "rollout-codex.jsonl") || !strings.Contains(string(mdRaw), "Started checking Trinity config and routes.") {
		t.Fatalf("last-switch.md missing expected continuity info:\n%s", string(mdRaw))
	}
	histRaw, err := os.ReadFile(cfg.Paths().SessionHistory())
	if err != nil || !strings.Contains(string(histRaw), `"event":"quiesced"`) || !strings.Contains(string(histRaw), `"event":"activated"`) {
		t.Fatalf("unexpected session-history.jsonl (err=%v): %s", err, string(histRaw))
	}

	// Turn 3 (Sticky routing): advance clock past codex-cli reset time and heal codex-cli; must STAY on agy-cli (no flapping!).
	*now = now.Add(3 * time.Hour)
	am.mu.Lock()
	am.health["codex-main"] = localruntime.HealthReport{State: localruntime.HealthHealthy}
	am.mu.Unlock()
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C0AJJ7FTZFC", "thread_ts": "1798788670.016249",
		"user_id": "U08C93FU222", "message_id": "m3", "text": "Sticky check",
	})); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveBackend("trinity").ID; got != "agy-cli" {
		t.Fatalf("sticky routing violated: flapped to %q", got)
	}

	// Turn 4 (Transient retry anti-flapping): single transient error on agy-cli retries on agy-cli and succeeds without switching!
	am.mu.Lock()
	am.deliverErr["agy-main"] = []error{errors.New("temporary tmux send timeout"), nil}
	am.mu.Unlock()
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C0AJJ7FTZFC", "thread_ts": "1798788670.016249",
		"user_id": "U08C93FU222", "message_id": "m4", "text": "Transient blip test",
	})); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveBackend("trinity").ID; got != "agy-cli" {
		t.Fatalf("transient retry should stay on agy-cli, switched to %q", got)
	}

	// Turn 5 (Cross-runtime CLI -> Claude Desktop failover on quota error during Deliver).
	am.mu.Lock()
	am.deliverErr["agy-main"] = []error{errors.New("API error: 429 You have exhausted your quota")}
	am.mu.Unlock()
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C0AJJ7FTZFC", "thread_ts": "1798788670.016249",
		"user_id": "U08C93FU222", "message_id": "m5", "text": "Fail over to Claude Desktop",
	})); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveBackend("trinity").ID; got != "claude-desktop" {
		t.Fatalf("expected failover to claude-desktop, got %q", got)
	}
	desktop.mu.Lock()
	desktopCount := len(desktop.deliveries)
	desktopPrompt := ""
	if desktopCount > 0 {
		desktopPrompt = desktop.deliveries[desktopCount-1].req.Prompt
	}
	desktop.mu.Unlock()
	if desktopCount != 1 || !strings.Contains(desktopPrompt, "through the claudeDesktop runtime") || !strings.Contains(desktopPrompt, "# Provider Failover Handoff") {
		t.Fatalf("unexpected claudeDesktop delivery (count=%d):\n%s", desktopCount, desktopPrompt)
	}

	// Persistence across router restart: fresh Router instance retains sticky active backend and cooldowns.
	r2 := New(cfg, map[string]localruntime.Adapter{
		configv2.RuntimeAgentManager:  am,
		configv2.RuntimeClaudeDesktop: desktop,
	})
	if got := r2.ActiveBackend("trinity").ID; got != "claude-desktop" {
		t.Fatalf("after restart, active backend=%q, want claude-desktop", got)
	}
}

func TestManualHotSwitchAndCooldownFailover(t *testing.T) {
	r, _, am, desktop, _ := setupFailoverRouter(t)
	ctx := context.Background()

	// Seed thread memory.
	r.RecordOutbound("slack", "", "C1", "ts1", "trinity", "Initial status checked.")

	// 1. Hot-switch codex-cli -> claude-desktop with bootstrap=false (deferred handoff).
	noBoot := false
	sw, err := r.SwitchBackend(ctx, SwitchRequest{
		Agent:     "trinity",
		Backend:   "claude-desktop",
		Reason:    "operator hot switch",
		Bootstrap: &noBoot,
	})
	if err != nil {
		t.Fatalf("SwitchBackend failed: %v", err)
	}
	if !sw.Changed || sw.Route.ActiveBackend != "claude-desktop" || sw.BootstrapDelivered {
		t.Fatalf("unexpected SwitchResult: %+v", sw)
	}
	if sw.HandoffMarkdownPath == "" {
		t.Fatalf("expected handoff markdown path")
	}
	// Next inbound message must carry the deferred handoff header and then clear pending_handoff.
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C1", "thread_ts": "ts1", "message_id": "m10", "text": "Continue after hot switch",
	})); err != nil {
		t.Fatal(err)
	}
	desktop.mu.Lock()
	gotPrompt := desktop.deliveries[len(desktop.deliveries)-1].req.Prompt
	desktop.mu.Unlock()
	if !strings.Contains(gotPrompt, "# Provider Failover Handoff") || !strings.Contains(gotPrompt, "Initial status checked.") {
		t.Fatalf("expected deferred handoff injected into next message:\n%s", gotPrompt)
	}

	// 2. Cooldown claude-desktop with failover=true -> switches automatically to next healthy CLI backend and delivers bootstrap!
	cdRes, err := r.SetBackendCooldown(ctx, CooldownRequest{
		Agent:           "trinity",
		Backend:         "claude-desktop",
		DurationSeconds: 1200,
		Reason:          "desktop usage cap",
		Failover:        true,
	})
	if err != nil {
		t.Fatalf("SetBackendCooldown failed: %v", err)
	}
	if !cdRes.Changed || cdRes.Route.ActiveBackend != "codex-cli" || !cdRes.BootstrapDelivered {
		t.Fatalf("expected cooldown failover to codex-cli with bootstrap delivered: %+v", cdRes)
	}
	am.mu.Lock()
	bootPrompt := am.deliveries[len(am.deliveries)-1].req.Prompt
	am.mu.Unlock()
	if !strings.Contains(bootPrompt, "You are now the active backend for this agent") {
		t.Fatalf("expected recovery bootstrap prompt, got:\n%s", bootPrompt)
	}

	// 3. All backends in cooldown -> explicit actionable failure notice.
	for _, id := range []string{"codex-cli", "agy-cli", "claude-desktop"} {
		if _, err := r.SetBackendCooldown(ctx, CooldownRequest{Agent: "trinity", Backend: id, DurationSeconds: 600, Reason: "quota_exhausted"}); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := r.deliverWithFailover(ctx, "trinity", "slack.main", nil, localruntime.Request{
		Envelope: localruntime.Envelope{ID: "e-all-down", Text: "hello"},
		Prompt:   "hello",
	}, nil)
	if res.Status != localruntime.Failed || res.Err == nil || !strings.Contains(res.Err.Error(), "all backends for agent") {
		t.Fatalf("expected all-backends-exhausted error, got status=%s err=%v", res.Status, res.Err)
	}
}

func TestFailoverPrefersOnlineOverOfflineDurableQueueAndConcurrentSwitches(t *testing.T) {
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
      - id: codex-cli
        runtime: agentManager
        session: codex-main
        provider: codex
      - id: claude-desktop
        runtime: claudeDesktop
      - id: agy-cli
        runtime: agentManager
        session: agy-main
        provider: antigravity
`
	p := configv2.HostPlatform()
	p.GOOS = "darwin"
	cfg, err := configv2.Parse([]byte(raw), p)
	if err != nil {
		t.Fatal(err)
	}
	am := newMockFailoverAdapter("agentManager", localruntime.Capabilities{Start: true, HardStop: true, PresenceKnown: true})
	desktop := newMockFailoverAdapter("claudeDesktop", localruntime.Capabilities{DurableQueue: true, PresenceKnown: true})
	r := New(cfg, map[string]localruntime.Adapter{
		configv2.RuntimeAgentManager:  am,
		configv2.RuntimeClaudeDesktop: desktop,
	})
	r.retryDelay = 1 * time.Millisecond

	// Primary codex-cli hits quota; slot 2 claude-desktop relay is OFFLINE; slot 3 agy-cli is ONLINE.
	// Auto-failover must prefer online agy-cli over offline claude-desktop!
	am.health["codex-main"] = localruntime.HealthReport{State: localruntime.HealthQuotaExhausted, Reason: "quota_exhausted:limit"}
	desktop.health[""] = localruntime.HealthReport{State: localruntime.HealthUnavailable, Reason: "relay_not_running"}
	desktop.presence[""] = localruntime.Offline

	ctx := context.Background()
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C1", "message_id": "m-pref-1", "text": "prefer online",
	})); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveBackend("trinity").ID; got != "agy-cli" {
		t.Fatalf("expected online agy-cli preferred over offline claude-desktop, got %q", got)
	}

	// Now agy-cli ALSO hits quota -> no online backend left -> pass 2 falls back to offline claude-desktop DurableQueue!
	am.mu.Lock()
	am.health["agy-main"] = localruntime.HealthReport{State: localruntime.HealthQuotaExhausted, Reason: "quota_exhausted:limit"}
	am.mu.Unlock()
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "slack", "chat_id": "C1", "message_id": "m-pref-2", "text": "fallback durable",
	})); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveBackend("trinity").ID; got != "claude-desktop" {
		t.Fatalf("expected fallback to durable claude-desktop when all online backends exhausted, got %q", got)
	}

	// Concurrent deliveries and hot switches must be race-free under -race.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			noBoot := false
			target := "claude-desktop"
			if n%2 == 0 {
				target = "agy-cli"
			}
			_, _ = r.SwitchBackend(ctx, SwitchRequest{Agent: "trinity", Backend: target, Bootstrap: &noBoot})
		}(i)
	}
	wg.Wait()
}
