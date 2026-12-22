package gateway

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/monitor"
)

type monitorResponse struct {
	Status   string            `json:"status"`
	Monitor  *monitor.Monitor  `json:"monitor,omitempty"`
	Monitors []monitor.Monitor `json:"monitors,omitempty"`
	Error    string            `json:"error,omitempty"`
}

type monitorActionRequest struct {
	Agent  string `json:"agent"`
	Name   string `json:"name"`
	Action string `json:"action"`
}

// handleMonitors is deliberately stricter than the older local APIs. A local
// web page can POST to loopback without a CORS preflight, and monitor creation
// executes a command, so both reads and writes require an owner-only bearer.
func (s *Server) handleMonitors(w http.ResponseWriter, r *http.Request) {
	if !s.config.Monitors.Enabled {
		writeJSON(w, http.StatusServiceUnavailable, monitorResponse{Status: "error", Error: "monitors are disabled; set monitors.enabled: true"})
		return
	}
	if !isLoopbackRequest(r) {
		writeJSON(w, http.StatusForbidden, monitorResponse{Status: "error", Error: "monitor API is restricted to loopback clients"})
		return
	}
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		writeJSON(w, http.StatusForbidden, monitorResponse{Status: "error", Error: "monitor API rejects Origin requests"})
		return
	}
	if !s.monitorAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, monitorResponse{Status: "error", Error: "monitor API requires Authorization: Bearer token"})
		return
	}
	if r.Method != http.MethodGet && !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, monitorResponse{Status: "error", Error: "monitor API requires Content-Type: application/json"})
		return
	}
	if s.monitorStore == nil {
		writeJSON(w, http.StatusServiceUnavailable, monitorResponse{Status: "error", Error: "monitor scheduler is not running"})
		return
	}
	switch r.Method {
	case http.MethodPost:
		var spec monitor.Spec
		if !decodeMonitorJSON(r, &spec) {
			writeJSON(w, http.StatusBadRequest, monitorResponse{Status: "error", Error: "invalid JSON payload"})
			return
		}
		if _, ok := s.config.Agents[strings.TrimSpace(spec.Agent)]; !ok {
			writeJSON(w, http.StatusBadRequest, monitorResponse{Status: "error", Error: "agent is not configured"})
			return
		}
		m, err := monitor.ValidateSpec(spec, time.Now())
		if err == nil {
			m.Argv, err = monitor.ResolveArgv(m.Argv, m.Cwd, m.Path)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, monitorResponse{Status: "error", Error: err.Error()})
			return
		}
		if spec.Replace && s.monitors != nil {
			// Suppress the old definition before replacing its durable record, and
			// wait for its process group so it cannot overlap the new command.
			if err := s.monitors.StopMonitorWait(r.Context(), m.Agent, m.Name); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, monitorResponse{Status: "error", Error: "stop existing monitor: " + err.Error()})
				return
			}
		}
		m, err = s.monitorStore.Put(m, spec.Replace)
		if err != nil {
			if spec.Replace && s.monitors != nil {
				// A failed replacement must not leave the previous durable
				// definition permanently suppressed.
				if previous, getErr := s.monitorStore.Get(spec.Agent, spec.Name); getErr == nil {
					s.monitors.Activate(previous)
				}
			}
			status := http.StatusBadRequest
			if errors.Is(err, monitor.ErrExists) {
				status = http.StatusConflict
			}
			writeJSON(w, status, monitorResponse{Status: "error", Error: err.Error()})
			return
		}
		if s.monitors != nil {
			s.monitors.Activate(m)
		}
		writeJSON(w, http.StatusOK, monitorResponse{Status: "ok", Monitor: &m})
	case http.MethodGet:
		agent, name := strings.TrimSpace(r.URL.Query().Get("agent")), strings.TrimSpace(r.URL.Query().Get("name"))
		if name != "" {
			m, err := s.monitorStore.Get(agent, name)
			if err != nil {
				writeJSON(w, http.StatusNotFound, monitorResponse{Status: "error", Error: err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, monitorResponse{Status: "ok", Monitor: &m})
			return
		}
		all := strings.EqualFold(r.URL.Query().Get("all"), "true")
		writeJSON(w, http.StatusOK, monitorResponse{Status: "ok", Monitors: s.monitorStore.ListSummary(agent, all)})
	case http.MethodPatch:
		var request monitorActionRequest
		if !decodeMonitorJSON(r, &request) {
			writeJSON(w, http.StatusBadRequest, monitorResponse{Status: "error", Error: "invalid JSON payload"})
			return
		}
		var m monitor.Monitor
		var err error
		switch strings.ToLower(strings.TrimSpace(request.Action)) {
		case "pause":
			m, err = s.monitorStore.Update(request.Agent, request.Name, func(x *monitor.Monitor) error { x.Status = monitor.StatusPaused; return nil })
			if err == nil && s.monitors != nil {
				s.monitors.StopMonitor(m.Agent, m.Name)
			}
		case "resume":
			m, err = s.monitorStore.Resume(request.Agent, request.Name, time.Now())
			if err == nil && s.monitors != nil {
				s.monitors.Activate(m)
			}
		default:
			writeJSON(w, http.StatusBadRequest, monitorResponse{Status: "error", Error: "action must be pause or resume"})
			return
		}
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, monitor.ErrNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, monitorResponse{Status: "error", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, monitorResponse{Status: "ok", Monitor: &m})
	case http.MethodDelete:
		var request monitorActionRequest
		if !decodeMonitorJSON(r, &request) {
			writeJSON(w, http.StatusBadRequest, monitorResponse{Status: "error", Error: "invalid JSON payload"})
			return
		}
		m, err := s.monitorStore.Update(request.Agent, request.Name, func(x *monitor.Monitor) error {
			x.Status = monitor.StatusStopped
			x.Pending, x.PendingID, x.PendingKind, x.PendingOutput, x.PendingHash = "", "", "", "", ""
			x.Queued = nil
			return nil
		})
		if err == nil && s.monitors != nil {
			s.monitors.StopMonitor(m.Agent, m.Name)
		}
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, monitor.ErrNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, monitorResponse{Status: "error", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, monitorResponse{Status: "ok", Monitor: &m})
	default:
		w.Header().Set("Allow", "GET, POST, PATCH, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, monitorResponse{Status: "error", Error: "method not allowed"})
	}
}

func decodeMonitorJSON(r *http.Request, dest any) bool {
	d := json.NewDecoder(io.LimitReader(r.Body, 128<<10))
	d.DisallowUnknownFields()
	return d.Decode(dest) == nil
}
func (s *Server) monitorAuthorized(r *http.Request) bool {
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	token, err := hex.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil {
		return false
	}
	return len(token) == len(s.monitorToken) && subtle.ConstantTimeCompare(token, s.monitorToken) == 1
}
