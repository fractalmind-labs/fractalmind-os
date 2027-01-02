package ciwait

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Run is what GitHub says about a run's newest attempt.
type Run struct {
	ID         int64
	Attempt    int
	HeadSHA    string
	Completed  bool
	Conclusion string
}

// Source reads CI runs. Whoever reports an event, this is what is believed.
type Source interface {
	Run(ctx context.Context, repository string, id int64) (Run, error)
	// Failures lists failed runs of a pull request's current commit.
	Failures(ctx context.Context, repository string, pull int) ([]Run, error)
}

// RateError says when GitHub will answer again.
type RateError struct{ Until time.Time }

func (e *RateError) Error() string { return "GitHub's request limit is reached" }

// ErrRunGone means GitHub no longer has the run, or it is not visible.
var ErrRunGone = errors.New("the run was not found, or this computer may not read it")

// GitHub reads api.github.com. It writes nothing and follows no redirect.
type GitHub struct {
	base   string
	token  string
	client *http.Client
	now    func() time.Time
}

// NewGitHub uses token only when it is set; public repositories need none.
func NewGitHub(token string) *GitHub {
	return &GitHub{base: "https://api.github.com", token: strings.TrimSpace(token), now: time.Now, client: &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (g *GitHub) get(ctx context.Context, path string, query url.Values, out any) error {
	address := g.base + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "fractalbot-ci-wait")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	res, err := g.client.Do(req)
	if err != nil {
		return errors.New("GitHub could not be reached")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return ErrRunGone
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusForbidden && (res.Header.Get("X-RateLimit-Remaining") == "0" || res.Header.Get("Retry-After") != ""):
		until := g.now().Add(5 * time.Minute)
		if seconds, err := strconv.ParseInt(res.Header.Get("Retry-After"), 10, 64); err == nil && seconds > 0 && seconds < 86400 {
			until = g.now().Add(time.Duration(seconds) * time.Second)
		} else if reset, err := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > 0 {
			if at := time.Unix(reset, 0); at.After(until) && at.Before(g.now().Add(2*time.Hour)) {
				until = at
			}
		}
		return &RateError{Until: until}
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

type apiRun struct {
	ID         int64  `json:"id"`
	RunAttempt int    `json:"run_attempt"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// conclusions are GitHub's. Another word is not passed on to an agent.
var conclusions = map[string]bool{"success": true, "failure": true, "cancelled": true, "timed_out": true, "skipped": true, "neutral": true, "action_required": true, "stale": true, "startup_failure": true}

func (a apiRun) run(repository string) (Run, error) {
	if a.ID <= 0 || a.RunAttempt <= 0 || !commitPattern.MatchString(a.HeadSHA) || !strings.EqualFold(a.Repository.FullName, repository) {
		return Run{}, errors.New("GitHub's answer is not about this run")
	}
	r := Run{ID: a.ID, Attempt: a.RunAttempt, HeadSHA: a.HeadSHA, Completed: a.Status == "completed"}
	if r.Completed {
		if r.Conclusion = a.Conclusion; !conclusions[r.Conclusion] {
			r.Conclusion = "unknown"
		}
	}
	return r, nil
}

// Run reads one run.
func (g *GitHub) Run(ctx context.Context, repository string, id int64) (Run, error) {
	var a apiRun
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/actions/runs/%d", repository, id), nil, &a); err != nil {
		return Run{}, err
	}
	r, err := a.run(repository)
	if err == nil && r.ID != id {
		err = errors.New("GitHub's answer is not about this run")
	}
	return r, err
}

// Failures reads the failed runs of a pull request's newest commit.
func (g *GitHub) Failures(ctx context.Context, repository string, pull int) ([]Run, error) {
	var pr struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/pulls/%d", repository, pull), nil, &pr); err != nil {
		return nil, err
	}
	if !commitPattern.MatchString(pr.Head.SHA) {
		return nil, errors.New("GitHub's answer names no commit")
	}
	var page struct {
		Runs []apiRun `json:"workflow_runs"`
	}
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/actions/runs", repository), url.Values{"head_sha": {pr.Head.SHA}, "status": {"failure"}, "per_page": {"20"}}, &page); err != nil {
		return nil, err
	}
	var out []Run
	for _, a := range page.Runs {
		if r, err := a.run(repository); err == nil && r.HeadSHA == pr.Head.SHA && r.Completed {
			out = append(out, r)
		}
	}
	return out, nil
}

// Goal is the chain's answer about the task a wait belongs to.
type Goal struct {
	ID               string `json:"okr"`
	AgreementVersion string `json:"agreement_version"`
	Allowed          bool   `json:"allowed"`
	Reason           string `json:"reason"`
	ManagedAgent     string `json:"managed_agent"`
	InstanceID       string `json:"instance_id"`
	Runtime          string `json:"runtime"`
	BudgetAsset      string `json:"budget_asset"`
	BudgetLimit      string `json:"budget_limit"`
	BudgetSpent      string `json:"budget_spent"`
	BudgetReserved   string `json:"budget_reserved"`
	ExpiresAtMS      int64  `json:"expires_at_ms"`
	CheckedAtMS      int64  `json:"checked_at_ms"`
}

// Authority says whether new work for a goal may start now. An error is no
// answer: nothing is delivered on one.
type Authority interface {
	Goal(ctx context.Context, id string, agreement uint64) (Goal, error)
}

// Envd asks the Host's own read-only check.
type Envd struct{ Command, Config string }

// Goal runs envd goal-check.
func (e Envd) Goal(ctx context.Context, id string, agreement uint64) (Goal, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Command, "goal-check", "-config", e.Config, "-okr", id, "-agreement", strconv.FormatUint(agreement, 10))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return Goal{}, errors.New("the goal could not be checked: " + line(stderr.String()))
	}
	var g Goal
	if err := json.Unmarshal(stdout.Bytes(), &g); err != nil || g.ID != id || g.CheckedAtMS <= 0 || g.Allowed != (g.Reason == "") {
		return Goal{}, errors.New("the goal check gave no usable answer")
	}
	return g, nil
}

func line(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}
