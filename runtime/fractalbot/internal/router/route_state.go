package router

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxSwitchHistory = 20

// BackendHealthState persists per-backend cooldown and last-known health/error.
type BackendHealthState struct {
	CooldownUntil  time.Time `json:"cooldown_until,omitempty"`
	CooldownReason string    `json:"cooldown_reason,omitempty"`
	LastHealth     string    `json:"last_health,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
	LastErrorAt    time.Time `json:"last_error_at,omitempty"`
}

// SwitchEvent records one backend transition for observability and handoff.
type SwitchEvent struct {
	At                     time.Time `json:"at"`
	FromBackend            string    `json:"from_backend,omitempty"`
	FromRuntime            string    `json:"from_runtime,omitempty"`
	FromProvider           string    `json:"from_provider,omitempty"`
	ToBackend              string    `json:"to_backend"`
	ToRuntime              string    `json:"to_runtime"`
	ToProvider             string    `json:"to_provider,omitempty"`
	Reason                 string    `json:"reason"`
	Trigger                string    `json:"trigger"` // auto_failover | manual_switch | cooldown_failover
	HandoffMarkdownPath    string    `json:"handoff_markdown_path,omitempty"`
	HandoffJSONPath        string    `json:"handoff_json_path,omitempty"`
	PreviousTranscriptPath string    `json:"previous_transcript_path,omitempty"`
}

// AgentRouteRecord is persisted per agent in <dataDir>/state/routes.json.
type AgentRouteRecord struct {
	ActiveBackend  string                        `json:"active_backend,omitempty"`
	Backends       map[string]BackendHealthState `json:"backends,omitempty"`
	PendingHandoff string                        `json:"pending_handoff,omitempty"`
	LastSwitch     *SwitchEvent                  `json:"last_switch,omitempty"`
	History        []SwitchEvent                 `json:"history,omitempty"`
}

type routesFile struct {
	Version int                         `json:"version"`
	Agents  map[string]AgentRouteRecord `json:"agents"`
}

type routeStore struct {
	path string
	mu   sync.Mutex
	read bool
	data map[string]AgentRouteRecord
}

func newRouteStore(path string) *routeStore {
	return &routeStore{path: path}
}

func (s *routeStore) loadLocked() {
	if s.read {
		return
	}
	s.read = true
	s.data = map[string]AgentRouteRecord{}
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file routesFile
	if err := json.Unmarshal(raw, &file); err == nil && file.Agents != nil {
		s.data = file.Agents
	}
}

func (s *routeStore) get(agent string) AgentRouteRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	rec := s.data[agent]
	return cloneAgentRouteRecord(rec)
}

func (s *routeStore) update(agent string, fn func(*AgentRouteRecord)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	rec := cloneAgentRouteRecord(s.data[agent])
	if rec.Backends == nil {
		rec.Backends = map[string]BackendHealthState{}
	}
	fn(&rec)
	if len(rec.History) > maxSwitchHistory {
		rec.History = append([]SwitchEvent(nil), rec.History[len(rec.History)-maxSwitchHistory:]...)
	}
	s.data[agent] = rec
	return s.persistLocked()
}

func (s *routeStore) persistLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(routesFile{Version: 1, Agents: s.data}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".routes-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, s.path)
}

func cloneAgentRouteRecord(in AgentRouteRecord) AgentRouteRecord {
	out := in
	if in.Backends != nil {
		out.Backends = make(map[string]BackendHealthState, len(in.Backends))
		for k, v := range in.Backends {
			out.Backends[k] = v
		}
	}
	if in.LastSwitch != nil {
		cp := *in.LastSwitch
		out.LastSwitch = &cp
	}
	if len(in.History) > 0 {
		out.History = append([]SwitchEvent(nil), in.History...)
	}
	return out
}

// SessionHistoryEntry is appended to <dataDir>/state/session-history.jsonl
// whenever a backend is quiesced or activated so the incoming backend has an
// exact pointer to prior sessions.
type SessionHistoryEntry struct {
	At             string `json:"at"`
	Event          string `json:"event"` // quiesced | activated
	Agent          string `json:"agent"`
	BackendID      string `json:"backend_id"`
	Runtime        string `json:"runtime"`
	Provider       string `json:"provider,omitempty"`
	Session        string `json:"session,omitempty"`
	TranscriptPath string `json:"transcript_path,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type sessionHistoryStore struct {
	path string
	mu   sync.Mutex
}

func newSessionHistoryStore(path string) *sessionHistoryStore {
	return &sessionHistoryStore{path: path}
}

func (s *sessionHistoryStore) append(entry SessionHistoryEntry) error {
	if s == nil || s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
