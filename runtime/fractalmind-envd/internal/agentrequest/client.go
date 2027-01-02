package agentrequest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentdirectory"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/wsauth"
)

// AskerChain is what the asking Host reads for itself.
type AskerChain interface {
	ReadAgentLinks(context.Context, string) ([]nodecommand.AgentLink, []nodecommand.UnusableLink, error)
	ReadAgentRequest(context.Context, string) (nodecommand.AgentRequest, error)
}
type AskerLedger interface {
	Create(context.Context, nodecommand.AgentLink, uint8, string, string, nodecommand.AgentRequestBody, time.Time) (nodecommand.AgentRequest, error)
}

// Client speaks for one Agent on this Host.
type Client struct {
	Endpoint string
	Scope    Scope
	AgentID  string
	Signer   wsauth.Signer
	Chain    AskerChain
	Ledger   AskerLedger
	HTTP     *http.Client
	Now      func() time.Time
}

// RelayError is the Coordinator's short answer when it will not help.
type RelayError struct{ Code string }

func (e *RelayError) Error() string {
	switch e.Code {
	case "not_listed":
		return agentdirectory.ErrNotListed.Error()
	case "unreachable":
		return agentdirectory.ErrUnreachable.Error()
	case "none_online":
		return agentdirectory.ErrNoneOnline.Error()
	}
	return "the Coordinator refused: " + e.Code
}

func (c *Client) post(ctx context.Context, kind string, body, out any) error {
	packet, err := Seal(c.Signer, c.Scope, c.AgentID, kind, body, c.Now())
	if err != nil {
		return err
	}
	raw, err := json.Marshal(packet)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.Endpoint, "/")+"/host/v1/agents/"+kind, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &problem) != nil || problem.Error == "" {
			problem.Error = response.Status
		}
		return &RelayError{problem.Error}
	}
	return json.Unmarshal(data, out)
}

// List is this Agent's directory.
func (c *Client) List(ctx context.Context) (agentdirectory.Listing, error) {
	var out agentdirectory.Listing
	err := c.post(ctx, KindList, struct{}{}, &out)
	return out, err
}

// Question is one thing to ask. Exactly one of Role and To is set.
type Question struct {
	Role, To, Action, Message, Task string
	Paths                           map[string][]string
	MaxCalls                        uint64
	Timeout                         time.Duration
}

// Answer is what came back, tied to the chain record it belongs to.
type Answer struct {
	RequestID string                   `json:"request_id"`
	LinkID    string                   `json:"link_id"`
	Selection agentdirectory.Selection `json:"selection"`
	Status    string                   `json:"status"`
	Code      string                   `json:"code,omitempty"`
	Message   string                   `json:"message,omitempty"`
	Result    json.RawMessage          `json:"result,omitempty"`
	Spent     uint64                   `json:"tool_calls_used"`
	// Recorded is true once the chain holds the hash of exactly this answer.
	Recorded bool `json:"recorded"`
}

func randomHex(n int) (string, error) {
	raw := make([]byte, n)
	_, err := rand.Read(raw)
	return hex.EncodeToString(raw), err
}

// Ask chooses, records the request on the chain, hands over the text and checks
// the answer against the chain.
func (c *Client) Ask(ctx context.Context, q Question) (Answer, error) {
	var out Answer
	if (q.Role == "") == (q.To == "") {
		return out, fmt.Errorf("name either a role or one Agent")
	}
	if q.Timeout <= 0 || q.Timeout > 5*time.Minute {
		q.Timeout = 2 * time.Minute
	}
	var chosen SelectReply
	if err := c.post(ctx, KindSelect, SelectBody{Role: q.Role, AgentID: q.To, Action: q.Action, Calls: nodecommand.Uint64String(q.MaxCalls)}, &chosen); err != nil {
		return out, err
	}
	// The Coordinator only suggests. The link, its role and both Agents are read
	// here again, so it cannot send the question to somebody else.
	links, _, err := c.Chain.ReadAgentLinks(ctx, c.Scope.OrganizationID)
	if err != nil {
		return out, err
	}
	var link *nodecommand.AgentLink
	for i := range links {
		if links[i].ID == chosen.LinkID {
			link = &links[i]
		}
	}
	if link == nil || link.From.ManagedAgentID != c.AgentID || link.From.HostAddress != c.Signer.Address() || link.To.ManagedAgentID != chosen.Selection.AgentID || q.To != "" && link.To.ManagedAgentID != q.To || q.Role != "" && link.Role != q.Role {
		return out, fmt.Errorf("the Coordinator named an Agent this one may not ask")
	}
	salt, err := randomHex(16)
	if err != nil {
		return out, err
	}
	token, err := randomHex(16)
	if err != nil {
		return out, err
	}
	if q.Paths == nil {
		return out, fmt.Errorf("the boundary this link was approved with is required")
	}
	body := nodecommand.AgentRequestBody{Message: q.Message, Task: q.Task, Paths: q.Paths, MaxCalls: nodecommand.Uint64String(q.MaxCalls), Salt: salt}
	if boundary, err := nodecommand.ExecutionBoundaryHash(q.Paths); err != nil || boundary != link.BoundaryHash {
		return out, fmt.Errorf("the paths differ from the ones this link was approved with")
	}
	by := nodecommand.AgentSelectedByInstance
	if q.Role != "" {
		by = nodecommand.AgentSelectedByRole
	}
	request, err := c.Ledger.Create(ctx, *link, by, token, q.Action, body, c.Now().Add(q.Timeout))
	if err != nil {
		return out, err
	}
	out.RequestID, out.LinkID, out.Selection = request.ID, link.ID, chosen.Selection
	var reply Reply
	for {
		err = c.post(ctx, KindDeliver, DeliverBody{RequestID: request.ID, Body: body}, &reply)
		var refused *RelayError
		again := err == nil && reply.Status == StatusRunning || errors.As(err, &refused) && (refused.Code == "no_answer" || refused.Code == "chain_unavailable")
		if !again || c.Now().After(time.UnixMilli(request.ExpiresAtMS)) {
			break
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if err != nil {
		return out, err
	}
	out.Status, out.Code, out.Message = reply.Status, reply.Code, reply.Message
	if reply.Status == StatusRefused || reply.RawOutcome == "" {
		return out, nil
	}
	var outcome struct {
		OK     bool            `json:"ok"`
		Code   string          `json:"code"`
		Result json.RawMessage `json:"result"`
		Used   uint64          `json:"tool_calls_used"`
	}
	if reply.RequestID != request.ID || json.Unmarshal([]byte(reply.RawOutcome), &outcome) != nil {
		return out, fmt.Errorf("the answer is not for this request")
	}
	hash := nodecommand.AgentResultHash(salt, []byte(reply.RawOutcome))
	recorded, err := c.Chain.ReadAgentRequest(ctx, request.ID)
	if err != nil {
		return out, err
	}
	if recorded.ResultHash != "" && recorded.ResultHash != hash {
		// Somebody between the two Hosts changed it.
		return out, fmt.Errorf("the answer differs from the one the asked Host recorded on the chain")
	}
	// Show only what the hash covers.
	out.Recorded = recorded.ResultHash == hash
	out.Code, out.Result, out.Spent = outcome.Code, outcome.Result, outcome.Used
	return out, nil
}
