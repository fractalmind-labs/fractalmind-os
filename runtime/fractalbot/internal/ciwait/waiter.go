package ciwait

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/agentruntime"
)

const (
	busyRetry  = time.Minute
	errorRetry = 2 * time.Minute
	maxBackoff = 30 * time.Minute
)

// Waiter checks each rule in one loop. Events from outside only make it look
// sooner, so an event, a retry and the timer can never act side by side.
type Waiter struct {
	store      *Store
	source     Source
	authority  Authority
	dispatcher agentruntime.Dispatcher
	interval   time.Duration
	now        func() time.Time

	wake   chan struct{}
	mu     sync.Mutex
	via    map[string]string
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns a Waiter. interval is the time between two looks at one run.
func New(store *Store, source Source, authority Authority, dispatcher agentruntime.Dispatcher, interval time.Duration) *Waiter {
	return &Waiter{store: store, source: source, authority: authority, dispatcher: dispatcher, interval: interval, now: time.Now, wake: make(chan struct{}, 1), via: map[string]string{}}
}

// Start runs until ctx ends or Stop.
func (w *Waiter) Start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		return
	}
	ctx, w.cancel = context.WithCancel(ctx)
	w.done = make(chan struct{})
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			w.Poll(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-w.wake:
			}
		}
	}()
}

// Stop waits for the loop, so a delivery in progress is recorded.
func (w *Waiter) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Preview is what a rule would do, shown before it exists.
type Preview struct {
	Spec Spec `json:"rule"`
	Run  struct {
		Attempt    int    `json:"attempt"`
		HeadSHA    string `json:"head_sha"`
		Completed  bool   `json:"completed"`
		Conclusion string `json:"conclusion,omitempty"`
	} `json:"run"`
	Goal Goal     `json:"goal"`
	Says []string `json:"says"`
}

// Preview checks a choice at its sources and writes nothing.
func (w *Waiter) Preview(ctx context.Context, spec Spec) (Preview, error) {
	if err := spec.Validate(w.now()); err != nil {
		return Preview{}, err
	}
	run, err := w.source.Run(ctx, spec.Repository, spec.RunID)
	if err != nil {
		return Preview{}, err
	}
	goal, err := w.authority.Goal(ctx, spec.Goal, spec.AgreementVersion)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{Spec: spec, Goal: goal}
	p.Run.Attempt, p.Run.HeadSHA, p.Run.Completed, p.Run.Conclusion = run.Attempt, run.HeadSHA, run.Completed, run.Conclusion
	when := "when it ends"
	if run.Completed {
		when = "now, since it has already ended"
	}
	p.Says = []string{
		fmt.Sprintf("Waits for run %d of %s (attempt %d, commit %s) without calling a model.", spec.RunID, spec.Repository, run.Attempt, run.HeadSHA[:12]),
		fmt.Sprintf("Wakes %s %s, for this goal only, at most %d time(s), each for a new attempt of the same run.", spec.Agent, when, spec.Wakes),
		fmt.Sprintf("The goal is assigned to instance %q (%s). Check that this is %s.", goal.InstanceID, goal.Runtime, spec.Agent),
		"Before each wakeup it checks the goal on the chain. A pause, revocation, expiry, new agreement or used budget stops it.",
		"If the agent is busy or its state is unknown, it waits and tries again.",
		"Ends at " + spec.ExpiresAt.UTC().Format(time.RFC3339) + " or with: fractalbot ci-wait stop.",
	}
	if spec.CandidatesFor > 0 {
		p.Says = append(p.Says, fmt.Sprintf("Lists later failures of pull request #%d on other commits as candidates. They start nothing.", spec.CandidatesFor))
	}
	return p, nil
}

// Add keeps a rule after the same checks as Preview.
func (w *Waiter) Add(ctx context.Context, spec Spec) (Rule, bool, error) {
	p, err := w.Preview(ctx, spec)
	if err != nil {
		return Rule{}, false, err
	}
	if !p.Goal.Allowed {
		return Rule{}, false, fmt.Errorf("the goal takes no new work now: %s", p.Goal.Reason)
	}
	now := w.now().UTC()
	rule, same, err := w.store.Add(Rule{Spec: p.Spec, CreatedAt: now, State: Waiting, ManagedAgent: p.Goal.ManagedAgent, HeadSHA: p.Run.HeadSHA, NextCheckAt: now, Events: []Event{}})
	if err == nil {
		w.kick()
	}
	return rule, same, err
}

// List returns rules, newest first.
func (w *Waiter) List(agent string) []Rule { return w.store.List(agent) }

// StopRule ends a rule. A delivery that already left is not taken back.
func (w *Waiter) StopRule(id, reason string) (Rule, error) {
	return w.store.Update(id, func(r *Rule) error {
		if r.State != Waiting {
			return fmt.Errorf("it already ended: %s", r.State)
		}
		if reason = line(reason); reason == "" {
			reason = "stopped by a person"
		}
		r.end(Stopped, reason, w.now().UTC())
		return nil
	})
}

// Notice is a hint from outside that a run may have ended. What it claims is
// never used; the next look reads GitHub.
func (w *Waiter) Notice(repository string, runID int64) int {
	n := 0
	for _, r := range w.store.List("") {
		if r.State != Waiting || r.RunID != runID || !strings.EqualFold(r.Repository, repository) {
			continue
		}
		w.mu.Lock()
		w.via[r.ID] = "event"
		w.mu.Unlock()
		if _, err := w.store.Update(r.ID, func(r *Rule) error {
			// Hints can be sent often; they do not drive GitHub faster than this,
			// nor past a limit it set.
			soon := r.CheckedAt.Add(10 * time.Second)
			if now := w.now().UTC(); soon.Before(now) {
				soon = now
			}
			if r.LastError == "" && soon.Before(r.NextCheckAt) {
				r.NextCheckAt = soon
			}
			return nil
		}); err == nil {
			n++
		}
	}
	if n > 0 {
		w.kick()
	}
	return n
}

// Retry lets one failed or uncertain delivery go out again. Only a person
// can know whether the first one arrived.
func (w *Waiter) Retry(id string, attempt int) (Rule, error) {
	rule, err := w.store.Update(id, func(r *Rule) error {
		e := r.event(attempt)
		if e == nil || e.State != Failed && e.State != Uncertain {
			return errors.New("only a failed or uncertain delivery can be tried again")
		}
		if attempt != r.LastAttempt {
			return errors.New("a newer attempt of the run was handled since")
		}
		if !r.ExpiresAt.After(w.now()) {
			return errors.New("the wait has expired")
		}
		if r.State == Stopped {
			return errors.New("the wait was stopped")
		}
		e.State, e.Reason = Pending, "tried again by a person"
		r.State, r.Reason, r.NextCheckAt = Waiting, "", w.now().UTC()
		r.Wakeups = max(0, r.Wakeups-1)
		return nil
	})
	if err == nil {
		w.kick()
	}
	return rule, err
}

// Report keeps what the agent says a wakeup came to.
func (w *Waiter) Report(wakeID string, usage Usage) (Rule, error) {
	switch usage.Result {
	case "noop", "acted", "notified", "failed":
	default:
		return Rule{}, errors.New("result is one of noop, acted, notified, failed")
	}
	for _, n := range []*int64{usage.InputTokens, usage.OutputTokens} {
		if n != nil && *n < 0 {
			return Rule{}, errors.New("token counts cannot be negative")
		}
	}
	usage.Summary, usage.At = line(usage.Summary), w.now().UTC()
	for _, rule := range w.store.List("") {
		for _, e := range rule.Events {
			if wakeID == "" || e.WakeID != wakeID {
				continue
			}
			return w.store.Update(rule.ID, func(r *Rule) error {
				if e := r.event(e.Attempt); e != nil && e.WakeID == wakeID {
					e.Usage = &usage
					if e.State == Uncertain {
						e.State, e.Reason = Delivered, "the agent reported back"
					}
				}
				return nil
			})
		}
	}
	return Rule{}, ErrNotFound
}

func (w *Waiter) kick() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Poll looks at every rule that is due.
func (w *Waiter) Poll(ctx context.Context) {
	for _, rule := range w.store.List("") {
		if ctx.Err() != nil {
			return
		}
		if rule.State == Waiting && !rule.NextCheckAt.After(w.now()) {
			if err := w.look(ctx, rule); err != nil {
				log.Printf("CI wait %s: %v", rule.ID, err)
			}
		}
	}
}

func (w *Waiter) look(ctx context.Context, rule Rule) error {
	now := w.now().UTC()
	w.mu.Lock()
	via := w.via[rule.ID]
	delete(w.via, rule.ID)
	w.mu.Unlock()
	if via == "" {
		via = "timer"
	}
	if !rule.ExpiresAt.After(now) {
		_, err := w.store.Update(rule.ID, func(r *Rule) error { r.end(Expired, "the chosen time is over", now); return nil })
		return err
	}
	if e := rule.event(rule.LastAttempt); rule.Left() == 0 && rule.CandidatesFor == 0 && (e == nil || e.State != Pending) {
		_, err := w.store.Update(rule.ID, func(r *Rule) error { r.end(Done, usedUp(r), now); return nil })
		return err
	}
	run, err := w.source.Run(ctx, rule.Repository, rule.RunID)
	if err == nil && run.HeadSHA != rule.HeadSHA {
		err = errors.New("GitHub's answer is not about this run")
	}
	var found []Run
	if err == nil && rule.CandidatesFor > 0 {
		found, err = w.source.Failures(ctx, rule.Repository, rule.CandidatesFor)
	}
	if ctx.Err() != nil {
		return nil
	}
	rule, saveErr := w.store.Update(rule.ID, func(r *Rule) error {
		if r.State != Waiting {
			return nil
		}
		r.Checks++
		r.CheckedAt = now
		if err != nil {
			r.LastError = line(err.Error())
			r.NextCheckAt = now.Add(min(maxBackoff, errorRetry<<min(r.Errors, 4)))
			r.Errors++
			var rate *RateError
			if errors.As(err, &rate) && rate.Until.After(r.NextCheckAt) {
				r.NextCheckAt = rate.Until.UTC()
			}
			return nil
		}
		r.LastError, r.Errors = "", 0
		r.NextCheckAt = now.Add(w.interval)
		r.note(found, now)
		if !run.Completed || run.Attempt <= r.LastAttempt {
			return nil
		}
		// An attempt that was never delivered is over once a newer one ended.
		for i := range r.Events {
			if r.Events[i].State == Pending {
				r.Events[i].State, r.Events[i].Reason, r.Events[i].At = Superseded, "a newer attempt ended", now
			}
		}
		r.LastAttempt = run.Attempt
		if r.Left() > 0 {
			r.Events = append(r.Events, Event{RunID: run.ID, Attempt: run.Attempt, Conclusion: run.Conclusion, State: Pending, Via: via, SeenAt: now})
		}
		return nil
	})
	if saveErr != nil {
		return saveErr
	}
	// A rerun began after the attempt ended: what it found is being replaced.
	if err != nil || rule.State != Waiting || !run.Completed {
		return nil
	}
	if e := rule.event(rule.LastAttempt); e != nil && e.State == Pending {
		return w.deliver(ctx, rule, *e)
	}
	return nil
}

func usedUp(r *Rule) string {
	if e := r.event(r.LastAttempt); e != nil && (e.State == Failed || e.State == Uncertain) {
		return "the last delivery is " + e.State + "; look at the agent before trying again"
	}
	return "every chosen wakeup was used"
}

// note lists failures on other commits once each.
func (r *Rule) note(found []Run, now time.Time) {
	for _, f := range found {
		if f.ID == r.RunID || f.HeadSHA == r.HeadSHA {
			continue
		}
		known := false
		for _, c := range r.Candidates {
			known = known || c.RunID == f.ID && c.Attempt >= f.Attempt
		}
		if !known && len(r.Candidates) < maxCandidates {
			r.Candidates = append(r.Candidates, Candidate{RunID: f.ID, Attempt: f.Attempt, HeadSHA: f.HeadSHA, Conclusion: f.Conclusion, SeenAt: now})
		}
	}
}

func (w *Waiter) deliver(ctx context.Context, rule Rule, event Event) error {
	later := func(why string) error {
		_, err := w.store.Update(rule.ID, func(r *Rule) error {
			r.Deferred, r.NextCheckAt = why, w.now().UTC().Add(busyRetry)
			r.Deferrals++
			return nil
		})
		return err
	}
	goal, err := w.authority.Goal(ctx, rule.Goal, rule.AgreementVersion)
	if err != nil {
		return later(line(err.Error()))
	}
	if goal.Allowed && goal.ManagedAgent != rule.ManagedAgent {
		goal.Allowed, goal.Reason = false, "the goal went to another agent"
	}
	if !goal.Allowed {
		_, err := w.store.Update(rule.ID, func(r *Rule) error { r.end(Stopped, goal.Reason, w.now().UTC()); return nil })
		return err
	}
	// Written first: a crash from here on must not send it twice.
	wakeID := fmt.Sprintf("ci-%s-%d", rule.ID, rule.Deliveries+1)
	claimed := false
	if _, err := w.store.Update(rule.ID, func(r *Rule) error {
		if e := r.event(event.Attempt); r.State == Waiting && e != nil && e.State == Pending && r.Left() > 0 {
			e.State, e.WakeID, e.At, claimed = Delivering, wakeID, w.now().UTC(), true
			r.Wakeups++
			r.Deliveries++
		}
		return nil
	}); err != nil || !claimed {
		return err
	}
	// The dispatch is finished and recorded even while the gateway stops.
	res := w.dispatcher.DispatchRuntime(context.WithoutCancel(ctx), agentruntime.DispatchRequest{
		Agent: rule.Agent, Text: prompt(rule, event, wakeID), Source: "ci-wait", JobID: rule.ID, RunID: wakeID,
		ScheduledAt: event.SeenAt, ExpiresAt: rule.ExpiresAt, CoalesceKey: "ci-wait:" + rule.ID, RequireIdle: true,
	})
	_, err = w.store.Update(rule.ID, func(r *Rule) error {
		now := w.now().UTC()
		e := r.event(event.Attempt)
		if e == nil {
			return nil
		}
		e.At = now
		switch res.Status {
		case agentruntime.DispatchStatusSkippedBusy, agentruntime.DispatchStatusSkippedUnknown:
			e.State, e.WakeID = Pending, ""
			r.Wakeups--
			r.Deferrals++
			r.Deferred = "the agent is busy"
			if res.Status == agentruntime.DispatchStatusSkippedUnknown {
				r.Deferred = "it is not known whether the agent is idle"
			}
			r.NextCheckAt = now.Add(busyRetry)
			if r.State != Waiting {
				e.State, e.Reason = Superseded, r.Reason
			}
			return nil
		case "error", "":
			e.State, e.Reason = Failed, line(res.Error)
		default:
			e.State, e.Reason = Delivered, ""
		}
		r.Deferred = ""
		if r.Left() == 0 && r.CandidatesFor == 0 && r.State == Waiting {
			r.end(Done, usedUp(r), now)
		}
		return nil
	})
	return err
}

// prompt holds no text from GitHub, which a stranger may have written.
func prompt(r Rule, e Event, wakeID string) string {
	return fmt.Sprintf(`The check you were waiting for has ended. Go on with the same goal; this is not a new task.

Goal: %s (agreement version %d)
Run: https://github.com/%s/actions/runs/%d/attempts/%d
Commit: %s
Result: %s

What the owner asked for:
%s

Read the goal's own record first. If it is already done or was stopped, do nothing more.
This gives you no new permission. When finished, run:
fractalbot ci-wait report --wake %s --result noop|acted|notified|failed --summary "<one line>"
Add --input-tokens and --output-tokens only if your tool tells you; never estimate.`,
		r.Goal, r.AgreementVersion, r.Repository, r.RunID, e.Attempt, r.HeadSHA, e.Conclusion, r.Prompt, wakeID)
}
