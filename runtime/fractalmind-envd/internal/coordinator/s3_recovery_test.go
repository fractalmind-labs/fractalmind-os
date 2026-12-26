package coordinator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
)

// Hold a single large write on a pipe with no reader. All inbound traffic
// still arrives from the real TLS peer. Only the WebSocket deadline can
// unblock the write, just as when the peer stops draining its receive buffer.
type slowLink struct {
	net.Conn
	f        *s3Fixture
	deadline atomic.Pointer[time.Time]
}

// Limit delivery on the receiving side independently of writer backpressure.
func (c *slowLink) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.f.slowRead.Load() && n > 0 {
		time.Sleep(time.Second * time.Duration(n) / (80 << 10))
	}
	return n, err
}

func (c *slowLink) SetWriteDeadline(d time.Time) error {
	c.deadline.Store(&d)
	return c.Conn.SetWriteDeadline(d)
}
func (c *slowLink) Write(b []byte) (int, error) {
	if len(b) < 1024 || !c.f.stall.CompareAndSwap(true, false) {
		return c.Conn.Write(b)
	}
	close(c.f.stalled)
	r, w := net.Pipe()
	defer r.Close()
	defer w.Close()
	d := c.deadline.Load()
	if d == nil || d.IsZero() || time.Until(*d) > 2100*time.Millisecond {
		err := errors.New("missing write deadline")
		c.f.timedOut <- err
		return 0, err
	}
	w.SetWriteDeadline(*d)
	n, err := w.Write(b)
	c.f.timedOut <- err
	return n, err
}

func (f *s3Fixture) peer(id string) *nodeConn {
	f.manager.mu.RLock()
	defer f.manager.mu.RUnlock()
	if node := f.manager.nodes[id]; node != nil {
		return node.conn
	}
	return nil
}
func (f *s3Fixture) waitReconnect(t *testing.T, old *nodeConn) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		c := f.peer(f.client)
		if st, e := os.Stat(f.socket); c != nil && c != old && e == nil && st.Mode().Perm() == 0600 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("client did not re-register with a new session and socket")
}

// Start the clock before either write, then require both a new heartbeat
// and a pong on this same registered connection.
func (f *s3Fixture) probe(t *testing.T, ids ...string) {
	t.Helper()
	until := time.Now().Add(time.Second)
	type prior struct {
		id    string
		conn  *nodeConn
		count uint64
		last  *time.Time
	}
	var checks []prior
	for _, id := range ids {
		conn := f.peer(id)
		n, ok := f.manager.FindNode(id)
		if !ok || conn == nil {
			t.Fatal("missing peer")
		}
		checks = append(checks, prior{id, conn, conn.pongs.Load(), n.LastHeartbeat})
	}
	done := make(chan error, 1)
	go func() {
		if len(ids) == 2 {
			f.manager.PingAll()
		} else if e := checks[0].conn.WriteJSON(ws.Message{Type: "ping"}); e != nil {
			done <- e
			return
		}
		for _, id := range ids {
			if e := f.workers[id].Send("heartbeat", map[string]string{"host_id": id}); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Until(until)):
		t.Fatal("control write blocked")
	}
	for _, p := range checks {
		for {
			n, ok := f.manager.FindNode(p.id)
			if time.Now().After(until) {
				t.Fatal("control round trip exceeded one second")
			}
			if ok && f.peer(p.id) == p.conn && p.conn.pongs.Load() > p.count && n.LastHeartbeat != nil && (p.last == nil || n.LastHeartbeat.After(*p.last)) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}
func (f *s3Fixture) async(t *testing.T, method string, body []byte) <-chan outcome {
	ch := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		ch <- f.do(ctx, method, key, body)
	}()
	return ch
}

func TestS3WorkerWriteTimeoutBeforePUT(t *testing.T) {
	var puts atomic.Int32
	f := newS3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			puts.Add(1)
		}
		w.WriteHeader(404)
	}, true)
	before := f.peer(f.client)
	f.stall.Store(true)
	pending := f.async(t, "PUT", bytes.Repeat([]byte{7}, 65536))
	select {
	case <-f.stalled:
	case <-time.After(3 * time.Second):
		t.Fatal("no backpressure")
	}
	f.probe(t, f.store)
	select {
	case err := <-f.timedOut:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("write: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("write timeout missing")
	}
	f.waitReconnect(t, before)
	got := <-pending
	if got.err == nil && got.status != 502 {
		t.Fatalf("uncertain write reported as %d", got.status)
	}
	f.probe(t, f.client, f.store)
	f.send(t, "GET", key, nil, 404)
	if puts.Load() != 0 {
		t.Fatal("unexpected PUT after reconnect")
	}
}

func TestS3LostReplyAfterPUT(t *testing.T) {
	var puts atomic.Int32
	committed := make(chan struct{})
	release := make(chan struct{})
	object := filepath.Join(t.TempDir(), "object.bin")
	f := newS3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PUT":
			if puts.Add(1) != 1 {
				w.WriteHeader(412)
				return
			}
			file, e := os.OpenFile(object, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				t.Error(e)
				return
			}
			_, writeErr := io.Copy(file, r.Body)
			if e = errors.Join(writeErr, file.Sync(), file.Close()); e != nil {
				t.Error(e)
				return
			}
			close(committed)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(200)
		case "GET":
			select {
			case <-committed:
			case <-r.Context().Done():
				return
			}
			stored, e := os.ReadFile(object)
			if e != nil {
				t.Error(e)
				return
			}
			w.Write(stored)
		default:
			t.Error("unexpected operation")
		}
	}, true)
	payload := bytes.Repeat([]byte{42}, 65536)
	before := f.peer(f.client)
	pending := f.async(t, "PUT", payload)
	select {
	case <-committed:
	case <-time.After(3 * time.Second):
		t.Fatal("no PUT")
	}
	before.Close()
	f.waitReconnect(t, before)
	if got := <-pending; got.err == nil && got.status != 502 {
		t.Fatalf("unconfirmed PUT reported as %d", got.status)
	}
	// An old result can now arrive on the replacement connection.
	close(release)
	f.probe(t, f.client, f.store)
	got := f.send(t, "GET", key, nil, 200)
	if len(got) != len(payload) || sha256.Sum256(got) != sha256.Sum256(payload) || puts.Load() != 1 {
		t.Fatal("readback mismatch or duplicate write")
	}
}

func TestS3SlowStoreAndLegacyPeer(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			var calls atomic.Int32
			f := newS3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					<-r.Context().Done()
					return
				}
				io.WriteString(w, "recovered")
			}, enabled)
			start := time.Now()
			pending := f.async(t, "GET", nil)
			ticks := time.NewTicker(250 * time.Millisecond)
			defer ticks.Stop()
			probes := 0
			for {
				select {
				case <-ticks.C:
					f.probe(t, f.client, f.store)
					probes++
				case got := <-pending:
					limit := 6 * time.Second
					if !enabled {
						limit = 12 * time.Second
					}
					if got.err != nil || got.status != 502 || probes < 5 || time.Since(start) < limit-100*time.Millisecond || time.Since(start) > limit+2*time.Second {
						t.Fatalf("probes=%d elapsed=%v status=%d err=%v", probes, time.Since(start), got.status, got.err)
					}
					if enabled {
						if string(f.send(t, "GET", key, nil, 200)) != "recovered" {
							t.Fatal("next GET failed")
						}
					} else if calls.Load() != 0 {
						t.Fatal("disabled peer reached storage")
					}
					f.probe(t, f.client, f.store)
					return
				}
			}
		})
	}
}

func TestS3DelayedDelivery(t *testing.T) {
	data := bytes.Repeat([]byte{9}, 256<<10)
	received := make(chan time.Time, 1)
	f := newS3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if r.Method != "PUT" || err != nil || !bytes.Equal(got, data) {
			t.Error("wrong request")
		}
		received <- time.Now()
		w.WriteHeader(200)
	}, true)
	// The sender can still buffer the frame. Only delivery is throttled, so
	// this isolates the challenge deadline from the 2s per-write limit.
	f.slowRead.Store(true)
	start := time.Now()
	got := <-f.async(t, "PUT", data)
	if got.err != nil || got.status != 200 {
		t.Fatalf("status=%d err=%v", got.status, got.err)
	}
	elapsed := (<-received).Sub(start)
	if elapsed < 5*time.Second || elapsed >= 12*time.Second {
		t.Fatalf("delivery outside test window: %v", elapsed)
	}
	t.Logf("backend received 256 KiB after %v", elapsed)
}
