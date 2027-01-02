// Package cidiagnosis reads one failed GitHub Actions run of an allowed
// repository and reports what its own records show (#155). It can only GET a
// fixed set of addresses: it has no way to run repository code, re-run a job,
// comment or write, and it treats everything it reads as data.
package cidiagnosis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ErrBoundary    = errors.New("request exceeds the diagnosis boundary")
	ErrBudget      = errors.New("read budget exhausted")
	ErrStopped     = errors.New("diagnosis stopped or expired")
	ErrNoAccess    = errors.New("repository or run is not readable with this credential")
	ErrExpired     = errors.New("log is no longer kept by GitHub")
	ErrRateLimited = errors.New("GitHub rate limit reached")
	ErrTooLarge    = errors.New("record exceeds the read limit")
	ErrUnavailable = errors.New("GitHub did not answer")
)

const (
	maxJSON = 4 << 20
	maxLog  = 32 << 20
)

var (
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	shaPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// The only paths below a repository that are ever requested.
	readable = regexp.MustCompile(`^(pulls/[0-9]+(/files|/commits)?|commits/[0-9a-f]{40}|actions/runs|actions/runs/[0-9]+|actions/runs/[0-9]+/attempts/[0-9]+(/jobs)?|actions/jobs/[0-9]+/logs)$`)
)

// ValidRepository reports whether name is an unambiguous owner/repo.
func ValidRepository(name string) bool {
	if !repoPattern.MatchString(name) {
		return false
	}
	repo := name[strings.IndexByte(name, '/')+1:]
	return repo != "." && repo != ".."
}

// Reader is pinned to one repository for one diagnosis.
type Reader struct {
	base       *url.URL
	repository string
	token      string
	http       *http.Client
	check      func(context.Context) error
	deadline   time.Time
	maxCalls   uint64
	used       uint64
	logHost    func(*url.URL) bool
}

// Policy comes from the Host and the signed agreement, never from a page, a
// log or a model.
type Policy struct {
	Repository string
	// Repositories the Host's owner allowed this credential to read.
	Allowed  []string
	Token    string
	Deadline time.Time
	MaxCalls uint64
	// Tests answer requests without a network; nil is the usual transport.
	Transport http.RoundTripper
}

func NewReader(policy Policy, check func(context.Context) error) (*Reader, error) {
	allowed := false
	for _, name := range policy.Allowed {
		allowed = allowed || strings.EqualFold(name, policy.Repository)
	}
	if !ValidRepository(policy.Repository) || !allowed {
		return nil, ErrBoundary
	}
	if check == nil || policy.Deadline.IsZero() || !time.Now().Before(policy.Deadline) || policy.MaxCalls == 0 || policy.MaxCalls > 1000 || strings.ContainsAny(policy.Token, "\r\n") {
		return nil, fmt.Errorf("current authority, finite deadline and 1-1000 reads are required")
	}
	base, _ := url.Parse("https://api.github.com/")
	return &Reader{base: base, repository: policy.Repository, token: policy.Token, check: check, deadline: policy.Deadline, maxCalls: policy.MaxCalls, logHost: githubLogHost,
		http: &http.Client{Transport: policy.Transport, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Used counts requests sent, including failed ones.
func (r *Reader) Used() uint64 { return r.used }

// githubLogHost: job logs are served from GitHub's blob storage.
func githubLogHost(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") && net.ParseIP(host) == nil &&
		(strings.HasSuffix(host, ".blob.core.windows.net") || strings.HasSuffix(host, ".actions.githubusercontent.com"))
}

func (r *Reader) request(ctx context.Context, address *url.URL, credential bool) (*http.Response, error) {
	if err := ctx.Err(); err != nil || !time.Now().Before(r.deadline) {
		return nil, ErrStopped
	}
	// Revocation and stop are read again before every request.
	if err := r.check(ctx); err != nil {
		return nil, err
	}
	if r.used >= r.maxCalls {
		return nil, ErrBudget
	}
	r.used++
	ctx, cancel := context.WithDeadline(ctx, r.deadline)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		cancel()
		return nil, ErrBoundary
	}
	req.Header.Set("User-Agent", "fractalmind-envd")
	if credential {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if r.token != "" {
			req.Header.Set("Authorization", "Bearer "+r.token)
		}
	}
	res, err := r.http.Do(req)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, ErrStopped
		}
		// The transport error can carry a signed log address.
		return nil, ErrUnavailable
	}
	res.Body = &cancelBody{res.Body, cancel}
	return res, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error { defer b.cancel(); return b.ReadCloser.Close() }

func status(res *http.Response) error {
	switch {
	case res.StatusCode == http.StatusOK:
		return nil
	case res.StatusCode == http.StatusTooManyRequests, res.StatusCode == http.StatusForbidden && res.Header.Get("x-ratelimit-remaining") == "0":
		return ErrRateLimited
	case res.StatusCode == http.StatusGone:
		return ErrExpired
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden, res.StatusCode == http.StatusNotFound:
		return ErrNoAccess
	default:
		return ErrUnavailable
	}
}
func body(res *http.Response, limit int64) ([]byte, error) {
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, ErrUnavailable
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}
func (r *Reader) address(path string, query url.Values) (*url.URL, error) {
	if !readable.MatchString(path) {
		return nil, ErrBoundary
	}
	address := r.base.JoinPath("repos", r.repository, path)
	address.RawQuery = query.Encode()
	return address, nil
}
func (r *Reader) get(ctx context.Context, path string, query url.Values, out any) error {
	address, err := r.address(path, query)
	if err != nil {
		return err
	}
	res, err := r.request(ctx, address, true)
	if err != nil {
		return err
	}
	if err := status(res); err != nil {
		res.Body.Close()
		return err
	}
	data, err := body(res, maxJSON)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, out) != nil {
		return ErrUnavailable
	}
	return nil
}

// log follows GitHub's one redirect to its log storage, without the credential.
func (r *Reader) log(ctx context.Context, job int64) ([]byte, error) {
	address, err := r.address(fmt.Sprintf("actions/jobs/%d/logs", job), nil)
	if err != nil {
		return nil, err
	}
	res, err := r.request(ctx, address, true)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusFound || res.StatusCode == http.StatusTemporaryRedirect {
		next, err := res.Location()
		res.Body.Close()
		if err != nil || !r.logHost(next) {
			return nil, ErrBoundary
		}
		if res, err = r.request(ctx, next, false); err != nil {
			return nil, err
		}
	}
	if err := status(res); err != nil {
		res.Body.Close()
		// A run that is readable but whose log is not there has lost it.
		if errors.Is(err, ErrNoAccess) && res.StatusCode == http.StatusNotFound {
			return nil, ErrExpired
		}
		return nil, err
	}
	return body(res, maxLog)
}
