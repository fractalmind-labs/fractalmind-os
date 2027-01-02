// Package isolatedrepair makes one small patch in a throwaway copy (#164).
//
// It supports repairs this process can do and check by itself, so no command
// and no model runs. The source clone is only read: blobs are taken from one
// commit, never from the working tree, and every write goes to a directory of
// the run's own. It has no way to push, publish or merge.
package isolatedrepair

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TaskKind = "repair_patch"
	Schema   = "fractalmind.repair.v1"
	// GoFormat rewrites Go files the way gofmt prints them.
	GoFormat = "go-format"

	Patched    = "patched"
	NoChange   = "no_change"
	AdviceOnly = "advice_only"
	Blocked    = "blocked"

	Passed = "passed"
	Failed = "failed"
	NotRun = "not_run"

	maxFiles     = 5000
	maxFileBytes = 1 << 20
	maxTotal     = 64 << 20
	maxChanged   = 50
	// A larger patch stays in the copy; the report then carries its hash only.
	maxInlinePatch = 24 << 10
)

// Supported lists the repairs the Host can enforce. Anything else is advice.
var Supported = []string{GoFormat}

var (
	ErrBoundary = errors.New("repair boundary denied")
	repoName    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	commitName  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	ruleName    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	hashName    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	copyName    = regexp.MustCompile(`^(?:0x[0-9a-f]{64}|local-[0-9a-f]{16})$`)
)

// Source of a repair: the accepted diagnosis it answers.
type Diagnosis struct {
	RunID      int64  `json:"run_id"`
	Attempt    int    `json:"attempt"`
	ReportHash string `json:"report_hash"`
}
type Task struct {
	Kind       string     `json:"kind"`
	Type       string     `json:"type"`
	Repository string     `json:"repository"`
	BaseSHA    string     `json:"base_sha"`
	Paths      []string   `json:"paths"`
	Diagnosis  *Diagnosis `json:"diagnosis,omitempty"`
}

func ParseTask(raw string) (Task, error) {
	var t Task
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&t); err != nil {
		return t, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return t, errors.New("trailing repair task JSON")
	}
	return t, t.Validate()
}

func (t Task) Validate() error {
	if t.Kind != TaskKind || !repoName.MatchString(t.Repository) || strings.HasSuffix(t.Repository, "/.") || strings.HasSuffix(t.Repository, "/..") || !commitName.MatchString(t.BaseSHA) || t.Type == "" || len(t.Type) > 64 {
		return errors.New("invalid repair task")
	}
	if len(t.Paths) < 1 || len(t.Paths) > 16 {
		return errors.New("a repair names 1-16 paths")
	}
	for i, p := range t.Paths {
		if !ValidPath(p) || slices.Contains(t.Paths[:i], p) {
			return ErrBoundary
		}
	}
	if x := t.Diagnosis; x != nil && (x.RunID <= 0 || x.Attempt <= 0 || !hashName.MatchString(x.ReportHash)) {
		return errors.New("invalid diagnosis reference")
	}
	return nil
}

// Boundary is what a person approves for this task: each path, in this
// repository, at this commit. Another commit is another boundary.
func (t Task) Boundary() []string {
	out := make([]string, len(t.Paths))
	for i, p := range t.Paths {
		out[i] = "github.com/" + t.Repository + "@" + t.BaseSHA + "/" + p
	}
	return out
}

// ValidPath accepts one clean relative path that Git itself does not use.
func ValidPath(p string) bool {
	if p == "" || p == "." || len(p) > 512 || !utf8.ValidString(p) || path.IsAbs(p) || path.Clean(p) != p || strings.ContainsAny(p, "\\:\x00\r\n\t\"") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." || strings.EqualFold(part, ".git") || strings.HasPrefix(part, "-") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

type File struct {
	Path   string `json:"path"`
	Before string `json:"before_sha256"`
	After  string `json:"after_sha256"`
}
type Check struct {
	Name   string `json:"name"`
	Result string `json:"result"`
	Detail string `json:"detail"`
}
type Patch struct {
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
	// Empty when the patch is too long for a report.
	Text string `json:"text,omitempty"`
}
type Report struct {
	Schema string   `json:"schema"`
	Status string   `json:"status"`
	Reason string   `json:"reason,omitempty"`
	Task   Task     `json:"task"`
	Patch  *Patch   `json:"patch,omitempty"`
	Files  []File   `json:"files"`
	Checks []Check  `json:"checks"`
	Gaps   []string `json:"gaps"`
	// Copy names the throwaway directory on the Host.
	Copy string `json:"copy,omitempty"`
	// Nothing in this package can do these.
	Pushed    bool      `json:"pushed"`
	Merged    bool      `json:"merged"`
	Used      uint64    `json:"tool_calls_used"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}

// Policy is the Host owner's side: where the clone and the copies are.
type Policy struct {
	Source   string
	Copies   string
	Copy     string
	MaxCalls uint64
}

type worker struct {
	Policy
	check func(context.Context) error
	git   *gitReader
	used  uint64
}

var (
	errBudget  = errors.New("budget_exhausted")
	errStopped = errors.New("stopped")
)

// step asks for current authority and takes one unit of the budget before
// each thing the repair does.
func (w *worker) step(ctx context.Context) error {
	if err := w.check(ctx); err != nil || ctx.Err() != nil {
		return errStopped
	}
	if w.used >= w.MaxCalls {
		return errBudget
	}
	w.used++
	return nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Repair runs once per copy name. A second call with the same name returns the
// recorded report and changes nothing; an unfinished copy is reported as such.
func Repair(ctx context.Context, p Policy, t Task, check func(context.Context) error) (Report, error) {
	if err := t.Validate(); err != nil {
		return Report{}, err
	}
	if !copyName.MatchString(p.Copy) || p.MaxCalls == 0 || check == nil {
		return Report{}, ErrBoundary
	}
	r := Report{Schema: Schema, Task: t, Files: []File{}, Checks: []Check{}, Gaps: []string{}, StartedAt: time.Now().UTC()}
	if !slices.Contains(Supported, t.Type) {
		r.Status, r.Reason = AdviceOnly, "unsupported_repair"
		r.Gaps = append(r.Gaps, "This Host cannot enforce this kind of repair, so it changed nothing. Supported: "+strings.Join(Supported, ", ")+".")
		r.EndedAt = time.Now().UTC()
		return r, nil
	}
	if kept, err := Load(p.Copies, p.Copy); err == nil {
		if sameTask(kept.Task, t) {
			return kept, nil
		}
		return Report{}, ErrBoundary
	} else if !errors.Is(err, os.ErrNotExist) {
		r.Status, r.Reason, r.Copy = Blocked, "unfinished_copy", p.Copy
		r.Gaps = append(r.Gaps, "An earlier attempt with this name did not finish. It was not run again.")
		r.EndedAt = time.Now().UTC()
		return r, nil
	}
	git, err := newGitReader(p.Source)
	if err != nil {
		return Report{}, err
	}
	if err := outside(p.Source, p.Copies); err != nil {
		return Report{}, err
	}
	w := &worker{Policy: p, check: check, git: git}
	err = w.run(ctx, &r)
	r.Used = w.used
	if err != nil {
		// Whatever was prepared is not a result: no patch is delivered.
		r.Status, r.Patch, r.Files, r.Checks = Blocked, nil, []File{}, []Check{}
		switch {
		case errors.Is(err, errBudget), errors.Is(err, errStopped), errors.Is(err, errMissingCommit), errors.Is(err, errTooLarge), errors.Is(err, errNothing):
			r.Reason = err.Error()
		default:
			r.Reason = "operation_unconfirmed"
		}
	}
	r.EndedAt = time.Now().UTC()
	if r.Copy != "" {
		if saveErr := save(p.Copies, r); saveErr != nil {
			return r, saveErr
		}
	}
	return r, nil
}

func sameTask(a, b Task) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

var (
	errMissingCommit = errors.New("base_commit_missing")
	errTooLarge      = errors.New("scope_too_large")
	errNothing       = errors.New("no_supported_files")
)

func (w *worker) run(ctx context.Context, r *Report) error {
	if err := w.step(ctx); err != nil {
		return err
	}
	files, skipped, err := w.git.goFiles(ctx, r.Task.BaseSHA, r.Task.Paths)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errNothing
	}
	root, err := create(w.Copies, w.Copy)
	if err != nil {
		return err
	}
	defer root.Close()
	r.Copy = w.Copy
	broken := 0
	for _, f := range files {
		after, err := format.Source(f.body)
		if err != nil {
			// A file gofmt cannot parse needs a person, not a formatter.
			broken++
			continue
		}
		if bytes.Equal(after, f.body) {
			continue
		}
		if len(r.Files) == maxChanged {
			return errTooLarge
		}
		if err := w.step(ctx); err != nil {
			return err
		}
		if err := write(root, "a/"+f.path, f.body); err != nil {
			return err
		}
		if err := write(root, "b/"+f.path, after); err != nil {
			return err
		}
		r.Files = append(r.Files, File{Path: f.path, Before: sum(f.body), After: sum(after)})
	}
	scope := fmt.Sprintf("%d Go files of the approved paths", len(files))
	if broken > 0 {
		r.Checks = append(r.Checks, Check{"go-format", Failed, fmt.Sprintf("%d of %s cannot be parsed and were left alone", broken, scope)})
	}
	r.Gaps = append(r.Gaps, "Tests, build and vet were not run.", "The repository's own CI has not seen this patch. Its Go version may format differently.")
	if skipped > 0 {
		r.Gaps = append(r.Gaps, fmt.Sprintf("%d links or special files were not read.", skipped))
	}
	if len(r.Files) == 0 {
		r.Status = NoChange
		if broken == 0 {
			r.Checks = append(r.Checks, Check{"go-format", Passed, "all " + scope + " were already formatted"})
		}
		r.Checks = append(r.Checks, Check{"tests", NotRun, "this repair runs no command"})
		return nil
	}
	if err := w.step(ctx); err != nil {
		return err
	}
	dir := filepath.Join(w.Copies, w.Copy)
	patch, err := w.git.diff(ctx, dir)
	if err != nil {
		return err
	}
	if err := write(root, "repair.patch", patch); err != nil {
		return err
	}
	if err := w.step(ctx); err != nil {
		return err
	}
	// Read back what was written; the patch is only as good as these bytes.
	for _, f := range r.Files {
		data, err := root.ReadFile("b/" + f.Path)
		if err != nil || sum(data) != f.After {
			return errors.New("copy changed during the repair")
		}
		if again, err := format.Source(data); err != nil || !bytes.Equal(again, data) {
			return errors.New("formatted file is not stable")
		}
	}
	if broken == 0 {
		r.Checks = append(r.Checks, Check{"go-format", Passed, "all " + scope + " are formatted after the patch"})
	}
	applies := Check{"applies-to-base", Passed, "the patch applies to the base commit"}
	if err := w.git.applies(ctx, dir, r.Task.BaseSHA); err != nil {
		applies.Result, applies.Detail = Failed, "the patch does not apply to the base commit"
	}
	r.Checks = append(r.Checks, applies, Check{"tests", NotRun, "this repair runs no command"})
	// Authority is checked once more, after the last write and before delivery.
	if err := w.check(ctx); err != nil || ctx.Err() != nil {
		return errStopped
	}
	r.Status = Patched
	r.Patch = &Patch{SHA256: sum(patch), Bytes: len(patch)}
	if len(patch) <= maxInlinePatch && utf8.Valid(patch) {
		r.Patch.Text = string(patch)
	} else {
		r.Gaps = append(r.Gaps, "The patch is too long for this report. Read it in the copy on the Host and compare its hash.")
	}
	return nil
}
