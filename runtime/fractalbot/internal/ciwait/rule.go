// Package ciwait wakes an agent once when a CI run it waits for has ended
// (#162). Waiting costs no model call: the gateway asks GitHub and the chain
// itself, and dispatches only when the run ended, the goal may still be worked
// on and the agent is idle. One run attempt is handled once, however often and
// by whatever way it is noticed.
package ciwait

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Rule states.
const (
	Waiting = "waiting"
	Done    = "done"
	Stopped = "stopped"
	Expired = "expired"
)

// Event states. Delivering is written before the runtime is called. If the
// gateway dies there, nobody knows whether the agent got it, so it becomes
// Uncertain and a person decides; a model run is never repeated by itself.
const (
	Pending    = "pending"
	Delivering = "delivering"
	Delivered  = "delivered"
	Uncertain  = "uncertain"
	Failed     = "failed"
	Superseded = "superseded"
)

const (
	maxPromptBytes = 16 << 10
	maxWait        = 30 * 24 * time.Hour
	maxWakes       = 10
	maxEvents      = 50
	maxCandidates  = 20
)

var (
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	objectPattern     = regexp.MustCompile(`^0x[0-9a-f]{64}$`)
	commitPattern     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Spec is what a person chose. Nothing in it can change later: another choice
// is another rule.
type Spec struct {
	Agent      string `json:"agent"`
	Repository string `json:"repository"`
	RunID      int64  `json:"run_id"`
	// Goal and AgreementVersion are the task this wait belongs to.
	Goal             string `json:"goal"`
	AgreementVersion uint64 `json:"agreement_version,string"`
	Prompt           string `json:"prompt"`
	// Wakes is how many attempts of this run may wake the agent.
	Wakes     int       `json:"wakes"`
	ExpiresAt time.Time `json:"expires_at"`
	// CandidatesFor lists later failures of this pull request on other
	// commits. They are only listed; they wake nobody. Zero: off.
	CandidatesFor int `json:"candidates_for,omitempty"`
}

// Rule is a Spec and what came of it. It is the on-disk format.
type Rule struct {
	Spec
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	// ManagedAgent is the goal's agent when the rule was made. Work that went
	// to another agent since is not this rule's.
	ManagedAgent string `json:"managed_agent"`
	// HeadSHA is the commit the awaited run tests.
	HeadSHA string `json:"head_sha"`
	// LastAttempt is the newest attempt that was handled.
	LastAttempt int `json:"last_attempt"`
	Wakeups     int `json:"wakeups"`
	// Deliveries numbers every try to deliver, so that no two share an ID.
	Deliveries  int         `json:"deliveries"`
	Checks      int         `json:"checks"`
	CheckedAt   time.Time   `json:"checked_at,omitempty"`
	NextCheckAt time.Time   `json:"next_check_at"`
	LastError   string      `json:"last_error,omitempty"`
	Errors      int         `json:"errors,omitempty"`
	Deferred    string      `json:"deferred,omitempty"`
	Deferrals   int         `json:"deferrals"`
	Events      []Event     `json:"events"`
	Candidates  []Candidate `json:"candidates,omitempty"`
}

// Event is one ended attempt of the awaited run.
type Event struct {
	RunID      int64     `json:"run_id"`
	Attempt    int       `json:"attempt"`
	Conclusion string    `json:"conclusion"`
	State      string    `json:"state"`
	Via        string    `json:"via"`
	Reason     string    `json:"reason,omitempty"`
	SeenAt     time.Time `json:"seen_at"`
	At         time.Time `json:"at,omitempty"`
	// WakeID is the delivery's ID. The agent reports with it.
	WakeID string `json:"wake_id,omitempty"`
	// Usage is what the agent reported. Nil means unknown, not zero.
	Usage *Usage `json:"usage,omitempty"`
}

// Usage is the agent's own account of one wakeup.
type Usage struct {
	Result       string    `json:"result"`
	Summary      string    `json:"summary,omitempty"`
	InputTokens  *int64    `json:"input_tokens,omitempty"`
	OutputTokens *int64    `json:"output_tokens,omitempty"`
	At           time.Time `json:"at"`
}

// Candidate is a failure a person may make a new task of.
type Candidate struct {
	RunID      int64     `json:"run_id"`
	Attempt    int       `json:"attempt"`
	HeadSHA    string    `json:"head_sha"`
	Conclusion string    `json:"conclusion"`
	SeenAt     time.Time `json:"seen_at"`
}

// Left is how many wakeups remain.
func (r Rule) Left() int { return max(0, r.Wakes-r.Wakeups) }

// Validate reports the first problem of a choice, in words for a person.
func (s *Spec) Validate(now time.Time) error {
	s.Agent, s.Repository, s.Prompt = strings.TrimSpace(s.Agent), strings.TrimSpace(s.Repository), strings.TrimSpace(s.Prompt)
	switch {
	case s.Agent == "":
		return errors.New("agent is required")
	case !repositoryPattern.MatchString(s.Repository) || strings.HasSuffix(s.Repository, "/.") || strings.HasSuffix(s.Repository, "/.."):
		return errors.New("repository must be owner/name on github.com")
	case s.RunID <= 0:
		return errors.New("the Actions run to wait for is required")
	case !objectPattern.MatchString(s.Goal):
		return errors.New("goal must be the full object ID of the task this belongs to")
	case s.AgreementVersion == 0:
		return errors.New("the goal's agreement version is required")
	case s.Prompt == "" || len(s.Prompt) > maxPromptBytes || !utf8.ValidString(s.Prompt):
		return fmt.Errorf("prompt is required, at most %d bytes", maxPromptBytes)
	case s.Wakes < 1 || s.Wakes > maxWakes:
		return fmt.Errorf("wakes must be 1 to %d", maxWakes)
	case s.CandidatesFor < 0:
		return errors.New("candidates-for must be a pull request number")
	case !s.ExpiresAt.After(now):
		return errors.New("an expiry in the future is required")
	case s.ExpiresAt.After(now.Add(maxWait)):
		return errors.New("a wait lasts at most 30 days")
	}
	return nil
}

// same is whether two choices wait for the same thing.
func (s Spec) same(o Spec) bool {
	return s.Agent == o.Agent && strings.EqualFold(s.Repository, o.Repository) && s.RunID == o.RunID && s.Goal == o.Goal && s.AgreementVersion == o.AgreementVersion
}
