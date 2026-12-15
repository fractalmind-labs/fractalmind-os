package channels

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/protocol"
)

type fakeFeishuHandler struct {
	called bool
	reply  string
	err    error
	last   *protocol.Message
}

// nextTestMsgID returns a unique message ID for each test event so message-ID
// deduplication does not collapse distinct events in the same test bot.
var testMsgCounter int

func nextTestMsgID() string {
	testMsgCounter++
	return "msg_" + strconv.Itoa(testMsgCounter)
}

func (f *fakeFeishuHandler) HandleIncoming(ctx context.Context, msg *protocol.Message) (string, error) {
	f.called = true
	f.last = msg
	return f.reply, f.err
}

type feishuSendCapture struct {
	receiveIDType string
	receiveID     string
	text          string
}

func TestFeishuStartStop(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_1"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	started := 0
	stopped := 0
	bot.startFn = func(ctx context.Context) error {
		started++
		return nil
	}
	bot.stopFn = func() error {
		stopped++
		return nil
	}

	if err := bot.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !bot.IsRunning() {
		t.Fatalf("expected running")
	}
	if started != 1 {
		t.Fatalf("expected start count 1, got %d", started)
	}

	if err := bot.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if bot.IsRunning() {
		t.Fatalf("expected stopped")
	}
	if stopped != 1 {
		t.Fatalf("expected stop count 1, got %d", stopped)
	}
}

func TestFeishuHelpIncludesToAlias(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	text := bot.helpText()
	if !strings.Contains(text, "/to <name> <task") {
		t.Fatalf("expected help text to include /to usage")
	}
	if !strings.Contains(text, "allowlist") {
		t.Fatalf("expected help text to mention allowlist")
	}
}

func TestFeishuDropsAppSenderMessages(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	sendCalls := 0
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sendCalls++
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)

	// Even when the open_id passes the allowlist, an app-sent message must
	// never reach the agent handler (echo/self-reply loop guard).
	bot.handleMessageEvent(context.Background(), buildFeishuEventWithSenderType("hello", "p2p", "ou_allowed", "u1", "chat1", "app"))
	if handler.called {
		t.Fatalf("expected handler not called for app sender")
	}
	if sendCalls != 0 {
		t.Fatalf("expected no replies for app sender, got %d (%q)", sendCalls, sent.text)
	}
}

func TestFeishuAllowlist(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("hello", "p2p", "ou_allowed", "u1", "chat1"))
	if !handler.called {
		t.Fatalf("expected handler to be called")
	}
	if sent.text != "ok" {
		t.Fatalf("expected reply ok, got %q", sent.text)
	}

	handler.called = false
	sent = feishuSendCapture{}
	bot.handleMessageEvent(context.Background(), buildFeishuEvent("hello", "p2p", "ou_blocked", "u2", "chat1"))
	if handler.called {
		t.Fatalf("expected handler not called for unauthorized user")
	}
	if !strings.Contains(sent.text, "Unauthorized") {
		t.Fatalf("expected unauthorized reply, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "ou_blocked") {
		t.Fatalf("expected open_id in reply, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "u2") {
		t.Fatalf("expected user_id in reply, got %q", sent.text)
	}
}

func TestFeishuMessageIDDedup(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	var calls int
	bot.SetHandler(&fakeFeishuHandler{reply: "ok"})
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		return nil
	}

	// Use the same message ID twice with a unique text so content dedup cannot
	// be the reason the second is dropped.
	text := "dedup regression " + nextTestMsgID()
	bot.handler = p2pHandlerCallCounter{bot: bot, count: &calls}

	ev := buildFeishuEventWithMsgID(text, "p2p", "ou_allowed", "u1", "chat1", "msg_dedup_regression")
	if err := bot.handleMessageEvent(context.Background(), ev); err != nil {
		t.Fatalf("first handle: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 handler call, got %d", calls)
	}
	if err := bot.handleMessageEvent(context.Background(), ev); err != nil {
		t.Fatalf("second handle: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected still 1 handler call after redelivery, got %d", calls)
	}

	// A different message ID (with distinct text so content dedup does not
	// interfere) must still be processed; only same-ID redelivery is deduped.
	ev2 := buildFeishuEventWithMsgID("distinct text "+nextTestMsgID(), "p2p", "ou_allowed", "u1", "chat1", nextTestMsgID())
	if err := bot.handleMessageEvent(context.Background(), ev2); err != nil {
		t.Fatalf("distinct id handle: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 handler calls after distinct id, got %d", calls)
	}
}

func TestFeishuMessageIDDedupPersists(t *testing.T) {
	dir := t.TempDir()
	dupFile := filepath.Join(dir, "seen.json")

	newBot := func() *FeishuBot {
		bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
		if err != nil {
			t.Fatalf("NewFeishuBot: %v", err)
		}
		bot.ConfigureDedupe(dupFile)
		bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
			return nil
		}
		if err := bot.Start(context.Background()); err != nil {
			t.Fatalf("start: %v", err)
		}
		return bot
	}

	var calls int
	text := "persist regression " + nextTestMsgID()
	msgID := "msg_persist_regression"

	bot1 := newBot()
	bot1.handler = p2pHandlerCallCounter{bot: bot1, count: &calls}
	_ = bot1.handleMessageEvent(context.Background(), buildFeishuEventWithMsgID(text, "p2p", "ou_allowed", "u1", "chat1", msgID))
	if calls != 1 {
		t.Fatalf("expected 1 call in first bot, got %d", calls)
	}
	_ = bot1.Stop(context.Background())

	// A fresh bot reading the same dedupe file must reject the same message ID.
	bot2 := newBot()
	bot2.handler = p2pHandlerCallCounter{bot: bot2, count: &calls}
	_ = bot2.handleMessageEvent(context.Background(), buildFeishuEventWithMsgID(text, "p2p", "ou_allowed", "u1", "chat1", msgID))
	if calls != 1 {
		t.Fatalf("expected still 1 call after restart, got %d", calls)
	}
	_ = bot2.Stop(context.Background())
}

type p2pHandlerCallCounter struct {
	bot   *FeishuBot
	count *int
}

func (h p2pHandlerCallCounter) HandleIncoming(ctx context.Context, msg *protocol.Message) (string, error) {
	*h.count++
	return "ok", nil
}

func TestFeishuWhoamiCommand(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/whoami", "p2p", "ou_me", "u_me", "chat1"))

	if !strings.Contains(sent.text, "open_id: ou_me") {
		t.Fatalf("expected open_id, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "user_id: u_me") {
		t.Fatalf("expected user_id, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "chat_id: chat1") {
		t.Fatalf("expected chat_id, got %q", sent.text)
	}
}

func TestFeishuStatusDoesNotLeakSecret(t *testing.T) {
	bot, err := NewFeishuBot("app", "feishu-secret", "feishu", nil, "qa-1", []string{"qa-1"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/status", "p2p", "ou_me", "u_me", "chat1"))

	if !strings.Contains(sent.text, "Bot Status") {
		t.Fatalf("expected status header, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "bot: feishu") {
		t.Fatalf("expected bot name line, got %q", sent.text)
	}
	if strings.Contains(sent.text, "feishu-secret") {
		t.Fatalf("expected status to omit secret, got %q", sent.text)
	}
}

func TestFeishuAgentsCommand(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "qa-1", []string{"qa-1", "coder-a"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/agents", "p2p", "ou_me", "u_me", "chat1"))

	if !strings.Contains(sent.text, "Allowed agents:") {
		t.Fatalf("expected agents header, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "Default agent: qa-1") {
		t.Fatalf("expected default agent, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "coder-a") {
		t.Fatalf("expected allowlisted agent, got %q", sent.text)
	}
	if strings.Count(sent.text, "qa-1") != 1 {
		t.Fatalf("expected default agent listed once, got %q", sent.text)
	}
}

func TestFeishuAgentsAllowlistUnset(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "qa-1", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/agents", "p2p", "ou_me", "u_me", "chat1"))

	if strings.Contains(sent.text, "No agents configured") {
		t.Fatalf("unexpected empty agents reply: %q", sent.text)
	}
	if !strings.Contains(sent.text, "Default agent: qa-1") {
		t.Fatalf("expected default agent, got %q", sent.text)
	}
	if strings.Count(sent.text, "qa-1") != 1 {
		t.Fatalf("expected default agent listed once, got %q", sent.text)
	}
}

func TestFeishuAgentsEmptyConfigHint(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/agents", "p2p", "ou_me", "u_me", "chat1"))

	if !strings.Contains(sent.text, "agents.<name>.channels") {
		t.Fatalf("expected defaultAgent hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "agents.<name>.channels") {
		t.Fatalf("expected allowedAgents hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/agent <name> <task>") {
		t.Fatalf("expected /agent hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/to <name> <task>") {
		t.Fatalf("expected /to hint, got %q", sent.text)
	}
}

func TestFeishuAgentAllowlistHint(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "coder-a", []string{"coder-a"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/agent other test", "p2p", "ou_allowed", "u1", "chat1"))

	if !strings.Contains(sent.text, "agents.<name>.channels") {
		t.Fatalf("expected allowedAgents hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/agents") {
		t.Fatalf("expected /agents hint, got %q", sent.text)
	}
}

func TestFeishuAgentNotAllowedDefaultOnly(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "qa-1", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/agent other test", "p2p", "ou_allowed", "u1", "chat1"))

	if !strings.Contains(sent.text, "Only the default agent receives this channel") {
		t.Fatalf("expected default-only hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "agents.<name>.channels") {
		t.Fatalf("expected allowedAgents hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/agents") {
		t.Fatalf("expected /agents hint, got %q", sent.text)
	}
}

func TestFeishuDefaultAgentMissingGuidance(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", []string{"qa-1"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("hello", "p2p", "ou_allowed", "u1", "chat1"))

	if !strings.Contains(sent.text, "Set the channel default") {
		t.Fatalf("expected config key hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/agent <name> <task>") {
		t.Fatalf("expected /agent hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/to <name> <task>") {
		t.Fatalf("expected /to hint, got %q", sent.text)
	}
	if !strings.Contains(sent.text, "/agents") {
		t.Fatalf("expected /agents hint, got %q", sent.text)
	}
}

func TestFeishuAgentCommandUsageHint(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "qa-1", []string{"qa-1"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	for _, input := range []string{"/agent   ", "/to   "} {
		sent = feishuSendCapture{}
		bot.handleMessageEvent(context.Background(), buildFeishuEvent(input, "p2p", "ou_allowed", "u1", "chat1"))

		command := agentCommandName(input)
		if command == "" {
			command = "/agent"
		}
		expected := fmt.Sprintf("usage: %s <name> <task>", command)
		if !strings.Contains(sent.text, expected) {
			t.Fatalf("expected usage hint for %q, got %q", input, sent.text)
		}
		if !strings.Contains(sent.text, "Tip: use /agents") {
			t.Fatalf("expected /agents tip for %q, got %q", input, sent.text)
		}
	}
}

func TestFeishuAgentCommandRoutes(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", []string{"coder-a"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("/agent coder-a do work", "p2p", "ou_allowed", "u1", "chat1"))

	if !handler.called {
		t.Fatalf("expected handler to be called")
	}
	if handler.last == nil {
		t.Fatalf("expected message payload")
	}
	data, ok := handler.last.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected map data, got %T", handler.last.Data)
	}
	if data["agent"] != "coder-a" {
		t.Fatalf("expected agent coder-a, got %v", data["agent"])
	}
	if data["text"] != "do work" {
		t.Fatalf("expected task text, got %v", data["text"])
	}
	if sent.text != "ok" {
		t.Fatalf("expected reply ok, got %q", sent.text)
	}
}

func TestFeishuProtocolMessageIncludesReceiverIdentity(t *testing.T) {
	bot, err := NewFeishuBot("cli_support", "secret", "feishu", []string{"ou_allowed"}, "main", []string{"main"})
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	msg := &feishuInboundMessage{
		text:           "hello",
		openID:         "ou_allowed",
		userID:         "u1",
		chatID:         "oc1",
		chatType:       "p2p",
		messageID:      "om1",
		agentSpecified: true,
	}
	protocolMessage := bot.toProtocolMessage(msg, "hello", "main")
	data, ok := protocolMessage.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected message data map, got %T", protocolMessage.Data)
	}
	if data["receiver_id"] != "cli_support" {
		t.Fatalf("receiver_id=%v", data["receiver_id"])
	}
	if data["agent_specified"] != true {
		t.Fatalf("agent_specified=%v", data["agent_specified"])
	}
}

func TestFeishuReplyTruncation(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_1"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}

	msg := &feishuInboundMessage{replyIDType: "open_id", replyID: "ou_1"}
	longText := strings.Repeat("a", maxFeishuReplyChars+10)

	if err := bot.reply(context.Background(), msg, longText); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if !strings.Contains(sent.text, "…(truncated)") {
		t.Fatalf("expected truncated suffix, got %q", sent.text)
	}
	if len(sent.text) < maxFeishuReplyChars {
		t.Fatalf("expected truncated text length >= max, got %d", len(sent.text))
	}
}

func buildFeishuEvent(text, chatType, openID, userID, chatID string) *larkim.P2MessageReceiveV1 {
	return buildFeishuEventWithSenderType(text, chatType, openID, userID, chatID, "user")
}

func buildFeishuEventWithSenderType(text, chatType, openID, userID, chatID, senderType string) *larkim.P2MessageReceiveV1 {
	return buildFeishuEventFull(text, chatType, openID, userID, chatID, senderType, nextTestMsgID())
}

func buildFeishuEventWithMsgID(text, chatType, openID, userID, chatID, msgID string) *larkim.P2MessageReceiveV1 {
	return buildFeishuEventFull(text, chatType, openID, userID, chatID, "user", msgID)
}

func buildFeishuEventFull(text, chatType, openID, userID, chatID, senderType, msgID string) *larkim.P2MessageReceiveV1 {
	content := fmt.Sprintf(`{"text":%q}`, text)
	return &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Sender: &larkim.EventSender{
				SenderId: &larkim.UserId{
					OpenId: strPtr(openID),
					UserId: strPtr(userID),
				},
				SenderType: strPtr(senderType),
			},
			Message: &larkim.EventMessage{
				MessageId:   strPtr(msgID),
				ChatId:      strPtr(chatID),
				ChatType:    strPtr(chatType),
				MessageType: strPtr("text"),
				Content:     strPtr(content),
			},
		},
	}
}

func TestFeishuSendWithImages(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_1"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	var sentTexts []string
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sentTexts = append(sentTexts, text)
		return nil
	}

	var uploaded []string
	bot.uploadImageFn = func(ctx context.Context, imagePath string) (string, error) {
		uploaded = append(uploaded, imagePath)
		return "img_" + imagePath, nil
	}

	var sentImages []string
	bot.sendImageFn = func(ctx context.Context, receiveIDType, receiveID, imageKey string) error {
		sentImages = append(sentImages, imageKey)
		return nil
	}

	result, err := bot.Send(context.Background(), OutboundMessage{
		To:     "oc_1",
		Text:   "caption",
		Images: []string{"/tmp/a.png", "/tmp/b.png"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if result == nil || result.ChannelID != "oc_1" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if len(sentTexts) != 1 || sentTexts[0] != "caption" {
		t.Fatalf("expected caption text sent first, got %v", sentTexts)
	}
	if len(uploaded) != 2 || uploaded[0] != "/tmp/a.png" || uploaded[1] != "/tmp/b.png" {
		t.Fatalf("expected both images uploaded in order, got %v", uploaded)
	}
	if len(sentImages) != 2 || sentImages[0] != "img_/tmp/a.png" || sentImages[1] != "img_/tmp/b.png" {
		t.Fatalf("expected one image message per uploaded key, got %v", sentImages)
	}
}

func TestFeishuSendImagesOnlySkipsText(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}

	textCalls := 0
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		textCalls++
		return nil
	}
	bot.uploadImageFn = func(ctx context.Context, imagePath string) (string, error) {
		return "img_key", nil
	}
	bot.sendImageFn = func(ctx context.Context, receiveIDType, receiveID, imageKey string) error {
		return nil
	}

	if _, err := bot.Send(context.Background(), OutboundMessage{To: "oc_1", Images: []string{"/tmp/a.png"}}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if textCalls != 0 {
		t.Fatalf("expected no text message for images-only send, got %d calls", textCalls)
	}
}

func TestFeishuSendImageUploadFailurePropagates(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	textCalls := 0
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		textCalls++
		return nil
	}
	bot.uploadImageFn = func(ctx context.Context, imagePath string) (string, error) {
		return "", errors.New("upload denied")
	}
	bot.sendImageFn = func(ctx context.Context, receiveIDType, receiveID, imageKey string) error {
		t.Fatalf("sendImageFn should not be called when upload fails")
		return nil
	}

	_, err = bot.Send(context.Background(), OutboundMessage{To: "oc_1", Text: "caption", Images: []string{"/tmp/a.png"}})
	if err == nil || !strings.Contains(err.Error(), "upload denied") {
		t.Fatalf("expected upload error to propagate, got %v", err)
	}
	if textCalls != 0 {
		t.Fatalf("expected zero chat-side sends when upload fails (caption must not be delivered), got %d text calls", textCalls)
	}
}

func TestFeishuSendImageUploadFailureMidwayLeavesNoSends(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	textCalls := 0
	imageSendCalls := 0
	uploadCalls := 0
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		textCalls++
		return nil
	}
	bot.uploadImageFn = func(ctx context.Context, imagePath string) (string, error) {
		uploadCalls++
		if uploadCalls == 2 {
			return "", errors.New("second upload denied")
		}
		return "img_key_" + imagePath, nil
	}
	bot.sendImageFn = func(ctx context.Context, receiveIDType, receiveID, imageKey string) error {
		imageSendCalls++
		return nil
	}

	_, err = bot.Send(context.Background(), OutboundMessage{To: "oc_1", Text: "caption", Images: []string{"/tmp/a.png", "/tmp/b.png"}})
	if err == nil || !strings.Contains(err.Error(), "second upload denied") {
		t.Fatalf("expected second upload error to propagate, got %v", err)
	}
	if textCalls != 0 {
		t.Fatalf("expected zero caption sends when a later image upload fails, got %d text calls", textCalls)
	}
	if imageSendCalls != 0 {
		t.Fatalf("expected zero image sends when a later image upload fails, got %d image sends", imageSendCalls)
	}
}

func TestFeishuUploadImageValidation(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", nil, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	bot.apiClient = lark.NewClient("app", "secret")

	t.Run("missing file", func(t *testing.T) {
		_, err := bot.uploadImage(context.Background(), filepath.Join(t.TempDir(), "nope.png"))
		if err == nil {
			t.Fatalf("expected error for missing file")
		}
	})

	t.Run("empty file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "empty.png")
		if err := os.WriteFile(path, []byte{}, 0644); err != nil {
			t.Fatalf("write empty file: %v", err)
		}
		_, err := bot.uploadImage(context.Background(), path)
		if err == nil || !strings.Contains(err.Error(), "empty") {
			t.Fatalf("expected empty-file error, got %v", err)
		}
	})

	t.Run("oversize file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "big.png")
		if err := os.WriteFile(path, make([]byte, feishuImageMaxBytes+1), 0644); err != nil {
			t.Fatalf("write big file: %v", err)
		}
		_, err := bot.uploadImage(context.Background(), path)
		if err == nil || !strings.Contains(err.Error(), "exceeds 10MB") {
			t.Fatalf("expected size-limit error, got %v", err)
		}
	})

	t.Run("directory path", func(t *testing.T) {
		dir := t.TempDir()
		_, err := bot.uploadImage(context.Background(), dir)
		if err == nil || !strings.Contains(err.Error(), "directory") {
			t.Fatalf("expected directory rejection, got %v", err)
		}
	})
}

func strPtr(value string) *string {
	return &value
}

func groupMention(text, openID string) *larkim.P2MessageReceiveV1 {
	ev := buildFeishuEvent(text, "group", openID, "u1", "oc_group")
	key := "@_user_1"
	ev.Event.Message.Mentions = []*larkim.MentionEvent{{Key: &key}}
	return ev
}

func TestFeishuGroupMentionFromAllowedUserReachesHandler(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	var sent feishuSendCapture
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}
	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)

	bot.handleMessageEvent(context.Background(), groupMention("@_user_1 hello", "ou_allowed"))
	if !handler.called {
		t.Fatalf("expected handler for an allowed @-mention in a group")
	}
	data, ok := handler.last.Data.(map[string]interface{})
	if !ok || data["text"] != "hello" {
		t.Fatalf("expected mention placeholder stripped, got %v", handler.last.Data)
	}
	if sent.receiveID != "" && sent.receiveID != "oc_group" {
		t.Fatalf("expected any reply in the group chat, got %q", sent.receiveID)
	}
}

func TestFeishuGroupMessageWithoutMentionIsIgnored(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)

	bot.handleMessageEvent(context.Background(), buildFeishuEvent("hello", "group", "ou_allowed", "u1", "oc_group"))
	if handler.called {
		t.Fatalf("expected group message without a mention to be ignored")
	}
}

func TestFeishuGroupMentionFromStrangerGetsNoReply(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "", nil)
	if err != nil {
		t.Fatalf("NewFeishuBot: %v", err)
	}
	sendCalls := 0
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		sendCalls++
		return nil
	}
	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)

	bot.handleMessageEvent(context.Background(), groupMention("@_user_1 hello", "ou_stranger"))
	if handler.called || sendCalls != 0 {
		t.Fatalf("expected silence for a stranger in a group, handler=%v sends=%d", handler.called, sendCalls)
	}
}

type recordedDownload struct {
	messageID    string
	resourceType string
	key          string
	suggested    string
}

type downloadLog struct {
	calls []recordedDownload
	fail  map[string]error
	dir   string
}

func (d *downloadLog) download(ctx context.Context, messageID, resourceType, key, suggestedName string) (string, string, error) {
	d.calls = append(d.calls, recordedDownload{messageID, resourceType, key, suggestedName})
	if err := d.fail[key]; err != nil {
		return "", "", err
	}
	mime := "application/octet-stream"
	switch resourceType {
	case "image":
		mime = "image/png"
	case "file":
		mime = "application/pdf"
	}
	return filepath.Join(d.dir, sanitizeFeishuFilename(suggestedName)), mime, nil
}

func newAttachmentFeishuBot(t *testing.T, allowed []string) (*FeishuBot, *fakeFeishuHandler, *downloadLog, *feishuSendCapture) {
	t.Helper()
	bot, err := NewFeishuBot("app", "secret", "feishu", allowed, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &fakeFeishuHandler{reply: "ok"}
	bot.SetHandler(handler)
	sent := &feishuSendCapture{}
	bot.sendMessageFn = func(ctx context.Context, receiveIDType, receiveID, text string) error {
		*sent = feishuSendCapture{receiveIDType: receiveIDType, receiveID: receiveID, text: text}
		return nil
	}
	log := &downloadLog{dir: t.TempDir(), fail: map[string]error{}}
	bot.downloadResourceFn = log.download
	return bot, handler, log, sent
}

func buildFeishuContentEvent(messageType, content, chatType, openID, userID, chatID string, mentions []*larkim.MentionEvent) *larkim.P2MessageReceiveV1 {
	ev := buildFeishuEventFull("ignored", chatType, openID, userID, chatID, "user", nextTestMsgID())
	ev.Event.Message.MessageType = strPtr(messageType)
	ev.Event.Message.Content = strPtr(content)
	ev.Event.Message.Mentions = mentions
	return ev
}

func feishuMention(key, name, openID string) *larkim.MentionEvent {
	mention := &larkim.MentionEvent{Key: strPtr(key), Name: strPtr(name)}
	if openID != "" {
		mention.Id = &larkim.UserId{OpenId: strPtr(openID)}
	}
	return mention
}

func protocolAttachments(t *testing.T, msg *protocol.Message) (map[string]interface{}, []protocol.Attachment) {
	t.Helper()
	if msg == nil {
		t.Fatal("nil protocol message")
	}
	data, ok := msg.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data type %T", msg.Data)
	}
	got, ok := data["attachments"].([]protocol.Attachment)
	if !ok {
		t.Fatalf("data attachments %#v", data["attachments"])
	}
	if len(msg.Attachments) != len(got) {
		t.Fatalf("protocol attachments=%d data attachments=%d", len(msg.Attachments), len(got))
	}
	return data, got
}

func TestFeishuImageMessageReachesDefaultAgent(t *testing.T) {
	bot, handler, downloads, _ := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	ev := buildFeishuContentEvent("image", `{"image_key":"img_pure"}`, "p2p", "ou_allowed", "u1", "chat1", nil)
	bot.handleMessageEvent(context.Background(), ev)
	if !handler.called {
		t.Fatal("expected pure image to reach the handler")
	}
	data, atts := protocolAttachments(t, handler.last)
	if data["text"] != "" || data["agent"] != "main" || data["agent_specified"] != false {
		t.Fatalf("routing payload: %#v", data)
	}
	if len(atts) != 1 || atts[0].Type != "image" || atts[0].LocalPath == "" || atts[0].MimeType != "image/png" {
		t.Fatalf("attachment: %#v", atts)
	}
	messageID, _ := data["message_id"].(string)
	wantURL := "feishu://message/" + messageID + "/resource/img_pure?type=image"
	if atts[0].URL != wantURL || atts[0].Channel != "feishu" {
		t.Fatalf("attachment url=%q channel=%q", atts[0].URL, atts[0].Channel)
	}
	if len(downloads.calls) != 1 || downloads.calls[0].key != "img_pure" || downloads.calls[0].resourceType != "image" || downloads.calls[0].suggested != "image" {
		t.Fatalf("downloads: %#v", downloads.calls)
	}

	handler.called = false
	before := len(downloads.calls)
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("image", `{"image_key":"img_group"}`, "group", "ou_allowed", "u1", "oc_group", nil))
	if handler.called || len(downloads.calls) != before {
		t.Fatal("group image without a mention was downloaded or delivered")
	}
}

func TestFeishuGroupPostMentionKeepsTextAndImage(t *testing.T) {
	bot, handler, downloads, _ := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	content := `{
		"zh_cn": {
			"title": "日报",
			"content": [[
				{"tag":"text","text":"请看 "},
				{"tag":"at","user_id":"@_user_1","user_name":"FractalBot"},
				{"tag":"text","text":"这张图"}
			],[
				{"tag":"img","image_key":"img_group"}
			]]
		}
	}`
	ev := buildFeishuContentEvent("post", content, "group", "ou_allowed", "u1", "oc_group", []*larkim.MentionEvent{
		feishuMention("@_user_1", "FractalBot", "ou_bot"),
	})
	bot.handleMessageEvent(context.Background(), ev)
	if !handler.called {
		t.Fatal("expected mentioned group post to reach the handler")
	}
	data, atts := protocolAttachments(t, handler.last)
	if data["text"] != "日报\n请看 这张图" {
		t.Fatalf("text=%q", data["text"])
	}
	if strings.Contains(data["text"].(string), "@_user_1") || strings.Contains(data["text"].(string), "FractalBot") {
		t.Fatalf("bot mention was kept: %q", data["text"])
	}
	if len(atts) != 1 || atts[0].Type != "image" || atts[0].LocalPath == "" {
		t.Fatalf("attachment: %#v", atts)
	}
	if len(downloads.calls) != 1 || downloads.calls[0].key != "img_group" || downloads.calls[0].resourceType != "image" {
		t.Fatalf("downloads: %#v", downloads.calls)
	}
}

func TestFeishuPostLocalesExtractImages(t *testing.T) {
	bot, handler, downloads, _ := newAttachmentFeishuBot(t, []string{"ou_allowed"})

	t.Run("zh_cn preferred over en_us", func(t *testing.T) {
		handler.called = false
		downloads.calls = nil
		content := `{
			"en_us": {"title":"English","content":[[{"tag":"img","image_key":"img_en"}]]},
			"zh_cn": {"title":"中文","content":[[{"tag":"text","text":"两张"},{"tag":"img","image_key":"img_zh1"},{"tag":"img","image_key":"img_zh2"}]]}
		}`
		bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("post", content, "p2p", "ou_allowed", "u1", "chat1", nil))
		if !handler.called {
			t.Fatal("expected zh_cn post to be delivered")
		}
		data, atts := protocolAttachments(t, handler.last)
		if data["text"] != "中文\n两张" {
			t.Fatalf("text=%q", data["text"])
		}
		if len(atts) != 2 || atts[0].URL == "" || !strings.Contains(atts[0].URL, "img_zh1") || !strings.Contains(atts[1].URL, "img_zh2") {
			t.Fatalf("attachments: %#v", atts)
		}
		if len(downloads.calls) != 2 || downloads.calls[0].key != "img_zh1" || downloads.calls[1].key != "img_zh2" {
			t.Fatalf("downloads: %#v", downloads.calls)
		}
	})

	t.Run("en_us", func(t *testing.T) {
		handler.called = false
		downloads.calls = nil
		content := `{
			"en_us": {
				"title": "Notes",
				"content": [
					[{"tag":"md","text":"see "},{"tag":"a","text":"docs","href":"https://example.com"}],
					[{"tag":"img","image_key":"img_c"},{"tag":"img","image_key":"img_d"}]
				]
			}
		}`
		bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("post", content, "p2p", "ou_allowed", "u1", "chat1", nil))
		data, atts := protocolAttachments(t, handler.last)
		if data["text"] != "Notes\nsee docs" {
			t.Fatalf("text=%q", data["text"])
		}
		if len(atts) != 2 || !strings.Contains(atts[0].URL, "img_c") || !strings.Contains(atts[1].URL, "img_d") {
			t.Fatalf("attachments: %#v", atts)
		}
	})

	t.Run("flat", func(t *testing.T) {
		handler.called = false
		downloads.calls = nil
		content := `{"title":"flat","content":[[{"tag":"text","text":"hello"},{"tag":"img","image_key":"img_flat"}]]}`
		bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("post", content, "p2p", "ou_allowed", "u1", "chat1", nil))
		data, atts := protocolAttachments(t, handler.last)
		if data["text"] != "flat\nhello" || len(atts) != 1 || !strings.Contains(atts[0].URL, "img_flat") {
			t.Fatalf("text=%q attachments=%#v", data["text"], atts)
		}
	})
}

func TestFeishuFileAttachment(t *testing.T) {
	bot, handler, downloads, _ := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	ev := buildFeishuContentEvent("file", `{"file_key":"file_abc","file_name":"quarterly report.pdf"}`, "p2p", "ou_allowed", "u1", "chat1", nil)
	bot.handleMessageEvent(context.Background(), ev)
	if !handler.called {
		t.Fatal("expected file message to reach the handler")
	}
	_, atts := protocolAttachments(t, handler.last)
	if len(atts) != 1 {
		t.Fatalf("attachments: %#v", atts)
	}
	att := atts[0]
	if att.Type != "file" || att.Filename != "quarterly_report.pdf" || att.MimeType != "application/pdf" || att.LocalPath == "" {
		t.Fatalf("attachment: %#v", att)
	}
	if !strings.HasSuffix(att.LocalPath, "quarterly_report.pdf") || !strings.Contains(att.URL, "file_abc") || !strings.Contains(att.URL, "type=file") {
		t.Fatalf("path=%q url=%q", att.LocalPath, att.URL)
	}
	if len(downloads.calls) != 1 || downloads.calls[0].suggested != "quarterly report.pdf" || downloads.calls[0].resourceType != "file" {
		t.Fatalf("downloads: %#v", downloads.calls)
	}
}

func TestFeishuDownloadFailureKeepsMessage(t *testing.T) {
	bot, handler, downloads, _ := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	downloads.fail["img_bad"] = errors.New("feishu down")
	content := `{"title":"pics","content":[[{"tag":"img","image_key":"img_bad"},{"tag":"img","image_key":"img_ok"}]]}`
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("post", content, "p2p", "ou_allowed", "u1", "chat1", nil))
	if !handler.called {
		t.Fatal("download failure dropped the message")
	}
	data, atts := protocolAttachments(t, handler.last)
	if data["text"] != "pics" || len(atts) != 2 {
		t.Fatalf("text=%q attachments=%#v", data["text"], atts)
	}
	if atts[0].LocalPath != "" || !strings.Contains(atts[0].URL, "img_bad") || atts[0].Type != "image" {
		t.Fatalf("failed attachment should keep the feishu url: %#v", atts[0])
	}
	if atts[1].LocalPath == "" || !strings.Contains(atts[1].URL, "img_ok") {
		t.Fatalf("successful attachment: %#v", atts[1])
	}

	handler.called = false
	downloads.fail["file_escape"] = errors.New("feishu down")
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("file", `{"file_key":"file_escape","file_name":"../../etc/passwd"}`, "p2p", "ou_allowed", "u1", "chat1", nil))
	if !handler.called {
		t.Fatal("failed file download dropped the message")
	}
	_, atts = protocolAttachments(t, handler.last)
	if len(atts) != 1 || atts[0].LocalPath != "" || atts[0].Filename != "passwd" || strings.Contains(atts[0].Filename, "..") || strings.Contains(atts[0].Filename, "/") {
		t.Fatalf("unsafe failed attachment: %#v", atts)
	}
}

func TestFeishuUnauthorizedUserDoesNotDownload(t *testing.T) {
	bot, handler, downloads, sent := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("image", `{"image_key":"img_secret"}`, "p2p", "ou_blocked", "u2", "chat1", nil))
	if handler.called || len(downloads.calls) != 0 {
		t.Fatalf("unauthorized p2p downloaded or was delivered: handler=%v downloads=%d", handler.called, len(downloads.calls))
	}
	if !strings.Contains(sent.text, "Unauthorized") || !strings.Contains(sent.text, "ou_blocked") {
		t.Fatalf("reply=%q", sent.text)
	}

	*sent = feishuSendCapture{}
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("image", `{"image_key":"img_stranger"}`, "group", "ou_stranger", "u9", "oc_group", []*larkim.MentionEvent{
		feishuMention("@_user_1", "FractalBot", "ou_bot"),
	}))
	if handler.called || len(downloads.calls) != 0 || sent.text != "" {
		t.Fatalf("group stranger triggered work: handler=%v downloads=%d reply=%q", handler.called, len(downloads.calls), sent.text)
	}
}

func TestFeishuUnsupportedMessageTypeIgnored(t *testing.T) {
	bot, handler, downloads, sent := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("sticker", `{"file_key":"stk_1"}`, "p2p", "ou_allowed", "u1", "chat1", nil))
	if handler.called || len(downloads.calls) != 0 || sent.text != "" {
		t.Fatalf("sticker was not ignored: handler=%v downloads=%d reply=%q", handler.called, len(downloads.calls), sent.text)
	}
}

func TestFeishuResourceMessagesSkipContentDedup(t *testing.T) {
	bot, _, _, _ := newAttachmentFeishuBot(t, []string{"ou_allowed"})
	calls := 0
	bot.handler = &countingFeishuHandler{count: &calls, reply: "ok"}
	text := "same caption " + nextTestMsgID()
	content := func(key string) string {
		return fmt.Sprintf(`{"title":%q,"content":[[{"tag":"img","image_key":%q}]]}`, text, key)
	}
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("post", content("img_1"), "p2p", "ou_allowed", "u1", "chat1", nil))
	bot.handleMessageEvent(context.Background(), buildFeishuContentEvent("post", content("img_2"), "p2p", "ou_allowed", "u1", "chat1", nil))
	if calls != 2 {
		t.Fatalf("image posts with the same caption were deduped: calls=%d", calls)
	}

	phrase := "plain duplicate " + nextTestMsgID()
	bot.handleMessageEvent(context.Background(), buildFeishuEvent(phrase, "p2p", "ou_allowed", "u1", "chat1"))
	bot.handleMessageEvent(context.Background(), buildFeishuEvent(phrase, "p2p", "ou_allowed", "u1", "chat1"))
	if calls != 3 {
		t.Fatalf("text content dedup stopped working: calls=%d", calls)
	}
}

type countingFeishuHandler struct {
	count *int
	reply string
}

func (h *countingFeishuHandler) HandleIncoming(ctx context.Context, msg *protocol.Message) (string, error) {
	*h.count++
	return h.reply, nil
}

func TestFeishuPersistInboundResource(t *testing.T) {
	bot, err := NewFeishuBot("app", "secret", "feishu", []string{"ou_allowed"}, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "atts")
	bot.attachmentDir = dir
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}

	path, mime, err := bot.persistInboundResource("image", "photo", "om_1", "img_1", png)
	if err != nil {
		t.Fatal(err)
	}
	if mime != "image/png" || !strings.HasSuffix(path, ".png") {
		t.Fatalf("path=%q mime=%q", path, mime)
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("file escaped attachment dir: %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %o", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %o", dirInfo.Mode().Perm())
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(png) {
		t.Fatalf("file bytes: %v %q", err, got)
	}

	escaped, _, err := bot.persistInboundResource("file", `../../etc/passwd.png`, "om_2", "file_2", []byte("not-a-secret"))
	if err != nil {
		t.Fatal(err)
	}
	rel, err = filepath.Rel(dir, escaped)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.Contains(rel, "/") {
		t.Fatalf("traversal was not contained: %s", escaped)
	}
	if !strings.HasSuffix(escaped, ".png") || !strings.Contains(filepath.Base(escaped), "passwd") {
		t.Fatalf("sanitized name: %s", escaped)
	}

	_, _, err = bot.persistInboundResource("file", "big.bin", "om_3", "file_3", make([]byte, feishuInboundResourceMaxBytes+1))
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("size limit: %v", err)
	}

	limited, err := readLimited(strings.NewReader("abcdef"), 4)
	if err == nil || limited != nil {
		t.Fatalf("readLimited: %q %v", limited, err)
	}
	exact, err := readLimited(strings.NewReader("abcd"), 4)
	if err != nil || string(exact) != "abcd" {
		t.Fatalf("readLimited exact: %q %v", exact, err)
	}

	_, _, err = bot.downloadResource(context.Background(), "om_4", "image", "img_missing", "image")
	if err == nil || !strings.Contains(err.Error(), "api client") {
		t.Fatalf("nil client download: %v", err)
	}
}
