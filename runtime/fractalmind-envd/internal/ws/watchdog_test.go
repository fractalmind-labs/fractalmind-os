package ws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
	"github.com/gorilla/websocket"
)

// A peer that reads data but never sends pong simulates a half-open path:
// ordinary writes may succeed, but the return path provides no liveness proof.
func TestWatchdogReconnectsAndReregistersAfterMissingPong(t *testing.T) {
	registrations := make(chan int, 10)
	var connections atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		n := connections.Add(1)
		conn.SetPingHandler(func(string) error { return nil })
		for {
			var msg Message
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type == "register" {
				registrations <- int(n)
			}
		}
	}))
	t.Cleanup(srv.Close)
	c := NewClient("ws"+strings.TrimPrefix(srv.URL, "http"), 10*time.Millisecond)
	c.pingInterval = 20 * time.Millisecond
	c.pongTimeout = 120 * time.Millisecond
	c.OnConnect(func() { _ = c.Send("register", map[string]string{"hostname": "test"}) })
	t.Cleanup(c.Close)
	go c.Connect()
	for want := 1; want <= 2; want++ {
		select {
		case got := <-registrations:
			if got != want {
				t.Fatalf("registration connection = %d, want %d", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("registration %d not received", want)
		}
	}
}

func TestWatchdogKeepsResponsiveConnection(t *testing.T) {
	// A short scheduler stall under -race can exceed the old 120 ms
	// deadline. Require real control traffic across two full windows.
	const timeout = time.Second
	registered := make(chan struct{}, 1)
	alive := make(chan struct{}, 1)
	var connections atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		first := connections.Add(1) == 1
		pong := conn.PingHandler()
		var registeredAt time.Time
		conn.SetPingHandler(func(data string) error {
			if err := pong(data); err != nil {
				return err
			}
			if first && !registeredAt.IsZero() && time.Since(registeredAt) >= 2*timeout {
				select {
				case alive <- struct{}{}:
				default:
				}
			}
			return nil
		})
		for {
			var msg Message
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type == "register" {
				registeredAt = time.Now()
				select {
				case registered <- struct{}{}:
				default:
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	c := NewClient("ws"+strings.TrimPrefix(srv.URL, "http"), 10*time.Millisecond)
	c.pingInterval = 50 * time.Millisecond
	c.pongTimeout = timeout
	c.OnConnect(func() { _ = c.Send("register", map[string]string{"hostname": "test"}) })
	t.Cleanup(c.Close)
	go c.Connect()
	select {
	case <-registered:
	case <-time.After(2 * time.Second):
		t.Fatal("registration not received")
	}
	select {
	case <-alive:
	case <-time.After(5 * timeout):
		t.Fatalf("no sustained ping/pong on the original connection (%d connections)", connections.Load())
	}
	if got := connections.Load(); got != 1 {
		t.Fatalf("healthy peer reconnected %d times", got-1)
	}
}

// A peer that answers RFC 6455 control pings (so transport watchdog stays green)
// but stops sending application-layer JSON {"type":"ping"} simulates an
// unregistered zombie session where the coordinator silently drops heartbeats.
func TestAppPingWatchdogReconnectsWhenJSONPingStops(t *testing.T) {
	registrations := make(chan int, 10)
	var connections atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		n := connections.Add(1)
		// Default gorilla PingHandler responds with RFC 6455 Pong automatically,
		// so transport-layer watchdog remains completely happy.
		// Connection 1 never sends JSON {"type":"ping"}; connection 2 does.
		done := make(chan struct{})
		defer close(done)
		if n >= 2 {
			go func() {
				tk := time.NewTicker(25 * time.Millisecond)
				defer tk.Stop()
				for {
					select {
					case <-done:
						return
					case <-tk.C:
						_ = conn.WriteJSON(Message{Type: "ping"})
					}
				}
			}()
		}
		for {
			var msg Message
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type == "register" {
				registrations <- int(n)
			}
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient("ws"+strings.TrimPrefix(srv.URL, "http"), 10*time.Millisecond)
	c.pingInterval = 20 * time.Millisecond
	c.pongTimeout = 8 * time.Second
	c.SetAppPingTimeout(time.Second)
	c.OnConnectErr(func() error {
		return c.Send("register", map[string]string{"hostname": "test"})
	})
	t.Cleanup(c.Close)
	go c.Connect()

	for want := 1; want <= 2; want++ {
		select {
		case got := <-registrations:
			if got != want {
				t.Fatalf("registration connection = %d, want %d", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("registration %d not received", want)
		}
	}
	// Connection 2 receives JSON pings every 25ms and must stay stable.
	time.Sleep(1500 * time.Millisecond)
	if got := connections.Load(); got != 2 {
		t.Fatalf("connection 2 reconnected unexpectedly: total connections = %d", got)
	}
	snap := c.HealthSnapshot()
	if !snap.Connected || !snap.AppPingSeen || snap.LastAppPing == "" {
		t.Fatalf("unexpected health snapshot: %+v", snap)
	}
}

func TestRegistrationFailureClosesAndRetries(t *testing.T) {
	registered := make(chan struct{}, 1)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var msg Message
			if conn.ReadJSON(&msg) != nil {
				return
			}
			if msg.Type == "register" {
				select {
				case registered <- struct{}{}:
				default:
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	c := NewClient("ws"+strings.TrimPrefix(srv.URL, "http"), 10*time.Millisecond)
	var tries atomic.Int32
	c.OnConnectErr(func() error {
		if tries.Add(1) == 1 {
			return context.DeadlineExceeded
		}
		return c.Send("register", map[string]string{"hostname": "test"})
	})
	t.Cleanup(c.Close)
	go c.Connect()
	select {
	case <-registered:
		if tries.Load() != 2 || c.HealthSnapshot().ReconnectCount != 1 {
			t.Fatal("failed registration did not trigger a fresh session")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("registration never retried")
	}
}

func TestHeartbeatFailureStreak(t *testing.T) {
	closed := make(chan struct{})
	u := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		defer close(closed)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient("unused", time.Second)
	c.conn = conn
	defer c.Close()
	fail := func() {
		c.observationScope = func(context.Context) (heartbeat.Scope, uint64, error) {
			return heartbeat.Scope{}, 0, context.DeadlineExceeded
		}
		if c.SendHeartbeat(nil) == nil {
			t.Fatal("expected scope error")
		}
	}
	fail()
	fail()
	c.observationScope = nil
	if err := c.SendHeartbeat(&heartbeat.Payload{}); err != nil {
		t.Fatal(err)
	}
	fail()
	fail()
	if c.heartbeatFailures != 2 {
		t.Fatal("successful heartbeat did not reset the streak")
	}
	fail()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("connection remained open")
	}
}
