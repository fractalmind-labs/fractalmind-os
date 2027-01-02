package gateway

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/channels"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/configv2"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/router"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/pkg/localruntime"
)

func refuse(context.Context, channels.GateRequest) channels.GateDecision {
	return channels.GateDecision{}
}

// hostedConfig has an agent and, as envd may hand over, no channel that would
// reach out to a chat platform.
func hostedConfig(t *testing.T) *configv2.Config {
	t.Helper()
	// A socket path has little room, so not t.TempDir().
	dir, err := os.MkdirTemp("", "fb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := configv2.HostPlatform()
	p.GOOS = "linux"
	cfg, err := configv2.Parse([]byte("version: 2\ndataDir: "+filepath.Join(dir, "data")+"\nhosted: {}\nagents:\n  ops: {workspace: "+dir+", runtime: agentManager}\n"), p)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestAHostedGatewayIsOnlyASocket(t *testing.T) {
	cfg := hostedConfig(t)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateway.Port = free.Addr().(*net.TCPAddr).Port
	free.Close()
	path := cfg.Paths().HostedSocket()
	// One left behind by a gateway that was killed.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	dead, err := net.ListenUnix("unix", &net.UnixAddr{Name: path})
	if err != nil {
		t.Fatal(err)
	}
	dead.SetUnlinkOnClose(false)
	dead.Close()

	reported := make(chan map[string]bool, 4)
	rt := router.New(cfg, map[string]localruntime.Adapter{"agentManager": &recordingAdapter{}})
	server, err := NewServer(cfg, Options{Router: rt, Gate: refuse, Running: func(m map[string]bool) { reported <- m }})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Start(ctx) }()
	select {
	case <-reported:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was reported to envd")
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("%v %v", info, err)
	}
	if conn, err := net.DialTimeout("tcp", server.httpServer.Addr, 200*time.Millisecond); err == nil {
		conn.Close()
		t.Fatal("a hosted gateway listens on a port")
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	call := func(method, route, body string) (int, string) {
		t.Helper()
		request, _ := http.NewRequest(method, "http://gateway"+route, bytes.NewReader([]byte(body)))
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(raw)
	}
	if code, _ := call("GET", "/health", ""); code != 200 {
		t.Fatal(code)
	}
	if code, _ := call("GET", "/ws", ""); code != 404 {
		t.Fatal("the WebSocket is open: ", code)
	}
	if code, text := call("POST", "/api/v1/approvals", `{"agent":"ops","channel":"telegram","chat_id":"1","summary":"Deploy"}`); code != 503 {
		t.Fatalf("a chat was asked for an approval: %d %s", code, text)
	}
	// What an agent does to answer. There is no channel here, so it ends there
	// and not at the door.
	if code, text := call("POST", "/api/v1/message/send", `{"channel":"telegram","to":"1","text":"hi"}`); code == 403 || code == 200 {
		t.Fatalf("an agent cannot answer over the socket: %d %s", code, text)
	}
	// A second one must not take the first one's place.
	if l, err := server.listen(); err == nil {
		l.Close()
		t.Fatal("two gateways share a socket")
	} else if !strings.Contains(err.Error(), "already running") {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHostedAndStandaloneDoNotMix(t *testing.T) {
	if _, err := NewServer(hostedConfig(t), Options{}); err == nil {
		t.Fatal("a hosted configuration ran with nobody checking messages")
	}
	if _, err := NewServer(testConfig(t), Options{Gate: refuse}); err == nil {
		t.Fatal("a standalone configuration ran behind a gate")
	}
}

func TestAHostedSocketNeverReplacesAFile(t *testing.T) {
	cfg := hostedConfig(t)
	path := cfg.Paths().HostedSocket()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Server{config: cfg}).listen(); err == nil {
		t.Fatal("a file was replaced")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "keep" {
		t.Fatal("a file was changed")
	}
}
