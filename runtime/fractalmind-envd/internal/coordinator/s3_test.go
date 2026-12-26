package coordinator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
	"github.com/gorilla/websocket"
)

func TestS3PairRequiresAuthenticatedCurrentConnections(t *testing.T) {
	m := NewManager(time.Second)
	client, store := newEdSigner(t).Address(), newEdSigner(t).Address()
	cfg := s3app.Config{Role: "coordinator", Client: client, Store: store}
	s := Server{manager: m}
	if s.EnableS3(cfg) {
		t.Fatal("enabled without authentication")
	}
	m.SetAuth(newEdSigner(t), nil)
	a, b := &nodeConn{address: client}, &nodeConn{address: store}
	m.nodes[client] = &connectedNode{conn: a}
	m.nodes[store] = &connectedNode{conn: b}
	if m.currentPeer(client, a) != nil || !s.EnableS3(cfg) || m.currentPeer(client, a) != b {
		t.Fatal("unexpected route")
	}
	if m.currentPeer(client, &nodeConn{address: client}) != nil || m.currentPeer("alias", a) != nil || m.currentPeer(client, b) != nil {
		t.Fatal("unregistered sender")
	}
	b.address = ""
	if m.currentPeer(client, a) != nil {
		t.Fatal("unauthenticated recipient")
	}
}

const key = "/sample/quant/item.bin"
const list = "/sample/?list-type=2&max-keys=1&prefix=quant%2F"

type s3Fixture struct {
	slowRead      atomic.Bool
	manager       *Manager
	dir, socket   string
	client, store string
	workers       map[string]*ws.Client
	transport     *http.Transport
	stall         atomic.Bool
	stalled       chan struct{}
	timedOut      chan error
}

func newS3Fixture(t *testing.T, backendHandler http.HandlerFunc, enableStore bool) *s3Fixture {
	t.Helper()
	f := &s3Fixture{workers: make(map[string]*ws.Client), stalled: make(chan struct{}), timedOut: make(chan error, 1)}
	dir, err := os.MkdirTemp("", "envd-s3-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := net.Listen("tcp4", "127.0.0.1:8333")
	if err != nil {
		t.Skip("test requires exclusive use of the local test S3 port")
	}
	backend := &http.Server{Handler: backendHandler}
	go backend.Serve(upstream)
	t.Cleanup(func() { backend.Close() })
	coord, client, store := newEdSigner(t), newEdSigner(t), newEdSigner(t)
	m := NewManager(time.Second)
	m.SetAuth(coord, nil)
	cfg := s3app.Config{Role: "coordinator", Client: client.Address(), Store: store.Address(), Bucket: "sample", Prefix: "quant/"}
	if !(&Server{manager: m}).EnableS3(cfg) {
		t.Fatal("not enabled")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, e := up.Upgrade(w, r, nil)
		if e == nil {
			m.HandleConnection(conn)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(m.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	original := websocket.DefaultDialer
	dial := *original
	dial.TLSClientConfig = &tls.Config{RootCAs: roots}

	dial.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &slowLink{Conn: conn, f: f}, nil
	}
	websocket.DefaultDialer = &dial
	t.Cleanup(func() { websocket.DefaultDialer = original })
	mk := func(name string) (string, string) {
		path := filepath.Join(dir, name)
		pub, e := s3app.GenerateKey(path)
		if e != nil {
			t.Fatal(e)
		}
		return path, pub
	}
	sk, spub := mk("store")
	ck, cpub := mk("client")
	socket := filepath.Join(dir, "client.sock")
	start := func(signer *edSigner, app s3app.Config) func() {
		c := ws.NewClient("wss"+strings.TrimPrefix(srv.URL, "https"), 100*time.Millisecond)
		c.SetAuth(signer, coord.Address())
		c.SetS3(app)

		f.workers[signer.Address()] = c
		c.OnConnect(func() {
			if c.Send("register", registerPayload{HostID: signer.Address()}) != nil {
				t.Error("register")
			}
		})
		done := make(chan struct{})
		go func() { defer close(done); c.Connect() }()
		return func() { c.Close(); <-done }
	}
	cfg.Role, cfg.PrivateKey, cfg.PeerKey = "store", sk, cpub

	if !enableStore {
		cfg.Role = ""
	}
	t.Cleanup(start(store, cfg))
	cfg.Role, cfg.PrivateKey, cfg.PeerKey, cfg.Socket = "client", ck, spub, socket

	t.Cleanup(start(client, cfg))
	f.manager, f.dir, f.socket, f.client, f.store = m, dir, socket, client.Address(), store.Address()
	deadline := time.Now().Add(4 * time.Second)
	for {
		_, one := m.FindNode(store.Address())
		_, two := m.FindNode(client.Address())
		st, e := os.Stat(socket)
		if one && two && e == nil && st.Mode().Perm() == 0600 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("workers did not register or open socket")
		}
		time.Sleep(5 * time.Millisecond)
	}
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}

	f.transport = tr
	return f
}

type outcome struct {
	status int
	data   []byte
	err    error
}

func (f *s3Fixture) do(ctx context.Context, method, path string, data []byte) outcome {
	req, e := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:8333"+path, bytes.NewReader(data))
	if e != nil {
		return outcome{err: e}
	}
	signed := "host;x-amz-content-sha256;x-amz-date"
	if method == "PUT" {
		req.Header.Set("If-None-Match", "*")
		signed = "host;if-none-match;x-amz-content-sha256;x-amz-date"
	}
	req.Header.Set("X-Amz-Date", "20250101T000000Z")
	req.Header.Set("X-Amz-Content-Sha256", fmt.Sprintf("%x", sha256.Sum256(data)))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=example/20250101/us-east-1/s3/aws4_request, SignedHeaders="+signed+", Signature="+strings.Repeat("0", 64))

	res, err := f.transport.RoundTrip(req)
	if err != nil {
		return outcome{err: err}
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	return outcome{res.StatusCode, got, err}
}
func (f *s3Fixture) send(t *testing.T, method, path string, data []byte, want int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	got := f.do(ctx, method, path, data)
	if got.err != nil || got.status != want {
		t.Fatalf("%s status=%d want=%d err=%v", method, got.status, want, got.err)
	}
	return got.data
}

// Exercise the normal worker auth, registration, WSS dispatch and Unix client.
// The backend records a synthetic request; actual SigV4 authorization is S3's job.
func TestS3OverRegisteredWSS(t *testing.T) {
	var calls atomic.Int32
	var stored []byte
	f := newS3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "127.0.0.1:8333" || r.Header.Get("Authorization") == "" {
			t.Error("wrong request identity")
			w.WriteHeader(403)
			return
		}
		switch {
		case r.RequestURI == list && r.Method == "GET":
			io.WriteString(w, "<ListBucketResult/>")
		case r.RequestURI != key:
			t.Error("out of scope")
			w.WriteHeader(403)
		case r.Method == "PUT":
			data, _ := io.ReadAll(r.Body)
			if r.Header.Get("If-None-Match") != "*" {
				t.Error("missing precondition")
			}
			if stored != nil {
				w.WriteHeader(412)
				return
			}
			stored = data
			w.WriteHeader(200)
		default:
			w.Header().Set("Content-Length", fmt.Sprint(len(stored)))
			w.Write(stored)
		}

	}, true)
	data := bytes.Repeat([]byte{1, 2, 3, 4}, 65536)
	f.send(t, "PUT", key, data, 200)
	f.send(t, "PUT", key, []byte("duplicate"), 412)
	if !bytes.Equal(f.send(t, "GET", key, nil, 200), data) {
		t.Fatal("object changed")
	}
	f.send(t, "HEAD", key, nil, 200)
	if string(f.send(t, "GET", list, nil, 200)) != "<ListBucketResult/>" {
		t.Fatal("list")
	}
	f.send(t, "GET", "/other/quant/item.bin", nil, 403)
	f.send(t, "DELETE", key, nil, 403)
	if calls.Load() != 5 {
		t.Fatal("unexpected backend call count")
	}
	// A real curl signer exercises the CLI's actual signed headers and path.
	if os.Getenv("ENVD_S3_CURL_TEST") == "1" {
		payload := filepath.Join(f.dir, "fixture.bin")
		if e := os.WriteFile(payload, data, 0600); e != nil {
			t.Fatal(e)
		}
		for _, probe := range []struct {
			path, code string
			options    []string
		}{
			{key, "412", []string{"-H", "If-None-Match: *", "-H", fmt.Sprintf("x-amz-content-sha256: %x", sha256.Sum256(data)), "-T", payload}},
			{key, "200", nil}, {list, "200", nil},
		} {
			args := []string{"-q", "-sS", "--max-time", "8", "--noproxy", "*", "--unix-socket", f.socket, "--aws-sigv4", "aws:amz:us-east-1:s3", "--config", "-", "-o", os.DevNull, "-w", "%{http_code}"}
			args = append(args, probe.options...)
			cmd := exec.Command("curl", append(args, "http://127.0.0.1:8333"+probe.path)...)
			cmd.Stdin = strings.NewReader("user = \"example:synthetic\"\n")
			status, e := cmd.Output()
			if e != nil || string(status) != probe.code {
				t.Fatalf("curl %s returned %s: %v", probe.path, status, e)
			}
		}
	}
}

func TestS3DeliveryQueuePerConnection(t *testing.T) {
	m := NewManager(time.Second)
	m.SetAuth(newEdSigner(t), nil)
	client, store := newEdSigner(t).Address(), newEdSigner(t).Address()
	if !(&Server{manager: m}).EnableS3(s3app.Config{Role: "coordinator", Client: client, Store: store}) {
		t.Fatal("not enabled")
	}
	connect := func(id string) *nodeConn {
		c := &nodeConn{address: id}
		m.initS3Queue(c)
		m.nodes[id] = &connectedNode{conn: c}
		return c
	}
	a, b := connect(client), connect(store)
	m.forwardS3(store, b, []byte("late"))
	m.forwardS3(store, b, []byte("challenge"))
	m.forwardS3(client, a, []byte("request"))
	if a.s3Overflow.Load() || b.s3Overflow.Load() {
		t.Fatal("false overflow")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10 {
			m.forwardS3(store, b, []byte("extra"))
			m.forwardS3(client, a, []byte("extra"))
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("full queue blocked control reads")
	}
	if !a.s3Overflow.Load() || !b.s3Overflow.Load() || len(a.s3Queue) != 2 || len(b.s3Queue) != 1 {
		t.Fatal("incorrect queue limits")
	}
	next := connect(client)
	m.forwardS3(client, a, []byte("obsolete"))
	if next.s3Overflow.Load() || len(next.s3Queue) != 0 || m.currentPeer(client, a) != nil {
		t.Fatal("inherited old connection state")
	}
	if string((<-a.s3Queue).raw) != "late" || string((<-a.s3Queue).raw) != "challenge" || string((<-b.s3Queue).raw) != "request" {
		t.Fatal("overwrote or reordered queued frames")
	}
}
