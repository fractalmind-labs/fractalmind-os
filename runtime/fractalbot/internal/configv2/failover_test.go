package configv2

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/secrets"
)

func TestBackendsPoolParseNormalizeAndCheck(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "trinity-claw")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "heartbeat.md"), []byte("check okr"), 0o644); err != nil {
		t.Fatal(err)
	}

	raw := `version: 2
dataDir: ` + filepath.Join(home, "data") + `
secrets:
  store: env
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
        cooldownSeconds: 900
      - runtime: agentManager
        session: agy-main
        provider: antigravity
      - runtime: claudeDesktop
      - runtime: codexApp
        session: 01a15669-badd-7c31-b094-660961b49af7
    failover:
      cooldownSeconds: 1800
      transientRetries: 2
      threadLedgerMax: 30
schedules:
  jobs:
    trinity-okr:
      agent: trinity
      cron: "*/30 * * * *"
      skipIfBusy: true
      promptFile: heartbeat.md
`
	p := HostPlatform()
	p.GOOS = "darwin"
	cfg, err := Parse([]byte(raw), p)
	if err != nil {
		t.Fatalf("expected valid pool config, got: %v", err)
	}
	a := cfg.Agents["trinity"]
	if !a.IsMultiBackend() {
		t.Fatalf("expected multi-backend agent")
	}
	backends := a.EffectiveBackends()
	if len(backends) != 4 {
		t.Fatalf("got %d backends, want 4", len(backends))
	}
	if backends[0].ID != "claude-cli" || backends[0].Provider != "claude" {
		t.Fatalf("unexpected backend[0]: %+v", backends[0])
	}
	if backends[1].ID != "agentmanager-antigravity" {
		t.Fatalf("unexpected auto-generated backend[1].ID: %q", backends[1].ID)
	}
	if backends[2].ID != "claudedesktop" || backends[2].Runtime != RuntimeClaudeDesktop {
		t.Fatalf("unexpected backend[2]: %+v", backends[2])
	}
	if got := a.FailoverCooldown(backends[0]); got != 900*time.Second {
		t.Fatalf("backend[0] cooldown=%v, want 900s", got)
	}
	if got := a.FailoverCooldown(backends[1]); got != 1800*time.Second {
		t.Fatalf("backend[1] cooldown=%v, want 1800s", got)
	}
	if got := a.FailoverTransientRetries(); got != 2 {
		t.Fatalf("transientRetries=%d, want 2", got)
	}
	if got := a.FailoverThreadLedgerMax(); got != 30 {
		t.Fatalf("threadLedgerMax=%d, want 30", got)
	}
	// Single relay-backed runtime in pool keeps the standard <dataDir>/inbox/<agent> path.
	if got, want := cfg.InboxForBackend("trinity", backends[2]), cfg.Paths().Inbox("trinity"); got != want {
		t.Fatalf("InboxForBackend=%q, want %q", got, want)
	}
	if found, ok := a.FindBackend("claudeDesktop"); !ok || found.ID != "claudedesktop" {
		t.Fatalf("FindBackend by runtime failed: %+v, %v", found, ok)
	}

	// config check must verify tmux and codex across pool backends and print pool details.
	envVars := map[string]string{
		"FRACTALBOT_SECRET_SLACK_BOT": "xoxb-test",
		"FRACTALBOT_SECRET_SLACK_APP": "xapp-test",
	}
	rep := Check(cfg, CheckOptions{
		Secrets: secrets.Environment{
			GOOS: "darwin",
			LookupEnv: func(k string) (string, bool) {
				v, ok := envVars[k]
				return v, ok
			},
			Exists: func(string) bool { return false },
		},
		LookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
	})
	if !rep.OK() {
		t.Fatalf("expected Check OK, got problems: %v", rep.Problems)
	}
	var buf bytes.Buffer
	rep.Write(&buf)
	out := buf.String()
	for _, want := range []string{"failover pool (4 backends)", "claude-cli", "claudedesktop", "routes "} {
		if !strings.Contains(out, want) {
			t.Fatalf("Check output missing %q:\n%s", want, out)
		}
	}
}

func TestMultipleInboxBackendsIsolateInboxDirectories(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "agent")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `version: 2
dataDir: ` + filepath.Join(home, "data") + `
secrets:
  store: env
channels:
  slack:
    main:
      botToken: secret:slack-bot
      appToken: secret:slack-app
agents:
  dual:
    workspace: ` + ws + `
    channels: [slack.main]
    backends:
      - id: desktop-claude
        runtime: claudeDesktop
      - id: desktop-agy
        runtime: antigravity
        session: 01a15669-badd-7c31-b094-660961b49af7
`
	p := HostPlatform()
	p.GOOS = "darwin"
	cfg, err := Parse([]byte(raw), p)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	b0, b1 := cfg.Agents["dual"].Backends[0], cfg.Agents["dual"].Backends[1]
	in0 := cfg.InboxForBackend("dual", b0)
	in1 := cfg.InboxForBackend("dual", b1)
	if in0 == in1 {
		t.Fatalf("expected isolated inboxes for two relay runtimes, both got %q", in0)
	}
	if !strings.HasSuffix(in0, "dual--desktop-claude") || !strings.HasSuffix(in1, "dual--desktop-agy") {
		t.Fatalf("unexpected inbox paths: %q and %q", in0, in1)
	}
}

func TestBackendsPoolValidationErrors(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "runtime and backends both set",
			yaml: `version: 2
channels:
  slack:
    main: {botToken: secret:b, appToken: secret:a}
agents:
  trinity:
    workspace: ` + ws + `
    runtime: agentManager
    channels: [slack.main]
    backends:
      - id: one
        runtime: agentManager
`,
			want: "set either runtime/session or backends, not both",
		},
		{
			name: "duplicate backend IDs",
			yaml: `version: 2
channels:
  slack:
    main: {botToken: secret:b, appToken: secret:a}
agents:
  trinity:
    workspace: ` + ws + `
    channels: [slack.main]
    backends:
      - id: dup
        runtime: agentManager
      - id: dup
        runtime: claudeDesktop
`,
			want: `duplicate backend ID "dup"`,
		},
		{
			name: "invalid transientRetries",
			yaml: `version: 2
channels:
  slack:
    main: {botToken: secret:b, appToken: secret:a}
agents:
  trinity:
    workspace: ` + ws + `
    channels: [slack.main]
    backends:
      - id: one
        runtime: agentManager
    failover:
      transientRetries: 9
`,
			want: "transientRetries: must be between 0 and 5",
		},
	}
	p := HostPlatform()
	p.GOOS = "darwin"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want containing %q", err, tc.want)
			}
		})
	}
}
