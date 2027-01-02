package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/secrets"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

const (
	defaultSessionListLimit = 20
	defaultSessionReadLimit = 20
	defaultSessionMaxChars  = 2000
)

// sessionHomeDirFn lets tests inject an isolated home directory without
// mutating global environment variables across parallel checks.
var sessionHomeDirFn = os.UserHomeDir

// sessionNowFn lets tests control relative --since parsing deterministically.
var sessionNowFn = time.Now

type secretRedactionRule struct {
	pattern     *regexp.Regexp
	replacement string
}

var extraSessionSecretRules = []secretRedactionRule{
	{
		pattern:     regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`\bAGE-SECRET-KEY-1[0-9A-Z]{50,}\b`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}\b`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}\b`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`),
		replacement: "[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`(?i)(authorization\s*:\s*bearer\s+)[A-Za-z0-9._~+/-]{16,}=*`),
		replacement: "${1}[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`(?i)(https?://[^\s"'<>]+/(?:v2|v3|rpc|apikey)/)[A-Za-z0-9_-]{20,}`),
		replacement: "${1}[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`(?i)(https?://[^\s"'<>]*(?:alchemy|infura|chainstack|quiknode|quicknode|ankr|drpc|helius|nodereal)[^\s"'<>]*/)[A-Za-z0-9_-]{24,}`),
		replacement: "${1}[redacted]",
	},
	{
		pattern:     regexp.MustCompile(`(?i)\b(api[_-]?key|apikey|secret[_-]?key|client[_-]?secret|private[_-]?key|auth[_-]?token|password|passwd)=([^\s&"'<>]{8,})`),
		replacement: "${1}=[redacted]",
	},
}

// isStandaloneSessionFileRead reports whether args invoke
// `session read|history --file <path>` so direct local transcript inspection
// can run even on hosts without a FractalBot v2 config.yaml.
func isStandaloneSessionFileRead(args []string) bool {
	if len(args) < 3 {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(args[0]), "session") {
		return false
	}
	sub := strings.ToLower(strings.TrimSpace(args[1]))
	if sub != "read" && sub != "history" {
		return false
	}
	for i := 2; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--file" || a == "-file" {
			return i+1 < len(args) && strings.TrimSpace(args[i+1]) != ""
		}
		if strings.HasPrefix(a, "--file=") || strings.HasPrefix(a, "-file=") {
			idx := strings.IndexByte(a, '=')
			return idx >= 0 && strings.TrimSpace(a[idx+1:]) != ""
		}
	}
	return false
}

func runSessionCommand(_ context.Context, cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	if len(args) == 0 {
		logger.Printf("session command requires list or read")
		return 1
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "list":
		return runSessionList(cfg, args[1:], out, logger)
	case "read", "history":
		return runSessionRead(cfg, args[1:], out, logger)
	default:
		logger.Printf("unknown session subcommand: %s (expected list or read)", args[0])
		return 1
	}
}

func runSessionList(cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("session list", flag.ContinueOnError)
	fs.SetOutput(out)
	agentFlag := fs.String("agent", "", "configured agent name (default: agent matching current workspace or sole configured agent)")
	backendFlag := fs.String("backend", "", "filter by backend ID, runtime, or provider (e.g. claude, codex, antigravity, grok)")
	sourceFlag := fs.String("source", "auto", "filter by source: auto, transcript, ledger, or inbox")
	limit := fs.Int("limit", defaultSessionListLimit, "maximum sessions to list (0 for all)")
	asJSON := fs.Bool("json", false, "output structured JSON")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *limit < 0 {
		logger.Printf("--limit must not be negative")
		return 1
	}
	source := strings.ToLower(strings.TrimSpace(*sourceFlag))
	if !isValidSessionSource(source, false) {
		logger.Printf("unsupported --source %q (expected auto, transcript, ledger, or inbox)", *sourceFlag)
		return 1
	}

	agentName, agent, err := resolveSessionAgent(cfg, strings.TrimSpace(*agentFlag))
	if err != nil {
		logger.Printf("%v", err)
		return 1
	}
	activeBackend := readActiveBackendID(cfg, agentName, agent)
	home, _ := sessionHomeDirFn()

	sessions := localruntime.DiscoverAgentSessions(localruntime.SessionDiscoverOptions{
		HomeDir:       home,
		Workspace:     agent.Workspace,
		AgentName:     agentName,
		DataDir:       cfg.DataDir,
		Backends:      buildSessionBackendSpecs(cfg, agentName, agent, activeBackend),
		BackendFilter: strings.TrimSpace(*backendFlag),
		SourceFilter:  source,
		Limit:         *limit,
	})

	if *asJSON {
		return writeSessionJSON(out, logger, map[string]any{
			"status":         "ok",
			"agent":          agentName,
			"workspace":      agent.Workspace,
			"active_backend": activeBackend,
			"count":          len(sessions),
			"sessions":       sessions,
		})
	}

	fmt.Fprintf(out, "Agent %s (workspace=%s, active_backend=%s): %d session(s)\n", agentName, agent.Workspace, activeBackend, len(sessions))
	if len(sessions) == 0 {
		fmt.Fprintln(out, "  (no local sessions found)")
		return 0
	}
	for _, s := range sessions {
		mark := " "
		if s.Active {
			mark = "*"
		}
		meta := s.Source
		if s.BackendID != "" {
			meta += "/" + s.BackendID
		}
		if s.Provider != "" && !strings.Contains(meta, s.Provider) {
			meta += "/" + s.Provider
		}
		fmt.Fprintf(out, "  %s %-36s  %-24s  %8s  %s  %s\n",
			mark,
			s.SessionID,
			meta,
			formatByteSize(s.SizeBytes),
			s.ModTime.UTC().Format(time.RFC3339),
			s.Path,
		)
	}
	return 0
}

func runSessionRead(cfg *configv2.Config, args []string, out io.Writer, logger *log.Logger) int {
	fs := flag.NewFlagSet("session read", flag.ContinueOnError)
	fs.SetOutput(out)
	agentFlag := fs.String("agent", "", "configured agent name (default: agent matching current workspace or sole configured agent)")
	backendFlag := fs.String("backend", "", "backend ID, runtime, or provider (e.g. claude-cli, claude, codex, antigravity, grok)")
	sessionFlag := fs.String("session", "", "session ID (exact, prefix, or substring match)")
	fileFlag := fs.String("file", "", "explicit local transcript JSONL file or inbox directory to read directly")
	sourceFlag := fs.String("source", "auto", "source to read: auto, transcript, ledger, inbox, or handoff")
	limit := fs.Int("limit", defaultSessionReadLimit, "maximum entries to return (0 for all matching entries)")
	head := fs.Bool("head", false, "return the oldest matching entries instead of the most recent")
	compacts := fs.Bool("compacts", false, "show only compaction summaries (e.g. Claude isCompactSummary records)")
	roleFlag := fs.String("role", "all", "filter by role: all (user+assistant), user, assistant, or system")
	includeSystem := fs.Bool("include-system", false, "include system/developer prompt entries when --role is all")
	includeTools := fs.Bool("include-tools", false, "include tool call names")
	searchFlag := fs.String("search", "", "case-insensitive substring filter applied after secret redaction")
	sinceFlag := fs.String("since", "", "include entries at or after this RFC3339 time, date (YYYY-MM-DD), or lookback duration (e.g. 24h, 7d)")
	untilFlag := fs.String("until", "", "include entries at or before this RFC3339 time or date (YYYY-MM-DD)")
	maxChars := fs.Int("max-chars", defaultSessionMaxChars, "maximum characters per entry (0 for untruncated; defaults to 0 when --compacts is set)")
	asJSON := fs.Bool("json", false, "output structured JSON")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	if *limit < 0 {
		logger.Printf("--limit must not be negative")
		return 1
	}
	if *maxChars < 0 {
		logger.Printf("--max-chars must not be negative")
		return 1
	}
	source := strings.ToLower(strings.TrimSpace(*sourceFlag))
	if !isValidSessionSource(source, true) {
		logger.Printf("unsupported --source %q (expected auto, transcript, ledger, inbox, or handoff)", *sourceFlag)
		return 1
	}
	role := strings.ToLower(strings.TrimSpace(*roleFlag))
	if role != "" && role != "all" && role != "user" && role != "assistant" && role != "system" {
		logger.Printf("unsupported --role %q (expected all, user, assistant, or system)", *roleFlag)
		return 1
	}

	now := sessionNowFn().UTC()
	sinceTime, err := parseSessionTimeFlag(*sinceFlag, now, false)
	if err != nil {
		logger.Printf("invalid --since: %v", err)
		return 1
	}
	untilTime, err := parseSessionTimeFlag(*untilFlag, now, true)
	if err != nil {
		logger.Printf("invalid --until: %v", err)
		return 1
	}
	if !sinceTime.IsZero() && !untilTime.IsZero() && sinceTime.After(untilTime) {
		logger.Printf("--since (%s) must not be after --until (%s)", sinceTime.Format(time.RFC3339), untilTime.Format(time.RFC3339))
		return 1
	}

	effectiveMaxChars := *maxChars
	if *compacts && !flagVisited(fs, "max-chars") {
		effectiveMaxChars = 0
	}

	redactFn := buildSessionRedactor(cfg)
	readOpts := localruntime.SessionReadOptions{
		Limit:         *limit,
		Head:          *head,
		OnlyCompacts:  *compacts,
		Role:          role,
		IncludeSystem: *includeSystem,
		IncludeTools:  *includeTools,
		Search:        strings.TrimSpace(*searchFlag),
		Since:         sinceTime,
		Until:         untilTime,
		MaxChars:      effectiveMaxChars,
		Redactor:      redactFn,
	}

	// Direct file override works even without naming an agent.
	if filePath := strings.TrimSpace(*fileFlag); filePath != "" {
		res, readErr := localruntime.ReadSessionTranscript(filePath, readOpts)
		if readErr != nil {
			logger.Printf("failed to read session file %s: %v", filePath, readErr)
			return 1
		}
		return renderSessionReadOutput(out, logger, strings.TrimSpace(*agentFlag), "", res, *asJSON)
	}

	agentName, agent, err := resolveSessionAgent(cfg, strings.TrimSpace(*agentFlag))
	if err != nil {
		logger.Printf("%v", err)
		return 1
	}

	if source == "handoff" {
		return renderSessionHandoff(out, logger, agentName, agent.Workspace, redactFn, *asJSON)
	}

	activeBackend := readActiveBackendID(cfg, agentName, agent)
	home, _ := sessionHomeDirFn()
	sessions := localruntime.DiscoverAgentSessions(localruntime.SessionDiscoverOptions{
		HomeDir:       home,
		Workspace:     agent.Workspace,
		AgentName:     agentName,
		DataDir:       cfg.DataDir,
		Backends:      buildSessionBackendSpecs(cfg, agentName, agent, activeBackend),
		BackendFilter: strings.TrimSpace(*backendFlag),
		SourceFilter:  source,
	})
	if len(sessions) == 0 {
		logger.Printf("no session history found for agent %s (run `fractalbot session list --agent %s` to inspect available sources)", agentName, agentName)
		return 1
	}

	chosen, selectErr := selectSession(sessions, strings.TrimSpace(*sessionFlag), strings.TrimSpace(*backendFlag), activeBackend, source)
	if selectErr != nil {
		logger.Printf("%v", selectErr)
		return 1
	}

	res, readErr := localruntime.ReadSession(chosen, readOpts)
	if readErr != nil {
		logger.Printf("failed to read session %s (%s): %v", chosen.SessionID, chosen.Path, readErr)
		return 1
	}
	return renderSessionReadOutput(out, logger, agentName, chosen.BackendID, res, *asJSON)
}

func renderSessionHandoff(out io.Writer, logger *log.Logger, agentName, workspace string, redact func(string) string, asJSON bool) int {
	jsonPath := filepath.Join(workspace, "memory", "handoff", "last-switch.json")
	mdPath := filepath.Join(workspace, "memory", "handoff", "last-switch.md")

	if raw, err := os.ReadFile(jsonPath); err == nil {
		var rec router.HandoffRecord
		if unmarshalErr := json.Unmarshal(raw, &rec); unmarshalErr == nil {
			redactHandoffRecord(&rec, redact)
			if asJSON {
				return writeSessionJSON(out, logger, map[string]any{
					"status":  "ok",
					"agent":   agentName,
					"source":  "handoff",
					"path":    jsonPath,
					"handoff": rec,
				})
			}
			fmt.Fprintf(out, "Agent %s handoff (%s)\n", agentName, jsonPath)
			fmt.Fprintf(out, "  switch: %s (%s) -> %s (%s) at %s\n", rec.FromBackend, rec.FromRuntime, rec.ToBackend, rec.ToRuntime, rec.SwitchedAt)
			fmt.Fprintf(out, "  reason: %s (%s)\n", rec.Reason, rec.Trigger)
			if rec.PreviousContext.TranscriptPath != "" {
				fmt.Fprintf(out, "  previous_transcript: %s\n", rec.PreviousContext.TranscriptPath)
			}
			if len(rec.PreviousContext.RecentExcerpts) > 0 {
				fmt.Fprintln(out, "  previous_excerpts:")
				for _, ex := range rec.PreviousContext.RecentExcerpts {
					fmt.Fprintf(out, "    - %s\n", ex)
				}
			}
			if len(rec.RecentThreadTurns) > 0 {
				fmt.Fprintf(out, "  recent_thread_turns (%d):\n", len(rec.RecentThreadTurns))
				for _, turn := range rec.RecentThreadTurns {
					fmt.Fprintf(out, "    - [%s] (%s) %s\n", turn.At, turn.Role, turn.Text)
				}
			}
			return 0
		}
	}

	if raw, err := os.ReadFile(mdPath); err == nil {
		text := redact(string(raw))
		if asJSON {
			return writeSessionJSON(out, logger, map[string]any{
				"status":   "ok",
				"agent":    agentName,
				"source":   "handoff",
				"path":     mdPath,
				"markdown": text,
			})
		}
		fmt.Fprint(out, text)
		if !strings.HasSuffix(text, "\n") {
			fmt.Fprintln(out)
		}
		return 0
	}

	logger.Printf("no handoff record found for agent %s in %s", agentName, filepath.Join(workspace, "memory", "handoff"))
	return 1
}

func redactHandoffRecord(rec *router.HandoffRecord, redact func(string) string) {
	if rec == nil || redact == nil {
		return
	}
	rec.Reason = redact(rec.Reason)
	rec.PendingInboundText = redact(rec.PendingInboundText)
	rec.WorkspaceGitStatus = redact(rec.WorkspaceGitStatus)
	rec.PreviousContext.PaneTail = redact(rec.PreviousContext.PaneTail)
	for i := range rec.PreviousContext.RecentExcerpts {
		rec.PreviousContext.RecentExcerpts[i] = redact(rec.PreviousContext.RecentExcerpts[i])
	}
	for i := range rec.RecentThreadTurns {
		rec.RecentThreadTurns[i].Text = redact(rec.RecentThreadTurns[i].Text)
	}
}

func renderSessionReadOutput(out io.Writer, logger *log.Logger, agentName, backendID string, res localruntime.SessionReadResult, asJSON bool) int {
	if asJSON {
		payload := map[string]any{
			"status":        "ok",
			"agent":         agentName,
			"backend":       backendID,
			"provider":      res.Provider,
			"source":        res.Source,
			"session_id":    res.SessionID,
			"path":          res.Path,
			"size_bytes":    res.SizeBytes,
			"total_lines":   res.TotalLines,
			"matched_count": res.MatchedCount,
			"returned":      len(res.Entries),
			"stopped_early": res.StoppedEarly,
			"entries":       res.Entries,
		}
		if res.OversizedLinesSkipped > 0 {
			payload["oversized_lines_skipped"] = res.OversizedLinesSkipped
		}
		return writeSessionJSON(out, logger, payload)
	}

	headerParts := []string{}
	if agentName != "" {
		headerParts = append(headerParts, "agent="+agentName)
	}
	if backendID != "" {
		headerParts = append(headerParts, "backend="+backendID)
	}
	if res.Provider != "" {
		headerParts = append(headerParts, "provider="+res.Provider)
	}
	headerParts = append(headerParts, "source="+res.Source)
	if res.SessionID != "" {
		headerParts = append(headerParts, "session="+res.SessionID)
	}
	fmt.Fprintf(out, "Session (%s)\n", strings.Join(headerParts, ", "))
	extraNote := ""
	if res.OversizedLinesSkipped > 0 {
		extraNote = fmt.Sprintf(", %d oversized skipped", res.OversizedLinesSkipped)
	}
	fmt.Fprintf(out, "Path: %s (%s, %d lines scanned, %d matched, showing %d%s)\n",
		res.Path, formatByteSize(res.SizeBytes), res.TotalLines, res.MatchedCount, len(res.Entries), extraNote)
	if len(res.Entries) == 0 {
		fmt.Fprintln(out, "(no matching entries)")
		return 0
	}
	for _, e := range res.Entries {
		meta := e.Role
		if e.Kind != "" && e.Kind != localruntime.SessionKindMessage {
			meta += "/" + e.Kind
		}
		if e.Channel != "" {
			meta += " " + e.Channel
			if e.ChatID != "" {
				meta += ":" + e.ChatID
			}
			if e.ThreadTS != "" {
				meta += "#" + e.ThreadTS
			}
		}
		ts := e.Timestamp
		if ts == "" {
			ts = "-"
		}
		fmt.Fprintf(out, "\n--- [L%d] %s (%s) ---\n", e.Line, ts, meta)
		if len(e.Tools) > 0 {
			fmt.Fprintf(out, "[tools: %s]\n", strings.Join(e.Tools, ", "))
		}
		if e.Text != "" {
			fmt.Fprintln(out, e.Text)
		}
	}
	return 0
}

func selectSession(sessions []localruntime.SessionInfo, sessionRef, backendFilter, activeBackend, source string) (localruntime.SessionInfo, error) {
	if sessionRef != "" {
		refLower := strings.ToLower(sessionRef)
		// 1. Exact ID match.
		for _, s := range sessions {
			if strings.EqualFold(s.SessionID, sessionRef) {
				return s, nil
			}
		}
		// 2. Prefix match.
		var matches []localruntime.SessionInfo
		for _, s := range sessions {
			if strings.HasPrefix(strings.ToLower(s.SessionID), refLower) {
				matches = append(matches, s)
			}
		}
		// 3. Substring match on ID or filename.
		if len(matches) == 0 {
			for _, s := range sessions {
				if strings.Contains(strings.ToLower(s.SessionID), refLower) ||
					strings.Contains(strings.ToLower(filepath.Base(s.Path)), refLower) {
					matches = append(matches, s)
				}
			}
		}
		if len(matches) == 0 {
			return localruntime.SessionInfo{}, fmt.Errorf("no session matching %q found", sessionRef)
		}
		// Prefer newest match (sessions are already sorted newest-first).
		return matches[0], nil
	}

	if source == "" || source == "auto" {
		// If no backend filter was specified, prefer the active backend's newest transcript.
		if backendFilter == "" && activeBackend != "" {
			for _, s := range sessions {
				if s.Source == localruntime.SessionSourceTranscript && strings.EqualFold(s.BackendID, activeBackend) {
					return s, nil
				}
			}
		}
		// Otherwise prefer newest native transcript, then ledger, then inbox.
		for _, wantSrc := range []string{localruntime.SessionSourceTranscript, localruntime.SessionSourceLedger, localruntime.SessionSourceInbox} {
			for _, s := range sessions {
				if s.Source == wantSrc {
					return s, nil
				}
			}
		}
	}
	return sessions[0], nil
}

func resolveSessionAgent(cfg *configv2.Config, named string) (string, configv2.Agent, error) {
	if cfg == nil || len(cfg.Agents) == 0 {
		return "", configv2.Agent{}, errors.New("no agents configured")
	}
	if named != "" {
		a, ok := cfg.Agents[named]
		if !ok {
			return "", configv2.Agent{}, fmt.Errorf("unknown agent %q (configured: %s)", named, strings.Join(sortedAgentNames(cfg), ", "))
		}
		return named, a, nil
	}
	if cwd, err := os.Getwd(); err == nil {
		cwd = evalPathBestEffort(cwd)
		var matches []string
		for name, a := range cfg.Agents {
			if evalPathBestEffort(a.Workspace) == cwd {
				matches = append(matches, name)
			}
		}
		sort.Strings(matches)
		if len(matches) == 1 {
			return matches[0], cfg.Agents[matches[0]], nil
		}
		if len(matches) > 1 {
			return "", configv2.Agent{}, fmt.Errorf("several agents use this workspace (%s); pass --agent", strings.Join(matches, ", "))
		}
	}
	if len(cfg.Agents) == 1 {
		for name, a := range cfg.Agents {
			return name, a, nil
		}
	}
	return "", configv2.Agent{}, fmt.Errorf("multiple agents configured (%s); pass --agent", strings.Join(sortedAgentNames(cfg), ", "))
}

func sortedAgentNames(cfg *configv2.Config) []string {
	names := make([]string, 0, len(cfg.Agents))
	for name := range cfg.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func evalPathBestEffort(p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}

func readActiveBackendID(cfg *configv2.Config, agentName string, agent configv2.Agent) string {
	if cfg != nil && strings.TrimSpace(cfg.DataDir) != "" {
		if raw, err := os.ReadFile(cfg.Paths().Routes()); err == nil {
			var file struct {
				Agents map[string]struct {
					ActiveBackend string `json:"active_backend"`
				} `json:"agents"`
			}
			if json.Unmarshal(raw, &file) == nil {
				if rec, ok := file.Agents[agentName]; ok && strings.TrimSpace(rec.ActiveBackend) != "" {
					return strings.TrimSpace(rec.ActiveBackend)
				}
			}
		}
	}
	return agent.PrimaryBackend().ID
}

func buildSessionBackendSpecs(cfg *configv2.Config, agentName string, agent configv2.Agent, activeBackend string) []localruntime.SessionBackendSpec {
	backends := agent.EffectiveBackends()
	specs := make([]localruntime.SessionBackendSpec, 0, len(backends))
	for _, b := range backends {
		inbox := ""
		if configv2.IsInboxRuntime(b.Runtime) && cfg != nil && strings.TrimSpace(cfg.DataDir) != "" {
			inbox = cfg.InboxForBackend(agentName, b)
		}
		specs = append(specs, localruntime.SessionBackendSpec{
			ID:       b.ID,
			Runtime:  b.Runtime,
			Provider: b.Provider,
			Session:  b.Session,
			Inbox:    inbox,
			Active:   b.ID != "" && strings.EqualFold(b.ID, activeBackend),
		})
	}
	return specs
}

func buildSessionRedactor(cfg *configv2.Config) func(string) string {
	redactor := secrets.NewRedactor()
	if cfg != nil {
		if resolver, err := secrets.NewResolver(cfg.Secrets, cfg.DataDir, v2CheckOptions().Secrets); err == nil {
			for _, res := range resolver.Resolve(cfg.SecretNames()) {
				if res.Err == nil && res.Value != "" {
					redactor.Add(res.Name, res.Value)
				}
			}
		}
	}
	return func(s string) string {
		if s == "" {
			return s
		}
		out := redactor.Redact(s)
		for _, rule := range extraSessionSecretRules {
			out = rule.pattern.ReplaceAllString(out, rule.replacement)
		}
		return out
	}
}

func parseSessionTimeFlag(raw string, now time.Time, endOfDay bool) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		t = t.UTC()
		if endOfDay {
			return t.Add(24*time.Hour - time.Nanosecond), nil
		}
		return t, nil
	}
	// Support relative day shorthand like "7d" or Go duration like "24h" / "30m".
	if strings.HasSuffix(strings.ToLower(s), "d") && len(s) > 1 {
		if days, err := strconv.Atoi(s[:len(s)-1]); err == nil && days > 0 {
			return now.Add(-time.Duration(days) * 24 * time.Hour).UTC(), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d < 0 {
			return time.Time{}, fmt.Errorf("duration must be positive: %s", raw)
		}
		return now.Add(-d).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp or duration %q (use RFC3339, YYYY-MM-DD, 24h, or 7d)", raw)
}

func isValidSessionSource(source string, allowHandoff bool) bool {
	switch source {
	case "", "auto", localruntime.SessionSourceTranscript, localruntime.SessionSourceLedger, localruntime.SessionSourceInbox:
		return true
	case "handoff":
		return allowHandoff
	default:
		return false
	}
}

func flagVisited(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func formatByteSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func writeSessionJSON(out io.Writer, logger *log.Logger, value any) int {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		logger.Printf("write session output: %v", err)
		return 1
	}
	return 0
}
