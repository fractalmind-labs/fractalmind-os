package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
)

type routeResponse struct {
	Status  string                    `json:"status"`
	Routes  []router.AgentRouteStatus `json:"routes,omitempty"`
	Route   *router.AgentRouteStatus  `json:"route,omitempty"`
	Switch  *router.SwitchResult      `json:"switch,omitempty"`
	Handoff *router.HandoffRecord     `json:"handoff,omitempty"`
	Error   string                    `json:"error,omitempty"`
}

func (s *Server) checkRouteAPIRequest(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopbackRequest(r) {
		writeJSON(w, http.StatusForbidden, routeResponse{Status: "error", Error: "route API is restricted to loopback clients"})
		return false
	}
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		writeJSON(w, http.StatusForbidden, routeResponse{Status: "error", Error: "route API rejects Origin requests"})
		return false
	}
	if s.router == nil {
		writeJSON(w, http.StatusServiceUnavailable, routeResponse{Status: "error", Error: "router unavailable"})
		return false
	}
	return true
}

func (s *Server) handleRoutes(w http.ResponseWriter, r *http.Request) {
	if !s.checkRouteAPIRequest(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, routeResponse{Status: "error", Error: "method not allowed"})
		return
	}
	agent := strings.TrimSpace(r.URL.Query().Get("agent"))
	routes, err := s.router.RouteStatus(r.Context(), agent)
	if err != nil {
		writeJSON(w, http.StatusNotFound, routeResponse{Status: "error", Error: s.redact(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, routeResponse{Status: "ok", Routes: routes})
}

func (s *Server) handleRouteSwitch(w http.ResponseWriter, r *http.Request) {
	if !s.checkRouteAPIRequest(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, routeResponse{Status: "error", Error: "method not allowed"})
		return
	}
	var req router.SwitchRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 64*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, routeResponse{Status: "error", Error: "invalid JSON payload"})
		return
	}
	if strings.TrimSpace(req.Agent) == "" || strings.TrimSpace(req.Backend) == "" {
		writeJSON(w, http.StatusBadRequest, routeResponse{Status: "error", Error: "agent and backend are required"})
		return
	}
	res, err := s.router.SwitchBackend(r.Context(), req)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "not configured") {
			code = http.StatusNotFound
		}
		writeJSON(w, code, routeResponse{Status: "error", Error: s.redact(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, routeResponse{Status: "ok", Route: &res.Route, Switch: &res})
}

func (s *Server) handleRouteCooldown(w http.ResponseWriter, r *http.Request) {
	if !s.checkRouteAPIRequest(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, routeResponse{Status: "error", Error: "method not allowed"})
		return
	}
	var req router.CooldownRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 64*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, routeResponse{Status: "error", Error: "invalid JSON payload"})
		return
	}
	if strings.TrimSpace(req.Agent) == "" || strings.TrimSpace(req.Backend) == "" {
		writeJSON(w, http.StatusBadRequest, routeResponse{Status: "error", Error: "agent and backend are required"})
		return
	}
	res, err := s.router.SetBackendCooldown(r.Context(), req)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "not configured") {
			code = http.StatusNotFound
		}
		writeJSON(w, code, routeResponse{Status: "error", Error: s.redact(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, routeResponse{Status: "ok", Route: &res.Route, Switch: &res})
}

func (s *Server) handleRouteHandoff(w http.ResponseWriter, r *http.Request) {
	if !s.checkRouteAPIRequest(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, routeResponse{Status: "error", Error: "method not allowed"})
		return
	}
	agent := strings.TrimSpace(r.URL.Query().Get("agent"))
	if agent == "" {
		writeJSON(w, http.StatusBadRequest, routeResponse{Status: "error", Error: "agent query parameter is required"})
		return
	}
	rec, err := s.router.LatestHandoff(agent)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "not configured") {
			code = http.StatusNotFound
		}
		writeJSON(w, code, routeResponse{Status: "error", Error: s.redact(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, routeResponse{Status: "ok", Handoff: rec})
}
