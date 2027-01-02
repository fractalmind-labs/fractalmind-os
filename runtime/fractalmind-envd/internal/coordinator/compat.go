package coordinator

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/wsauth"
)

var (
	errIdentity = errors.New("invalid management identity")
	errEnvelope = errors.New("invalid management envelope")
	legacyName  = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}$")
)

type managementPolicy struct {
	address, name string
	large         map[string]bool
}

// ConfigureManagement is called once, after authentication and S3 setup,
// before the first connection. Neither option grants admission.
func (s *Server) ConfigureManagement(address, name string, large []string) error {
	m := s.manager
	if m.policy != nil || s.listener != nil || s.deviceRead != nil || s.upgrader.EnableCompression || m.signer == nil || m.workerAuthority != nil || m.observationAuthority != nil || len(large) > 3 {
		return errIdentity
	}
	valid := func(id string) bool {
		return s3app.ValidHost(id) && id != m.signer.Address() && wsauth.AddressAllowed(id, m.allowedSigners)
	}
	if address != "" || name != "" {
		if !valid(address) || m.s3Pair[address] != "" || !legacyName.MatchString(name) || strings.HasPrefix(strings.ToLower(name), "0x") {
			return errIdentity
		}
	} else if len(large) == 0 {
		return errIdentity
	}
	p := &managementPolicy{address: address, name: name, large: map[string]bool{}}
	for _, id := range large {
		if !valid(id) || p.large[id] {
			return errIdentity
		}
		p.large[id] = true
	}
	m.policy = p
	return nil
}

// Extract only the required fields, preserving absence vs JSON null. Reject
// duplicate keys, including case variants accepted by encoding/json.
func fields(raw []byte, strict bool, names ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return nil, errEnvelope
	}
	out := make(map[string]json.RawMessage, len(names))
	for d.More() {
		tok, e := d.Token()
		k, ok := tok.(string)
		if e != nil || !ok {
			return nil, errEnvelope
		}
		found := false
		for _, n := range names {
			if strings.EqualFold(n, k) {
				if n != k || out[n] != nil {
					return nil, errEnvelope
				}
				found = true
				break
			}
		}
		if strict && !found {
			return nil, errEnvelope
		}
		var data json.RawMessage
		if d.Decode(&data) != nil {
			return nil, errEnvelope
		}
		if found {
			out[k] = data
		}
	}
	if _, e := d.Token(); e != nil || len(out) != len(names) {
		return nil, errEnvelope
	}
	if _, e := d.Token(); e != io.EOF {
		return nil, errEnvelope
	}
	return out, nil
}

func (m *Manager) normalizeIdentity(c *nodeConn, raw []byte, id *string, hostname string) error {
	p := m.policy
	if p == nil || p.address == "" {
		return nil
	}
	if c.address != p.address {
		if hostname == p.name || hostname == p.address {
			return errIdentity
		}
		return nil
	}
	if hostname != p.name || (*id != "" && *id != c.address) {
		return errIdentity
	}
	f, e := fields(raw, false, "host_id", "hostname")
	if e != nil || f["host_id"][0] != '"' || f["hostname"][0] != '"' {
		return errIdentity
	}
	*id = c.address
	return nil
}

func (m *Manager) registered(id string, c *nodeConn) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return id == c.address && m.nodes[id] != nil && m.nodes[id].conn == c
}

func (p *pendingCommand) current(c *nodeConn) bool {
	return p != nil && p.conn == c && (p.deadline.IsZero() || time.Now().Before(p.deadline))
}

// Only an outstanding command on this exact connection can use extra space.
// Leave the result opaque until correlation succeeds. handleMessage rechecks
// the deadline and consumes the pending entry under the lock.
func (m *Manager) readManagement(id string, c *nodeConn, msg *ws.Message) error {
	if m.policy == nil || !m.policy.large[c.address] {
		return c.ws.ReadJSON(msg)
	}
	limit := ws.ControlLimit
	if m.registered(id, c) {
		limit = ws.ResultLimit
	}
	c.ws.SetReadLimit(int64(limit))
	// Idle workers may be quiet. Bound the remainder once a frame starts.
	_, r, e := c.ws.NextReader()
	if e != nil {
		return e
	}
	if e = c.ws.SetReadDeadline(time.Now().Add(10 * time.Second)); e != nil {
		return e
	}
	raw, e := io.ReadAll(io.LimitReader(r, int64(limit+1)))
	if e != nil {
		return e
	}
	if e = c.ws.SetReadDeadline(time.Time{}); e != nil {
		return e
	}
	if len(raw) > limit {
		return errEnvelope
	}
	if len(raw) <= ws.ControlLimit {
		return json.Unmarshal(raw, msg)
	}
	return m.largeResult(c, raw, msg)
}

func (m *Manager) largeResult(c *nodeConn, raw []byte, msg *ws.Message) error {
	f, e := fields(raw, true, "type", "payload")
	if e != nil || json.Unmarshal(f["type"], &msg.Type) != nil || msg.Type != "command_result" {
		return errEnvelope
	}
	body, e := fields(f["payload"], true, "request_id", "result")
	var request string
	if e != nil || len(body["request_id"]) > 64 || json.Unmarshal(body["request_id"], &request) != nil || body["result"][0] != '{' {
		return errEnvelope
	}
	m.mu.RLock()
	ok := m.pendingCommands[request].current(c)
	m.mu.RUnlock()
	if !ok {
		return errEnvelope
	}
	msg.Payload = f["payload"]
	return nil
}
