package localruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	healthTailLines       = 30
	handoffPaneLines      = 60
	maxHandoffPaneBytes   = 4096
	maxTranscriptExcerpts = 8
	maxExcerptChars       = 280
	maxTranscriptScanSize = 512 * 1024
)

// CheckHealth inspects the agent-manager status and recent pane output for
// quota exhaustion or authentication errors.
func (a AgentManager) CheckHealth(ctx context.Context, target Target) HealthReport {
	session := strings.TrimSpace(target.Session)
	if session == "" {
		return HealthReport{State: HealthUnavailable, Reason: "missing_session"}
	}
	statusCtx, cancel := context.WithTimeout(ctx, defaultLifecycleTimeout)
	defer cancel()
	out, err := a.run(statusCtx, target, "", "status", session)
	if err != nil {
		classified := ClassifyFailureText(err.Error(), time.Now().UTC())
		if classified.NeedsFailover() {
			return classified
		}
		return HealthReport{State: HealthUnavailable, Reason: "status_failed", Detail: err.Error()}
	}
	if !statusRunning(out) {
		return HealthReport{State: HealthUnavailable, Reason: "session_not_running"}
	}
	if classified := ClassifyFailureText(out, time.Now().UTC()); classified.NeedsFailover() {
		return classified
	}
	monCtx, monCancel := context.WithTimeout(ctx, defaultLifecycleTimeout)
	defer monCancel()
	if tail, monErr := a.run(monCtx, target, "", "monitor", session, "--lines", "40"); monErr == nil && strings.TrimSpace(tail) != "" {
		recent := TailLines(tail, healthTailLines)
		if classified := ClassifyFailureText(recent, time.Now().UTC()); classified.NeedsFailover() {
			return classified
		}
	}
	return HealthReport{State: HealthHealthy}
}

// Quiesce stops a running agent-manager tmux session so the outgoing CLI
// cannot keep writing to the workspace after failover.
func (a AgentManager) Quiesce(ctx context.Context, target Target) error {
	if a.Presence(ctx, target) != Online {
		return nil
	}
	return a.Stop(ctx, target)
}

// ExportContext captures a bounded pane tail and resolves the latest native CLI
// transcript file for the agent-manager target.
func (a AgentManager) ExportContext(ctx context.Context, target Target) (ContextSnapshot, error) {
	snap := ContextSnapshot{
		Runtime:    a.Name(),
		BackendID:  target.BackendID,
		Provider:   target.Provider,
		Session:    target.Session,
		CapturedAt: time.Now().UTC().Format(time.RFC3339),
	}
	monCtx, cancel := context.WithTimeout(ctx, defaultLifecycleTimeout)
	defer cancel()
	if tail, err := a.run(monCtx, target, "", "monitor", target.Session, "--lines", "60"); err == nil && strings.TrimSpace(tail) != "" {
		cleaned := strings.TrimSpace(StripANSI(TailLines(tail, handoffPaneLines)))
		if len(cleaned) > maxHandoffPaneBytes {
			cleaned = cleaned[len(cleaned)-maxHandoffPaneBytes:]
		}
		snap.PaneTail = cleaned
	}
	path, excerpts := DiscoverTranscript(target.Workspace, a.Name(), target.Provider, target.Session, target.Inbox)
	snap.TranscriptPath = path
	snap.RecentExcerpts = excerpts
	return snap, nil
}

// CheckHealth reports whether a live Claude Desktop relay consumes the inbox.
func (c ClaudeDesktop) CheckHealth(ctx context.Context, target Target) HealthReport {
	if c.Presence(ctx, target) == Online {
		return HealthReport{State: HealthHealthy}
	}
	return HealthReport{State: HealthUnavailable, Reason: "relay_not_running"}
}

// ExportContext reads recent delivered envelopes from the Claude Desktop inbox
// and checks for a local Claude Code workspace transcript if present.
func (c ClaudeDesktop) ExportContext(_ context.Context, target Target) (ContextSnapshot, error) {
	path, excerpts := DiscoverTranscript(target.Workspace, c.Name(), target.Provider, target.Session, target.Inbox)
	return ContextSnapshot{
		Runtime:        c.Name(),
		BackendID:      target.BackendID,
		Provider:       target.Provider,
		Session:        target.Session,
		TranscriptPath: path,
		RecentExcerpts: excerpts,
		CapturedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// CheckHealth reports whether a live Antigravity relay consumes the inbox.
func (a Antigravity) CheckHealth(ctx context.Context, target Target) HealthReport {
	if a.Presence(ctx, target) == Online {
		return HealthReport{State: HealthHealthy}
	}
	return HealthReport{State: HealthUnavailable, Reason: "relay_not_running"}
}

// ExportContext reads recent Antigravity transcript or delivered inbox items.
func (a Antigravity) ExportContext(_ context.Context, target Target) (ContextSnapshot, error) {
	path, excerpts := DiscoverTranscript(target.Workspace, a.Name(), target.Provider, target.Session, target.Inbox)
	return ContextSnapshot{
		Runtime:        a.Name(),
		BackendID:      target.BackendID,
		Provider:       target.Provider,
		Session:        target.Session,
		TranscriptPath: path,
		RecentExcerpts: excerpts,
		CapturedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// CheckHealth reports whether a live Gemini App relay consumes the inbox.
func (g GeminiApp) CheckHealth(ctx context.Context, target Target) HealthReport {
	if g.Presence(ctx, target) == Online {
		return HealthReport{State: HealthHealthy}
	}
	return HealthReport{State: HealthUnavailable, Reason: "relay_not_running"}
}

// ExportContext reads recent delivered envelopes from the Gemini App inbox.
func (g GeminiApp) ExportContext(_ context.Context, target Target) (ContextSnapshot, error) {
	path, excerpts := DiscoverTranscript(target.Workspace, g.Name(), target.Provider, target.Session, target.Inbox)
	return ContextSnapshot{
		Runtime:        g.Name(),
		BackendID:      target.BackendID,
		Provider:       target.Provider,
		Session:        target.Session,
		TranscriptPath: path,
		RecentExcerpts: excerpts,
		CapturedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// CheckHealth reports Unknown for CodexApp because its queue accepts durably.
func (CodexApp) CheckHealth(context.Context, Target) HealthReport {
	return HealthReport{State: HealthUnknown}
}

// ExportContext locates the Codex session rollout JSONL matching target.Session.
func (c CodexApp) ExportContext(_ context.Context, target Target) (ContextSnapshot, error) {
	path, excerpts := DiscoverTranscript(target.Workspace, c.Name(), "codex", target.Session, target.Inbox)
	return ContextSnapshot{
		Runtime:        c.Name(),
		BackendID:      target.BackendID,
		Provider:       "codex",
		Session:        target.Session,
		TranscriptPath: path,
		RecentExcerpts: excerpts,
		CapturedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// CheckHealth translates DeepSeekHarness presence into a HealthReport.
func (d DeepSeekHarness) CheckHealth(ctx context.Context, target Target) HealthReport {
	switch d.Presence(ctx, target) {
	case Online:
		return HealthReport{State: HealthHealthy}
	case Degraded:
		return HealthReport{State: HealthTransient, Reason: "bridge_degraded"}
	default:
		return HealthReport{State: HealthUnavailable, Reason: "bridge_offline"}
	}
}

// DiscoverTranscript locates the most relevant local transcript file and
// bounded recent conversation excerpts for a runtime/provider target.
// It is strictly read-only and never fails the caller.
func DiscoverTranscript(workspace, runtimeName, provider, session, inbox string) (string, []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return discoverTranscriptWithHome(home, workspace, runtimeName, provider, session, inbox)
}

func discoverTranscriptWithHome(home, workspace, runtimeName, provider, session, inbox string) (string, []string) {
	normProvider := strings.ToLower(strings.TrimSpace(provider))
	if normProvider == "" {
		switch runtimeName {
		case "claudeDesktop":
			normProvider = "claude"
		case "codexApp":
			normProvider = "codex"
		case "antigravity":
			normProvider = "antigravity"
		}
	}

	// 1. Check agent-manager's session-history.jsonl or provider-sessions state.
	if workspace != "" {
		if path := findAgentManagerRecordedTranscript(home, workspace, normProvider, session); path != "" {
			return path, extractTranscriptExcerpts(path, maxTranscriptExcerpts)
		}
	}

	// 2. Check native provider session directories.
	var transcriptPath string
	switch normProvider {
	case "claude", "claude-code", "claude-desktop":
		transcriptPath = findNewestClaudeTranscript(home, workspace)
	case "codex":
		transcriptPath = findNewestCodexTranscript(home, workspace, session)
	case "antigravity", "agy":
		transcriptPath = findNewestAntigravityTranscript(home, session)
	default:
		// Best-effort discovery across the three common CLI stores by mtime.
		transcriptPath = newestExistingPath(
			findNewestClaudeTranscript(home, workspace),
			findNewestCodexTranscript(home, workspace, session),
			findNewestAntigravityTranscript(home, session),
		)
	}

	var excerpts []string
	if transcriptPath != "" {
		excerpts = extractTranscriptExcerpts(transcriptPath, maxTranscriptExcerpts)
	}
	// 3. For inbox-backed runtimes (including Claude Desktop Chat/Cowork mode
	// without local Code JSONL), fall back to recently delivered inbox envelopes.
	if len(excerpts) == 0 && strings.TrimSpace(inbox) != "" {
		excerpts = readRecentInboxDoneExcerpts(inbox, maxTranscriptExcerpts)
	}
	return transcriptPath, excerpts
}

func findAgentManagerRecordedTranscript(home, workspace, provider, session string) string {
	// Check .claude/state/agent-manager/session-history.jsonl newest matching entry.
	histPath := filepath.Join(workspace, ".claude", "state", "agent-manager", "session-history.jsonl")
	if data, err := os.ReadFile(histPath); err == nil {
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			var rec struct {
				AgentID        string `json:"agent_id"`
				Provider       string `json:"provider"`
				TranscriptPath string `json:"transcript_path"`
			}
			if json.Unmarshal([]byte(lines[i]), &rec) != nil {
				continue
			}
			if session != "" && rec.AgentID != "" && !strings.EqualFold(rec.AgentID, session) {
				continue
			}
			if provider != "" && rec.Provider != "" && !providerMatches(rec.Provider, provider) {
				continue
			}
			if p := strings.TrimSpace(rec.TranscriptPath); p != "" {
				if info, statErr := os.Stat(p); statErr == nil && info.Mode().IsRegular() {
					return p
				}
			}
		}
	}

	// Check .claude/state/agent-manager/provider-sessions/<provider>/<session>.json.
	if session == "" {
		return ""
	}
	stateRoot := filepath.Join(workspace, ".claude", "state", "agent-manager", "provider-sessions")
	candidates := providerStateDirs(provider)
	for _, pdir := range candidates {
		path := filepath.Join(stateRoot, pdir, session+".json")
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var rec struct {
			Provider  string `json:"provider"`
			SessionID string `json:"session_id"`
			CWD       string `json:"cwd"`
		}
		if json.Unmarshal(raw, &rec) != nil || strings.TrimSpace(rec.SessionID) == "" {
			continue
		}
		cwd := strings.TrimSpace(rec.CWD)
		if cwd == "" {
			cwd = workspace
		}
		switch strings.ToLower(rec.Provider) {
		case "claude", "claude-code":
			p := filepath.Join(claudeProjectDir(home, cwd), rec.SessionID+".jsonl")
			if fileExists(p) {
				return p
			}
		case "codex":
			if p := findNewestCodexTranscript(home, cwd, rec.SessionID); p != "" {
				return p
			}
		case "antigravity":
			if p := findNewestAntigravityTranscript(home, rec.SessionID); p != "" {
				return p
			}
		}
	}
	return ""
}

func providerMatches(recorded, wanted string) bool {
	r := strings.ToLower(strings.TrimSpace(recorded))
	w := strings.ToLower(strings.TrimSpace(wanted))
	if r == w {
		return true
	}
	if (r == "claude" || r == "claude-code") && (w == "claude" || w == "claude-code" || w == "claude-desktop") {
		return true
	}
	if (r == "antigravity" || r == "agy") && (w == "antigravity" || w == "agy") {
		return true
	}
	return false
}

func providerStateDirs(provider string) []string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "claude", "claude-code", "claude-desktop":
		return []string{"claude-code", "claude"}
	case "codex":
		return []string{"codex"}
	case "antigravity", "agy":
		return []string{"antigravity"}
	default:
		return []string{"claude-code", "claude", "codex", "antigravity"}
	}
}

func claudeProjectDir(home, workspace string) string {
	if home == "" || strings.TrimSpace(workspace) == "" {
		return ""
	}
	cleaned := filepath.Clean(workspace)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	}
	folder := "-" + strings.ReplaceAll(strings.TrimLeft(cleaned, "/"), "/", "-")
	return filepath.Join(home, ".claude", "projects", folder)
}

func findNewestClaudeTranscript(home, workspace string) string {
	dir := claudeProjectDir(home, workspace)
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var best string
	var bestTime time.Time
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".jsonl" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.ModTime().After(bestTime) {
			bestTime = info.ModTime()
			best = filepath.Join(dir, entry.Name())
		}
	}
	return best
}

func findNewestCodexTranscript(home, workspace, session string) string {
	if home == "" {
		return ""
	}
	root := filepath.Join(home, ".codex", "sessions")
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return ""
	}
	normWS := ""
	if strings.TrimSpace(workspace) != "" {
		normWS = filepath.Clean(workspace)
		if resolved, err := filepath.EvalSymlinks(normWS); err == nil {
			normWS = resolved
		}
	}
	type candidate struct {
		path    string
		modTime time.Time
	}
	var all []candidate
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || filepath.Ext(p) != ".jsonl" {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		if session != "" && strings.Contains(d.Name(), session) {
			all = append(all, candidate{path: p, modTime: fi.ModTime().Add(365 * 24 * time.Hour)})
			return nil
		}
		all = append(all, candidate{path: p, modTime: fi.ModTime()})
		return nil
	})
	sort.Slice(all, func(i, j int) bool { return all[i].modTime.After(all[j].modTime) })
	// Limit metadata reads to the 30 newest files.
	limit := len(all)
	if limit > 30 {
		limit = 30
	}
	for i := 0; i < limit; i++ {
		if session != "" && strings.Contains(filepath.Base(all[i].path), session) {
			return all[i].path
		}
		if normWS == "" {
			return all[i].path
		}
		if codexSessionMatchesCWD(all[i].path, normWS) {
			return all[i].path
		}
	}
	return ""
}

func codexSessionMatchesCWD(jsonlPath, wantCWD string) bool {
	f, err := os.Open(jsonlPath)
	if err != nil {
		return false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for i := 0; i < 15 && scanner.Scan(); i++ {
		var row struct {
			Type    string `json:"type"`
			Payload struct {
				CWD string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			continue
		}
		if row.Type == "session_meta" && strings.TrimSpace(row.Payload.CWD) != "" {
			got := filepath.Clean(row.Payload.CWD)
			if resolved, err := filepath.EvalSymlinks(got); err == nil {
				got = resolved
			}
			return got == wantCWD
		}
	}
	return false
}

func findNewestAntigravityTranscript(home, session string) string {
	if home == "" {
		return ""
	}
	root := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	if session != "" {
		if direct := antigravityTranscriptInDir(filepath.Join(root, session), false); direct != "" {
			return direct
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var best string
	var bestTime time.Time
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := antigravityTranscriptInDir(filepath.Join(root, entry.Name()), false)
		if candidate == "" {
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.ModTime().After(bestTime) {
			bestTime = info.ModTime()
			best = candidate
		}
	}
	return best
}

func antigravityTranscriptInDir(brainDir string, preferFull bool) string {
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	names := []string{"transcript.jsonl", "transcript_full.jsonl"}
	if preferFull {
		names = []string{"transcript_full.jsonl", "transcript.jsonl"}
	}
	for _, name := range names {
		p := filepath.Join(logsDir, name)
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func newestExistingPath(paths ...string) string {
	var best string
	var bestTime time.Time
	for _, p := range paths {
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.ModTime().After(bestTime) {
			bestTime = info.ModTime()
			best = p
		}
	}
	return best
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// extractTranscriptExcerpts reads the tail of a JSONL session transcript and
// extracts up to maxItems short user/assistant message summaries.
func extractTranscriptExcerpts(path string, maxItems int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	if info.Size() > maxTranscriptScanSize {
		_, _ = f.Seek(info.Size()-maxTranscriptScanSize, io.SeekStart)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTranscriptScanSize))
	if err != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if info.Size() > maxTranscriptScanSize && len(lines) > 1 {
		lines = lines[1:] // drop truncated first line
	}
	var excerpts []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if summary := parseTranscriptLineSummary(line); summary != "" {
			excerpts = append(excerpts, summary)
		}
	}
	if len(excerpts) > maxItems {
		excerpts = excerpts[len(excerpts)-maxItems:]
	}
	return excerpts
}

func parseTranscriptLineSummary(line string) string {
	var raw map[string]any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return ""
	}
	// Claude JSONL: {"type":"user"|"assistant","message":{"role":"...","content":"..."|[...]}}
	if msg, ok := raw["message"].(map[string]any); ok {
		role, _ := msg["role"].(string)
		if role == "user" || role == "assistant" {
			if text := extractContentText(msg["content"]); text != "" {
				return formatExcerpt(role, text)
			}
		}
	}
	// Codex JSONL: {"type":"response_item","payload":{"type":"message","role":"user"|"assistant","content":[...]}}
	if payload, ok := raw["payload"].(map[string]any); ok {
		role, _ := payload["role"].(string)
		if role == "user" || role == "assistant" {
			if text := extractContentText(payload["content"]); text != "" {
				return formatExcerpt(role, text)
			}
		}
	}
	// Antigravity transcript.jsonl: {"source":"USER"|"USER_EXPLICIT"|"MODEL","type":"USER_INPUT"|"PLANNER_RESPONSE","content":"..."}
	if src, ok := raw["source"].(string); ok {
		lower := strings.ToLower(strings.TrimSpace(src))
		typ, _ := raw["type"].(string)
		isUser := lower == "user" || strings.HasPrefix(lower, "user_")
		isModel := lower == "model" || lower == "assistant"
		if isUser || (isModel && !strings.EqualFold(strings.TrimSpace(typ), "generic")) {
			role := "user"
			if !isUser {
				role = "assistant"
			}
			if text := extractContentText(raw["content"]); text != "" {
				return formatExcerpt(role, text)
			}
		}
	}
	return ""
}

func extractContentText(v any) string {
	switch c := v.(type) {
	case string:
		return strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := m["type"].(string)
			if typ != "" && typ != "text" && typ != "input_text" && typ != "output_text" {
				continue
			}
			if t, ok := m["text"].(string); ok && strings.TrimSpace(t) != "" {
				parts = append(parts, strings.TrimSpace(t))
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func formatExcerpt(role, text string) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) > maxExcerptChars {
		collapsed = string(runes[:maxExcerptChars]) + "…"
	}
	return "[" + role + "] " + collapsed
}

func readRecentInboxDoneExcerpts(inbox string, maxItems int) []string {
	doneDir := filepath.Join(inbox, relayDoneDir)
	entries, err := os.ReadDir(doneDir)
	if err != nil {
		return nil
	}
	type item struct {
		path    string
		modTime time.Time
	}
	var files []item
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, item{path: filepath.Join(doneDir, entry.Name()), modTime: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	if len(files) > maxItems {
		files = files[len(files)-maxItems:]
	}
	var out []string
	for _, f := range files {
		env, _, err := ReadInboxFile(f.path)
		if err != nil || strings.TrimSpace(env.Text) == "" {
			continue
		}
		who := env.Channel
		if env.Username != "" {
			who += "/" + env.Username
		} else if env.UserID != "" {
			who += "/" + env.UserID
		}
		out = append(out, formatExcerpt("inbox:"+who, env.Text))
	}
	return out
}
