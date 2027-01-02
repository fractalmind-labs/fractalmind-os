package cidiagnosis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const Schema = "fractalmind.ci-diagnosis.v1"

// Task is the signed request. RunID, Attempt, HeadSHA and JobID pin what the
// report must be about; a record of anything else is refused, not substituted.
type Task struct {
	Kind        string   `json:"kind"`
	Repository  string   `json:"repository"`
	PullRequest int      `json:"pull_request"`
	HeadSHA     string   `json:"head_sha,omitempty"`
	RunID       int64    `json:"run_id,omitempty"`
	Attempt     int      `json:"attempt,omitempty"`
	JobID       int64    `json:"job_id,omitempty"`
	Checks      []string `json:"checks,omitempty"`
}

const TaskKind = "diagnose_ci_run"

func ParseTask(raw string) (Task, error) {
	var task Task
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&task); err != nil {
		return task, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return task, fmt.Errorf("trailing task JSON")
	}
	return task, task.Validate()
}
func (t Task) Validate() error {
	if t.Kind != TaskKind || !ValidRepository(t.Repository) || t.PullRequest < 1 || t.RunID < 0 || t.JobID < 0 || t.Attempt < 0 || t.Attempt > 1000 || t.Attempt > 0 && t.RunID == 0 || t.JobID > 0 && t.RunID == 0 || t.HeadSHA != "" && !shaPattern.MatchString(t.HeadSHA) || len(t.Checks) > 16 {
		return ErrBoundary
	}
	for _, name := range t.Checks {
		if strings.TrimSpace(name) == "" || len(name) > 200 {
			return ErrBoundary
		}
	}
	return nil
}

// Status of a report. "located" means the records name a failing step and the
// line where it failed; it never means the cause is proven.
const (
	Located      = "located"
	Insufficient = "insufficient"
	NoFailure    = "no_failure"
	Blocked      = "blocked"
)

type Identity struct {
	Repository  string `json:"repository"`
	PullRequest int    `json:"pull_request"`
	// PRHead is the PR's newest commit when this was read.
	PRHead  string `json:"pr_head_sha"`
	RunHead string `json:"run_head_sha"`
	// Checked is the commit the job checked out, from its own log.
	Checked string `json:"checked_sha,omitempty"`
	// "merge_of_run_head": GitHub's test merge of the branch and its base.
	Relation      string `json:"checked_relation"`
	BaseSHA       string `json:"base_sha,omitempty"`
	Workflow      string `json:"workflow"`
	WorkflowPath  string `json:"workflow_path"`
	Event         string `json:"event"`
	RunID         int64  `json:"run_id"`
	Attempt       int    `json:"attempt"`
	LatestAttempt int    `json:"latest_attempt"`
	JobID         int64  `json:"job_id,omitempty"`
	// Current: the newest commit and the newest attempt.
	Current bool `json:"current"`
}
type Failure struct {
	Job         string    `json:"job"`
	StepNumber  int       `json:"step_number,omitempty"`
	Step        string    `json:"step,omitempty"`
	CompletedAt time.Time `json:"completed_at"`
}
type Evidence struct {
	ID      string `json:"id"`
	JobID   int64  `json:"job_id"`
	LogHash string `json:"log_sha256"`
	// 1-based lines of the whole job log.
	FromLine int      `json:"from_line"`
	ToLine   int      `json:"to_line"`
	Lines    []string `json:"lines"`
	Removed  int      `json:"removed_secrets,omitempty"`
}
type File struct {
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	InPR     *bool  `json:"changed_in_pr"`
	Evidence string `json:"evidence"`
}

// Cause is only ever a lead. Nothing in this package can prove one.
type Cause struct {
	Kind      string   `json:"kind"`
	Statement string   `json:"statement"`
	Proven    bool     `json:"proven"`
	Evidence  []string `json:"evidence"`
}
type ModelNote struct {
	Text         string `json:"text"`
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Verified     bool   `json:"verified"`
}
type Report struct {
	Schema   string     `json:"schema"`
	Status   string     `json:"status"`
	Reason   string     `json:"reason,omitempty"`
	Recovery string     `json:"recovery,omitempty"`
	Identity Identity   `json:"identity"`
	Failure  *Failure   `json:"failure,omitempty"`
	Others   []string   `json:"other_failures,omitempty"`
	Summary  []string   `json:"summary_jobs,omitempty"`
	Evidence []Evidence `json:"evidence"`
	Files    []File     `json:"files"`
	// Why Files is empty or how far it can be trusted.
	FilesNote string     `json:"files_note,omitempty"`
	Causes    []Cause    `json:"possible_causes"`
	ToVerify  []string   `json:"to_verify"`
	Gaps      []string   `json:"gaps"`
	Model     *ModelNote `json:"model_note,omitempty"`
	Used      uint64     `json:"tool_calls_used"`
	// When the records were read, for judging freshness.
	ObservedAt time.Time `json:"observed_at"`
}

var recovery = map[string]string{
	"boundary_denied":     "Name a repository the Host owner allowed and the agreement covers.",
	"budget_exhausted":    "Approve a larger read budget and start again.",
	"stopped":             "The task was stopped, revoked or expired. Renew the agreement to continue.",
	"no_access":           "Give the Host's credential read access to this repository's code, pull requests and Actions.",
	"log_expired":         "GitHub no longer keeps this log. Re-run the workflow on GitHub, then diagnose the new attempt.",
	"rate_limited":        "Wait for GitHub's limit to reset, then start again.",
	"too_large":           "The log exceeds the read limit. Open it on GitHub.",
	"unavailable":         "GitHub did not answer. Try again later; nothing was changed.",
	"run_not_in_pr":       "This run is not of a commit in the pull request. Choose one of its own runs.",
	"wrong_commit":        "The run is for another commit than the one asked about. Choose the run again.",
	"job_not_in_attempt":  "This job belongs to another attempt of the run. Choose a job of the attempt asked about.",
	"attempt_superseded":  "A newer attempt exists. Diagnose it to judge the current state.",
	"run_not_finished":    "Wait for the run to finish.",
	"no_run":              "No finished Actions run was found for this commit. Check that Actions ran for it.",
	"no_matching_failure": "None of the chosen checks failed in this run. Choose a failing one.",
}

func reason(err error) string {
	switch {
	case errors.Is(err, ErrBoundary):
		return "boundary_denied"
	case errors.Is(err, ErrBudget):
		return "budget_exhausted"
	case errors.Is(err, ErrNoAccess):
		return "no_access"
	case errors.Is(err, ErrExpired):
		return "log_expired"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrTooLarge):
		return "too_large"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	default:
		// Includes every refusal of the current authority.
		return "stopped"
	}
}

type pull struct {
	Number int `json:"number"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
}
type run struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Event      string    `json:"event"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	HeadSHA    string    `json:"head_sha"`
	Attempt    int       `json:"run_attempt"`
	CreatedAt  time.Time `json:"created_at"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}
type step struct {
	Number      int       `json:"number"`
	Name        string    `json:"name"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
}
type job struct {
	ID          int64     `json:"id"`
	RunID       int64     `json:"run_id"`
	Attempt     int       `json:"run_attempt"`
	HeadSHA     string    `json:"head_sha"`
	Name        string    `json:"name"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
	Steps       []step    `json:"steps"`
}

func (j job) failedStep() *step {
	for i := range j.Steps {
		if j.Steps[i].Conclusion == "failure" {
			return &j.Steps[i]
		}
	}
	return nil
}

var summaryWords = regexp.MustCompile(`(?i)\b(result|summary|status|gate|required|conclusion|all[ -](jobs|checks|green)|(any|other|every) jobs?)\b`)

// summaries are jobs that only repeat other jobs' failures: they start after
// every other failure has ended and say so in their name or failing step.
func summaries(failed []job) map[int64]bool {
	out := map[int64]bool{}
	for _, j := range failed {
		s := j.failedStep()
		if len(failed) < 2 || !summaryWords.MatchString(j.Name) && (s == nil || !summaryWords.MatchString(s.Name)) {
			continue
		}
		last := true
		for _, other := range failed {
			last = last && (other.ID == j.ID || !j.StartedAt.Before(other.CompletedAt))
		}
		out[j.ID] = last
	}
	return out
}

// Diagnose reads the records of one failed run and reports what they show.
func Diagnose(ctx context.Context, r *Reader, task Task) Report {
	report := Report{Schema: Schema, Status: Insufficient, Evidence: []Evidence{}, Files: []File{}, Causes: []Cause{}, ToVerify: []string{}, Gaps: []string{},
		Identity: Identity{Repository: task.Repository, PullRequest: task.PullRequest, Relation: "unknown"}, ObservedAt: time.Now().UTC()}
	stop := func(status, why string) Report {
		report.Status, report.Reason, report.Recovery = status, why, recovery[why]
		report.Used = r.Used()
		return report
	}
	if err := task.Validate(); err != nil || !strings.EqualFold(task.Repository, r.repository) {
		return stop(Blocked, "boundary_denied")
	}
	id := &report.Identity

	var pr pull
	if err := r.get(ctx, fmt.Sprintf("pulls/%d", task.PullRequest), nil, &pr); err != nil {
		return stop(Blocked, reason(err))
	}
	// A renamed or transferred repository is not the approved one.
	if pr.Number != task.PullRequest || !shaPattern.MatchString(pr.Head.SHA) || !strings.EqualFold(pr.Base.Repo.FullName, task.Repository) {
		return stop(Blocked, "boundary_denied")
	}
	id.PRHead = pr.Head.SHA

	// Which run.
	runID, latest := task.RunID, run{}
	if runID == 0 {
		sha := task.HeadSHA
		if sha == "" {
			sha = pr.Head.SHA
		}
		var list struct {
			Runs []run `json:"workflow_runs"`
		}
		if err := r.get(ctx, "actions/runs", url.Values{"head_sha": {sha}, "per_page": {"100"}}, &list); err != nil {
			return stop(Blocked, reason(err))
		}
		finished, running, others := 0, 0, 0
		var chosen *run
		for i := range list.Runs {
			w := &list.Runs[i]
			if w.HeadSHA != sha || !strings.HasPrefix(w.Event, "pull_request") && w.Event != "push" {
				continue
			}
			if w.Status != "completed" {
				running++
				continue
			}
			finished++
			if w.Conclusion != "failure" && w.Conclusion != "timed_out" && w.Conclusion != "startup_failure" {
				continue
			}
			if chosen != nil {
				others++
			}
			if chosen == nil || w.CreatedAt.Before(chosen.CreatedAt) {
				chosen = w
			}
		}
		id.RunHead = sha
		id.Current = sha == pr.Head.SHA
		switch {
		case chosen != nil:
			runID, latest = chosen.ID, *chosen
			if others > 0 {
				report.Gaps = append(report.Gaps, fmt.Sprintf("%d more workflow runs of this commit also failed; this report covers the earliest.", others))
			}
		case running > 0:
			return stop(Insufficient, "run_not_finished")
		case finished > 0:
			return stop(NoFailure, "")
		default:
			return stop(Insufficient, "no_run")
		}
	} else if err := r.get(ctx, fmt.Sprintf("actions/runs/%d", runID), nil, &latest); err != nil {
		return stop(Blocked, reason(err))
	}
	attempt := task.Attempt
	if attempt == 0 {
		attempt = latest.Attempt
	}
	w := latest
	if attempt != latest.Attempt {
		if err := r.get(ctx, fmt.Sprintf("actions/runs/%d/attempts/%d", runID, attempt), nil, &w); err != nil {
			return stop(Blocked, reason(err))
		}
	}
	if w.ID != runID || w.Attempt != attempt || !shaPattern.MatchString(w.HeadSHA) || !strings.EqualFold(w.Repository.FullName, task.Repository) {
		return stop(Blocked, "boundary_denied")
	}
	id.RunHead, id.Workflow, id.WorkflowPath, id.Event, id.RunID, id.Attempt, id.LatestAttempt = w.HeadSHA, w.Name, w.Path, w.Event, runID, attempt, latest.Attempt
	id.Current = w.HeadSHA == pr.Head.SHA && attempt == latest.Attempt
	if task.HeadSHA != "" && task.HeadSHA != w.HeadSHA {
		return stop(Blocked, "wrong_commit")
	}
	if w.HeadSHA != pr.Head.SHA {
		in, err := r.commitInPull(ctx, task.PullRequest, w.HeadSHA)
		if err != nil {
			return stop(Blocked, reason(err))
		}
		if !in {
			return stop(Blocked, "run_not_in_pr")
		}
		report.Gaps = append(report.Gaps, "The pull request has newer commits. This run says nothing about them.")
	}
	if attempt != latest.Attempt {
		report.Gaps = append(report.Gaps, fmt.Sprintf("Attempt %d is older than attempt %d of the same run.", attempt, latest.Attempt))
	}
	if w.Status != "completed" {
		return stop(Insufficient, "run_not_finished")
	}

	// Which job and step.
	jobs, err := r.jobs(ctx, runID, attempt)
	if err != nil {
		return stop(Blocked, reason(err))
	}
	var failed []job
	known := false
	for _, j := range jobs {
		if j.RunID != runID || j.Attempt != attempt || j.HeadSHA != w.HeadSHA {
			continue // carried over from another attempt: not this attempt's evidence
		}
		known = known || j.ID == task.JobID
		if j.Conclusion == "failure" || j.Conclusion == "timed_out" {
			failed = append(failed, j)
		}
	}
	if task.JobID != 0 && !known {
		return stop(Blocked, "job_not_in_attempt")
	}
	if len(failed) == 0 {
		if w.Conclusion == "success" || w.Conclusion == "neutral" || w.Conclusion == "skipped" {
			return stop(NoFailure, "")
		}
		report.Gaps = append(report.Gaps, fmt.Sprintf("The run ended as %q but no job of this attempt is recorded as failed.", w.Conclusion))
		return stop(Insufficient, "no_matching_failure")
	}
	repeat := summaries(failed)
	sort.SliceStable(failed, func(a, b int) bool { return failed[a].CompletedAt.Before(failed[b].CompletedAt) })
	var real []job
	for _, j := range failed {
		if repeat[j.ID] {
			name, _ := Clean(j.Name)
			report.Summary = append(report.Summary, name)
		} else {
			real = append(real, j)
		}
	}
	if len(real) == 0 {
		real = failed
	}
	candidates := real
	if task.JobID != 0 || len(task.Checks) > 0 {
		candidates = nil
		for _, j := range real {
			if j.ID == task.JobID || task.JobID == 0 && slices.Contains(task.Checks, j.Name) {
				candidates = append(candidates, j)
			}
		}
		// A chosen summary job points at the failures it repeats.
		if candidates == nil {
			for _, j := range failed {
				if repeat[j.ID] && (j.ID == task.JobID || slices.Contains(task.Checks, j.Name)) {
					candidates = real
				}
			}
		}
		if candidates == nil {
			return stop(Insufficient, "no_matching_failure")
		}
	}
	first := candidates[0]
	for _, j := range real {
		if j.ID != first.ID {
			name, _ := Clean(j.Name)
			report.Others = append(report.Others, name)
		}
	}
	id.JobID = first.ID
	name, _ := Clean(first.Name)
	report.Failure = &Failure{Job: name, CompletedAt: first.CompletedAt}
	failing := first.failedStep()
	if failing != nil {
		report.Failure.StepNumber = failing.Number
		report.Failure.Step, _ = Clean(failing.Name)
	} else {
		report.Gaps = append(report.Gaps, "GitHub records no failing step for this job.")
	}

	// What the step's own log says.
	raw, err := r.log(ctx, first.ID)
	if err != nil {
		why := reason(err)
		report.Gaps = append(report.Gaps, "The job log was not read, so only the job and step are known. The cause cannot be determined from a step name.")
		if why == "log_expired" || why == "too_large" || why == "unavailable" {
			return stop(Insufficient, why)
		}
		return stop(Blocked, why)
	}
	lines := splitLog(raw)
	sum := sha256.Sum256(raw)
	found := locate(lines, failing)
	for i, span := range found.spans {
		e := Evidence{ID: fmt.Sprintf("e%d", i+1), JobID: first.ID, LogHash: hex.EncodeToString(sum[:]), FromLine: span[0] + 1, ToLine: span[1] + 1}
		for _, l := range lines[span[0] : span[1]+1] {
			clean, n := Clean(l.text)
			e.Lines = append(e.Lines, clean)
			e.Removed += n
		}
		report.Evidence = append(report.Evidence, e)
	}
	r.relate(ctx, lines, id, &report)
	r.files(ctx, task, id, &report)
	explain(&report, found)
	if !id.Current {
		report.ToVerify = append(report.ToVerify, "Whether the newest commit and attempt still fail the same way.")
	}
	status := Insufficient
	if found.specific {
		status = Located
	} else {
		report.Gaps = append(report.Gaps, "The step's log has no line that names what failed, only that it ended with an error.")
	}
	// Authority may have ended while reading; such a report is not delivered.
	if err := r.check(ctx); err != nil {
		report.Evidence, report.Files, report.Causes = []Evidence{}, []File{}, []Cause{}
		return stop(Blocked, "stopped")
	}
	return stop(status, "")
}

func (r *Reader) commitInPull(ctx context.Context, number int, sha string) (bool, error) {
	// GitHub lists at most 250 commits of a pull request.
	for page := 1; page <= 3; page++ {
		var commits []struct {
			SHA string `json:"sha"`
		}
		if err := r.get(ctx, fmt.Sprintf("pulls/%d/commits", number), url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}, &commits); err != nil {
			return false, err
		}
		for _, c := range commits {
			if c.SHA == sha {
				return true, nil
			}
		}
		if len(commits) < 100 {
			break
		}
	}
	return false, nil
}
func (r *Reader) jobs(ctx context.Context, runID int64, attempt int) ([]job, error) {
	var all []job
	for page := 1; page <= 10; page++ {
		var list struct {
			Total int   `json:"total_count"`
			Jobs  []job `json:"jobs"`
		}
		if err := r.get(ctx, fmt.Sprintf("actions/runs/%d/attempts/%d/jobs", runID, attempt), url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}, &list); err != nil {
			return nil, err
		}
		all = append(all, list.Jobs...)
		if len(list.Jobs) < 100 || len(all) >= list.Total {
			break
		}
	}
	return all, nil
}

var checkedOut = regexp.MustCompile(`^'?([0-9a-f]{40})'?$`)

// relate says which commit was really tested and how it relates to the branch.
func (r *Reader) relate(ctx context.Context, lines []logLine, id *Identity, report *Report) {
	for i, l := range lines {
		if strings.Contains(l.text, "git log -1 --format=") && i+1 < len(lines) {
			if m := checkedOut.FindStringSubmatch(strings.TrimSpace(lines[i+1].text)); m != nil {
				id.Checked = m[1]
			}
			break
		}
	}
	switch id.Checked {
	case "":
		report.Gaps = append(report.Gaps, "The log does not show which commit was checked out.")
		return
	case id.RunHead:
		id.Relation = "run_head"
		return
	}
	var commit struct {
		SHA     string `json:"sha"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	if err := r.get(ctx, "commits/"+id.Checked, nil, &commit); err == nil && commit.SHA == id.Checked && len(commit.Parents) == 2 {
		for i, parent := range commit.Parents {
			if parent.SHA == id.RunHead {
				id.Relation, id.BaseSHA = "merge_of_run_head", commit.Parents[1-i].SHA
				return
			}
		}
	}
	report.Gaps = append(report.Gaps, "The tested commit differs from the branch commit and GitHub did not show how they relate.")
}

var filePath = regexp.MustCompile(`(?:^|[\s('"=\[])((?:[\w.@-]+/)*[\w.@-]+\.(?:go|tsx?|jsx?|mjs|cjs|py|rs|move|json|toml|ya?ml|md|sh|kt|swift|css|html|java|rb|c|h|cc|cpp))(?::([0-9]{1,6}))?\b`)

// files names source files the evidence mentions and whether the PR changes
// them. It does not claim that a changed file is the cause.
func (r *Reader) files(ctx context.Context, task Task, id *Identity, report *Report) {
	seen := map[string]bool{}
	for _, e := range report.Evidence {
		for _, l := range e.Lines {
			for _, m := range filePath.FindAllStringSubmatch(l, -1) {
				if len(report.Files) == 12 || seen[m[1]] || strings.Contains(m[1], "..") {
					continue
				}
				seen[m[1]] = true
				line, _ := strconv.Atoi(m[2])
				report.Files = append(report.Files, File{Path: m[1], Line: line, Evidence: e.ID})
			}
		}
	}
	if len(report.Files) == 0 {
		report.FilesNote = "The evidence names no source file."
		return
	}
	if id.RunHead != id.PRHead {
		report.FilesNote = "The pull request has moved on, so its current file list was not compared."
		return
	}
	var changed []string
	for page := 1; page <= 3; page++ {
		var list []struct {
			Name string `json:"filename"`
		}
		if err := r.get(ctx, fmt.Sprintf("pulls/%d/files", task.PullRequest), url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}, &list); err != nil {
			report.FilesNote = "The pull request's file list was not read."
			return
		}
		for _, f := range list {
			changed = append(changed, f.Name)
		}
		if len(list) < 100 {
			break
		}
	}
	for i := range report.Files {
		in := false
		for _, name := range changed {
			in = in || name == report.Files[i].Path || strings.HasSuffix(name, "/"+report.Files[i].Path)
		}
		report.Files[i].InPR = &in
	}
}

// Prompt is everything a model may see: cleaned evidence lines and record
// identities, never the whole log, a credential or an address to open.
func (r Report) Prompt() string {
	type part struct {
		Failure  *Failure   `json:"failure"`
		Evidence []Evidence `json:"evidence"`
		Files    []File     `json:"files"`
		Gaps     []string   `json:"gaps"`
	}
	data, _ := json.Marshal(part{r.Failure, r.Evidence, r.Files, r.Gaps})
	return string(data)
}

// Stopped is the report of a diagnosis whose authority ended.
func Stopped(task Task, used uint64) Report {
	return Report{Schema: Schema, Status: Blocked, Reason: "stopped", Recovery: recovery["stopped"], Evidence: []Evidence{}, Files: []File{}, Causes: []Cause{}, ToVerify: []string{}, Gaps: []string{}, Used: used, ObservedAt: time.Now().UTC(),
		Identity: Identity{Repository: task.Repository, PullRequest: task.PullRequest, Relation: "unknown"}}
}

// CleanText applies Clean to every line of a model's text.
func CleanText(text string) string {
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i], _ = Clean(lines[i])
	}
	return strings.Join(lines, "\n")
}
