package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/chaingrace"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/nodecommand"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/wsauth"
	"github.com/gorilla/websocket"
)

// Message is the envelope for all WebSocket messages.
type Message struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// CommandPayload is a command from Gateway.
type CommandPayload struct {
	Command   string `json:"command"`    // status, restart, kill, logs
	AgentID   string `json:"agent_id"`   // target agent (optional)
	Args      string `json:"args"`       // additional arguments
	RequestID string `json:"request_id"` // for response correlation
}

// DesktopSignalPayload is a remote-desktop signaling request relayed from the
// coordinator (originating in a console). The worker forwards it to its local
// envd-desktop server and returns the response, so the desktop signaling reuses
// the authenticated control channel instead of a public tunnel.
type DesktopSignalPayload struct {
	RequestID string          `json:"request_id"`
	Method    string          `json:"method"` // GET or POST
	Path      string          `json:"path"`   // /offer or /ice
	Body      json.RawMessage `json:"body,omitempty"`
}

// DesktopSignalResult is the worker's reply for a DesktopSignalPayload.
type DesktopSignalResult struct {
	RequestID string          `json:"request_id"`
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// Client manages the WebSocket connection to Gateway.
type Client struct {
	largeResults bool
	s3           s3app.Config
	registered   *websocket.Conn
	// grace lets ordinary traffic skip a frame, instead of closing the
	// connection, while the chain authority is briefly unreadable.
	grace             chaingrace.Grace
	url               string
	reconnectWait     time.Duration
	conn              *websocket.Conn
	mu                sync.Mutex
	done              chan struct{}
	ctx               context.Context
	cancel            context.CancelFunc
	closeOnce         sync.Once
	onCommand         func(CommandPayload)
	onConnect         func()
	onConnectErr      func() error
	heartbeatFailures int // guarded by mu, scoped to conn
	onDesktopSignal   func(DesktopSignalPayload)

	// Control-channel authentication. signer proves this worker's SUI
	// identity to the coordinator; expectedCoordAddr, when non-empty, pins the
	// coordinator's SUI address so a spoofed gateway cannot drive this worker.
	signer              wsauth.Signer
	expectedCoordAddr   string
	handshakeTimeout    time.Duration
	writeTimeout        time.Duration
	pingInterval        time.Duration
	pongTimeout         time.Duration
	appPingTimeout      time.Duration
	resolveEndpoint     func(context.Context) (string, string, error)
	validateConnection  func(context.Context) error
	observationScope    func(context.Context) (heartbeat.Scope, uint64, error)
	sessionNonce        string
	observationSequence uint64

	// Per-session timestamps and lifetime reconnect count.
	connected           atomic.Bool
	appPingSeen         atomic.Bool
	connectedAtUnix     atomic.Int64
	lastControlPongUnix atomic.Int64
	lastAppPingUnix     atomic.Int64
	lastHeartbeatOKUnix atomic.Int64
	reconnectCount      atomic.Int64
}

// HealthStatus reports application- and transport-layer connection liveness.
type HealthStatus struct {
	Connected       bool   `json:"connected"`
	AppPingSeen     bool   `json:"app_ping_seen"`
	ConnectedAt     string `json:"connected_at,omitempty"`
	LastControlPong string `json:"last_control_pong_at,omitempty"`
	LastAppPing     string `json:"last_app_ping_at,omitempty"`
	LastHeartbeatOK string `json:"last_heartbeat_ok_at,omitempty"`
	ReconnectCount  int64  `json:"reconnect_count"`
}

// SetHostObservation is configured before Connect; only current admitted Host
// keys can produce a signed heartbeat. No legacy unsigned fallback is permitted.
func (c *Client) SetHostObservation(read func(context.Context) (heartbeat.Scope, uint64, error)) {
	c.observationScope = read
}

// SetChainAuthority is configured before Connect. Resolve reads current chain
// admission on every dial; validate rechecks it before observed/protected traffic.
func (c *Client) SetChainAuthority(resolve func(context.Context) (string, string, error), validate func(context.Context) error) {
	c.resolveEndpoint, c.validateConnection = resolve, validate
}

func (c *Client) validate() error {
	if c.validateConnection == nil {
		return nil
	}
	if c.signer == nil {
		return fmt.Errorf("Host signing identity required")
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	if err := c.validateConnection(ctx); err != nil {
		return err
	}
	c.grace.Succeeded()
	return nil
}

// NewClient creates a WebSocket client.
func NewClient(url string, reconnectWait time.Duration) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		ctx: ctx, cancel: cancel,
		url:              url,
		reconnectWait:    reconnectWait,
		done:             make(chan struct{}),
		handshakeTimeout: 15 * time.Second,
		writeTimeout:     10 * time.Second,
		pingInterval:     30 * time.Second,
		pongTimeout:      120 * time.Second,
	}
}

// SetAppPingTimeout enables an application-layer liveness watchdog that forces
// a reconnect if no coordinator JSON {"type":"ping"} arrives within d.
func (c *Client) SetAppPingTimeout(d time.Duration) {
	c.appPingTimeout = d
}

// IsConnected reports whether the client currently holds a live socket.
func (c *Client) IsConnected() bool {
	return c.connected.Load()
}

// SendHeartbeat closes a session after three consecutive send failures.
// A late failure from a replaced connection must not retire its successor.
func (c *Client) SendHeartbeat(payload *heartbeat.Payload) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	err := c.Send("heartbeat", payload)
	c.mu.Lock()
	defer c.mu.Unlock()
	if conn != nil && conn == c.conn {
		if err == nil {
			c.heartbeatFailures = 0
		} else {
			c.heartbeatFailures++
			if c.heartbeatFailures >= 3 {
				_ = conn.Close()
			}
		}
	}
	return err
}

func formatUnixNano(ns int64) string {
	if ns <= 0 {
		return ""
	}
	return time.Unix(0, ns).UTC().Format(time.RFC3339)
}

// HealthSnapshot returns a snapshot of current WebSocket liveness telemetry.
func (c *Client) HealthSnapshot() HealthStatus {
	return HealthStatus{
		Connected:       c.connected.Load(),
		AppPingSeen:     c.appPingSeen.Load(),
		ConnectedAt:     formatUnixNano(c.connectedAtUnix.Load()),
		LastControlPong: formatUnixNano(c.lastControlPongUnix.Load()),
		LastAppPing:     formatUnixNano(c.lastAppPingUnix.Load()),
		LastHeartbeatOK: formatUnixNano(c.lastHeartbeatOKUnix.Load()),
		ReconnectCount:  c.reconnectCount.Load(),
	}
}

func (c *Client) waitReconnectDelay(d time.Duration) {
	if d <= 0 {
		d = c.reconnectWait
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-c.done:
	case <-timer.C:
	}
}

func (c *Client) waitReconnect() {
	c.waitReconnectDelay(c.reconnectWait)
}

func (c *Client) backoffDelay(streak int) time.Duration {
	if streak <= 0 || c.reconnectWait < time.Second {
		return c.reconnectWait
	}
	if c.reconnectWait >= 30*time.Second {
		return c.reconnectWait
	}
	if streak > 3 {
		streak = 3
	}
	d := c.reconnectWait << uint(streak)
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// SetAuth enables control-channel authentication. signer is this worker's SUI
// keypair. expectedCoordAddr, if non-empty, is the coordinator SUI address this
// worker will accept; an empty value authenticates the coordinator's identity
// but does not pin it (a WARNING is logged, since that leaves the MITM path
// open).
func (c *Client) SetAuth(signer wsauth.Signer, expectedCoordAddr string) {
	c.signer = signer
	c.expectedCoordAddr = expectedCoordAddr
}

// OnCommand sets the handler for incoming commands.
func (c *Client) OnCommand(handler func(CommandPayload)) {
	c.onCommand = handler
}

// OnDesktopSignal sets the handler for relayed remote-desktop signaling.
func (c *Client) OnDesktopSignal(handler func(DesktopSignalPayload)) {
	c.onDesktopSignal = handler
}

// OnConnect sets a handler invoked after every successful connection, once the
// control-channel handshake (when enabled) has completed and Send is usable.
// Registration must happen here rather than on a timer: over high-latency
// links the handshake can outlast any fixed delay, and reconnects need to
// re-register or the coordinator ignores subsequent heartbeats.
func (c *Client) OnConnect(handler func()) {
	c.onConnect = handler
}

// OnConnectErr sets an OnConnect handler whose failure aborts the connection
// immediately instead of entering readLoop unregistered.
func (c *Client) OnConnectErr(handler func() error) {
	c.onConnectErr = handler
}

// Connect establishes and maintains the WebSocket connection.
// It blocks until the done channel is closed.
func (c *Client) Connect() {
	rapidStreak := 0
	for {
		select {
		case <-c.done:
			return
		default:
		}
		if c.resolveEndpoint != nil {
			ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
			url, address, err := c.resolveEndpoint(ctx)
			cancel()
			if err != nil || url == "" || address == "" || c.signer == nil {
				log.Printf("[ws] current chain admission unavailable; retrying in %s", c.reconnectWait)
				c.waitReconnect()
				continue
			}
			c.url, c.expectedCoordAddr = url, address
			c.grace.Succeeded()
		}

		log.Printf("[ws] connecting to %s ...", c.url)

		conn, _, err := websocket.DefaultDialer.DialContext(c.ctx, c.url, nil)
		if err != nil {
			log.Printf("[ws] connect failed: %v, retrying in %s", err, c.reconnectWait)
			c.waitReconnect()
			continue
		}

		log.Printf("[ws] connected to %s", c.url)
		stopClose := context.AfterFunc(c.ctx, func() { conn.Close() })

		if c.signer != nil {
			if err := c.authenticate(conn); err != nil {
				log.Printf("[ws] control-channel auth failed: %v, retrying in %s", err, c.reconnectWait)
				conn.Close()
				stopClose()
				c.waitReconnect()
				continue
			}
			log.Printf("[ws] control-channel authenticated (coordinator verified)")
		} else {
			log.Printf("[ws] WARNING: control-channel auth disabled (no signer) — commands are unauthenticated")
		}

		connectedAt := time.Now()
		c.mu.Lock()
		c.conn = conn
		c.heartbeatFailures = 0
		c.lastControlPongUnix.Store(0)
		c.lastAppPingUnix.Store(0)
		c.lastHeartbeatOKUnix.Store(0)
		c.appPingSeen.Store(false)
		c.connectedAtUnix.Store(connectedAt.UnixNano())
		c.connected.Store(true)
		c.mu.Unlock()

		if c.onConnectErr != nil {
			if err := c.onConnectErr(); err != nil {
				log.Printf("[ws] onConnect failed: %v; closing to retry", err)
				c.connected.Store(false)
				c.mu.Lock()
				c.conn = nil
				c.registered = nil
				c.mu.Unlock()
				conn.Close()
				stopClose()
				c.reconnectCount.Add(1)
				rapidStreak++
				c.waitReconnectDelay(c.backoffDelay(rapidStreak))
				continue
			}
		} else if c.onConnect != nil {
			c.onConnect()
		}

		var connAppPingSeen atomic.Bool
		var connLastAppPing atomic.Int64
		connLastAppPing.Store(connectedAt.UnixNano())

		stopWatchdog := c.startConnectionWatchdog(conn, &connAppPingSeen, &connLastAppPing)
		c.readLoopWithPing(conn, &connAppPingSeen, &connLastAppPing)
		stopWatchdog()
		conn.Close()
		stopClose()

		c.connected.Store(false)
		c.mu.Lock()
		c.conn = nil
		c.registered = nil
		c.mu.Unlock()
		c.reconnectCount.Add(1)

		healthySession := time.Since(connectedAt) >= 30*time.Second && (c.appPingTimeout <= 0 || connAppPingSeen.Load())
		if healthySession {
			rapidStreak = 0
		} else {
			rapidStreak++
		}
		delay := c.backoffDelay(rapidStreak)
		log.Printf("[ws] disconnected, reconnecting in %s", delay)
		c.waitReconnectDelay(delay)
	}
}

// startConnectionWatchdog detects both half-open WebSockets (RFC 6455 control
// ping/pong) and application-layer registration loss (missing coordinator JSON
// {"type":"ping"} frames while the socket otherwise stays open).
func (c *Client) startConnectionWatchdog(conn *websocket.Conn, appPingSeen *atomic.Bool, lastAppPing *atomic.Int64) func() {
	_ = conn.SetReadDeadline(time.Now().Add(c.pongTimeout))
	firstPong := true // pong handlers run on the single WebSocket reader
	conn.SetPongHandler(func(string) error {
		c.lastControlPongUnix.Store(time.Now().UnixNano())
		if firstPong {
			log.Printf("[ws] control pong received; connection watchdog active")
			firstPong = false
		}
		return conn.SetReadDeadline(time.Now().Add(c.pongTimeout))
	})
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(c.pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-c.done:
				return
			case <-ticker.C:
				if c.appPingTimeout > 0 {
					sinceAppPing := time.Since(time.Unix(0, lastAppPing.Load()))
					if sinceAppPing > c.appPingTimeout {
						log.Printf("[ws] coordinator app ping timeout (no JSON ping for %s, seen=%v); forcing reconnect", sinceAppPing.Round(time.Second), appPingSeen.Load())
						_ = conn.Close()
						return
					}
				}
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					log.Printf("[ws] control ping failed: %v; reconnecting", err)
					_ = conn.Close()
					return
				}
			}
		}
	}()
	return func() { close(stop) }
}

// authenticate runs the mutual challenge-response handshake before any command
// traffic. It verifies the coordinator's identity (and pins it when configured)
// and proves this worker's identity to the coordinator.
func (c *Client) authenticate(conn *websocket.Conn) error {
	deadline := time.Now().Add(c.handshakeTimeout)
	_ = conn.SetReadDeadline(deadline)
	_ = conn.SetWriteDeadline(deadline)
	defer func() {
		_ = conn.SetReadDeadline(time.Time{})
		_ = conn.SetWriteDeadline(time.Time{})
	}()

	// Step 1: send our challenge nonce.
	clientNonce, clientNonceHex, err := wsauth.NewNonce()
	if err != nil {
		return err
	}
	if err := writeMsg(conn, wsauth.MsgAuthInit, wsauth.InitPayload{ClientNonce: clientNonceHex}); err != nil {
		return fmt.Errorf("send auth_init: %w", err)
	}

	// Step 2: receive the coordinator's proof (over our nonce) and its nonce.
	var challenge wsauth.ChallengePayload
	if err := readMsg(conn, wsauth.MsgAuthChallenge, &challenge); err != nil {
		return fmt.Errorf("read auth_challenge: %w", err)
	}
	coordAddr, err := wsauth.VerifyProof(challenge.Proof, clientNonce)
	if err != nil {
		return fmt.Errorf("coordinator identity invalid: %w", err)
	}
	if c.expectedCoordAddr != "" {
		if coordAddr != c.expectedCoordAddr {
			return fmt.Errorf("coordinator address %s does not match pinned %s", coordAddr, c.expectedCoordAddr)
		}
	} else {
		log.Printf("[ws] WARNING: coordinator_address not pinned; accepting coordinator %s on first sight (MITM not fully closed)", coordAddr)
	}

	// Step 3: prove our identity over the coordinator's nonce.
	serverNonce, err := wsauth.DecodeNonce(challenge.ServerNonce)
	if err != nil {
		return fmt.Errorf("bad server nonce: %w", err)
	}
	if err := writeMsg(conn, wsauth.MsgAuthResponse, wsauth.ResponsePayload{Proof: wsauth.Prove(c.signer, serverNonce)}); err != nil {
		return fmt.Errorf("send auth_response: %w", err)
	}

	// Step 4: await acceptance.
	var raw Message
	if err := conn.ReadJSON(&raw); err != nil {
		return fmt.Errorf("read auth result: %w", err)
	}
	switch raw.Type {
	case wsauth.MsgAuthOK:
		c.mu.Lock()
		c.sessionNonce, c.observationSequence = challenge.ServerNonce, 0
		c.mu.Unlock()
		return nil
	case wsauth.MsgAuthError:
		var ep wsauth.ErrorPayload
		_ = json.Unmarshal(raw.Payload, &ep)
		return fmt.Errorf("coordinator rejected auth: %s", ep.Reason)
	default:
		return fmt.Errorf("unexpected auth result type %q", raw.Type)
	}
}

func writeMsg(conn *websocket.Conn, msgType string, payload interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return conn.WriteJSON(Message{Type: msgType, Payload: data})
}

func readMsg(conn *websocket.Conn, wantType string, out interface{}) error {
	var raw Message
	if err := conn.ReadJSON(&raw); err != nil {
		return err
	}
	if raw.Type != wantType {
		return fmt.Errorf("expected %q, got %q", wantType, raw.Type)
	}
	return json.Unmarshal(raw.Payload, out)
}

// Send sends a message to Gateway.
func (c *Client) Send(msgType string, payload interface{}) error {
	if err := c.validate(); err != nil {
		// A concurrent product-record transaction can change the organization
		// version during a heartbeat read without revoking this Host. Drop this
		// unverified frame and recheck on the next send; keep the socket so an
		// unrelated in-flight command is not lost. A brief RPC outage soon after
		// a successful read does the same. All other failures close it.
		if errors.Is(err, nodecommand.ErrChainSnapshotChanged) || c.grace.Tolerate(err) {
			return err
		}
		c.mu.Lock()
		if c.conn != nil {
			c.conn.Close()
		}
		c.mu.Unlock()
		return err
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()

	if conn == nil {
		return fmt.Errorf("not connected")
	}
	var scope heartbeat.Scope
	var expiry uint64
	if msgType == "heartbeat" && c.observationScope != nil {
		ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
		var err error
		scope, expiry, err = c.observationScope(ctx)
		cancel()
		if err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if conn != c.conn {
		return fmt.Errorf("Host connection changed before send")
	}
	if msgType == "heartbeat" && c.observationScope != nil {
		observed, ok := payload.(*heartbeat.Payload)
		if !ok {
			return fmt.Errorf("typed Host heartbeat required")
		}
		signed, err := heartbeat.Sign(c.signer, scope, c.sessionNonce, c.observationSequence+1, heartbeat.Expiry(observed.Timestamp, expiry), observed)
		if err != nil {
			return err
		}
		c.observationSequence++
		msgType, payload = "host_observation", signed
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	msg := Message{
		Type:    msgType,
		Payload: data,
	}

	var result []byte
	if msgType == "command_result" {
		result, err = encodeResult(msg, c.largeResults && c.registered == conn)
		if err != nil {
			return err
		}
	}
	writeTimeout := c.writeTimeout
	if writeTimeout <= 0 {
		writeTimeout = 10 * time.Second
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if result != nil {
		err = conn.WriteMessage(websocket.TextMessage, result)
	} else {
		err = conn.WriteJSON(msg)
	}
	_ = conn.SetWriteDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return err
	}
	if msgType == "register" {
		c.registered = conn
	}
	if msgType == "heartbeat" || msgType == "host_observation" {
		c.lastHeartbeatOKUnix.Store(time.Now().UnixNano())
	}
	return nil
}

// Close shuts down the client.
func (c *Client) Close() {
	c.closeOnce.Do(func() { close(c.done); c.cancel() })
	c.connected.Store(false)
	c.mu.Lock()
	if c.conn != nil {
		c.conn.Close()
	}
	c.mu.Unlock()
}

func (c *Client) readLoop(conn *websocket.Conn) {
	var seen atomic.Bool
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	c.readLoopWithPing(conn, &seen, &last)
}

func (c *Client) readLoopWithPing(conn *websocket.Conn, appPingSeen *atomic.Bool, lastAppPing *atomic.Int64) {
	app := c.openS3(conn)
	if app != nil {
		defer app.Close()
	}
	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Printf("[ws] read error: %v", err)
			}
			return
		}
		if err := c.validate(); err != nil {
			// Re-read authority for this already received message once if a chain
			// write raced with the snapshot. This is not another delivery and it
			// never refreshes the command's signed expiry or grants permission.
			if errors.Is(err, nodecommand.ErrChainSnapshotChanged) {
				err = c.validate()
			}
			if err != nil {
				// While the authority is briefly unreadable, drop this frame
				// unprocessed (a command is not executed) and keep the socket.
				if c.grace.Tolerate(err) {
					log.Printf("[ws] skipped %s: chain authority unavailable: %v", msg.Type, err)
					continue
				}
				return
			}
		}

		switch msg.Type {
		case s3app.FrameType:
			if app != nil {
				app.Receive(DecodeS3(msg.Payload))
			}
		case "command":
			if c.onCommand != nil {
				var cmd CommandPayload
				if err := json.Unmarshal(msg.Payload, &cmd); err != nil {
					log.Printf("[ws] invalid command payload: %v", err)
					continue
				}
				c.onCommand(cmd)
			}
		case "desktop_signal":
			if c.onDesktopSignal != nil {
				var sig DesktopSignalPayload
				if err := json.Unmarshal(msg.Payload, &sig); err != nil {
					log.Printf("[ws] invalid desktop_signal payload: %v", err)
					continue
				}
				c.onDesktopSignal(sig)
			}
		case "ping":
			now := time.Now().UnixNano()
			lastAppPing.Store(now)
			c.lastAppPingUnix.Store(now)
			if !appPingSeen.Swap(true) {
				c.appPingSeen.Store(true)
				log.Printf("[ws] app ping received; coordinator registration confirmed")
			}
			if err := c.Send("pong", nil); err != nil {
				log.Printf("[ws] app pong send failed: %v", err)
				return
			}
		default:
			log.Printf("[ws] unknown message type: %s", msg.Type)
		}
	}
}
