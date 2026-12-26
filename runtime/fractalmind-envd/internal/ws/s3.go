package ws

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/gorilla/websocket"
)

// SetS3 configures the optional endpoint before Connect.
func (c *Client) SetS3(cfg s3app.Config) { c.s3 = cfg }

func (c *Client) openS3(conn *websocket.Conn) *s3app.App {
	if c.s3.Role == "" {
		return nil
	}
	u, e := url.Parse(c.url)
	c.mu.Lock()
	registered := c.registered == conn
	c.mu.Unlock()
	if e != nil || u.Scheme != "wss" || c.signer == nil || !s3app.ValidHost(c.expectedCoordAddr) || c.resolveEndpoint != nil || c.validateConnection != nil || !registered {
		log.Print("[s3] disabled: pinned, registered WSS session required")
		return nil
	}
	app, err := s3app.Open(c.s3, c.signer.Address(), func(frame []byte) error {
		if !LockS3(&c.mu) {
			return errors.New("busy")
		}
		defer c.mu.Unlock()
		if c.conn != conn || c.ctx.Err() != nil {
			return errors.New("session closed")
		}
		raw, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		// A failed WebSocket write leaves the writer unusable even if reads
		// still succeed. Retire only this session so Connect re-registers
		// and starts a fresh app. Never retry the operation.
		if err := WriteS3(conn, raw); err != nil {
			conn.Close()
			return err
		}
		return nil
	})
	if err != nil {
		log.Print("[s3] disabled: endpoint unavailable")
		return nil
	}
	conn.SetReadLimit(1 << 20)
	return app
}

// DecodeS3 bounds the encoded payload before decoding. The envelope contains
// exactly one base64 string, never a peer name, URL or unbounded byte array.
func DecodeS3(raw json.RawMessage) []byte {
	if len(raw) < 2 || len(raw) > base64.StdEncoding.EncodedLen(s3app.MaxFrame)+2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return nil
	}
	b, err := base64.StdEncoding.Strict().DecodeString(string(raw[1 : len(raw)-1]))
	if err != nil || len(b) < 40 || len(b) > s3app.MaxFrame {
		return nil
	}
	return b
}

// WriteS3 requires the connection's ordinary writer lock.
func WriteS3(conn *websocket.Conn, raw json.RawMessage) error {
	if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	defer conn.SetWriteDeadline(time.Time{})
	return conn.WriteJSON(Message{Type: s3app.FrameType, Payload: raw})
}

// LockS3 bounds contention with a control writer. Call only from an app
// goroutine. The control read loop never waits for the application.
func LockS3(mu *sync.Mutex) bool {
	deadline := time.Now().Add(100 * time.Millisecond)
	for !mu.TryLock() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
	return true
}
