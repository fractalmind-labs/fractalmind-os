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
func (a *boundedFileAgent) repairTask(request Request) (*isolatedrepair.Task, error) {
	var kind struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal([]byte(request.Params.Task), &kind) != nil || kind.Kind != isolatedrepair.TaskKind {
		return nil, nil
	}
	task, err := isolatedrepair.ParseTask(request.Params.Task)
	if err != nil {
		return nil, err
	}
	if a.repair == nil {
		return nil, fmt.Errorf("this Host has no repairs configured")
	}
	approved := slices.Clone(request.Bounds.Paths[nodecommand.RepairPatch])
	asked := task.Boundary()
	slices.Sort(approved)
	slices.Sort(asked)
	if len(request.Bounds.Paths) != 1 || !slices.Equal(approved, asked) {
		return nil, fmt.Errorf("the approved boundary does not name exactly this repository, commit and paths")
	}
	return &task, nil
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
		code := map[string]string{"budget_exhausted": "budget_exhausted", "stopped": "cancelled"}[report.Reason]
		if code == "" {
			code = "operation_failed"
		}
		response.Error = &Error{Code: code, Message: "repair stopped: " + report.Reason}
	}
	response.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return response, nil
}
