package configv2

import (
	"fmt"
	"path/filepath"
	"strconv"
)

// Hosted marks a configuration that envd runs. The chat channels and who may
// use them come from the FractalMind chain, so the file names neither, and it
// holds no credentials.
type Hosted struct {
	// Default receives messages that select no agent. It may be left out when
	// there is one agent.
	Default string `yaml:"default,omitempty"`
}

// HostedChannel is one channel as envd hands it over. Values are secret.
type HostedChannel struct {
	// Name is the instance name, unique per channel.
	Name   string
	Kind   string
	Values map[string]string
}

// HostedSocket is the local endpoint of a hosted gateway. It replaces the TCP
// port, which anything on the computer could reach.
func (p Paths) HostedSocket() string { return filepath.Join(p.root, "hosted.sock") }

func (c *Config) validateHosted(ps *problems) {
	if c.Hosted == nil {
		return
	}
	if len(c.channelInstances()) > 0 {
		ps.add("hosted: remove channels; in hosted mode they are set up in the FractalMind App")
	}
	for name, a := range c.Agents {
		if len(a.Channels) > 0 {
			ps.add("agents.%s.channels: not used in hosted mode; every agent here receives the hosted channels", name)
		}
	}
	if c.Hosted.Default == "" && len(c.Agents) > 1 {
		ps.add("hosted.default: name the agent that receives messages which select none")
	} else if _, ok := c.Agents[c.Hosted.Default]; c.Hosted.Default != "" && !ok {
		ps.add("hosted.default: %q is not a configured agent", c.Hosted.Default)
	}
}

// WithHosted returns this configuration with the given channels, and the secret
// values they refer to. A kind that allows one instance per gateway keeps the
// first; the names of the others are returned, so that nobody takes them for
// running.
func (c *Config) WithHosted(list []HostedChannel, p Platform) (*Config, map[string]string, []string, error) {
	if c.Hosted == nil {
		return nil, nil, nil, fmt.Errorf("this configuration is not for hosted mode: add a hosted section and remove channels")
	}
	out := *c
	out.Channels = Channels{}
	values := map[string]string{}
	var skipped []string
	sharing := Sharing{Default: c.Hosted.Default}
	secret := func(name, field, value string) SecretRef {
		key := "hosted-" + name + "-" + field
		values[key] = value
		return SecretRef("secret:" + key)
	}
	var refs []string
	taken := map[string]bool{}
	for _, h := range list {
		if h.Kind != ChannelFeishu && taken[h.Kind] {
			skipped = append(skipped, h.Name)
			continue
		}
		taken[h.Kind] = true
		v := h.Values
		switch h.Kind {
		case ChannelTelegram:
			out.Channels.Telegram = map[string]Telegram{h.Name: {Sharing: sharing, BotToken: secret(h.Name, "bot", v["bot_token"])}}
		case ChannelFeishu:
			if out.Channels.Feishu == nil {
				out.Channels.Feishu = map[string]Feishu{}
			}
			out.Channels.Feishu[h.Name] = Feishu{Sharing: sharing, AppID: v["app_id"], AppSecret: secret(h.Name, "app", v["app_secret"]), Domain: v["domain"]}
		case ChannelSlack:
			out.Channels.Slack = map[string]Slack{h.Name: {Sharing: sharing, BotToken: secret(h.Name, "bot", v["bot_token"]), AppToken: secret(h.Name, "app", v["app_token"])}}
		case ChannelDiscord:
			out.Channels.Discord = map[string]Discord{h.Name: {Sharing: sharing, Token: secret(h.Name, "bot", v["bot_token"])}}
		case ChannelIMessage:
			out.Channels.IMessage = map[string]IMessage{h.Name: {Sharing: sharing, Recipient: v["recipient"]}}
		default:
			return nil, nil, nil, fmt.Errorf("unsupported hosted channel kind %s", strconv.Quote(h.Kind))
		}
		refs = append(refs, h.Kind+"."+h.Name)
	}
	out.Agents = make(map[string]Agent, len(c.Agents))
	for name, a := range c.Agents {
		a.Channels = append([]string(nil), refs...)
		out.Agents[name] = a
	}
	// The same rules as for a written configuration, except the one that says
	// it has no channels.
	check := out
	check.Hosted = nil
	if err := check.validate(p); err != nil {
		return nil, nil, nil, err
	}
	return &out, values, skipped, nil
}
