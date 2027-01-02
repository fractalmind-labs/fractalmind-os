package sponsor

import (
	"encoding/json"
	"log"
	"net/http"

	internalSui "github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/sui"
)

var httpStatus = map[string]int{
	CodeInvalidRequest:   http.StatusBadRequest,
	CodeNotAllowed:       http.StatusForbidden,
	CodeQuotaExhausted:   http.StatusTooManyRequests,
	CodeNoFunds:          http.StatusServiceUnavailable,
	CodeChainUnavailable: http.StatusServiceUnavailable,
	CodeNotBuilt:         http.StatusBadGateway,
}

// Handler serves POST /sponsor for workers, GET /status for the App and
// GET /health for a process supervisor.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sponsor", func(w http.ResponseWriter, r *http.Request) {
		var req internalSui.SponsorRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		decoder.UseNumber()
		if err := decoder.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, internalSui.SponsorErrorResponse{Error: "invalid request body", Code: CodeInvalidRequest})
			return
		}
		resp, err := s.HandleRequest(r.Context(), req)
		if err != nil {
			code := CodeOf(err)
			status, ok := httpStatus[code]
			if !ok {
				status = http.StatusInternalServerError
			}
			writeJSON(w, status, internalSui.SponsorErrorResponse{Error: err.Error(), Code: code})
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		// Nothing here is private: the wallet is public on chain and no cookie or
		// origin gives any authority. Only this route can be read by other origins.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, s.Status(r.Context()))
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("[sponsor] write response: %v", err)
	}
}
