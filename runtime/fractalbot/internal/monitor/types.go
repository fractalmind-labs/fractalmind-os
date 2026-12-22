// Package monitor implements durable, command-backed condition watches. It is
// intentionally independent of the gateway HTTP layer so command execution and
// persistence can be tested without opening a listener.
package monitor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	StatusActive  = "active"
	StatusPaused  = "paused"
	StatusFailing = "failing"
	StatusExited  = "exited"
	StatusExpired = "expired"
	StatusStopped = "stopped"

	ModePoll   = "poll"
	ModeStream = "stream"

	DefaultTimeout = time.Minute
	DefaultExpiry  = 30 * 24 * time.Hour
	maxTimeout     = 10 * time.Minute
	maxActiveAgent = 20
	maxHistory     = 20
	maxEventBytes  = 4 << 10
	maxStreamLines = 200
	maxStreamBytes = 4 << 10
)

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	ErrNotFound = errors.New("monitor not found")
	ErrExists   = errors.New("active monitor with this name already exists")
)

// Spec is the user supplied portion of a monitor. Path is captured by the
// CLI and kept separately from the gateway environment.
type Spec struct {
	Agent    string   `json:"agent"`
	Name     string   `json:"name"`
	Argv     []string `json:"argv"`
	Every    string   `json:"every,omitempty"`
	Stream   bool     `json:"stream,omitempty"`
	Cooldown string   `json:"cooldown,omitempty"`
	Quiet    string   `json:"quiet,omitempty"`
	Timezone string   `json:"timezone,omitempty"`
	Timeout  string   `json:"timeout,omitempty"`
	Expires  string   `json:"expires,omitempty"`
	Prompt   string   `json:"prompt,omitempty"`
	Cwd      string   `json:"cwd,omitempty"`
	Path     string   `json:"path,omitempty"`
	Replace  bool     `json:"replace,omitempty"`
}

// Run is a redacted audit record. Stderr is retained only for failure
// diagnosis and is capped before it reaches disk.
type Run struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	ExitCode int       `json:"exit_code,omitempty"`
	Stdout   string    `json:"stdout,omitempty"`
	Stderr   string    `json:"stderr,omitempty"`
	Detail   string    `json:"detail,omitempty"`
}

// QueuedDelivery keeps notices behind an already durable pending delivery.
// Poll events use this queue only for their newest value; notices are never
// silently lost behind a later recovery or expiry transition.
type QueuedDelivery struct {
	Message string `json:"message"`
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Output  string `json:"output"`
	// Hash preserves exact-event comparisons after Output has been bounded for
	// disk. It is not an event identifier: each occurrence receives a new ID.
	Hash string    `json:"hash,omitempty"`
	At   time.Time `json:"at"`
}

// Monitor is the on-disk monitor record. The JSON is intentionally readable:
// operators can recover it, but writes are atomic and owner-only.
type Monitor struct {
	Agent             string           `json:"agent"`
	Name              string           `json:"name"`
	Argv              []string         `json:"argv,omitempty"`
	Mode              string           `json:"mode"`
	Every             string           `json:"every,omitempty"`
	Cooldown          string           `json:"cooldown,omitempty"`
	Quiet             string           `json:"quiet,omitempty"`
	Timezone          string           `json:"timezone,omitempty"`
	Timeout           string           `json:"timeout"`
	ExpiresAt         time.Time        `json:"expires_at,omitzero"`
	Prompt            string           `json:"prompt,omitempty"`
	Cwd               string           `json:"cwd,omitempty"`
	Path              string           `json:"path,omitempty"`
	Status            string           `json:"status"`
	CreatedAt         time.Time        `json:"created_at"`
	NextRunAt         time.Time        `json:"next_run_at,omitzero"`
	LastRunAt         time.Time        `json:"last_run_at,omitzero"`
	LastDelivered     string           `json:"last_delivered,omitempty"`
	LastDeliveredHash string           `json:"last_delivered_hash,omitempty"`
	LastDeliveryAt    time.Time        `json:"last_delivery_at,omitzero"`
	FailureCount      int              `json:"failure_count,omitempty"`
	Pending           string           `json:"pending,omitempty"`
	PendingID         string           `json:"pending_id,omitempty"`
	PendingKind       string           `json:"pending_kind,omitempty"`
	PendingOutput     string           `json:"pending_output,omitempty"`
	PendingHash       string           `json:"pending_hash,omitempty"`
	Queued            []QueuedDelivery `json:"queued,omitempty"`
	PendingAt         time.Time        `json:"pending_at,omitzero"`
	DeliveryAttempts  int              `json:"delivery_attempts,omitempty"`
	NextDeliveryAt    time.Time        `json:"next_delivery_at,omitzero"`
	StreamLines       []string         `json:"stream_lines,omitempty"`
	DroppedLines      int              `json:"dropped_lines,omitempty"`
	LastStreamLineAt  time.Time        `json:"last_stream_line_at,omitzero"`
	// StreamPID and StreamProcessStart let a restarted gateway safely clean up
	// an orphaned stream after a crash. PID alone is never trusted.
	StreamPID          int         `json:"stream_pid,omitempty"`
	StreamProcessStart string      `json:"stream_process_start,omitempty"`
	Deliveries         []time.Time `json:"deliveries,omitempty"`
	DeliveryHistory    []time.Time `json:"delivery_history,omitempty"`
	RunawayPaused      bool        `json:"runaway_paused,omitempty"`
	Runs               []Run       `json:"runs,omitempty"`
}

func (m Monitor) Key() string { return m.Agent + ":" + m.Name }

func (m Monitor) TimeoutDuration() time.Duration {
	d, err := time.ParseDuration(m.Timeout)
	if err != nil || d <= 0 {
		return DefaultTimeout
	}
	return d
}

func (m Monitor) CooldownDuration() time.Duration {
	d, _ := parseDuration(m.Cooldown)
	return d
}

func (m Monitor) EveryDuration() time.Duration {
	d, _ := parseDuration(m.Every)
	return d
}

func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if strings.HasSuffix(s, "d") && !strings.ContainsAny(strings.TrimSuffix(s, "d"), "hms") {
		v := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseInt(v, 10, 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// ValidateSpec normalizes a command definition. The caller resolves argv[0]
// before persistence; ResolveArgv is provided for that step.
func ValidateSpec(spec Spec, now time.Time) (Monitor, error) {
	if now.IsZero() {
		now = time.Now()
	}
	spec.Agent = strings.TrimSpace(spec.Agent)
	spec.Name = strings.TrimSpace(spec.Name)
	spec.Cwd = strings.TrimSpace(spec.Cwd)
	if spec.Agent == "" {
		return Monitor{}, errors.New("agent is required")
	}
	if !namePattern.MatchString(spec.Name) {
		return Monitor{}, errors.New("name must match [a-z0-9][a-z0-9-]{0,63}")
	}
	if len(spec.Argv) == 0 || strings.TrimSpace(spec.Argv[0]) == "" {
		return Monitor{}, errors.New("command after -- is required")
	}
	if (strings.TrimSpace(spec.Every) == "") == !spec.Stream {
		return Monitor{}, errors.New("pass exactly one of --every or --stream")
	}
	mode := ModePoll
	if spec.Stream {
		mode = ModeStream
	}
	if mode == ModePoll {
		d, err := parseDuration(spec.Every)
		if err != nil || d < 10*time.Second {
			return Monitor{}, errors.New("--every must be at least 10s")
		}
	}
	if cooldown, err := parseDuration(spec.Cooldown); err != nil || cooldown < 0 {
		if err == nil {
			err = errors.New("must not be negative")
		}
		return Monitor{}, fmt.Errorf("--cooldown: %w", err)
	}
	timeout := DefaultTimeout
	if strings.TrimSpace(spec.Timeout) != "" {
		var err error
		timeout, err = parseDuration(spec.Timeout)
		if err != nil || timeout <= 0 || timeout > maxTimeout {
			return Monitor{}, errors.New("--timeout must be greater than zero and at most 10m")
		}
	}
	if spec.Cwd == "" {
		return Monitor{}, errors.New("cwd is required")
	}
	abs, err := filepath.Abs(spec.Cwd)
	if err != nil {
		return Monitor{}, fmt.Errorf("cwd: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return Monitor{}, fmt.Errorf("cwd %q is not a directory", abs)
	}
	if strings.TrimSpace(spec.Quiet) != "" {
		parts := strings.Split(spec.Quiet, "-")
		if len(parts) != 2 || !validClock(parts[0]) || !validClock(parts[1]) || strings.TrimSpace(parts[0]) == strings.TrimSpace(parts[1]) {
			return Monitor{}, errors.New("--quiet must be HH:MM-HH:MM")
		}
		if strings.TrimSpace(spec.Timezone) != "" {
			if _, e := time.LoadLocation(strings.TrimSpace(spec.Timezone)); e != nil {
				return Monitor{}, fmt.Errorf("--timezone: %w", e)
			}
		}
	}
	expiresAt := time.Time{}
	expires := strings.TrimSpace(spec.Expires)
	if expires == "" {
		expires = "30d"
	}
	d, err := parseDuration(expires)
	if err != nil || d < 0 {
		if err == nil {
			err = errors.New("must not be negative")
		}
		return Monitor{}, fmt.Errorf("--expires: %w", err)
	}
	if d > 0 {
		expiresAt = now.Add(d).UTC()
	}
	m := Monitor{Agent: spec.Agent, Name: spec.Name, Argv: append([]string(nil), spec.Argv...), Mode: mode, Every: strings.TrimSpace(spec.Every), Cooldown: strings.TrimSpace(spec.Cooldown), Quiet: strings.TrimSpace(spec.Quiet), Timezone: strings.TrimSpace(spec.Timezone), Timeout: timeout.String(), ExpiresAt: expiresAt, Prompt: spec.Prompt, Cwd: abs, Path: strings.TrimSpace(spec.Path), Status: StatusActive, CreatedAt: now.UTC(), NextRunAt: now.UTC()}
	return m, nil
}

func validClock(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	var h, min int
	_, err := fmt.Sscanf(s, "%02d:%02d", &h, &min)
	return err == nil && h >= 0 && h < 24 && min >= 0 && min < 60
}

// EventID is generated once when an occurrence becomes durable. The resulting
// value is stored with the pending item, which makes retries/restarts stable
// without making two later, identical reminders collide in the inbox.
func EventID(_ Monitor, _ string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err == nil {
		return hex.EncodeToString(b)
	}
	// crypto/rand failure is exceptionally rare; still avoid a deterministic
	// monitor+text key because it would cause the relay to deduplicate events.
	h := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
	return hex.EncodeToString(h[:16])
}

// EnsureToken returns the owner-only API token. It is intentionally not put
// in config or logs.
func EnsureToken(dir string) ([]byte, error) {
	path := filepath.Join(dir, ".token")
	if b, err := os.ReadFile(path); err == nil {
		if len(b) != 32 {
			return nil, errors.New("monitor token has invalid length")
		}
		_ = os.Chmod(path, 0o600)
		return b, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return EnsureToken(dir)
		}
		return nil, err
	}
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	return b, closeErr
}
