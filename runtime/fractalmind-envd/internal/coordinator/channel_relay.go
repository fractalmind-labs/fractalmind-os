package coordinator

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/channelhost"
)

// ChannelCommand carries sealed channel credentials and link codes to a Host.
const ChannelCommand = "channel"

// handleChannel passes a managing device's message on. The Coordinator cannot
// read the credentials, and cannot put others in their place: the Host takes
// only what the chain has the hash of. Nothing here is logged.
func (s *Server) handleChannel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.deviceRead == nil {
		// A bearer token is not a device that may manage Hosts.
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "device_proof_required"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, channelhost.MaxRequest+1))
	if err != nil || len(body) > channelhost.MaxRequest || !json.Valid(body) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	result, err := s.manager.SendCommand(r.PathValue("id"), ChannelCommand, "", string(body))
	if err != nil {
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "no_answer"})
		return
	}
	writeJSON(w, http.StatusOK, result["reply"])
}
