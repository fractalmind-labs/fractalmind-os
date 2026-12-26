package coordinator

import (
	"encoding/json"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
)

// EnableS3 configures one exact pair before Start. Chain-managed deployments
// require a separate authorization policy and cannot use this legacy option.
func (s *Server) EnableS3(c s3app.Config) bool {
	if c.Role != "coordinator" || !c.ValidPair() || s.manager.signer == nil || s.manager.workerAuthority != nil {
		return false
	}
	s.manager.s3Pair = map[string]string{c.Client: c.Store, c.Store: c.Client}
	return true
}

func (m *Manager) currentPeer(id string, src *nodeConn) *nodeConn {
	other, ok := m.s3Pair[id]
	if !ok || m.signer == nil || m.workerAuthority != nil || src.address != id {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	from, to := m.nodes[id], m.nodes[other]
	if from == nil || from.conn != src || to == nil || to.conn == nil || to.conn.address != other {
		return nil
	}
	return to.conn
}

// One pending frame per destination accommodates the next message arriving
// just as the previous WriteJSON finishes. No queue survives a reconnect.
type s3Delivery struct {
	id  string
	src *nodeConn
	raw json.RawMessage
}

func (m *Manager) forwardS3(id string, src *nodeConn, raw json.RawMessage) {
	dst := m.currentPeer(id, src)
	if dst == nil {
		return
	}
	select {
	case dst.s3Queue <- s3Delivery{id, src, raw}:
	default:
	}
}

func (m *Manager) writeS3(dst *nodeConn, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case d := <-dst.s3Queue:
			if ws.DecodeS3(d.raw) == nil || !ws.LockS3(&dst.writeMu) {
				continue
			}
			var err error
			if m.currentPeer(d.id, d.src) == dst {
				err = ws.WriteS3(dst.ws, d.raw)
			}
			dst.writeMu.Unlock()
			if err != nil {
				dst.Close()
				return
			}
		}
	}
}
