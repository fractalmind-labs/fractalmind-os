package ciwait

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxEndedRules = 200

// ErrNotFound means no rule has the ID.
var ErrNotFound = errors.New("CI wait not found")

// Store keeps one file per rule. One process holds the directory.
type Store struct {
	dir   string
	mu    sync.Mutex
	rules map[string]Rule
	lock  *os.File
}

// Open loads every rule. An unreadable file is set aside, not guessed at.
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("CI wait directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create CI wait directory: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open CI wait lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("CI wait directory is already in use: %w", err)
	}
	s := &Store{dir: dir, rules: map[string]Rule{}, lock: lock}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	for _, name := range names {
		var rule Rule
		data, err := os.ReadFile(name)
		if err == nil {
			err = json.Unmarshal(data, &rule)
		}
		if err == nil && (rule.ID+".json" != filepath.Base(name) || !objectPattern.MatchString(rule.Goal) || !repositoryPattern.MatchString(rule.Repository)) {
			err = errors.New("invalid rule")
		}
		if err != nil {
			log.Printf("CI wait %s is set aside: %v", filepath.Base(name), err)
			if err := os.Rename(name, name+".corrupt"); err != nil {
				_ = s.Close()
				return nil, err
			}
			continue
		}
		for i := range rule.Events {
			if rule.Events[i].State == Delivering {
				rule.Events[i].State, rule.Events[i].Reason = Uncertain, "the gateway stopped while delivering"
				if err := s.write(rule); err != nil {
					_ = s.Close()
					return nil, err
				}
			}
		}
		s.rules[rule.ID] = rule
	}
	return s, nil
}

// Close releases the directory.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

func (s *Store) write(rule Rule) error {
	data, err := json.MarshalIndent(rule, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(s.dir, ".rule-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(s.dir, rule.ID+".json"))
}

// Add keeps a new rule. The same wait chosen again returns the first.
func (s *Store) Add(rule Rule) (Rule, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rules {
		if r.State == Waiting && r.same(rule.Spec) {
			return clone(r), true, nil
		}
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return Rule{}, false, err
	}
	rule.ID = hex.EncodeToString(id)
	if err := s.write(rule); err != nil {
		return Rule{}, false, err
	}
	s.rules[rule.ID] = clone(rule)
	return rule, false, s.pruneLocked()
}

// Update changes one rule under the lock and keeps it only when it was written.
func (s *Store) Update(id string, change func(*Rule) error) (Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rule, ok := s.rules[id]
	if !ok {
		return Rule{}, ErrNotFound
	}
	rule = clone(rule)
	if err := change(&rule); err != nil {
		return Rule{}, err
	}
	if len(rule.Events) > maxEvents {
		rule.Events = rule.Events[len(rule.Events)-maxEvents:]
	}
	if err := s.write(rule); err != nil {
		return Rule{}, err
	}
	s.rules[id] = clone(rule)
	return rule, nil
}

// Get returns one rule.
func (s *Store) Get(id string) (Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rule, ok := s.rules[id]
	if !ok {
		return Rule{}, ErrNotFound
	}
	return clone(rule), nil
}

// List returns rules, newest first.
func (s *Store) List(agent string) []Rule {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Rule{}
	for _, rule := range s.rules {
		if agent == "" || rule.Agent == agent {
			out = append(out, clone(rule))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Store) pruneLocked() error {
	var ended []Rule
	for _, rule := range s.rules {
		if rule.State != Waiting {
			ended = append(ended, rule)
		}
	}
	sort.Slice(ended, func(i, j int) bool { return ended[i].CreatedAt.After(ended[j].CreatedAt) })
	for i := maxEndedRules; i < len(ended); i++ {
		if err := os.Remove(filepath.Join(s.dir, ended[i].ID+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		delete(s.rules, ended[i].ID)
	}
	return nil
}

func clone(r Rule) Rule {
	r.Events = append([]Event(nil), r.Events...)
	r.Candidates = append([]Candidate(nil), r.Candidates...)
	return r
}

func (r *Rule) event(attempt int) *Event {
	for i := range r.Events {
		if r.Events[i].Attempt == attempt {
			return &r.Events[i]
		}
	}
	return nil
}

func (r *Rule) end(state, reason string, at time.Time) {
	r.State, r.Reason, r.Deferred = state, reason, ""
	for i := range r.Events {
		if r.Events[i].State == Pending {
			r.Events[i].State, r.Events[i].Reason, r.Events[i].At = Superseded, reason, at
		}
	}
}
