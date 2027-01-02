package router

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

// BackendStatus describes one backend slot in /status and /api/v1/routes.
type BackendStatus struct {
	ID             string                    `json:"id"`
	Runtime        string                    `json:"runtime"`
	Provider       string                    `json:"provider,omitempty"`
	Session        string                    `json:"session,omitempty"`
	Active         bool                      `json:"active"`
	Presence       localruntime.Presence     `json:"presence"`
	Health         localruntime.HealthState  `json:"health"`
	Capabilities   localruntime.Capabilities `json:"capabilities"`
	CooldownUntil  string                    `json:"cooldown_until,omitempty"`
	CooldownReason string                    `json:"cooldown_reason,omitempty"`
	LastError      string                    `json:"last_error,omitempty"`
}

// AgentRouteStatus is one agent's failover pool and live routing state.
type AgentRouteStatus struct {
	Agent          string          `json:"agent"`
	Workspace      string          `json:"workspace"`
	ActiveBackend  string          `json:"active_backend"`
	ActiveRuntime  string          `json:"active_runtime"`
	Sticky         bool            `json:"sticky"`
	PendingHandoff string          `json:"pending_handoff,omitempty"`
	Backends       []BackendStatus `json:"backends"`
	LastSwitch     *SwitchEvent    `json:"last_switch,omitempty"`
}

// SwitchRequest switches an agent's active backend without restarting gateway.
type SwitchRequest struct {
	Agent                   string     `json:"agent"`
	Backend                 string     `json:"backend"`
	Reason                  string     `json:"reason,omitempty"`
	Quiesce                 *bool      `json:"quiesce,omitempty"`
	Bootstrap               *bool      `json:"bootstrap,omitempty"`
	CooldownPreviousSeconds int        `json:"cooldown_previous_seconds,omitempty"`
	Trigger                 string     `json:"-"`
	ActiveThread            *ThreadRef `json:"-"`
	PendingSource           string     `json:"-"`
	PendingText             string     `json:"-"`
	CooldownPreviousUntil   time.Time  `json:"-"`
	Now                     time.Time  `json:"-"`
}

// SwitchResult reports the outcome of a live route switch.
type SwitchResult struct {
	Route                  AgentRouteStatus `json:"route"`
	Changed                bool             `json:"changed"`
	QuiescedPrevious       bool             `json:"quiesced_previous"`
	StartedNext            bool             `json:"started_next"`
	BootstrapDelivered     bool             `json:"bootstrap_delivered"`
	BootstrapError         string           `json:"bootstrap_error,omitempty"`
	HandoffMarkdownPath    string           `json:"handoff_markdown_path,omitempty"`
	HandoffJSONPath        string           `json:"handoff_json_path,omitempty"`
	PreviousTranscriptPath string           `json:"previous_transcript_path,omitempty"`
}

// CooldownRequest marks or clears a backend's cooldown window.
type CooldownRequest struct {
	Agent           string `json:"agent"`
	Backend         string `json:"backend"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Clear           bool   `json:"clear,omitempty"`
	Failover        bool   `json:"failover,omitempty"`
}

func (r *Router) clock() time.Time {
	if r != nil && r.now != nil {
		return r.now().UTC()
	}
	return time.Now().UTC()
}

func (r *Router) redactText(text string) string {
	if text == "" || r == nil || r.redactor == nil {
		return text
	}
	return r.redactor(text)
}

// SetRedactor installs a secret-masking function applied to persisted route
// errors and workspace handoff snapshots.
func (r *Router) SetRedactor(fn func(string) string) {
	if r == nil {
		return
	}
	r.redactor = fn
}

func (r *Router) agentLock(agent string) *sync.Mutex {
	r.agentLocksMu.Lock()
	defer r.agentLocksMu.Unlock()
	if r.agentLocks == nil {
		r.agentLocks = map[string]*sync.Mutex{}
	}
	mu, ok := r.agentLocks[agent]
	if !ok {
		mu = &sync.Mutex{}
		r.agentLocks[agent] = mu
	}
	return mu
}

// ActiveBackend returns the currently active backend for agent.
func (r *Router) ActiveBackend(agent string) configv2.Backend {
	a, ok := r.cfg.Agents[agent]
	if !ok {
		return configv2.Backend{}
	}
	backends := a.EffectiveBackends()
	if len(backends) == 0 {
		return configv2.Backend{}
	}
	if r.routes != nil {
		rec := r.routes.get(agent)
		if rec.ActiveBackend != "" {
			if b, found := a.FindBackend(rec.ActiveBackend); found {
				return b
			}
		}
	}
	return backends[0]
}

// TargetForBackend constructs the localruntime.Target for a specific backend.
func (r *Router) TargetForBackend(agent string, b configv2.Backend) localruntime.Target {
	a := r.cfg.Agents[agent]
	return localruntime.Target{
		Agent:     agent,
		BackendID: b.ID,
		Provider:  b.Provider,
		Workspace: a.Workspace,
		Session:   b.Session,
		Inbox:     r.cfg.InboxForBackend(agent, b),
	}
}

// RecordOutbound logs an outbound gateway reply into the agent's thread ledger
// when thread ledger persistence is enabled for that agent.
func (r *Router) RecordOutbound(channel, receiverID, chatID, threadTS, explicitAgent, text string) {
	if r == nil || r.ledger == nil || strings.TrimSpace(text) == "" {
		return
	}
	kind, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(channel)), "/")
	if kind == "" {
		return
	}
	agent := strings.TrimSpace(explicitAgent)
	if agent == "" {
		ref, ok := r.ChannelRef(map[string]interface{}{"channel": kind, "receiver_id": strings.TrimSpace(receiverID)})
		if !ok {
			return
		}
		bound := r.cfg.AgentsFor(ref)
		switch {
		case len(bound) == 1:
			agent = bound[0]
		case len(bound) > 1:
			if sel, _, _, err := r.selectAgent(ref, map[string]interface{}{"chat_id": chatID}, "reply"); err == nil {
				agent = sel
			}
		}
	}
	if agent == "" {
		return
	}
	a, ok := r.cfg.Agents[agent]
	if !ok || !a.FailoverThreadLedgerEnabled() {
		return
	}
	active := r.ActiveBackend(agent)
	_ = r.ledger.append(a.Workspace, LedgerEntry{
		At:        r.clock().Format(time.RFC3339),
		Role:      "assistant",
		Agent:     agent,
		BackendID: active.ID,
		Channel:   kind,
		ChatID:    strings.TrimSpace(chatID),
		ThreadTS:  strings.TrimSpace(threadTS),
		Text:      r.redactText(text),
	})
}

func (r *Router) recordInboundLedger(agent string, env localruntime.Envelope) {
	if r == nil || r.ledger == nil {
		return
	}
	a, ok := r.cfg.Agents[agent]
	if !ok || !a.FailoverThreadLedgerEnabled() {
		return
	}
	active := r.ActiveBackend(agent)
	threadKey := strings.TrimSpace(env.ThreadTS)
	if threadKey == "" {
		threadKey = strings.TrimSpace(env.ThreadID)
	}
	_ = r.ledger.append(a.Workspace, LedgerEntry{
		At:         r.clock().Format(time.RFC3339),
		Role:       "user",
		Agent:      agent,
		BackendID:  active.ID,
		Channel:    strings.TrimSpace(env.Channel),
		ChatID:     strings.TrimSpace(env.ChatID),
		ThreadTS:   threadKey,
		UserID:     strings.TrimSpace(env.UserID),
		Username:   strings.TrimSpace(env.Username),
		MessageID:  strings.TrimSpace(env.MessageID),
		EnvelopeID: strings.TrimSpace(env.ID),
		Text:       r.redactText(env.Text),
	})
}

// deliverWithFailover routes a request to the agent's active backend,
// automatically failing over across configured backends on quota exhaustion,
// auth failure, or exhausted retries while maintaining sticky routing,
// cooldowns, outgoing quiesce, and cross-runtime handoff files.
func (r *Router) deliverWithFailover(
	ctx context.Context,
	agent, source string,
	thread *ThreadRef,
	req localruntime.Request,
	buildPrompt func(configv2.Backend) string,
) (localruntime.Result, configv2.Backend) {
	a, ok := r.cfg.Agents[agent]
	if !ok {
		return localruntime.Result{Status: localruntime.Failed, EnvelopeID: req.Envelope.ID, Err: fmt.Errorf("agent %q is not configured", agent)}, configv2.Backend{}
	}
	backends := a.EffectiveBackends()
	if len(backends) == 0 {
		return localruntime.Result{Status: localruntime.Failed, EnvelopeID: req.Envelope.ID, Err: fmt.Errorf("agent %q has no runtime configured", agent)}, configv2.Backend{}
	}

	// Fast path for single-backend agents: preserve existing behavior verbatim.
	if len(backends) == 1 {
		b := backends[0]
		if buildPrompt != nil {
			req.Prompt = buildPrompt(b)
		}
		adapter, ok := r.adapters[b.Runtime]
		if !ok {
			return localruntime.Result{Status: localruntime.Failed, EnvelopeID: req.Envelope.ID, Err: fmt.Errorf("runtime %q is not available", b.Runtime)}, b
		}
		return adapter.Deliver(ctx, r.TargetForBackend(agent, b), req), b
	}

	mu := r.agentLock(agent)
	mu.Lock()
	defer mu.Unlock()

	now := r.clock()
	rec := r.routes.get(agent)
	prevActive := r.resolveStartBackend(a, rec)
	ordered := r.candidateOrder(a, rec, prevActive, now)

	if len(ordered) == 0 {
		return localruntime.Result{
			Status:     localruntime.Failed,
			EnvelopeID: req.Envelope.ID,
			Err:        errors.New(r.allBackendsExhaustedMessage(agent, a, rec, now)),
		}, prevActive
	}

	// Track whether we had to leave prevActive and why.
	switchedFrom := prevActive
	switchReason := ""
	var pendingHandoff *HandoffRecord
	if rec.PendingHandoff != "" {
		if loaded, err := readHandoffJSON(a.Workspace); err == nil {
			pendingHandoff = loaded
		}
	}

	// Capture outgoing context and quiesce prevActive at most once if we leave it.
	var prevCaptured bool
	var prevSnap localruntime.ContextSnapshot
	var prevBranch, prevGitStatus string
	var prevTurns []LedgerEntry
	var prevThread *ThreadRef
	prepareOutgoing := func(reason string) {
		if prevCaptured {
			return
		}
		prevCaptured = true
		prevSnap = r.captureAndQuiesceLocked(ctx, agent, prevActive, a.FailoverQuiescePrevious(), reason, now)
		if r.ledger != nil {
			var lookup ThreadRef
			if thread != nil {
				lookup = *thread
			}
			prevTurns = r.ledger.recent(agent, lookup, a.FailoverThreadLedgerMax())
			if thread != nil {
				cp := *thread
				prevThread = &cp
			} else if len(prevTurns) > 0 {
				last := prevTurns[len(prevTurns)-1]
				prevThread = &ThreadRef{Channel: last.Channel, ChatID: last.ChatID, ThreadTS: last.ThreadTS}
			}
		}
		prevBranch, prevGitStatus = captureWorkspaceGitSnapshot(ctx, a.Workspace)
	}

	// Pass 1 prefers online/startable backends; pass 2 allows offline
	// durable-queue backends (e.g. closed claudeDesktop) if no online backend
	// succeeded.
	var deferredDurable []configv2.Backend
	attempted := map[string]bool{}
	var failureReasons []string

	tryCandidate := func(b configv2.Backend, allowOfflineDurable bool) (localruntime.Result, bool) {
		attempted[b.ID] = true
		adapter, ok := r.adapters[b.Runtime]
		if !ok {
			failureReasons = append(failureReasons, fmt.Sprintf("%s: runtime %s unavailable", b.ID, b.Runtime))
			return localruntime.Result{}, false
		}
		target := r.TargetForBackend(agent, b)

		// Pre-delivery health check.
		if hc, ok := adapter.(localruntime.HealthChecker); ok {
			report := hc.CheckHealth(ctx, target)
			r.recordBackendHealth(agent, b.ID, report)
			if report.NeedsFailover() {
				until := r.cooldownUntilForReport(a, b, report, now)
				r.setCooldownLocked(agent, b.ID, until, report.Reason, report.Detail)
				if b.ID == switchedFrom.ID && switchReason == "" {
					switchReason = report.Reason
				}
				failureReasons = append(failureReasons, fmt.Sprintf("%s: %s (cooldown until %s)", b.ID, report.Reason, until.Format(time.RFC3339)))
				return localruntime.Result{}, false
			}
			if report.State == localruntime.HealthUnavailable {
				if adapter.Capabilities().Start {
					if starter, canStart := adapter.(localruntime.Starter); canStart {
						if startErr := starter.Start(ctx, target); startErr != nil {
							classified := localruntime.ClassifyFailureText(startErr.Error(), now)
							if classified.NeedsFailover() {
								until := r.cooldownUntilForReport(a, b, classified, now)
								r.setCooldownLocked(agent, b.ID, until, classified.Reason, startErr.Error())
							}
							if b.ID == switchedFrom.ID && switchReason == "" {
								switchReason = "start_failed: " + startErr.Error()
							}
							failureReasons = append(failureReasons, fmt.Sprintf("%s: start failed (%v)", b.ID, startErr))
							return localruntime.Result{}, false
						}
					}
				} else if adapter.Capabilities().DurableQueue && !allowOfflineDurable && b.ID != prevActive.ID {
					deferredDurable = append(deferredDurable, b)
					return localruntime.Result{}, false
				} else if !adapter.Capabilities().DurableQueue {
					if b.ID == switchedFrom.ID && switchReason == "" {
						switchReason = report.Reason
					}
					failureReasons = append(failureReasons, fmt.Sprintf("%s: %s", b.ID, report.Reason))
					return localruntime.Result{}, false
				}
			}
		}

		// If switching away from prevActive, quiesce + export context once,
		// write handoff targeting candidate b, and commit route state only once
		// delivery succeeds.
		handoffForPrompt := pendingHandoff
		var candidateHandoff *HandoffRecord
		if b.ID != prevActive.ID {
			reason := switchReason
			if reason == "" {
				reason = "auto_failover"
			}
			prepareOutgoing(reason)
			hRec := r.buildAndWriteHandoffLocked(agent, a, prevActive, b, "auto_failover", reason, prevSnap, prevBranch, prevGitStatus, prevThread, prevTurns, source, req.Envelope.Text, now)
			candidateHandoff = &hRec
			handoffForPrompt = candidateHandoff
		}

		attemptReq := req
		if buildPrompt != nil {
			attemptReq.Prompt = buildPrompt(b)
		}
		if handoffForPrompt != nil && a.FailoverHandoffEnabled() {
			attemptReq.Prompt = buildHandoffHeader(*handoffForPrompt) + attemptReq.Prompt
		}

		// Bounded transient retry on the same backend prevents flapping on a
		// single network/IPC blip, while quota/auth failures fail over right away.
		maxAttempts := 1 + a.FailoverTransientRetries()
		var lastRes localruntime.Result
		for attempt := 0; attempt < maxAttempts; attempt++ {
			if attempt > 0 {
				delay := r.retryDelay
				if delay <= 0 {
					delay = 250 * time.Millisecond
				}
				select {
				case <-ctx.Done():
					return localruntime.Result{Status: localruntime.Failed, EnvelopeID: req.Envelope.ID, Err: ctx.Err()}, true
				case <-time.After(delay):
				}
			}
			lastRes = adapter.Deliver(ctx, target, attemptReq)
			if lastRes.Status != localruntime.Failed {
				if candidateHandoff != nil {
					r.commitSwitchLocked(agent, prevActive, b, *candidateHandoff, now)
				}
				r.markActiveLocked(agent, b, true)
				return lastRes, true
			}
			errMsg := errText(lastRes.Err)
			classified := localruntime.ClassifyFailureText(errMsg, now)
			if classified.NeedsFailover() {
				until := r.cooldownUntilForReport(a, b, classified, now)
				r.setCooldownLocked(agent, b.ID, until, classified.Reason, errMsg)
				if b.ID == switchedFrom.ID && switchReason == "" {
					switchReason = classified.Reason
				}
				failureReasons = append(failureReasons, fmt.Sprintf("%s: %s (cooldown until %s)", b.ID, classified.Reason, until.Format(time.RFC3339)))
				return localruntime.Result{}, false
			}
		}

		// Transient retries exhausted on this backend.
		errMsg := errText(lastRes.Err)
		if b.ID == switchedFrom.ID && switchReason == "" {
			switchReason = "delivery_failed: " + errMsg
		}
		r.recordBackendErrorLocked(agent, b.ID, errMsg, now)
		failureReasons = append(failureReasons, fmt.Sprintf("%s: %s", b.ID, errMsg))
		return localruntime.Result{}, false
	}

	for _, b := range ordered {
		if attempted[b.ID] {
			continue
		}
		if res, done := tryCandidate(b, false); done {
			return res, b
		}
	}
	for _, b := range deferredDurable {
		if res, done := tryCandidate(b, true); done {
			return res, b
		}
	}

	updated := r.routes.get(agent)
	msg := r.allBackendsExhaustedMessage(agent, a, updated, now)
	if len(failureReasons) > 0 {
		msg = fmt.Sprintf("%s; attempts: %s", msg, strings.Join(failureReasons, "; "))
	}
	return localruntime.Result{
		Status:     localruntime.Failed,
		EnvelopeID: req.Envelope.ID,
		Err:        errors.New(msg),
	}, prevActive
}

func (r *Router) resolveStartBackend(a configv2.Agent, rec AgentRouteRecord) configv2.Backend {
	backends := a.EffectiveBackends()
	if a.FailoverSticky() && rec.ActiveBackend != "" {
		if b, ok := a.FindBackend(rec.ActiveBackend); ok {
			return b
		}
	}
	return backends[0]
}

func (r *Router) candidateOrder(a configv2.Agent, rec AgentRouteRecord, start configv2.Backend, now time.Time) []configv2.Backend {
	backends := a.EffectiveBackends()
	startIdx := 0
	for i, b := range backends {
		if b.ID == start.ID {
			startIdx = i
			break
		}
	}
	ordered := make([]configv2.Backend, 0, len(backends))
	for offset := 0; offset < len(backends); offset++ {
		b := backends[(startIdx+offset)%len(backends)]
		if st, ok := rec.Backends[b.ID]; ok && !st.CooldownUntil.IsZero() && now.Before(st.CooldownUntil) {
			continue
		}
		ordered = append(ordered, b)
	}
	return ordered
}

func (r *Router) captureAndQuiesceLocked(
	ctx context.Context,
	agent string,
	from configv2.Backend,
	quiesce bool,
	reason string,
	now time.Time,
) localruntime.ContextSnapshot {
	var snap localruntime.ContextSnapshot
	if fromAdapter, ok := r.adapters[from.Runtime]; ok {
		fromTarget := r.TargetForBackend(agent, from)
		if exporter, ok := fromAdapter.(localruntime.ContextExporter); ok {
			if exported, err := exporter.ExportContext(ctx, fromTarget); err == nil {
				snap = exported
			}
		}
		if quiesce {
			if q, ok := fromAdapter.(localruntime.Quiescer); ok {
				if err := q.Quiesce(ctx, fromTarget); err != nil {
					log.Printf("route switch quiesce %s/%s: %v", agent, from.ID, err)
				}
			}
		}
	}
	snap.PaneTail = r.redactText(snap.PaneTail)
	for i := range snap.RecentExcerpts {
		snap.RecentExcerpts[i] = r.redactText(snap.RecentExcerpts[i])
	}
	if snap.Runtime == "" {
		snap.Runtime = from.Runtime
		snap.BackendID = from.ID
		snap.Provider = from.Provider
		snap.Session = from.Session
		snap.CapturedAt = now.Format(time.RFC3339)
	}
	_ = r.sessionHistory.append(SessionHistoryEntry{
		At:             now.Format(time.RFC3339),
		Event:          "quiesced",
		Agent:          agent,
		BackendID:      from.ID,
		Runtime:        from.Runtime,
		Provider:       from.Provider,
		Session:        from.Session,
		TranscriptPath: snap.TranscriptPath,
		Reason:         r.redactText(reason),
	})
	return snap
}

func (r *Router) buildAndWriteHandoffLocked(
	agent string,
	a configv2.Agent,
	from, to configv2.Backend,
	trigger, reason string,
	snap localruntime.ContextSnapshot,
	branch, gitStatus string,
	activeThread *ThreadRef,
	recentTurns []LedgerEntry,
	pendingSource, pendingText string,
	now time.Time,
) HandoffRecord {
	rec := HandoffRecord{
		SwitchedAt:           now.Format(time.RFC3339),
		Agent:                agent,
		Trigger:              trigger,
		Reason:               r.redactText(reason),
		FromBackend:          from.ID,
		FromRuntime:          from.Runtime,
		FromProvider:         from.Provider,
		FromSession:          from.Session,
		ToBackend:            to.ID,
		ToRuntime:            to.Runtime,
		ToProvider:           to.Provider,
		ToSession:            to.Session,
		SessionHistoryPath:   r.cfg.Paths().SessionHistory(),
		PreviousContext:      snap,
		WorkspaceGitBranch:   branch,
		WorkspaceGitStatus:   gitStatus,
		ActiveThread:         activeThread,
		RecentThreadTurns:    recentTurns,
		PendingInboundSource: pendingSource,
		PendingInboundText:   r.redactText(truncateRunes(strings.TrimSpace(pendingText), 1500)),
	}
	if prevState, ok := r.routes.get(agent).Backends[from.ID]; ok && !prevState.CooldownUntil.IsZero() && prevState.CooldownUntil.After(now) {
		rec.PreviousCooldownTo = prevState.CooldownUntil.UTC().Format(time.RFC3339)
	}
	if a.FailoverHandoffEnabled() {
		if _, _, err := writeHandoff(a.Workspace, &rec); err != nil {
			log.Printf("write handoff for %s: %v", agent, err)
		}
	}
	return rec
}

func (r *Router) commitSwitchLocked(agent string, from, to configv2.Backend, rec HandoffRecord, now time.Time) {
	ev := SwitchEvent{
		At:                     now,
		FromBackend:            from.ID,
		FromRuntime:            from.Runtime,
		FromProvider:           from.Provider,
		ToBackend:              to.ID,
		ToRuntime:              to.Runtime,
		ToProvider:             to.Provider,
		Reason:                 rec.Reason,
		Trigger:                rec.Trigger,
		HandoffMarkdownPath:    rec.MarkdownPath,
		HandoffJSONPath:        rec.JSONPath,
		PreviousTranscriptPath: rec.PreviousContext.TranscriptPath,
	}
	_ = r.routes.update(agent, func(state *AgentRouteRecord) {
		state.ActiveBackend = to.ID
		state.LastSwitch = &ev
		state.History = append(state.History, ev)
	})
	_ = r.sessionHistory.append(SessionHistoryEntry{
		At:        now.Format(time.RFC3339),
		Event:     "activated",
		Agent:     agent,
		BackendID: to.ID,
		Runtime:   to.Runtime,
		Provider:  to.Provider,
		Session:   to.Session,
		Reason:    rec.Reason,
	})
}

func (r *Router) executeTransitionLocked(
	ctx context.Context,
	agent string,
	a configv2.Agent,
	from, to configv2.Backend,
	trigger, reason string,
	quiesce bool,
	thread *ThreadRef,
	pendingSource, pendingText string,
	now time.Time,
) HandoffRecord {
	snap := r.captureAndQuiesceLocked(ctx, agent, from, quiesce, reason, now)
	var recentTurns []LedgerEntry
	var activeThread *ThreadRef
	if r.ledger != nil {
		var lookup ThreadRef
		if thread != nil {
			lookup = *thread
		}
		recentTurns = r.ledger.recent(agent, lookup, a.FailoverThreadLedgerMax())
		if thread != nil {
			cp := *thread
			activeThread = &cp
		} else if len(recentTurns) > 0 {
			last := recentTurns[len(recentTurns)-1]
			activeThread = &ThreadRef{Channel: last.Channel, ChatID: last.ChatID, ThreadTS: last.ThreadTS}
		}
	}
	branch, gitStatus := captureWorkspaceGitSnapshot(ctx, a.Workspace)
	rec := r.buildAndWriteHandoffLocked(agent, a, from, to, trigger, reason, snap, branch, gitStatus, activeThread, recentTurns, pendingSource, pendingText, now)
	r.commitSwitchLocked(agent, from, to, rec, now)
	return rec
}

func (r *Router) markActiveLocked(agent string, b configv2.Backend, clearPendingHandoff bool) {
	if r.routes == nil {
		return
	}
	_ = r.routes.update(agent, func(state *AgentRouteRecord) {
		state.ActiveBackend = b.ID
		if clearPendingHandoff {
			state.PendingHandoff = ""
		}
		st := state.Backends[b.ID]
		st.LastHealth = string(localruntime.HealthHealthy)
		state.Backends[b.ID] = st
	})
}

func (r *Router) recordBackendHealth(agent, backendID string, report localruntime.HealthReport) {
	if r.routes == nil {
		return
	}
	_ = r.routes.update(agent, func(state *AgentRouteRecord) {
		st := state.Backends[backendID]
		st.LastHealth = string(report.State)
		state.Backends[backendID] = st
	})
}

func (r *Router) recordBackendErrorLocked(agent, backendID, errMsg string, now time.Time) {
	if r.routes == nil {
		return
	}
	_ = r.routes.update(agent, func(state *AgentRouteRecord) {
		st := state.Backends[backendID]
		st.LastError = r.redactText(errMsg)
		st.LastErrorAt = now
		state.Backends[backendID] = st
	})
}

func (r *Router) setCooldownLocked(agent, backendID string, until time.Time, reason, detail string) {
	if r.routes == nil {
		return
	}
	now := r.clock()
	_ = r.routes.update(agent, func(state *AgentRouteRecord) {
		st := state.Backends[backendID]
		st.CooldownUntil = until.UTC()
		st.CooldownReason = r.redactText(reason)
		if detail != "" {
			st.LastError = r.redactText(detail)
			st.LastErrorAt = now
		}
		state.Backends[backendID] = st
	})
}

func (r *Router) cooldownUntilForReport(a configv2.Agent, b configv2.Backend, report localruntime.HealthReport, now time.Time) time.Time {
	if !report.ResetAt.IsZero() && report.ResetAt.After(now) {
		return report.ResetAt.UTC()
	}
	return now.Add(a.FailoverCooldown(b)).UTC()
}

func (r *Router) allBackendsExhaustedMessage(agent string, a configv2.Agent, rec AgentRouteRecord, now time.Time) string {
	var earliest time.Time
	var parts []string
	for _, b := range a.EffectiveBackends() {
		st := rec.Backends[b.ID]
		if !st.CooldownUntil.IsZero() && now.Before(st.CooldownUntil) {
			if earliest.IsZero() || st.CooldownUntil.Before(earliest) {
				earliest = st.CooldownUntil
			}
			parts = append(parts, fmt.Sprintf("%s(cooldown until %s: %s)", b.ID, st.CooldownUntil.UTC().Format(time.RFC3339), st.CooldownReason))
		} else if st.LastError != "" {
			parts = append(parts, fmt.Sprintf("%s(%s)", b.ID, st.LastError))
		} else {
			parts = append(parts, b.ID+"(unavailable)")
		}
	}
	if !earliest.IsZero() {
		return fmt.Sprintf("all backends for agent %q are unavailable or in cooldown (earliest reset %s): %s", agent, earliest.UTC().Format(time.RFC3339), strings.Join(parts, ", "))
	}
	return fmt.Sprintf("all backends for agent %q are unavailable: %s", agent, strings.Join(parts, ", "))
}

// RouteStatus returns live failover pool status for one or all configured agents.
func (r *Router) RouteStatus(ctx context.Context, agentFilter string) ([]AgentRouteStatus, error) {
	if agentFilter != "" {
		if _, ok := r.cfg.Agents[agentFilter]; !ok {
			return nil, fmt.Errorf("agent %q is not configured", agentFilter)
		}
		return []AgentRouteStatus{r.agentRouteStatus(ctx, agentFilter)}, nil
	}
	names := make([]string, 0, len(r.cfg.Agents))
	for name := range r.cfg.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]AgentRouteStatus, 0, len(names))
	for _, name := range names {
		out = append(out, r.agentRouteStatus(ctx, name))
	}
	return out, nil
}

func (r *Router) agentRouteStatus(ctx context.Context, name string) AgentRouteStatus {
	a := r.cfg.Agents[name]
	active := r.ActiveBackend(name)
	rec := r.routes.get(name)
	now := r.clock()
	st := AgentRouteStatus{
		Agent:          name,
		Workspace:      a.Workspace,
		ActiveBackend:  active.ID,
		ActiveRuntime:  active.Runtime,
		Sticky:         a.FailoverSticky(),
		PendingHandoff: rec.PendingHandoff,
		LastSwitch:     rec.LastSwitch,
	}
	for _, b := range a.EffectiveBackends() {
		bs := BackendStatus{
			ID:       b.ID,
			Runtime:  b.Runtime,
			Provider: b.Provider,
			Session:  b.Session,
			Active:   b.ID == active.ID,
			Presence: localruntime.Unknown,
			Health:   localruntime.HealthUnknown,
		}
		if adapter, ok := r.adapters[b.Runtime]; ok {
			target := r.TargetForBackend(name, b)
			bs.Presence = adapter.Presence(ctx, target)
			bs.Capabilities = adapter.Capabilities()
			if bs.Presence == localruntime.Online {
				bs.Health = localruntime.HealthHealthy
			} else if bs.Presence == localruntime.Offline {
				bs.Health = localruntime.HealthUnavailable
			} else if bs.Presence == localruntime.Degraded {
				bs.Health = localruntime.HealthTransient
			}
		}
		if persisted, ok := rec.Backends[b.ID]; ok {
			if persisted.LastHealth != "" && bs.Health == localruntime.HealthUnknown {
				bs.Health = localruntime.HealthState(persisted.LastHealth)
			}
			if !persisted.CooldownUntil.IsZero() && now.Before(persisted.CooldownUntil) {
				bs.CooldownUntil = persisted.CooldownUntil.UTC().Format(time.RFC3339)
				bs.CooldownReason = persisted.CooldownReason
			}
			bs.LastError = persisted.LastError
		}
		st.Backends = append(st.Backends, bs)
	}
	return st
}

// SwitchBackend hot-switches an agent's active backend without restarting
// FractalBot. It quiesces the outgoing backend, exports context, writes
// memory/handoff/last-switch.md, and optionally wakes the new backend with a
// recovery bootstrap prompt (or marks pending_handoff for the next delivery).
func (r *Router) SwitchBackend(ctx context.Context, req SwitchRequest) (SwitchResult, error) {
	agent := strings.TrimSpace(req.Agent)
	a, ok := r.cfg.Agents[agent]
	if !ok {
		return SwitchResult{}, fmt.Errorf("agent %q is not configured", agent)
	}
	targetBackend, ok := a.FindBackend(req.Backend)
	if !ok {
		return SwitchResult{}, fmt.Errorf("backend %q is not configured for agent %q", req.Backend, agent)
	}

	mu := r.agentLock(agent)
	mu.Lock()
	defer mu.Unlock()

	now := req.Now
	if now.IsZero() {
		now = r.clock()
	}
	current := r.ActiveBackend(agent)
	if current.ID == targetBackend.ID {
		// Clear cooldown on target if operator explicitly pinned it.
		_ = r.routes.update(agent, func(state *AgentRouteRecord) {
			st := state.Backends[targetBackend.ID]
			st.CooldownUntil = time.Time{}
			st.CooldownReason = ""
			state.Backends[targetBackend.ID] = st
			state.ActiveBackend = targetBackend.ID
		})
		return SwitchResult{Route: r.agentRouteStatus(ctx, agent), Changed: false}, nil
	}

	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "manual route switch"
	}
	trigger := strings.TrimSpace(req.Trigger)
	if trigger == "" {
		trigger = "manual_switch"
	}
	quiesce := a.FailoverQuiescePrevious()
	if req.Quiesce != nil {
		quiesce = *req.Quiesce
	}
	bootstrap := a.FailoverHandoffEnabled()
	if req.Bootstrap != nil {
		bootstrap = *req.Bootstrap
	}

	if !req.CooldownPreviousUntil.IsZero() && req.CooldownPreviousUntil.After(now) {
		r.setCooldownLocked(agent, current.ID, req.CooldownPreviousUntil, reason, "")
	} else if req.CooldownPreviousSeconds > 0 {
		r.setCooldownLocked(agent, current.ID, now.Add(time.Duration(req.CooldownPreviousSeconds)*time.Second), reason, "")
	}
	// Switching explicitly to targetBackend clears any stale cooldown on it.
	_ = r.routes.update(agent, func(state *AgentRouteRecord) {
		st := state.Backends[targetBackend.ID]
		st.CooldownUntil = time.Time{}
		st.CooldownReason = ""
		state.Backends[targetBackend.ID] = st
	})

	handoffRec := r.executeTransitionLocked(ctx, agent, a, current, targetBackend, trigger, reason, quiesce, req.ActiveThread, req.PendingSource, req.PendingText, now)

	out := SwitchResult{
		Changed:                true,
		QuiescedPrevious:       quiesce,
		HandoffMarkdownPath:    handoffRec.MarkdownPath,
		HandoffJSONPath:        handoffRec.JSONPath,
		PreviousTranscriptPath: handoffRec.PreviousContext.TranscriptPath,
	}

	nextAdapter, hasAdapter := r.adapters[targetBackend.Runtime]
	nextTarget := r.TargetForBackend(agent, targetBackend)
	if hasAdapter && nextAdapter.Capabilities().Start {
		if starter, ok := nextAdapter.(localruntime.Starter); ok && nextAdapter.Presence(ctx, nextTarget) == localruntime.Offline {
			if err := starter.Start(ctx, nextTarget); err == nil {
				out.StartedNext = true
			} else {
				out.BootstrapError = fmt.Sprintf("start target backend %s: %v", targetBackend.ID, err)
			}
		}
	}

	if bootstrap && hasAdapter && out.BootstrapError == "" {
		env := localruntime.Envelope{
			ID:            localruntime.NewEnvelopeID(),
			ReceivedAt:    now.Format(time.RFC3339Nano),
			Source:        "handoff",
			Channel:       "handoff",
			SelectedAgent: agent,
			Text:          "Provider handoff memory recovery",
		}
		res := nextAdapter.Deliver(ctx, nextTarget, localruntime.Request{
			Envelope: env,
			Prompt:   buildRecoveryBootstrapPrompt(handoffRec),
		})
		if res.Status == localruntime.Failed {
			out.BootstrapError = errText(res.Err)
			_ = r.routes.update(agent, func(state *AgentRouteRecord) {
				state.PendingHandoff = handoffRec.JSONPath
			})
		} else {
			out.BootstrapDelivered = true
		}
	} else if handoffRec.JSONPath != "" {
		_ = r.routes.update(agent, func(state *AgentRouteRecord) {
			state.PendingHandoff = handoffRec.JSONPath
		})
	}

	out.Route = r.agentRouteStatus(ctx, agent)
	return out, nil
}

// SetBackendCooldown marks a backend as cooled down (or clears its cooldown).
// When Failover is true and the cooled backend is currently active, it
// immediately switches to the next non-cooled backend in the pool.
func (r *Router) SetBackendCooldown(ctx context.Context, req CooldownRequest) (SwitchResult, error) {
	agent := strings.TrimSpace(req.Agent)
	a, ok := r.cfg.Agents[agent]
	if !ok {
		return SwitchResult{}, fmt.Errorf("agent %q is not configured", agent)
	}
	backend, ok := a.FindBackend(req.Backend)
	if !ok {
		return SwitchResult{}, fmt.Errorf("backend %q is not configured for agent %q", req.Backend, agent)
	}

	mu := r.agentLock(agent)
	mu.Lock()
	now := r.clock()
	reason := strings.TrimSpace(req.Reason)
	if req.Clear {
		_ = r.routes.update(agent, func(state *AgentRouteRecord) {
			st := state.Backends[backend.ID]
			st.CooldownUntil = time.Time{}
			st.CooldownReason = ""
			state.Backends[backend.ID] = st
		})
		status := r.agentRouteStatus(ctx, agent)
		mu.Unlock()
		return SwitchResult{Route: status, Changed: false}, nil
	}
	if reason == "" {
		reason = "quota_exhausted"
	}
	dur := a.FailoverCooldown(backend)
	if req.DurationSeconds > 0 {
		dur = time.Duration(req.DurationSeconds) * time.Second
	}
	until := now.Add(dur).UTC()
	r.setCooldownLocked(agent, backend.ID, until, reason, "")

	var failoverTarget configv2.Backend
	shouldFailover := false
	if req.Failover && r.ActiveBackend(agent).ID == backend.ID {
		rec := r.routes.get(agent)
		candidates := r.candidateOrder(a, rec, backend, now)
		for _, c := range candidates {
			if c.ID != backend.ID {
				failoverTarget = c
				shouldFailover = true
				break
			}
		}
	}
	if !shouldFailover {
		status := r.agentRouteStatus(ctx, agent)
		mu.Unlock()
		return SwitchResult{Route: status, Changed: false}, nil
	}
	mu.Unlock()

	return r.SwitchBackend(ctx, SwitchRequest{
		Agent:                 agent,
		Backend:               failoverTarget.ID,
		Reason:                reason,
		Trigger:               "cooldown_failover",
		CooldownPreviousUntil: until,
		Now:                   now,
	})
}

// LatestHandoff reads the most recent handoff record written in the agent's
// workspace.
func (r *Router) LatestHandoff(agent string) (*HandoffRecord, error) {
	a, ok := r.cfg.Agents[strings.TrimSpace(agent)]
	if !ok {
		return nil, fmt.Errorf("agent %q is not configured", agent)
	}
	return readHandoffJSON(a.Workspace)
}
