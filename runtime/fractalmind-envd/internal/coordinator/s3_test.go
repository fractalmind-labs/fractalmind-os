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

// Exercise the normal worker auth, registration, WSS dispatch and Unix client.
// The backend records a synthetic request; actual SigV4 authorization is S3's job.
func TestS3OverRegisteredWSS(t *testing.T) {
	dir, err := os.MkdirTemp("", "envd-s3-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := net.Listen("tcp4", "127.0.0.1:8333")
	if err != nil {
		t.Skip("test requires exclusive use of the local test S3 port")
	}
	var calls atomic.Int32
	var stored []byte
	var slow atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	const key = "/sample/quant/item.bin"
	const list = "/sample/?list-type=2&max-keys=1&prefix=quant%2F"
	backend := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if slow.CompareAndSwap(true, false) {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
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
	})}
	go backend.Serve(upstream)
	defer backend.Close()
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
	defer srv.Close()
	defer m.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	original := websocket.DefaultDialer
	dial := *original
	dial.TLSClientConfig = &tls.Config{RootCAs: roots}
	websocket.DefaultDialer = &dial
	defer func() { websocket.DefaultDialer = original }()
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
	var storeClient *ws.Client
	start := func(signer *edSigner, app s3app.Config) func() {
		c := ws.NewClient("wss"+strings.TrimPrefix(srv.URL, "https"), time.Second)
		c.SetAuth(signer, coord.Address())
		c.SetS3(app)
		if app.Role == "store" {
			storeClient = c
		}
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
	stopStore := start(store, cfg)
	defer stopStore()
	cfg.Role, cfg.PrivateKey, cfg.PeerKey, cfg.Socket = "client", ck, spub, socket
	stopClient := start(client, cfg)
	defer stopClient()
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
	send := func(method, path string, data []byte, want int) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		req, e := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:8333"+path, bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		signed := "host;x-amz-content-sha256;x-amz-date"
		if method == "PUT" {
			req.Header.Set("If-None-Match", "*")
			signed = "host;if-none-match;x-amz-content-sha256;x-amz-date"
		}
		req.Header.Set("X-Amz-Date", "20250101T000000Z")
		req.Header.Set("X-Amz-Content-Sha256", fmt.Sprintf("%x", sha256.Sum256(data)))
		req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=example/20250101/us-east-1/s3/aws4_request, SignedHeaders="+signed+", Signature="+strings.Repeat("0", 64))
		res, e := tr.RoundTrip(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		got, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != want {
			t.Fatalf("%s status=%d want=%d err=%v", method, res.StatusCode, want, e)
		}
		return got
	}
	data := bytes.Repeat([]byte{1, 2, 3, 4}, 65536)
	send("PUT", key, data, 200)
	send("PUT", key, []byte("duplicate"), 412)
	if !bytes.Equal(send("GET", key, nil, 200), data) {
		t.Fatal("object changed")
	}
	send("HEAD", key, nil, 200)
	if string(send("GET", list, nil, 200)) != "<ListBucketResult/>" {
		t.Fatal("list")
	}
	send("GET", "/other/quant/item.bin", nil, 403)
	send("DELETE", key, nil, 403)
	if calls.Load() != 5 {
		t.Fatal("unexpected backend call count")
	}
	// A real curl signer exercises the CLI's actual signed headers and path.
	if os.Getenv("ENVD_S3_CURL_TEST") == "1" {
		payload := filepath.Join(dir, "fixture.bin")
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
			args := []string{"-q", "-sS", "--max-time", "8", "--noproxy", "*", "--unix-socket", socket, "--aws-sigv4", "aws:amz:us-east-1:s3", "--config", "-", "-o", os.DevNull, "-w", "%{http_code}"}
			args = append(args, probe.options...)
			cmd := exec.Command("curl", append(args, "http://127.0.0.1:8333"+probe.path)...)
			cmd.Stdin = strings.NewReader("user = \"example:synthetic\"\n")
			status, e := cmd.Output()
			if e != nil || string(status) != probe.code {
				t.Fatalf("curl %s returned %s: %v", probe.path, status, e)
			}
		}
	}
	// A slow S3 operation must leave control traffic responsive.
	slow.Store(true)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		request, _ := http.NewRequest("GET", "http://127.0.0.1:8333"+key, nil)
		request.Header.Set("X-Amz-Date", "20250101T000000Z")
		request.Header.Set("X-Amz-Content-Sha256", fmt.Sprintf("%x", sha256.Sum256(nil)))
		request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=example/20250101/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="+strings.Repeat("0", 64))
		response, e := tr.RoundTrip(request)
		if e != nil {
			t.Error(e)
			return
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Errorf("slow GET: %d", response.StatusCode)
		}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("store did not start")
	}
	m.PingAll()
	if err := storeClient.Send("heartbeat", map[string]string{"host_id": store.Address()}); err != nil {
		t.Error(err)
	}
	deadline = time.Now().Add(time.Second)
	for {
		snapshot, ok := m.FindNode(store.Address())
		if ok && snapshot.LastHeartbeat != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Error("heartbeat delayed by storage")
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	<-finished
}
