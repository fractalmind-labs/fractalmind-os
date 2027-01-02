package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/ciwait"
)

type ciWaitResponse struct {
	Status  string          `json:"status"`
	Rule    *ciwait.Rule    `json:"rule,omitempty"`
	Rules   []ciwait.Rule   `json:"rules,omitempty"`
	Preview *ciwait.Preview `json:"preview,omitempty"`
	Same    bool            `json:"same,omitempty"`
	Matched int             `json:"matched,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// handleCIWaits serves /api/v1/ci-waits and, below it, preview, stop, retry,
// report and event. A web page cannot use it: it sends an Origin.
func (s *Server) handleCIWaits(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, message string) {
		writeJSON(w, code, ciWaitResponse{Status: "error", Error: message})
	}
	switch {
	case !isLoopbackRequest(r):
		fail(http.StatusForbidden, "the CI wait API is restricted to loopback clients")
		return
	case strings.TrimSpace(r.Header.Get("Origin")) != "":
		fail(http.StatusForbidden, "the CI wait API rejects Origin requests")
		return
	case s.ciWaits == nil:
		fail(http.StatusServiceUnavailable, "CI waits are not set up; see ciWait in the configuration")
		return
	}
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/ci-waits"), "/")
	if r.Method == http.MethodGet && action == "" {
		writeJSON(w, http.StatusOK, ciWaitResponse{Status: "ok", Rules: s.ciWaits.List(strings.TrimSpace(r.URL.Query().Get("agent")))})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		fail(http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(http.StatusUnsupportedMediaType, "the CI wait API requires Content-Type: application/json")
		return
	}
	read := func(out any) bool {
		decoder := json.NewDecoder(io.LimitReader(r.Body, 64*1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(out) != nil {
			fail(http.StatusBadRequest, "invalid JSON payload")
			return false
		}
		return true
	}
	done := func(rule ciwait.Rule, err error) {
		switch {
		case errors.Is(err, ciwait.ErrNotFound):
			fail(http.StatusNotFound, err.Error())
		case err != nil:
			fail(http.StatusConflict, s.redact(err.Error()))
		default:
			writeJSON(w, http.StatusOK, ciWaitResponse{Status: "ok", Rule: &rule})
		}
	}
	switch action {
	case "", "preview":
		var spec ciwait.Spec
		if !read(&spec) {
			return
		}
		if _, ok := s.config.Agents[strings.TrimSpace(spec.Agent)]; !ok {
			fail(http.StatusBadRequest, "agent is not configured")
			return
		}
		if action == "preview" {
			preview, err := s.ciWaits.Preview(r.Context(), spec)
			if err != nil {
				fail(http.StatusBadRequest, s.redact(err.Error()))
				return
			}
			writeJSON(w, http.StatusOK, ciWaitResponse{Status: "ok", Preview: &preview})
			return
		}
		rule, same, err := s.ciWaits.Add(r.Context(), spec)
		if err != nil {
			fail(http.StatusBadRequest, s.redact(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, ciWaitResponse{Status: "ok", Rule: &rule, Same: same})
	case "stop":
		var body struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		}
		if read(&body) {
			done(s.ciWaits.StopRule(body.ID, body.Reason))
		}
	case "retry":
		var body struct {
			ID      string `json:"id"`
			Attempt int    `json:"attempt"`
		}
		if read(&body) {
			done(s.ciWaits.Retry(body.ID, body.Attempt))
		}
	case "report":
		var body struct {
			Wake string `json:"wake"`
			ciwait.Usage
		}
		if read(&body) {
			done(s.ciWaits.Report(body.Wake, body.Usage))
		}
	case "event":
		var body struct {
			Repository string `json:"repository"`
			RunID      int64  `json:"run_id"`
		}
		if read(&body) {
			writeJSON(w, http.StatusOK, ciWaitResponse{Status: "ok", Matched: s.ciWaits.Notice(body.Repository, body.RunID)})
		}
	default:
		fail(http.StatusNotFound, "no such CI wait action")
	}
}
