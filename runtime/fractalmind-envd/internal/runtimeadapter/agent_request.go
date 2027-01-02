package runtimeadapter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/boundedrun"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

// AgentRequestRun is one request another Agent made, after its Host claimed it
// on the chain. Check reads the chain again and fails once the request was
// stopped or its link changed.
type AgentRequestRun struct {
	RequestID     string
	Instance      string
	WorkspaceHash string
	Action        string
	Body          nodecommand.AgentRequestBody
	Deadline      time.Time
	Check         func(context.Context) error
}

// AgentRequestOutcome is what happened. Known is false when nobody can say
// whether something was done; the reservation then stays.
type AgentRequestOutcome struct {
	OK     bool            `json:"ok"`
	Code   string          `json:"code,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Used   uint64          `json:"tool_calls_used"`
	Known  bool            `json:"-"`
}

// AgentRequestRunner is a runtime whose Host enforces the limits of a request.
type AgentRequestRunner interface {
	RunAgentRequest(context.Context, AgentRequestRun) AgentRequestOutcome
}

// AsAgentRequestRunner reports whether this adapter may take requests from
// other Agents. Observed and agent-manager instances may not.
func AsAgentRequestRunner(adapter Adapter) (AgentRequestRunner, bool) {
	runner, ok := adapter.(AgentRequestRunner)
	return runner, ok
}

// RunAgentRequest answers a question, reports the instance's state or reads
// files inside the signed paths. It never writes.
func (a *boundedFileAgent) RunAgentRequest(ctx context.Context, run AgentRequestRun) AgentRequestOutcome {
	refuse := func(code string) AgentRequestOutcome { return AgentRequestOutcome{Code: code, Known: true} }
	if run.Check == nil || run.Deadline.IsZero() {
		return refuse("boundary_denied")
	}
	ctx, cancel := context.WithDeadline(ctx, run.Deadline)
	defer cancel()
	workspace, id := a.workspaces[run.Instance], a.instanceIDs[run.Instance]
	if workspace == "" || id == "" {
		return refuse("workspace_changed")
	}
	scan, present := a.inventory.Discover(), false
	for _, instance := range scan.Instances {
		if instance.InstanceID == id && instance.Workspace == workspace {
			present = true
		}
	}
	identity := a.inventory.WorkspaceIdentity(id)
	hash, err := boundedrun.WorkspaceHash(workspace)
	if err != nil || scan.State != "complete" || !present || identity == nil || hash != run.WorkspaceHash {
		return refuse("workspace_changed")
	}
	sameDirectory := func() bool {
		info, err := os.Stat(workspace)
		return err == nil && os.SameFile(info, identity)
	}
	check := func(ctx context.Context) error {
		if !sameDirectory() {
			return boundedrun.ErrConflict
		}
		return run.Check(ctx)
	}
	if err := check(ctx); err != nil {
		return refuse(stopCode(err))
	}
	switch run.Action {
	case "status":
		status, err := a.nativeStatus(Request{SchemaVersion: SchemaVersion, CommandID: run.RequestID, Operation: OperationStatus, Agent: run.Instance})
		if err != nil || !status.OK {
			return refuse("operation_unconfirmed")
		}
		return AgentRequestOutcome{OK: true, Result: status.Result, Known: true}
	case "ask":
		if a.model == nil {
			return refuse("unsupported_operation")
		}
		answer, modelErr := a.model.Answer(ctx, run.Body.Message)
		// A question has no effect to undo, so a stop during it is a clean one.
		if err := check(ctx); err != nil {
			return refuse(stopCode(err))
		}
		if modelErr != nil {
			return refuse("model_unavailable")
		}
		result, err := json.Marshal(struct {
			Schema   string `json:"schema"`
			Status   string `json:"status"`
			Verified bool   `json:"verified"`
			Reply    any    `json:"reply"`
		}{"fractalmind.model-reply.v1", "answered", false, answer})
		if err != nil {
			return refuse("operation_unconfirmed")
		}
		return AgentRequestOutcome{OK: true, Result: result, Known: true}
	case "file.read":
		task, err := boundedrun.ParseReadTask(run.Body.Task)
		if err != nil {
			return refuse("boundary_denied")
		}
		release, available := a.beginNative(run.Instance, run.RequestID, run.RequestID)
		if !available {
			return refuse("instance_busy")
		}
		defer release()
		// Only the read paths are opened, whatever else the boundary names.
		paths := map[string][]string{boundedrun.Read: append([]string(nil), run.Body.Paths[boundedrun.Read]...)}
		tools, err := boundedrun.OpenTools(boundedrun.Policy{Workspace: workspace, WorkspaceIdentity: identity, Paths: paths, MaxCalls: uint64(run.Body.MaxCalls), Deadline: run.Deadline}, check)
		if err != nil {
			return refuse("boundary_denied")
		}
		defer tools.Close()
		out := boundedrun.ReadFiles(ctx, tools, task)
		result, err := json.Marshal(out)
		if err != nil {
			return AgentRequestOutcome{Code: "operation_unconfirmed", Used: tools.Used()}
		}
		outcome := AgentRequestOutcome{OK: out.Status == "submitted", Result: result, Used: tools.Used(), Known: true}
		if !outcome.OK {
			outcome.Code = out.Reason
			if outcome.Code == "stopped" {
				outcome.Code = "cancelled"
			}
		}
		return outcome
	}
	return refuse("unsupported_operation")
}

func stopCode(err error) string {
	switch {
	case errors.Is(err, boundedrun.ErrConflict):
		return "workspace_changed"
	case errors.Is(err, boundedrun.ErrStopped), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	}
	switch nodecommand.CodeOf(err) {
	case nodecommand.CodeRevoked, nodecommand.CodeExpired:
		return "cancelled"
	}
	return "operation_unconfirmed"
}
