package sui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/block-vision/sui-go-sdk/models"
	"github.com/block-vision/sui-go-sdk/utils"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

// AgentRequestReader is the chain side of a request between Agents.
type AgentRequestReader interface {
	FindAgentRequest(context.Context, nodecommand.AgentLink, string) (string, bool, error)
	ReadAgentRequest(context.Context, string) (nodecommand.AgentRequest, error)
	ReadLiveAgentRequest(context.Context, string) (nodecommand.AgentRequest, nodecommand.AgentLink, error)
}

// AgentRequests writes requests with this Host's key. The same key cannot
// create a link, change one, or start a request meant for another Host: the
// contract checks the sender each time.
type AgentRequests struct {
	reader    AgentRequestReader
	rpc       RPCClient
	signer    *Keypair
	packageID string
	wait      time.Duration
}

func NewAgentRequests(reader AgentRequestReader, rpc RPCClient, signer *Keypair, packageID string) (*AgentRequests, error) {
	if reader == nil || rpc == nil || signer == nil {
		return nil, fmt.Errorf("chain reader, transport and Host signer are required")
	}
	canonical, err := normalizeAddress(packageID)
	if err != nil {
		return nil, err
	}
	return &AgentRequests{reader: reader, rpc: rpc, signer: signer, packageID: canonical, wait: 30 * time.Second}, nil
}

func (s *AgentRequests) Address() string { return s.signer.Address() }

func linkSources(link nodecommand.AgentLink) []interface{} {
	return []interface{}{
		ObjectArgument(link.OrganizationID), ObjectArgument(link.HumanID),
		ObjectArgument(link.From.MembershipID), ObjectArgument(link.From.BindingID), ObjectArgument(link.From.ManagedAgentID),
		ObjectArgument(link.To.MembershipID), ObjectArgument(link.To.BindingID), ObjectArgument(link.To.ManagedAgentID),
	}
}

func (s *AgentRequests) call(ctx context.Context, function string, args []interface{}) (string, error) {
	tx, err := s.rpc.MoveCall(ctx, models.MoveCallRequest{Signer: s.signer.Address(), PackageObjectId: s.packageID, Module: "collaboration", Function: function, Arguments: args, TypeArguments: []interface{}{}, GasBudget: "100000000"})
	if err != nil {
		return "", err
	}
	digest, err := utils.GetTxDigest(tx.TxBytes)
	if err != nil {
		return "", err
	}
	result, err := s.rpc.SignAndExecuteTransactionBlock(ctx, models.SignAndExecuteTransactionBlockRequest{TxnMetaData: tx, PriKey: s.signer.Private, Options: models.SuiTransactionBlockOptions{ShowEffects: true}, RequestType: "WaitForLocalExecution"})
	if result.Digest == digest && result.Effects.Status.Status == "failure" {
		return digest, &nodecommand.RejectionError{Code: nodecommand.CodeExecutionStartRejected, Message: "the chain refused " + function + "; query digest " + digest, Cause: err, TransactionDigest: digest}
	}
	if err != nil || result.Digest != digest || result.Effects.Status.Status != "success" {
		return digest, &nodecommand.RejectionError{Code: nodecommand.CodeExecutionUnknown, Message: function + " was not confirmed; query digest " + digest, Cause: err, TransactionDigest: digest}
	}
	return digest, nil
}

// poll repeats one read until it settles. It never sends anything again.
func (s *AgentRequests) poll(ctx context.Context, read func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, s.wait)
	defer cancel()
	var last error
	for {
		done, err := read(ctx)
		if done {
			return err
		}
		last = err
		select {
		case <-ctx.Done():
			if last != nil {
				return last
			}
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Create records a request on the chain. A token names one request, so calling
// it again after an unclear answer finds the first one instead of making two.
func (s *AgentRequests) Create(ctx context.Context, link nodecommand.AgentLink, selectedBy uint8, token, action string, body nodecommand.AgentRequestBody, expiresAt time.Time) (nodecommand.AgentRequest, error) {
	var out nodecommand.AgentRequest
	if link.From.HostAddress != s.signer.Address() {
		return out, &nodecommand.RejectionError{Code: nodecommand.CodeUnauthorized, Message: "this Host does not hold the asking Agent"}
	}
	hash, err := body.Hash(action)
	if err != nil {
		return out, err
	}
	raw, _ := hex.DecodeString(hash)
	id, found, err := s.reader.FindAgentRequest(ctx, link, token)
	if err != nil {
		return out, err
	}
	if !found {
		args := append([]interface{}{ObjectArgument(link.ID)}, linkSources(link)...)
		args = append(args, strconv.FormatUint(uint64(link.Version), 10), token, action, selectedBy, strconv.FormatUint(uint64(body.MaxCalls), 10), byteVector(raw), strconv.FormatInt(expiresAt.UnixMilli(), 10), ObjectArgument("0x6"))
		if _, err = s.call(ctx, "create_request", args); err != nil && nodecommand.CodeOf(err) != nodecommand.CodeExecutionUnknown {
			return out, err
		}
		unclear := err
		if err = s.poll(ctx, func(ctx context.Context) (bool, error) {
			id, found, err = s.reader.FindAgentRequest(ctx, link, token)
			return found, err
		}); err != nil {
			if unclear != nil {
				return out, unclear
			}
			return out, err
		}
	}
	err = s.poll(ctx, func(ctx context.Context) (bool, error) {
		out, err = s.reader.ReadAgentRequest(ctx, id)
		return err == nil, err
	})
	if err != nil {
		return out, err
	}
	if out.RequestHash != hash || out.Action != action || out.LinkID != link.ID {
		return out, &nodecommand.RejectionError{Code: nodecommand.CodeIdempotencyConflict, Message: "this token already names another request"}
	}
	return out, nil
}

// Begin claims a request for this Host and proves that this attempt owns it.
func (s *AgentRequests) Begin(ctx context.Context, request nodecommand.AgentRequest, link nodecommand.AgentLink) (nodecommand.AgentRequest, error) {
	if request.ToHost != s.signer.Address() {
		return request, &nodecommand.RejectionError{Code: nodecommand.CodeWrongTarget, Message: "this request is for another Host"}
	}
	if request.State != nodecommand.AgentRequestQueued {
		return request, &nodecommand.RejectionError{Code: nodecommand.CodeReplay, Message: "this request already started"}
	}
	attempt := make([]byte, 32)
	if _, err := rand.Read(attempt); err != nil {
		return request, err
	}
	args := append([]interface{}{ObjectArgument(request.ID), ObjectArgument(link.ID)}, linkSources(link)...)
	args = append(args, byteVector(attempt), ObjectArgument("0x6"))
	if _, err := s.call(ctx, "begin_request", args); err != nil {
		return request, err
	}
	started := request
	err := s.poll(ctx, func(ctx context.Context) (bool, error) {
		var err error
		started, err = s.reader.ReadAgentRequest(ctx, request.ID)
		return err == nil && started.State != nodecommand.AgentRequestQueued, err
	})
	if err != nil {
		return request, &nodecommand.RejectionError{Code: nodecommand.CodeExecutionUnknown, Message: "the start was not confirmed", Cause: err, ExecutionID: request.ID}
	}
	if started.State != nodecommand.AgentRequestRunning || started.AttemptID != hex.EncodeToString(attempt) {
		return started, &nodecommand.RejectionError{Code: nodecommand.CodeReplay, Message: "another attempt owns this request", ExecutionID: request.ID}
	}
	return started, nil
}

// Finish records how it ended. An unknown outcome keeps its reservation.
func (s *AgentRequests) Finish(ctx context.Context, request nodecommand.AgentRequest, state uint8, spent uint64, resultHash string) error {
	// A stop during the run moves the cursor, so read it again. Only the cursor
	// may have changed.
	current, err := s.reader.ReadAgentRequest(ctx, request.ID)
	if err != nil {
		return err
	}
	if current.State != nodecommand.AgentRequestRunning || current.AttemptID != request.AttemptID {
		return &nodecommand.RejectionError{Code: nodecommand.CodeExecutionUnknown, Message: "this attempt no longer owns the request", ExecutionID: request.ID}
	}
	if state == nodecommand.AgentRequestCancelled && !current.StopRequested {
		state = nodecommand.AgentRequestFailed
	}
	if state == nodecommand.AgentRequestNeedsConfirmation {
		spent = 0
	}
	hash, err := hex.DecodeString(resultHash)
	if err != nil || len(hash) != 32 {
		return fmt.Errorf("a 32-byte result hash is required")
	}
	_, err = s.call(ctx, "finish_request", []interface{}{ObjectArgument(request.ID), ObjectArgument(request.LinkID), state, strconv.FormatUint(current.Cursor, 10), strconv.FormatUint(spent, 10), byteVector(hash), ObjectArgument("0x6")})
	return err
}
