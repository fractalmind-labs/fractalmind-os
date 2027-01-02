package channelhost

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

const (
	// MaxRequest bounds one message from a managing device.
	MaxRequest = 64 << 10
	// A message is checked against a chain state at most this old, and while
	// the chain cannot be read, against one at most graceWindow old.
	freshWindow = 15 * time.Second
	graceWindow = 5 * time.Minute
	codeLife    = 10 * time.Minute
	maxCodes    = 64
)

// Chain is what a Host reads to know its channels.
type Chain interface {
	ReadHostChannels(ctx context.Context, orgID string, hostPublic []byte) ([]nodecommand.HostChannel, error)
}

// Keys are this Host's admitted keys.
type Keys interface {
	SigningPrivate() (ed25519.PrivateKey, error)
	EncryptionSecret(context.Context) ([]byte, error)
}

// Active is a channel this Host should be running now.
type Active struct {
	Channel     nodecommand.HostChannel
	Credentials Credentials
}

// Service holds one Host's channels.
type Service struct {
	organization, host string
	public             []byte
	chain              Chain
	keys               Keys
	store              store
	now                func() time.Time

	reading sync.Mutex
	mu      sync.Mutex
	readAt  time.Time
	state   map[string]*entry
	codes   map[string]*pendingCode
	changed chan struct{}
	// gateway is what the running gateway last said of its channels; nil
	// while none runs.
	gateway map[string]string
}
type entry struct {
	channel     nodecommand.HostChannel
	credentials *Credentials
	problem     string
}
type pendingCode struct {
	binding, human string
	expires        time.Time
	proof          *LinkProof
}

// LinkProof is this Host's word on which account sent a code.
type LinkProof struct {
	CodeHash    string `json:"code_hash"`
	AccountTag  string `json:"account_tag"`
	ExpiresAtMS string `json:"expires_at_ms"`
	Signature   string `json:"signature"`
}

func New(organizationID, hostAddress string, chain Chain, keys Keys, dir string) (*Service, error) {
	private, err := keys.SigningPrivate()
	if err != nil {
		return nil, err
	}
	defer clear(private)
	files, err := openStore(dir)
	if err != nil {
		return nil, err
	}
	return &Service{
		organization: organizationID, host: hostAddress, public: append([]byte(nil), private.Public().(ed25519.PublicKey)...), chain: chain, keys: keys, store: files, now: time.Now,
		state: map[string]*entry{}, codes: map[string]*pendingCode{}, changed: make(chan struct{}, 1),
	}, nil
}

// Changed fires after the set of channels to run may have changed.
func (s *Service) Changed() <-chan struct{} { return s.changed }

// Refresh reads the chain and opens the credentials that belong to it.
func (s *Service) Refresh(ctx context.Context) error {
	s.reading.Lock()
	defer s.reading.Unlock()
	started := s.now()
	channels, err := s.chain.ReadHostChannels(ctx, s.organization, s.public)
	if err != nil {
		return err
	}
	secret, err := s.keys.EncryptionSecret(ctx)
	if err != nil {
		return err
	}
	defer clear(secret)
	next, keep := map[string]*entry{}, map[string]bool{}
	for _, channel := range channels {
		keep[channel.BindingID] = true
		next[channel.BindingID] = s.open(channel, secret)
	}
	// Only a successful read may drop anything.
	if err := s.store.forget(keep); err != nil {
		log.Printf("[channels] could not remove credentials of a channel that left: %v", err)
	}
	s.mu.Lock()
	before := signature(s.state)
	s.state, s.readAt = next, started
	same := before == signature(next)
	s.mu.Unlock()
	if !same {
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}
	return nil
}
func (s *Service) open(channel nodecommand.HostChannel, secret []byte) *entry {
	e := &entry{channel: channel}
	envelope, err := s.store.read(channel.BindingID)
	if err != nil {
		e.problem = "credentials_unreadable"
		return e
	}
	if hash := sha256.Sum256(envelope); envelope == nil || hex.EncodeToString(hash[:]) != channel.CredentialHash {
		// None yet, or ones from before the last change.
		e.problem = "waiting_for_credentials"
		return e
	}
	credentials, err := openCredentials(envelope, secret, channel, s.host)
	if err != nil {
		log.Printf("[channels] %s: %v", channel.Kind, err)
		e.problem = "credentials_rejected"
		return e
	}
	e.credentials = &credentials
	return e
}

// signature covers what decides how a channel runs, not who is linked.
func signature(state map[string]*entry) string {
	ids := make([]string, 0, len(state))
	for id, e := range state {
		ids = append(ids, fmt.Sprintf("%s/%t/%s/%t", id, e.channel.Enabled, e.channel.CredentialHash, e.credentials != nil))
	}
	slices.Sort(ids)
	return fmt.Sprint(ids)
}

// Active lists the channels to run. Once the chain has been unreadable for
// longer than the grace window there are none: this Host may have been replaced.
func (s *Service) Active() []Active {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now().Sub(s.readAt) > graceWindow {
		return nil
	}
	var out []Active
	for _, e := range s.state {
		if e.channel.Enabled && e.credentials != nil {
			out = append(out, Active{Channel: e.channel, Credentials: *e.credentials})
		}
	}
	slices.SortFunc(out, func(a, b Active) int { return bytes.Compare([]byte(a.Channel.BindingID), []byte(b.Channel.BindingID)) })
	return out
}

// Message is one chat message, before anything acts on it.
type Message struct {
	BindingID string `json:"binding_id"`
	Account   string `json:"account"`
	Private   bool   `json:"private"`
	Action    string `json:"action"`
	Text      string `json:"text"`
}

// Decision is the answer. Reply is shown in the chat; it is empty where a
// stranger in a group should get no answer at all.
type Decision struct {
	Allowed bool   `json:"allowed"`
	HumanID string `json:"human_id,omitempty"`
	Code    string `json:"code"`
	Reply   string `json:"reply,omitempty"`
}

const (
	replyUnlinked = "这个聊天账号还没有绑定，消息没有送出。请先在 FractalMind App 的渠道设置里绑定。\nThis chat account is not linked, so nothing was sent. Link it in the channel settings of the FractalMind App."
	replyOff      = "这个渠道现在不可用，消息没有送出。\nThis channel is not available now, so nothing was sent."
	replyRefused  = "这个聊天账号不能做这件事。请在 FractalMind App 里处理。\nThis chat account may not do that. Use the FractalMind App."
	replyLinked   = "收到绑定码。请回到 FractalMind App 确认，确认前不会生效。\nThe code arrived. Go back to the FractalMind App to confirm; nothing is linked until you do."
	replyCodeBad  = "绑定码无效或已过期。请在 FractalMind App 里重新生成。\nThat code is not valid or has expired. Make a new one in the FractalMind App."
	replyPrivate  = "请在私聊里发送绑定码，并重新生成一个。\nSend a code in a private chat only, and make a new one."
)

// Decide checks one message. Every path that is not an exact match refuses.
func (s *Service) Decide(ctx context.Context, m Message) Decision {
	s.mu.Lock()
	age := s.now().Sub(s.readAt)
	s.mu.Unlock()
	if age > freshWindow {
		if err := s.Refresh(ctx); err != nil {
			log.Printf("[channels] the chain could not be read: %v", err)
			// Pausing only ever stops work, so an old answer is good enough.
			if age > graceWindow && m.Action != "pause" {
				return Decision{Code: "chain_unavailable", Reply: replyOff}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.state[m.BindingID]
	if e == nil || !e.channel.Enabled || e.credentials == nil {
		return Decision{Code: "channel_off", Reply: replyOff}
	}
	tag, err := nodecommand.ChannelAccountTag(e.credentials.AccountKey, e.channel.Kind, m.Account)
	if err != nil {
		return Decision{Code: "invalid_account"}
	}
	if code, ok := nodecommand.ParseChannelCode(m.Text); ok {
		return s.take(e.channel, tag, code, m.Private)
	}
	account, linked := e.channel.Accounts[tag]
	if !linked {
		d := Decision{Code: "not_linked"}
		if m.Private {
			d.Reply = replyUnlinked
		}
		return d
	}
	if !slices.Contains(account.Actions, m.Action) {
		return Decision{Code: "not_allowed", Reply: replyRefused}
	}
	return Decision{Allowed: true, HumanID: account.HumanID, Code: "ok"}
}

// take answers a code. It never reaches an Agent, whoever sent it.
func (s *Service) take(channel nodecommand.HostChannel, tag string, code []byte, private bool) Decision {
	now := s.now()
	for hash, pending := range s.codes {
		want, err := nodecommand.ChannelCodeHash(channel.BindingID, pending.human, code)
		if err != nil || want != hash || pending.binding != channel.BindingID || !pending.expires.After(now) {
			continue
		}
		if !private {
			// Everyone in the group has seen it.
			delete(s.codes, hash)
			return Decision{Code: "code_in_group", Reply: replyPrivate}
		}
		if pending.proof != nil {
			if pending.proof.AccountTag == tag {
				return Decision{Code: "code_taken", Reply: replyLinked}
			}
			break
		}
		expires := uint64(pending.expires.UnixMilli())
		message, err := channel.ChannelLinkProofBytes(hash, tag, expires)
		if err != nil {
			break
		}
		private, err := s.keys.SigningPrivate()
		if err != nil {
			break
		}
		defer clear(private)
		pending.proof = &LinkProof{CodeHash: hash, AccountTag: tag, ExpiresAtMS: strconv.FormatUint(expires, 10), Signature: hex.EncodeToString(ed25519.Sign(private, message))}
		return Decision{Code: "code_taken", Reply: replyLinked}
	}
	return Decision{Code: "code_invalid", Reply: replyCodeBad}
}

// Request is what a managing device sends through the Coordinator. It gives no
// authority: credentials count only where the chain has their hash, and a link
// needs the device's own transaction.
type Request struct {
	Op          string `json:"op"`
	BindingID   string `json:"binding_id,omitempty"`
	Envelope    string `json:"envelope,omitempty"`
	HumanID     string `json:"human_id,omitempty"`
	CodeHash    string `json:"code_hash,omitempty"`
	ExpiresAtMS string `json:"expires_at_ms,omitempty"`
}

// Status is one channel as this Host sees it. It holds no secret. State is
// "off", "waiting_for_credentials", "credentials_rejected",
// "credentials_unreadable", "ready" (everything is here, but no gateway has
// said that it runs), "running", "not_running" or "one_per_kind" (this Host
// already runs another channel of the same chat platform).
type Status struct {
	BindingID string `json:"binding_id"`
	State     string `json:"state"`
}
type Reply struct {
	Code     string     `json:"code"`
	Channels []Status   `json:"channels,omitempty"`
	Proof    *LinkProof `json:"proof,omitempty"`
}

var id = regexp.MustCompile(`^0x[0-9a-f]{64}$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Service) Handle(ctx context.Context, raw []byte) Reply {
	var request Request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > MaxRequest || decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		return Reply{Code: "invalid_request"}
	}
	switch request.Op {
	case "status":
		if s.Refresh(ctx) != nil {
			return Reply{Code: "chain_unavailable"}
		}
		return s.status()
	case "credentials":
		return s.accept(ctx, request)
	case "link":
		return s.link(request)
	}
	return Reply{Code: "invalid_request"}
}

func (s *Service) status() Reply {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Reply{Code: "ok", Channels: []Status{}}
	for binding, e := range s.state {
		state := e.problem
		if !e.channel.Enabled {
			state = "off"
		} else if state == "" {
			if state = s.gateway[binding]; state == "" {
				state = "ready"
			}
		}
		out.Channels = append(out.Channels, Status{BindingID: binding, State: state})
	}
	slices.SortFunc(out.Channels, func(a, b Status) int { return bytes.Compare([]byte(a.BindingID), []byte(b.BindingID)) })
	return out
}

// accept stores credentials only after they proved to be the approved ones.
func (s *Service) accept(ctx context.Context, request Request) Reply {
	envelope, err := base64.StdEncoding.DecodeString(request.Envelope)
	if err != nil || !id.MatchString(request.BindingID) || len(envelope) == 0 {
		return Reply{Code: "invalid_request"}
	}
	// The approval was signed a moment ago.
	if s.Refresh(ctx) != nil {
		return Reply{Code: "chain_unavailable"}
	}
	s.mu.Lock()
	e := s.state[request.BindingID]
	s.mu.Unlock()
	if e == nil {
		return Reply{Code: "not_this_host"}
	}
	if hash := sha256.Sum256(envelope); hex.EncodeToString(hash[:]) != e.channel.CredentialHash {
		return Reply{Code: "not_approved"}
	}
	secret, err := s.keys.EncryptionSecret(ctx)
	if err != nil {
		return Reply{Code: "host_key_unavailable"}
	}
	_, err = openCredentials(envelope, secret, e.channel, s.host)
	clear(secret)
	if err != nil {
		log.Printf("[channels] %s: %v", e.channel.Kind, err)
		return Reply{Code: "credentials_rejected"}
	}
	if err = s.store.write(request.BindingID, envelope); err != nil {
		log.Printf("[channels] could not store sealed credentials: %v", err)
		return Reply{Code: "not_stored"}
	}
	if s.Refresh(ctx) != nil {
		return Reply{Code: "chain_unavailable"}
	}
	return s.status()
}

// link registers a code, or says what became of one. Repeating is harmless.
func (s *Service) link(request Request) Reply {
	expires, err := strconv.ParseInt(request.ExpiresAtMS, 10, 64)
	if err != nil || !id.MatchString(request.BindingID) || !id.MatchString(request.HumanID) || !digest.MatchString(request.CodeHash) {
		return Reply{Code: "invalid_request"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now, until := s.now(), time.UnixMilli(expires)
	for hash, pending := range s.codes {
		if !pending.expires.After(now) {
			delete(s.codes, hash)
		}
	}
	if !until.After(now) || until.Sub(now) > codeLife {
		return Reply{Code: "expired"}
	}
	e := s.state[request.BindingID]
	if e == nil || !e.channel.Enabled || e.credentials == nil {
		return Reply{Code: "channel_off"}
	}
	pending := s.codes[request.CodeHash]
	if pending == nil {
		if len(s.codes) >= maxCodes {
			return Reply{Code: "busy"}
		}
		s.codes[request.CodeHash] = &pendingCode{binding: request.BindingID, human: request.HumanID, expires: until}
		return Reply{Code: "waiting"}
	}
	if pending.binding != request.BindingID || pending.human != request.HumanID || !pending.expires.Equal(until) {
		return Reply{Code: "invalid_request"}
	}
	if pending.proof == nil {
		return Reply{Code: "waiting"}
	}
	proof := *pending.proof
	return Reply{Code: "arrived", Proof: &proof}
}

// Run keeps the channels current until ctx ends.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	failing := false
	for {
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := s.Refresh(readCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			if !failing {
				log.Printf("[channels] the chain could not be read: %v", err)
			}
			// The grace window may have just run out.
			select {
			case s.changed <- struct{}{}:
			default:
			}
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
