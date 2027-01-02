package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentdirectory"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agentrequest"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
)

// AgentRequestCommand is the control-channel command that carries a request to
// the Host of the asked Agent.
const AgentRequestCommand = "agent_request"

// AgentLinkChain is the chain the relay reads on every call. It keeps no copy.
type AgentLinkChain interface {
	agentdirectory.LinkReader
	ReadLiveAgentRequest(context.Context, string) (nodecommand.AgentRequest, nodecommand.AgentLink, error)
}

type agentRelay struct {
	gate      *agentrequest.Gate
	chain     AgentLinkChain
	directory *agentdirectory.Directory
}

// SetAgentRelay lets admitted Hosts list, choose and reach Agents for their own
// Agents. Without the worker authority there is no way to prove a Host, so the
// relay then stays closed.
func (s *Server) SetAgentRelay(scope agentrequest.Scope, chain AgentLinkChain) error {
	gate, err := agentrequest.NewGate(scope)
	if err != nil {
		return err
	}
	if chain == nil || s.manager.workerAuthority == nil || s.manager.observationAuthority == nil {
		return fmt.Errorf("the Agent relay needs the chain, admitted Hosts and signed observations")
	}
	s.agentRelay = &agentRelay{gate: gate, chain: chain, directory: agentdirectory.New(scope.OrganizationID, chain, s.manager.Presence)}
	return nil
}

func observedInstances(payload *heartbeat.Payload) (map[string]bool, bool) {
	out, complete := map[string]bool{}, false
	if d := payload.NativeDiscovery; d != nil {
		complete = d.State == "complete"
		for _, instance := range d.Instances {
			out[instance.InstanceID] = instance.State != "dead"
		}
	}
	return out, complete
}

// Presence reports what this Coordinator saw itself. It starts as unknown, so a
// restart never turns "I have not looked yet" into "offline".
func (m *Manager) Presence(hostAddress, instanceID string) agentdirectory.Presence {
	m.mu.RLock()
	defer m.mu.RUnlock()
	node, ok := m.nodes[hostAddress]
	if !ok {
		if seen, known := m.lastSeen[hostAddress]; known {
			return agentdirectory.Presence{State: agentdirectory.Offline, ObservedAtMS: seen.UnixMilli()}
		}
		return agentdirectory.Presence{State: agentdirectory.Unknown}
	}
	if node.LastHeartbeat == nil || node.HostObservation == nil {
		return agentdirectory.Presence{State: agentdirectory.Unknown}
	}
	at := node.LastHeartbeat.UnixMilli()
	if heartbeat.Stale(*node.HostObservation, time.Now().UnixMilli()) {
		return agentdirectory.Presence{State: agentdirectory.Unknown, ObservedAtMS: at}
	}
	if node.instances[instanceID] {
		return agentdirectory.Presence{State: agentdirectory.Online, ObservedAtMS: at}
	}
	if node.scanCompleted {
		return agentdirectory.Presence{State: agentdirectory.Offline, ObservedAtMS: at}
	}
	return agentdirectory.Presence{State: agentdirectory.Unknown, ObservedAtMS: at}
}

func relayError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (s *Server) handleAgentRelay(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.agentRelay == nil {
		relayError(w, http.StatusNotFound, "agent_relay_disabled")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2*agentrequest.MaxBody+1))
	var packet agentrequest.Packet
	if err != nil || len(raw) > 2*agentrequest.MaxBody || agentrequest.Decode(raw, &packet) != nil {
		relayError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	kind := r.PathValue("kind")
	public, err := s.agentRelay.gate.Open(r.Context(), packet, kind)
	if err != nil {
		relayError(w, http.StatusForbidden, "host_proof_rejected")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	// A key that once was admitted is not enough: read its membership now.
	if err = s.manager.workerAuthority(ctx, packet.Proof.HostAddress, public); err != nil {
		relayError(w, http.StatusForbidden, "host_not_admitted")
		return
	}
	caller := agentdirectory.Caller{HostAddress: packet.Proof.HostAddress, ManagedAgentID: packet.Proof.AgentID}
	switch kind {
	case agentrequest.KindList:
		s.relayList(ctx, w, caller)
	case agentrequest.KindSelect:
		s.relaySelect(ctx, w, caller, packet.Body)
	case agentrequest.KindDeliver:
		s.relayDeliver(ctx, w, caller, packet.Body)
	default:
		relayError(w, http.StatusNotFound, "unknown_request")
	}
}

func (s *Server) relayList(ctx context.Context, w http.ResponseWriter, caller agentdirectory.Caller) {
	listing, err := s.agentRelay.directory.List(ctx, caller)
	if err != nil {
		relayError(w, http.StatusServiceUnavailable, "directory_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (s *Server) relaySelect(ctx context.Context, w http.ResponseWriter, caller agentdirectory.Caller, body string) {
	var ask agentrequest.SelectBody
	if agentrequest.Decode([]byte(body), &ask) != nil || (ask.Role == "") == (ask.AgentID == "") {
		relayError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var link nodecommand.AgentLink
	var selection agentdirectory.Selection
	var err error
	if ask.AgentID != "" {
		link, selection, err = s.agentRelay.directory.Named(ctx, caller, ask.AgentID, ask.Action, uint64(ask.Calls))
	} else {
		link, selection, err = s.agentRelay.directory.ByRole(ctx, caller, ask.Role, ask.Action, uint64(ask.Calls))
	}
	switch {
	case errors.Is(err, agentdirectory.ErrNotListed):
		relayError(w, http.StatusNotFound, "not_listed")
	case errors.Is(err, agentdirectory.ErrUnreachable):
		relayError(w, http.StatusConflict, "unreachable")
	case errors.Is(err, agentdirectory.ErrNoneOnline):
		relayError(w, http.StatusConflict, "none_online")
	case err != nil:
		relayError(w, http.StatusServiceUnavailable, "directory_unavailable")
	default:
		writeJSON(w, http.StatusOK, agentrequest.SelectReply{LinkID: link.ID, Selection: selection})
	}
}

// relayDeliver forwards the text of a request that is on the chain. The target
// Host checks all of it again; this only keeps the channel to those with a
// current link.
func (s *Server) relayDeliver(ctx context.Context, w http.ResponseWriter, caller agentdirectory.Caller, body string) {
	var deliver agentrequest.DeliverBody
	if agentrequest.Decode([]byte(body), &deliver) != nil {
		relayError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	request, _, err := s.agentRelay.chain.ReadLiveAgentRequest(ctx, deliver.RequestID)
	if nodecommand.CodeOf(err) == nodecommand.CodeReplay {
		// It already ended. Only its Host still holds the answer; it gives the
		// same one again and runs nothing.
		if reader, ok := s.agentRelay.chain.(interface {
			ReadAgentRequest(context.Context, string) (nodecommand.AgentRequest, error)
		}); ok {
			request, err = reader.ReadAgentRequest(ctx, deliver.RequestID)
		}
	}
	if err != nil {
		if code := nodecommand.CodeOf(err); code != "" {
			relayError(w, http.StatusForbidden, string(code))
			return
		}
		relayError(w, http.StatusServiceUnavailable, "chain_unavailable")
		return
	}
	if request.FromHost != caller.HostAddress || request.FromAgentID != caller.ManagedAgentID || request.Check(deliver.Body) != nil {
		relayError(w, http.StatusForbidden, "not_your_request")
		return
	}
	args, err := json.Marshal(deliver)
	if err != nil {
		relayError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	result, err := s.manager.SendCommand(request.ToHost, AgentRequestCommand, "", string(args))
	if err != nil {
		// Never say which Host or why: the caller only needs to know that the
		// chain request is still the truth about what happened.
		relayError(w, http.StatusGatewayTimeout, "no_answer")
		return
	}
	writeJSON(w, http.StatusOK, result["reply"])
}
