// Package heartbeat schedules runtime-neutral agent wakeups.
package heartbeat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/agentruntime"
	"github.com/robfig/cron/v3"
)

const (
	defaultStateFilename = "heartbeat-state.json"
	defaultMaxConcurrent = 1
	defaultTickInterval  = time.Second
	maxDispatchAttempts  = 3
	initialRetryDelay    = time.Second
)

// Status is the redacted scheduler state exposed by the gateway.
type Status struct {
	Enabled       bool        `json:"enabled"`
	MaxConcurrent int         `json:"max_concurrent,omitempty"`
	Jobs          []JobStatus `json:"jobs,omitempty"`
}

// JobStatus contains schedule and delivery telemetry without instruction text.
type JobStatus struct {
	ID                    string `json:"id"`
	Runtime               string `json:"runtime"`
	Agent                 string `json:"agent"`
	DispatchMode          string `json:"dispatch_mode,omitempty"`
	TimeoutSeconds        int    `json:"timeout_seconds,omitempty"`
	ConfiguredCron        string `json:"configured_cron"`
	EffectiveProfile      string `json:"effective_profile,omitempty"`
	EffectiveCron         string `json:"effective_cron"`
	Timezone              string `json:"timezone"`
	StartIfMissing        bool   `json:"start_if_missing,omitempty"`
	SkipIfBusy            bool   `json:"skip_if_busy,omitempty"`
	NextRunAt             string `json:"next_run_at,omitempty"`
	InFlight              bool   `json:"in_flight"`
	LastScheduledAt       string `json:"last_scheduled_at,omitempty"`
	LastDispatchAt        string `json:"last_dispatch_at,omitempty"`
	LastDispatchStatus    string `json:"last_dispatch_status,omitempty"`
	LastDispatchError     string `json:"last_dispatch_error,omitempty"`
	LastEnvelopeID        string `json:"last_envelope_id,omitempty"`
	LastInboxPath         string `json:"last_inbox_path,omitempty"`
	LastScheduleReason    string `json:"last_schedule_reason,omitempty"`
	LastScheduleUpdatedBy string `json:"last_schedule_updated_by,omitempty"`
	LastScheduleUpdatedAt string `json:"last_schedule_updated_at,omitempty"`
	LastRunID             string `json:"last_run_id,omitempty"`
	// Outcomes are what the Agent reported after a run; UnreportedRuns are
	// delivered runs that never reported one.
	DeliveredRuns      int            `json:"delivered_runs,omitempty"`
	OutcomeCounts      map[string]int `json:"outcome_counts,omitempty"`
	UnreportedRuns     int            `json:"unreported_runs,omitempty"`
	LastOutcome        string         `json:"last_outcome,omitempty"`
	LastOutcomeAt      string         `json:"last_outcome_at,omitempty"`
	LastOutcomeSummary string         `json:"last_outcome_summary,omitempty"`
}

// Outcomes an Agent can report for a heartbeat run.
const (
	OutcomeNoop     = "noop"     // nothing needed doing
	OutcomeActed    = "acted"    // did work, nothing sent to a person
	OutcomeNotified = "notified" // sent a person a message
	OutcomeFailed   = "failed"   // could not complete the run
)

const maxOutcomeSummaryRunes = 500

type compiledJob struct {
	config           JobConfig
	defaultSchedule  cron.Schedule
	profileSchedules map[string]cron.Schedule
	state            persistedJobState
	inFlight         bool
}

// Scheduler owns cron state, dispatch concurrency, and profile overrides.
type Scheduler struct {
	config       *Config
	dispatcher   agentruntime.Dispatcher
	statePath    string
	now          func() time.Time
	tickInterval time.Duration
	retryDelay   func(attempt int) time.Duration

	mu      sync.RWMutex
	jobs    map[string]*compiledJob
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
	ctx     context.Context

	semaphore  chan struct{}
	dispatchWg sync.WaitGroup
}

// Config is what the scheduler runs: the configuration's schedules with each
// job's agent resolved.
type Config struct {
	Enabled bool
	// StatePath holds schedule state and reported outcomes.
	StatePath     string
	MaxConcurrent int
	Jobs          []JobConfig
}

// JobConfig is one schedule.
type JobConfig struct {
	ID string
	// Runtime is the agent's runtime, for status only.
	Runtime string
	Agent   string
	// Exactly one of Text and PromptFile (absolute, read on every run).
	Text           string
	PromptFile     string
	DispatchMode   string
	TimeoutSeconds int
	Cron           string
	Timezone       string
	// AgentCronProfiles are the backoff levels the agent may switch to.
	AgentCronProfiles map[string]string
	// ResetCronOnInbound restores Cron when the agent receives a message.
	ResetCronOnInbound bool
	StartIfMissing     bool
	SkipIfBusy         bool
}

// New creates a scheduler and restores persisted profile overrides. Missed
// executions are intentionally ignored; every next run is computed from now.
func New(cfg *Config, dispatcher agentruntime.Dispatcher) (*Scheduler, error) {
	return newScheduler(cfg, dispatcher, time.Now, defaultTickInterval)
}

func newScheduler(cfg *Config, dispatcher agentruntime.Dispatcher, now func() time.Time, tickInterval time.Duration) (*Scheduler, error) {
	if cfg == nil {
		return nil, nil
	}
	if now == nil {
		now = time.Now
	}
	if tickInterval <= 0 {
		tickInterval = defaultTickInterval
	}
	maxConcurrent := cfg.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = defaultMaxConcurrent
	}
	scheduler := &Scheduler{
		config:       cfg,
		dispatcher:   dispatcher,
		statePath:    resolveStatePath(cfg.StatePath, ""),
		now:          now,
		tickInterval: tickInterval,
		retryDelay:   dispatchRetryDelay,
		jobs:         make(map[string]*compiledJob, len(cfg.Jobs)),
		semaphore:    make(chan struct{}, maxConcurrent),
	}
	if !cfg.Enabled {
		return scheduler, nil
	}
	if dispatcher == nil {
		return nil, errors.New("heartbeat dispatcher is required")
	}

	for idx := range cfg.Jobs {
		jobConfig := cfg.Jobs[idx]
		defaultSchedule, err := parseSchedule(jobConfig.Cron, jobConfig.Timezone)
		if err != nil {
			return nil, fmt.Errorf("compile heartbeat job %q: %w", jobConfig.ID, err)
		}
		job := &compiledJob{
			config:           jobConfig,
			defaultSchedule:  defaultSchedule,
			profileSchedules: make(map[string]cron.Schedule, len(jobConfig.AgentCronProfiles)),
		}
		for profile, expression := range jobConfig.AgentCronProfiles {
			schedule, err := parseSchedule(expression, jobConfig.Timezone)
			if err != nil {
				return nil, fmt.Errorf("compile heartbeat job %q profile %q: %w", jobConfig.ID, profile, err)
			}
			job.profileSchedules[profile] = schedule
		}
		scheduler.jobs[jobConfig.ID] = job
	}

	if err := scheduler.loadState(); err != nil {
		return nil, err
	}
	base := scheduler.now()
	for _, job := range scheduler.jobs {
		job.state.NextRunAt = job.effectiveSchedule().Next(base)
		job.state.InFlight = false
	}
	return scheduler, nil
}

// Start launches the cron loop. It is safe to call Start once.
func (s *Scheduler) Start(ctx context.Context) error {
	if s == nil || s.config == nil || !s.config.Enabled {
		return nil
	}
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	s.started = true
	runCtx := s.ctx
	done := s.done
	s.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(s.tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.runDue(s.now())
			}
		}
	}()
	return nil
}

// Stop cancels scheduling and waits for in-flight dispatch calls.
func (s *Scheduler) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	done := s.done
	s.started = false
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	waitDone := make(chan struct{})
	go func() {
		s.dispatchWg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SetProfile applies an operator-approved profile and recalculates the next run.
func (s *Scheduler) SetProfile(jobID, profile, reason, updatedBy string) (JobStatus, error) {
	if s == nil || s.config == nil || !s.config.Enabled {
		return JobStatus{}, errors.New("heartbeat scheduler is disabled")
	}
	jobID = strings.TrimSpace(jobID)
	profile = strings.TrimSpace(profile)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return JobStatus{}, errors.New("schedule change reason is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[jobID]
	if !ok {
		return JobStatus{}, fmt.Errorf("heartbeat job %q not found", jobID)
	}
	if _, ok := job.profileSchedules[profile]; !ok {
		return JobStatus{}, fmt.Errorf("heartbeat profile %q is not allowed for job %q", profile, jobID)
	}
	if job.state.EffectiveProfile == profile {
		return s.jobStatusLocked(job), nil
	}
	previous := job.state
	now := s.now()
	job.state.EffectiveProfile = profile
	job.state.ScheduleReason = reason
	job.state.ScheduleUpdatedBy = strings.TrimSpace(updatedBy)
	job.state.ScheduleUpdatedAt = now
	job.state.NextRunAt = job.effectiveSchedule().Next(now)
	if err := s.saveStateLocked(); err != nil {
		job.state = previous
		return JobStatus{}, err
	}
	return s.jobStatusLocked(job), nil
}

// ResetProfile restores a job to its configured cron.
func (s *Scheduler) ResetProfile(jobID, reason, updatedBy string) (JobStatus, error) {
	if s == nil || s.config == nil || !s.config.Enabled {
		return JobStatus{}, errors.New("heartbeat scheduler is disabled")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[strings.TrimSpace(jobID)]
	if !ok {
		return JobStatus{}, fmt.Errorf("heartbeat job %q not found", strings.TrimSpace(jobID))
	}
	if job.state.EffectiveProfile == "" {
		return s.jobStatusLocked(job), nil
	}
	previous := job.state
	now := s.now()
	job.state.EffectiveProfile = ""
	job.state.ScheduleReason = strings.TrimSpace(reason)
	job.state.ScheduleUpdatedBy = strings.TrimSpace(updatedBy)
	job.state.ScheduleUpdatedAt = now
	job.state.NextRunAt = job.defaultSchedule.Next(now)
	if err := s.saveStateLocked(); err != nil {
		job.state = previous
		return JobStatus{}, err
	}
	return s.jobStatusLocked(job), nil
}

// ResetForInbound restores an agent's idle jobs after one of its channels
// delivered it a message. Other agents' jobs are untouched.
func (s *Scheduler) ResetForInbound(agentName string) {
	if s == nil || s.config == nil || !s.config.Enabled {
		return
	}
	agentName = strings.TrimSpace(agentName)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	now := s.now()
	previous := make(map[string]persistedJobState)
	for id, job := range s.jobs {
		if !job.config.ResetCronOnInbound || job.config.Agent != agentName || job.state.EffectiveProfile == "" {
			continue
		}
		previous[id] = job.state
		job.state.EffectiveProfile = ""
		job.state.ScheduleReason = "normal inbound activity"
		job.state.ScheduleUpdatedBy = "gateway"
		job.state.ScheduleUpdatedAt = now
		job.state.NextRunAt = job.defaultSchedule.Next(now)
		changed = true
	}
	if changed {
		if err := s.saveStateLocked(); err != nil {
			for id, state := range previous {
				s.jobs[id].state = state
			}
			log.Printf("heartbeat: persist inbound cron reset: %v", err)
		}
	}
}

// Status returns a stable, redacted snapshot.
func (s *Scheduler) Status() *Status {
	if s == nil || s.config == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	status := &Status{Enabled: s.config.Enabled, MaxConcurrent: cap(s.semaphore)}
	ids := make([]string, 0, len(s.jobs))
	for id := range s.jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		status.Jobs = append(status.Jobs, s.jobStatusLocked(s.jobs[id]))
	}
	return status
}

func (s *Scheduler) runDue(now time.Time) {
	if s == nil || s.config == nil || !s.config.Enabled {
		return
	}
	type dueDispatch struct {
		jobID         string
		previousRunID string
		request       agentruntime.DispatchRequest
	}
	var due []dueDispatch

	s.mu.Lock()
	for id, job := range s.jobs {
		if job.state.NextRunAt.IsZero() {
			job.state.NextRunAt = job.effectiveSchedule().Next(now)
			continue
		}
		if job.state.NextRunAt.After(now) {
			continue
		}
		scheduledAt := job.state.NextRunAt
		job.state.NextRunAt = job.effectiveSchedule().Next(now)
		job.state.LastScheduledAt = scheduledAt
		if job.inFlight {
			job.state.LastDispatchStatus = "skipped_overlap"
			continue
		}
		select {
		case s.semaphore <- struct{}{}:
			job.inFlight = true
			job.state.InFlight = true
			previousRunID := job.state.LastRunID
			runID := newRunID()
			job.state.LastRunID = runID
			profiles := make([]string, 0, len(job.profileSchedules))
			for profile := range job.profileSchedules {
				profiles = append(profiles, profile)
			}
			due = append(due, dueDispatch{
				jobID:         id,
				previousRunID: previousRunID,
				request: agentruntime.DispatchRequest{
					Runtime:        job.config.Runtime,
					Agent:          job.config.Agent,
					Text:           job.config.Text,
					PromptFile:     job.config.PromptFile,
					Source:         "heartbeat",
					JobID:          id,
					RunID:          runID,
					ScheduledAt:    scheduledAt,
					ExpiresAt:      job.state.NextRunAt,
					CoalesceKey:    "heartbeat:" + id,
					CronProfiles:   profiles,
					StartIfMissing: job.config.StartIfMissing,
					SkipIfBusy:     job.config.SkipIfBusy,
					DispatchMode:   job.config.DispatchMode,
					Timeout:        time.Duration(job.config.TimeoutSeconds) * time.Second,
				},
			})
		default:
			job.state.LastDispatchStatus = "skipped_capacity"
		}
	}
	if err := s.saveStateLocked(); err != nil {
		log.Printf("heartbeat: persist scheduled state: %v", err)
	}
	dispatchContext := s.ctx
	if dispatchContext == nil {
		dispatchContext = context.Background()
	}
	for _, item := range due {
		s.dispatchWg.Add(1)
		go s.dispatch(dispatchContext, item.jobID, item.previousRunID, item.request)
	}
	s.mu.Unlock()
}

func (s *Scheduler) dispatch(ctx context.Context, jobID, previousRunID string, request agentruntime.DispatchRequest) {
	defer s.dispatchWg.Done()
	defer func() { <-s.semaphore }()
	result := agentruntime.DispatchResult{Status: "error", Error: "heartbeat dispatch did not run"}
	for attempt := 1; attempt <= maxDispatchAttempts; attempt++ {
		result = s.dispatcher.DispatchRuntime(ctx, request)
		if strings.TrimSpace(result.Status) != "error" || attempt == maxDispatchAttempts {
			break
		}
		delay := s.retryDelay(attempt)
		if delay <= 0 {
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			result.Status = "error"
			result.Error = ctx.Err().Error()
			attempt = maxDispatchAttempts
		case <-timer.C:
		}
	}
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[jobID]
	if !ok {
		return
	}
	job.inFlight = false
	job.state.InFlight = false
	job.state.LastDispatchAt = now
	job.state.LastDispatchStatus = strings.TrimSpace(result.Status)
	job.state.LastDispatchError = strings.TrimSpace(result.Error)
	if job.state.LastDispatchStatus == agentruntime.DispatchStatusSkippedBusy {
		if job.state.LastRunID == request.RunID {
			job.state.LastRunID = previousRunID
		}
	} else {
		job.state.LastEnvelopeID = strings.TrimSpace(result.EnvelopeID)
		job.state.LastInboxPath = strings.TrimSpace(result.InboxPath)
		if job.state.LastDispatchStatus != "error" {
			job.state.DeliveredRuns++
		}
	}
	if err := s.saveStateLocked(); err != nil {
		log.Printf("heartbeat: persist dispatch result: %v", err)
	}
}

// RecordOutcome stores what the Agent reports about its latest run: whether it
// had nothing to do, did work, notified a person, or failed. Reporting the same
// run again replaces its earlier outcome rather than counting twice.
func (s *Scheduler) RecordOutcome(jobID, runID, outcome, summary string) (JobStatus, error) {
	if s == nil || s.config == nil || !s.config.Enabled {
		return JobStatus{}, errors.New("heartbeat scheduler is disabled")
	}
	jobID = strings.TrimSpace(jobID)
	runID = strings.TrimSpace(runID)
	outcome = strings.TrimSpace(outcome)
	switch outcome {
	case OutcomeNoop, OutcomeActed, OutcomeNotified, OutcomeFailed:
	default:
		return JobStatus{}, fmt.Errorf("heartbeat outcome %q is not one of noop, acted, notified, failed", outcome)
	}
	if runID == "" {
		return JobStatus{}, errors.New("heartbeat run ID is required")
	}
	summary = strings.Join(strings.Fields(summary), " ")
	if runes := []rune(summary); len(runes) > maxOutcomeSummaryRunes {
		summary = string(runes[:maxOutcomeSummaryRunes])
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[jobID]
	if !ok {
		return JobStatus{}, fmt.Errorf("heartbeat job %q not found", jobID)
	}
	if runID != job.state.LastRunID {
		return JobStatus{}, fmt.Errorf("heartbeat run %q is not the latest run of job %q", runID, jobID)
	}
	previous := job.state
	counts := make(map[string]int, len(previous.OutcomeCounts)+1)
	for name, count := range previous.OutcomeCounts {
		counts[name] = count
	}
	if previous.LastOutcomeRunID == runID && previous.LastOutcome != "" {
		counts[previous.LastOutcome]--
		if counts[previous.LastOutcome] <= 0 {
			delete(counts, previous.LastOutcome)
		}
	}
	counts[outcome]++
	job.state.OutcomeCounts = counts
	job.state.LastOutcome = outcome
	job.state.LastOutcomeRunID = runID
	job.state.LastOutcomeAt = s.now()
	job.state.LastOutcomeSummary = summary
	if err := s.saveStateLocked(); err != nil {
		job.state = previous
		return JobStatus{}, err
	}
	return s.jobStatusLocked(job), nil
}

func dispatchRetryDelay(attempt int) time.Duration {
	if attempt <= 0 {
		return 0
	}
	return initialRetryDelay << (attempt - 1)
}

func (job *compiledJob) effectiveSchedule() cron.Schedule {
	if schedule, ok := job.profileSchedules[job.state.EffectiveProfile]; ok {
		return schedule
	}
	return job.defaultSchedule
}

func (job *compiledJob) effectiveCron() string {
	if expression, ok := job.config.AgentCronProfiles[job.state.EffectiveProfile]; ok {
		return expression
	}
	return job.config.Cron
}

func (s *Scheduler) jobStatusLocked(job *compiledJob) JobStatus {
	return JobStatus{
		ID:                    job.config.ID,
		Runtime:               job.config.Runtime,
		Agent:                 job.config.Agent,
		DispatchMode:          job.config.DispatchMode,
		TimeoutSeconds:        job.config.TimeoutSeconds,
		ConfiguredCron:        job.config.Cron,
		EffectiveProfile:      job.state.EffectiveProfile,
		EffectiveCron:         job.effectiveCron(),
		Timezone:              job.config.Timezone,
		StartIfMissing:        job.config.StartIfMissing,
		SkipIfBusy:            job.config.SkipIfBusy,
		NextRunAt:             formatTime(job.state.NextRunAt),
		InFlight:              job.state.InFlight,
		LastScheduledAt:       formatTime(job.state.LastScheduledAt),
		LastDispatchAt:        formatTime(job.state.LastDispatchAt),
		LastDispatchStatus:    job.state.LastDispatchStatus,
		LastDispatchError:     job.state.LastDispatchError,
		LastEnvelopeID:        job.state.LastEnvelopeID,
		LastInboxPath:         job.state.LastInboxPath,
		LastScheduleReason:    job.state.ScheduleReason,
		LastScheduleUpdatedBy: job.state.ScheduleUpdatedBy,
		LastScheduleUpdatedAt: formatTime(job.state.ScheduleUpdatedAt),
		LastRunID:             job.state.LastRunID,
		DeliveredRuns:         job.state.DeliveredRuns,
		OutcomeCounts:         copyCounts(job.state.OutcomeCounts),
		UnreportedRuns:        unreportedRuns(job.state),
		LastOutcome:           job.state.LastOutcome,
		LastOutcomeAt:         formatTime(job.state.LastOutcomeAt),
		LastOutcomeSummary:    job.state.LastOutcomeSummary,
	}
}

func copyCounts(counts map[string]int) map[string]int {
	if len(counts) == 0 {
		return nil
	}
	out := make(map[string]int, len(counts))
	for name, count := range counts {
		out[name] = count
	}
	return out
}

// unreportedRuns is how many delivered runs never reported an outcome.
func unreportedRuns(state persistedJobState) int {
	reported := 0
	for _, count := range state.OutcomeCounts {
		reported += count
	}
	if missing := state.DeliveredRuns - reported; missing > 0 {
		return missing
	}
	return 0
}

func parseSchedule(expression, timezone string) (cron.Schedule, error) {
	return cron.ParseStandard("CRON_TZ=" + strings.TrimSpace(timezone) + " " + strings.TrimSpace(expression))
}

func resolveStatePath(configuredPath, workspace string) string {
	if path := strings.TrimSpace(configuredPath); path != "" {
		return filepath.Clean(path)
	}
	if strings.TrimSpace(workspace) == "" {
		workspace = "./workspace"
	}
	return filepath.Join(filepath.Clean(workspace), defaultStateFilename)
}

func newRunID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err == nil {
		return hex.EncodeToString(data)
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func (s *Scheduler) loadState() error {
	data, err := os.ReadFile(s.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read heartbeat state: %w", err)
	}
	state, err := decodePersistedState(data)
	if err != nil {
		return fmt.Errorf("decode heartbeat state: %w", err)
	}
	for id, persisted := range state.Jobs {
		job, ok := s.jobs[id]
		if !ok {
			continue
		}
		if persisted.EffectiveProfile != "" {
			if _, allowed := job.profileSchedules[persisted.EffectiveProfile]; !allowed {
				persisted.EffectiveProfile = ""
			}
		}
		persisted.InFlight = false
		job.state = persisted
	}
	return nil
}
