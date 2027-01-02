// Package agentruntime defines the request the scheduler sends the router to
// wake an agent.
package agentruntime

import (
	"context"
	"time"
)

// DispatchModeHeartbeatRun asks an agentManager agent to run agent-manager's
// heartbeat lifecycle instead of assigning the prompt.
const DispatchModeHeartbeatRun = "heartbeatRun"

// DispatchStatusSkippedBusy reports that a scheduled wakeup was skipped because
// the target agent was busy with another turn.
const DispatchStatusSkippedBusy = "skipped_busy"

// DispatchStatusSkippedUnknown reports that a wakeup that needs an idle agent
// was not sent because the agent's state could not be told.
const DispatchStatusSkippedUnknown = "skipped_unknown"

// DispatchRequest is an internal agent wakeup that is not associated with a
// messaging channel.
type DispatchRequest struct {
	Runtime string
	Agent   string
	Text    string
	// PromptFile, when set, is read on every run instead of Text.
	PromptFile     string
	Source         string
	JobID          string
	RunID          string
	ScheduledAt    time.Time
	ExpiresAt      time.Time
	CoalesceKey    string
	CronProfiles   []string
	StartIfMissing bool
	SkipIfBusy     bool
	// RequireIdle sends nothing unless the agent is known to be idle, or its
	// runtime holds deliveries in a queue until the current turn is over.
	RequireIdle  bool
	DispatchMode string
	Timeout      time.Duration
}

// DispatchResult reports a runtime delivery outcome. Most statuses only mean
// accepted, queued, or rejected; an explicitly completion-aware dispatch mode
// may report a terminal lifecycle outcome instead.
type DispatchResult struct {
	Runtime    string
	Agent      string
	Status     string
	EnvelopeID string
	InboxPath  string
	Error      string
}

// Dispatcher routes a request to an explicitly selected Agent Runtime.
type Dispatcher interface {
	DispatchRuntime(ctx context.Context, request DispatchRequest) DispatchResult
}
