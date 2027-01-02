package configv2

import (
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultFailoverCooldownSeconds = 1800
	DefaultFailoverTransientRetry  = 1
	DefaultThreadLedgerMax         = 20
)

// ChannelInstance is one configured channel with its shared-channel settings.
type ChannelInstance struct {
	Type    string
	Name    string
	Ref     string // type.name
	Sharing Sharing
	// Secrets are the secret names this channel needs.
	Secrets []string
}

// ChannelList returns every configured channel instance in a stable order.
func (c *Config) ChannelList() []ChannelInstance {
	var out []ChannelInstance
	add := func(kind, name string, sharing Sharing, refs ...SecretRef) {
		inst := ChannelInstance{Type: kind, Name: name, Ref: kind + "." + name, Sharing: sharing}
		for _, r := range refs {
			if r != "" {
				inst.Secrets = append(inst.Secrets, r.Name())
			}
		}
		out = append(out, inst)
	}
	for _, n := range sortedKeys(c.Channels.Feishu) {
		v := c.Channels.Feishu[n]
		add(ChannelFeishu, n, v.Sharing, v.AppSecret)
	}
	for _, n := range sortedKeys(c.Channels.Telegram) {
		v := c.Channels.Telegram[n]
		refs := []SecretRef{v.BotToken}
		if v.Webhook != nil {
			refs = append(refs, v.Webhook.SecretToken)
		}
		add(ChannelTelegram, n, v.Sharing, refs...)
	}
	for _, n := range sortedKeys(c.Channels.IMessage) {
		add(ChannelIMessage, n, c.Channels.IMessage[n].Sharing)
	}
	for _, n := range sortedKeys(c.Channels.Slack) {
		v := c.Channels.Slack[n]
		add(ChannelSlack, n, v.Sharing, v.BotToken, v.AppToken)
	}
	for _, n := range sortedKeys(c.Channels.Discord) {
		v := c.Channels.Discord[n]
		add(ChannelDiscord, n, v.Sharing, v.Token)
	}
	for _, n := range sortedKeys(c.Channels.Demail) {
		v := c.Channels.Demail[n]
		add(ChannelDemail, n, v.Sharing, v.IdentityKey)
	}
	return out
}

// AgentsFor returns the agents bound to a channel instance, sorted.
func (c *Config) AgentsFor(ref string) []string {
	var out []string
	for _, name := range sortedKeys(c.Agents) {
		for _, r := range c.Agents[name].Channels {
			if r == ref {
				out = append(out, name)
				break
			}
		}
	}
	return out
}

// SecretNames returns every secret the configuration references.
func (c *Config) SecretNames() []string {
	seen := map[string]bool{}
	var out []string
	for _, inst := range c.ChannelList() {
		for _, s := range inst.Secrets {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	if name := c.CIWait.GitHubToken.Name(); name != "" && !seen[name] {
		out = append(out, name)
	}
	return out
}

// Paths are the runtime data locations derived from dataDir.
type Paths struct{ root string }

// Paths returns this configuration's derived data locations.
func (c *Config) Paths() Paths { return Paths{root: c.DataDir} }

// Root is dataDir.
func (p Paths) Root() string { return p.root }

// Inbox is an agent's durable inbox; done/, failed/ and the relay lock live
// inside it.
func (p Paths) Inbox(agent string) string { return filepath.Join(p.root, "inbox", agent) }

// BackendInbox is the durable inbox for a specific backend when an agent
// configures more than one inbox-backed runtime.
func (p Paths) BackendInbox(agent, backendID string) string {
	return filepath.Join(p.root, "inbox", agent+"--"+backendID)
}

// Routes holds sticky active backend selections, cooldowns, and switch history.
func (p Paths) Routes() string { return filepath.Join(p.root, "state", "routes.json") }

// ThreadLedgerDir holds per-thread inbound/outbound JSONL conversation logs.
func (p Paths) ThreadLedgerDir() string { return filepath.Join(p.root, "state", "threads") }

// SessionHistory appends provider/backend activation and handoff pointers.
func (p Paths) SessionHistory() string {
	return filepath.Join(p.root, "state", "session-history.jsonl")
}

// Timers holds one-shot follow-up timers. They are not inbox envelopes;
// expiry writes one envelope into Inbox through the existing runtimes.
func (p Paths) Timers() string { return filepath.Join(p.root, "timers") }

// Monitors holds persisted command-backed monitor definitions and their local
// API bearer token. It is owner-only, like timers and inboxes.
func (p Paths) Monitors() string { return filepath.Join(p.root, "monitors") }

// CIWaits holds the waits for CI runs and what came of them.
func (p Paths) CIWaits() string { return filepath.Join(p.root, "ci-waits") }

// Approvals holds durable pending and resolved human-approval requests.
// Keeping it under dataDir means a gateway restart never loses a request.
func (p Paths) Approvals() string { return filepath.Join(p.root, "approvals") }

// ChannelState holds a channel instance's deduplication record, polling
// offset or cursor.
func (p Paths) ChannelState(kind, name string) string {
	return filepath.Join(p.root, "state", "channels", kind+"-"+name+".json")
}

// Selections holds each conversation's /use choice on shared channels.
func (p Paths) Selections() string { return filepath.Join(p.root, "state", "selections.json") }

// Schedules holds schedule state and reported outcomes.
func (p Paths) Schedules() string { return filepath.Join(p.root, "state", "schedules.json") }

// Secrets is the file store's directory.
func (p Paths) Secrets() string { return filepath.Join(p.root, "secrets") }

// Outbox is the durable notification queue. Dead letters are archived in dead/.
func (p Paths) Outbox() string { return filepath.Join(p.root, "outbox") }

// AgentManagerScript is the agent-manager entrypoint for an agent.
func (c *Config) AgentManagerScript(agent Agent) string {
	script := c.Runtimes.AgentManager.Script
	if filepath.IsAbs(script) {
		return script
	}
	return filepath.Join(agent.Workspace, filepath.FromSlash(script))
}

// PromptFilePath is a job's prompt file inside its agent's workspace.
func (c *Config) PromptFilePath(j Job) string {
	return filepath.Join(c.Agents[j.Agent].Workspace, filepath.FromSlash(strings.ReplaceAll(j.PromptFile, `\`, "/")))
}

// IsInboxRuntime reports whether a runtime delivers via a durable inbox relay.
func IsInboxRuntime(runtimeName string) bool {
	return runtimeName == RuntimeClaudeDesktop || runtimeName == RuntimeAntigravity || runtimeName == RuntimeGeminiApp
}

// EffectiveBackends returns the agent's ordered backend pool. Single-runtime
// agents without an explicit backends list produce a one-element slice.
func (a Agent) EffectiveBackends() []Backend {
	if len(a.Backends) > 0 {
		out := make([]Backend, len(a.Backends))
		copy(out, a.Backends)
		return out
	}
	if strings.TrimSpace(a.Runtime) == "" {
		return nil
	}
	id := strings.ToLower(strings.TrimSpace(a.Runtime))
	session := strings.TrimSpace(a.Session)
	if a.Runtime == RuntimeAgentManager && session == "" {
		session = defaultAgentManagerAgent
	}
	return []Backend{{ID: id, Runtime: a.Runtime, Session: session}}
}

// PrimaryBackend returns the first backend in the agent's pool.
func (a Agent) PrimaryBackend() Backend {
	backends := a.EffectiveBackends()
	if len(backends) == 0 {
		return Backend{}
	}
	return backends[0]
}

// PrimaryRuntime returns the first backend's runtime name.
func (a Agent) PrimaryRuntime() string { return a.PrimaryBackend().Runtime }

// IsMultiBackend reports whether the agent defines more than one backend.
func (a Agent) IsMultiBackend() bool { return len(a.EffectiveBackends()) > 1 }

// HasRuntime reports whether any backend in the agent's pool uses runtimeName.
func (a Agent) HasRuntime(runtimeName string) bool {
	for _, b := range a.EffectiveBackends() {
		if b.Runtime == runtimeName {
			return true
		}
	}
	return false
}

// FindBackend resolves a backend by ID (or by runtime name when unambiguous).
func (a Agent) FindBackend(ref string) (Backend, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Backend{}, false
	}
	backends := a.EffectiveBackends()
	for _, b := range backends {
		if b.ID == ref {
			return b, true
		}
	}
	var match Backend
	matches := 0
	for _, b := range backends {
		if strings.EqualFold(b.Runtime, ref) || (b.Provider != "" && strings.EqualFold(b.Provider, ref)) {
			match = b
			matches++
		}
	}
	if matches == 1 {
		return match, true
	}
	return Backend{}, false
}

// RelayBackends returns every inbox-backed relay backend in the agent's pool.
func (a Agent) RelayBackends() []Backend {
	var out []Backend
	for _, b := range a.EffectiveBackends() {
		if IsInboxRuntime(b.Runtime) {
			out = append(out, b)
		}
	}
	return out
}

// InboxForBackend returns the inbox directory for one agent backend. When an
// agent has at most one inbox-backed runtime, it keeps the standard
// <dataDir>/inbox/<agent> path for seamless compatibility with existing relays.
func (c *Config) InboxForBackend(agentName string, backend Backend) string {
	a, ok := c.Agents[agentName]
	if !ok || len(a.RelayBackends()) <= 1 || strings.TrimSpace(backend.ID) == "" {
		return c.Paths().Inbox(agentName)
	}
	return c.Paths().BackendInbox(agentName, backend.ID)
}

// FailoverCooldown returns the default cooldown duration for backend b.
func (a Agent) FailoverCooldown(b Backend) time.Duration {
	if b.CooldownSeconds > 0 {
		return time.Duration(b.CooldownSeconds) * time.Second
	}
	if a.Failover.CooldownSeconds > 0 {
		return time.Duration(a.Failover.CooldownSeconds) * time.Second
	}
	return time.Duration(DefaultFailoverCooldownSeconds) * time.Second
}

// FailoverTransientRetries returns how many retries run on the same backend
// before switching on transient delivery errors.
func (a Agent) FailoverTransientRetries() int {
	if a.Failover.TransientRetries != nil {
		return *a.Failover.TransientRetries
	}
	return DefaultFailoverTransientRetry
}

// FailoverSticky reports whether routing stays on the active backend after an
// earlier backend's cooldown expires.
func (a Agent) FailoverSticky() bool {
	if a.Failover.Sticky != nil {
		return *a.Failover.Sticky
	}
	return true
}

// FailoverHandoffEnabled reports whether switching writes workspace handoff
// files and injects recovery instructions.
func (a Agent) FailoverHandoffEnabled() bool {
	if a.Failover.Handoff != nil {
		return *a.Failover.Handoff
	}
	return len(a.Backends) > 0
}

// FailoverThreadLedgerEnabled reports whether the gateway records per-thread
// inbound and outbound messages for this agent.
func (a Agent) FailoverThreadLedgerEnabled() bool {
	if a.Failover.ThreadLedger != nil {
		return *a.Failover.ThreadLedger
	}
	return len(a.Backends) > 0 || (a.Failover.Handoff != nil && *a.Failover.Handoff)
}

// FailoverThreadLedgerMax returns the max recent thread turns included in a
// handoff snapshot.
func (a Agent) FailoverThreadLedgerMax() int {
	if a.Failover.ThreadLedgerMax > 0 {
		return a.Failover.ThreadLedgerMax
	}
	return DefaultThreadLedgerMax
}

// FailoverQuiescePrevious reports whether the outgoing backend is stopped or
// quiesced before activating its replacement.
func (a Agent) FailoverQuiescePrevious() bool {
	if a.Failover.QuiescePrevious != nil {
		return *a.Failover.QuiescePrevious
	}
	return true
}
