package nodecommand

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"
	"unicode/utf8"
)

// The runtime whose limits the Host enforces. Nothing else may take a request
// that comes from another Agent.
const boundedRuntime = "bounded-process-v1"

const (
	AgentSelectedByInstance uint8 = 0
	AgentSelectedByRole     uint8 = 1
)

// The states of an AgentRequest use the numbers of a core execution.
const (
	AgentRequestQueued uint8 = iota
	AgentRequestRunning
	AgentRequestSucceeded
	AgentRequestFailed
	AgentRequestNeedsConfirmation
	AgentRequestCancelled
)

type moveAgentRegistry struct {
	ID            moveAddress
	Organizations moveTable
}
type moveAgentLinks struct {
	Live  []moveAddress
	Pairs moveTable
}
type moveAgentParty struct {
	Managed           moveAddress
	ManagedVersion    uint64
	Membership        moveAddress
	MembershipVersion uint64
	Host              moveAddress
}
type moveAgentLink struct {
	ID, Org, Human                   moveAddress
	Generation                       uint64
	From, To                         moveAgentParty
	ToWorkspace                      []byte
	Role                             string
	Version                          uint64
	Revoked                          bool
	Actions                          []string
	Boundary                         []byte
	MaxCalls, Limit, Spent, Reserved uint64
	Expiry                           uint64
	Device, Grant                    moveAddress
	Requests                         moveTable
}
type moveAgentRequest struct {
	ID, Org, Link                      moveAddress
	LinkVersion                        uint64
	From, To                           moveAgentParty
	Token, Action                      string
	SelectedBy                         uint8
	Role                               string
	Boundary, RequestHash              []byte
	Reserved, Spent                    uint64
	Settled                            bool
	State                              uint8
	Cursor                             uint64
	Stop                               bool
	Created, Started, Updated, Expires uint64
	Attempt, ResultHash                []byte
}

// AgentParty is one side of a link, as its Host and membership stand now.
type AgentParty struct {
	ManagedAgentID string `json:"managed_agent_id"`
	InstanceID     string `json:"instance_id"`
	HostAddress    string `json:"host_address"`
	MembershipID   string `json:"membership_id"`
	BindingID      string `json:"binding_id"`
}

// AgentLink is a person's current permission for one Agent to ask another.
type AgentLink struct {
	ID             string       `json:"id"`
	OrganizationID string       `json:"organization_id"`
	HumanID        string       `json:"human_id"`
	Version        Uint64String `json:"version"`
	From           AgentParty   `json:"from"`
	To             AgentParty   `json:"to"`
	Role           string       `json:"role"`
	Actions        []string     `json:"actions"`
	BoundaryHash   string       `json:"boundary_hash"`
	MaxCalls       Uint64String `json:"max_calls"`
	Remaining      Uint64String `json:"remaining_calls"`
	ExpiresAtMS    int64        `json:"expires_at_ms"`
	// WorkspaceHash is the directory the asked instance was linked with. Only
	// its own Host needs it.
	WorkspaceHash string `json:"-"`

	requests string
}

// UnusableLink says why a live link grants nothing right now. It names only the
// link: a reader without a right to the other side learns nothing about it.
type UnusableLink struct {
	ID     string        `json:"id"`
	Code   RejectionCode `json:"code"`
	Reason string        `json:"reason"`
	From   string        `json:"-"`
}

// AgentRequest is one request as the chain holds it.
type AgentRequest struct {
	ID, LinkID, Token, Action, Role          string
	LinkVersion                              uint64
	FromAgentID, FromHost, ToAgentID, ToHost string
	SelectedBy, State                        uint8
	BoundaryHash, RequestHash, AttemptID     string
	ResultHash                               string
	Reserved, Spent, Cursor                  uint64
	StopRequested                            bool
	ExpiresAtMS                              int64
}

// WithAgentLinks tells the resolver which package and registry hold the links
// of this network. Without it every link read fails: there is no default.
func (s *ChainAuthorityResolver) WithAgentLinks(originalPackageID, registryID string) error {
	pkg, err := chainAddress(originalPackageID)
	if err != nil {
		return fmt.Errorf("collaboration package ID is required")
	}
	registry, err := chainAddress(registryID)
	if err != nil {
		return fmt.Errorf("collaboration registry ID is required")
	}
	if pkg.String() == s.packageID {
		return fmt.Errorf("the collaboration package is separate from the core protocol")
	}
	s.collabPackageID, s.collabRegistryID = pkg.String(), registry.String()
	return nil
}

// ReadAgentLinks rebuilds the directory of one organization from the chain
// alone. A failed read is an error and never an empty directory.
func (s *ChainAuthorityResolver) ReadAgentLinks(ctx context.Context, orgID string) ([]AgentLink, []UnusableLink, error) {
	if s.collabPackageID == "" {
		return nil, nil, fmt.Errorf("Agent links are not configured")
	}
	r := &chainRead{resolver: s, versions: map[string]uint64{}}
	org, index, err := s.connectionDirectory(ctx, r, orgID)
	if err != nil {
		return nil, nil, err
	}
	var registry moveAgentRegistry
	if err = r.object(ctx, s.collabRegistryID, "collaboration::Registry", &registry); err != nil {
		return nil, nil, err
	}
	var live moveAgentLinks
	err = r.field(ctx, registry.Organizations.ID.String(), structKeyTag("0x2", "object", "ID"), org.ID[:], "0x2::object::ID", s.collabPackageID+"::collaboration::Links", &live)
	if errors.Is(err, ErrChainObjectNotFound) {
		return []AgentLink{}, []UnusableLink{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	now, err := s.ChainTime(ctx)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(live.Live))
	for i, id := range live.Live {
		ids[i] = id.String()
	}
	if err = r.prefetchObjects(ctx, ids); err != nil {
		return nil, nil, err
	}
	links, unusable := []AgentLink{}, []UnusableLink{}
	for _, id := range ids {
		var link moveAgentLink
		if err = r.object(ctx, id, "collaboration::AgentLink", &link); err != nil {
			return nil, nil, err
		}
		current, err := r.currentAgentLink(ctx, org, index, link, now)
		if err == nil {
			links = append(links, current)
			continue
		}
		var rejection *RejectionError
		if !errors.As(err, &rejection) {
			return nil, nil, err
		}
		unusable = append(unusable, UnusableLink{ID: id, Code: rejection.Code, Reason: rejection.Message, From: link.From.Managed.String()})
	}
	if _, err = r.versionPin(ctx, ErrChainSnapshotChanged); err != nil {
		return nil, nil, err
	}
	return links, unusable, nil
}

// currentAgentLink repeats what the contract checks when a request is made or
// started. A rejection means the link grants nothing; any other error means
// that could not be found out.
func (r *chainRead) currentAgentLink(ctx context.Context, org moveOrganization, index moveHostIndex, link moveAgentLink, now int64) (AgentLink, error) {
	var out AgentLink
	if link.Org != org.ID {
		return out, reject(CodeWrongScope, "link belongs to another organization", nil)
	}
	if link.Version == 0 || len(link.Boundary) != 32 || len(link.ToWorkspace) != 32 || len(link.Actions) == 0 || len(link.Actions) > 3 || link.Role == "" || len(link.Role) > 64 ||
		link.MaxCalls > 1000 || link.MaxCalls > link.Limit || link.Spent > link.Limit || link.Reserved > link.Limit-link.Spent || link.Expiry > math.MaxInt64 || link.From.Managed == link.To.Managed {
		return out, fmt.Errorf("invalid Agent link layout or ledger")
	}
	for i, action := range link.Actions {
		if !agentAction(action) || slices.Contains(link.Actions[:i], action) {
			return out, fmt.Errorf("invalid Agent link actions")
		}
	}
	if link.Revoked {
		return out, reject(CodeRevoked, "link was revoked", nil)
	}
	if now < 0 || uint64(now) >= link.Expiry {
		return out, reject(CodeExpired, "link expired", nil)
	}
	var human moveHuman
	if err := r.object(ctx, link.Human.String(), "identity::HumanIdentity", &human); err != nil {
		return out, err
	}
	if human.Generation != link.Generation {
		return out, reject(CodeRevoked, "the identity that allowed this link was recovered since", nil)
	}
	from, _, err := r.agentParty(ctx, org, index, link.From, now)
	if err != nil {
		return out, err
	}
	to, managed, err := r.agentParty(ctx, org, index, link.To, now)
	if err != nil {
		return out, err
	}
	if managed.Runtime != boundedRuntime {
		return out, reject(CodeRuntimeUnsupported, "the asked instance does not enforce limits", nil)
	}
	if !bytes.Equal(managed.Workspace, link.ToWorkspace) {
		return out, reject(CodeRevoked, "the asked instance moved to another workspace", nil)
	}
	return AgentLink{
		ID: link.ID.String(), OrganizationID: link.Org.String(), HumanID: link.Human.String(), Version: Uint64String(link.Version),
		From: from, To: to, Role: link.Role, Actions: append([]string(nil), link.Actions...), BoundaryHash: hex.EncodeToString(link.Boundary),
		MaxCalls: Uint64String(link.MaxCalls), Remaining: Uint64String(link.Limit - link.Spent - link.Reserved), ExpiresAtMS: int64(link.Expiry),
		WorkspaceHash: hex.EncodeToString(link.ToWorkspace), requests: link.Requests.ID.String(),
	}, nil
}

func (r *chainRead) agentParty(ctx context.Context, org moveOrganization, index moveHostIndex, party moveAgentParty, now int64) (AgentParty, moveManaged, error) {
	var out AgentParty
	var managed moveManaged
	var active moveAddress
	err := r.field(ctx, index.ActiveHosts.ID.String(), []byte{4}, party.Host[:], "address", "0x2::object::ID", &active)
	if errors.Is(err, ErrChainObjectNotFound) {
		return out, managed, reject(CodeRevoked, "a Host left the organization", nil)
	}
	if err != nil {
		return out, managed, err
	}
	if active != party.Membership {
		return out, managed, reject(CodeRevoked, "a Host rejoined; the link must be confirmed again", nil)
	}
	var member moveMembership
	if err = r.object(ctx, party.Membership.String(), "host::HostMembership", &member); err != nil {
		return out, managed, err
	}
	if member.Org != org.ID || member.Host != party.Host || member.Revoked || member.Version != party.MembershipVersion {
		return out, managed, reject(CodeRevoked, "a Host membership changed or was revoked", nil)
	}
	if uint64(now) >= member.Expiry {
		return out, managed, reject(CodeExpired, "a Host membership expired", nil)
	}
	var binding moveCoordinator
	if err = r.object(ctx, member.Binding.String(), "host::CoordinatorBinding", &binding); err != nil {
		return out, managed, err
	}
	if binding.Org != org.ID || binding.Revoked || binding.Version == 0 {
		return out, managed, reject(CodeRevoked, "a Host's Coordinator was revoked", nil)
	}
	if err = r.object(ctx, party.Managed.String(), "host::ManagedAgent", &managed); err != nil {
		return out, managed, err
	}
	if managed.Org != org.ID || managed.Membership != member.ID || managed.Host != member.Host || managed.Revoked || managed.Version != party.ManagedVersion {
		return out, managed, reject(CodeRevoked, "an instance changed or was revoked", nil)
	}
	if !managed.Control {
		return out, managed, reject(CodeUnauthorized, "an observed instance cannot take part", nil)
	}
	return AgentParty{ManagedAgentID: managed.ID.String(), InstanceID: managed.Instance, HostAddress: member.Host.String(), MembershipID: member.ID.String(), BindingID: binding.ID.String()}, managed, nil
}

// FindAgentRequest returns the request a token names under this link, and false
// when there is none.
func (s *ChainAuthorityResolver) FindAgentRequest(ctx context.Context, link AgentLink, token string) (string, bool, error) {
	r := &chainRead{resolver: s, versions: map[string]uint64{}}
	var id moveAddress
	err := r.field(ctx, link.requests, structKeyTag("0x1", "string", "String"), appendBCSBytes(nil, []byte(token)), "0x1::string::String", "0x2::object::ID", &id)
	if errors.Is(err, ErrChainObjectNotFound) {
		return "", false, nil
	}
	return id.String(), err == nil, err
}

// ReadAgentRequest reads one request as it is, whatever became of its link.
func (s *ChainAuthorityResolver) ReadAgentRequest(ctx context.Context, requestID string) (AgentRequest, error) {
	r := &chainRead{resolver: s, versions: map[string]uint64{}}
	request, err := r.agentRequest(ctx, requestID)
	if err != nil {
		return AgentRequest{}, err
	}
	return request.project(), nil
}

// ReadLiveAgentRequest also proves that the request may still act: its link is
// current, unchanged since the request, and nobody asked it to stop.
func (s *ChainAuthorityResolver) ReadLiveAgentRequest(ctx context.Context, requestID string) (AgentRequest, AgentLink, error) {
	var request AgentRequest
	var link AgentLink
	r := &chainRead{resolver: s, versions: map[string]uint64{}}
	raw, err := r.agentRequest(ctx, requestID)
	if err != nil {
		return request, link, err
	}
	org, index, err := s.connectionDirectory(ctx, r, raw.Org.String())
	if err != nil {
		return request, link, err
	}
	var source moveAgentLink
	if err = r.object(ctx, raw.Link.String(), "collaboration::AgentLink", &source); err != nil {
		return request, link, err
	}
	now, err := s.ChainTime(ctx)
	if err != nil {
		return request, link, err
	}
	if link, err = r.currentAgentLink(ctx, org, index, source, now); err != nil {
		return request, link, err
	}
	if raw.LinkVersion != source.Version || raw.From != source.From || raw.To != source.To || raw.Role != source.Role || !bytes.Equal(raw.Boundary, source.Boundary) || !slices.Contains(source.Actions, raw.Action) {
		return request, link, reject(CodeRevoked, "the link changed since this request", nil)
	}
	if raw.Stop {
		return request, link, reject(CodeRevoked, "the request was stopped", nil)
	}
	if raw.State != AgentRequestQueued && raw.State != AgentRequestRunning {
		return request, link, reject(CodeReplay, "the request already ended", nil)
	}
	if uint64(now) >= raw.Expires {
		return request, link, reject(CodeExpired, "the request expired", nil)
	}
	if _, err = r.versionPin(ctx, ErrChainSnapshotChanged); err != nil {
		return request, link, err
	}
	return raw.project(), link, nil
}

func (r *chainRead) agentRequest(ctx context.Context, id string) (moveAgentRequest, error) {
	var request moveAgentRequest
	address, err := chainAddress(id)
	if err != nil || address.String() != id {
		return request, reject(CodeInvalidEnvelope, "canonical request ID required", nil)
	}
	if r.resolver.collabPackageID == "" {
		return request, fmt.Errorf("Agent links are not configured")
	}
	if err = r.object(ctx, id, "collaboration::AgentRequest", &request); err != nil {
		return request, err
	}
	if !agentAction(request.Action) || len(request.Boundary) != 32 || len(request.RequestHash) != 32 || request.State > AgentRequestCancelled || request.Cursor == 0 || request.Spent > request.Reserved ||
		request.Expires > math.MaxInt64 || request.SelectedBy > AgentSelectedByRole || len(request.Attempt) != 0 && len(request.Attempt) != 32 || len(request.ResultHash) != 0 && len(request.ResultHash) != 32 ||
		(request.Reserved > 0) != (request.Action == "file.read") {
		return request, fmt.Errorf("invalid Agent request layout")
	}
	return request, nil
}
func (m moveAgentRequest) project() AgentRequest {
	return AgentRequest{
		ID: m.ID.String(), LinkID: m.Link.String(), LinkVersion: m.LinkVersion, Token: m.Token, Action: m.Action, Role: m.Role,
		FromAgentID: m.From.Managed.String(), FromHost: m.From.Host.String(), ToAgentID: m.To.Managed.String(), ToHost: m.To.Host.String(),
		SelectedBy: m.SelectedBy, State: m.State, BoundaryHash: hex.EncodeToString(m.Boundary), RequestHash: hex.EncodeToString(m.RequestHash),
		AttemptID: hex.EncodeToString(m.Attempt), ResultHash: hex.EncodeToString(m.ResultHash), Reserved: m.Reserved, Spent: m.Spent, Cursor: m.Cursor,
		StopRequested: m.Stop, ExpiresAtMS: int64(m.Expires),
	}
}

func agentAction(action string) bool {
	return action == "ask" || action == "status" || action == "file.read"
}

// AgentRequestBody is what one Agent asks another. Only its hash is public, so
// it carries a random salt: without one, anybody could test guesses at a short
// question against the chain.
type AgentRequestBody struct {
	Message  string              `json:"message"`
	Task     string              `json:"task,omitempty"`
	Paths    map[string][]string `json:"paths"`
	MaxCalls Uint64String        `json:"max_calls"`
	Salt     string              `json:"salt"`
}

// ParseAgentRequestBody accepts exactly the fields above.
func ParseAgentRequestBody(data []byte) (AgentRequestBody, error) {
	var body AgentRequestBody
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		return body, reject(CodeInvalidEnvelope, "invalid Agent request body", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return body, reject(CodeInvalidEnvelope, "trailing Agent request data", nil)
	}
	return body, nil
}

// Hash binds the text, the task, the boundary and the call limit.
func (b AgentRequestBody) Hash(action string) (string, error) {
	salt, err := hex.DecodeString(b.Salt)
	if err != nil || len(salt) != 16 || hex.EncodeToString(salt) != b.Salt {
		return "", reject(CodeInvalidEnvelope, "a 16-byte salt is required", nil)
	}
	tools := action == "file.read"
	if !agentAction(action) || !utf8.ValidString(b.Message) || b.Message == "" || len(b.Message) > 4096 || !utf8.ValidString(b.Task) || len(b.Task) > 16384 || b.MaxCalls > 1000 || tools != (b.MaxCalls > 0) || tools != (b.Task != "") {
		return "", reject(CodeInvalidEnvelope, "invalid Agent request text, task or budget", nil)
	}
	boundary, err := ExecutionBoundaryHash(b.Paths)
	if err != nil {
		return "", reject(CodeInvalidEnvelope, "invalid Agent request boundary", err)
	}
	raw, _ := hex.DecodeString(boundary)
	out := append([]byte("fractalmind.agent-request.v1"), 1)
	out = appendBCSBytes(out, salt)
	out = appendBCSBytes(out, []byte(action))
	out = appendBCSBytes(out, []byte(b.Message))
	out = appendBCSBytes(out, []byte(b.Task))
	out = appendBCSBytes(out, raw)
	out = binary.LittleEndian.AppendUint64(out, uint64(b.MaxCalls))
	hash := sha256.Sum256(out)
	return hex.EncodeToString(hash[:]), nil
}

// AgentResultHash covers the exact answer, salted like the request.
func AgentResultHash(salt string, result []byte) string {
	hash := sha256.Sum256(append([]byte("fractalmind.agent-result.v1:"+salt+":"), result...))
	return hex.EncodeToString(hash[:])
}

// Check proves that this body is the one the chain request committed to.
func (r AgentRequest) Check(body AgentRequestBody) error {
	hash, err := body.Hash(r.Action)
	if err != nil {
		return err
	}
	boundary, err := ExecutionBoundaryHash(body.Paths)
	if err != nil {
		return err
	}
	if hash != r.RequestHash || boundary != r.BoundaryHash || uint64(body.MaxCalls) != r.Reserved {
		return reject(CodePayloadHashMismatch, "the text differs from the request on the chain", nil)
	}
	return nil
}

// Remaining is the time left to answer.
func (r AgentRequest) Remaining(now time.Time) time.Duration {
	return time.UnixMilli(r.ExpiresAtMS).Sub(now)
}
