package coordinator

import (
	"encoding/json"
	"log"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
)

// EnableS3 configures one exact pair before Start. Chain-managed deployments
// require a separate authorization policy and cannot use this legacy option.
func (s *Server) EnableS3(c s3app.Config) bool {
	if s.manager.policy != nil || c.Role != "coordinator" || !c.ValidPair() || s.manager.signer == nil || s.manager.workerAuthority != nil {
		return false
	}
	s.manager.s3Client = c.Client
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

// A delayed result can arrive just before the new challenge on a
// reconnected client. Keep both in order, never across connections.
func (m *Manager) initS3Queue(dst *nodeConn) {
	capacity := 1
	if dst.address == m.s3Client {
		capacity = 2
	}
	dst.s3Queue = make(chan s3Delivery, capacity)
}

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
		dst.s3Overflow.Store(true)
	}
}

func (m *Manager) writeS3(dst *nodeConn, done <-chan struct{}) {
	warned := false
	for {
		select {
		case <-done:
			return
		case d := <-dst.s3Queue:
			// Report once from the writer so logging cannot stall control reads.
			if !warned && dst.s3Overflow.Load() {
				warned = true
				log.Print("[s3] delivery queue full, dropped application frame")
			}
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
