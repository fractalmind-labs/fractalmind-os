package agentrequest

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/runtimeadapter"
)

// Chain is what the Host of the asked Agent reads and writes.
type Chain interface {
	ReadLiveAgentRequest(context.Context, string) (nodecommand.AgentRequest, nodecommand.AgentLink, error)
}
type Ledger interface {
	Address() string
	Begin(context.Context, nodecommand.AgentRequest, nodecommand.AgentLink) (nodecommand.AgentRequest, error)
	Finish(context.Context, nodecommand.AgentRequest, uint8, uint64, string) error
}

// Reply is the answer. ResultHash stands on the chain too, so the asking side
// can tell whether the Coordinator passed on the real one.
type Reply struct {
	RequestID string                              `json:"request_id"`
	Status    string                              `json:"status"`
	Code      string                              `json:"code,omitempty"`
	Message   string                              `json:"message,omitempty"`
	Outcome   *runtimeadapter.AgentRequestOutcome `json:"outcome,omitempty"`
	// RawOutcome is the exact text ResultHash covers.
	RawOutcome string `json:"raw_outcome,omitempty"`
	ResultHash string `json:"result_hash,omitempty"`
}

const (
	StatusDone    = "done"
	StatusFailed  = "failed"
	StatusRefused = "refused"
	StatusUnknown = "needs_confirmation"
	StatusRunning = "running"
)

// Service answers requests on the Host of the asked Agent.
type Service struct {
	organization string

	chain  Chain
	ledger Ledger
	runner runtimeadapter.AgentRequestRunner
	now    func() time.Time

	mu      sync.Mutex
	replies map[string]*held
}

// held keeps an answer until the request could no longer be repeated, because
// only its hash is stored anywhere else. Asking again returns the same answer
// and never runs anything twice.
type held struct {
	body    string
	until   time.Time
	done    chan struct{}
	reply   Reply
	settled bool
}

func NewService(organizationID string, chain Chain, ledger Ledger, runner runtimeadapter.AgentRequestRunner) *Service {
	return &Service{organization: organizationID, chain: chain, ledger: ledger, runner: runner, now: time.Now, replies: map[string]*held{}}
}

const maxHeld = 256

// Handle checks, claims, runs and settles one request.
func (s *Service) Handle(ctx context.Context, raw []byte) Reply {
	var deliver DeliverBody
	if len(raw) > MaxBody || Decode(raw, &deliver) != nil || !canonicalID.MatchString(deliver.RequestID) {
		return Reply{Status: StatusRefused, Code: string(nodecommand.CodeInvalidEnvelope), Message: "the request is not readable"}
	}
	body, _ := json.Marshal(deliver.Body)
	s.mu.Lock()
	now := s.now()
	for id, h := range s.replies {
		if h.settled && !h.until.After(now) {
			delete(s.replies, id)
		}
	}
	if earlier, ok := s.replies[deliver.RequestID]; ok {
		s.mu.Unlock()
		if earlier.body != string(body) {
			return Reply{RequestID: deliver.RequestID, Status: StatusRefused, Code: string(nodecommand.CodePayloadHashMismatch), Message: "the text differs from the request on the chain"}
		}
		select {
		case <-earlier.done:
			return earlier.reply
		case <-ctx.Done():
			return Reply{RequestID: deliver.RequestID, Status: StatusRunning, Message: "still running"}
		}
	}
	if len(s.replies) >= maxHeld {
		s.mu.Unlock()
		return Reply{RequestID: deliver.RequestID, Status: StatusRefused, Code: "busy", Message: "this Host has too many requests now"}
	}
	mine := &held{body: string(body), until: now.Add(6 * time.Minute), done: make(chan struct{})}
	s.replies[deliver.RequestID] = mine
	s.mu.Unlock()

	reply, started := s.run(deliver)
	s.mu.Lock()
	mine.reply, mine.settled = reply, true
	if !started {
		// Nothing happened, so a later try may find the reason gone.
		delete(s.replies, deliver.RequestID)
	}
	s.mu.Unlock()
	close(mine.done)
	return reply
}

func refusal(id string, err error) Reply {
	code, message := string(nodecommand.CodeOf(err)), "the chain could not be read; nothing was done"
	if code != "" {
		message = err.Error()
	}
	return Reply{RequestID: id, Status: StatusRefused, Code: code, Message: message}
}

// live repeats a read that raced with an unrelated write. Two requests over one
// link change the same object, which says nothing about either being allowed.
func (s *Service) live(ctx context.Context, id string) (nodecommand.AgentRequest, nodecommand.AgentLink, error) {
	for attempt := 0; ; attempt++ {
		request, link, err := s.chain.ReadLiveAgentRequest(ctx, id)
		if !errors.Is(err, nodecommand.ErrChainSnapshotChanged) || attempt == 4 {
			return request, link, err
		}
		select {
		case <-ctx.Done():
			return request, link, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// run owns its own context: the caller may hang up, and a claimed request must
// still be settled.
func (s *Service) run(deliver DeliverBody) (Reply, bool) {
	id := deliver.RequestID
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	request, link, err := s.live(ctx, id)
	if err != nil {
		return refusal(id, err), false
	}
	if link.OrganizationID != s.organization || request.ToHost != s.ledger.Address() || link.To.HostAddress != s.ledger.Address() {
		return refusal(id, &nodecommand.RejectionError{Code: nodecommand.CodeWrongTarget, Message: "this request is for another Host"}), false
	}
	if request.State != nodecommand.AgentRequestQueued {
		return refusal(id, &nodecommand.RejectionError{Code: nodecommand.CodeReplay, Message: "this request already started"}), false
	}
	if err = request.Check(deliver.Body); err != nil {
		return refusal(id, err), false
	}
	started, err := s.ledger.Begin(ctx, request, link)
	if err != nil {
		if nodecommand.CodeOf(err) == nodecommand.CodeExecutionUnknown {
			return Reply{RequestID: id, Status: StatusUnknown, Code: string(nodecommand.CodeExecutionUnknown), Message: err.Error()}, true
		}
		return refusal(id, err), false
	}
	check := func(ctx context.Context) error {
		current, _, err := s.live(ctx, id)
		if err != nil {
			return err
		}
		if current.State != nodecommand.AgentRequestRunning || current.AttemptID != started.AttemptID {
			return &nodecommand.RejectionError{Code: nodecommand.CodeRevoked, Message: "this attempt no longer owns the request"}
		}
		return nil
	}
	outcome := s.runner.RunAgentRequest(ctx, runtimeadapter.AgentRequestRun{
		RequestID: id, Instance: link.To.InstanceID, WorkspaceHash: link.WorkspaceHash, Action: request.Action,
		Body: deliver.Body, Deadline: time.UnixMilli(request.ExpiresAtMS), Check: check,
	})
	text, err := json.Marshal(outcome)
	if err != nil {
		outcome = runtimeadapter.AgentRequestOutcome{Code: "operation_unconfirmed", Used: outcome.Used}
		text, _ = json.Marshal(outcome)
	}
	reply := Reply{RequestID: id, Status: StatusDone, Code: outcome.Code, Outcome: &outcome, RawOutcome: string(text), ResultHash: nodecommand.AgentResultHash(deliver.Body.Salt, text)}
	state := nodecommand.AgentRequestSucceeded
	switch {
	case !outcome.Known:
		state, reply.Status = nodecommand.AgentRequestNeedsConfirmation, StatusUnknown
	case outcome.OK:
	case outcome.Code == "cancelled":
		state, reply.Status = nodecommand.AgentRequestCancelled, StatusFailed
	default:
		state, reply.Status = nodecommand.AgentRequestFailed, StatusFailed
	}
	if err = s.ledger.Finish(ctx, started, state, outcome.Used, reply.ResultHash); err != nil {
		log.Printf("[agents] request %s ended but was not recorded: %v", id, err)
		reply.Status, reply.Message = StatusUnknown, "it ran, but its outcome is not on the chain yet"
	}
	return reply, true
}
