package sponsor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// StatusSchema names the format of Status.
const StatusSchema = "fractalmind.sponsor-status.v1"

// State says whether the sponsor can pay for one more transaction now.
type State string

const (
	StateReady          State = "ready"
	StateQuotaExhausted State = "quota_exhausted"
	StateNoFunds        State = "no_funds"
	// StateUnknown: the service answers and cannot read its own balance.
	StateUnknown State = "chain_unavailable"
)

// Codes of a refused request. The first three match a State.
const (
	CodeQuotaExhausted   = string(StateQuotaExhausted)
	CodeNoFunds          = string(StateNoFunds)
	CodeChainUnavailable = string(StateUnknown)
	CodeNotAllowed       = "not_allowed"
	CodeInvalidRequest   = "invalid_request"
	CodeNotBuilt         = "not_built"
)

// Refusal is an error with a code that a client can act on.
type Refusal struct {
	Code    string
	Message string
}

func (r *Refusal) Error() string { return r.Message }

func refuse(code, format string, args ...any) error {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeOf returns the code of a refused request.
func CodeOf(err error) string {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal.Code
	}
	return ""
}

// Status is what anyone may know about the sponsor. Amounts are MIST, as
// strings, because a JSON number cannot hold every u64.
type Status struct {
	Schema       string `json:"schema"`
	State        State  `json:"state"`
	Address      string `json:"address"`
	DailyLimit   string `json:"daily_limit"`
	DailyUsed    string `json:"daily_used"`
	DailyLeft    string `json:"daily_left"`
	MaxGasPerTx  string `json:"max_gas_per_tx"`
	Balance      string `json:"balance,omitempty"` // missing when it could not be read
	ResetsAtMS   int64  `json:"resets_at_ms"`
	ObservedAtMS int64  `json:"observed_at_ms"`
}

// statusTTL keeps an open endpoint from turning into load on the full node.
const statusTTL = 10 * time.Second

// Status reads the quota and the wallet. The quota is always current; the
// balance may be up to statusTTL old, and observed_at_ms says when it was read.
func (s *Service) Status(ctx context.Context) Status {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	now := s.clock()
	if s.status.Schema == "" || now.UnixMilli()-s.status.ObservedAtMS >= statusTTL.Milliseconds() || now.UnixMilli() < s.status.ObservedAtMS {
		next := Status{Schema: StatusSchema, State: StateReady, Address: s.keypair.Address(), MaxGasPerTx: mist(s.maxGasPerTx), ObservedAtMS: now.UnixMilli()}
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		best, total, err := s.coins(ctx)
		cancel()
		switch {
		case err != nil:
			log.Printf("[sponsor] status: cannot read the balance: %v", err)
			next.State = StateUnknown
		case best.balance < s.maxGasPerTx:
			next.State, next.Balance = StateNoFunds, mist(total)
		default:
			next.Balance = mist(total)
		}
		s.status = next
	}
	out := s.status
	s.mu.Lock()
	s.resetDailyIfNeeded()
	used, limit := s.dailyGasUsed, s.dailyGasLimit
	s.mu.Unlock()
	left := uint64(0)
	if limit > used {
		left = limit - used
	}
	out.DailyUsed, out.DailyLimit, out.DailyLeft = mist(used), mist(limit), mist(left)
	out.ResetsAtMS = now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).UnixMilli()
	// An empty wallet stays empty after the quota resets, so it goes first.
	if out.State == StateReady && left < s.maxGasPerTx {
		out.State = StateQuotaExhausted
	}
	return out
}

func mist(v uint64) string { return strconv.FormatUint(v, 10) }

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// reserve takes one transaction out of today's quota.
func (s *Service) reserve() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetDailyIfNeeded()
	if s.dailyGasUsed+s.maxGasPerTx > s.dailyGasLimit {
		return "", refuse(CodeQuotaExhausted, "daily gas limit exceeded (%d/%d MIST)", s.dailyGasUsed, s.dailyGasLimit)
	}
	s.dailyGasUsed += s.maxGasPerTx
	// Saved before anything is signed, so that a crash cannot give it back.
	if err := s.saveUsage(); err != nil {
		s.dailyGasUsed -= s.maxGasPerTx
		return "", fmt.Errorf("save quota: %w", err)
	}
	return s.quotaDay, nil
}

func (s *Service) release(day string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quotaDay != day || s.dailyGasUsed < s.maxGasPerTx {
		return
	}
	s.dailyGasUsed -= s.maxGasPerTx
	if err := s.saveUsage(); err != nil {
		log.Printf("[sponsor] save quota: %v", err)
	}
}

func (s *Service) resetDailyIfNeeded() {
	today := s.clock().UTC().Format(time.DateOnly)
	// A clock that steps back does not open a new day.
	if today > s.quotaDay {
		s.quotaDay, s.dailyGasUsed = today, 0
	}
}

type usage struct {
	Day  string `json:"day"`
	Used string `json:"used"`
}

func (s *Service) loadUsage() error {
	if s.usagePath == "" {
		return nil
	}
	if rest, ok := strings.CutPrefix(s.usagePath, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("expand home dir: %w", err)
		}
		s.usagePath = filepath.Join(home, rest)
	}
	body, err := os.ReadFile(s.usagePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read quota: %w", err)
	}
	var saved usage
	if err := json.Unmarshal(body, &saved); err != nil {
		return fmt.Errorf("read quota %s: %w", s.usagePath, err)
	}
	used, err := strconv.ParseUint(saved.Used, 10, 64)
	if _, dayErr := time.Parse(time.DateOnly, saved.Day); err != nil || dayErr != nil {
		return fmt.Errorf("read quota %s: invalid content", s.usagePath)
	}
	s.quotaDay, s.dailyGasUsed = saved.Day, used
	return nil
}

func (s *Service) saveUsage() error {
	if s.usagePath == "" {
		return nil
	}
	body, _ := json.Marshal(usage{s.quotaDay, mist(s.dailyGasUsed)})
	if err := os.MkdirAll(filepath.Dir(s.usagePath), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.usagePath), ".usage-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(append(body, '\n')); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.usagePath)
}
