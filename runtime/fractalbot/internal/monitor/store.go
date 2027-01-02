package monitor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Store keeps exactly one atomic, owner-only JSON record for each monitor.
type Store struct {
	dir   string
	mu    sync.Mutex
	items map[string]Monitor
	lock  *os.File
}

func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("monitor directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("monitor directory is already in use: %w", err)
	}
	s := &Store{dir: dir, items: map[string]Monitor{}, lock: lock}
	entries, err := os.ReadDir(dir)
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		var m Monitor
		if err == nil {
			err = json.Unmarshal(data, &m)
		}
		if err != nil || m.Key() == ":" || safeFile(m) != entry.Name() {
			_ = os.Rename(filepath.Join(dir, entry.Name()), filepath.Join(dir, entry.Name()+".corrupt"))
			continue
		}
		s.items[m.Key()] = m
	}
	return s, nil
}

func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	f := s.lock
	s.lock = nil
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// safeFile deliberately avoids concatenating agent and monitor names: both
// allow hyphens, so a textual separator would permit filename collisions.
func safeFile(m Monitor) string {
	hash := sha256.Sum256([]byte(m.Key()))
	return hex.EncodeToString(hash[:]) + ".json"
}

func (s *Store) writeLocked(m Monitor) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".monitor-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(append(b, '\n'))
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(s.dir, safeFile(m)))
}

func (s *Store) Put(m Monitor, replace bool) (Monitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := m.Key()
	if old, ok := s.items[key]; ok && !replace {
		switch old.Status {
		case StatusActive, StatusFailing, StatusPaused:
			return Monitor{}, ErrExists
		}
	}
	if err := s.activeCountLocked(m.Agent, key); err != nil {
		return Monitor{}, err
	}
	if err := s.writeLocked(m); err != nil {
		return Monitor{}, err
	}
	s.items[key] = m
	return m, nil
}

// Resume reactivates a paused or failing monitor. It is intentionally a store
// operation so the 20-active-agent invariant holds even if multiple API calls
// race. A runaway pause starts with a fresh rolling window and failure count.
func (s *Store) Resume(agent, name string, now time.Time) (Monitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.TrimSpace(agent) + ":" + strings.TrimSpace(name)
	m, ok := s.items[key]
	if !ok {
		return Monitor{}, ErrNotFound
	}
	if m.Status == StatusStopped || m.Status == StatusExpired || m.Status == StatusExited {
		return Monitor{}, errors.New("stopped, expired, or exited monitor cannot be resumed; start it again")
	}
	if m.Status == StatusPaused {
		if err := s.activeCountLocked(m.Agent, key); err != nil {
			return Monitor{}, err
		}
	}
	m.Status = StatusActive
	m.NextRunAt = now.UTC()
	m.FailureCount = 0
	m.Deliveries = nil
	m.RunawayPaused = false
	if err := s.writeLocked(m); err != nil {
		return Monitor{}, err
	}
	s.items[key] = m
	return m, nil
}

func (s *Store) activeCountLocked(agent, except string) error {
	n := 0
	for key, m := range s.items {
		if key != except && m.Agent == agent && (m.Status == StatusActive || m.Status == StatusFailing) {
			n++
		}
	}
	if n >= maxActiveAgent {
		return fmt.Errorf("agent %q already has %d active monitors", agent, maxActiveAgent)
	}
	return nil
}

func (s *Store) Get(agent, name string) (Monitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.items[strings.TrimSpace(agent)+":"+strings.TrimSpace(name)]
	if !ok {
		return Monitor{}, ErrNotFound
	}
	return m, nil
}

func (s *Store) List(agent string, all bool) []Monitor {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Monitor
	for _, m := range s.items {
		if agent != "" && m.Agent != agent {
			continue
		}
		if !all && m.Status == StatusStopped {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Agent == out[j].Agent {
			return out[i].Name < out[j].Name
		}
		return out[i].Agent < out[j].Agent
	})
	return out
}

// ListSummary deliberately omits command paths, pending output, stream
// buffers, and run history. The list endpoint stays bounded even when the
// caller has many monitors; GET with a name remains the inspection endpoint.
func (s *Store) ListSummary(agent string, all bool) []Monitor {
	out := s.List(agent, all)
	for i := range out {
		out[i].Argv = nil
		out[i].Cwd, out[i].Path = "", ""
		out[i].LastDelivered, out[i].LastDeliveredHash = "", ""
		out[i].Pending, out[i].PendingID, out[i].PendingKind, out[i].PendingOutput, out[i].PendingHash = "", "", "", "", ""
		out[i].Queued, out[i].StreamLines, out[i].Runs = nil, nil, nil
		out[i].DroppedLines = 0
	}
	return out
}

func (s *Store) Update(agent, name string, fn func(*Monitor) error) (Monitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.TrimSpace(agent) + ":" + strings.TrimSpace(name)
	m, ok := s.items[key]
	if !ok {
		return Monitor{}, ErrNotFound
	}
	if err := fn(&m); err != nil {
		return Monitor{}, err
	}
	if err := s.writeLocked(m); err != nil {
		return Monitor{}, err
	}
	s.items[key] = m
	return m, nil
}

func (s *Store) Replace(m Monitor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[m.Key()]; !ok {
		return ErrNotFound
	}
	if err := s.writeLocked(m); err != nil {
		return err
	}
	s.items[m.Key()] = m
	return nil
}

func (s *Store) Counts() (active, paused, failing int) {
	for _, m := range s.List("", true) {
		switch m.Status {
		case StatusActive:
			active++
		case StatusPaused:
			paused++
		case StatusFailing:
			failing++
		}
	}
	return
}
