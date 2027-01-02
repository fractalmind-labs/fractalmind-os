package router

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/agentruntime"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/bus"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/channels"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/protocol"
)

type delivery struct {
	target localruntime.Target
	req    localruntime.Request
}

type fakeAdapter struct {
	name     string
	mu       sync.Mutex
	got      []delivery
	status   localruntime.Status
	presence localruntime.Presence
	activity localruntime.Activity
	started  int
}

type recordingSink struct {
	acks     []string
	progress []string
}

type pendingBridgeAdapter struct {
	mu       sync.Mutex
	got      []delivery
	statuses []localruntime.Status
	started  chan struct{}
	release  chan struct{}
	startOne sync.Once
}

func (f *pendingBridgeAdapter) Name() string { return "deepseekHarness" }
func (f *pendingBridgeAdapter) Capabilities() localruntime.Capabilities {
	return localruntime.Capabilities{CompletionAware: true}
}
func (f *pendingBridgeAdapter) Deliver(_ context.Context, t localruntime.Target, r localruntime.Request) localruntime.Result {
	f.mu.Lock()
	f.got = append(f.got, delivery{t, r})
	position := len(f.got)
	f.mu.Unlock()
	status := localruntime.Delivered
	if position > 1 {
		status = localruntime.Queued
	}
	f.mu.Lock()
	f.statuses = append(f.statuses, status)
	f.mu.Unlock()
	return localruntime.Result{Status: status, EnvelopeID: r.Envelope.ID, CompletionPending: true}
}
func (f *pendingBridgeAdapter) WaitForCompletion(ctx context.Context, _ localruntime.Target, r localruntime.Request) localruntime.Result {
	f.startOne.Do(func() { close(f.started) })
	select {
	case <-f.release:
		if r.Envelope.Text == "ten-minute burry turn" {
			return localruntime.Result{Status: localruntime.Failed, EnvelopeID: r.Envelope.ID, Err: context.DeadlineExceeded}
		}
		return localruntime.Result{Status: localruntime.Completed, EnvelopeID: r.Envelope.ID}
	case <-ctx.Done():
		return localruntime.Result{Status: localruntime.Failed, EnvelopeID: r.Envelope.ID, Err: ctx.Err()}
	}
}
func (f *pendingBridgeAdapter) Presence(context.Context, localruntime.Target) localruntime.Presence {
	return localruntime.Online
}
func (f *pendingBridgeAdapter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}
func (f *pendingBridgeAdapter) statusAt(i int) localruntime.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statuses[i]
}

type gatewaySender struct {
	mu    sync.Mutex
	texts []string
}

func (s *gatewaySender) Send(_ context.Context, _ string, msg channels.OutboundMessage) (*channels.SendResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.texts = append(s.texts, msg.Text)
	return &channels.SendResult{}, nil
}

func (s *gatewaySender) contains(fragment string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, text := range s.texts {
		if strings.Contains(text, fragment) {
			return true
		}
	}
	return false
}

func (s *recordingSink) Ack(text string)      { s.acks = append(s.acks, text) }
func (s *recordingSink) Progress(text string) { s.progress = append(s.progress, text) }

func (f *fakeAdapter) Name() string { return f.name }
func (f *fakeAdapter) Capabilities() localruntime.Capabilities {
	return localruntime.Capabilities{Start: true}
}
func (f *fakeAdapter) Deliver(_ context.Context, t localruntime.Target, r localruntime.Request) localruntime.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, delivery{t, r})
	st := f.status
	if st == "" {
		st = localruntime.Queued
	}
	return localruntime.Result{Status: st, EnvelopeID: r.Envelope.ID}
}
func (f *fakeAdapter) Presence(context.Context, localruntime.Target) localruntime.Presence {
	return f.presence
}
func (f *fakeAdapter) Activity(context.Context, localruntime.Target) localruntime.Activity {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activity == "" {
		return localruntime.ActivityUnknown
	}
	return f.activity
}
func (f *fakeAdapter) Start(context.Context, localruntime.Target) error { f.started++; return nil }
func (f *fakeAdapter) last(t *testing.T) delivery {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.got) == 0 {
		t.Fatal("nothing delivered")
	}
	return f.got[len(f.got)-1]
}

func setup(t *testing.T) (*Router, *fakeAdapter, *fakeAdapter) {
	t.Helper()
	home := t.TempDir()
	for _, d := range []string{"xiaoyi", "burry"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	os.WriteFile(filepath.Join(home, "burry", "radar.md"), []byte("check the radar"), 0o644)
	yaml := `version: 2
dataDir: ` + filepath.Join(home, "data") + `
channels:
  feishu:
    xiaoyi: {appId: cli_x, appSecret: secret:feishu-xiaoyi}
    burry: {appId: cli_b, appSecret: secret:feishu-burry}
  telegram:
    main:
      botToken: secret:telegram-main
      default: xiaoyi
      chats: {"-100": burry}
agents:
  xiaoyi:
    workspace: ` + filepath.Join(home, "xiaoyi") + `
    runtime: codexApp
    session: 01a15669-badd-7c31-b094-660961b49af7
    channels: [feishu.xiaoyi, telegram.main]
  burry:
    workspace: ` + filepath.Join(home, "burry") + `
    runtime: agentManager
    channels: [feishu.burry, telegram.main]
`
	p := configv2.HostPlatform()
	p.GOOS = "darwin"
	cfg, err := configv2.Parse([]byte(yaml), p)
	if err != nil {
		t.Fatal(err)
	}
	codex := &fakeAdapter{name: "codexApp"}
	am := &fakeAdapter{name: "agentManager", status: localruntime.Delivered, presence: localruntime.Offline}
	return New(cfg, map[string]localruntime.Adapter{"codexApp": codex, "agentManager": am}), codex, am
}

func setupPendingBridge(t *testing.T) (*Router, *pendingBridgeAdapter, *fakeAdapter) {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"burry", "xiaoyi", "work-assistant"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	yaml := `version: 2
dataDir: ` + filepath.Join(home, "data") + `
channels:
  telegram:
    main:
      botToken: secret:telegram-main
      default: burry
agents:
  burry:
    workspace: ` + filepath.Join(home, "burry") + `
    runtime: deepseekHarness
    session: session-12345678-1234-1234-1234-123456789abc
    channels: [telegram.main]
  xiaoyi:
    workspace: ` + filepath.Join(home, "xiaoyi") + `
    runtime: codexApp
    session: 01a15669-badd-7c31-b094-660961b49af7
    channels: [telegram.main]
  work-assistant:
    workspace: ` + filepath.Join(home, "work-assistant") + `
    runtime: codexApp
    session: 01a15669-badd-7c31-b094-660961b49af8
    channels: [telegram.main]
runtimes:
  deepseekHarness:
    bridgeSocket: /tmp/fractalbot-test-bridge.sock
`
	p := configv2.HostPlatform()
	p.GOOS = "darwin"
	cfg, err := configv2.Parse([]byte(yaml), p)
	if err != nil {
		t.Fatal(err)
	}
	bridge := &pendingBridgeAdapter{started: make(chan struct{}), release: make(chan struct{})}
	codex := &fakeAdapter{name: "codexApp"}
	return New(cfg, map[string]localruntime.Adapter{"deepseekHarness": bridge, "codexApp": codex}), bridge, codex
}

func msg(data map[string]interface{}) *protocol.Message { return &protocol.Message{Data: data} }

func TestDedicatedAndSharedChannelSelection(t *testing.T) {
	r, codex, am := setup(t)
	var reset []string
	r.SetInboundHook(func(a string) { reset = append(reset, a) })
	ctx := context.Background()

	// A dedicated Feishu bot reaches its agent.
	if reply, err := r.HandleIncoming(ctx, msg(map[string]interface{}{"channel": "feishu", "receiver_id": "cli_b", "chat_id": "oc1", "text": "hi", "message_id": "m1"})); err != nil || reply != "处理中…" {
		t.Fatalf("feishu.burry: %q %v", reply, err)
	}
	if d := am.last(t); d.target.Agent != "burry" || d.target.Session != "main" || !strings.Contains(d.req.Prompt, "- channel_instance: feishu.burry") {
		t.Fatalf("burry delivery: %+v", d.target)
	}
	// Redelivery of the same message is dropped.
	r.HandleIncoming(ctx, msg(map[string]interface{}{"channel": "feishu", "receiver_id": "cli_b", "chat_id": "oc1", "text": "hi", "message_id": "m1"}))
	if len(am.got) != 1 {
		t.Fatalf("duplicate delivered: %d", len(am.got))
	}

	tg := func(chat, text string, extra ...interface{}) map[string]interface{} {
		d := map[string]interface{}{"channel": "telegram", "chat_id": chat, "text": text}
		for i := 0; i+1 < len(extra); i += 2 {
			d[extra[i].(string)] = extra[i+1]
		}
		return d
	}
	// Shared Telegram: default, then pinned chat, then @mention, then /use.
	r.HandleIncoming(ctx, msg(tg("1", "default please")))
	if d := codex.last(t); d.target.Agent != "xiaoyi" || !strings.Contains(d.req.Prompt, "selected_by: default") || !strings.Contains(d.req.Prompt, "--agent xiaoyi") {
		t.Fatalf("default: %s", d.req.Prompt)
	}
	r.HandleIncoming(ctx, msg(tg("-100", "radar?")))
	if d := am.last(t); d.target.Agent != "burry" || !strings.Contains(d.req.Prompt, "selected_by: pinned") {
		t.Fatalf("pinned: %s", d.req.Prompt)
	}
	r.HandleIncoming(ctx, msg(tg("1", "@burry what about BTC")))
	if d := am.last(t); d.req.Envelope.Text != "what about BTC" || !strings.Contains(d.req.Prompt, "selected_by: mention") {
		t.Fatalf("mention: %+v", d.req.Envelope)
	}
	if reply, _ := r.HandleIncoming(ctx, msg(tg("1", "/use burry"))); !strings.Contains(reply, "now goes to burry") {
		t.Fatalf("/use: %q", reply)
	}
	r.HandleIncoming(ctx, msg(tg("1", "after use")))
	if d := am.last(t); d.req.Envelope.Text != "after use" || !strings.Contains(d.req.Prompt, "selected_by: use") {
		t.Fatalf("use: %s", d.req.Prompt)
	}
	if reply, _ := r.HandleIncoming(ctx, msg(tg("1", "/who"))); !strings.Contains(reply, "goes to burry (use)") {
		t.Fatalf("/who: %q", reply)
	}
	if reply, _ := r.HandleIncoming(ctx, msg(tg("1", "/use nobody"))); !strings.Contains(reply, "choose one of: burry, xiaoyi") {
		t.Fatalf("/use unknown: %q", reply)
	}
	// /use survives a restart.
	r2 := New(r.cfg, r.adapters)
	if got := r2.selections.get("telegram.main", "1"); got != "burry" {
		t.Fatalf("persisted selection: %q", got)
	}
	r.HandleIncoming(ctx, msg(tg("1", "/use")))
	r.HandleIncoming(ctx, msg(tg("1", "explicit", "agent", "burry", "agent_specified", true)))
	if d := am.last(t); !strings.Contains(d.req.Prompt, "selected_by: mention") {
		t.Fatalf("explicit /agent: %s", d.req.Prompt)
	}
	if len(reset) == 0 || reset[0] != "burry" {
		t.Fatalf("inbound hook: %v", reset)
	}
	if reply, err := r.HandleIncoming(ctx, msg(map[string]interface{}{"channel": "demail", "text": "agent mail"})); reply != "" || err != nil {
		t.Fatalf("demail must not be routed: %q %v", reply, err)
	}
	if _, err := r.HandleIncoming(ctx, msg(map[string]interface{}{"channel": "slack", "text": "x"})); err == nil {
		t.Fatal("unconfigured channel accepted")
	}
}

func TestScheduleDispatch(t *testing.T) {
	r, codex, am := setup(t)
	ctx := context.Background()
	res := r.DispatchRuntime(ctx, agentruntime.DispatchRequest{Agent: "xiaoyi", Text: "read HEARTBEAT.md", Source: "heartbeat", JobID: "xiaoyi-heartbeat", RunID: "r1", CoalesceKey: "heartbeat:xiaoyi-heartbeat", CronProfiles: []string{"idle"}, ScheduledAt: time.Now()})
	if res.Status != "queued" || res.Runtime != "codexApp" {
		t.Fatalf("result: %+v", res)
	}
	d := codex.last(t)
	if !strings.Contains(d.req.Prompt, "read HEARTBEAT.md") || !strings.Contains(d.req.Prompt, "heartbeat cron reset --job xiaoyi-heartbeat") || d.req.Envelope.CoalesceKey == "" {
		t.Fatalf("prompt: %s", d.req.Prompt)
	}

	res = r.DispatchRuntime(ctx, agentruntime.DispatchRequest{Agent: "burry", PromptFile: filepath.Join(r.cfg.Agents["burry"].Workspace, "radar.md"), JobID: "radar", RunID: "r2", StartIfMissing: true})
	if res.Status != "assigned" || am.started != 1 || !strings.Contains(am.last(t).req.Prompt, "check the radar") {
		t.Fatalf("prompt file / start: %+v started=%d", res, am.started)
	}
	if res := r.DispatchRuntime(ctx, agentruntime.DispatchRequest{Agent: "nobody"}); res.Status != "error" {
		t.Fatalf("unknown agent: %+v", res)
	}
	st := r.Status(ctx)
	if len(st) != 2 || st[0].Name != "burry" || st[0].LastDelivery == nil || st[0].LastDelivery.Source != "schedule:radar" {
		t.Fatalf("status: %+v", st)
	}
}

func TestScheduleDispatchSkipIfBusy(t *testing.T) {
	r, _, am := setup(t)
	ctx := context.Background()

	// Seed a prior real delivery so we verify skipped_busy does not overwrite
	// the agent's last_delivery status.
	am.presence = localruntime.Online
	am.activity = localruntime.ActivityIdle
	res := r.DispatchRuntime(ctx, agentruntime.DispatchRequest{
		Agent: "burry", Text: "first check", JobID: "radar", RunID: "r1", SkipIfBusy: true,
	})
	if res.Status != "assigned" || len(am.got) != 1 {
		t.Fatalf("idle dispatch failed: %+v deliveries=%d", res, len(am.got))
	}
	priorEnvelope := res.EnvelopeID

	// Busy agent skips delivery without calling Deliver or overwriting last_delivery.
	am.activity = localruntime.ActivityBusy
	res = r.DispatchRuntime(ctx, agentruntime.DispatchRequest{
		Agent: "burry", Text: "second check", JobID: "radar", RunID: "r2", SkipIfBusy: true,
	})
	if res.Status != agentruntime.DispatchStatusSkippedBusy || len(am.got) != 1 {
		t.Fatalf("busy dispatch not skipped: %+v deliveries=%d", res, len(am.got))
	}
	st := r.Status(ctx)
	if st[0].LastDelivery == nil || st[0].LastDelivery.EnvelopeID != priorEnvelope {
		t.Fatalf("skipped_busy overwrote last_delivery: %+v", st[0].LastDelivery)
	}

	// Without SkipIfBusy, a busy agent still receives the dispatch.
	res = r.DispatchRuntime(ctx, agentruntime.DispatchRequest{
		Agent: "burry", Text: "force check", JobID: "radar", RunID: "r3", SkipIfBusy: false,
	})
	if res.Status != "assigned" || len(am.got) != 2 {
		t.Fatalf("non-skip dispatch blocked while busy: %+v deliveries=%d", res, len(am.got))
	}

	// Unknown activity does not falsely block scheduled wakeups.
	am.activity = localruntime.ActivityUnknown
	res = r.DispatchRuntime(ctx, agentruntime.DispatchRequest{
		Agent: "burry", Text: "unknown check", JobID: "radar", RunID: "r4", SkipIfBusy: true,
	})
	if res.Status != "assigned" || len(am.got) != 3 {
		t.Fatalf("unknown activity blocked dispatch: %+v deliveries=%d", res, len(am.got))
	}

	// StartIfMissing still starts an offline agent before checking activity.
	am.presence = localruntime.Offline
	am.activity = localruntime.ActivityIdle
	res = r.DispatchRuntime(ctx, agentruntime.DispatchRequest{
		Agent: "burry", Text: "start check", JobID: "radar", RunID: "r5", StartIfMissing: true, SkipIfBusy: true,
	})
	if res.Status != "assigned" || am.started != 1 || len(am.got) != 4 {
		t.Fatalf("startIfMissing+skipIfBusy: %+v started=%d deliveries=%d", res, am.started, len(am.got))
	}
}

func TestRequireIdleNeverEntersARunningOrUnknownTurn(t *testing.T) {
	r, app, am := setup(t)
	ctx := context.Background()
	send := func(agent string) agentruntime.DispatchResult {
		return r.DispatchRuntime(ctx, agentruntime.DispatchRequest{Agent: agent, Text: "the run ended", Source: "ci-wait", JobID: "w", RunID: "ci-w-1", RequireIdle: true})
	}
	for activity, want := range map[localruntime.Activity]string{
		localruntime.ActivityBusy:    agentruntime.DispatchStatusSkippedBusy,
		localruntime.ActivityUnknown: agentruntime.DispatchStatusSkippedUnknown,
	} {
		am.activity = activity
		if res := send("burry"); res.Status != want || len(am.got) != 0 {
			t.Fatalf("%s: %+v, %d deliveries", activity, res, len(am.got))
		}
	}
	am.activity = localruntime.ActivityIdle
	if res := send("burry"); res.Status != "assigned" || len(am.got) != 1 {
		t.Fatalf("idle: %+v", res)
	}
	prompt := am.last(t).req.Prompt
	if !strings.Contains(prompt, "the run ended") || strings.Contains(prompt, "heartbeat") {
		t.Fatalf("prompt: %s", prompt)
	}
	// Neither a queue nor a known state: nothing is sent.
	if res := send("xiaoyi"); app.Capabilities().DurableQueue != (res.Status != agentruntime.DispatchStatusSkippedUnknown) {
		t.Fatalf("queue %v: %+v", app.Capabilities().DurableQueue, res)
	}
}

func TestFailedInboundDeliveryIsReportedToSender(t *testing.T) {
	r, _, am := setup(t)
	am.status = localruntime.Failed
	sink := &recordingSink{}
	reply, err := r.HandleIncomingStream(context.Background(), msg(map[string]interface{}{
		"channel": "feishu", "receiver_id": "cli_b", "chat_id": "oc1", "text": "please handle this", "message_id": "failed-bridge",
	}), sink)
	if err != nil || reply != "" {
		t.Fatalf("stream result: %q %v", reply, err)
	}
	if len(sink.acks) != 1 || len(sink.progress) != 1 || !strings.Contains(sink.progress[0], "not queued") || !strings.Contains(sink.progress[0], "burry") {
		t.Fatalf("sender was not told about terminal delivery failure: %#v", sink)
	}
	if status := r.Status(context.Background()); status[0].LastDelivery == nil || status[0].LastDelivery.Status != string(localruntime.Failed) {
		t.Fatalf("failed delivery was not recorded: %+v", status)
	}
}

func TestBridgeCompletionWatcherDoesNotBlockGatewayOrLaterDeliveries(t *testing.T) {
	r, bridge, codex := setupPendingBridge(t)
	sender := &gatewaySender{}
	gateway := bus.New(r, sender, 8, 8)
	gateway.Start()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(bridge.release) }) }
	defer func() {
		release()
		gateway.Close()
		gateway.Wait()
	}()

	deliver := func(agent, id, text string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		started := time.Now()
		_, err := gateway.HandleIncoming(ctx, msg(map[string]interface{}{
			"channel": "telegram", "chat_id": "group-1", "text": text, "message_id": id,
			"agent": agent, "agent_specified": true,
		}))
		if err != nil {
			t.Fatalf("%s delivery blocked behind the running bridge turn: %v", agent, err)
		}
		if elapsed := time.Since(started); elapsed > 150*time.Millisecond {
			t.Fatalf("%s delivery returned too slowly: %s", agent, elapsed)
		}
	}

	// This represents a ten-minute burry turn. Its completion watcher starts,
	// but the inbound consumer must return after DSH accepted the followup.
	deliver("burry", "burry-long", "ten-minute burry turn")
	select {
	case <-bridge.started:
	case <-time.After(time.Second):
		t.Fatal("background completion watcher did not begin")
	}

	// The serial MessageBus consumer remains free for other agents and a
	// second burry prompt. The latter is accepted as another followup rather
	// than waiting for the first terminal turn.
	deliver("xiaoyi", "xiaoyi-after-burry", "continue xiaoyi")
	deliver("work-assistant", "work-after-burry", "continue work")
	deliver("burry", "burry-followup", "second burry followup")
	if got := bridge.count(); got != 2 {
		t.Fatalf("burry bridge deliveries = %d, want first turn plus queued followup", got)
	}
	if got := bridge.statusAt(1); got != localruntime.Queued {
		t.Fatalf("second burry message status = %s, want queued followup", got)
	}
	if got := len(codex.got); got != 2 {
		t.Fatalf("other agents were delayed or lost: got %d deliveries", got)
	}

	release()
	// The first terminal failure is observed after the gateway has already
	// accepted all four messages, then it notifies the original sender.
	deadline := time.Now().Add(time.Second)
	for !sender.contains("could not deliver your message to burry") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !sender.contains("could not deliver your message to burry") {
		t.Fatal("background terminal failure notice was not sent to the original channel")
	}
}

func TestLifecycleCommands(t *testing.T) {
	r, _, _ := setup(t)
	ctx := context.Background()
	if _, err := r.MonitorAgent(ctx, "xiaoyi", 10); err == nil || !strings.Contains(err.Error(), "runs in codexApp") {
		t.Fatalf("codexApp monitor: %v", err)
	}
	if _, err := r.StartAgent(ctx, "nobody"); err == nil {
		t.Fatal("unknown agent started")
	}
	out, err := r.Doctor(ctx)
	if err != nil || !strings.Contains(out, "burry: agentManager") || !strings.Contains(out, "xiaoyi: codexApp") {
		t.Fatalf("doctor: %q %v", out, err)
	}
	adapters := DefaultAdapters(r.cfg)
	if a, ok := adapters[configv2.RuntimeAntigravity]; !ok || a.Name() != "antigravity" {
		t.Fatalf("DefaultAdapters missing antigravity: %#v", adapters)
	}
	if a, ok := adapters[configv2.RuntimeGeminiApp]; !ok || a.Name() != "geminiApp" {
		t.Fatalf("DefaultAdapters missing geminiApp: %#v", adapters)
	}
}

func TestAttachmentOnlyMessageRoutesToDefaultAgent(t *testing.T) {
	r, codex, am := setup(t)
	ctx := context.Background()
	atts := []protocol.Attachment{{
		Type:      "image",
		Filename:  "shot.png",
		URL:       "feishu://message/m-att/resource/img_1?type=image",
		Channel:   "telegram",
		MimeType:  "image/png",
		LocalPath: "/tmp/shot.png",
	}}

	reply, err := r.HandleIncoming(ctx, &protocol.Message{Data: map[string]interface{}{
		"channel": "telegram", "chat_id": "1", "text": "", "message_id": "att-only-1", "attachments": atts,
	}})
	if err != nil || reply != "处理中…" {
		t.Fatalf("attachment-only: %q %v", reply, err)
	}
	d := codex.last(t)
	if d.target.Agent != "xiaoyi" || !strings.Contains(d.req.Prompt, "selected_by: default") {
		t.Fatalf("default agent: %s\n%s", d.target.Agent, d.req.Prompt)
	}
	if !strings.Contains(d.req.Prompt, "(no text; see attachments below)") || !strings.Contains(d.req.Prompt, "local_path: /tmp/shot.png") {
		t.Fatalf("prompt:\n%s", d.req.Prompt)
	}
	if d.req.Envelope.Text != "" || len(d.req.Envelope.Attachments) != 1 || d.req.Envelope.Attachments[0].LocalPath != "/tmp/shot.png" {
		t.Fatalf("envelope: %+v", d.req.Envelope)
	}
	if strings.Contains(d.req.Prompt, "fractalbot file download") {
		t.Fatalf("local attachment included a download command:\n%s", d.req.Prompt)
	}

	reply, err = r.HandleIncoming(ctx, &protocol.Message{
		Attachments: atts,
		Data:        map[string]interface{}{"channel": "telegram", "chat_id": "1", "message_id": "att-only-2"},
	})
	if err != nil || reply != "处理中…" {
		t.Fatalf("message attachments: %q %v", reply, err)
	}
	if d = codex.last(t); !strings.Contains(d.req.Prompt, "local_path: /tmp/shot.png") || !strings.Contains(d.req.Prompt, "selected_by: default") {
		t.Fatalf("protocol attachments were not routed:\n%s", d.req.Prompt)
	}

	reply, err = r.HandleIncoming(ctx, &protocol.Message{Data: map[string]interface{}{
		"channel": "telegram", "chat_id": "-100", "text": "   ", "message_id": "att-pinned", "attachments": atts,
	}})
	if err != nil || reply != "处理中…" {
		t.Fatalf("pinned attachment: %q %v", reply, err)
	}
	if d = am.last(t); d.target.Agent != "burry" || !strings.Contains(d.req.Prompt, "selected_by: pinned") {
		t.Fatalf("pinned: %s\n%s", d.target.Agent, d.req.Prompt)
	}

	if reply, _ = r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "telegram", "chat_id": "42", "text": "/use burry", "message_id": "use-42",
	})); !strings.Contains(reply, "now goes to burry") {
		t.Fatalf("/use: %q", reply)
	}
	reply, err = r.HandleIncoming(ctx, &protocol.Message{Data: map[string]interface{}{
		"channel": "telegram", "chat_id": "42", "text": "", "message_id": "att-use", "attachments": atts,
	}})
	if err != nil || reply != "处理中…" {
		t.Fatalf("use attachment: %q %v", reply, err)
	}
	if d = am.last(t); d.target.Agent != "burry" || !strings.Contains(d.req.Prompt, "selected_by: use") {
		t.Fatalf("session binding: %s\n%s", d.target.Agent, d.req.Prompt)
	}

	before := len(codex.got) + len(am.got)
	if reply, err = r.HandleIncoming(ctx, msg(map[string]interface{}{
		"channel": "telegram", "chat_id": "1", "text": "", "message_id": "empty-1",
	})); reply != "" || err != nil {
		t.Fatalf("empty text: %q %v", reply, err)
	}
	if len(codex.got)+len(am.got) != before {
		t.Fatal("empty text without attachments was delivered")
	}
	if reply, err = r.HandleIncoming(ctx, &protocol.Message{
		Attachments: atts,
		Data:        map[string]interface{}{"channel": "demail", "text": "agent mail", "message_id": "demail-att", "attachments": atts},
	}); reply != "" || err != nil {
		t.Fatalf("demail: %q %v", reply, err)
	}
	if len(codex.got)+len(am.got) != before {
		t.Fatal("demail attachment was routed")
	}
}
