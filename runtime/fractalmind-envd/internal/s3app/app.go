package s3app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/nacl/box"
)

// Include delivery time for a full object on a slow link. A shorter
// challenge used to discard valid uploads before the client timed out.
const exchangeTimeout = 12 * time.Second

// One App lives for exactly one authenticated, registered WebSocket session.
// The coordinator sees only a bounded byte string.
type App struct {
	cfg           Config
	local, remote [32]byte
	send          func([]byte) error
	ctx           context.Context
	cancel        context.CancelFunc
	incoming      chan []byte
	busy          atomic.Bool
	server        *http.Server
	transport     http.RoundTripper
}

type packet struct {
	Version, From, To, Kind, ID, Challenge string
	Request                                *request `json:",omitempty"`
	Result                                 *result  `json:",omitempty"`
}

func Open(c Config, self string, send func([]byte) error) (*App, error) {
	local, remote, err := c.keys(self)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{cfg: c, local: local, remote: remote, ctx: ctx, cancel: cancel, send: send, incoming: make(chan []byte, 2)}
	if c.Role == "store" {
		a.transport = &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192}
		go a.serveStore()
		return a, nil
	}
	// Never remove a pre-existing path, including a stale socket.
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: c.Socket, Net: "unix"})
	if err != nil {
		cancel()
		return nil, err
	}
	if err = os.Chmod(c.Socket, 0600); err != nil {
		l.Close()
		cancel()
		return nil, err
	}
	a.server = &http.Server{Handler: a, ReadTimeout: 5 * time.Second, WriteTimeout: 18 * time.Second, MaxHeaderBytes: 8192}
	a.server.SetKeepAlivesEnabled(false)
	go a.server.Serve(l)
	return a, nil
}

func (a *App) Close() {
	a.cancel()
	if a.server != nil {
		a.server.Close()
	}
}

// Receive never waits for disk, S3, or a full queue on the control read loop.
func (a *App) Receive(raw []byte) {
	if len(raw) < 24+box.Overhead || len(raw) > MaxFrame {
		return
	}
	select {
	case a.incoming <- raw:
	default:
	}
}

func randomID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (a *App) peers() (string, string) {
	if a.cfg.Role == "client" {
		return a.cfg.Client, a.cfg.Store
	}
	return a.cfg.Store, a.cfg.Client
}

func (a *App) transmit(p packet) bool {
	p.Version = FrameType
	p.From, p.To = a.peers()
	plain, err := json.Marshal(p)
	if err != nil || len(plain)+24+box.Overhead > MaxFrame || a.ctx.Err() != nil {
		return false
	}
	var nonce [24]byte
	rand.Read(nonce[:])
	sealed := box.Seal(nonce[:], plain, &nonce, &a.remote, &a.local)
	return a.send(sealed) == nil
}

func (a *App) decode(b []byte) (packet, bool) {
	var p packet
	if len(b) < 24+box.Overhead || len(b) > MaxFrame {
		return p, false
	}
	nonce := [24]byte(b[:24])
	data, ok := box.Open(nil, b[24:], &nonce, &a.remote, &a.local)
	if !ok || json.Unmarshal(data, &p) != nil {
		return packet{}, false
	}
	self, peer := a.peers()
	return p, p.Version == FrameType && p.From == peer && p.To == self && len(p.ID) == 32
}

func (a *App) wait(ctx context.Context, id, kind string) (packet, bool) {
	for {
		select {
		case <-ctx.Done():
			return packet{}, false
		case <-a.ctx.Done():
			return packet{}, false
		case b := <-a.incoming:
			p, ok := a.decode(b)
			if ok && p.ID == id && p.Kind == kind && p.Request == nil && len(p.Challenge) == 32 && ctx.Err() == nil && a.ctx.Err() == nil {
				return p, true
			}
		}
	}
}

func (a *App) exchange(ctx context.Context, q request) (result, bool) {
	id := randomID()
	if !a.transmit(packet{Kind: "hello", ID: id}) {
		return result{}, false
	}
	proof, ok := a.wait(ctx, id, "challenge")
	if !ok || proof.Result != nil || ctx.Err() != nil || !a.transmit(packet{Kind: "request", ID: id, Challenge: proof.Challenge, Request: &q}) {
		return result{}, false
	}
	p, ok := a.wait(ctx, id, "result")
	if !ok || p.Challenge != proof.Challenge || p.Result == nil {
		return result{}, false
	}
	return *p.Result, true
}

// Only this goroutine touches the pending challenge. Consume it before any
// side effect. A replayed hello gets a different challenge even after restart.
func (a *App) serveStore() {
	var id, challenge string
	var expires time.Time
	for {
		select {
		case <-a.ctx.Done():
			return
		case b := <-a.incoming:
			p, ok := a.decode(b)
			if !ok || a.ctx.Err() != nil || p.Result != nil {
				continue
			}
			switch p.Kind {
			case "hello":
				if p.Challenge != "" || p.Request != nil {
					continue
				}
				// A reconnect can leave an unconsumed challenge on the
				// store. Supersede it even when the new hello repeats an ID.
				// The displaced challenge cannot authorize a later write.
				id, challenge, expires = p.ID, randomID(), time.Now().Add(exchangeTimeout)
				if !a.transmit(packet{Kind: "challenge", ID: id, Challenge: challenge}) {
					id = ""
				}
			case "request":
				if id == "" || p.ID != id || p.Challenge != challenge || p.Request == nil || !time.Now().Before(expires) {
					continue
				}
				id, challenge = "", ""
				r := execute(a.ctx, a.cfg, *p.Request, a.transport)
				a.transmit(packet{Kind: "result", ID: p.ID, Challenge: p.Challenge, Result: &r})
			}
		}
	}
}
