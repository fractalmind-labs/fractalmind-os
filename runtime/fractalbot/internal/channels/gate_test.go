package channels

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/protocol"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

type countingHandler struct{ calls int }

func (h *countingHandler) HandleIncoming(context.Context, *protocol.Message) (string, error) {
	h.calls++
	return "", nil
}

// gated builds one bot of each kind, its allowlist empty, and a way to send it
// a private message and, where the platform has one, a group message.
type gated struct {
	account string
	private func(text string)
	group   func(text string)
}

func gatedBots(t *testing.T, gate Gate, handler IncomingMessageHandler, replies *[]string) map[string]gated {
	t.Helper()
	originalGOOS := currentGOOS
	currentGOOS = "darwin"
	t.Cleanup(func() { currentGOOS = originalGOOS })
	ctx := context.Background()
	said := func(text string) { *replies = append(*replies, text) }

	telegram, err := NewTelegramBot("token", nil, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	telegram.httpClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		said(string(body))
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":1}}`))}, nil
	})}
	discord, err := NewDiscordBot("token", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	discord.sendMessageFn = func(_ context.Context, _, text string) error { said(text); return nil }
	slack, err := NewSlackBot("xoxb-token", "xapp-token", nil, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	slack.sendMessageFn = func(_ context.Context, _, text string) (*SendResult, error) { said(text); return nil, nil }
	feishu, _, _, _ := newAttachmentFeishuBot(t, nil)
	feishu.sendMessageFn = func(_ context.Context, _, _, text string) error { said(text); return nil }
	imessage, err := NewIMessageBot("+123", "", "")
	if err != nil {
		t.Fatal(err)
	}
	imessage.resolvedServiceID = "TEST"
	imessage.execFn = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		said(strings.Join(args, " "))
		return nil, nil
	}
	m := NewManager(nil, nil)
	m.SetGate(gate)
	m.SetHandler(handler)
	for _, c := range []Channel{telegram, discord, slack, feishu, imessage} {
		if err := m.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	return map[string]gated{
		"telegram": {"7", func(text string) {
			telegram.handleIncomingMessage(&TelegramMessage{Text: text, From: &TelegramUser{ID: 7}, Chat: &TelegramChat{ID: 9, Type: "private"}})
		}, nil},
		"discord": {"U7", func(text string) {
			discord.handleMessageEvent(ctx, &discordInboundMessage{text: text, userID: "U7", channelID: "D1", channelType: "dm"})
		}, nil},
		"slack": {"U7", func(text string) {
			slack.handleMessageEvent(ctx, &slackInboundMessage{text: text, userID: "U7", channelID: "D1", channelType: "im"})
		}, func(text string) {
			if reply := slack.slashCommandReply(ctx, &slackInboundMessage{text: text, userID: "U7", channelID: "C1", channelType: "slash"}); reply != "" {
				said(reply)
			}
		}},
		"feishu": {"ou_7", func(text string) {
			feishu.handleMessageEvent(ctx, buildFeishuContentEvent("text", `{"text":"`+text+` `+nextTestMsgID()+`"}`, "p2p", "ou_7", "u7", "chat1", nil))
		}, nil},
		"imessage": {"+777", func(text string) { imessage.handleSingleInbound(ctx, IMessageInbound{Sender: "+777", Text: text}) }, nil},
	}
}

func TestEveryChannelAsksTheGateFirst(t *testing.T) {
	var asked []GateRequest
	allow := false
	gate := func(_ context.Context, r GateRequest) GateDecision {
		asked = append(asked, r)
		if allow {
			return GateDecision{Allowed: true}
		}
		if !r.Private {
			return GateDecision{}
		}
		return GateDecision{Reply: "link this account first"}
	}
	handler := &countingHandler{}
	var replies []string
	for name, bot := range gatedBots(t, gate, handler, &replies) {
		// A stranger, also one who only asks for help or for their own id.
		allow = false
		for _, text := range []string{"hello", "/help", "/whoami", "/agent qa-1 do it"} {
			asked, replies, handler.calls = nil, nil, 0
			bot.private(text)
			if len(asked) != 1 || asked[0].Account != bot.account || !asked[0].Private || !strings.HasPrefix(asked[0].Text, text) {
				t.Fatalf("%s %q: asked %+v", name, text, asked)
			}
			if handler.calls != 0 || len(replies) != 1 || !strings.Contains(replies[0], "link this account first") {
				t.Fatalf("%s %q: calls=%d replies=%q", name, text, handler.calls, replies)
			}
		}
		if bot.group != nil {
			asked, replies = nil, nil
			bot.group("hello")
			if len(asked) != 1 || asked[0].Private || len(replies) != 0 {
				t.Fatalf("%s group: %+v %q", name, asked, replies)
			}
		}
		// The gate's yes is enough: the empty allowlist says nothing here.
		allow = true
		replies, handler.calls = nil, 0
		bot.private("hello")
		if handler.calls != 1 {
			t.Fatalf("%s: a linked account did not get through: %q", name, replies)
		}
	}
}

func TestAnApprovalButtonDoesNothingBehindAGate(t *testing.T) {
	gate := func(context.Context, GateRequest) GateDecision { return GateDecision{Allowed: true} }
	var body string
	telegram, err := NewTelegramBot("token", []int64{7}, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	telegram.httpClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		body = string(raw)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}
	approved := false
	approve := func(context.Context, ApprovalCallback) error { approved = true; return nil }
	telegram.SetApprovalCallbackHandler(approve)
	telegram.SetGate(gate)
	telegram.handleApprovalCallback(&telegramCallbackQuery{ID: "1", From: &TelegramUser{ID: 7}, Message: &TelegramMessage{MessageID: 1, Chat: &TelegramChat{ID: 7, Type: "private"}}, Data: "fb:apr:apr_123:a"})
	if approved || !strings.Contains(body, approveInApp) {
		t.Fatalf("approved=%v reply=%q", approved, body)
	}
	feishu, _, _, _ := newAttachmentFeishuBot(t, []string{"ou_7"})
	feishu.SetApprovalCallbackHandler(approve)
	feishu.SetGate(gate)
	event := &callback.CardActionTriggerEvent{Event: &callback.CardActionTriggerRequest{Operator: &callback.Operator{OpenID: "ou_7"}, Action: &callback.CallBackAction{Value: map[string]interface{}{"approval_id": "apr_123", "decision": "approved"}}}}
	response, err := feishu.handleApprovalAction(context.Background(), event)
	if err != nil || approved || response.Toast.Content != approveInApp {
		t.Fatalf("approved=%v %+v %v", approved, response, err)
	}
}

func TestAChannelWithoutAGateCannotBeHosted(t *testing.T) {
	m := NewManager(nil, nil)
	m.SetGate(func(context.Context, GateRequest) GateDecision { return GateDecision{} })
	if err := m.Register(&DemailChannel{}); err == nil {
		t.Fatal("a channel that asks nobody was registered")
	}
}
