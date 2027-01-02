package sui

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/block-vision/sui-go-sdk/models"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

type agentRequestWorld struct {
	request nodecommand.AgentRequest
	exists  bool
	calls   []models.MoveCallRequest
	sendErr error
	status  string
	onSend  func(models.MoveCallRequest)
	reader  error
}

func (w *agentRequestWorld) FindAgentRequest(context.Context, nodecommand.AgentLink, string) (string, bool, error) {
	return w.request.ID, w.exists, w.reader
}
func (w *agentRequestWorld) ReadAgentRequest(context.Context, string) (nodecommand.AgentRequest, error) {
	return w.request, w.reader
}
func (w *agentRequestWorld) ReadLiveAgentRequest(context.Context, string) (nodecommand.AgentRequest, nodecommand.AgentLink, error) {
	return w.request, nodecommand.AgentLink{}, w.reader
}

func agentRequestFixture(t *testing.T) (*AgentRequests, *agentRequestWorld, nodecommand.AgentLink, nodecommand.AgentRequestBody) {
	t.Helper()
	signer, _, _, _ := reservationFixture(t)
	w := &agentRequestWorld{status: "success"}
	rpc := &reservationRPC{
		build: func(req models.MoveCallRequest) (models.TxnMetaData, error) {
			w.calls = append(w.calls, req)
			return models.TxnMetaData{TxBytes: "AAAA"}, nil
		},
		send: func(req models.SignAndExecuteTransactionBlockRequest) (models.SuiTransactionBlockResponse, error) {
			if w.onSend != nil {
				w.onSend(w.calls[len(w.calls)-1])
			}
			return txResponse(t, req.TxnMetaData, w.status), w.sendErr
		},
	}
	s, err := NewAgentRequests(w, rpc, signer, "0x77")
	if err != nil {
		t.Fatal(err)
	}
	s.wait = 200 * time.Millisecond
	body := nodecommand.AgentRequestBody{Message: "Is it done?", Paths: map[string][]string{"file.read": {"."}}, Salt: strings.Repeat("a", 32)}
	hash, err := body.Hash("ask")
	if err != nil {
		t.Fatal(err)
	}
	link := nodecommand.AgentLink{ID: "0x1", OrganizationID: "0x2", HumanID: "0x3", Version: 4, From: nodecommand.AgentParty{ManagedAgentID: "0x5", MembershipID: "0x6", BindingID: "0x7", HostAddress: signer.Address()}, To: nodecommand.AgentParty{ManagedAgentID: "0x8", MembershipID: "0x9", BindingID: "0xa", HostAddress: signer.Address()}}
	w.request = nodecommand.AgentRequest{ID: "0xb", LinkID: "0x1", Action: "ask", RequestHash: hash, Cursor: 1, ToHost: signer.Address()}
	return s, w, link, body
}

func TestCreatingARequestTwiceMakesOne(t *testing.T) {
	s, w, link, body := agentRequestFixture(t)
	w.onSend = func(models.MoveCallRequest) { w.exists = true }
	for range 2 {
		if _, err := s.Create(context.Background(), link, 1, "token", "ask", body, time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.calls) != 1 || w.calls[0].Function != "create_request" || w.calls[0].Module != "collaboration" || len(w.calls[0].Arguments) != 17 || fmt.Sprint(w.calls[0].Arguments[9]) != "4" {
		t.Fatalf("%+v", w.calls)
	}
	// The same token for other words is a conflict, not a second request.
	other := body
	other.Message = "Is it really done?"
	if _, err := s.Create(context.Background(), link, 1, "token", "ask", other, time.Now().Add(time.Minute)); nodecommand.CodeOf(err) != nodecommand.CodeIdempotencyConflict {
		t.Fatal(err)
	}
}

func TestAnUnclearCreateIsLookedUpAndNeverSentAgain(t *testing.T) {
	s, w, link, body := agentRequestFixture(t)
	w.sendErr = errors.New("connection lost")
	w.status = ""
	w.onSend = func(models.MoveCallRequest) { w.exists = true }
	if _, err := s.Create(context.Background(), link, 0, "token", "ask", body, time.Now().Add(time.Minute)); err != nil || len(w.calls) != 1 {
		t.Fatal(err, len(w.calls))
	}
	s, w, link, body = agentRequestFixture(t)
	w.sendErr, w.status = errors.New("connection lost"), ""
	if _, err := s.Create(context.Background(), link, 0, "token", "ask", body, time.Now().Add(time.Minute)); nodecommand.CodeOf(err) != nodecommand.CodeExecutionUnknown || len(w.calls) != 1 {
		t.Fatal(err, len(w.calls))
	}
	link.From.HostAddress = "0xff"
	if _, err := s.Create(context.Background(), link, 0, "token", "ask", body, time.Now().Add(time.Minute)); nodecommand.CodeOf(err) != nodecommand.CodeUnauthorized {
		t.Fatal(err)
	}
}

func TestOnlyOneAttemptOwnsARequest(t *testing.T) {
	s, w, link, _ := agentRequestFixture(t)
	w.onSend = func(call models.MoveCallRequest) {
		w.request.State, w.request.AttemptID = nodecommand.AgentRequestRunning, attemptFromCall(call)
	}
	started, err := s.Begin(context.Background(), w.request, link)
	if err != nil || started.State != nodecommand.AgentRequestRunning || w.calls[0].Function != "begin_request" || len(w.calls[0].Arguments) != 12 {
		t.Fatalf("%+v %v", started, err)
	}
	if _, err = s.Begin(context.Background(), started, link); nodecommand.CodeOf(err) != nodecommand.CodeReplay || len(w.calls) != 1 {
		t.Fatal(err)
	}
	s, w, link, _ = agentRequestFixture(t)
	w.onSend = func(models.MoveCallRequest) {
		w.request.State, w.request.AttemptID = nodecommand.AgentRequestRunning, strings.Repeat("0", 64)
	}
	if _, err = s.Begin(context.Background(), w.request, link); nodecommand.CodeOf(err) != nodecommand.CodeReplay {
		t.Fatalf("another attempt's start was taken as this one's: %v", err)
	}
	s, w, link, _ = agentRequestFixture(t)
	w.status = "failure"
	if _, err = s.Begin(context.Background(), w.request, link); nodecommand.CodeOf(err) != nodecommand.CodeExecutionStartRejected {
		t.Fatal(err)
	}
	w.request.ToHost = "0xff"
	if _, err = s.Begin(context.Background(), w.request, link); nodecommand.CodeOf(err) != nodecommand.CodeWrongTarget {
		t.Fatal(err)
	}
}

func TestFinishingFollowsAStopAndKeepsTheUnknown(t *testing.T) {
	s, w, _, _ := agentRequestFixture(t)
	mine := strings.Repeat("d", 64)
	w.request.State, w.request.AttemptID, w.request.Cursor = nodecommand.AgentRequestRunning, mine, 3
	before := w.request
	before.Cursor = 2
	hash := hex.EncodeToString(make([]byte, 32))
	args := func() []interface{} { return w.calls[len(w.calls)-1].Arguments }
	if err := s.Finish(context.Background(), before, nodecommand.AgentRequestCancelled, 1, hash); err != nil {
		t.Fatal(err)
	}
	// The chain takes "cancelled" only after a stop, and the cursor it has now.
	if fmt.Sprint(args()[2]) != fmt.Sprint(nodecommand.AgentRequestFailed) || args()[3] != "3" || args()[4] != "1" {
		t.Fatal(args()...)
	}
	w.request.StopRequested = true
	if err := s.Finish(context.Background(), before, nodecommand.AgentRequestCancelled, 1, hash); err != nil || fmt.Sprint(args()[2]) != fmt.Sprint(nodecommand.AgentRequestCancelled) {
		t.Fatal(err, args())
	}
	if err := s.Finish(context.Background(), before, nodecommand.AgentRequestNeedsConfirmation, 1, hash); err != nil || args()[4] != "0" {
		t.Fatal(err, args())
	}
	w.request.AttemptID = strings.Repeat("e", 64)
	sent := len(w.calls)
	if err := s.Finish(context.Background(), before, nodecommand.AgentRequestSucceeded, 1, hash); nodecommand.CodeOf(err) != nodecommand.CodeExecutionUnknown || len(w.calls) != sent {
		t.Fatal(err)
	}
}
