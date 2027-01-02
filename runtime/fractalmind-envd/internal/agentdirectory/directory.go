// Package agentdirectory answers which other Agents one Agent may ask.
//
// Every entry comes from a link a person signed on the chain. Whether an
// instance answers now comes from the Coordinator and is only a cache: losing
// it turns "online" into "unknown" and loses no entry and no permission.
package agentdirectory

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

const (
	Online  = "online"
	Offline = "offline"
	// Unknown is not a polite "offline": nothing was seen since the Coordinator
	// started, so nobody can tell.
	Unknown = "unknown"
)

var (
	// ErrNotListed is the one answer for an instance that does not exist, is
	// only observed, or may not be asked by this caller.
	ErrNotListed = errors.New("no Agent you may ask matches this")
	// ErrUnreachable means the named instance is not online. Nobody else is
	// asked in its place.
	ErrUnreachable = errors.New("that Agent cannot be reached now")
	// ErrNoneOnline means the role exists for this caller but nobody in it is
	// online.
	ErrNoneOnline = errors.New("nobody in that role is online now")
)

// Presence is the Coordinator's current view of one instance.
type Presence struct {
	State        string `json:"state"`
	ObservedAtMS int64  `json:"observed_at_ms,omitempty"`
}

// Entry is one Agent the caller may ask. It leaves out the other links of that
// Agent, its Host's name and its workspace.
type Entry struct {
	LinkID         string                   `json:"link_id"`
	LinkVersion    nodecommand.Uint64String `json:"link_version"`
	AgentID        string                   `json:"agent_id"`
	InstanceID     string                   `json:"instance_id"`
	Role           string                   `json:"role"`
	Actions        []string                 `json:"actions"`
	MaxCalls       nodecommand.Uint64String `json:"max_calls"`
	RemainingCalls nodecommand.Uint64String `json:"remaining_calls"`
	ExpiresAtMS    int64                    `json:"expires_at_ms"`
	Presence       Presence                 `json:"presence"`
}

// Listing is one caller's directory. Unusable names the caller's own links that
// grant nothing now, so a person can see why an Agent is missing.
type Listing struct {
	Agents   []Entry                    `json:"agents"`
	Unusable []nodecommand.UnusableLink `json:"unusable,omitempty"`
}

// Selection records who was chosen and who else could have been.
type Selection struct {
	By         string           `json:"by"` // "instance" or "role"
	Role       string           `json:"role"`
	AgentID    string           `json:"agent_id"`
	LinkID     string           `json:"link_id"`
	Reason     string           `json:"reason"`
	Considered []SelectionEntry `json:"considered"`
	AtMS       int64            `json:"at_ms"`
}
type SelectionEntry struct {
	AgentID        string                   `json:"agent_id"`
	Presence       string                   `json:"presence"`
	RemainingCalls nodecommand.Uint64String `json:"remaining_calls"`
}

type LinkReader interface {
	ReadAgentLinks(context.Context, string) ([]nodecommand.AgentLink, []nodecommand.UnusableLink, error)
}
type PresenceReader func(hostAddress, instanceID string) Presence

// Caller is an instance whose Host has already proven itself.
type Caller struct{ HostAddress, ManagedAgentID string }

type Directory struct {
	organization string
	links        LinkReader
	presence     PresenceReader
	now          func() time.Time
}

func New(organizationID string, links LinkReader, presence PresenceReader) *Directory {
	return &Directory{organization: organizationID, links: links, presence: presence, now: time.Now}
}

type candidate struct {
	link  nodecommand.AgentLink
	entry Entry
}

func (d *Directory) candidates(ctx context.Context, caller Caller) ([]candidate, []nodecommand.UnusableLink, error) {
	links, unusable, err := d.links.ReadAgentLinks(ctx, d.organization)
	if err != nil {
		return nil, nil, err
	}
	out := []candidate{}
	for _, link := range links {
		// Both must match: another instance on the same Host has its own links.
		if link.From.ManagedAgentID != caller.ManagedAgentID || link.From.HostAddress != caller.HostAddress {
			continue
		}
		out = append(out, candidate{link, Entry{
			LinkID: link.ID, LinkVersion: link.Version, AgentID: link.To.ManagedAgentID, InstanceID: link.To.InstanceID, Role: link.Role,
			Actions: link.Actions, MaxCalls: link.MaxCalls, RemainingCalls: link.Remaining, ExpiresAtMS: link.ExpiresAtMS,
			Presence: d.presence(link.To.HostAddress, link.To.InstanceID),
		}})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].entry.Role != out[j].entry.Role {
			return out[i].entry.Role < out[j].entry.Role
		}
		return out[i].entry.AgentID < out[j].entry.AgentID
	})
	own := []nodecommand.UnusableLink{}
	for _, link := range unusable {
		if link.From == caller.ManagedAgentID {
			own = append(own, link)
		}
	}
	return out, own, nil
}

// List is everything this caller may ask, online or not.
func (d *Directory) List(ctx context.Context, caller Caller) (Listing, error) {
	found, unusable, err := d.candidates(ctx, caller)
	if err != nil {
		return Listing{}, err
	}
	out := Listing{Agents: []Entry{}, Unusable: unusable}
	for _, c := range found {
		out.Agents = append(out.Agents, c.entry)
	}
	return out, nil
}

func (d *Directory) selection(by string, chosen candidate, reason string, considered []candidate) Selection {
	out := Selection{By: by, Role: chosen.entry.Role, AgentID: chosen.entry.AgentID, LinkID: chosen.entry.LinkID, Reason: reason, Considered: []SelectionEntry{}, AtMS: d.now().UnixMilli()}
	for _, c := range considered {
		out.Considered = append(out.Considered, SelectionEntry{c.entry.AgentID, c.entry.Presence.State, c.entry.RemainingCalls})
	}
	return out
}

func allows(link nodecommand.AgentLink, action string, calls uint64) bool {
	return slices.Contains(link.Actions, action) && calls <= uint64(link.MaxCalls) && calls <= uint64(link.Remaining)
}

// Named finds exactly one instance, or says it cannot be reached.
func (d *Directory) Named(ctx context.Context, caller Caller, agentID, action string, calls uint64) (nodecommand.AgentLink, Selection, error) {
	found, _, err := d.candidates(ctx, caller)
	if err != nil {
		return nodecommand.AgentLink{}, Selection{}, err
	}
	for _, c := range found {
		if c.entry.AgentID != agentID || !allows(c.link, action, calls) {
			continue
		}
		if c.entry.Presence.State != Online {
			return nodecommand.AgentLink{}, Selection{}, ErrUnreachable
		}
		return c.link, d.selection("instance", c, "named by the caller", []candidate{c}), nil
	}
	return nodecommand.AgentLink{}, Selection{}, ErrNotListed
}

// ByRole picks among the Agents a person gave this role for this caller. An
// Agent's own claim about itself is never looked at. The choice is the one with
// the most allowance left, then the lowest ID, so the same facts always give
// the same answer.
func (d *Directory) ByRole(ctx context.Context, caller Caller, role, action string, calls uint64) (nodecommand.AgentLink, Selection, error) {
	found, _, err := d.candidates(ctx, caller)
	if err != nil {
		return nodecommand.AgentLink{}, Selection{}, err
	}
	considered := []candidate{}
	best := -1
	for _, c := range found {
		if c.entry.Role != role || !allows(c.link, action, calls) {
			continue
		}
		considered = append(considered, c)
		if c.entry.Presence.State != Online {
			continue
		}
		if best < 0 || c.entry.RemainingCalls > considered[best].entry.RemainingCalls {
			best = len(considered) - 1
		}
	}
	if len(considered) == 0 {
		return nodecommand.AgentLink{}, Selection{}, ErrNotListed
	}
	if best < 0 {
		return nodecommand.AgentLink{}, Selection{}, ErrNoneOnline
	}
	reason := "the only one online"
	if n := slices.IndexFunc(considered, func(c candidate) bool {
		return c.entry.AgentID != considered[best].entry.AgentID && c.entry.Presence.State == Online
	}); n >= 0 {
		reason = "online, with the most calls left"
	}
	return considered[best].link, d.selection("role", considered[best], reason, considered), nil
}
