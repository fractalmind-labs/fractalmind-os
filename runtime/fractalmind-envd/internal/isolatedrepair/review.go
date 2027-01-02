package isolatedrepair

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// A review checks one patch someone else made (#165). It takes only the patch
// itself and its hash: what the maker said about the patch is not an input.
// The base comes from the reviewer's own clone, and every result is worked out
// again from the tree that the patch gives on it.
const (
	ReviewKind   = "repair_review"
	ReviewSchema = "fractalmind.repair-review.v1"

	// Checks this process can do itself. Any other stays not_run, which keeps
	// the review from passing.
	CheckApplies = "applies"
	CheckScope   = "scope"
	// CheckGoFormat covers every Go file under its paths, not only changed ones.
	CheckGoFormat = GoFormat

	Incomplete = "incomplete"

	maxItems = 16
	// The signed task carries the patch, and a task has at most 16 KiB.
	maxReviewPatch = 12 << 10
	maxNamed       = 20
)

var ReviewChecks = []string{CheckApplies, CheckScope, CheckGoFormat}

type Rule struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
}
type ReviewItem struct {
	ID    string   `json:"id"`
	Check string   `json:"check"`
	Paths []string `json:"paths,omitempty"`
}
type ReviewTask struct {
	Kind        string       `json:"kind"`
	Repository  string       `json:"repository"`
	BaseSHA     string       `json:"base_sha"`
	Version     int          `json:"version"`
	PatchSHA256 string       `json:"patch_sha256"`
	Patch       string       `json:"patch,omitempty"`
	Rule        Rule         `json:"rule"`
	Items       []ReviewItem `json:"items"`
}

func ParseReviewTask(raw string) (ReviewTask, error) {
	var t ReviewTask
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&t); err != nil {
		return t, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return t, errors.New("trailing review task JSON")
	}
	return t, t.Validate()
}

func (t ReviewTask) Validate() error {
	if t.Kind != ReviewKind || !repoName.MatchString(t.Repository) || strings.HasSuffix(t.Repository, "/.") || strings.HasSuffix(t.Repository, "/..") || !commitName.MatchString(t.BaseSHA) || t.Version < 1 || t.Version > 1000 || !ruleName.MatchString(t.Rule.Name) || t.Rule.Version < 1 {
		return errors.New("invalid review task")
	}
	if t.Patch == "" || len(t.Patch) > maxReviewPatch || !utf8.ValidString(t.Patch) || sum([]byte(t.Patch)) != t.PatchSHA256 {
		return errors.New("the patch is missing, too long or not the one named by its hash")
	}
	if len(t.Items) < 1 || len(t.Items) > maxItems {
		return errors.New("a review names 1-16 items")
	}
	seen := map[string]bool{}
	for _, item := range t.Items {
		if !ruleName.MatchString(item.ID) || seen[item.ID] || !ruleName.MatchString(item.Check) || len(item.Paths) > 16 || len(item.Paths) == 0 && (item.Check == CheckScope || item.Check == CheckGoFormat) {
			return errors.New("invalid review item")
		}
		seen[item.ID] = true
		for i, p := range item.Paths {
			if !ValidPath(p) || slices.Contains(item.Paths[:i], p) {
				return ErrBoundary
			}
		}
	}
	if n := len(t.Boundary()); n < 1 || n > 16 {
		return errors.New("a review covers 1-16 paths")
	}
	return nil
}

// Boundary is what a person approves: reading these paths of this repository
// at this commit.
func (t ReviewTask) Boundary() []string {
	out := []string{}
	for _, item := range t.Items {
		for _, p := range item.Paths {
			if place := "github.com/" + t.Repository + "@" + t.BaseSHA + "/" + p; !slices.Contains(out, place) {
				out = append(out, place)
			}
		}
	}
	return out
}

type ItemResult struct {
	ID     string `json:"id"`
	Check  string `json:"check"`
	Result string `json:"result"`
	Detail string `json:"detail"`
	// Files that show a failure, at most 20.
	Files []string `json:"files,omitempty"`
}
type Environment struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	// Go is the version whose formatter was used.
	Go  string `json:"go"`
	Git string `json:"git"`
}
type Review struct {
	Schema string `json:"schema"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// Task without the patch text; its hash stays.
	Task ReviewTask `json:"task"`
	// Tree is Git's own name for the exact content that was checked.
	Tree        string       `json:"tree,omitempty"`
	Changed     []string     `json:"changed"`
	Items       []ItemResult `json:"items"`
	Environment Environment  `json:"environment"`
	Gaps        []string     `json:"gaps"`
	Used        uint64       `json:"tool_calls_used"`
	StartedAt   time.Time    `json:"started_at"`
	EndedAt     time.Time    `json:"ended_at"`
}

var errPatchInvalid = errors.New("patch_unreadable")

// ReviewPatch writes only to a scratch directory that it removes again. The
// same task gives the same result, so a repeat does no harm.
func ReviewPatch(ctx context.Context, p Policy, t ReviewTask, check func(context.Context) error) (Review, error) {
	if err := t.Validate(); err != nil {
		return Review{}, err
	}
	if p.MaxCalls == 0 || check == nil {
		return Review{}, ErrBoundary
	}
	r := Review{Schema: ReviewSchema, Task: t, Changed: []string{}, Items: []ItemResult{}, Gaps: []string{}, StartedAt: time.Now().UTC(), Environment: Environment{OS: runtime.GOOS, Arch: runtime.GOARCH, Go: runtime.Version()}}
	r.Task.Patch = ""
	git, err := newGitReader(p.Source)
	if err != nil {
		return Review{}, err
	}
	if err := outside(p.Source, p.Copies); err != nil {
		return Review{}, err
	}
	w := &worker{Policy: p, check: check, git: git}
	err = w.review(ctx, t, &r)
	r.Used = w.used
	r.EndedAt = time.Now().UTC()
	if err != nil {
		// A review that stopped halfway has no verdict to give.
		r.Status, r.Tree, r.Changed, r.Items = Blocked, "", []string{}, []ItemResult{}
		switch {
		case errors.Is(err, errBudget), errors.Is(err, errStopped), errors.Is(err, errMissingCommit), errors.Is(err, errTooLarge):
			r.Reason = err.Error()
		default:
			r.Reason = "operation_unconfirmed"
		}
	}
	return r, nil
}

func (w *worker) review(ctx context.Context, t ReviewTask, r *Review) error {
	if err := w.step(ctx); err != nil {
		return err
	}
	version, err := w.git.command(ctx, w.git.dir, nil, "version").Output()
	if err != nil {
		return err
	}
	r.Environment.Git = strings.TrimPrefix(strings.TrimSpace(string(version)), "git version ")
	scratch, err := os.MkdirTemp(w.Copies, "review-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	if err := w.step(ctx); err != nil {
		return err
	}
	tree, changed, err := w.git.patched(ctx, scratch, t.BaseSHA, []byte(t.Patch))
	applies := ItemResult{Result: Passed, Detail: "the patch applies to the base commit"}
	switch {
	case errors.Is(err, errPatchInvalid):
		applies = ItemResult{Result: Failed, Detail: "the patch does not apply to the base commit"}
	case err != nil:
		return err
	default:
		r.Tree, r.Changed = tree.id, changed.names()
	}
	passed, notRun := true, false
	for _, item := range t.Items {
		if err := w.step(ctx); err != nil {
			return err
		}
		out := ItemResult{Result: NotRun, Detail: "this Host cannot do this check by itself"}
		switch {
		case item.Check == CheckApplies:
			out = applies
		case !slices.Contains(ReviewChecks, item.Check):
		case applies.Result != Passed:
			out.Detail = "the patch does not apply, so this could not be checked"
		case item.Check == CheckScope:
			out = changed.within(item.Paths)
		case item.Check == CheckGoFormat:
			if out, err = tree.formatted(ctx, item.Paths); err != nil {
				return err
			}
		}
		out.ID, out.Check = item.ID, item.Check
		passed = passed && out.Result == Passed
		notRun = notRun || out.Result == NotRun
		r.Items = append(r.Items, out)
	}
	// Authority is checked once more before the verdict is delivered.
	if err := w.check(ctx); err != nil || ctx.Err() != nil {
		return errStopped
	}
	failed := slices.ContainsFunc(r.Items, func(i ItemResult) bool { return i.Result == Failed })
	switch {
	case failed:
		r.Status = Failed
	case notRun:
		r.Status = Incomplete
	case passed:
		r.Status = Passed
	}
	r.Gaps = append(r.Gaps, "No test, build or command of the repository was run.")
	return nil
}

func named(files []string) []string {
	slices.Sort(files)
	return files[:min(len(files), maxNamed)]
}

type change struct{ mode, path string }
type changes []change

func (c changes) names() []string {
	out := make([]string, len(c))
	for i, x := range c {
		out[i] = x.path
	}
	return out
}
func (c changes) within(paths []string) ItemResult {
	var wrong []string
	for _, x := range c {
		// A deletion has mode 000000. Links and submodules are not plain files.
		if !inside(x.path, paths) || x.mode != "100644" && x.mode != "100755" && x.mode != "000000" {
			wrong = append(wrong, x.path)
		}
	}
	if len(wrong) > 0 {
		return ItemResult{Result: Failed, Detail: fmt.Sprintf("%d of %d changed files are outside the allowed paths or are not plain files", len(wrong), len(c)), Files: named(wrong)}
	}
	return ItemResult{Result: Passed, Detail: fmt.Sprintf("all %d changed files are inside the allowed paths", len(c))}
}

// patchedTree reads the objects of the clone and those the patch added.
type patchedTree struct {
	git *gitReader
	id  string
}

func (p patchedTree) formatted(ctx context.Context, paths []string) (ItemResult, error) {
	files, skipped, err := p.git.goFiles(ctx, p.id, paths)
	if err != nil {
		return ItemResult{}, err
	}
	if len(files) == 0 {
		// Nothing to look at proves nothing.
		return ItemResult{Result: NotRun, Detail: "there are no Go files at these paths"}, nil
	}
	var wrong []string
	for _, f := range files {
		if after, err := format.Source(f.body); err != nil || !bytes.Equal(after, f.body) {
			wrong = append(wrong, f.path)
		}
	}
	if len(wrong) > 0 {
		return ItemResult{Result: Failed, Detail: fmt.Sprintf("%d of %d Go files at these paths are not formatted", len(wrong), len(files)), Files: named(wrong)}, nil
	}
	if skipped > 0 {
		return ItemResult{Result: NotRun, Detail: fmt.Sprintf("%d links or special files at these paths were not read", skipped)}, nil
	}
	return ItemResult{Result: Passed, Detail: fmt.Sprintf("all %d Go files at these paths are formatted", len(files))}, nil
}

// patched builds the tree the patch gives on the base commit. New objects and
// the index go to scratch; the clone is only read.
func (g *gitReader) patched(ctx context.Context, scratch, sha string, patch []byte) (patchedTree, changes, error) {
	if out, err := g.command(ctx, g.dir, nil, "cat-file", "-t", sha).Output(); err != nil || strings.TrimSpace(string(out)) != "commit" {
		return patchedTree{}, nil, errMissingCommit
	}
	objects, err := g.command(ctx, g.dir, nil, "rev-parse", "--path-format=absolute", "--git-path", "objects").Output()
	if err != nil {
		return patchedTree{}, nil, err
	}
	added := filepath.Join(scratch, "objects")
	if err := os.Mkdir(added, 0o700); err != nil {
		return patchedTree{}, nil, err
	}
	file := filepath.Join(scratch, "patch")
	if err := os.WriteFile(file, patch, 0o600); err != nil {
		return patchedTree{}, nil, err
	}
	own := &gitReader{g.git, g.dir, []string{"GIT_INDEX_FILE=" + filepath.Join(scratch, "index"), "GIT_OBJECT_DIRECTORY=" + added, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + strings.TrimSpace(string(objects))}}
	if err := own.command(ctx, g.dir, nil, "read-tree", sha).Run(); err != nil {
		return patchedTree{}, nil, err
	}
	if err := own.command(ctx, g.dir, nil, "apply", "--cached", "-p1", "--whitespace=nowarn", file).Run(); err != nil {
		if ctx.Err() != nil {
			return patchedTree{}, nil, errStopped
		}
		return patchedTree{}, nil, errPatchInvalid
	}
	out, err := own.command(ctx, g.dir, nil, "write-tree").Output()
	id := strings.TrimSpace(string(out))
	if err != nil || !commitName.MatchString(id) {
		return patchedTree{}, nil, errors.New("the patched tree could not be written")
	}
	rows, err := own.command(ctx, g.dir, nil, "diff-tree", "-r", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", sha, id).Output()
	if err != nil {
		return patchedTree{}, nil, err
	}
	parts := strings.Split(strings.TrimSuffix(string(rows), "\x00"), "\x00")
	var list changes
	for i := 0; i+1 < len(parts); i += 2 {
		f := strings.Fields(parts[i])
		if len(f) != 5 || !utf8.ValidString(parts[i+1]) {
			return patchedTree{}, nil, errors.New("unexpected difference listing")
		}
		list = append(list, change{f[1], parts[i+1]})
	}
	if len(list) == 0 {
		return patchedTree{}, nil, errPatchInvalid
	}
	if len(list) > maxChanged {
		return patchedTree{}, nil, errTooLarge
	}
	return patchedTree{own, id}, list, nil
}
