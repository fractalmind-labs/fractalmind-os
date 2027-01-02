package channels

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/larksuite/oapi-sdk-go/v3/ws"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/protocol"
)

const (
	feishuDomainFeishu = "feishu"
	feishuDomainLark   = "lark"

	// feishuImageMaxBytes mirrors the im/v1/images upload limit (10MB).
	feishuImageMaxBytes = 10 * 1024 * 1024
	// feishuInboundResourceMaxBytes caps one downloaded image or file.
	// Feishu allows up to 100MB; the local copy stays smaller.
	feishuInboundResourceMaxBytes = 20 * 1024 * 1024

	// feishuSeenMsgMax is the maximum number of seen message IDs retained in
	// memory before older entries are evicted.
	feishuSeenMsgMax = 100000
	// feishuSeenMsgRetention is how long seen message IDs are retained so
	// long-delayed redeliveries are still caught.
	feishuSeenMsgRetention = 30 * 24 * time.Hour
)

type FeishuBot struct {
	gate Gate // set in hosted mode only

	name         string
	appID        string
	appSecret    string
	domain       string
	allowlist    FeishuAllowlist
	defaultAgent string
	agentAllow   AgentAllowlist

	handler IncomingMessageHandler

	apiClient *lark.Client
	wsClient  *ws.Client

	startFn              func(ctx context.Context) error
	stopFn               func() error
	sendMessageFn        func(ctx context.Context, receiveIDType, receiveID, text string) error
	uploadImageFn        func(ctx context.Context, imagePath string) (string, error)
	sendImageFn          func(ctx context.Context, receiveIDType, receiveID, imageKey string) error
	sendApprovalCardFn   func(ctx context.Context, receiveIDType, receiveID string, card ApprovalCard) (string, error)
	updateApprovalCardFn func(ctx context.Context, messageID string, card ApprovalCard) error
	approvalHandler      func(context.Context, ApprovalCallback) error
	// downloadResourceFn overrides inbound image/file download in tests.
	// The default implementation uses the bot's tenant token.
	downloadResourceFn func(ctx context.Context, messageID, resourceType, key, suggestedName string) (localPath, mimeType string, err error)
	// attachmentDir is where inbound files are written. Empty uses
	// ~/.fractalbot/attachments/feishu, then the temp directory.
	attachmentDir string

	runningMu sync.RWMutex
	running   bool

	ctx    context.Context
	cancel context.CancelFunc

	telemetryMu  sync.RWMutex
	lastActivity time.Time
	lastError    time.Time

	seenMu      sync.Mutex
	seenMsg     map[string]time.Time
	seenContent map[string]time.Time

	dedupeFile string
}

func NewFeishuBot(appID, appSecret, domain string, allowedUsers []string, defaultAgent string, allowedAgents []string) (*FeishuBot, error) {
	return newFeishuBot("feishu", appID, appSecret, domain, allowedUsers, defaultAgent, allowedAgents)
}

// NewNamedFeishuBot creates an additional Feishu bot instance. The local name
// is used only by the channel manager; AppID remains the platform receiver
// identity and is never replaced by the local instance name.
func NewNamedFeishuBot(instanceName, appID, appSecret, domain string, allowedUsers []string, defaultAgent string, allowedAgents []string) (*FeishuBot, error) {
	instanceName = strings.TrimSpace(instanceName)
	if instanceName == "" {
		return nil, errors.New("feishu instance name is required")
	}
	return newFeishuBot("feishu/"+instanceName, appID, appSecret, domain, allowedUsers, defaultAgent, allowedAgents)
}

func newFeishuBot(name, appID, appSecret, domain string, allowedUsers []string, defaultAgent string, allowedAgents []string) (*FeishuBot, error) {
	trimmedID := strings.TrimSpace(appID)
	trimmedSecret := strings.TrimSpace(appSecret)
	if trimmedID == "" || trimmedSecret == "" {
		return nil, errors.New("feishu appId/appSecret are required")
	}

	resolvedDomain := strings.ToLower(strings.TrimSpace(domain))
	if resolvedDomain == "" {
		resolvedDomain = feishuDomainFeishu
	}
	if resolvedDomain != feishuDomainFeishu && resolvedDomain != feishuDomainLark {
		return nil, fmt.Errorf("invalid feishu domain: %q", domain)
	}

	return &FeishuBot{
		name:         name,
		appID:        trimmedID,
		appSecret:    trimmedSecret,
		domain:       resolvedDomain,
		allowlist:    NewFeishuAllowlist(allowedUsers),
		defaultAgent: strings.TrimSpace(defaultAgent),
		agentAllow:   NewAgentAllowlist(allowedAgents),
		ctx:          context.Background(),
		seenMsg:      make(map[string]time.Time),
		seenContent:  make(map[string]time.Time),
	}, nil
}

func (b *FeishuBot) Name() string {
	return b.name
}

func (b *FeishuBot) SetHandler(handler IncomingMessageHandler) {
	b.handler = handler
}

// SetApprovalCallbackHandler receives card decisions after Feishu has
// authenticated the long-connection callback.
func (b *FeishuBot) SetApprovalCallbackHandler(handler func(context.Context, ApprovalCallback) error) {
	b.approvalHandler = handler
}

// ConfigureDedupe sets an optional durable file that backs inbound message-ID
// deduplication. When set, seen message IDs are loaded on Start and persisted
// after each new one, so long-delayed redeliveries (minutes to hours later)
// and restarts cannot cause a message to be processed more than once.
func (b *FeishuBot) ConfigureDedupe(file string) {
	if file != "" {
		b.dedupeFile = strings.TrimSpace(file)
	}
}

func (b *FeishuBot) IsRunning() bool {
	b.runningMu.RLock()
	defer b.runningMu.RUnlock()
	return b.running
}

// LastActivity reports the last time the bot saw a message or successfully sent one.
func (b *FeishuBot) LastActivity() time.Time {
	b.telemetryMu.RLock()
	defer b.telemetryMu.RUnlock()
	return b.lastActivity
}

// LastError reports the last time the bot encountered a channel error.
func (b *FeishuBot) LastError() time.Time {
	b.telemetryMu.RLock()
	defer b.telemetryMu.RUnlock()
	return b.lastError
}

func (b *FeishuBot) markActivity() {
	b.telemetryMu.Lock()
	b.lastActivity = time.Now().UTC()
	b.telemetryMu.Unlock()
}

func (b *FeishuBot) markError() {
	b.telemetryMu.Lock()
	b.lastError = time.Now().UTC()
	b.telemetryMu.Unlock()
}

func (b *FeishuBot) setRunning(running bool) {
	b.runningMu.Lock()
	b.running = running
	b.runningMu.Unlock()
}

func (b *FeishuBot) Start(ctx context.Context) error {
	b.ctx, b.cancel = context.WithCancel(ctx)

	if err := b.loadSeenMessages(); err != nil {
		log.Printf("feishu: failed to load dedupe state: %v", err)
	}

	if b.startFn == nil {
		b.initClients()
	}

	if b.startFn == nil {
		return errors.New("feishu start function not configured")
	}

	if err := b.startFn(b.ctx); err != nil {
		return err
	}

	b.setRunning(true)
	return nil
}

func (b *FeishuBot) Stop(ctx context.Context) error {
	_ = ctx
	if b.cancel != nil {
		b.cancel()
	}
	if b.stopFn != nil {
		if err := b.stopFn(); err != nil {
			return err
		}
	}
	b.setRunning(false)
	return nil
}

func (b *FeishuBot) Send(ctx context.Context, msg OutboundMessage) (*SendResult, error) {
	if b.sendMessageFn == nil {
		return nil, errors.New("feishu sender not configured")
	}
	if len(msg.Images) > 0 && (b.uploadImageFn == nil || b.sendImageFn == nil) {
		return nil, errors.New("feishu image sender not configured")
	}
	if strings.TrimSpace(msg.To) == "" {
		return nil, errors.New("feishu receive_id is required")
	}
	receiveIDType := "open_id"
	if strings.HasPrefix(msg.To, "oc_") {
		receiveIDType = "chat_id"
	}

	// Preflight every image before any chat-side send: an upload failure must
	// leave zero delivered messages so a retry cannot duplicate the caption or
	// earlier attachments (QA P1).
	imageKeys := make([]string, 0, len(msg.Images))
	for _, imagePath := range msg.Images {
		imageKey, err := b.uploadImageFn(ctx, imagePath)
		if err != nil {
			b.markError()
			return nil, err
		}
		imageKeys = append(imageKeys, imageKey)
	}

	if text := strings.TrimSpace(msg.Text); text != "" {
		if err := b.sendMessageFn(ctx, receiveIDType, msg.To, text); err != nil {
			b.markError()
			return nil, err
		}
	}
	for _, imageKey := range imageKeys {
		if err := b.sendImageFn(ctx, receiveIDType, msg.To, imageKey); err != nil {
			b.markError()
			return nil, err
		}
	}
	b.markActivity()
	return &SendResult{ChannelID: msg.To}, nil
}

// IsAllowed reports whether senderID is on the allowlist.
func (b *FeishuBot) IsAllowed(senderID string) bool {
	return b.allowlist.Allowed(senderID, senderID)
}

func (b *FeishuBot) initClients() {
	if b.sendMessageFn != nil && b.startFn != nil {
		return
	}

	domainURL := resolveFeishuDomain(b.domain)
	b.apiClient = lark.NewClient(b.appID, b.appSecret, lark.WithOpenBaseUrl(domainURL))

	dispatcher := dispatcher.NewEventDispatcher("", "")
	dispatcher.OnP2MessageReceiveV1(func(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
		return b.handleMessageEvent(ctx, event)
	})
	// Read receipts arrive on the same connection; without a handler the SDK logs each one as an error.
	dispatcher.OnP2MessageReadV1(func(context.Context, *larkim.P2MessageReadV1) error {
		return nil
	})
	dispatcher.OnP2CardActionTrigger(b.handleApprovalAction)

	b.wsClient = ws.NewClient(
		b.appID,
		b.appSecret,
		ws.WithDomain(domainURL),
		ws.WithEventHandler(dispatcher),
	)

	b.sendMessageFn = b.sendText
	b.uploadImageFn = b.uploadImage
	b.sendImageFn = b.sendImage
	b.sendApprovalCardFn = b.sendApprovalCard
	b.updateApprovalCardFn = b.updateApprovalCard
	b.startFn = b.startLongConnection
}

// SendApprovalCard sends a Feishu interactive card and returns its open
// message ID so a later callback can update the displayed state.
func (b *FeishuBot) SendApprovalCard(ctx context.Context, chatID string, card ApprovalCard) (string, error) {
	if b.sendApprovalCardFn == nil {
		return "", errors.New("feishu approval card sender not configured")
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return "", errors.New("feishu receive_id is required")
	}
	receiveIDType := "open_id"
	if strings.HasPrefix(chatID, "oc_") {
		receiveIDType = "chat_id"
	}
	messageID, err := b.sendApprovalCardFn(ctx, receiveIDType, chatID, card)
	if err != nil {
		b.markError()
		return "", err
	}
	b.markActivity()
	return messageID, nil
}

// UpdateApprovalCard renders a terminal decision in the existing Feishu card.
func (b *FeishuBot) UpdateApprovalCard(ctx context.Context, _ string, messageID string, card ApprovalCard) error {
	if strings.TrimSpace(messageID) == "" {
		return errors.New("feishu approval message_id is required")
	}
	if b.updateApprovalCardFn == nil {
		return errors.New("feishu approval card updater not configured")
	}
	if err := b.updateApprovalCardFn(ctx, strings.TrimSpace(messageID), card); err != nil {
		b.markError()
		return err
	}
	b.markActivity()
	return nil
}

func (b *FeishuBot) sendApprovalCard(ctx context.Context, receiveIDType, receiveID string, card ApprovalCard) (string, error) {
	if b.apiClient == nil {
		return "", errors.New("feishu api client not initialized")
	}
	content, err := json.Marshal(BuildFeishuApprovalCard(card))
	if err != nil {
		return "", fmt.Errorf("marshal approval card: %w", err)
	}
	resp, err := b.apiClient.Im.V1.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(receiveIDType).
		Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(receiveID).MsgType("interactive").Content(string(content)).Build()).
		Build())
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("feishu approval card send failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	if resp.Data == nil || resp.Data.MessageId == nil || strings.TrimSpace(*resp.Data.MessageId) == "" {
		return "", errors.New("feishu approval card response has no message_id")
	}
	return *resp.Data.MessageId, nil
}

func (b *FeishuBot) updateApprovalCard(ctx context.Context, messageID string, card ApprovalCard) error {
	if b.apiClient == nil {
		return errors.New("feishu api client not initialized")
	}
	content, err := json.Marshal(BuildFeishuApprovalCard(card))
	if err != nil {
		return fmt.Errorf("marshal approval card update: %w", err)
	}
	resp, err := b.apiClient.Im.V1.Message.Patch(ctx, larkim.NewPatchMessageReqBuilder().
		MessageId(messageID).
		Body(larkim.NewPatchMessageReqBodyBuilder().Content(string(content)).Build()).
		Build())
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu approval card update failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func (b *FeishuBot) handleApprovalAction(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	if event == nil || event.Event == nil || event.Event.Action == nil {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: "Invalid approval action"}}, nil
	}
	actor, userID, chatID, messageID := "", "", "", ""
	if event.Event.Operator != nil {
		actor = event.Event.Operator.OpenID
		if event.Event.Operator.UserID != nil {
			userID = *event.Event.Operator.UserID
		}
	}
	if event.Event.Context != nil {
		chatID = event.Event.Context.OpenChatID
		messageID = event.Event.Context.OpenMessageID
	}
	if b.gate != nil {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: approveInApp}}, nil
	}
	if !b.allowlist.Allowed(actor, userID) {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: "Not authorized to approve"}}, nil
	}
	cb, err := ParseFeishuApprovalCallback(event.Event.Action.Value, actor, chatID, messageID)
	if err != nil {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: "Invalid approval action"}}, nil
	}
	cb.Channel = "feishu"
	cb.ReceiverID = b.appID
	if b.approvalHandler == nil {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: "Approval service unavailable"}}, nil
	}
	if err := b.approvalHandler(ctx, cb); err != nil {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: "Approval could not be recorded"}}, nil
	}
	return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "success", Content: "Approval recorded"}}, nil
}

func (b *FeishuBot) startLongConnection(ctx context.Context) error {
	if b.wsClient == nil {
		return errors.New("feishu websocket client not initialized")
	}

	go func() {
		if err := b.wsClient.Start(ctx); err != nil {
			log.Printf("feishu websocket error: %v", err)
		}
	}()
	return nil
}

func (b *FeishuBot) sendText(ctx context.Context, receiveIDType, receiveID, text string) error {
	if b.apiClient == nil {
		b.markError()
		return errors.New("feishu api client not initialized")
	}
	if strings.TrimSpace(receiveID) == "" {
		b.markError()
		return errors.New("feishu receive_id is required")
	}

	payload, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		b.markError()
		return fmt.Errorf("failed to marshal feishu content: %w", err)
	}

	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(receiveIDType).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(receiveID).
			MsgType("text").
			Content(string(payload)).
			Build()).
		Build()

	resp, err := b.apiClient.Im.V1.Message.Create(ctx, req)
	if err != nil {
		b.markError()
		if isFeishuTokenError(err) {
			log.Printf("feishu: token error, refreshing API client: %v", err)
			b.refreshAPIClient()
		}
		return err
	}
	if !resp.Success() {
		b.markError()
		sendErr := fmt.Errorf("feishu send failed: code=%d msg=%s", resp.Code, resp.Msg)
		if isFeishuTokenError(sendErr) {
			log.Printf("feishu: token error in response, refreshing API client: %v", sendErr)
			b.refreshAPIClient()
		}
		return sendErr
	}
	b.markActivity()
	return nil
}

// uploadImage uploads a local image via im/v1/images and returns its image_key.
// It validates the file exists and fits within the API's 10MB limit before
// reading it, so bad paths fail fast instead of hanging the send.
func (b *FeishuBot) uploadImage(ctx context.Context, imagePath string) (string, error) {
	if b.apiClient == nil {
		return "", errors.New("feishu api client not initialized")
	}
	info, err := os.Stat(imagePath)
	if err != nil {
		return "", fmt.Errorf("feishu image %s: %w", imagePath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("feishu image %s: path is a directory, not a file", imagePath)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("feishu image %s: file is empty", imagePath)
	}
	if info.Size() > feishuImageMaxBytes {
		return "", fmt.Errorf("feishu image %s: size %d exceeds 10MB upload limit", imagePath, info.Size())
	}

	body, err := larkim.NewCreateImagePathReqBodyBuilder().
		ImageType(larkim.ImageTypeMessage).
		ImagePath(imagePath).
		Build()
	if err != nil {
		return "", fmt.Errorf("feishu build image upload request: %w", err)
	}
	req := larkim.NewCreateImageReqBuilder().Body(body).Build()

	resp, err := b.apiClient.Im.V1.Image.Create(ctx, req)
	if err != nil {
		if isFeishuTokenError(err) {
			log.Printf("feishu: token error, refreshing API client: %v", err)
			b.refreshAPIClient()
		}
		return "", fmt.Errorf("feishu image upload %s: %w", imagePath, err)
	}
	if !resp.Success() {
		sendErr := fmt.Errorf("feishu image upload failed: code=%d msg=%s", resp.Code, resp.Msg)
		if isFeishuTokenError(sendErr) {
			log.Printf("feishu: token error in response, refreshing API client: %v", sendErr)
			b.refreshAPIClient()
		}
		return "", sendErr
	}
	if resp.Data == nil || resp.Data.ImageKey == nil || *resp.Data.ImageKey == "" {
		return "", fmt.Errorf("feishu image upload %s: empty image_key in response", imagePath)
	}
	return *resp.Data.ImageKey, nil
}

func (b *FeishuBot) sendImage(ctx context.Context, receiveIDType, receiveID, imageKey string) error {
	if b.apiClient == nil {
		return errors.New("feishu api client not initialized")
	}
	if strings.TrimSpace(receiveID) == "" {
		return errors.New("feishu receive_id is required")
	}

	payload, err := json.Marshal(map[string]string{"image_key": imageKey})
	if err != nil {
		return fmt.Errorf("failed to marshal feishu image content: %w", err)
	}

	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(receiveIDType).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(receiveID).
			MsgType("image").
			Content(string(payload)).
			Build()).
		Build()

	resp, err := b.apiClient.Im.V1.Message.Create(ctx, req)
	if err != nil {
		if isFeishuTokenError(err) {
			log.Printf("feishu: token error, refreshing API client: %v", err)
			b.refreshAPIClient()
		}
		return err
	}
	if !resp.Success() {
		sendErr := fmt.Errorf("feishu send image failed: code=%d msg=%s", resp.Code, resp.Msg)
		if isFeishuTokenError(sendErr) {
			log.Printf("feishu: token error in response, refreshing API client: %v", sendErr)
			b.refreshAPIClient()
		}
		return sendErr
	}
	return nil
}

func (b *FeishuBot) handleMessageEvent(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
	msg, err := parseFeishuInbound(event)
	if err != nil {
		b.markError()
		log.Printf("feishu parse error: %v", err)
		return nil
	}
	if msg == nil {
		return nil
	}
	// Drop app-sent messages explicitly. Without this, anything the bot (or
	// another app in the chat) sends can re-enter as agent input whenever the
	// sender happens to pass the allowlist, producing echo/self-reply loops.
	if msg.senderType == "app" {
		return nil
	}
	if b.isDuplicate(msg.messageID) {
		return nil
	}
	// Same caption with different images is a new message. Message-ID dedup
	// already covers redelivery, so content dedup stays text-only.
	if len(msg.resources) == 0 && b.isContentDuplicate(msg.openID, msg.text) {
		return nil
	}
	if !acceptsChat(msg) {
		return nil
	}
	if b.gate != nil {
		decision := b.gate(ctx, GateRequest{Channel: b.Name(), Account: msg.openID, Private: msg.chatType != "group", Text: msg.text})
		if !decision.Allowed {
			if decision.Reply != "" {
				_ = b.reply(ctx, msg, decision.Reply)
			}
			return nil
		}
	}
	if b.gate == nil && msg.chatType == "group" && !b.allowlist.Allowed(msg.openID, msg.userID) {
		return nil // never answer strangers in a shared group
	}
	b.markActivity()

	if handled, cmdErr := b.handleCommand(ctx, msg); handled {
		if cmdErr != nil {
			_ = b.reply(ctx, msg, fmt.Sprintf("❌ %v", cmdErr))
		}
		return nil
	}

	if b.gate == nil && !b.allowlist.Allowed(msg.openID, msg.userID) {
		_ = b.reply(ctx, msg, fmt.Sprintf("❌ Unauthorized. open_id: %s, user_id: %s. Ask an admin to add your IDs to channels.feishu.allowedUsers.\nTip: use /whoami to get your IDs.", msg.openID, msg.userID))
		return nil
	}
	// Download only after the allowlist check so a stranger cannot fill the disk.
	b.attachInboundResources(ctx, msg)

	if !(strings.TrimSpace(msg.text) == "" && len(msg.attachments) > 0) && isIncompleteFeishuAgentCommand(msg.text) {
		command := agentCommandName(msg.text)
		usage := agentCommandUsage(command)
		if command != "/admin" {
			if command == "" {
				command = "/agent"
			}
			usage = fmt.Sprintf("usage: %s <name> <task>", command)
		}
		_ = b.reply(ctx, msg, fmt.Sprintf("❌ %s\nTip: use /agents to see allowed agents.", usage))
		return nil
	}

	selection, err := ParseAgentSelection(msg.text)
	if err != nil {
		reply := fmt.Sprintf("❌ %v", err)
		if isAgentNotAllowedError(err) {
			reply = agentNotAllowedMessage(err, b.defaultAgent, b.agentAllow)
		} else if isAgentAllowlistError(err) {
			reply = fmt.Sprintf("%s\nTip: use /agents to see allowed agents.", reply)
		}
		_ = b.reply(ctx, msg, reply)
		return nil
	}
	if strings.TrimSpace(selection.Task) == "" && len(msg.attachments) == 0 {
		return nil
	}

	enforceSelection := selection.Specified || b.defaultAgent != "" || b.agentAllow.configured
	if enforceSelection {
		selection, err = ResolveAgentSelection(selection, b.defaultAgent, b.agentAllow)
		if err != nil {
			reply := fmt.Sprintf("❌ %v", err)
			if !selection.Specified && (isDefaultAgentMissingError(err) || isInvalidAgentNameError(err)) {
				reply = "❌ Default agent is missing or invalid.\nSet the channel default or use /agent <name> <task> (or /to <name> <task>).\nTip: use /agents to see allowed agents."
			} else if isAgentNotAllowedError(err) {
				reply = agentNotAllowedMessage(err, b.defaultAgent, b.agentAllow)
			} else if isAgentAllowlistError(err) {
				reply = fmt.Sprintf("%s\nTip: use /agents to see allowed agents.", reply)
			}
			_ = b.reply(ctx, msg, reply)
			return nil
		}
	}

	if b.handler != nil {
		msg.agentSpecified = selection.Specified
		replyText, err := b.handler.HandleIncoming(ctx, b.toProtocolMessage(msg, selection.Task, selection.Agent))
		if err != nil {
			b.markError()
			log.Printf("feishu handler error: %v", err)
			replyText = "❌ Something went wrong. Please try again."
		}
		if strings.TrimSpace(replyText) != "" {
			_ = b.reply(ctx, msg, replyText)
		}
		return nil
	}

	_ = b.reply(ctx, msg, fmt.Sprintf("echo: %s", selection.Task))
	return nil
}

func (b *FeishuBot) handleCommand(ctx context.Context, msg *feishuInboundMessage) (bool, error) {
	text := strings.TrimSpace(msg.text)
	if text == "" || !strings.HasPrefix(text, "/") {
		return false, nil
	}

	parts := strings.Fields(text)
	if len(parts) == 0 {
		return true, nil
	}

	command := parts[0]
	if idx := strings.IndexByte(command, '@'); idx != -1 {
		command = command[:idx]
	}
	if command == "/agent" || command == "/to" || command == "/admin" {
		return false, nil
	}

	switch command {
	case "/help", "/start":
		return true, b.reply(ctx, msg, b.helpText())
	case "/status":
		return true, b.reply(ctx, msg, b.statusText())
	case "/agents":
		names := b.agentAllow.Names()
		defaultName := strings.TrimSpace(b.defaultAgent)
		if len(names) > 0 && defaultName != "" {
			names = filterOutAgentName(names, defaultName)
		}
		if len(names) == 0 && defaultName == "" {
			return true, b.reply(ctx, msg, noAgentsConfiguredMessage)
		}
		var sb strings.Builder
		sb.WriteString("Allowed agents:\n")
		if defaultName != "" {
			sb.WriteString(fmt.Sprintf("Default agent: %s\n", defaultName))
		}
		for _, name := range names {
			sb.WriteString(fmt.Sprintf("  - %s\n", name))
		}
		return true, b.reply(ctx, msg, strings.TrimSpace(sb.String()))
	case "/whoami":
		reply := fmt.Sprintf("open_id: %s\nuser_id: %s\nchat_id: %s", msg.openID, msg.userID, msg.chatID)
		return true, b.reply(ctx, msg, reply)
	default:
		return true, fmt.Errorf("unknown command: %s", command)
	}
}

func (b *FeishuBot) helpText() string {
	lines := []string{
		"FractalBot Feishu Help",
		"",
		"Commands:",
		"  /help - show this help",
		"  /status - bot status",
		"  /agents - list allowed agents",
		"  /whoami - show your Feishu IDs",
		"",
		"Agent routing:",
		"  /agent <name> <task...>",
		"  /to <name> <task...> (alias of /agent)",
		"  /admin <text...> - route to admin agent",
		"  /agents - see available agents",
		"  Note: if an allowlist is configured, only allowlisted agents can be used.",
	}
	return strings.Join(lines, "\n")
}

func (b *FeishuBot) statusText() string {
	lastActivity := "never"
	if ts := b.LastActivity(); !ts.IsZero() {
		lastActivity = ts.UTC().Format(time.RFC3339)
	}
	lastError := "none"
	if ts := b.LastError(); !ts.IsZero() {
		lastError = ts.UTC().Format(time.RFC3339)
	}
	defaultAgent := strings.TrimSpace(b.defaultAgent)
	if defaultAgent == "" {
		defaultAgent = "(none)"
	}
	allowlistConfigured := b.agentAllow.configured
	return strings.Join([]string{
		"Bot Status",
		"bot: feishu",
		fmt.Sprintf("running: %t", b.IsRunning()),
		fmt.Sprintf("last_activity: %s", lastActivity),
		fmt.Sprintf("last_error: %s", lastError),
		fmt.Sprintf("default_agent: %s", defaultAgent),
		fmt.Sprintf("allowed_agents_configured: %t", allowlistConfigured),
	}, "\n")
}

func (b *FeishuBot) reply(ctx context.Context, msg *feishuInboundMessage, text string) error {
	if b.sendMessageFn == nil {
		return errors.New("feishu sender not configured")
	}
	if err := b.sendMessageFn(ctx, msg.replyIDType, msg.replyID, TruncateFeishuReply(text)); err != nil {
		b.markError()
		return err
	}
	b.markActivity()
	return nil
}

func (b *FeishuBot) toProtocolMessage(msg *feishuInboundMessage, text, agent string) *protocol.Message {
	timestamp := strings.TrimSpace(msg.timestamp)
	if timestamp == "" {
		timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	data := map[string]interface{}{
		"channel":         "feishu",
		"text":            text,
		"raw_text":        msg.text,
		"agent":           agent,
		"agent_specified": msg.agentSpecified,
		"receiver_id":     b.appID,
		"chat_id":         msg.chatID,
		"open_id":         msg.openID,
		"user_id":         msg.userID,
		"message":         msg.messageID,
		"message_id":      msg.messageID,
		"thread_id":       msg.threadID,
		"chatType":        msg.chatType,
		"timestamp":       timestamp,
	}
	if len(msg.attachments) > 0 {
		data["attachments"] = msg.attachments
	}
	return &protocol.Message{
		Kind:        protocol.MessageKindChannel,
		Action:      protocol.ActionCreate,
		Data:        data,
		Attachments: msg.attachments,
	}
}

type feishuInboundMessage struct {
	text           string
	openID         string
	userID         string
	agentSpecified bool
	senderType     string
	chatID         string
	chatType       string
	mentioned      bool
	messageID      string
	threadID       string
	timestamp      string
	replyIDType    string
	replyID        string
	resources      []feishuInboundResource
	attachments    []protocol.Attachment
}

// feishuInboundResource is an image or file key carried by one Feishu message.
type feishuInboundResource struct {
	resourceType string // "image" or "file"
	key          string
	filename     string
}

// acceptsChat admits direct messages, and group messages only when they @-mention
// someone: Feishu delivers a group message to the bot when the bot is mentioned.
func acceptsChat(msg *feishuInboundMessage) bool {
	return msg.chatType == "p2p" || (msg.chatType == "group" && msg.mentioned)
}

type feishuTextContent struct {
	Text string `json:"text"`
}

type feishuPostBody struct {
	Title   string             `json:"title"`
	Content [][]feishuPostElem `json:"content"`
}

type feishuPostElem struct {
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Href     string `json:"href"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	ImageKey string `json:"image_key"`
}

func parseFeishuInbound(event *larkim.P2MessageReceiveV1) (*feishuInboundMessage, error) {
	if event == nil || event.Event == nil || event.Event.Message == nil || event.Event.Sender == nil || event.Event.Sender.SenderId == nil {
		return nil, nil
	}
	msg := event.Event.Message
	if msg.MessageType == nil || msg.Content == nil {
		return nil, nil
	}

	text, resources, err := parseFeishuContent(strings.TrimSpace(*msg.MessageType), *msg.Content, msg.Mentions)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" && len(resources) == 0 {
		return nil, nil
	}

	openID := derefString(event.Event.Sender.SenderId.OpenId)
	userID := derefString(event.Event.Sender.SenderId.UserId)
	senderType := derefString(event.Event.Sender.SenderType)
	chatID := derefString(msg.ChatId)
	chatType := derefString(msg.ChatType)
	messageID := derefString(msg.MessageId)
	threadID := derefString(msg.ThreadId)
	timestamp := derefString(msg.CreateTime)

	replyIDType := "chat_id"
	replyID := chatID
	if replyID == "" {
		replyIDType = "open_id"
		replyID = openID
	}

	return &feishuInboundMessage{
		mentioned:   len(msg.Mentions) > 0,
		text:        text,
		resources:   resources,
		openID:      openID,
		userID:      userID,
		senderType:  senderType,
		chatID:      chatID,
		chatType:    chatType,
		messageID:   messageID,
		threadID:    threadID,
		timestamp:   timestamp,
		replyIDType: replyIDType,
		replyID:     replyID,
	}, nil
}

func parseFeishuContent(messageType, content string, mentions []*larkim.MentionEvent) (string, []feishuInboundResource, error) {
	switch messageType {
	case "text":
		var body feishuTextContent
		if err := json.Unmarshal([]byte(content), &body); err != nil {
			return "", nil, err
		}
		return strings.TrimSpace(stripFeishuMentions(body.Text, mentions)), nil, nil
	case "image":
		var body struct {
			ImageKey string `json:"image_key"`
		}
		if err := json.Unmarshal([]byte(content), &body); err != nil {
			return "", nil, err
		}
		key := strings.TrimSpace(body.ImageKey)
		if key == "" {
			return "", nil, nil
		}
		return "", []feishuInboundResource{{resourceType: "image", key: key}}, nil
	case "file":
		var body struct {
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		}
		if err := json.Unmarshal([]byte(content), &body); err != nil {
			return "", nil, err
		}
		key := strings.TrimSpace(body.FileKey)
		if key == "" {
			return "", nil, nil
		}
		return "", []feishuInboundResource{{
			resourceType: "file",
			key:          key,
			filename:     body.FileName,
		}}, nil
	case "post":
		return parseFeishuPost(content, mentions)
	default:
		return "", nil, nil
	}
}

// parseFeishuPost accepts both the flat rich-text object and the locale
// wrapper Feishu sends ({"zh_cn": {...}, "en_us": {...}}). zh_cn wins when
// it actually contains text or images; otherwise the next locale is used.
func parseFeishuPost(content string, mentions []*larkim.MentionEvent) (string, []feishuInboundResource, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &root); err != nil {
		return "", nil, err
	}
	if _, ok := root["content"]; ok {
		return renderFeishuPostJSON([]byte(content), mentions)
	}
	if _, ok := root["title"]; ok {
		if _, hasZH := root["zh_cn"]; !hasZH {
			if _, hasEN := root["en_us"]; !hasEN {
				return renderFeishuPostJSON([]byte(content), mentions)
			}
		}
	}

	order := make([]string, 0, len(root))
	if _, ok := root["zh_cn"]; ok {
		order = append(order, "zh_cn")
	}
	if _, ok := root["en_us"]; ok {
		order = append(order, "en_us")
	}
	rest := make([]string, 0, len(root))
	for key := range root {
		if key == "zh_cn" || key == "en_us" {
			continue
		}
		rest = append(rest, key)
	}
	sort.Strings(rest)
	order = append(order, rest...)

	var fallbackText string
	var fallbackResources []feishuInboundResource
	fallback := false
	for _, key := range order {
		text, resources, ok := parseFeishuPostBody(root[key], mentions)
		if !ok {
			continue
		}
		if text != "" || len(resources) > 0 {
			return text, resources, nil
		}
		if !fallback {
			fallbackText, fallbackResources, fallback = text, resources, true
		}
	}
	if fallback {
		return fallbackText, fallbackResources, nil
	}
	return "", nil, nil
}

func renderFeishuPostJSON(raw []byte, mentions []*larkim.MentionEvent) (string, []feishuInboundResource, error) {
	text, resources, ok := parseFeishuPostBody(raw, mentions)
	if !ok {
		return "", nil, fmt.Errorf("feishu post content is not a rich-text body")
	}
	return text, resources, nil
}

func parseFeishuPostBody(raw json.RawMessage, mentions []*larkim.MentionEvent) (string, []feishuInboundResource, bool) {
	if len(bytesTrimSpace(raw)) == 0 || string(raw) == "null" {
		return "", nil, false
	}
	var body feishuPostBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", nil, false
	}
	text, resources := renderFeishuPost(body, mentions)
	return text, resources, true
}

func renderFeishuPost(body feishuPostBody, mentions []*larkim.MentionEvent) (string, []feishuInboundResource) {
	mentioned := feishuMentionIDs(mentions)
	var lines []string
	if title := strings.TrimSpace(stripFeishuMentions(body.Title, mentions)); title != "" {
		lines = append(lines, title)
	}
	var resources []feishuInboundResource
	for _, para := range body.Content {
		var b strings.Builder
		for _, el := range para {
			switch el.Tag {
			case "text", "md":
				b.WriteString(stripFeishuMentions(el.Text, mentions))
			case "a":
				piece := el.Text
				if strings.TrimSpace(piece) == "" {
					piece = el.Href
				}
				b.WriteString(stripFeishuMentions(piece, mentions))
			case "at":
				if feishuAtIsMention(el, mentioned) {
					continue
				}
				name := strings.TrimSpace(el.UserName)
				if name == "" {
					name = strings.TrimSpace(el.Text)
				}
				if name == "" {
					continue
				}
				if !strings.HasPrefix(name, "@") {
					b.WriteString("@")
				}
				b.WriteString(name)
			case "img":
				key := strings.TrimSpace(el.ImageKey)
				if key == "" {
					continue
				}
				resources = append(resources, feishuInboundResource{resourceType: "image", key: key})
			}
		}
		if line := strings.TrimSpace(b.String()); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), resources
}

func stripFeishuMentions(text string, mentions []*larkim.MentionEvent) string {
	for _, mention := range mentions {
		if mention != nil && mention.Key != nil && *mention.Key != "" {
			text = strings.ReplaceAll(text, *mention.Key, "")
		}
	}
	return text
}

func feishuMentionIDs(mentions []*larkim.MentionEvent) map[string]struct{} {
	ids := make(map[string]struct{})
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value != "" {
			ids[value] = struct{}{}
		}
	}
	for _, mention := range mentions {
		if mention == nil {
			continue
		}
		add(derefString(mention.Key))
		add(derefString(mention.Name))
		if mention.Id != nil {
			add(derefString(mention.Id.OpenId))
			add(derefString(mention.Id.UserId))
			add(derefString(mention.Id.UnionId))
		}
	}
	return ids
}

func feishuAtIsMention(el feishuPostElem, mentioned map[string]struct{}) bool {
	if len(mentioned) == 0 {
		return false
	}
	for _, candidate := range []string{el.UserID, el.UserName, el.Text} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if _, ok := mentioned[candidate]; ok {
			return true
		}
		if _, ok := mentioned[strings.TrimPrefix(candidate, "@")]; ok {
			return true
		}
	}
	return false
}

func bytesTrimSpace(raw []byte) []byte {
	return []byte(strings.TrimSpace(string(raw)))
}

func (b *FeishuBot) attachInboundResources(ctx context.Context, msg *feishuInboundMessage) {
	if msg == nil || len(msg.resources) == 0 {
		return
	}
	attachments := make([]protocol.Attachment, 0, len(msg.resources))
	for _, res := range msg.resources {
		attachments = append(attachments, b.attachmentForResource(ctx, msg.messageID, res))
	}
	msg.attachments = attachments
}

func (b *FeishuBot) attachmentForResource(ctx context.Context, messageID string, res feishuInboundResource) protocol.Attachment {
	suggested := strings.TrimSpace(res.filename)
	if suggested == "" {
		if res.resourceType == "image" {
			suggested = "image"
		} else {
			suggested = "file"
		}
	}
	att := protocol.Attachment{
		Type:     res.resourceType,
		Filename: sanitizeFeishuFilename(suggested),
		URL:      feishuResourceURL(messageID, res.key, res.resourceType),
		Channel:  "feishu",
	}
	localPath, mimeType, err := b.fetchInboundResource(ctx, messageID, res.resourceType, res.key, suggested)
	if err != nil {
		log.Printf("feishu: download %s resource %s for message %s failed: %v", res.resourceType, res.key, messageID, err)
		return att
	}
	att.LocalPath = localPath
	att.MimeType = mimeType
	if base := filepath.Base(localPath); base != "" && base != "." && base != string(filepath.Separator) {
		att.Filename = base
	}
	return att
}

func (b *FeishuBot) fetchInboundResource(ctx context.Context, messageID, resourceType, key, suggestedName string) (string, string, error) {
	if b.downloadResourceFn != nil {
		return b.downloadResourceFn(ctx, messageID, resourceType, key, suggestedName)
	}
	return b.downloadResource(ctx, messageID, resourceType, key, suggestedName)
}

func feishuResourceURL(messageID, key, resourceType string) string {
	return "feishu://message/" + url.PathEscape(messageID) + "/resource/" + url.PathEscape(key) + "?type=" + url.QueryEscape(resourceType)
}

// downloadResource fetches one message resource with the bot tenant token and
// writes it to an owner-only file. Callers keep the message when this fails.
func (b *FeishuBot) downloadResource(ctx context.Context, messageID, resourceType, key, suggestedName string) (string, string, error) {
	resp, err := b.getMessageResource(ctx, messageID, resourceType, key)
	if err != nil {
		return "", "", err
	}
	data, err := readLimited(resp.File, feishuInboundResourceMaxBytes)
	if err != nil {
		return "", "", err
	}
	name := strings.TrimSpace(suggestedName)
	if name == "" {
		name = strings.TrimSpace(resp.FileName)
	}
	return b.persistInboundResource(resourceType, name, messageID, key, data)
}

func (b *FeishuBot) getMessageResource(ctx context.Context, messageID, resourceType, key string) (*larkim.GetMessageResourceResp, error) {
	call := func() (*larkim.GetMessageResourceResp, error) {
		client := b.apiClient
		if client == nil {
			return nil, errors.New("feishu api client not initialized")
		}
		return client.Im.V1.MessageResource.Get(ctx, larkim.NewGetMessageResourceReqBuilder().
			MessageId(messageID).
			FileKey(key).
			Type(resourceType).
			Build())
	}
	resp, err := call()
	if tokenErr := feishuResourceTokenError(resp, err); tokenErr != nil {
		log.Printf("feishu: token error, refreshing API client: %v", tokenErr)
		b.refreshAPIClient()
		resp, err = call()
	}
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.File == nil || !resp.Success() {
		if resp != nil && !resp.Success() {
			return nil, fmt.Errorf("feishu resource download failed: code=%d msg=%s", resp.Code, resp.Msg)
		}
		return nil, errors.New("feishu resource download returned empty file")
	}
	return resp, nil
}

func feishuResourceTokenError(resp *larkim.GetMessageResourceResp, err error) error {
	if isFeishuTokenError(err) {
		return err
	}
	if resp != nil && !resp.Success() {
		sendErr := fmt.Errorf("feishu resource download failed: code=%d msg=%s", resp.Code, resp.Msg)
		if isFeishuTokenError(sendErr) {
			return sendErr
		}
	}
	return nil
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	if r == nil {
		return nil, errors.New("feishu resource download returned empty file")
	}
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("feishu resource exceeds %d bytes", max)
	}
	return data, nil
}

func (b *FeishuBot) persistInboundResource(resourceType, suggested, messageID, key string, data []byte) (string, string, error) {
	if int64(len(data)) > feishuInboundResourceMaxBytes {
		return "", "", fmt.Errorf("feishu resource exceeds %d bytes", feishuInboundResourceMaxBytes)
	}
	dir, err := b.resolveAttachmentDir()
	if err != nil {
		return "", "", err
	}
	name := feishuAttachmentName(resourceType, suggested, messageID, key, data)
	final, err := pathWithinDir(dir, name)
	if err != nil {
		return "", "", err
	}
	mimeType := http.DetectContentType(data)
	tmp, err := os.CreateTemp(dir, ".feishu-att-*")
	if err != nil {
		return "", "", fmt.Errorf("feishu attachment temp file: %w", err)
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", "", err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", "", err
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	if err := os.Rename(tmpName, final); err != nil {
		return "", "", err
	}
	if err := os.Chmod(final, 0o600); err != nil {
		return "", "", err
	}
	success = true
	return final, mimeType, nil
}

func (b *FeishuBot) resolveAttachmentDir() (string, error) {
	if dir := strings.TrimSpace(b.attachmentDir); dir != "" {
		return ensureOwnerDir(dir)
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		dir := filepath.Join(home, ".fractalbot", "attachments", "feishu")
		if path, err := ensureOwnerDir(dir); err == nil {
			return path, nil
		}
	}
	return ensureOwnerDir(filepath.Join(os.TempDir(), "fractalbot-attachments", "feishu"))
}

func ensureOwnerDir(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("feishu attachment dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("feishu attachment dir mode: %w", err)
	}
	return dir, nil
}

func feishuAttachmentName(resourceType, suggested, messageID, key string, data []byte) string {
	stem, ext := splitSafeFeishuName(suggested)
	if resourceType == "image" && ext == "" {
		ext = imageExt(http.DetectContentType(data))
	}
	sum := sha256.Sum256([]byte(messageID + "\x00" + key))
	return stem + "-" + hex.EncodeToString(sum[:4]) + ext
}

func splitSafeFeishuName(name string) (stem, ext string) {
	safe := sanitizeFeishuFilename(name)
	ext = filepath.Ext(safe)
	stem = strings.TrimSuffix(safe, ext)
	if stem == "" {
		stem = "attachment"
	}
	if !safeExt(ext) {
		ext = ""
	}
	return stem, ext
}

func sanitizeFeishuFilename(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "" || name == string(filepath.Separator) {
		return "attachment"
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	stem = keepFeishuNameChars(stem)
	stem = strings.Trim(stem, "._")
	if !safeExt(ext) {
		ext = ""
	}
	if stem == "" {
		stem = "attachment"
	}
	if len(stem) > 80 {
		stem = stem[:80]
	}
	return stem + ext
}

func keepFeishuNameChars(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func safeExt(ext string) bool {
	if ext == "" || ext == "." || len(ext) > 9 || !strings.HasPrefix(ext, ".") {
		return false
	}
	for _, r := range ext[1:] {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

func imageExt(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "image/tiff":
		return ".tif"
	default:
		return ""
	}
}

func pathWithinDir(dir, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("unsafe feishu attachment name %q", name)
	}
	final := filepath.Join(dir, name)
	rel, err := filepath.Rel(dir, final)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("feishu attachment path escapes %s", dir)
	}
	return final, nil
}

func (b *FeishuBot) isDuplicate(messageID string) bool {
	if messageID == "" {
		return false
	}
	b.seenMu.Lock()
	defer b.seenMu.Unlock()
	if _, ok := b.seenMsg[messageID]; ok {
		return true
	}
	now := time.Now()
	b.seenMsg[messageID] = now
	// Redeliveries of the same message ID can arrive minutes to hours (or
	// days) after the original, so retain seen IDs for a long window and only
	// evict when the map grows too large.
	if len(b.seenMsg) > feishuSeenMsgMax {
		cutoff := now.Add(-feishuSeenMsgRetention)
		for id, t := range b.seenMsg {
			if t.Before(cutoff) {
				delete(b.seenMsg, id)
			}
		}
	}
	if b.dedupeFile != "" {
		_ = b.persistSeenMessages()
	}
	return false
}

func (b *FeishuBot) isContentDuplicate(senderID, text string) bool {
	if senderID == "" || text == "" {
		return false
	}
	key := senderID + "\x00" + text
	b.seenMu.Lock()
	defer b.seenMu.Unlock()
	now := time.Now()
	if t, ok := b.seenContent[key]; ok && now.Sub(t) < 60*time.Second {
		return true
	}
	b.seenContent[key] = now
	if len(b.seenContent) > 1000 {
		cutoff := now.Add(-5 * time.Minute)
		for k, t := range b.seenContent {
			if t.Before(cutoff) {
				delete(b.seenContent, k)
			}
		}
	}
	return false
}

// loadSeenMessages loads persisted seen message IDs into the in-memory map.
// It is called once on Start when a dedupe file is configured.
func (b *FeishuBot) loadSeenMessages() error {
	if b.dedupeFile == "" {
		return nil
	}
	data, err := os.ReadFile(b.dedupeFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("failed to read feishu dedupe file %s: %w", b.dedupeFile, err)
	}
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return fmt.Errorf("failed to parse feishu dedupe file %s: %w", b.dedupeFile, err)
	}
	b.seenMu.Lock()
	defer b.seenMu.Unlock()
	now := time.Now()
	for _, id := range ids {
		if id != "" {
			b.seenMsg[id] = now
		}
	}
	return nil
}

// persistSeenMessages writes the seen message IDs to the dedupe file using an
// atomic write. The caller must hold b.seenMu.
func (b *FeishuBot) persistSeenMessages() error {
	if b.dedupeFile == "" {
		return nil
	}
	ids := make([]string, 0, len(b.seenMsg))
	for id := range b.seenMsg {
		ids = append(ids, id)
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}

	dir := filepath.Dir(b.dedupeFile)
	if dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create feishu dedupe dir: %w", err)
		}
	}
	tmp, err := os.CreateTemp(dir, ".feishu-seen-*")
	if err != nil {
		return fmt.Errorf("failed to create feishu dedupe temp file: %w", err)
	}
	defer func() {
		_ = os.Remove(tmp.Name())
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to write feishu dedupe temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close feishu dedupe temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), b.dedupeFile); err != nil {
		return fmt.Errorf("failed to rename feishu dedupe file: %w", err)
	}
	return nil
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func isIncompleteFeishuAgentCommand(text string) bool {
	return isIncompleteAgentCommand(text)
}

func resolveFeishuDomain(domain string) string {
	switch strings.ToLower(strings.TrimSpace(domain)) {
	case feishuDomainLark:
		return lark.LarkBaseUrl
	default:
		return lark.FeishuBaseUrl
	}
}

type FeishuAllowlist struct {
	configured bool
	allowed    map[string]struct{}
}

func NewFeishuAllowlist(values []string) FeishuAllowlist {
	allowed := make(map[string]struct{})
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		allowed[trimmed] = struct{}{}
	}
	return FeishuAllowlist{configured: len(allowed) > 0, allowed: allowed}
}

func (a FeishuAllowlist) Allowed(openID, userID string) bool {
	if !a.configured {
		return false
	}
	if openID != "" {
		if _, ok := a.allowed[openID]; ok {
			return true
		}
	}
	if userID != "" {
		if _, ok := a.allowed[userID]; ok {
			return true
		}
	}
	return false
}

func isFeishuTokenError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, pattern := range []string{"access token", "99991663", "99991664", "99991671"} {
		if containsLower(msg, pattern) {
			return true
		}
	}
	return false
}

func (b *FeishuBot) refreshAPIClient() {
	domainURL := resolveFeishuDomain(b.domain)
	b.apiClient = lark.NewClient(b.appID, b.appSecret, lark.WithOpenBaseUrl(domainURL))
}

// SetGate implements GateAware.
func (b *FeishuBot) SetGate(gate Gate) { b.gate = gate }
