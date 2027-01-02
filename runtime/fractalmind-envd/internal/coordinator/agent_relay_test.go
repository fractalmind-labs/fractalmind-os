package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agent"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentdirectory"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentrequest"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/boundedrun"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/runtimeadapter"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/wsauth"
)

func objectID(digit string) string { return "0x" + strings.Repeat(digit, 64) }

// ledger stands in for the contract: one link, and requests that move the way
// collaboration.move moves them. Its rules are tested there, not here.
type ledger struct {
	mu       sync.Mutex
	host     string
	link     nodecommand.AgentLink
	revoked  bool
	requests map[string]*nodecommand.AgentRequest
	begun    int
	onBegin  func()
}

func (l *ledger) ReadAgentLinks(context.Context, string) ([]nodecommand.AgentLink, []nodecommand.UnusableLink, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.revoked {
		return nil, []nodecommand.UnusableLink{{ID: l.link.ID, From: l.link.From.ManagedAgentID, Code: nodecommand.CodeRevoked, Reason: "link was revoked"}}, nil
	}
	return []nodecommand.AgentLink{l.link}, nil, nil
}
func (l *ledger) ReadAgentRequest(_ context.Context, id string) (nodecommand.AgentRequest, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r := l.requests[id]; r != nil {
		return *r, nil
	}
	return nodecommand.AgentRequest{}, nodecommand.ErrChainObjectNotFound
}
func (l *ledger) ReadLiveAgentRequest(ctx context.Context, id string) (nodecommand.AgentRequest, nodecommand.AgentLink, error) {
	r, err := l.ReadAgentRequest(ctx, id)
	if err != nil {
		return r, l.link, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.revoked || r.StopRequested:
		return r, l.link, &nodecommand.RejectionError{Code: nodecommand.CodeRevoked}
	case r.State > nodecommand.AgentRequestRunning:
		return r, l.link, &nodecommand.RejectionError{Code: nodecommand.CodeReplay}
	}
	return r, l.link, nil
}
func (l *ledger) Address() string { return l.host }
func (l *ledger) Create(_ context.Context, link nodecommand.AgentLink, by uint8, token, action string, body nodecommand.AgentRequestBody, expires time.Time) (nodecommand.AgentRequest, error) {
	hash, err := body.Hash(action)
	if err != nil {
		return nodecommand.AgentRequest{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	r := nodecommand.AgentRequest{ID: "0x" + token + token, LinkID: link.ID, Token: token, Action: action, FromAgentID: link.From.ManagedAgentID, FromHost: link.From.HostAddress, ToAgentID: link.To.ManagedAgentID, ToHost: link.To.HostAddress, SelectedBy: by, BoundaryHash: link.BoundaryHash, RequestHash: hash, Reserved: uint64(body.MaxCalls), Cursor: 1, ExpiresAtMS: expires.UnixMilli()}
	l.requests[r.ID] = &r
	return r, nil
}
func (l *ledger) Begin(_ context.Context, request nodecommand.AgentRequest, _ nodecommand.AgentLink) (nodecommand.AgentRequest, error) {
	l.mu.Lock()
	r := l.requests[request.ID]
	if r.State != nodecommand.AgentRequestQueued {
		l.mu.Unlock()
		return *r, &nodecommand.RejectionError{Code: nodecommand.CodeReplay}
	}
	r.State, r.AttemptID = nodecommand.AgentRequestRunning, strings.Repeat("d", 64)
	l.begun++
	started, hook := *r, l.onBegin
	l.mu.Unlock()
	if hook != nil {
		hook()
	}
	return started, nil
}
func (l *ledger) Finish(_ context.Context, request nodecommand.AgentRequest, state uint8, spent uint64, hash string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.requests[request.ID]
	r.State, r.Spent, r.ResultHash = state, spent, hash
	return nil
}

type noAuthority struct{ boundedrun.ExecutionAuthority }

type relayWorld struct {
	chain     *ledger
	manager   *Manager
	client    *agentrequest.Client
	url       string
	asker     *edSigner
	workspace string
	tamper    func(*agentrequest.Reply)
	stopped   func()
}

// newRelayWorld runs the real relay, control channel, Host proof, service and
// bounded file reader. Only the chain is a stand-in.
func newRelayWorld(t *testing.T) *relayWorld {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native process continuity unsupported")
	}
	w := &relayWorld{asker: newEdSigner(t), workspace: t.TempDir()}
	answerer := newEdSigner(t)
	if err := os.WriteFile(filepath.Join(w.workspace, "notes.md"), []byte("what the reviewer sees"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter, err := runtimeadapter.BoundedFileAgent(noAuthority{}, map[string]string{"files": w.workspace}, runtimeadapter.ObservationAgentManager("none"))
	if err != nil {
		t.Fatal(err)
	}
	discovery := adapter.(interface{ NativeDiscovery() *agent.Discovery }).NativeDiscovery()
	if discovery.State != "complete" || len(discovery.Instances) != 1 {
		t.Fatalf("native inventory unavailable: %+v", discovery)
	}
	boundary, _ := nodecommand.ExecutionBoundaryHash(paths)
	w.chain = &ledger{host: answerer.Address(), requests: map[string]*nodecommand.AgentRequest{}, link: nodecommand.AgentLink{
		ID: objectID("a"), OrganizationID: objectID("1"), Version: 1, Role: "reviewer", Actions: []string{"status", "file.read"}, BoundaryHash: boundary, WorkspaceHash: discovery.Instances[0].WorkspaceHash, MaxCalls: 3, Remaining: 3, ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(),
		From: nodecommand.AgentParty{ManagedAgentID: objectID("b"), HostAddress: w.asker.Address()},
		To:   nodecommand.AgentParty{ManagedAgentID: objectID("c"), InstanceID: discovery.Instances[0].InstanceID, HostAddress: answerer.Address()},
	}}

	server := NewServer("", 5*time.Second, "")
	w.manager = server.manager
	w.manager.SetAuth(newEdSigner(t), nil)
	w.manager.SetWorkerAuthority(func(_ context.Context, address string, _ []byte) error {
		if address != w.asker.Address() && address != answerer.Address() {
			return errors.New("not admitted")
		}
		return nil
	})
	w.manager.SetHostObservationAuthority(func(context.Context, heartbeat.Signed, []byte) error { return nil })
	scope := agentrequest.Scope{ChainIdentifier: "TestChain", OrganizationID: objectID("1"), BindingID: objectID("2")}
	if err = server.SetAgentRelay(scope, w.chain); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler())
	t.Cleanup(web.Close)
	w.url = web.URL
	w.client = &agentrequest.Client{Endpoint: web.URL, Scope: scope, AgentID: objectID("b"), Signer: w.asker, Chain: w.chain, Ledger: w.chain, HTTP: web.Client(), Now: time.Now}

	runner, ok := runtimeadapter.AsAgentRequestRunner(adapter)
	if !ok {
		t.Fatal("the bounded runtime should answer Agents")
	}
	service := agentrequest.NewService(objectID("1"), w.chain, w.chain, runner)
	conn := authenticatedWorker(t, "ws"+strings.TrimPrefix(web.URL, "http")+"/ws", answerer)
	conn.SetReadDeadline(time.Time{})
	w.stopped = func() { conn.Close() }
	writeWSMsg(t, conn, "register", registerPayload{HostID: answerer.Address(), Hostname: "answerer"})
	deadline := time.Now().Add(2 * time.Second)
	for len(w.manager.ListNodes()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	w.observe(t, answerer, discovery)
	go func() {
		for {
			var message ws.Message
			if conn.ReadJSON(&message) != nil {
				return
			}
			var command ws.CommandPayload
			if message.Type != "command" || json.Unmarshal(message.Payload, &command) != nil {
				continue
			}
			reply := service.Handle(context.Background(), []byte(command.Args))
			if w.tamper != nil {
				w.tamper(&reply)
			}
			_ = conn.WriteJSON(ws.Message{Type: "command_result", Payload: mustRawJSON(map[string]any{"request_id": command.RequestID, "result": map[string]any{"reply": reply}})})
		}
	}()
	return w
}

// observe gives the Coordinator one signed observation of the answering Host.
func (w *relayWorld) observe(t *testing.T, host wsauth.Signer, discovery *agent.Discovery) {
	t.Helper()
	w.manager.mu.Lock()
	node := w.manager.nodes[host.Address()]
	w.manager.mu.Unlock()
	if node == nil {
		t.Fatal("the answering Host is not connected")
	}
	payload := heartbeat.NewPayload(host.Address(), "answerer", nil, time.Now())
	payload.NativeDiscovery = discovery
	signed, err := heartbeat.Sign(host, heartbeat.Scope{ChainIdentifier: "TestChain", OrganizationID: objectID("1"), MembershipID: objectID("3"), MembershipVersion: "1", BindingID: objectID("2"), BindingVersion: "1", HostAddress: host.Address()}, node.conn.sessionNonce, node.conn.observationSequence+1, payload.Timestamp.UnixMilli()+50_000, payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(signed)
	if _, err = w.manager.handleMessage(host.Address(), node.conn, ws.Message{Type: "host_observation", Payload: raw}); err != nil {
		t.Fatal(err)
	}
}

var paths = map[string][]string{"file.read": {"."}}

func read(role, to string) agentrequest.Question {
	return agentrequest.Question{Role: role, To: to, Action: "file.read", Message: "Read the notes.", Task: `{"kind":"inspect_text_files","paths":["notes.md"]}`, Paths: paths, MaxCalls: 1, Timeout: time.Minute}
}

func TestOneAgentReadsThroughAnotherAndCanProveTheAnswer(t *testing.T) {
	w := newRelayWorld(t)
	listing, err := w.client.List(context.Background())
	if err != nil || len(listing.Agents) != 1 || listing.Agents[0].Presence.State != agentdirectory.Online {
		t.Fatalf("%+v %v", listing, err)
	}
	answer, err := w.client.Ask(context.Background(), read("reviewer", ""))
	if err != nil {
		t.Fatal(err)
	}
	if answer.Status != agentrequest.StatusDone || !answer.Recorded || answer.Spent != 1 || !strings.Contains(string(answer.Result), "what the reviewer sees") || answer.Selection.By != "role" {
		t.Fatalf("%+v %s", answer, answer.Result)
	}
	record := w.chain.requests[answer.RequestID]
	if record.State != nodecommand.AgentRequestSucceeded || record.Spent != 1 || record.SelectedBy != nodecommand.AgentSelectedByRole {
		t.Fatalf("%+v", record)
	}
}

func TestAskingTheSameThingAgainRunsNothingTwice(t *testing.T) {
	w := newRelayWorld(t)
	body := nodecommand.AgentRequestBody{Message: "Read the notes.", Task: read("", "").Task, Paths: paths, MaxCalls: 1, Salt: strings.Repeat("e", 32)}
	request, err := w.chain.Create(context.Background(), w.chain.link, nodecommand.AgentSelectedByInstance, strings.Repeat("f", 32), "file.read", body, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	var replies []string
	for range 2 {
		status, raw := w.post(t, w.asker, objectID("b"), agentrequest.KindDeliver, agentrequest.DeliverBody{RequestID: request.ID, Body: body})
		if status != http.StatusOK {
			t.Fatalf("%d %s", status, raw)
		}
		replies = append(replies, raw)
	}
	if replies[0] != replies[1] || w.chain.begun != 1 {
		t.Fatalf("started %d times: %v", w.chain.begun, replies)
	}
	body.Message = "Read something else."
	if status, raw := w.post(t, w.asker, objectID("b"), agentrequest.KindDeliver, agentrequest.DeliverBody{RequestID: request.ID, Body: body}); status != http.StatusForbidden {
		t.Fatalf("another text under the same request: %d %s", status, raw)
	}
}

func (w *relayWorld) post(t *testing.T, signer wsauth.Signer, agentID, kind string, body any) (int, string) {
	t.Helper()
	packet, err := agentrequest.Seal(signer, w.client.Scope, agentID, kind, body, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return w.send(t, kind, packet)
}
func (w *relayWorld) send(t *testing.T, kind string, packet agentrequest.Packet) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(packet)
	response, err := http.Post(w.url+"/host/v1/agents/"+kind, "application/json", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	out := new(strings.Builder)
	var value any
	_ = json.NewDecoder(response.Body).Decode(&value)
	_ = json.NewEncoder(out).Encode(value)
	return response.StatusCode, out.String()
}

func TestAForgedCallerSeesAndReachesNothing(t *testing.T) {
	w := newRelayWorld(t)
	stranger := newEdSigner(t)
	if status, raw := w.post(t, stranger, objectID("b"), agentrequest.KindList, struct{}{}); status != http.StatusForbidden {
		t.Fatalf("a stranger's key: %d %s", status, raw)
	}
	// The same Host for an Agent that has no links.
	if status, raw := w.post(t, w.asker, objectID("9"), agentrequest.KindList, struct{}{}); status != http.StatusOK || strings.Contains(raw, objectID("c")) {
		t.Fatalf("another Agent's directory: %d %s", status, raw)
	}
	for name, change := range map[string]func(*agentrequest.Packet){
		"body":         func(p *agentrequest.Packet) { p.Body = `{"role":"reviewer"}` },
		"agent":        func(p *agentrequest.Packet) { p.Proof.AgentID = objectID("9") },
		"host":         func(p *agentrequest.Packet) { p.Proof.HostAddress = stranger.Address() },
		"organization": func(p *agentrequest.Packet) { p.Proof.OrganizationID = objectID("8") },
		"time":         func(p *agentrequest.Packet) { p.Proof.IssuedAtMS -= 120_000 },
	} {
		packet, _ := agentrequest.Seal(w.asker, w.client.Scope, objectID("b"), agentrequest.KindList, struct{}{}, time.Now())
		change(&packet)
		if status, raw := w.send(t, agentrequest.KindList, packet); status != http.StatusForbidden {
			t.Fatalf("changed %s: %d %s", name, status, raw)
		}
	}
	packet, _ := agentrequest.Seal(w.asker, w.client.Scope, objectID("b"), agentrequest.KindList, struct{}{}, time.Now())
	if status, _ := w.send(t, agentrequest.KindList, packet); status != http.StatusOK {
		t.Fatal(status)
	}
	if status, _ := w.send(t, agentrequest.KindList, packet); status != http.StatusForbidden {
		t.Fatal("a proof worked twice")
	}
	if status, _ := w.send(t, agentrequest.KindSelect, packet); status != http.StatusForbidden {
		t.Fatal("a proof for one call opened another")
	}
}

func TestARevokedLinkEndsAccessAtOnce(t *testing.T) {
	w := newRelayWorld(t)
	w.chain.revoked = true
	listing, err := w.client.List(context.Background())
	if err != nil || len(listing.Agents) != 0 || len(listing.Unusable) != 1 {
		t.Fatalf("%+v %v", listing, err)
	}
	if _, err = w.client.Ask(context.Background(), read("reviewer", "")); err == nil || err.Error() != agentdirectory.ErrNotListed.Error() {
		t.Fatal(err)
	}
}

func TestARevocationDuringTheRunStopsTheRead(t *testing.T) {
	w := newRelayWorld(t)
	w.chain.onBegin = func() { w.chain.mu.Lock(); w.chain.revoked = true; w.chain.mu.Unlock() }
	answer, err := w.client.Ask(context.Background(), read("reviewer", ""))
	if err != nil || answer.Status != agentrequest.StatusFailed || answer.Code != "cancelled" || strings.Contains(string(answer.Result), "what the reviewer sees") {
		t.Fatalf("%+v %v", answer, err)
	}
}

func TestAnOfflineAgentIsUnreachableAndARestartOnlyForgetsPresence(t *testing.T) {
	w := newRelayWorld(t)
	w.stopped()
	deadline := time.Now().Add(2 * time.Second)
	for len(w.manager.ListNodes()) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	listing, err := w.client.List(context.Background())
	if err != nil || len(listing.Agents) != 1 || listing.Agents[0].Presence.State != agentdirectory.Offline {
		t.Fatalf("%+v %v", listing, err)
	}
	if _, err = w.client.Ask(context.Background(), read("", objectID("c"))); err == nil || err.Error() != agentdirectory.ErrUnreachable.Error() {
		t.Fatal(err)
	}
	if len(w.chain.requests) != 0 {
		t.Fatal("an unreachable Agent still got a request on the chain")
	}
	// A Coordinator that just started has seen nobody.
	w.manager.mu.Lock()
	w.manager.lastSeen = map[string]time.Time{}
	w.manager.mu.Unlock()
	after, err := w.client.List(context.Background())
	if err != nil || after.Agents[0].Presence.State != agentdirectory.Unknown {
		t.Fatalf("%+v %v", after, err)
	}
	after.Agents[0].Presence = listing.Agents[0].Presence
	a, _ := json.Marshal(listing)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatal("the rebuilt directory differs")
	}
}

func TestAChangedAnswerIsNotShown(t *testing.T) {
	w := newRelayWorld(t)
	w.tamper = func(r *agentrequest.Reply) { r.RawOutcome = strings.ReplaceAll(r.RawOutcome, "reviewer", "attacker") }
	answer, err := w.client.Ask(context.Background(), read("reviewer", ""))
	if err == nil || strings.Contains(string(answer.Result), "attacker") {
		t.Fatalf("%+v", answer)
	}
}

func TestTheRelayStaysClosedWithoutTheChain(t *testing.T) {
	server := NewServer("", time.Second, "")
	if err := server.SetAgentRelay(agentrequest.Scope{ChainIdentifier: "c", OrganizationID: objectID("1"), BindingID: objectID("2")}, &ledger{}); err == nil {
		t.Fatal("the relay opened without a way to prove a Host")
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/host/v1/agents/list", strings.NewReader("{}")))
	if recorder.Code != http.StatusNotFound {
		t.Fatal(recorder.Code)
	}
}
