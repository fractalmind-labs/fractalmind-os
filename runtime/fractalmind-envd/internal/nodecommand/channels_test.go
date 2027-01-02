package nodecommand

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type channelFixture struct {
	*hostJoinFixture
	directory moveChannelDirectory
	all       moveChannels
	binding   moveChannelBinding
	grant     moveChannelGrant
}

func (f *channelFixture) save(t *testing.T, id moveAddress, kind string, value any) {
	t.Helper()
	f.saveObject(t, id, kind, value)
	object := f.objects[id.String()]
	object.Type = collabTestPackage + "::" + kind
	f.objects[object.ID] = object
}
func (f *channelFixture) store(t *testing.T) {
	t.Helper()
	f.syncJoin(t)
	f.save(t, f.directory.ID, "channel::Directory", f.directory)
	f.saveField(t, f.directory.Organizations.ID, structKeyTag("0x2", "object", "ID"), f.org.ID[:], "0x2::object::ID", collabTestPackage+"::channel::Channels", f.all)
	f.save(t, f.binding.ID, "channel::ChannelBinding", f.binding)
	f.save(t, f.grant.ID, "channel::ChannelGrant", f.grant)
}
func (f *channelFixture) read() ([]HostChannel, error) {
	return f.resolver.ReadHostChannels(context.Background(), f.cap.Org.String(), f.member.PublicKey)
}
func newChannelFixture(t *testing.T) *channelFixture {
	t.Helper()
	base := connectionFixture(t)
	if err := base.resolver.WithChannels(collabTestPackage, addressNumber(60).String()); err != nil {
		t.Fatal(err)
	}
	f := &channelFixture{hostJoinFixture: base}
	table := func(n byte) moveTable { return moveTable{ID: addressNumber(n), Size: 1} }
	hash := make([]byte, 32)
	f.directory = moveChannelDirectory{ID: addressNumber(60), Organizations: table(62)}
	f.all = moveChannels{All: []moveAddress{addressNumber(63)}, Accounts: table(64)}
	f.binding = moveChannelBinding{ID: addressNumber(63), Org: base.org.ID, Kind: "telegram", ChannelHash: hash, Membership: base.member.ID, MembershipVersion: base.member.Version, Host: base.member.Host, Enabled: true, Version: 1, CredentialHash: hash, Accounts: table(65), Links: []moveAddress{addressNumber(66)}, UsedCodes: table(68)}
	f.grant = moveChannelGrant{ID: addressNumber(66), Org: base.org.ID, Binding: f.binding.ID, AccountTag: hash, Human: base.human.ID, Generation: base.human.Generation, Actions: []string{"ask", "converse"}, Version: 1}
	f.store(t)
	return f
}

func TestAHostReadsOnlyItsOwnChannels(t *testing.T) {
	f := newChannelFixture(t)
	channels, err := f.read()
	if err != nil || len(channels) != 1 || !channels[0].Enabled || channels[0].Kind != "telegram" || channels[0].MembershipID != f.member.ID.String() {
		t.Fatalf("%+v %v", channels, err)
	}
	if account := channels[0].Accounts[strings.Repeat("0", 64)]; account.HumanID != f.human.ID.String() || len(account.Actions) != 2 {
		t.Fatalf("%+v", channels[0].Accounts)
	}
	for name, change := range map[string]func(*channelFixture){
		"moved to another Host":       func(f *channelFixture) { f.binding.Host = addressNumber(99) },
		"bound to another membership": func(f *channelFixture) { f.binding.Membership = addressNumber(99) },
		"bound to an old membership":  func(f *channelFixture) { f.binding.MembershipVersion = 7 },
	} {
		f := newChannelFixture(t)
		change(f)
		f.store(t)
		if channels, err := f.read(); err != nil || len(channels) != 0 {
			t.Fatalf("%s: %+v %v", name, channels, err)
		}
	}
}

func TestAnAccountStopsSpeakingWhenItsPersonDoes(t *testing.T) {
	for name, change := range map[string]func(*channelFixture){
		"unlinked":                         func(f *channelFixture) { f.grant.Revoked = true },
		"identity recovered since":         func(f *channelFixture) { f.grant.Generation = f.human.Generation + 1 },
		"no longer in the binding's list":  func(f *channelFixture) { f.binding.Links = nil },
		"person no longer in organization": func(f *channelFixture) { f.human.Organizations = nil },
	} {
		f := newChannelFixture(t)
		change(f)
		f.store(t)
		if channels, err := f.read(); err != nil || len(channels) != 1 || len(channels[0].Accounts) != 0 {
			t.Fatalf("%s: %+v %v", name, channels, err)
		}
	}
}

func TestUnreadableOrUnexpectedChannelsAreAnError(t *testing.T) {
	for name, change := range map[string]func(*channelFixture){
		"a chat account with the right to approve": func(f *channelFixture) { f.grant.Actions = []string{"ask", "approve"} },
		"a grant of another channel":               func(f *channelFixture) { f.grant.Binding = addressNumber(99) },
		"another organization's channel":           func(f *channelFixture) { f.binding.Org = addressNumber(99) },
		"an unknown kind":                          func(f *channelFixture) { f.binding.Kind = "fax" },
		"a revoked Host":                           func(f *channelFixture) { f.member.Revoked = true },
		"an expired Host":                          func(f *channelFixture) { f.member.Expiry = 1700000000000 },
	} {
		f := newChannelFixture(t)
		change(f)
		f.store(t)
		if channels, err := f.read(); err == nil {
			t.Fatalf("%s: %+v", name, channels)
		}
	}
	f := newChannelFixture(t)
	f.fail = true
	if _, err := f.read(); err == nil {
		t.Fatal("no answer became an empty list")
	}
	f = newChannelFixture(t)
	f.directory.Organizations.ID = addressNumber(93)
	f.save(t, f.directory.ID, "channel::Directory", f.directory)
	if channels, err := f.read(); err != nil || len(channels) != 0 {
		t.Fatal(channels, err)
	}
	bare := newChainFixture(t)
	if _, err := bare.resolver.ReadHostChannels(context.Background(), bare.org.ID.String(), bare.member.PublicKey); err == nil {
		t.Fatal("channels were read without a configured directory")
	}
	if err := bare.resolver.WithChannels(bare.resolver.packageID, "0x1"); err == nil {
		t.Fatal("the core package was accepted as the collaboration package")
	}
}

func TestChannelBytesMatchTheSDK(t *testing.T) {
	raw, err := os.ReadFile("testdata/channel.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Organization string `json:"organization_id"`
		Human        string `json:"human_id"`
		Membership   string `json:"membership_id"`
		Binding      string `json:"binding_id"`
		Account      string `json:"account"`
		AccountKey   string `json:"account_key"`
		ChannelHash  string `json:"channel_hash"`
		Context      string `json:"context"`
		AccountTag   string `json:"account_tag"`
		Code         string `json:"code"`
		CodeHash     string `json:"code_hash"`
		ProofBytes   string `json:"proof_bytes"`
	}
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	channel := HostChannel{BindingID: v.Binding, OrganizationID: v.Organization, MembershipID: v.Membership, Kind: "telegram", ChannelHash: ChannelHash(v.Organization, "telegram", "123456789"), MembershipVersion: 1, Version: 2}
	if channel.ChannelHash != v.ChannelHash || channel.ChannelCredentialContext() != v.Context {
		t.Fatal(channel.ChannelHash, channel.ChannelCredentialContext())
	}
	key, _ := hex.DecodeString(v.AccountKey)
	tag, err := ChannelAccountTag(key, "telegram", v.Account)
	if err != nil || tag != v.AccountTag {
		t.Fatal(tag, err)
	}
	code, ok := ParseChannelCode(" " + v.Code + "\n")
	if !ok {
		t.Fatal("the code was not recognized")
	}
	hash, err := ChannelCodeHash(v.Binding, v.Human, code)
	if err != nil || hash != v.CodeHash {
		t.Fatal(hash, err)
	}
	proof, err := channel.ChannelLinkProofBytes(hash, tag, 1700000300000)
	if err != nil || hex.EncodeToString(proof) != v.ProofBytes {
		t.Fatal(hex.EncodeToString(proof), err)
	}
	for _, text := range []string{"OK", "同意", v.Code + " please", "FML1-", strings.ToUpper(v.Code)} {
		if _, ok := ParseChannelCode(text); ok {
			t.Fatal(text)
		}
	}
	if _, err = ChannelAccountTag(key, "telegram", "a\nb"); err == nil {
		t.Fatal("an account with a line break was accepted")
	}
}
