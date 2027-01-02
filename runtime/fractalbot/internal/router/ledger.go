package router

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxLedgerEntriesPerThread = 200
	maxLedgerTextRunes        = 2000
)

// ThreadRef identifies one logical conversation thread for ledger persistence.
type ThreadRef struct {
	Channel  string `json:"channel"`
	ChatID   string `json:"chat_id"`
	ThreadTS string `json:"thread_ts,omitempty"`
}

// LedgerEntry is one inbound user message or outbound agent reply recorded by
// the gateway so conversation memory survives switches across any runtime
// (including non-CLI runtimes like Claude Desktop).
type LedgerEntry struct {
	At         string `json:"at"`
	Role       string `json:"role"` // user | assistant
	Agent      string `json:"agent"`
	BackendID  string `json:"backend_id,omitempty"`
	Channel    string `json:"channel"`
	ChatID     string `json:"chat_id"`
	ThreadTS   string `json:"thread_ts,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	Username   string `json:"username,omitempty"`
	MessageID  string `json:"message_id,omitempty"`
	EnvelopeID string `json:"envelope_id,omitempty"`
	Text       string `json:"text"`
}

type threadLedgerStore struct {
	dir string
	mu  sync.Mutex
}

func newThreadLedgerStore(dir string) *threadLedgerStore {
	return &threadLedgerStore{dir: dir}
}

func (s *threadLedgerStore) append(workspace string, entry LedgerEntry) error {
	if s == nil || s.dir == "" {
		return nil
	}
	if strings.TrimSpace(entry.Agent) == "" || strings.TrimSpace(entry.Channel) == "" || strings.TrimSpace(entry.ChatID) == "" {
		return nil
	}
	entry.Text = truncateRunes(strings.TrimSpace(entry.Text), maxLedgerTextRunes)
	if entry.Text == "" {
		return nil
	}
	if entry.At == "" {
		entry.At = time.Now().UTC().Format(time.RFC3339)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	filename := threadLedgerFilename(entry.Agent, entry.Channel, entry.ChatID, entry.ThreadTS)
	if err := appendBoundedJSONL(filepath.Join(s.dir, filename), entry, maxLedgerEntriesPerThread); err != nil {
		return err
	}
	// Best-effort workspace mirror so Desktop runtimes (such as Claude Desktop)
	// can also read the thread ledger inside their allowed workspace directory.
	if strings.TrimSpace(workspace) != "" {
		mirrorPath := filepath.Join(workspace, "memory", "handoff", "threads", filename)
		_ = appendBoundedJSONL(mirrorPath, entry, maxLedgerEntriesPerThread)
	}
	return nil
}

func (s *threadLedgerStore) recent(agent string, ref ThreadRef, limit int) []LedgerEntry {
	if s == nil || s.dir == "" || strings.TrimSpace(agent) == "" {
		return nil
	}
	if limit <= 0 {
		limit = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(ref.Channel) != "" && strings.TrimSpace(ref.ChatID) != "" {
		path := filepath.Join(s.dir, threadLedgerFilename(agent, ref.Channel, ref.ChatID, ref.ThreadTS))
		entries := readLedgerFile(path, limit)
		if len(entries) > 0 {
			return entries
		}
	}
	return s.latestForAgentLocked(agent, limit)
}

func (s *threadLedgerStore) latestForAgentLocked(agent string, limit int) []LedgerEntry {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	prefix := sanitizeFileToken(agent) + "--"
	type cand struct {
		path    string
		modTime time.Time
	}
	var matches []cand
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		matches = append(matches, cand{path: filepath.Join(s.dir, e.Name()), modTime: info.ModTime()})
	}
	if len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].modTime.After(matches[j].modTime) })
	return readLedgerFile(matches[0].path, limit)
}

func threadLedgerFilename(agent, channel, chatID, threadTS string) string {
	threadPart := strings.TrimSpace(threadTS)
	if threadPart == "" {
		threadPart = "root"
	}
	rawKey := strings.Join([]string{agent, channel, chatID, threadPart}, "|")
	sum := sha256.Sum256([]byte(rawKey))
	shortHash := hex.EncodeToString(sum[:6])
	return sanitizeFileToken(agent) + "--" + sanitizeFileToken(channel) + "--" + sanitizeFileToken(chatID) + "--" + shortHash + ".jsonl"
}

func sanitizeFileToken(raw string) string {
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

func appendBoundedJSONL(path string, entry LedgerEntry, maxEntries int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(line, '\n'))
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Compact when the file grows comfortably past maxEntries.
	info, err := os.Stat(path)
	if err == nil && info.Size() > int64(maxEntries*512) {
		trimmed := readLedgerFile(path, maxEntries)
		if len(trimmed) > 0 {
			_ = rewriteLedgerFile(path, trimmed)
		}
	}
	return nil
}

func readLedgerFile(path string, limit int) []LedgerEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	out := make([]LedgerEntry, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e LedgerEntry
		if json.Unmarshal([]byte(line), &e) == nil && e.Text != "" {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func rewriteLedgerFile(path string, entries []LedgerEntry) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ledger-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err != nil {
			continue
		}
		if _, err := tmp.Write(append(line, '\n')); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func truncateRunes(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "…"
}
