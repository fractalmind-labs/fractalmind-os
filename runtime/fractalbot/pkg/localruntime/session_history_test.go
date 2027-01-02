package localruntime

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiscoverAgentSessionsMultiProviderAndSources(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "trinity-claw")
	dataDir := filepath.Join(home, "data")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Claude Code transcript.
	claudeDir := claudeProjectDir(home, ws)
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeFile := filepath.Join(claudeDir, "48b4a615-e3e4-4bf2-853d-77df6086354d.jsonl")
	if err := os.WriteFile(claudeFile, []byte(`{"type":"user","timestamp":"2027-01-01T10:00:00Z","message":{"role":"user","content":"Check mining reserve"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Codex rollout matching workspace CWD + one for another workspace that must be skipped.
	codexDir := filepath.Join(home, ".codex", "sessions", "2027", "01", "02")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	codexFile := filepath.Join(codexDir, "rollout-2027-01-02-codex-1234.jsonl")
	codexContent := `{"type":"session_meta","payload":{"id":"codex-1234","cwd":"` + ws + `"}}` + "\n" +
		`{"type":"response_item","timestamp":"2027-01-02T01:00:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Audit PR 508"}]}}` + "\n"
	if err := os.WriteFile(codexFile, []byte(codexContent), 0o600); err != nil {
		t.Fatal(err)
	}
	otherCodex := filepath.Join(codexDir, "rollout-2027-01-02-other-9999.jsonl")
	if err := os.WriteFile(otherCodex, []byte(`{"type":"session_meta","payload":{"id":"other-9999","cwd":"/somewhere/else"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Antigravity CLI transcript_full.jsonl matching workspace + another workspace that should be filtered out.
	agyMatchDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "agy-match-1", ".system_generated", "logs")
	agyOtherDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "agy-other-2", ".system_generated", "logs")
	if err := os.MkdirAll(agyMatchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agyOtherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyMatchFile := filepath.Join(agyMatchDir, "transcript_full.jsonl")
	agyContent := `{"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2027-01-02T02:00:00Z","content":"Active Workspaces:\n- ` + ws + `"}` + "\n" +
		`{"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2027-01-02T02:01:00Z","content":"Read Claude history"}` + "\n"
	if err := os.WriteFile(agyMatchFile, []byte(agyContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyOtherDir, "transcript_full.jsonl"), []byte(`{"source":"SYSTEM","content":"Active Workspaces:\n- /other/workspace"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. Grok CLI updates.jsonl.
	grokDir := filepath.Join(home, ".grok", "sessions", url.PathEscape(normalizeWorkspacePath(ws)), "grok-sess-1")
	if err := os.MkdirAll(grokDir, 0o755); err != nil {
		t.Fatal(err)
	}
	grokFile := filepath.Join(grokDir, "updates.jsonl")
	if err := os.WriteFile(grokFile, []byte(`{"timestamp":"2027-01-02T03:00:00Z","method":"session/update","params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"ping"}}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 5. Gateway thread ledger.
	ledgerDir := filepath.Join(dataDir, "state", "threads")
	if err := os.MkdirAll(ledgerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ledgerFile := filepath.Join(ledgerDir, "trinity--slack--c0bpxs4cqtg--abcdef123456.jsonl")
	if err := os.WriteFile(ledgerFile, []byte(`{"at":"2027-01-02T03:30:00Z","role":"user","agent":"trinity","channel":"slack","chat_id":"C0BPXS4CQTG","text":"hello ledger"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 6. Inbox done archive.
	inboxDir := filepath.Join(dataDir, "inbox", "trinity")
	doneDir := filepath.Join(inboxDir, "done")
	if err := os.MkdirAll(doneDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteInbox(doneDir, Envelope{ID: "env-1", Channel: "slack", ChatID: "C1", Text: "inbox msg"}, "prompt"); err != nil {
		t.Fatal(err)
	}

	backends := []SessionBackendSpec{
		{ID: "claude-cli", Runtime: "agentManager", Provider: "claude", Session: "main"},
		{ID: "agy-cli", Runtime: "agentManager", Provider: "antigravity", Session: "main-agy", Active: true},
		{ID: "codex-cli", Runtime: "agentManager", Provider: "codex", Session: "codex-main"},
		{ID: "grok-cli", Runtime: "agentManager", Provider: "grok", Session: "grok-main"},
		{ID: "claude-desktop", Runtime: "claudeDesktop", Inbox: inboxDir},
	}

	sessions := DiscoverAgentSessions(SessionDiscoverOptions{
		HomeDir:   home,
		Workspace: ws,
		AgentName: "trinity",
		DataDir:   dataDir,
		Backends:  backends,
	})

	foundPaths := map[string]SessionInfo{}
	for _, s := range sessions {
		foundPaths[canonicalPath(s.Path)] = s
	}
	for _, want := range []string{claudeFile, codexFile, agyMatchFile, grokFile, ledgerFile, doneDir} {
		if _, ok := foundPaths[canonicalPath(want)]; !ok {
			t.Fatalf("expected discovered session %s; got %+v", want, sessions)
		}
	}
	if _, ok := foundPaths[canonicalPath(otherCodex)]; ok {
		t.Fatalf("other workspace codex transcript must not be included")
	}
	if _, ok := foundPaths[canonicalPath(filepath.Join(agyOtherDir, "transcript_full.jsonl"))]; ok {
		t.Fatalf("other workspace antigravity transcript must not be included")
	}
	if !foundPaths[canonicalPath(agyMatchFile)].Active {
		t.Fatalf("expected active backend agy-cli transcript to be marked active")
	}

	// Backend filter narrows cleanly to Claude only.
	claudeOnly := DiscoverAgentSessions(SessionDiscoverOptions{
		HomeDir:       home,
		Workspace:     ws,
		AgentName:     "trinity",
		DataDir:       dataDir,
		Backends:      backends,
		BackendFilter: "claude-cli",
	})
	if len(claudeOnly) != 1 || canonicalPath(claudeOnly[0].Path) != canonicalPath(claudeFile) {
		t.Fatalf("expected only claude transcript, got %+v", claudeOnly)
	}
}

func TestReadSessionTranscriptStreamingLongLinesCompactsAndFilters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude-session.jsonl")

	// Include a >128KB compact summary line (would break default 64KB bufio.Scanner)
	// plus telemetry noise, tool_use, and a fake secret to verify redaction before search.
	bigCompact := "SUMMARY_START " + strings.Repeat("context-item ", 12000) + "TOKEN=xoxb-1234567890-abcdefghij SUMMARY_END"
	lines := []string{
		`{"type":"api-request-blob","data":"` + strings.Repeat("x", 1000) + `"}`,
		`{"type":"user","timestamp":"2027-01-01T01:00:00Z","message":{"role":"user","content":"First turn check"}}`,
		`{"type":"assistant","timestamp":"2027-01-01T01:01:00Z","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash"},{"type":"text","text":"Checked batch 4636"}]}}`,
		`{"type":"user","timestamp":"2027-01-01T02:00:00Z","isCompactSummary":true,"message":{"role":"user","content":"` + bigCompact + `"}}`,
		`{"type":"assistant","timestamp":"2027-01-01T03:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Final answer with xoxb-1234567890-abcdefghij"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	redact := func(s string) string {
		return strings.ReplaceAll(s, "xoxb-1234567890-abcdefghij", "[redacted]")
	}

	// 1. OnlyCompacts reads the >150KB single line cleanly without truncation when MaxChars == 0.
	compRes, err := ReadSessionTranscript(path, SessionReadOptions{
		OnlyCompacts: true,
		MaxChars:     0,
		Redactor:     redact,
	})
	if err != nil {
		t.Fatalf("ReadSessionTranscript compacts failed: %v", err)
	}
	if len(compRes.Entries) != 1 {
		t.Fatalf("got %d compact entries, want 1", len(compRes.Entries))
	}
	e := compRes.Entries[0]
	if e.Kind != SessionKindCompactSummary || !strings.Contains(e.Text, "SUMMARY_END") {
		t.Fatalf("unexpected compact entry: kind=%q len=%d", e.Kind, len(e.Text))
	}
	if strings.Contains(e.Text, "xoxb-1234567890") {
		t.Fatal("compact summary exposed raw secret")
	}

	// 2. Search runs AFTER redaction, so searching for the secret literal matches 0 entries.
	secretSearch, err := ReadSessionTranscript(path, SessionReadOptions{
		Search:   "xoxb-1234567890",
		Redactor: redact,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(secretSearch.Entries) != 0 {
		t.Fatalf("search matched redacted secret: %+v", secretSearch.Entries)
	}

	// 3. Tail ring buffer + IncludeTools + Since filter.
	since := time.Date(2027, 1, 1, 1, 0, 30, 0, time.UTC)
	tailRes, err := ReadSessionTranscript(path, SessionReadOptions{
		Since:        since,
		IncludeTools: true,
		Limit:        2,
		MaxChars:     40,
		Redactor:     redact,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tailRes.MatchedCount != 3 || len(tailRes.Entries) != 2 {
		t.Fatalf("matched=%d len=%d, want matched=3 len=2", tailRes.MatchedCount, len(tailRes.Entries))
	}
	if !tailRes.Entries[0].Truncated || !strings.HasSuffix(tailRes.Entries[0].Text, "…") {
		t.Fatalf("expected truncated compact entry, got %+v", tailRes.Entries[0])
	}
	if !strings.Contains(tailRes.Entries[1].Text, "[redacted]") {
		t.Fatalf("expected redacted final answer, got %+v", tailRes.Entries[1])
	}

	// 4. Head mode stops early.
	headRes, err := ReadSessionTranscript(path, SessionReadOptions{
		Head:         true,
		Limit:        2,
		IncludeTools: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !headRes.StoppedEarly || len(headRes.Entries) != 2 {
		t.Fatalf("head mode: stopped=%t len=%d", headRes.StoppedEarly, len(headRes.Entries))
	}
	if len(headRes.Entries[1].Tools) != 1 || headRes.Entries[1].Tools[0] != "Bash" {
		t.Fatalf("expected Bash tool on entry 1, got %+v", headRes.Entries[1])
	}
}

func TestReadSessionTranscriptAntigravityCodexGrokAndLedger(t *testing.T) {
	dir := t.TempDir()

	// Antigravity: USER_EXPLICIT, MODEL/PLANNER_RESPONSE with tool_calls, MODEL/GENERIC skipped by default, SYSTEM hidden by default.
	agyPath := filepath.Join(dir, "agy.jsonl")
	agyJSONL := strings.Join([]string{
		`{"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2027-01-02T00:00:00Z","content":"System prompt"}`,
		`{"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2027-01-02T00:01:00Z","content":"Inspect session"}`,
		`{"source":"MODEL","type":"GENERIC","created_at":"2027-01-02T00:01:10Z","content":"internal noise"}`,
		`{"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2027-01-02T00:02:00Z","content":"Done checking","tool_calls":[{"name":"run_command"}]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(agyPath, []byte(agyJSONL), 0o600); err != nil {
		t.Fatal(err)
	}

	agyRes, err := ReadSessionTranscript(agyPath, SessionReadOptions{IncludeTools: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(agyRes.Entries) != 2 || agyRes.Entries[0].Role != "user" || agyRes.Entries[1].Role != "assistant" {
		t.Fatalf("unexpected antigravity entries: %+v", agyRes.Entries)
	}

	// Verify DiscoverTranscript excerpt helper also handles USER_EXPLICIT!
	excerpts := extractTranscriptExcerpts(agyPath, 5)
	if len(excerpts) != 2 || !strings.Contains(excerpts[0], "[user] Inspect session") {
		t.Fatalf("unexpected antigravity excerpts: %v", excerpts)
	}

	// Codex: developer message hidden unless IncludeSystem/Role=system, function_call shown with IncludeTools.
	codexPath := filepath.Join(dir, "codex.jsonl")
	codexJSONL := strings.Join([]string{
		`{"type":"response_item","timestamp":"2027-01-02T01:00:00Z","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"Dev instructions"}]}}`,
		`{"type":"response_item","timestamp":"2027-01-02T01:01:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Run tests"}]}}`,
		`{"type":"response_item","timestamp":"2027-01-02T01:02:00Z","payload":{"type":"function_call","name":"exec_command"}}`,
		`{"type":"response_item","timestamp":"2027-01-02T01:03:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"All green"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(codexPath, []byte(codexJSONL), 0o600); err != nil {
		t.Fatal(err)
	}
	codexRes, err := ReadSessionTranscript(codexPath, SessionReadOptions{IncludeTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(codexRes.Entries) != 3 || codexRes.Entries[1].Kind != SessionKindTool || codexRes.Entries[1].Tools[0] != "exec_command" {
		t.Fatalf("unexpected codex entries: %+v", codexRes.Entries)
	}
	codexSys, err := ReadSessionTranscript(codexPath, SessionReadOptions{Role: "system"})
	if err != nil {
		t.Fatal(err)
	}
	if len(codexSys.Entries) != 1 || codexSys.Entries[0].Text != "Dev instructions" {
		t.Fatalf("unexpected codex system entries: %+v", codexSys.Entries)
	}

	// Grok: consecutive message chunks coalesce into full turns.
	grokPath := filepath.Join(dir, "updates.jsonl")
	grokJSONL := strings.Join([]string{
		`{"timestamp":"2027-01-02T02:00:00Z","method":"session/update","params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Hello "}}}}`,
		`{"timestamp":"2027-01-02T02:00:01Z","method":"session/update","params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Grok"}}}}`,
		`{"timestamp":"2027-01-02T02:00:02Z","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","title":"ReadFile"}}}`,
		`{"timestamp":"2027-01-02T02:00:03Z","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hi "}}}}`,
		`{"timestamp":"2027-01-02T02:00:04Z","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"there!"}}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(grokPath, []byte(grokJSONL), 0o600); err != nil {
		t.Fatal(err)
	}
	grokRes, err := ReadSessionTranscript(grokPath, SessionReadOptions{IncludeTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(grokRes.Entries) != 3 || grokRes.Entries[0].Text != "Hello Grok" || grokRes.Entries[1].Tools[0] != "ReadFile" || grokRes.Entries[2].Text != "Hi there!" {
		t.Fatalf("unexpected grok entries: %+v", grokRes.Entries)
	}

	// Gateway thread ledger.
	ledgerPath := filepath.Join(dir, "trinity--slack--c1--abc.jsonl")
	ledgerJSONL := `{"at":"2027-01-02T03:00:00Z","role":"user","agent":"trinity","channel":"slack","chat_id":"C1","thread_ts":"179.1","text":"Status?"}` + "\n" +
		`{"at":"2027-01-02T03:00:05Z","role":"assistant","agent":"trinity","backend_id":"agy-cli","channel":"slack","chat_id":"C1","thread_ts":"179.1","text":"Online"}` + "\n"
	if err := os.WriteFile(ledgerPath, []byte(ledgerJSONL), 0o600); err != nil {
		t.Fatal(err)
	}
	ledgerRes, err := ReadSessionTranscript(ledgerPath, SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ledgerRes.Source != SessionSourceLedger || len(ledgerRes.Entries) != 2 || ledgerRes.Entries[1].BackendID != "agy-cli" {
		t.Fatalf("unexpected ledger result: %+v", ledgerRes)
	}
}

func TestListAntigravitySessionsStrictWorkspaceIsolation(t *testing.T) {
	home := t.TempDir()
	wsA := filepath.Join(home, "ws-a")
	wsB := filepath.Join(home, "ws-b")
	if err := os.MkdirAll(wsA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsB, 0o755); err != nil {
		t.Fatal(err)
	}

	// Only ws-b has an Antigravity transcript; ws-a has none.
	agyBDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "private-ws-b", ".system_generated", "logs")
	if err := os.MkdirAll(agyBDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agyBContent := `{"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2027-01-02T00:00:00Z","content":"Active Workspaces:\n- ` + wsB + `"}` + "\n" +
		`{"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2027-01-02T00:01:00Z","content":"ws-b secret conversation"}` + "\n"
	if err := os.WriteFile(filepath.Join(agyBDir, "transcript_full.jsonl"), []byte(agyBContent), 0o600); err != nil {
		t.Fatal(err)
	}

	sessionsA := DiscoverAgentSessions(SessionDiscoverOptions{
		HomeDir:   home,
		Workspace: wsA,
		AgentName: "agent_a",
		Backends: []SessionBackendSpec{
			{ID: "agy-cli", Runtime: "agentManager", Provider: "antigravity", Session: "main-agy", Active: true},
		},
	})
	if len(sessionsA) != 0 {
		t.Fatalf("ws-a must not receive ws-b Antigravity sessions, got: %+v", sessionsA)
	}
}

func TestShouldFastSkipLineDoesNotDropNestedTypes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested-type.jsonl")
	lines := []string{
		// Top-level telemetry record: MUST be skipped.
		`{"type":"attachment","data":"telemetry noise"}`,
		// Valid Claude user message whose content starts with a nested {"type":"attachment",...} block
		// inside the first 256 bytes: MUST NOT be skipped!
		`{"message":{"role":"user","content":[{"type":"attachment","name":"doc.txt"},{"type":"text","text":"Keep nested attachment turn"}]},"type":"user","timestamp":"2027-01-02T01:00:00Z"}`,
		// Valid Claude assistant message with nested {"type":"progress",...} before text: MUST NOT be skipped!
		`{"message":{"role":"assistant","content":[{"type":"progress","pct":50},{"type":"text","text":"Keep nested progress turn"}]},"type":"assistant","timestamp":"2027-01-02T01:01:00Z"}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ReadSessionTranscript(path, SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(res.Entries), res.Entries)
	}
	if res.Entries[0].Text != "Keep nested attachment turn" || res.Entries[1].Text != "Keep nested progress turn" {
		t.Fatalf("unexpected entries: %+v", res.Entries)
	}
}

func TestAntigravityIncludeToolsSkipsGenericRawOutput(t *testing.T) {
	dir := t.TempDir()
	agyPath := filepath.Join(dir, "transcript_full.jsonl")
	agyJSONL := strings.Join([]string{
		`{"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2027-01-02T00:01:00Z","content":"Run unit tests"}`,
		`{"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2027-01-02T00:01:05Z","content":"","tool_calls":[{"name":"run_command"}]}`,
		`{"source":"MODEL","type":"GENERIC","created_at":"2027-01-02T00:01:10Z","content":"RAW HUGE TOOL STDOUT BLOB SHOULD NOT APPEAR"}`,
		`{"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2027-01-02T00:01:20Z","content":"All tests passed.","tool_calls":[{"name":"read_file"}]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(agyPath, []byte(agyJSONL), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := ReadSessionTranscript(agyPath, SessionReadOptions{IncludeTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 3 {
		t.Fatalf("expected 3 entries (excluding MODEL/GENERIC), got %d: %+v", len(res.Entries), res.Entries)
	}
	for _, e := range res.Entries {
		if strings.Contains(e.Text, "RAW HUGE TOOL STDOUT") {
			t.Fatalf("MODEL/GENERIC raw tool output leaked into entries: %+v", e)
		}
	}
	if res.Entries[1].Kind != SessionKindTool || len(res.Entries[1].Tools) != 1 || res.Entries[1].Tools[0] != "run_command" {
		t.Fatalf("expected tool-only PLANNER_RESPONSE entry, got %+v", res.Entries[1])
	}
	if res.Entries[2].Text != "All tests passed." || len(res.Entries[2].Tools) != 1 || res.Entries[2].Tools[0] != "read_file" {
		t.Fatalf("expected text+tool PLANNER_RESPONSE entry, got %+v", res.Entries[2])
	}
}

func TestReadSessionTranscriptSkipsOversizedLineSafely(t *testing.T) {
	origMax := maxTranscriptLineBytes
	maxTranscriptLineBytes = 512
	t.Cleanup(func() { maxTranscriptLineBytes = origMax })

	dir := t.TempDir()
	path := filepath.Join(dir, "oversized.jsonl")
	lines := []string{
		`{"type":"user","timestamp":"2027-01-02T01:00:00Z","message":{"role":"user","content":"Before huge line"}}`,
		`{"type":"user","timestamp":"2027-01-02T01:01:00Z","message":{"role":"user","content":"` + strings.Repeat("Z", 2048) + `"}}`,
		`{"type":"assistant","timestamp":"2027-01-02T01:02:00Z","message":{"role":"assistant","content":"After huge line"}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ReadSessionTranscript(path, SessionReadOptions{})
	if err != nil {
		t.Fatalf("ReadSessionTranscript failed: %v", err)
	}
	if res.OversizedLinesSkipped != 1 {
		t.Fatalf("OversizedLinesSkipped=%d, want 1", res.OversizedLinesSkipped)
	}
	if len(res.Entries) != 2 || res.Entries[0].Text != "Before huge line" || res.Entries[1].Text != "After huge line" {
		t.Fatalf("unexpected entries around oversized line: %+v", res.Entries)
	}
}

func TestDiscoverAgentManagerSessionsPropagatesBackendIDAndActive(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(home, "trinity-claw")
	amDir := filepath.Join(ws, ".claude", "state", "agent-manager")
	if err := os.MkdirAll(amDir, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeDir := claudeProjectDir(home, ws)
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(claudeDir, "shared-claude.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	histLine := `{"agent_id":"main-2","provider":"claude-code","transcript_path":"` + transcript + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(amDir, "session-history.jsonl"), []byte(histLine), 0o600); err != nil {
		t.Fatal(err)
	}

	// Two backends share provider "claude"; the second one (claude-b) is active.
	sessions := DiscoverAgentSessions(SessionDiscoverOptions{
		HomeDir:   home,
		Workspace: ws,
		AgentName: "trinity",
		Backends: []SessionBackendSpec{
			{ID: "claude-a", Runtime: "agentManager", Provider: "claude", Session: "main-1", Active: false},
			{ID: "claude-b", Runtime: "agentManager", Provider: "claude", Session: "main-2", Active: true},
		},
	})
	if len(sessions) != 1 {
		t.Fatalf("expected 1 deduplicated session, got %+v", sessions)
	}
	if sessions[0].BackendID != "claude-b" || !sessions[0].Active {
		t.Fatalf("expected active backend claude-b to win, got %+v", sessions[0])
	}
}
