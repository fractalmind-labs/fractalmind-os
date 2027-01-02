package coordinator

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/config"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/s3app"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
	"github.com/gorilla/websocket"
)

func TestManagementIdentity(t *testing.T) {
	s := NewServer("", time.Second, "test")
	m := s.manager
	a, b, key := newEdSigner(t).Address(), newEdSigner(t).Address(), newEdSigner(t)
	c := &nodeConn{address: a}
	reg := func(id string, c *nodeConn, payload string) error {
		_, e := m.handleMessage(id, c, ws.Message{Type: "register", Payload: json.RawMessage(payload)})
		return e
	}
	raw := "{\"hostname\":\"old\",\"host_id\":\"\"}"
	if s.ConfigureManagement(a, "old", nil) == nil {
		t.Fatal("unsigned mode")
	}
	s.SetAuth(key, []string{a, b})
	if reg("tmp", c, raw) == nil {
		t.Fatal("default enabled")
	}
	for _, p := range [][2]string{{a, "*"}, {a, b}, {a, ""}, {key.Address(), "old"}, {newEdSigner(t).Address(), "old"}} {
		if s.ConfigureManagement(p[0], p[1], nil) == nil {
			t.Fatal("invalid binding")
		}
	}
	if s.ConfigureManagement(a, "old", []string{a, a}) == nil || s.ConfigureManagement(a, "old", nil) != nil || m.policy.large[a] || s.ConfigureManagement(b, "other", nil) == nil {
		t.Fatal("policy")
	}
	if _, e := m.handleMessage("tmp", c, ws.Message{Type: "heartbeat", Payload: json.RawMessage(raw)}); e == nil {
		t.Fatal("early heartbeat")
	}
	for _, id := range []string{"null", "1", "false", "\"wrong\"", "\"\",\"host_id\":\"\""} {
		if reg("tmp", c, "{\"hostname\":\"old\",\"host_id\":"+id+"}") == nil {
			t.Fatal("ambiguous id", id)
		}
	}
	if reg("tmp", c, "{\"hostname\":\"old\"}") == nil || reg("tmp", c, strings.Replace(raw, "old", "Old", 1)) == nil {
		t.Fatal("missing id or wrong case")
	}
	other := &nodeConn{address: b}
	for _, name := range []string{"old", a} {
		if reg("tmp", other, fmt.Sprintf("{\"host_id\":%q,\"hostname\":%q}", b, name)) == nil {
			t.Fatal("reserved name")
		}
	}
	if reg("tmp", other, raw) == nil || reg("tmp", c, raw) != nil || reg(a, c, raw) == nil {
		t.Fatal("registration")
	}
	newer := &nodeConn{address: a}
	if reg("tmp2", newer, raw) == nil {
		t.Fatal("duplicate connection")
	}
	m.removeConnection(a, c)
	if _, ok := m.FindNode("old"); ok {
		t.Fatal("offline alias")
	}
	if reg("tmp2", newer, fmt.Sprintf("{\"host_id\":%q,\"hostname\":\"old\"}", a)) != nil {
		t.Fatal("new format")
	}
	m.removeConnection(a, c)
	if n, ok := m.lookupNode("old"); !ok || n.conn != newer {
		t.Fatal("stale cleanup")
	}
}

func TestManagementWSS(t *testing.T) {
	coord, old, client, store := newEdSigner(t), newEdSigner(t), newEdSigner(t), newEdSigner(t)
	id := old.Address()
	file := filepath.Join(t.TempDir(), "config.yaml")
	yaml := fmt.Sprintf("coordinator:\n  legacy_worker:\n    address: '%s'\n    hostname: old\n  large_result_workers: ['%s']\ngateway:\n  large_result_worker: '%s'\n", id, id, id)
	if e := os.WriteFile(file, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(file)
	if e != nil {
		t.Fatal(e)
	}
	s := NewServer("", 5*time.Second, "")
	s.SetAuth(coord, []string{id, client.Address(), store.Address()})
	m := s.manager
	if !s.EnableS3(s3app.Config{Role: "coordinator", Client: client.Address(), Store: store.Address()}) || s.ConfigureManagement(client.Address(), "old", nil) == nil {
		t.Fatal("pair")
	}
	l := cfg.Coordinator.LegacyWorker
	if e := s.ConfigureManagement(l.Address, l.Hostname, cfg.Coordinator.LargeResultWorkers); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewTLSServer(s.Handler())
	t.Cleanup(server.Close)
	t.Cleanup(m.Close)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	original := websocket.DefaultDialer
	dial := *original
	dial.TLSClientConfig = &tls.Config{RootCAs: pool}
	websocket.DefaultDialer = &dial
	t.Cleanup(func() { websocket.DefaultDialer = original })
	for _, signer := range []*edSigner{store, client, old} {
		w := ws.NewClient("wss"+strings.TrimPrefix(server.URL, "https")+"/ws", time.Second)
		w.SetAuth(signer, coord.Address())
		p := registerPayload{HostID: signer.Address()}
		if signer == old {
			p = registerPayload{Hostname: "old"}
			if !w.EnableLargeResults(cfg.Gateway.LargeResultWorker) {
				t.Fatal("large results")
			}
			w.OnCommand(func(cmd ws.CommandPayload) {
				var size int
				fmt.Sscan(cmd.Args, &size)
				if e := w.Send("command_result", map[string]any{"request_id": cmd.RequestID, "result": map[string]any{"success": true, "output": strings.Repeat("x", size)}}); e != nil {
					t.Error(e)
				}
			})
			w.OnDesktopSignal(func(d ws.DesktopSignalPayload) {
				if e := w.Send("desktop_signal_result", map[string]any{"request_id": d.RequestID, "status": 200}); e != nil {
					t.Error(e)
				}
			})
		}
		w.OnConnectErr(func() error {
			if e := w.Send("register", p); e != nil {
				return e
			}
			return w.Send("heartbeat", p)
		})
		done := make(chan struct{})
		go func() { defer close(done); w.Connect() }()
		t.Cleanup(func() { w.Close(); <-done })
	}
	until := time.Now().Add(4 * time.Second)
	for {
		n, ok := m.FindNode("old")
		if ok && n.LastHeartbeat != nil && n.ID == id && n.HostID == id && len(m.ListNodes()) == 3 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("missing registrations")
		}
		time.Sleep(10 * time.Millisecond)
	}
	n, _ := m.lookupNode("old")
	if n.conn.s3Queue != nil || m.currentPeer(id, n.conn) != nil {
		t.Fatal("third worker gained S3")
	}
	for _, path := range []string{"", "/old", "/old/agents", "/old/desktop/ice"} {
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/sentinels"+path, nil))
		if response.Code != 200 {
			t.Fatalf("%s: %d", path, response.Code)
		}
		if path == "" {
			var listing struct {
				Nodes []sentinelSummary `json:"sentinels"`
			}
			if json.Unmarshal(response.Body.Bytes(), &listing) != nil || len(listing.Nodes) != 3 {
				t.Fatal("list")
			}
			want := map[string]string{"old": id, client.Address(): client.Address(), store.Address(): store.Address()}
			for _, entry := range listing.Nodes {
				addr, ok := want[entry.ID]
				if !ok || entry.HostID != addr || (entry.ID == "old" && (entry.Hostname != "old" || entry.LastHeartbeat == nil)) {
					t.Fatal("bad list mapping")
				}
				delete(want, entry.ID)
			}
			if len(want) != 0 {
				t.Fatal("missing worker")
			}
		} else if path == "/old" {
			var detail nodeSnapshot
			if json.Unmarshal(response.Body.Bytes(), &detail) != nil || detail.ID != id || detail.HostID != id {
				t.Fatal("detail must use signing address")
			}
		}
	}
	if byID, ok := m.lookupNode(id); !ok || byID != n {
		t.Fatal("alias differs from canonical connection")
	}
	if result, e := m.SendCommand(id, "logs", "", "4"); e != nil || result["output"] != "xxxx" {
		t.Fatal("canonical routing", e)
	}
	for _, size := range []int{16 << 10, 256 << 10, 1 << 20, 2 << 20, 1} {
		result, e := m.SendCommand("old", "logs", "", fmt.Sprint(size))
		if e != nil {
			t.Fatal(e)
		}
		if size == 2<<20 {
			if result["success"] != false || result["output"] != nil || !strings.Contains(fmt.Sprint(result["error"]), "unknown") {
				t.Fatal("oversize outcome")
			}
		} else if result["success"] != true || result["output"] != strings.Repeat("x", size) {
			t.Fatalf("invalid result for %d", size)
		}
		t.Logf("verified result disposition for %d bytes", size)
	}
	if _, e := m.SendCommand("old", "logs", "", strings.Repeat("<", 200000)); e == nil {
		t.Fatal("overlong request")
	}
	if _, _, e := m.SendDesktopSignal("old", "POST", "/offer", []byte("\""+strings.Repeat("x", 1<<20)+"\"")); e == nil {
		t.Fatal("overlong offer")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.pendingCommands)+len(m.pendingSignals) != 0 {
		t.Fatal("pending leak")
	}
}

func TestManagementHTTPSize(t *testing.T) {
	s := NewServer("", time.Second, "")
	for _, size := range []int{1<<20 - 1, 1 << 20, 1<<20 + 1} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/sentinels/absent/desktop/offer", strings.NewReader(strings.Repeat("x", size))))
		if (size > 1<<20 && w.Code != 413) || (size <= 1<<20 && w.Code != 404) {
			t.Fatalf("%d: %d", size, w.Code)
		}
	}
}

func TestManagementLargeCorrelation(t *testing.T) {
	m := NewManager(time.Second)
	c := &nodeConn{}
	p := &pendingCommand{resultCh: make(chan map[string]any, 1), conn: c}
	m.pendingCommands["cmd-1"] = p
	text := "{\"type\":\"command_result\",\"payload\":{\"request_id\":\"cmd-1\",\"result\":{\"success\":true}}}"
	var msg ws.Message
	for _, bad := range []string{text + "{}", strings.Replace(text, "cmd-1", "cmd-0", 1), strings.Replace(text, "\"type\"", "\"Type\":1,\"type\"", 1), strings.Replace(text, "\"request_id\"", "\"request_id\":null,\"request_id\"", 1), strings.Replace(text, "command_result", "s3_v1", 1), strings.Replace(text, "command_result", "heartbeat", 1)} {
		if m.largeResult(c, []byte(bad), &msg) == nil {
			t.Fatal(bad)
		}
	}
	if m.largeResult(&nodeConn{}, []byte(text), &msg) == nil {
		t.Fatal("wrong connection")
	}
	p.deadline = time.Now().Add(-time.Second)
	if m.largeResult(c, []byte(text), &msg) == nil {
		t.Fatal("expired")
	}
	p.deadline = time.Now().Add(time.Second)
	if m.largeResult(c, []byte(text), &msg) != nil {
		t.Fatal("current")
	}
	p.deadline = time.Now().Add(-time.Second)
	m.handleMessage("id", c, msg)
	if len(p.resultCh) != 0 {
		t.Fatal("expired during decoding")
	}
	p.deadline = time.Now().Add(time.Second)
	m.handleMessage("id", c, msg)
	if len(p.resultCh) != 1 || m.largeResult(c, []byte(text), &msg) == nil {
		t.Fatal("replay")
	}
}

func TestManagementOldSender(t *testing.T) {
	for _, size := range []int{ws.ControlLimit, ws.ControlLimit + 1, ws.ResultLimit - 1, ws.ResultLimit, ws.ResultLimit + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			worker := newEdSigner(t)
			s := NewServer("", 4*time.Second, "")
			m := s.manager
			m.SetAuth(newEdSigner(t), nil)
			if e := s.ConfigureManagement("", "", []string{worker.Address()}); e != nil {
				t.Fatal(e)
			}
			conn := authenticatedWorker(t, coordTestServer(t, m), worker)
			writeWSMsg(t, conn, "register", registerPayload{HostID: worker.Address()})
			until := time.Now().Add(time.Second)
			for len(m.ListNodes()) == 0 {
				if time.Now().After(until) {
					t.Fatal("register")
				}
				time.Sleep(time.Millisecond)
			}
			done := make(chan error, 1)
			go func() {
				result, e := m.SendCommand(worker.Address(), "logs", "", "")
				if e == nil && result["success"] != true {
					e = fmt.Errorf("unexpected result")
				}
				done <- e
			}()
			var cmd ws.CommandPayload
			if e := readWSMsg(conn, "command", &cmd); e != nil {
				t.Fatal(e)
			}
			prefix := fmt.Sprintf("{\"type\":\"command_result\",\"payload\":{\"request_id\":%q,\"result\":{\"success\":true,\"log\":\"", cmd.RequestID)
			suffix := "\"}}}\n"
			raw := prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
			// Write through the small Gorilla buffer to exercise continuation frames.
			writer, e := conn.NextWriter(websocket.TextMessage)
			if e != nil {
				t.Fatal(e)
			}
			for i := 0; i < len(raw); i += 8192 {
				if _, e = writer.Write([]byte(raw[i:min(len(raw), i+8192)])); e != nil {
					break
				}
			}
			if e == nil {
				e = writer.Close()
			}
			if size <= ws.ResultLimit {
				if e != nil {
					t.Fatal(e)
				}
				if e = <-done; e != nil {
					t.Fatal(e)
				}
			} else {
				if _, _, e = conn.ReadMessage(); !websocket.IsCloseError(e, websocket.CloseMessageTooBig) {
					t.Fatalf("expected size rejection, got %v", e)
				}
				if e = <-done; e == nil {
					t.Fatal("false success")
				}
			}
		})
	}
}

func TestListProjectionRequiresExactBinding(t *testing.T) {
	id := newEdSigner(t).Address()
	for _, tc := range []struct{ mode, name, host, want string }{
		{"off", "old", id, id}, {"large", "old", id, id}, {"legacy", "old", id, "old"},
		{"legacy", "OLD", id, id}, {"legacy", "old", "", id},
	} {
		s := NewServer("", time.Second, "")
		s.SetAuth(newEdSigner(t), nil)
		if tc.mode == "large" {
			if e := s.ConfigureManagement("", "", []string{id}); e != nil {
				t.Fatal(e)
			}
		}
		if tc.mode == "legacy" {
			if e := s.ConfigureManagement(id, "old", nil); e != nil {
				t.Fatal(e)
			}
		}
		s.manager.nodes[id] = &connectedNode{nodeSnapshot: nodeSnapshot{ID: id, HostID: tc.host, Hostname: tc.name}, conn: &nodeConn{address: id}}
		w := httptest.NewRecorder()
		s.handleListSentinels(w, httptest.NewRequest("GET", "/api/sentinels", nil))
		var listing struct {
			Nodes []sentinelSummary `json:"sentinels"`
		}
		if json.Unmarshal(w.Body.Bytes(), &listing) != nil || len(listing.Nodes) != 1 || listing.Nodes[0].ID != tc.want || listing.Nodes[0].HostID != tc.host || s.manager.ListNodes()[0].ID != id {
			t.Fatal(tc.mode, tc.name)
		}
	}
}
