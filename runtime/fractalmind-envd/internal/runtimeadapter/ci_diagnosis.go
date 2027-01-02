package runtimeadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/cidiagnosis"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

// CISource is the Host owner's permission to read CI records: which
// repositories, and the credential for it. A task can only narrow it.
type CISource struct {
	token        string
	repositories []string
	transport    http.RoundTripper // tests only
}

var tokenEnvName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)

// NewCISource reads the credential from the named environment variable.
func NewCISource(tokenEnv string, repositories []string) (*CISource, error) {
	if len(repositories) == 0 || len(repositories) > 64 {
		return nil, fmt.Errorf("CI diagnosis needs 1-64 repositories")
	}
	for _, name := range repositories {
		if !cidiagnosis.ValidRepository(name) {
			return nil, fmt.Errorf("invalid CI repository name")
		}
	}
	source := &CISource{repositories: append([]string(nil), repositories...)}
	if tokenEnv != "" {
		if !tokenEnvName.MatchString(tokenEnv) {
			return nil, fmt.Errorf("CI credential environment variable name is invalid")
		}
		source.token = os.Getenv(tokenEnv)
		if source.token == "" || strings.ContainsAny(source.token, "\r\n") {
			return nil, fmt.Errorf("configured CI credential is unavailable")
		}
	}
	return source, nil
}

// Reader opens one bounded reading of one allowed repository.
func (s *CISource) Reader(repository string, maxCalls uint64, deadline time.Time, check func(context.Context) error) (*cidiagnosis.Reader, error) {
	return cidiagnosis.NewReader(cidiagnosis.Policy{Repository: repository, Allowed: s.repositories, Token: s.token, Deadline: deadline, MaxCalls: maxCalls, Transport: s.transport}, check)
}

// WithCIDiagnosis lets the native adapter run diagnosis tasks.
func WithCIDiagnosis(base Adapter, tokenEnv string, repositories []string) (Adapter, error) {
	native, ok := base.(*boundedFileAgent)
	if !ok {
		return nil, fmt.Errorf("CI diagnosis requires the native adapter")
	}
	source, err := NewCISource(tokenEnv, repositories)
	if err != nil {
		return nil, err
	}
	native.ci = source
	return native, nil
}

// ciTask returns nil for any other task. A diagnosis must be approved for
// exactly its repository and for nothing else, file access included.
func (a *boundedFileAgent) ciTask(request Request) (*cidiagnosis.Task, error) {
	var kind struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal([]byte(request.Params.Task), &kind) != nil || kind.Kind != cidiagnosis.TaskKind {
		return nil, nil
	}
	task, err := cidiagnosis.ParseTask(request.Params.Task)
	if err != nil {
		return nil, err
	}
	if a.ci == nil {
		return nil, fmt.Errorf("this Host has no CI reading configured")
	}
	approved := request.Bounds.Paths[nodecommand.CIRead]
	if len(request.Bounds.Paths) != 1 || len(approved) != 1 || !strings.EqualFold(approved[0], "github.com/"+task.Repository) {
		return nil, fmt.Errorf("the approved boundary does not name exactly this repository")
	}
	return &task, nil
}

func (a *boundedFileAgent) diagnose(ctx context.Context, response Response, task cidiagnosis.Task, maxCalls uint64, deadline time.Time, check func(context.Context) error) (Response, error) {
	reader, err := a.ci.Reader(task.Repository, maxCalls, deadline, check)
	if err != nil {
		response.Error = &Error{Code: "boundary_denied", Message: err.Error()}
		return response, nil
	}
	report := cidiagnosis.Diagnose(ctx, reader, task)
	if a.model != nil && len(report.Evidence) > 0 {
		reply, err := a.model.Explain(ctx, report.Prompt())
		switch {
		case check(ctx) != nil:
			// Stopped or revoked while the model answered: deliver nothing.
			report = cidiagnosis.Stopped(task, report.Used)
		case err != nil:
			report.Gaps = append(report.Gaps, "The configured model gave no usable explanation.")
		default:
			report.Model = &cidiagnosis.ModelNote{Text: cidiagnosis.CleanText(reply.Text), Model: reply.Model, InputTokens: reply.Usage.InputTokens, OutputTokens: reply.Usage.OutputTokens}
		}
	}
	if response.Result, err = json.Marshal(report); err != nil {
		response.Error = &Error{Code: "operation_unconfirmed", Message: "diagnosis encoding failed"}
		return response, nil
	}
	response.Spend.Amount = nodecommand.Uint64String(report.Used)
	// A report that could not find a cause is still a finished report.
	response.OK = report.Status != cidiagnosis.Blocked
	if !response.OK {
		code := map[string]string{"boundary_denied": "boundary_denied", "budget_exhausted": "budget_exhausted", "stopped": "cancelled"}[report.Reason]
		if code == "" {
			code = "operation_failed"
		}
		response.Error = &Error{Code: code, Message: "CI diagnosis stopped: " + report.Reason}
	}
	response.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return response, nil
}
