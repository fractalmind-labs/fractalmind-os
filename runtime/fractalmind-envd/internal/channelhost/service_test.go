package channelhost

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

type vector struct {
	Organization   string `json:"organization_id"`
	Human          string `json:"human_id"`
	Membership     string `json:"membership_id"`
	Binding        string `json:"binding_id"`
	Host           string `json:"host_address"`
	HostSecret     string `json:"host_secret"`
	HostSeed       string `json:"host_signing_seed"`
	ChannelHash    string `json:"channel_hash"`
	Envelope       string `json:"envelope"`
	CredentialHash string `json:"credential_hash"`
	AccountTag     string `json:"account_tag"`
	Code           string `json:"code"`
	CodeHash       string `json:"code_hash"`
	Signature      string `json:"signature"`
}

const token = "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type fakeKeys struct{ seed, secret []byte }

func (k fakeKeys) SigningPrivate() (ed25519.PrivateKey, error) {
	return ed25519.NewKeyFromSeed(k.seed), nil
}
func (k fakeKeys) EncryptionSecret(context.Context) ([]byte, error) {
	return append([]byte(nil), k.secret...), nil
}

type fakeChain struct {
	channels []nodecommand.HostChannel
	err      error
	reads    int
}

func (c *fakeChain) ReadHostChannels(_ context.Context, _ string, public []byte) ([]nodecommand.HostChannel, error) {
	c.reads++
	if len(public) != 32 {
		return nil, errors.New("no Host key")
	}
	return c.channels, c.err
}

type fixture struct {
	t     *testing.T
	v     vector
	dir   string
	chain *fakeChain
	keys  fakeKeys
	now   time.Time
	s     *Service
}

func (f *fixture) open() *Service {
	f.t.Helper()
	s, err := New(f.v.Organization, f.v.Host, f.chain, f.keys, f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	s.now = func() time.Time { return f.now }
	return s
}
func newFixture(t *testing.T) *fixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/channel.json")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, dir: filepath.Join(t.TempDir(), "channels"), now: time.UnixMilli(1700000000000)}
	if err = json.Unmarshal(raw, &f.v); err != nil {
		t.Fatal(err)
	}
	decode := func(text string) []byte { b, _ := hex.DecodeString(text); return b }
	f.keys = fakeKeys{decode(f.v.HostSeed), decode(f.v.HostSecret)}
	f.chain = &fakeChain{channels: []nodecommand.HostChannel{{
		BindingID: f.v.Binding, OrganizationID: f.v.Organization, MembershipID: f.v.Membership, MembershipVersion: 1, Version: 2, Kind: "telegram", Enabled: true,
		ChannelHash: f.v.ChannelHash, CredentialHash: f.v.CredentialHash, Accounts: map[string]nodecommand.ChannelAccount{},
	}}}
	f.s = f.open()
	return f
}
func (f *fixture) handle(format string, args ...any) Reply {
	return f.s.Handle(context.Background(), []byte(fmt.Sprintf(format, args...)))
}
func (f *fixture) deliver() Reply {
	return f.handle(`{"op":"credentials","binding_id":%q,"envelope":%q}`, f.v.Binding, f.v.Envelope)
}
func (f *fixture) linked(actions ...string) {
	f.chain.channels[0].Accounts[f.v.AccountTag] = nodecommand.ChannelAccount{GrantID: "0x1", HumanID: f.v.Human, Actions: actions}
}
func (f *fixture) say(account, action, text string) Decision {
	return f.s.Decide(context.Background(), Message{BindingID: f.v.Binding, Account: account, Private: true, Action: action, Text: text})
}

func TestCredentialsStayFromTheDeviceToTheProcess(t *testing.T) {
	f := newFixture(t)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	if f.handle(`{"op":"status"}`).Channels[0].State != "waiting_for_credentials" || len(f.s.Active()) != 0 {
		t.Fatal("a channel without credentials runs")
	}
	if reply := f.deliver(); reply.Code != "ok" || reply.Channels[0].State != "ready" {
		t.Fatalf("%+v", reply)
	}
	active := f.s.Active()
	if len(active) != 1 || active[0].Credentials.Values["bot_token"] != token {
		t.Fatal("the channel does not run with the delivered credentials")
	}
	fmt.Fprintf(&logs, "%v %+v %#v %s", active[0], active[0].Credentials, active[0].Credentials, active[0].Credentials)
	files, _ := os.ReadDir(f.dir)
	if len(files) != 1 {
		t.Fatal(files)
	}
	onDisk, _ := os.ReadFile(filepath.Join(f.dir, files[0].Name()))
	info, _ := files[0].Info()
	if info.Mode().Perm() != 0o600 || bytes.Contains(onDisk, []byte("AAAAAAAA")) || bytes.Contains(onDisk, []byte("bot_token")) || strings.Contains(logs.String(), "AAAAAAAA") {
		t.Fatal("a token reached the disk or a log: " + logs.String())
	}
	// A restart needs no new delivery.
	f.s = f.open()
	if err := f.s.Refresh(context.Background()); err != nil || len(f.s.Active()) != 1 {
		t.Fatal(err, f.s.Active())
	}
}

func TestOnlyApprovedCredentialsAreTaken(t *testing.T) {
	f := newFixture(t)
	other := base64.StdEncoding.EncodeToString(append([]byte("FMW1"), make([]byte, 128)...))
	for name, test := range map[string]struct {
		change func()
		code   string
	}{
		"another envelope":   {func() { f.v.Envelope = other }, "not_approved"},
		"channel moved away": {func() { f.chain.channels = nil }, "not_this_host"},
		"no envelope":        {func() { f.v.Envelope = "" }, "invalid_request"},
		"chain unreadable":   {func() { f.chain.err = errors.New("down") }, "chain_unavailable"},
		"approved but foreign": {func() {
			raw, _ := base64.StdEncoding.DecodeString(other)
			f.v.Envelope = other
			hash := sha(raw)
			f.chain.channels[0].CredentialHash = hash
		}, "credentials_rejected"},
		"another bot": {func() {
			f.chain.channels[0].ChannelHash = nodecommand.ChannelHash(f.v.Organization, "telegram", "987")
		}, "credentials_rejected"},
	} {
		f = newFixture(t)
		test.change()
		if reply := f.deliver(); reply.Code != test.code {
			t.Fatalf("%s: %+v", name, reply)
		}
		if files, _ := os.ReadDir(f.dir); len(files) != 0 {
			t.Fatalf("%s: something was stored", name)
		}
	}
	for _, raw := range []string{"", "{}", `{"op":"run"}`, `{"op":"status","x":1}`, `{"op":"status"}{}`, strings.Repeat(" ", MaxRequest+1)} {
		if reply := newFixture(t).s.Handle(context.Background(), []byte(raw)); reply.Code != "invalid_request" {
			t.Fatalf("%.30q: %+v", raw, reply)
		}
	}
}

func TestAHostThatLostAChannelForgetsIt(t *testing.T) {
	f := newFixture(t)
	f.deliver()
	<-f.s.Changed()
	f.chain.err = errors.New("down")
	if f.s.Refresh(context.Background()) == nil {
		t.Fatal("a failed read counted as an answer")
	}
	if files, _ := os.ReadDir(f.dir); len(files) != 1 {
		t.Fatal("a failed read dropped the credentials")
	}
	f.chain.err, f.chain.channels = nil, nil
	if err := f.s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(f.dir); len(files) != 0 || len(f.s.Active()) != 0 {
		t.Fatal("the old Host still holds the channel")
	}
	select {
	case <-f.s.Changed():
	default:
		t.Fatal("nothing told the gateway to stop")
	}
}

func TestWhoMaySayWhat(t *testing.T) {
	f := newFixture(t)
	f.deliver()
	f.linked("ask", "converse")
	f.now = f.now.Add(freshWindow + time.Second)
	if d := f.say("42", "converse", "OK"); !d.Allowed || d.HumanID != f.v.Human {
		t.Fatalf("%+v", d)
	}
	for name, d := range map[string]Decision{
		"another account": f.say("43", "ask", "hi"), "an action it was not given": f.say("42", "pause", "pause"), "approving": f.say("42", "approve", "同意"), "executing": f.say("42", "execute", "x"),
		"no account": f.say("", "ask", "hi"), "another channel": f.s.Decide(context.Background(), Message{BindingID: f.v.Human, Account: "42", Private: true, Action: "ask"}),
	} {
		if d.Allowed {
			t.Fatal(name)
		}
	}
	if d := f.say("43", "ask", "hi"); d.Code != "not_linked" || d.Reply == "" {
		t.Fatalf("a stranger gets no explanation: %+v", d)
	}
	if d := f.s.Decide(context.Background(), Message{BindingID: f.v.Binding, Account: "43", Action: "ask", Text: "hi"}); d.Allowed || d.Reply != "" {
		t.Fatalf("a stranger in a group gets an answer: %+v", d)
	}
	// Each of these takes effect with the next read.
	for _, step := range []struct {
		name   string
		change func()
	}{
		{"unlinked", func() { delete(f.chain.channels[0].Accounts, f.v.AccountTag) }},
		{"turned off", func() { f.linked("ask"); f.chain.channels[0].Enabled = false }},
		{"moved", func() { f.chain.channels[0].Enabled = true; f.chain.channels = nil }},
	} {
		step.change()
		f.now = f.now.Add(freshWindow + time.Second)
		if d := f.say("42", "ask", "hi"); d.Allowed {
			t.Fatal(step.name)
		}
	}
}

func TestAnUnreadableChainIsToleratedOnlyBriefly(t *testing.T) {
	f := newFixture(t)
	f.linked("ask", "pause")
	f.deliver()
	f.chain.err = errors.New("down")
	f.now = f.now.Add(graceWindow - time.Second)
	if !f.say("42", "ask", "hi").Allowed || len(f.s.Active()) != 1 {
		t.Fatal("a short outage cut the channel off")
	}
	f.now = f.now.Add(2 * time.Second)
	if d := f.say("42", "ask", "hi"); d.Allowed || d.Code != "chain_unavailable" {
		t.Fatalf("%+v", d)
	}
	if !f.say("42", "pause", "pause").Allowed {
		t.Fatal("pausing waits for the chain")
	}
	if len(f.s.Active()) != 0 {
		t.Fatal("the gateway keeps running without knowing that it may")
	}
}

func TestACodeLinksTheAccountThatSentIt(t *testing.T) {
	f := newFixture(t)
	f.deliver()
	expires := strconv.FormatInt(1700000300000, 10)
	ask := func() Reply {
		return f.handle(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":%q,"expires_at_ms":%q}`, f.v.Binding, f.v.Human, f.v.CodeHash, expires)
	}
	if d := f.say("42", "converse", f.v.Code); d.Code != "code_invalid" {
		t.Fatalf("an unknown code: %+v", d)
	}
	if r := ask(); r.Code != "waiting" || r.Proof != nil {
		t.Fatalf("%+v", r)
	}
	if d := f.say("42", "converse", "FML1-"+strings.Repeat("0", 32)); d.Code != "code_invalid" {
		t.Fatalf("%+v", d)
	}
	if d := f.say("42", "converse", f.v.Code); d.Allowed || d.Code != "code_taken" {
		t.Fatalf("the code went to an Agent: %+v", d)
	}
	r := ask()
	// The SDK verifies this same signature, and so does the contract.
	if r.Code != "arrived" || r.Proof.AccountTag != f.v.AccountTag || r.Proof.Signature != f.v.Signature || r.Proof.CodeHash != f.v.CodeHash || r.Proof.ExpiresAtMS != expires {
		t.Fatalf("%+v %+v", r, r.Proof)
	}
	if d := f.say("43", "converse", f.v.Code); d.Code != "code_invalid" {
		t.Fatalf("a second account used the code: %+v", d)
	}
	if again := ask(); again.Proof.AccountTag != f.v.AccountTag {
		t.Fatal("the proof changed hands")
	}
	f.now = time.UnixMilli(1700000300000)
	if r := ask(); r.Code != "expired" {
		t.Fatalf("%+v", r)
	}
	if d := f.say("42", "converse", f.v.Code); d.Code != "code_invalid" {
		t.Fatalf("an expired code: %+v", d)
	}
}

func TestACodeShownToAGroupIsSpent(t *testing.T) {
	f := newFixture(t)
	f.deliver()
	request := fmt.Sprintf(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":%q,"expires_at_ms":"1700000300000"}`, f.v.Binding, f.v.Human, f.v.CodeHash)
	f.handle("%s", request)
	if d := f.s.Decide(context.Background(), Message{BindingID: f.v.Binding, Account: "42", Action: "converse", Text: f.v.Code}); d.Code != "code_in_group" {
		t.Fatalf("%+v", d)
	}
	if d := f.say("42", "converse", f.v.Code); d.Code != "code_invalid" {
		t.Fatalf("%+v", d)
	}
	for _, expires := range []string{"1700000600001", "1700000000000", "x"} {
		if r := f.handle(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":%q,"expires_at_ms":%q}`, f.v.Binding, f.v.Human, f.v.CodeHash, expires); r.Code != "expired" && r.Code != "invalid_request" {
			t.Fatalf("%s: %+v", expires, r)
		}
	}
	for i := 0; i < maxCodes; i++ {
		f.handle(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":"%064x","expires_at_ms":"1700000300000"}`, f.v.Binding, f.v.Human, i)
	}
	if r := f.handle(`{"op":"link","binding_id":%q,"human_id":%q,"code_hash":"%064x","expires_at_ms":"1700000300000"}`, f.v.Binding, f.v.Human, maxCodes); r.Code != "busy" {
		t.Fatalf("%+v", r)
	}
}

func sha(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

func TestEveryKindReadsItsIdFromItsOwnCredentials(t *testing.T) {
	// The SDK's test has the same cases.
	for _, test := range []struct {
		kind, want string
		values     map[string]string
	}{
		{"telegram", "123456789", map[string]string{"bot_token": token}},
		{"feishu", "feishu:cli_a1b2c3d4e5", map[string]string{"app_id": "cli_a1b2c3d4e5", "domain": "feishu"}},
		{"slack", "A0123456789", map[string]string{"app_token": "xapp-1-A0123456789-12345-" + strings.Repeat("a", 32)}},
		{"discord", "123456789012345678", map[string]string{"bot_token": base64.RawURLEncoding.EncodeToString([]byte("123456789012345678")) + ".abcdef.x"}},
		{"imessage", "0x6", map[string]string{"recipient": "+8600000000000"}},
	} {
		if got, err := channelID(test.kind, test.values, "0x6"); err != nil || got != test.want {
			t.Fatal(test.kind, got, err)
		}
	}
	if _, err := channelID("discord", map[string]string{"bot_token": "abc.d.e"}, ""); err == nil {
		t.Fatal("a token without an id was accepted")
	}
}
