package configv2

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hostedYAML(t *testing.T, extra, agentExtra string, agents ...string) string {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	fmt.Fprintf(&b, "version: 2\ndataDir: %s\n%sagents:\n", filepath.Join(dir, "data"), extra)
	for _, name := range agents {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "  %s:\n    workspace: %s\n    runtime: agentManager\n%s", name, filepath.Join(dir, name), agentExtra)
	}
	return b.String()
}

func linux() Platform { p := HostPlatform(); p.GOOS = "linux"; return p }

func TestHostedConfigurationHoldsNoChannels(t *testing.T) {
	for name, test := range map[string]struct{ yaml, want string }{
		"one agent":             {hostedYAML(t, "hosted: {}\n", "", "a"), ""},
		"two agents, a default": {hostedYAML(t, "hosted: {default: b}\n", "", "a", "b"), ""},
		"two agents":            {hostedYAML(t, "hosted: {}\n", "", "a", "b"), "hosted.default"},
		"unknown default":       {hostedYAML(t, "hosted: {default: x}\n", "", "a"), "hosted.default"},
		"its own channels":      {hostedYAML(t, "hosted: {}\nchannels:\n  telegram:\n    main: {botToken: secret:x}\n", "    channels: [telegram.main]\n", "a"), "remove channels"},
	} {
		_, err := Parse([]byte(test.yaml), linux())
		if (test.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestHostedChannelsReachEveryAgent(t *testing.T) {
	cfg, err := Parse([]byte(hostedYAML(t, "hosted: {default: b}\n", "", "a", "b")), linux())
	if err != nil {
		t.Fatal(err)
	}
	live, values, skipped, err := cfg.WithHosted([]HostedChannel{
		{Name: "h1", Kind: ChannelTelegram, Values: map[string]string{"bot_token": "1:token"}},
		{Name: "h2", Kind: ChannelTelegram, Values: map[string]string{"bot_token": "2:token"}},
		{Name: "h3", Kind: ChannelFeishu, Values: map[string]string{"app_id": "cli_a", "app_secret": "secret-a", "domain": "lark"}},
		{Name: "h4", Kind: ChannelFeishu, Values: map[string]string{"app_id": "cli_b", "app_secret": "secret-b", "domain": "feishu"}},
		{Name: "h5", Kind: ChannelSlack, Values: map[string]string{"bot_token": "xoxb", "app_token": "xapp"}},
		{Name: "h6", Kind: ChannelDiscord, Values: map[string]string{"bot_token": "d.e.f"}},
	}, linux())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(skipped) != "[h2]" {
		t.Fatal("a second Telegram bot is not reported: ", skipped)
	}
	list := live.ChannelList()
	if len(list) != 5 {
		t.Fatalf("%+v", list)
	}
	for _, inst := range list {
		if fmt.Sprint(live.AgentsFor(inst.Ref)) != "[a b]" || inst.Sharing.Default != "b" {
			t.Fatalf("%+v", inst)
		}
		for _, name := range inst.Secrets {
			if values[name] == "" {
				t.Fatalf("%s has no value for %s", inst.Ref, name)
			}
		}
	}
	if len(cfg.ChannelList()) != 0 || len(cfg.Agents["a"].Channels) != 0 {
		t.Fatal("the loaded configuration was changed")
	}
	if text := fmt.Sprintf("%+v", live); strings.Contains(text, "secret-a") || strings.Contains(text, "1:token") {
		t.Fatal("a credential is in the configuration")
	}
	if _, _, _, err = cfg.WithHosted([]HostedChannel{{Name: "h1", Kind: "fax"}}, linux()); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
	plain, err := Parse([]byte(hostedYAML(t, "", "", "a")), linux())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = plain.WithHosted(nil, linux()); err == nil {
		t.Fatal("a standalone configuration was run as hosted")
	}
}
