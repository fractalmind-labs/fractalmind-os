package localruntime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClassifyFailureTextQuotaAndResetTime(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		input     string
		wantState HealthState
		wantReset time.Time
	}{
		{
			name:      "claude usage limit with RFC3339",
			input:     "\x1b[31mYou've reached your usage limit. Resets at 2027-01-02T14:30:00Z\x1b[0m",
			wantState: HealthQuotaExhausted,
			wantReset: time.Date(2027, 1, 2, 14, 30, 0, 0, time.UTC),
		},
		{
			name:      "antigravity quota exhausted with relative hours and minutes",
			input:     "Error: You have exhausted your quota. Try again in 2h 15m.",
			wantState: HealthQuotaExhausted,
			wantReset: now.Add(2*time.Hour + 15*time.Minute),
		},
		{
			name:      "codex 429 with retry after seconds",
			input:     "API error: 429 rate_limit_exceeded, retry after 600s",
			wantState: HealthQuotaExhausted,
			wantReset: now.Add(10 * time.Minute),
		},
		{
			name:      "claude weekly limit with date and IANA timezone",
			input:     "You've hit your weekly limit · resets Jan 2 at 11pm (America/Los_Angeles)",
			wantState: HealthQuotaExhausted,
			wantReset: time.Date(2027, 1, 3, 7, 0, 0, 0, time.UTC),
		},
		{
			name:      "clock time reset",
			input:     "Usage limit reached. Resets at 5pm UTC",
			wantState: HealthQuotaExhausted,
			wantReset: time.Date(2027, 1, 2, 17, 0, 0, 0, time.UTC),
		},
		{
			name:      "auth failure",
			input:     "UNAUTHENTICATED: please sign in again",
			wantState: HealthAuthFailed,
		},
		{
			name:      "healthy normal output",
			input:     "Build succeeded. 42 tests passed.",
			wantState: HealthHealthy,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := ClassifyFailureText(tc.input, now)
			if rep.State != tc.wantState {
				t.Fatalf("state=%q, want %q (report=%+v)", rep.State, tc.wantState, rep)
			}
			if !tc.wantReset.IsZero() && !rep.ResetAt.Equal(tc.wantReset) {
				t.Fatalf("resetAt=%v, want %v", rep.ResetAt, tc.wantReset)
			}
		})
	}
}

func TestDiscoverTranscriptAcrossProvidersAndInbox(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "trinity-claw")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Claude Code transcript.
	claudeDir := claudeProjectDir(home, ws)
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeFile := filepath.Join(claudeDir, "11111111-2222-3333-4444-555555555555.jsonl")
	claudeJSONL := strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"Check CloudBank settlement status"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Checked batch 4636, reserve is paused cleanly."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(claudeFile, []byte(claudeJSONL), 0o600); err != nil {
		t.Fatal(err)
	}

	path, excerpts := discoverTranscriptWithHome(home, ws, "agentManager", "claude", "main", "")
	if path != claudeFile {
		t.Fatalf("claude path=%q, want %q", path, claudeFile)
	}
	if len(excerpts) != 2 || !strings.Contains(excerpts[1], "batch 4636") {
		t.Fatalf("unexpected claude excerpts: %v", excerpts)
	}

	// 2. Codex transcript matched by workspace CWD.
	codexDir := filepath.Join(home, ".codex", "sessions", "2027", "01", "02")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	codexFile := filepath.Join(codexDir, "rollout-2027-01-02-aaaa1111-2222-3333-4444-555555555555.jsonl")
	codexJSONL := strings.Join([]string{
		`{"type":"session_meta","payload":{"id":"aaaa1111-2222-3333-4444-555555555555","cwd":"` + ws + `"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Implement failover router"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Started writing configv2 tests"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(codexFile, []byte(codexJSONL), 0o600); err != nil {
		t.Fatal(err)
	}
	path, excerpts = discoverTranscriptWithHome(home, ws, "agentManager", "codex", "codex-main", "")
	if path != codexFile {
		t.Fatalf("codex path=%q, want %q", path, codexFile)
	}
	if len(excerpts) != 2 || !strings.Contains(excerpts[0], "Implement failover router") {
		t.Fatalf("unexpected codex excerpts: %v", excerpts)
	}

	// 3. Antigravity CLI transcript.
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "conv-999", ".system_generated", "logs")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyFile := filepath.Join(agyDir, "transcript.jsonl")
	agyJSONL := `{"source":"USER","content":"Continue verification on Trinity"}` + "\n" +
		`{"source":"MODEL","content":"Verified route switch endpoint."}` + "\n"
	if err := os.WriteFile(agyFile, []byte(agyJSONL), 0o600); err != nil {
		t.Fatal(err)
	}
	path, excerpts = discoverTranscriptWithHome(home, ws, "agentManager", "antigravity", "conv-999", "")
	if path != agyFile {
		t.Fatalf("agy path=%q, want %q", path, agyFile)
	}
	if len(excerpts) != 2 || !strings.Contains(excerpts[1], "Verified route switch endpoint") {
		t.Fatalf("unexpected agy excerpts: %v", excerpts)
	}

	// 4. Claude Desktop without local Code JSONL falls back to inbox/done envelopes.
	inbox := filepath.Join(home, "inbox", "desktop-only")
	doneDir := filepath.Join(inbox, "done")
	if err := os.MkdirAll(doneDir, 0o700); err != nil {
		t.Fatal(err)
	}
	otherWS := filepath.Join(home, "desktop-ws")
	_ = os.MkdirAll(otherWS, 0o755)
	if _, err := WriteInbox(doneDir, Envelope{ID: "e1", Channel: "slack", UserID: "U1", Text: "Resume OKR-62 audit"}, "prompt text"); err != nil {
		t.Fatal(err)
	}
	path, excerpts = discoverTranscriptWithHome(home, otherWS, "claudeDesktop", "", "", inbox)
	if path != "" {
		t.Fatalf("expected empty transcript path for desktop-only ws, got %q", path)
	}
	if len(excerpts) != 1 || !strings.Contains(excerpts[0], "Resume OKR-62 audit") {
		t.Fatalf("unexpected desktop inbox excerpts: %v", excerpts)
	}
}
