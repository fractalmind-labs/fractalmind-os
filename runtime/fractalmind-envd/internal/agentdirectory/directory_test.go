package agentdirectory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

type fakeLinks struct {
	links    []nodecommand.AgentLink
	unusable []nodecommand.UnusableLink
	err      error
}

func (f fakeLinks) ReadAgentLinks(context.Context, string) ([]nodecommand.AgentLink, []nodecommand.UnusableLink, error) {
	return f.links, f.unusable, f.err
}

func link(id, from, to, role string, remaining uint64) nodecommand.AgentLink {
	return nodecommand.AgentLink{ID: id, Version: 1, From: nodecommand.AgentParty{ManagedAgentID: from, HostAddress: "host-a"}, To: nodecommand.AgentParty{ManagedAgentID: to, InstanceID: "instance-" + to, HostAddress: "host-" + to}, Role: role, Actions: []string{"ask", "file.read"}, MaxCalls: 5, Remaining: nodecommand.Uint64String(remaining)}
}

var lead = Caller{HostAddress: "host-a", ManagedAgentID: "lead"}

func directory(presence map[string]string, links ...nodecommand.AgentLink) *Directory {
	return New("org", fakeLinks{links: links, unusable: []nodecommand.UnusableLink{{ID: "l8", From: "lead", Reason: "link expired"}, {ID: "l9", From: "other", Reason: "secret to others"}}}, func(host, _ string) Presence {
		if state := presence[strings.TrimPrefix(host, "host-")]; state != "" {
			return Presence{State: state, ObservedAtMS: 1}
		}
		return Presence{State: Unknown}
	})
}

func TestListShowsOnlyTheCallersOwnLinks(t *testing.T) {
	d := directory(nil, link("l1", "lead", "qa", "reviewer", 5), link("l2", "other", "vault", "secrets", 5))
	got, err := d.List(context.Background(), lead)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	if len(got.Agents) != 1 || got.Agents[0].AgentID != "qa" || strings.Contains(string(raw), "vault") || strings.Contains(string(raw), "secret") || len(got.Unusable) != 1 {
		t.Fatalf("the listing shows another caller's directory: %s", raw)
	}
	// The same instance ID claimed from another Host sees nothing.
	if other, _ := d.List(context.Background(), Caller{HostAddress: "host-b", ManagedAgentID: "lead"}); len(other.Agents) != 0 {
		t.Fatal("a Host listed the directory of an instance it does not hold")
	}
}

func TestAClearedCacheLosesPresenceAndNothingElse(t *testing.T) {
	links := []nodecommand.AgentLink{link("l1", "lead", "qa", "reviewer", 5)}
	before, _ := directory(map[string]string{"qa": Online}, links...).List(context.Background(), lead)
	after, _ := directory(nil, links...).List(context.Background(), lead)
	if before.Agents[0].Presence.State != Online || after.Agents[0].Presence.State != Unknown {
		t.Fatalf("presence %+v then %+v", before.Agents[0].Presence, after.Agents[0].Presence)
	}
	after.Agents[0].Presence = before.Agents[0].Presence
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatal("clearing the cache changed the directory itself")
	}
}

func TestANamedAgentIsNeverReplaced(t *testing.T) {
	links := []nodecommand.AgentLink{link("l1", "lead", "qa", "reviewer", 5), link("l2", "lead", "qa2", "reviewer", 5)}
	for _, state := range []string{Offline, Unknown, ""} {
		_, _, err := directory(map[string]string{"qa": state, "qa2": Online}, links...).Named(context.Background(), lead, "qa", "ask", 0)
		if !errors.Is(err, ErrUnreachable) {
			t.Fatalf("%q: %v", state, err)
		}
	}
	chosen, selection, err := directory(map[string]string{"qa": Online, "qa2": Online}, links...).Named(context.Background(), lead, "qa", "ask", 0)
	if err != nil || chosen.ID != "l1" || selection.By != "instance" || selection.AgentID != "qa" {
		t.Fatalf("%+v %+v %v", chosen, selection, err)
	}
}

func TestAnInstanceWithoutARightLooksLikeNone(t *testing.T) {
	d := directory(map[string]string{"vault": Online, "qa": Online}, link("l1", "lead", "qa", "reviewer", 1), link("l2", "other", "vault", "secrets", 5))
	for name, ask := range map[string]func() error{
		"another caller's":   func() error { _, _, err := d.Named(context.Background(), lead, "vault", "ask", 0); return err },
		"does not exist":     func() error { _, _, err := d.Named(context.Background(), lead, "nobody", "ask", 0); return err },
		"action not allowed": func() error { _, _, err := d.Named(context.Background(), lead, "qa", "file.write", 1); return err },
		"allowance too low":  func() error { _, _, err := d.Named(context.Background(), lead, "qa", "file.read", 2); return err },
		"another role":       func() error { _, _, err := d.ByRole(context.Background(), lead, "secrets", "ask", 0); return err },
	} {
		if err := ask(); !errors.Is(err, ErrNotListed) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestARoleIsFilledByWhoIsOnlineAndTheChoiceIsRecorded(t *testing.T) {
	links := []nodecommand.AgentLink{link("l1", "lead", "a", "reviewer", 5), link("l2", "lead", "b", "reviewer", 2), link("l3", "lead", "c", "reviewer", 3), link("l4", "lead", "d", "tester", 9)}
	chosen, selection, err := directory(map[string]string{"a": Offline, "b": Online, "c": Online, "d": Online}, links...).ByRole(context.Background(), lead, "reviewer", "ask", 0)
	if err != nil || chosen.ID != "l3" {
		t.Fatalf("%+v %v", chosen, err)
	}
	if selection.By != "role" || selection.Role != "reviewer" || len(selection.Considered) != 3 || selection.Considered[0].Presence != Offline || selection.Reason == "" || selection.AtMS == 0 {
		t.Fatalf("the choice cannot be traced: %+v", selection)
	}
	_, _, err = directory(map[string]string{"a": Offline}, links...).ByRole(context.Background(), lead, "reviewer", "ask", 0)
	if !errors.Is(err, ErrNoneOnline) {
		t.Fatal(err)
	}
}

func TestAFailedChainReadIsNotAnEmptyDirectory(t *testing.T) {
	d := New("org", fakeLinks{err: errors.New("RPC unavailable")}, func(string, string) Presence { return Presence{State: Online} })
	if _, err := d.List(context.Background(), lead); err == nil {
		t.Fatal("an unreadable chain became an empty directory")
	}
}
