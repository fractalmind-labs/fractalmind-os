package localruntime

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Session source types returned by DiscoverAgentSessions and ReadSession.
const (
	SessionSourceTranscript = "transcript"
	SessionSourceLedger     = "ledger"
	SessionSourceInbox      = "inbox"
)

// SessionEntry kinds.
const (
	SessionKindMessage        = "message"
	SessionKindCompactSummary = "compact_summary"
	SessionKindTool           = "tool"
)

// SessionBackendSpec describes one configured backend of an agent for
// read-only session discovery.
type SessionBackendSpec struct {
	ID       string
	Runtime  string
	Provider string
	Session  string
	Inbox    string
	Active   bool
}

// SessionDiscoverOptions configures read-only discovery of an agent's
// historical sessions across native CLI transcripts, gateway thread ledgers,
// and durable inbox archives.
type SessionDiscoverOptions struct {
	HomeDir       string
	Workspace     string
	AgentName     string
	DataDir       string
	Backends      []SessionBackendSpec
	BackendFilter string
	SourceFilter  string // "" | "auto" | "transcript" | "ledger" | "inbox"
	Limit         int
}

// SessionInfo describes one discovered session history source on disk.
type SessionInfo struct {
	SessionID string    `json:"session_id"`
	Provider  string    `json:"provider,omitempty"`
	BackendID string    `json:"backend_id,omitempty"`
	Runtime   string    `json:"runtime,omitempty"`
	Source    string    `json:"source"` // transcript | ledger | inbox
	Origin    string    `json:"origin,omitempty"`
	Path      string    `json:"path"`
	SizeBytes int64     `json:"size_bytes"`
	ModTime   time.Time `json:"mod_time"`
	Active    bool      `json:"active,omitempty"`
}

// SessionEntry is one normalized conversation turn, compaction summary, or
// tool call extracted from a session history file.
type SessionEntry struct {
	Line      int      `json:"line,omitempty"`
	Timestamp string   `json:"timestamp,omitempty"`
	Role      string   `json:"role"` // user | assistant | system
	Kind      string   `json:"kind"` // message | compact_summary | tool
	Provider  string   `json:"provider,omitempty"`
	Channel   string   `json:"channel,omitempty"`
	ChatID    string   `json:"chat_id,omitempty"`
	ThreadTS  string   `json:"thread_ts,omitempty"`
	BackendID string   `json:"backend_id,omitempty"`
	Text      string   `json:"text"`
	Tools     []string `json:"tools,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// SessionReadOptions controls streaming reads and filtering over a session
// history source.
type SessionReadOptions struct {
	Limit         int
	Head          bool
	OnlyCompacts  bool
	Role          string // "" | "all" | "user" | "assistant" | "system"
	IncludeSystem bool
	IncludeTools  bool
	Search        string
	Since         time.Time
	Until         time.Time
	MaxChars      int // 0 = no truncation
	Redactor      func(string) string
}

// maxTranscriptLineBytes bounds memory per single JSONL line to prevent OOM
// on malformed files without newlines while comfortably supporting multi-MB
// compaction summaries. Tests may override this value.
var maxTranscriptLineBytes = 64 << 20

// SessionReadResult holds metadata and matching entries from a session read.
type SessionReadResult struct {
	Path                  string         `json:"path"`
	Provider              string         `json:"provider,omitempty"`
	Source                string         `json:"source"`
	SessionID             string         `json:"session_id,omitempty"`
	SizeBytes             int64          `json:"size_bytes"`
	TotalLines            int            `json:"total_lines"`
	MatchedCount          int            `json:"matched_count"`
	OversizedLinesSkipped int            `json:"oversized_lines_skipped,omitempty"`
	StoppedEarly          bool           `json:"stopped_early,omitempty"`
	Entries               []SessionEntry `json:"entries"`
}

// DiscoverAgentSessions lists local historical sessions for an agent across
// native CLI transcripts (Claude Code, Codex, Antigravity CLI, Grok CLI),
// gateway session-history pointers, thread ledgers, and inbox archives.
// It is strictly read-only.
func DiscoverAgentSessions(opts SessionDiscoverOptions) []SessionInfo {
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	return discoverAgentSessionsWithHome(home, opts)
}

func discoverAgentSessionsWithHome(home string, opts SessionDiscoverOptions) []SessionInfo {
	sourceFilter := strings.ToLower(strings.TrimSpace(opts.SourceFilter))
	if sourceFilter == "auto" {
		sourceFilter = ""
	}
	backendFilter := strings.ToLower(strings.TrimSpace(opts.BackendFilter))

	wantTranscript := sourceFilter == "" || sourceFilter == SessionSourceTranscript
	wantLedger := sourceFilter == "" || sourceFilter == SessionSourceLedger
	wantInbox := sourceFilter == "" || sourceFilter == SessionSourceInbox

	byPath := map[string]*SessionInfo{}
	add := func(info SessionInfo) {
		if strings.TrimSpace(info.Path) == "" {
			return
		}
		key := canonicalPath(info.Path)
		if existing, ok := byPath[key]; ok {
			if info.Active && !existing.Active {
				existing.Active = true
				if info.BackendID != "" {
					existing.BackendID = info.BackendID
				}
				if info.Runtime != "" {
					existing.Runtime = info.Runtime
				}
			} else {
				if existing.BackendID == "" {
					existing.BackendID = info.BackendID
				}
				if existing.Runtime == "" {
					existing.Runtime = info.Runtime
				}
			}
			if existing.Provider == "" {
				existing.Provider = info.Provider
			}
			if existing.SessionID == "" {
				existing.SessionID = info.SessionID
			}
			if info.ModTime.After(existing.ModTime) {
				existing.ModTime = info.ModTime
			}
			if info.SizeBytes > existing.SizeBytes {
				existing.SizeBytes = info.SizeBytes
			}
			return
		}
		cp := info
		byPath[key] = &cp
	}

	// Build active/filtered backend views.
	matchedBackends := make([]SessionBackendSpec, 0, len(opts.Backends))
	for _, b := range opts.Backends {
		if backendFilter == "" || backendSpecMatches(b, backendFilter) {
			matchedBackends = append(matchedBackends, b)
		}
	}

	if wantTranscript {
		// 1. Gateway <dataDir>/state/session-history.jsonl pointers.
		if strings.TrimSpace(opts.DataDir) != "" && strings.TrimSpace(opts.AgentName) != "" {
			for _, item := range discoverGatewaySessionHistory(opts.DataDir, opts.AgentName, opts.Backends, backendFilter) {
				add(item)
			}
		}

		// 2. Agent-manager workspace recorded pointers.
		if strings.TrimSpace(opts.Workspace) != "" {
			for _, item := range discoverAgentManagerSessions(home, opts.Workspace, matchedBackends, backendFilter) {
				add(item)
			}
		}

		// 3. Native CLI stores for each matched backend (or explicit provider filter).
		discoverProviders := collectProvidersToDiscover(matchedBackends, backendFilter)
		for _, spec := range discoverProviders {
			switch spec.Provider {
			case "claude":
				for _, item := range listClaudeSessions(home, opts.Workspace, spec) {
					add(item)
				}
			case "codex":
				for _, item := range listCodexSessions(home, opts.Workspace, spec) {
					add(item)
				}
			case "antigravity":
				for _, item := range listAntigravitySessions(home, opts.Workspace, spec) {
					add(item)
				}
			case "grok":
				for _, item := range listGrokSessions(home, opts.Workspace, spec) {
					add(item)
				}
			}
		}
	}

	if wantLedger && strings.TrimSpace(opts.AgentName) != "" {
		// Thread ledger is cross-runtime; only include when no backend-specific
		// native CLI provider filter was requested unless explicitly asking for ledger.
		if backendFilter == "" || sourceFilter == SessionSourceLedger {
			for _, item := range listThreadLedgerSessions(opts.DataDir, opts.Workspace, opts.AgentName) {
				add(item)
			}
		}
	}

	if wantInbox {
		seenInbox := map[string]bool{}
		for _, b := range matchedBackends {
			if strings.TrimSpace(b.Inbox) == "" {
				continue
			}
			key := canonicalPath(b.Inbox)
			if seenInbox[key] {
				continue
			}
			seenInbox[key] = true
			if item, ok := discoverInboxSession(b); ok {
				add(item)
			}
		}
	}

	out := make([]SessionInfo, 0, len(byPath))
	for _, info := range byPath {
		out = append(out, *info)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].Path < out[j].Path
	})

	// Mark the newest transcript per active backend as active when no
	// transcript was already tagged active for that backend.
	markActiveNewestTranscript(out, opts.Backends)

	if opts.Limit > 0 && len(out) > opts.Limit {
		out = out[:opts.Limit]
	}
	return out
}

func markActiveNewestTranscript(sessions []SessionInfo, backends []SessionBackendSpec) {
	activeBackends := map[string]bool{}
	for _, b := range backends {
		if b.Active && strings.TrimSpace(b.ID) != "" {
			activeBackends[b.ID] = true
		}
	}
	if len(activeBackends) == 0 {
		return
	}
	marked := map[string]bool{}
	for i := range sessions {
		s := &sessions[i]
		if s.Source != SessionSourceTranscript || !activeBackends[s.BackendID] {
			continue
		}
		if !marked[s.BackendID] {
			s.Active = true
			marked[s.BackendID] = true
		} else {
			s.Active = false
		}
	}
}

func normalizeProviderName(provider, runtimeName string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch p {
	case "claude", "claude-code", "claude-desktop":
		return "claude"
	case "codex":
		return "codex"
	case "antigravity", "agy":
		return "antigravity"
	case "grok":
		return "grok"
	}
	if p != "" {
		return p
	}
	switch strings.TrimSpace(runtimeName) {
	case "claudeDesktop":
		return "claude"
	case "codexApp":
		return "codex"
	case "antigravity":
		return "antigravity"
	default:
		return ""
	}
}

func backendSpecMatches(b SessionBackendSpec, filter string) bool {
	if filter == "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(b.ID), filter) {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(b.Runtime), filter) {
		return true
	}
	if b.Provider != "" && providerMatches(b.Provider, filter) {
		return true
	}
	if norm := normalizeProviderName(b.Provider, b.Runtime); norm != "" && providerMatches(norm, filter) {
		return true
	}
	return false
}

func collectProvidersToDiscover(matched []SessionBackendSpec, backendFilter string) []SessionBackendSpec {
	var specs []SessionBackendSpec
	seen := map[string]bool{}
	addSpec := func(s SessionBackendSpec) {
		key := s.Provider + "|" + s.ID + "|" + s.Session
		if seen[key] {
			return
		}
		seen[key] = true
		specs = append(specs, s)
	}

	if backendFilter != "" {
		if norm := normalizeProviderName(backendFilter, ""); norm == "claude" || norm == "codex" || norm == "antigravity" || norm == "grok" {
			found := false
			for _, b := range matched {
				p := normalizeProviderName(b.Provider, b.Runtime)
				if p == norm || p == "" {
					cp := b
					cp.Provider = norm
					addSpec(cp)
					found = true
				}
			}
			if !found {
				addSpec(SessionBackendSpec{Provider: norm})
			}
			return specs
		}
	}

	hasWildcard := false
	for _, b := range matched {
		p := normalizeProviderName(b.Provider, b.Runtime)
		if p != "" {
			cp := b
			cp.Provider = p
			addSpec(cp)
		} else {
			hasWildcard = true
		}
	}
	if hasWildcard || (len(matched) == 0 && backendFilter == "") {
		// Single-runtime agentManager without an explicit provider field: check all common CLI stores.
		var fallback SessionBackendSpec
		if len(matched) == 1 {
			fallback = matched[0]
		}
		for _, p := range []string{"claude", "codex", "antigravity", "grok"} {
			cp := fallback
			cp.Provider = p
			addSpec(cp)
		}
	}
	return specs
}

func discoverGatewaySessionHistory(dataDir, agentName string, backends []SessionBackendSpec, backendFilter string) []SessionInfo {
	histPath := filepath.Join(dataDir, "state", "session-history.jsonl")
	raw, err := os.ReadFile(histPath)
	if err != nil {
		return nil
	}
	activeByID := map[string]bool{}
	for _, b := range backends {
		if b.Active {
			activeByID[b.ID] = true
		}
	}
	var out []SessionInfo
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec struct {
			Agent          string `json:"agent"`
			BackendID      string `json:"backend_id"`
			Runtime        string `json:"runtime"`
			Provider       string `json:"provider"`
			Session        string `json:"session"`
			TranscriptPath string `json:"transcript_path"`
		}
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(rec.Agent), strings.TrimSpace(agentName)) {
			continue
		}
		if strings.TrimSpace(rec.TranscriptPath) == "" {
			continue
		}
		spec := SessionBackendSpec{
			ID:       rec.BackendID,
			Runtime:  rec.Runtime,
			Provider: normalizeProviderName(rec.Provider, rec.Runtime),
			Session:  rec.Session,
			Active:   activeByID[rec.BackendID],
		}
		if backendFilter != "" && !backendSpecMatches(spec, backendFilter) {
			continue
		}
		info, statErr := os.Stat(rec.TranscriptPath)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, SessionInfo{
			SessionID: inferSessionIDFromPath(rec.TranscriptPath, spec.Provider),
			Provider:  spec.Provider,
			BackendID: spec.ID,
			Runtime:   spec.Runtime,
			Source:    SessionSourceTranscript,
			Origin:    "session_history",
			Path:      rec.TranscriptPath,
			SizeBytes: info.Size(),
			ModTime:   info.ModTime(),
			Active:    spec.Active,
		})
	}
	return out
}

func discoverAgentManagerSessions(home, workspace string, matched []SessionBackendSpec, backendFilter string) []SessionInfo {
	var out []SessionInfo
	histPath := filepath.Join(workspace, ".claude", "state", "agent-manager", "session-history.jsonl")
	if data, err := os.ReadFile(histPath); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var rec struct {
				AgentID        string `json:"agent_id"`
				Provider       string `json:"provider"`
				TranscriptPath string `json:"transcript_path"`
			}
			if json.Unmarshal([]byte(line), &rec) != nil || strings.TrimSpace(rec.TranscriptPath) == "" {
				continue
			}
			prov := normalizeProviderName(rec.Provider, "")
			matchedSpec, hasSpec := matchBackendSpecForAgentManager(matched, rec.AgentID, prov)
			if backendFilter != "" && !providerMatches(prov, backendFilter) && !hasSpec {
				continue
			}
			info, statErr := os.Stat(rec.TranscriptPath)
			if statErr != nil || !info.Mode().IsRegular() {
				continue
			}
			runtimeName := "agentManager"
			if hasSpec && matchedSpec.Runtime != "" {
				runtimeName = matchedSpec.Runtime
			}
			out = append(out, SessionInfo{
				SessionID: inferSessionIDFromPath(rec.TranscriptPath, prov),
				Provider:  prov,
				BackendID: matchedSpec.ID,
				Runtime:   runtimeName,
				Source:    SessionSourceTranscript,
				Origin:    "agent_manager",
				Path:      rec.TranscriptPath,
				SizeBytes: info.Size(),
				ModTime:   info.ModTime(),
				Active:    matchedSpec.Active,
			})
		}
	}
	for _, b := range matched {
		if b.Session == "" {
			continue
		}
		prov := normalizeProviderName(b.Provider, b.Runtime)
		if p := findAgentManagerRecordedTranscript(home, workspace, prov, b.Session); p != "" {
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
				out = append(out, SessionInfo{
					SessionID: inferSessionIDFromPath(p, prov),
					Provider:  prov,
					BackendID: b.ID,
					Runtime:   b.Runtime,
					Source:    SessionSourceTranscript,
					Origin:    "agent_manager",
					Path:      p,
					SizeBytes: info.Size(),
					ModTime:   info.ModTime(),
					Active:    b.Active,
				})
			}
		}
	}
	return out
}

func matchBackendSpecForAgentManager(specs []SessionBackendSpec, agentID, provider string) (SessionBackendSpec, bool) {
	var best SessionBackendSpec
	found := false
	// Prefer exact session match (and active backend when multiple match).
	for _, b := range specs {
		if agentID != "" && b.Session != "" && strings.EqualFold(b.Session, agentID) {
			if !found || (b.Active && !best.Active) {
				best = b
				found = true
			}
		}
	}
	if found {
		return best, true
	}
	// Fall back to provider match (preferring active backend).
	if provider != "" {
		for _, b := range specs {
			bp := normalizeProviderName(b.Provider, b.Runtime)
			if bp != "" && providerMatches(bp, provider) {
				if !found || (b.Active && !best.Active) {
					best = b
					found = true
				}
			}
		}
	}
	return best, found
}

func listClaudeSessions(home, workspace string, spec SessionBackendSpec) []SessionInfo {
	dir := claudeProjectDir(home, workspace)
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SessionInfo
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".jsonl" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		p := filepath.Join(dir, entry.Name())
		out = append(out, SessionInfo{
			SessionID: strings.TrimSuffix(entry.Name(), ".jsonl"),
			Provider:  "claude",
			BackendID: spec.ID,
			Runtime:   spec.Runtime,
			Source:    SessionSourceTranscript,
			Origin:    "native",
			Path:      p,
			SizeBytes: info.Size(),
			ModTime:   info.ModTime(),
		})
	}
	return out
}

func listCodexSessions(home, workspace string, spec SessionBackendSpec) []SessionInfo {
	if home == "" {
		return nil
	}
	root := filepath.Join(home, ".codex", "sessions")
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}
	normWS := normalizeWorkspacePath(workspace)
	type cand struct {
		path    string
		size    int64
		modTime time.Time
		pinned  bool
	}
	var all []cand
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || filepath.Ext(p) != ".jsonl" {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		pinned := spec.Session != "" && strings.Contains(d.Name(), spec.Session)
		all = append(all, cand{path: p, size: fi.Size(), modTime: fi.ModTime(), pinned: pinned})
		return nil
	})
	sort.Slice(all, func(i, j int) bool {
		if all[i].pinned != all[j].pinned {
			return all[i].pinned
		}
		return all[i].modTime.After(all[j].modTime)
	})
	limit := len(all)
	if limit > 100 {
		limit = 100
	}
	var out []SessionInfo
	for i := 0; i < limit; i++ {
		c := all[i]
		if !c.pinned && normWS != "" && !codexSessionMatchesCWD(c.path, normWS) {
			continue
		}
		out = append(out, SessionInfo{
			SessionID: inferSessionIDFromPath(c.path, "codex"),
			Provider:  "codex",
			BackendID: spec.ID,
			Runtime:   spec.Runtime,
			Source:    SessionSourceTranscript,
			Origin:    "native",
			Path:      c.path,
			SizeBytes: c.size,
			ModTime:   c.modTime,
		})
	}
	return out
}

func listAntigravitySessions(home, workspace string, spec SessionBackendSpec) []SessionInfo {
	if home == "" {
		return nil
	}
	root := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	if spec.Session != "" {
		if direct := antigravityTranscriptInDir(filepath.Join(root, spec.Session), true); direct != "" {
			if fi, err := os.Stat(direct); err == nil && fi.Mode().IsRegular() {
				return []SessionInfo{{
					SessionID: spec.Session,
					Provider:  "antigravity",
					BackendID: spec.ID,
					Runtime:   spec.Runtime,
					Source:    SessionSourceTranscript,
					Origin:    "native",
					Path:      direct,
					SizeBytes: fi.Size(),
					ModTime:   fi.ModTime(),
				}}
			}
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type cand struct {
		id      string
		path    string
		size    int64
		modTime time.Time
	}
	var all []cand
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		p := antigravityTranscriptInDir(filepath.Join(root, entry.Name()), true)
		if p == "" {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		all = append(all, cand{id: entry.Name(), path: p, size: fi.Size(), modTime: fi.ModTime()})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].modTime.After(all[j].modTime) })
	scanLimit := len(all)
	if scanLimit > 50 {
		scanLimit = 50
	}
	rawWS := filepath.Clean(strings.TrimSpace(workspace))
	normWS := normalizeWorkspacePath(workspace)
	var wsMatched, fallback []SessionInfo
	for i := 0; i < scanLimit; i++ {
		c := all[i]
		item := SessionInfo{
			SessionID: c.id,
			Provider:  "antigravity",
			BackendID: spec.ID,
			Runtime:   spec.Runtime,
			Source:    SessionSourceTranscript,
			Origin:    "native",
			Path:      c.path,
			SizeBytes: c.size,
			ModTime:   c.modTime,
		}
		if (normWS != "" && antigravityTranscriptMatchesWorkspace(c.path, normWS)) ||
			(rawWS != "" && rawWS != "." && rawWS != normWS && antigravityTranscriptMatchesWorkspace(c.path, rawWS)) {
			wsMatched = append(wsMatched, item)
		} else {
			fallback = append(fallback, item)
		}
	}
	// Enforce strict workspace isolation whenever a workspace is configured so
	// transcripts belonging to other agents or personal workspaces are never leaked.
	if normWS != "" || (rawWS != "" && rawWS != ".") {
		return wsMatched
	}
	return fallback
}

func antigravityTranscriptMatchesWorkspace(path, wantWS string) bool {
	if wantWS == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 128*1024)
	n, _ := io.ReadFull(f, buf)
	if n == 0 {
		return false
	}
	head := string(buf[:n])
	return containsWorkspacePath(head, wantWS)
}

func containsWorkspacePath(haystack, ws string) bool {
	idx := 0
	for {
		pos := strings.Index(haystack[idx:], ws)
		if pos < 0 {
			return false
		}
		end := idx + pos + len(ws)
		if end == len(haystack) {
			return true
		}
		next := haystack[end]
		// Accept path boundary characters (JSON escapes, quotes, whitespace, slash).
		if next == '\n' || next == '\r' || next == '"' || next == '\'' || next == ' ' || next == '\t' || next == '\\' || next == '/' || next == ')' || next == ']' || next == ',' {
			return true
		}
		idx += pos + 1
	}
}

func listGrokSessions(home, workspace string, spec SessionBackendSpec) []SessionInfo {
	if home == "" || strings.TrimSpace(workspace) == "" {
		return nil
	}
	normWS := normalizeWorkspacePath(workspace)
	encoded := url.PathEscape(normWS)
	dir := filepath.Join(home, ".grok", "sessions", encoded)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SessionInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		p := filepath.Join(dir, entry.Name(), "updates.jsonl")
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, SessionInfo{
			SessionID: entry.Name(),
			Provider:  "grok",
			BackendID: spec.ID,
			Runtime:   spec.Runtime,
			Source:    SessionSourceTranscript,
			Origin:    "native",
			Path:      p,
			SizeBytes: fi.Size(),
			ModTime:   fi.ModTime(),
		})
	}
	return out
}

func listThreadLedgerSessions(dataDir, workspace, agentName string) []SessionInfo {
	prefix := sanitizeLedgerToken(agentName) + "--"
	dirs := []string{}
	if strings.TrimSpace(dataDir) != "" {
		dirs = append(dirs, filepath.Join(dataDir, "state", "threads"))
	}
	if strings.TrimSpace(workspace) != "" {
		dirs = append(dirs, filepath.Join(workspace, "memory", "handoff", "threads"))
	}
	seenName := map[string]bool{}
	var out []SessionInfo
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".jsonl" || !strings.HasPrefix(entry.Name(), prefix) {
				continue
			}
			if seenName[entry.Name()] {
				continue
			}
			fi, err := entry.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			seenName[entry.Name()] = true
			out = append(out, SessionInfo{
				SessionID: strings.TrimSuffix(entry.Name(), ".jsonl"),
				Source:    SessionSourceLedger,
				Origin:    "ledger",
				Path:      filepath.Join(dir, entry.Name()),
				SizeBytes: fi.Size(),
				ModTime:   fi.ModTime(),
			})
		}
	}
	return out
}

func discoverInboxSession(spec SessionBackendSpec) (SessionInfo, bool) {
	doneDir := filepath.Join(spec.Inbox, relayDoneDir)
	entries, err := os.ReadDir(doneDir)
	if err != nil {
		return SessionInfo{}, false
	}
	var totalBytes int64
	var newest time.Time
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fi, err := entry.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		count++
		totalBytes += fi.Size()
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	if count == 0 {
		return SessionInfo{}, false
	}
	sid := "inbox"
	if spec.ID != "" {
		sid = "inbox:" + spec.ID
	}
	return SessionInfo{
		SessionID: sid,
		Provider:  normalizeProviderName(spec.Provider, spec.Runtime),
		BackendID: spec.ID,
		Runtime:   spec.Runtime,
		Source:    SessionSourceInbox,
		Origin:    "inbox",
		Path:      doneDir,
		SizeBytes: totalBytes,
		ModTime:   newest,
		Active:    spec.Active,
	}, true
}

func sanitizeLedgerToken(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "unknown"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func normalizeWorkspacePath(workspace string) string {
	w := strings.TrimSpace(workspace)
	if w == "" {
		return ""
	}
	cleaned := filepath.Clean(w)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}

func canonicalPath(p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}

func inferSessionIDFromPath(p, provider string) string {
	base := filepath.Base(p)
	switch provider {
	case "antigravity":
		// .../<uuid>/.system_generated/logs/transcript[_full].jsonl
		dir := filepath.Dir(filepath.Dir(filepath.Dir(p)))
		if b := filepath.Base(dir); b != "" && b != "." && b != "/" {
			return b
		}
	case "grok":
		// .../<encoded-ws>/<uuid>/updates.jsonl
		if b := filepath.Base(filepath.Dir(p)); b != "" && b != "." && b != "/" {
			return b
		}
	}
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// ReadSession reads normalized entries from a discovered SessionInfo source
// (native CLI transcript, gateway thread ledger, or inbox archive).
func ReadSession(info SessionInfo, opts SessionReadOptions) (SessionReadResult, error) {
	if info.Source == SessionSourceInbox {
		res, err := ReadInboxHistory(info.Path, opts)
		if err == nil {
			if res.SessionID == "" {
				res.SessionID = info.SessionID
			}
			if res.Provider == "" {
				res.Provider = info.Provider
			}
		}
		return res, err
	}
	res, err := ReadSessionTranscript(info.Path, opts)
	if err == nil {
		if info.Source != "" {
			res.Source = info.Source
		}
		if res.Provider == "" {
			res.Provider = info.Provider
		}
		if res.SessionID == "" {
			res.SessionID = info.SessionID
		}
	}
	return res, err
}

// ReadSessionTranscript streams a JSONL session transcript (Claude Code, Codex,
// Antigravity CLI, Grok CLI, or gateway thread ledger) with bounded memory and
// arbitrary line lengths.
func ReadSessionTranscript(path string, opts SessionReadOptions) (SessionReadResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return SessionReadResult{}, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return SessionReadResult{}, err
	}
	if fi.IsDir() {
		return ReadInboxHistory(path, opts)
	}

	res := SessionReadResult{
		Path:      path,
		Source:    SessionSourceTranscript,
		SizeBytes: fi.Size(),
		Entries:   []SessionEntry{},
	}

	searchLower := strings.ToLower(strings.TrimSpace(opts.Search))
	roleFilter := strings.ToLower(strings.TrimSpace(opts.Role))
	if roleFilter == "all" {
		roleFilter = ""
	}

	var kept []SessionEntry
	if opts.Limit > 0 {
		kept = make([]SessionEntry, 0, minInt(opts.Limit, 256))
	}

	// Ring-buffer helper for tail mode (O(Limit) memory even on 500MB+ files).
	ringIdx := 0
	ringFull := false
	emit := func(entry SessionEntry) bool {
		if entry.Provider != "" && res.Provider == "" {
			res.Provider = entry.Provider
		}
		if entry.Provider == "ledger" {
			res.Source = SessionSourceLedger
		}
		if !entryMatchesOptions(&entry, opts, roleFilter, searchLower) {
			return false
		}
		res.MatchedCount++
		if opts.Limit <= 0 {
			kept = append(kept, entry)
			return false
		}
		if opts.Head {
			kept = append(kept, entry)
			if len(kept) >= opts.Limit {
				res.StoppedEarly = true
				return true
			}
			return false
		}
		if len(kept) < opts.Limit {
			kept = append(kept, entry)
			if len(kept) == opts.Limit {
				ringFull = true
				ringIdx = 0
			}
		} else {
			kept[ringIdx] = entry
			ringIdx = (ringIdx + 1) % opts.Limit
		}
		return false
	}

	var pendingGrok *SessionEntry
	var pendingGrokText strings.Builder
	flushGrok := func() bool {
		if pendingGrok == nil {
			return false
		}
		entry := *pendingGrok
		entry.Text = strings.TrimSpace(pendingGrokText.String())
		pendingGrok = nil
		pendingGrokText.Reset()
		if entry.Text == "" && len(entry.Tools) == 0 {
			return false
		}
		return emit(entry)
	}

	reader := bufio.NewReaderSize(f, 256*1024)
	lineNo := 0
	for {
		rawLine, oversized, readErr := readLineBounded(reader, maxTranscriptLineBytes)
		if oversized {
			lineNo++
			res.OversizedLinesSkipped++
		} else if len(rawLine) > 0 {
			lineNo++
			trimmed := bytes.TrimSpace(rawLine)
			if len(trimmed) > 0 && trimmed[0] == '{' {
				if !shouldFastSkipLine(trimmed, opts) {
					parsed, isGrokChunk := parseTranscriptLine(trimmed, lineNo, opts.IncludeTools)
					if isGrokChunk && len(parsed) == 1 {
						chunk := parsed[0]
						if pendingGrok != nil && pendingGrok.Role == chunk.Role && pendingGrok.Kind == chunk.Kind {
							pendingGrokText.WriteString(chunk.Text)
						} else {
							if flushGrok() {
								break
							}
							cp := chunk
							cp.Text = ""
							pendingGrok = &cp
							pendingGrokText.Reset()
							pendingGrokText.WriteString(chunk.Text)
						}
					} else {
						if flushGrok() {
							break
						}
						stop := false
						for _, entry := range parsed {
							if emit(entry) {
								stop = true
								break
							}
						}
						if stop {
							break
						}
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return SessionReadResult{}, fmt.Errorf("read %s line %d: %w", path, lineNo, readErr)
		}
	}
	if !res.StoppedEarly {
		flushGrok()
	}

	res.TotalLines = lineNo
	if !opts.Head && ringFull && ringIdx > 0 {
		ordered := make([]SessionEntry, 0, len(kept))
		ordered = append(ordered, kept[ringIdx:]...)
		ordered = append(ordered, kept[:ringIdx]...)
		res.Entries = ordered
	} else if kept != nil {
		res.Entries = kept
	}
	if res.SessionID == "" {
		res.SessionID = inferSessionIDFromPath(path, res.Provider)
	}
	return res, nil
}

// ReadInboxHistory reads delivered envelopes from a durable inbox done/
// directory and normalizes them into SessionEntry records.
func ReadInboxHistory(path string, opts SessionReadOptions) (SessionReadResult, error) {
	doneDir := path
	if filepath.Base(filepath.Clean(path)) != relayDoneDir {
		candidate := filepath.Join(path, relayDoneDir)
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			doneDir = candidate
		}
	}
	entries, err := os.ReadDir(doneDir)
	if err != nil {
		return SessionReadResult{}, err
	}

	type fileItem struct {
		path    string
		size    int64
		modTime time.Time
		env     Envelope
		ts      time.Time
	}
	var items []fileItem
	var totalBytes int64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fi, err := entry.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		full := filepath.Join(doneDir, entry.Name())
		env, _, readErr := ReadInboxFile(full)
		if readErr != nil {
			continue
		}
		totalBytes += fi.Size()
		ts := fi.ModTime().UTC()
		if parsed, ok := parseFlexibleTimestamp(env.ReceivedAt); ok {
			ts = parsed
		}
		items = append(items, fileItem{path: full, size: fi.Size(), modTime: fi.ModTime(), env: env, ts: ts})
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].ts.Equal(items[j].ts) {
			return items[i].ts.Before(items[j].ts)
		}
		return items[i].path < items[j].path
	})

	searchLower := strings.ToLower(strings.TrimSpace(opts.Search))
	roleFilter := strings.ToLower(strings.TrimSpace(opts.Role))
	if roleFilter == "all" {
		roleFilter = ""
	}

	res := SessionReadResult{
		Path:       doneDir,
		Source:     SessionSourceInbox,
		SizeBytes:  totalBytes,
		TotalLines: len(items),
		Entries:    []SessionEntry{},
	}

	var matched []SessionEntry
	for i, item := range items {
		text := strings.TrimSpace(item.env.Text)
		if text == "" {
			continue
		}
		e := SessionEntry{
			Line:      i + 1,
			Timestamp: item.ts.UTC().Format(time.RFC3339),
			Role:      "user",
			Kind:      SessionKindMessage,
			Provider:  "inbox",
			Channel:   item.env.Channel,
			ChatID:    item.env.ChatID,
			ThreadTS:  item.env.ThreadTS,
			Text:      text,
		}
		if !entryMatchesOptions(&e, opts, roleFilter, searchLower) {
			continue
		}
		res.MatchedCount++
		matched = append(matched, e)
		if opts.Head && opts.Limit > 0 && len(matched) >= opts.Limit {
			res.StoppedEarly = true
			break
		}
	}
	if opts.Limit > 0 && len(matched) > opts.Limit {
		if opts.Head {
			matched = matched[:opts.Limit]
		} else {
			matched = matched[len(matched)-opts.Limit:]
		}
	}
	if matched != nil {
		res.Entries = matched
	}
	return res, nil
}

// readLineBounded reads one newline-terminated line up to maxBytes. If a
// single line exceeds maxBytes, it drains the remainder of that line up to
// '\n' (or EOF) without buffering it and returns oversized=true so callers
// cannot OOM on corrupted files lacking newlines.
func readLineBounded(r *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	chunk, err := r.ReadSlice('\n')
	if err == nil {
		if maxBytes > 0 && len(chunk) > maxBytes {
			return nil, true, nil
		}
		return chunk, false, nil
	}
	if !errors.Is(err, bufio.ErrBufferFull) {
		if maxBytes > 0 && len(chunk) > maxBytes {
			return nil, true, err
		}
		return chunk, false, err
	}

	var buf []byte
	oversized := false
	if maxBytes > 0 && len(chunk) > maxBytes {
		oversized = true
	} else {
		buf = append(buf, chunk...)
	}
	for errors.Is(err, bufio.ErrBufferFull) {
		chunk, err = r.ReadSlice('\n')
		if !oversized {
			if maxBytes > 0 && len(buf)+len(chunk) > maxBytes {
				oversized = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
	}
	if oversized {
		return nil, true, err
	}
	return buf, false, err
}

// isKnownNoiseClaudeType reports whether a top-level JSON "type" value
// identifies a high-volume Claude Code telemetry record that never carries
// conversation messages or compaction summaries.
func isKnownNoiseClaudeType(typ string) bool {
	switch typ {
	case "api-request", "api-request-blob", "api-request-route", "api-request-shape",
		"attachment", "file-history-snapshot", "data-flow-records", "progress",
		"call-started", "atis-latch", "last-prompt", "mode", "permission-mode",
		"session-owner", "ai-title", "pr-link", "queue-operation":
		return true
	default:
		return false
	}
}

var (
	compactMarkerBytes = []byte("isCompactSummary")
	summaryMarkerBytes = []byte(`"summary"`)
)

func shouldFastSkipLine(line []byte, opts SessionReadOptions) bool {
	if opts.OnlyCompacts {
		return !bytes.Contains(line, compactMarkerBytes) && !bytes.Contains(line, summaryMarkerBytes)
	}
	typ := topLevelJSONType(line)
	if typ == "" || !isKnownNoiseClaudeType(typ) {
		return false
	}
	return !bytes.Contains(line, compactMarkerBytes)
}

// topLevelJSONType extracts the string value of a top-level "type" field in a
// JSON object without full unmarshaling and without inspecting nested objects
// or arrays. Returns "" if absent, non-string, or malformed.
func topLevelJSONType(line []byte) string {
	n := len(line)
	i := 0
	for i < n && isJSONSpace(line[i]) {
		i++
	}
	if i >= n || line[i] != '{' {
		return ""
	}
	i++
	for i < n {
		for i < n && (isJSONSpace(line[i]) || line[i] == ',') {
			i++
		}
		if i >= n || line[i] == '}' {
			return ""
		}
		if line[i] != '"' {
			return ""
		}
		keyStart, keyEnd, nextIdx, ok := scanJSONStringToken(line, i)
		if !ok {
			return ""
		}
		i = nextIdx
		for i < n && isJSONSpace(line[i]) {
			i++
		}
		if i >= n || line[i] != ':' {
			return ""
		}
		i++
		for i < n && isJSONSpace(line[i]) {
			i++
		}
		if i >= n {
			return ""
		}
		if bytes.Equal(line[keyStart:keyEnd], []byte("type")) {
			if line[i] != '"' {
				return ""
			}
			valStart, valEnd, _, valOK := scanJSONStringToken(line, i)
			if !valOK {
				return ""
			}
			return string(line[valStart:valEnd])
		}
		nextVal, ok := skipJSONValue(line, i)
		if !ok {
			return ""
		}
		i = nextVal
	}
	return ""
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func scanJSONStringToken(b []byte, start int) (contentStart, contentEnd, nextIdx int, ok bool) {
	n := len(b)
	if start >= n || b[start] != '"' {
		return 0, 0, 0, false
	}
	for i := start + 1; i < n; i++ {
		if b[i] == '\\' {
			i++
			continue
		}
		if b[i] == '"' {
			return start + 1, i, i + 1, true
		}
	}
	return 0, 0, 0, false
}

func skipJSONValue(b []byte, start int) (int, bool) {
	n := len(b)
	if start >= n {
		return 0, false
	}
	switch b[start] {
	case '"':
		_, _, next, ok := scanJSONStringToken(b, start)
		return next, ok
	case '{', '[':
		depth := 0
		for i := start; i < n; i++ {
			switch b[i] {
			case '"':
				_, _, next, ok := scanJSONStringToken(b, i)
				if !ok {
					return 0, false
				}
				i = next - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
		}
		return 0, false
	default:
		i := start
		for i < n && !isJSONSpace(b[i]) && b[i] != ',' && b[i] != '}' && b[i] != ']' {
			i++
		}
		return i, i > start
	}
}

type transcriptLineEnvelope struct {
	Type             string          `json:"type"`
	Timestamp        string          `json:"timestamp"`
	CreatedAt        string          `json:"created_at"`
	At               string          `json:"at"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Summary          string          `json:"summary"`
	Source           string          `json:"source"`
	Content          json.RawMessage `json:"content"`
	ToolCalls        json.RawMessage `json:"tool_calls"`
	Message          json.RawMessage `json:"message"`
	Payload          json.RawMessage `json:"payload"`
	Method           string          `json:"method"`
	Params           json.RawMessage `json:"params"`

	// Gateway thread ledger fields.
	Role      string `json:"role"`
	Agent     string `json:"agent"`
	BackendID string `json:"backend_id"`
	Channel   string `json:"channel"`
	ChatID    string `json:"chat_id"`
	ThreadTS  string `json:"thread_ts"`
	Text      string `json:"text"`
}

func parseTranscriptLine(line []byte, lineNo int, includeTools bool) ([]SessionEntry, bool) {
	var env transcriptLineEnvelope
	if err := json.Unmarshal(line, &env); err != nil {
		return nil, false
	}

	ts := firstNonEmpty(env.Timestamp, env.CreatedAt, env.At)

	// 1. Claude Code summary record: {"type":"summary","summary":"..."}
	if env.Type == "summary" && strings.TrimSpace(env.Summary) != "" {
		return []SessionEntry{{
			Line:      lineNo,
			Timestamp: ts,
			Role:      "system",
			Kind:      SessionKindCompactSummary,
			Provider:  "claude",
			Text:      strings.TrimSpace(env.Summary),
		}}, false
	}

	// 2. Claude Code message record: {"type":"user"|"assistant","isCompactSummary":...,"message":{...}}
	if len(env.Message) > 0 {
		var msg struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(env.Message, &msg) == nil {
			role := normalizeRole(msg.Role)
			if role == "" {
				role = normalizeRole(env.Type)
			}
			if role != "" {
				text, tools := extractStructuredContent(msg.Content, includeTools)
				kind := SessionKindMessage
				if env.IsCompactSummary {
					kind = SessionKindCompactSummary
				} else if text == "" && len(tools) > 0 {
					kind = SessionKindTool
				}
				if text != "" || (includeTools && len(tools) > 0) {
					return []SessionEntry{{
						Line:      lineNo,
						Timestamp: ts,
						Role:      role,
						Kind:      kind,
						Provider:  "claude",
						Text:      text,
						Tools:     tools,
					}}, false
				}
			}
		}
	}

	// 3. Codex rollout record: {"type":"response_item","payload":{...}}
	if len(env.Payload) > 0 && env.Type == "response_item" {
		var payload struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Name    string `json:"name"`
			Content any    `json:"content"`
		}
		if json.Unmarshal(env.Payload, &payload) == nil {
			if payload.Type == "function_call" && includeTools && strings.TrimSpace(payload.Name) != "" {
				return []SessionEntry{{
					Line:      lineNo,
					Timestamp: ts,
					Role:      "assistant",
					Kind:      SessionKindTool,
					Provider:  "codex",
					Tools:     []string{strings.TrimSpace(payload.Name)},
				}}, false
			}
			role := normalizeRole(payload.Role)
			if role != "" {
				text, tools := extractStructuredContent(payload.Content, includeTools)
				if text != "" || (includeTools && len(tools) > 0) {
					kind := SessionKindMessage
					if text == "" && len(tools) > 0 {
						kind = SessionKindTool
					}
					return []SessionEntry{{
						Line:      lineNo,
						Timestamp: ts,
						Role:      role,
						Kind:      kind,
						Provider:  "codex",
						Text:      text,
						Tools:     tools,
					}}, false
				}
			}
		}
	}

	// 4. Antigravity CLI transcript: {"source":"USER"|"USER_EXPLICIT"|"MODEL"|"SYSTEM","type":...,"content":...}
	if strings.TrimSpace(env.Source) != "" {
		srcLower := strings.ToLower(strings.TrimSpace(env.Source))
		role := ""
		switch {
		case srcLower == "user" || strings.HasPrefix(srcLower, "user_"):
			role = "user"
		case srcLower == "model" || srcLower == "assistant":
			// Antigravity MODEL/GENERIC rows carry raw tool output blobs, not
			// conversation turns or tool names; skip them even with IncludeTools
			// so PLANNER_RESPONSE tool_calls stay consistent with other providers.
			if !strings.EqualFold(strings.TrimSpace(env.Type), "generic") {
				role = "assistant"
			}
		case srcLower == "system":
			role = "system"
		}
		if role != "" {
			var contentVal any
			if len(env.Content) > 0 {
				_ = json.Unmarshal(env.Content, &contentVal)
			}
			text, tools := extractStructuredContent(contentVal, includeTools)
			if includeTools && len(env.ToolCalls) > 0 {
				tools = append(tools, extractAntigravityToolNames(env.ToolCalls)...)
			}
			if text != "" || (includeTools && len(tools) > 0) {
				kind := SessionKindMessage
				if text == "" && len(tools) > 0 {
					kind = SessionKindTool
				}
				return []SessionEntry{{
					Line:      lineNo,
					Timestamp: ts,
					Role:      role,
					Kind:      kind,
					Provider:  "antigravity",
					Text:      text,
					Tools:     tools,
				}}, false
			}
		}
	}

	// 5. Grok CLI updates.jsonl: {"method":"session/update","params":{"update":{"sessionUpdate":...}}}
	if env.Method == "session/update" && len(env.Params) > 0 {
		var params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
				Title         string `json:"title"`
				Content       struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		}
		if json.Unmarshal(env.Params, &params) == nil {
			switch params.Update.SessionUpdate {
			case "user_message_chunk":
				if params.Update.Content.Text != "" {
					return []SessionEntry{{
						Line:      lineNo,
						Timestamp: ts,
						Role:      "user",
						Kind:      SessionKindMessage,
						Provider:  "grok",
						Text:      params.Update.Content.Text,
					}}, true
				}
			case "agent_message_chunk":
				if params.Update.Content.Text != "" {
					return []SessionEntry{{
						Line:      lineNo,
						Timestamp: ts,
						Role:      "assistant",
						Kind:      SessionKindMessage,
						Provider:  "grok",
						Text:      params.Update.Content.Text,
					}}, true
				}
			case "tool_call":
				if includeTools && strings.TrimSpace(params.Update.Title) != "" {
					return []SessionEntry{{
						Line:      lineNo,
						Timestamp: ts,
						Role:      "assistant",
						Kind:      SessionKindTool,
						Provider:  "grok",
						Tools:     []string{strings.TrimSpace(params.Update.Title)},
					}}, false
				}
			}
		}
	}

	// 6. Gateway thread ledger: {"at":...,"role":"user"|"assistant","agent":...,"channel":...,"text":...}
	if env.Role != "" && env.Text != "" && (env.Channel != "" || env.Agent != "") {
		if role := normalizeRole(env.Role); role != "" {
			return []SessionEntry{{
				Line:      lineNo,
				Timestamp: ts,
				Role:      role,
				Kind:      SessionKindMessage,
				Provider:  "ledger",
				Channel:   env.Channel,
				ChatID:    env.ChatID,
				ThreadTS:  env.ThreadTS,
				BackendID: env.BackendID,
				Text:      strings.TrimSpace(env.Text),
			}}, false
		}
	}

	return nil, false
}

func extractStructuredContent(v any, includeTools bool) (string, []string) {
	switch c := v.(type) {
	case string:
		return strings.TrimSpace(c), nil
	case []any:
		var parts []string
		var tools []string
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := m["type"].(string)
			switch typ {
			case "", "text", "input_text", "output_text":
				if t, ok := m["text"].(string); ok && strings.TrimSpace(t) != "" {
					parts = append(parts, strings.TrimSpace(t))
				}
			case "tool_use":
				if includeTools {
					if name, ok := m["name"].(string); ok && strings.TrimSpace(name) != "" {
						tools = append(tools, strings.TrimSpace(name))
					}
				}
			}
		}
		return strings.Join(parts, "\n"), tools
	}
	return "", nil
}

func extractAntigravityToolNames(raw json.RawMessage) []string {
	var calls []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &calls) != nil {
		return nil
	}
	var out []string
	for _, c := range calls {
		if name := strings.TrimSpace(c.Name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func normalizeRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "user":
		return "user"
	case "assistant", "model":
		return "assistant"
	case "system", "developer":
		return "system"
	default:
		return ""
	}
}

func entryMatchesOptions(entry *SessionEntry, opts SessionReadOptions, roleFilter, searchLower string) bool {
	if opts.OnlyCompacts {
		if entry.Kind != SessionKindCompactSummary {
			return false
		}
	} else if roleFilter != "" {
		if entry.Role != roleFilter {
			return false
		}
	} else if entry.Role == "system" && !opts.IncludeSystem && entry.Kind != SessionKindCompactSummary {
		return false
	}

	if !opts.Since.IsZero() || !opts.Until.IsZero() {
		ts, ok := parseFlexibleTimestamp(entry.Timestamp)
		if !ok {
			return false
		}
		if !opts.Since.IsZero() && ts.Before(opts.Since) {
			return false
		}
		if !opts.Until.IsZero() && ts.After(opts.Until) {
			return false
		}
	}

	// Apply redaction BEFORE search so --search cannot probe redacted secrets.
	if opts.Redactor != nil {
		entry.Text = opts.Redactor(entry.Text)
		for i, tool := range entry.Tools {
			entry.Tools[i] = opts.Redactor(tool)
		}
	}

	if searchLower != "" {
		matched := strings.Contains(strings.ToLower(entry.Text), searchLower)
		if !matched && len(entry.Tools) > 0 {
			matched = strings.Contains(strings.ToLower(strings.Join(entry.Tools, " ")), searchLower)
		}
		if !matched {
			return false
		}
	}

	if opts.MaxChars > 0 {
		runes := []rune(entry.Text)
		if len(runes) > opts.MaxChars {
			entry.Text = string(runes[:opts.MaxChars]) + "…"
			entry.Truncated = true
		}
	}
	return true
}

func parseFlexibleTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
