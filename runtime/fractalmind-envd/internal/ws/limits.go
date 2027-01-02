package ws

import (
	"encoding/json"
	"errors"
	"net/url"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
)

const (
	ControlLimit = 1 << 20
	ResultLimit  = 2 << 20
)

// EncodeControl counts the newline included by Gorilla WriteJSON.
func EncodeControl(msg Message, large bool) ([]byte, error) {
	b, e := json.Marshal(msg)
	if e != nil {
		return nil, e
	}
	limit := ControlLimit
	if large && msg.Type == "command_result" {
		limit = ResultLimit
	}
	if len(b)+1 > limit {
		return nil, errors.New("control message exceeds limit, not sent")
	}
	return append(b, '\n'), nil
}

// The worker and coordinator opt in independently using pinned addresses.
func (c *Client) EnableLargeResults(address string) bool {
	u, e := url.Parse(c.url)
	if e != nil || u.Scheme != "wss" || u.Host == "" || !s3app.ValidHost(address) || c.signer == nil || c.signer.Address() != address || !s3app.ValidHost(c.expectedCoordAddr) || c.expectedCoordAddr == address || c.resolveEndpoint != nil || c.validateConnection != nil {
		return false
	}
	c.largeResults = true
	return true
}

func encodeResult(msg Message, large bool) ([]byte, error) {
	data, e := EncodeControl(msg, large)
	if e == nil {
		return data, nil
	}
	var req struct {
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(msg.Payload, &req) != nil || req.RequestID == "" || len(req.RequestID) > 64 {
		return nil, e
	}
	msg.Payload, e = json.Marshal(map[string]any{"request_id": req.RequestID, "result": map[string]any{"success": false, "error": "response too large, execution outcome unknown; verify before any retry"}})
	if e != nil {
		return nil, e
	}
	return EncodeControl(msg, false)
}
