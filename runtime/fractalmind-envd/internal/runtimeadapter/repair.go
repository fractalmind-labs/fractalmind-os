package runtimeadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/isolatedrepair"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

// RepairSource is the Host owner's permission to prepare patches: which
// clones may be read, and where throwaway copies go.
type RepairSource struct {
	clones map[string]string
	copies string
}

func NewRepairSource(clones map[string]string, copies string) (*RepairSource, error) {
	if len(clones) == 0 || len(clones) > 64 || !filepath.IsAbs(copies) {
		return nil, fmt.Errorf("repairs need 1-64 clones and an absolute copies directory")
	}
	source := &RepairSource{clones: map[string]string{}, copies: filepath.Clean(copies)}
	for name, dir := range clones {
		task := isolatedrepair.Task{Kind: isolatedrepair.TaskKind, Type: isolatedrepair.GoFormat, Repository: name, BaseSHA: strings.Repeat("0", 40), Paths: []string{"x"}}
		if task.Validate() != nil || !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("invalid repair repository or clone path")
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("repair clone of %s is not a directory", name)
		}
		source.clones[strings.ToLower(name)] = dir
	}
	return source, nil
}

// Policy binds one run to its own copy name.
func (s *RepairSource) Policy(repository, name string, maxCalls uint64) (isolatedrepair.Policy, error) {
	clone := s.clones[strings.ToLower(repository)]
	if clone == "" {
		return isolatedrepair.Policy{}, fmt.Errorf("this Host has no clone of that repository for repairs")
	}
	return isolatedrepair.Policy{Source: clone, Copies: s.copies, Copy: name, MaxCalls: maxCalls}, nil
}

// WithRepair lets the native adapter run repair tasks.
func WithRepair(base Adapter, clones map[string]string, copies string) (Adapter, error) {
	native, ok := base.(*boundedFileAgent)
	if !ok {
		return nil, fmt.Errorf("repairs require the native adapter")
	}
	source, err := NewRepairSource(clones, copies)
	if err != nil {
		return nil, err
	}
	native.repair = source
	return native, nil
}

// repairTask returns nil for any other task. The approved boundary must name
// exactly this repository, commit and paths: an approval to diagnose, to write
// workspace files or to repair another commit does not fit.
func (a *boundedFileAgent) repairTask(request Request) (*repairWork, error) {
	var kind struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal([]byte(request.Params.Task), &kind) != nil {
		return nil, nil
	}
	var work repairWork
	var action string
	var asked []string
	switch kind.Kind {
	case isolatedrepair.TaskKind:
		task, err := isolatedrepair.ParseTask(request.Params.Task)
		if err != nil {
			return nil, err
		}
		work.patch, action, asked = &task, nodecommand.RepairPatch, task.Boundary()
	case isolatedrepair.ReviewKind:
		task, err := isolatedrepair.ParseReviewTask(request.Params.Task)
		if err != nil {
			return nil, err
		}
		work.review, action, asked = &task, nodecommand.RepairReview, task.Boundary()
	default:
		return nil, nil
	}
	if a.repair == nil {
		return nil, fmt.Errorf("this Host has no repairs configured")
	}
	approved := slices.Clone(request.Bounds.Paths[action])
	slices.Sort(approved)
	slices.Sort(asked)
	if len(request.Bounds.Paths) != 1 || !slices.Equal(approved, asked) {
		return nil, fmt.Errorf("the approved boundary does not name exactly this repository, commit and paths")
	}
	return &work, nil
}

// repairWork is one signed task: make a patch, or check one.
type repairWork struct {
	patch  *isolatedrepair.Task
	review *isolatedrepair.ReviewTask
}

func (a *boundedFileAgent) runRepair(ctx context.Context, response Response, work repairWork, runID string, maxCalls uint64, check func(context.Context) error) (Response, error) {
	if work.review != nil {
		return a.repairReview(ctx, response, *work.review, maxCalls, check)
	}
	return a.repairPatch(ctx, response, *work.patch, runID, maxCalls, check)
}

func (a *boundedFileAgent) repairReview(ctx context.Context, response Response, task isolatedrepair.ReviewTask, maxCalls uint64, check func(context.Context) error) (Response, error) {
	policy, err := a.repair.Policy(task.Repository, "", maxCalls)
	if err != nil {
		response.Error = &Error{Code: "boundary_denied", Message: err.Error()}
		return response, nil
	}
	report, err := isolatedrepair.ReviewPatch(ctx, policy, task, check)
	if err != nil {
		response.Error = &Error{Code: "operation_failed", Message: "the review could not start"}
		return response, nil
	}
	if response.Result, err = json.Marshal(report); err != nil {
		response.Error = &Error{Code: "operation_unconfirmed", Message: "review encoding failed"}
		return response, nil
	}
	response.Spend.Amount = nodecommand.Uint64String(report.Used)
	// A patch that fails its review is a finished review.
	response.OK = report.Status != isolatedrepair.Blocked
	if !response.OK {
		response.Error = &Error{Code: repairCode(report.Reason), Message: "review stopped: " + report.Reason}
	}
	response.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return response, nil
}

func repairCode(reason string) string {
	switch reason {
	case "budget_exhausted":
		return "budget_exhausted"
	case "stopped":
		return "cancelled"
	}
	return "operation_failed"
}

func (a *boundedFileAgent) repairPatch(ctx context.Context, response Response, task isolatedrepair.Task, runID string, maxCalls uint64, check func(context.Context) error) (Response, error) {
	policy, err := a.repair.Policy(task.Repository, runID, maxCalls)
	if err != nil {
		response.Error = &Error{Code: "boundary_denied", Message: err.Error()}
		return response, nil
	}
	report, err := isolatedrepair.Repair(ctx, policy, task, check)
	if err != nil {
		response.Error = &Error{Code: "operation_unconfirmed", Message: "the repair could not be recorded; check its copy before another attempt"}
		return response, nil
	}
	if response.Result, err = json.Marshal(report); err != nil {
		response.Error = &Error{Code: "operation_unconfirmed", Message: "repair encoding failed"}
		return response, nil
	}
	response.Spend.Amount = nodecommand.Uint64String(report.Used)
	// Advice and "nothing to change" are finished reports too.
	response.OK = report.Status != isolatedrepair.Blocked
	if !response.OK {
		response.Error = &Error{Code: repairCode(report.Reason), Message: "repair stopped: " + report.Reason}
	}
	response.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return response, nil
}
