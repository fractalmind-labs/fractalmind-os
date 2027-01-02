package nodecommand

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

const collabTestPackage = "0x0000000000000000000000000000000000000000000000000000000000000077"

type linkFixture struct {
	*chainFixture
	registry moveAgentRegistry
	links    moveAgentLinks
	link     moveAgentLink
	request  moveAgentRequest
	asker    moveManaged
}

func (f *linkFixture) save(t *testing.T, id moveAddress, kind string, value any) {
	t.Helper()
	f.saveObject(t, id, kind, value)
	object := f.objects[id.String()]
	object.Type = collabTestPackage + "::" + kind
	f.objects[object.ID] = object
}
func (f *linkFixture) store(t *testing.T) {
	t.Helper()
	f.sync(t)
	clock := addressNumber(6)
	f.objects[clock.String()] = ChainObject{ID: clock.String(), Type: "0x2::clock::Clock", Shared: true, Version: 1, Content: binary.LittleEndian.AppendUint64(append([]byte(nil), clock[:]...), 1700000000000)}
	f.saveObject(t, f.asker.ID, "host::ManagedAgent", f.asker)
	f.save(t, f.registry.ID, "collaboration::Registry", f.registry)
	f.saveField(t, f.registry.Organizations.ID, structKeyTag("0x2", "object", "ID"), f.org.ID[:], "0x2::object::ID", collabTestPackage+"::collaboration::Links", f.links)
	f.save(t, f.link.ID, "collaboration::AgentLink", f.link)
	f.save(t, f.request.ID, "collaboration::AgentRequest", f.request)
	f.saveField(t, f.link.Requests.ID, structKeyTag("0x1", "string", "String"), appendBCSBytes(nil, []byte(f.request.Token)), "0x1::string::String", "0x2::object::ID", f.request.ID)
}
func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	base := newChainFixture(t)
	// The base fixture's binding sits on the address of the Sui Clock.
	base.coordinator.ID, base.member.Binding = addressNumber(67), addressNumber(67)
	f := &linkFixture{chainFixture: base}
	if err := f.resolver.WithAgentLinks(collabTestPackage, addressNumber(60).String()); err != nil {
		t.Fatal(err)
	}
	// Both Agents live on one Host here; the reader treats each side alone.
	f.asker = base.managed
	f.asker.ID, f.asker.Instance, f.asker.Runtime = addressNumber(61), "lead", "agent-manager-v1"
	f.registry = moveAgentRegistry{ID: addressNumber(60), Organizations: moveTable{ID: addressNumber(62), Size: 1}}
	f.links = moveAgentLinks{Live: []moveAddress{addressNumber(63)}, Pairs: moveTable{ID: addressNumber(64), Size: 1}}
	party := func(managed moveManaged) moveAgentParty {
		return moveAgentParty{Managed: managed.ID, ManagedVersion: managed.Version, Membership: base.member.ID, MembershipVersion: base.member.Version, Host: base.member.Host}
	}
	boundary := make([]byte, 32)
	f.link = moveAgentLink{ID: addressNumber(63), Org: base.org.ID, Human: base.human.ID, Generation: 1, From: party(f.asker), To: party(base.managed), ToWorkspace: base.managed.Workspace, Role: "reviewer", Version: 1, Actions: []string{"ask", "file.read"}, Boundary: boundary, MaxCalls: 2, Limit: 5, Spent: 1, Reserved: 1, Expiry: 1700000060000, Device: base.grant.Device, Grant: base.grant.ID, Requests: moveTable{ID: addressNumber(65), Size: 1}}
	f.request = moveAgentRequest{ID: addressNumber(66), Org: base.org.ID, Link: f.link.ID, LinkVersion: 1, From: f.link.From, To: f.link.To, Token: "token", Action: "ask", Role: "reviewer", SelectedBy: 1, Boundary: boundary, RequestHash: boundary, Cursor: 1, Expires: 1700000050000}
	f.store(t)
	return f
}

func TestAgentLinksAreRebuiltFromTheChain(t *testing.T) {
	f := newLinkFixture(t)
	links, unusable, err := f.resolver.ReadAgentLinks(context.Background(), f.org.ID.String())
	if err != nil || len(links) != 1 || len(unusable) != 0 {
		t.Fatalf("%+v %+v %v", links, unusable, err)
	}
	got := links[0]
	if got.Role != "reviewer" || got.To.InstanceID != "worker" || got.From.InstanceID != "lead" || got.Remaining != 3 || got.From.BindingID != f.coordinator.ID.String() {
		t.Fatalf("%+v", got)
	}
	id, found, err := f.resolver.FindAgentRequest(context.Background(), got, "token")
	if err != nil || !found || id != f.request.ID.String() {
		t.Fatal(id, found, err)
	}
	if _, found, err = f.resolver.FindAgentRequest(context.Background(), got, "other"); err != nil || found {
		t.Fatal(found, err)
	}
	request, _, err := f.resolver.ReadLiveAgentRequest(context.Background(), id)
	if err != nil || request.SelectedBy != AgentSelectedByRole || request.ToHost != f.member.Host.String() {
		t.Fatalf("%+v %v", request, err)
	}
}

func TestOnlyBoundedConfirmedAgentsEnterTheDirectory(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*linkFixture)
		code   RejectionCode
	}{
		"revoked link":                    {func(f *linkFixture) { f.link.Revoked = true }, CodeRevoked},
		"expired link":                    {func(f *linkFixture) { f.link.Expiry = 1700000000000 }, CodeExpired},
		"identity recovered":              {func(f *linkFixture) { f.human.Generation = 2 }, CodeRevoked},
		"observed target":                 {func(f *linkFixture) { f.managed.Control = false }, CodeUnauthorized},
		"target without enforced limits":  {func(f *linkFixture) { f.managed.Runtime = "agent-manager-v1" }, CodeRuntimeUnsupported},
		"target moved":                    {func(f *linkFixture) { f.managed.Workspace[0] = 1; f.link.ToWorkspace = make([]byte, 32) }, CodeRevoked},
		"target changed":                  {func(f *linkFixture) { f.managed.Version = 2 }, CodeRevoked},
		"asking Agent revoked":            {func(f *linkFixture) { f.asker.Revoked = true }, CodeRevoked},
		"Host revoked":                    {func(f *linkFixture) { f.member.Revoked = true }, CodeRevoked},
		"Host membership expired":         {func(f *linkFixture) { f.member.Expiry = 1700000000000 }, CodeExpired},
		"Coordinator revoked":             {func(f *linkFixture) { f.coordinator.Revoked = true }, CodeRevoked},
		"Host membership from before":     {func(f *linkFixture) { f.link.To.Membership = addressNumber(90) }, CodeRevoked},
		"link signed for another tenancy": {func(f *linkFixture) { f.link.Org = addressNumber(91) }, CodeWrongScope},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture(t)
			test.change(f)
			f.store(t)
			links, unusable, err := f.resolver.ReadAgentLinks(context.Background(), f.cap.Org.String())
			if err != nil || len(links) != 0 || len(unusable) != 1 || unusable[0].Code != test.code {
				t.Fatalf("%+v %+v %v", links, unusable, err)
			}
			if name != "link signed for another tenancy" {
				if _, _, err = f.resolver.ReadLiveAgentRequest(context.Background(), f.request.ID.String()); err == nil {
					t.Fatal("a request still runs on that link")
				}
			}
		})
	}
}

func TestARequestDiesWithTheLinkVersionItWasMadeUnder(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*linkFixture)
		code   RejectionCode
	}{
		"new terms":      {func(f *linkFixture) { f.link.Version = 2 }, CodeRevoked},
		"action removed": {func(f *linkFixture) { f.link.Actions = []string{"status"} }, CodeRevoked},
		"stopped":        {func(f *linkFixture) { f.request.Stop = true }, CodeRevoked},
		"ended":          {func(f *linkFixture) { f.request.State = AgentRequestSucceeded }, CodeReplay},
		"expired":        {func(f *linkFixture) { f.request.Expires = 1700000000000 }, CodeExpired},
		"another caller": {func(f *linkFixture) { f.request.From.Managed = addressNumber(92) }, CodeRevoked},
	} {
		f := newLinkFixture(t)
		test.change(f)
		f.store(t)
		if _, _, err := f.resolver.ReadLiveAgentRequest(context.Background(), f.request.ID.String()); CodeOf(err) != test.code {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAnUnreadableChainIsNeitherEmptyNorAllowed(t *testing.T) {
	f := newLinkFixture(t)
	f.fail = true
	if _, _, err := f.resolver.ReadAgentLinks(context.Background(), f.org.ID.String()); err == nil {
		t.Fatal("no answer became an empty directory")
	}
	f = newLinkFixture(t)
	f.changeOnRead = f.managed.ID.String()
	f.reads = map[string]int{}
	if _, _, err := f.resolver.ReadAgentLinks(context.Background(), f.org.ID.String()); !errors.Is(err, ErrChainSnapshotChanged) {
		t.Fatal(err)
	}
	// An organization that never made a link has an empty directory.
	f = newLinkFixture(t)
	f.registry.Organizations.ID = addressNumber(93)
	f.save(t, f.registry.ID, "collaboration::Registry", f.registry)
	if links, _, err := f.resolver.ReadAgentLinks(context.Background(), f.org.ID.String()); err != nil || len(links) != 0 {
		t.Fatal(links, err)
	}
	bare := newChainFixture(t)
	if _, _, err := bare.resolver.ReadAgentLinks(context.Background(), bare.org.ID.String()); err == nil {
		t.Fatal("links were read without a configured registry")
	}
	if err := bare.resolver.WithAgentLinks(bare.resolver.packageID, "0x1"); err == nil {
		t.Fatal("the core package was accepted as the collaboration package")
	}
}

func TestAgentRequestBodyHash(t *testing.T) {
	body := AgentRequestBody{Message: "請讀 notes.md", Task: `{"kind":"inspect_text_files","paths":["notes.md"]}`, Paths: map[string][]string{"file.read": {"docs", "."}}, MaxCalls: 2, Salt: "000102030405060708090a0b0c0d0e0f"}
	hash, err := body.Hash("file.read")
	// The SDK test holds the same vector.
	if err != nil || hash != "7df85c380ae7aa08680cb2418dc5dbb8fef8453a3f943b275ed6d7d8feadc07e" {
		t.Fatal(hash, err)
	}
	if got := AgentResultHash(body.Salt, []byte(`{"ok":true}`)); got != "ecbbbe4e90bd7ddb3594bc3c597cc4070adbb16738fc5188ec7add8557d7bb6e" {
		t.Fatal(got)
	}
	other := body
	other.Salt = strings.Repeat("0", 32)
	if again, _ := other.Hash("file.read"); again == hash {
		t.Fatal("the salt changes nothing")
	}
	for name, bad := range map[string]func(*AgentRequestBody) string{
		"no salt":                func(b *AgentRequestBody) string { b.Salt = ""; return "file.read" },
		"short salt":             func(b *AgentRequestBody) string { b.Salt = "00"; return "file.read" },
		"a question with a task": func(b *AgentRequestBody) string { b.MaxCalls = 0; return "ask" },
		"tools without a task":   func(b *AgentRequestBody) string { b.Task = ""; return "file.read" },
		"writing":                func(b *AgentRequestBody) string { return "file.write" },
		"no question":            func(b *AgentRequestBody) string { b.Message = ""; return "file.read" },
	} {
		changed := body
		if _, err := changed.Hash(bad(&changed)); err == nil {
			t.Fatal(name)
		}
	}
	if _, err = ParseAgentRequestBody([]byte(`{"message":"x","paths":{},"max_calls":"0","salt":"","approved":true}`)); err == nil {
		t.Fatal("an unknown field was accepted")
	}
}
