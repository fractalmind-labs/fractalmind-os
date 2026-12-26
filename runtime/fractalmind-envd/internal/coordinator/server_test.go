package coordinator

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/agent"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
	"github.com/gorilla/websocket"
)

func TestCoordinatorListsRegisteredWorkers(t *testing.T) {
	server := NewServer(":0", time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()

	registerWorker(t, conn, "node-1", "worker-a", "1.2.3", heartbeat.Payload{
		HostID:    "node-1",
		Hostname:  "worker-a",
		Timestamp: time.Now(),
		Agents: []agent.Agent{
			{ID: "EMP_0001", Session: "EMP_0001", Status: "running"},
		},
		System: heartbeat.SystemInfo{
			OS:     "linux",
			Arch:   "amd64",
			NumCPU: 8,
		},
		Uptime: 42,
	})

	waitForSentinel(t, testServer.URL, "node-1", nil)

	body := httpGet(t, testServer.URL+"/api/sentinels")

	var raw struct {
		Sentinels []map[string]interface{} `json:"sentinels"`
		Count     int                      `json:"count"`
	}
	decodeJSON(t, body, &raw)

	if raw.Count != 1 {
		t.Fatalf("count = %d, want 1", raw.Count)
	}
	if len(raw.Sentinels) != 1 {
		t.Fatalf("len(sentinels) = %d, want 1", len(raw.Sentinels))
	}
	if _, ok := raw.Sentinels[0]["agent_count"]; !ok {
		t.Fatal("agent_count missing from sentinel summary")
	}
	if _, ok := raw.Sentinels[0]["agents"]; ok {
		t.Fatal("agents field should not be present in sentinel summary response")
	}

	var resp struct {
		Sentinels []sentinelSummary `json:"sentinels"`
		Count     int               `json:"count"`
	}
	decodeJSON(t, body, &resp)

	if resp.Sentinels[0].Hostname != "worker-a" {
		t.Fatalf("hostname = %q, want worker-a", resp.Sentinels[0].Hostname)
	}
	if resp.Sentinels[0].AgentCount != 1 {
		t.Fatalf("agent_count = %d, want 1", resp.Sentinels[0].AgentCount)
	}
	if resp.Sentinels[0].System == nil || resp.Sentinels[0].System.OS != "linux" {
		t.Fatalf("unexpected system payload: %+v", resp.Sentinels[0].System)
	}
}

func TestCoordinatorAdvertisesDesktopURL(t *testing.T) {
	server := NewServer(":0", time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()

	const want = "https://desk.example.com"
	registerWorkerWithDesktop(t, conn, "node-d", "worker-d", "dev", want, heartbeat.Payload{})
	waitForSentinel(t, testServer.URL, "node-d", nil)

	body := httpGet(t, testServer.URL+"/api/sentinels")
	var resp struct {
		Sentinels []sentinelSummary `json:"sentinels"`
	}
	decodeJSON(t, body, &resp)

	if len(resp.Sentinels) != 1 {
		t.Fatalf("len(sentinels) = %d, want 1", len(resp.Sentinels))
	}
	if resp.Sentinels[0].DesktopURL != want {
		t.Fatalf("desktop_url = %q, want %q", resp.Sentinels[0].DesktopURL, want)
	}
}

func TestCoordinatorDesktopSignalRelay(t *testing.T) {
	server := NewServer(":0", 2*time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()

	registerWorker(t, conn, "node-sig", "worker-sig", "dev", heartbeat.Payload{})

	// Worker side: answer one desktop_signal by echoing a canned SDP answer.
	done := make(chan struct{})
	go func() {
		defer close(done)
		var msg ws.Message
		if err := conn.ReadJSON(&msg); err != nil {
			t.Errorf("read desktop_signal: %v", err)
			return
		}
		if msg.Type != "desktop_signal" {
			t.Errorf("message type = %q, want desktop_signal", msg.Type)
			return
		}
		var sig ws.DesktopSignalPayload
		if err := json.Unmarshal(msg.Payload, &sig); err != nil {
			t.Errorf("decode desktop_signal: %v", err)
			return
		}
		if sig.Method != http.MethodPost || sig.Path != "/offer" {
			t.Errorf("got %s %s, want POST /offer", sig.Method, sig.Path)
		}
		sendWSMessage(t, conn, ws.Message{
			Type: "desktop_signal_result",
			Payload: mustRawJSON(desktopSignalResult{
				RequestID: sig.RequestID,
				Status:    http.StatusOK,
				Body:      json.RawMessage(`{"answer":"ok"}`),
			}),
		})
	}()

	waitForSentinel(t, testServer.URL, "node-sig", nil)

	status, body := httpPostRaw(t, testServer.URL+"/api/sentinels/node-sig/desktop/offer", []byte(`{"offer":"sdp"}`))
	<-done

	if status != http.StatusOK {
		t.Fatalf("relay status = %d, want 200 (body=%s)", status, body)
	}
	if !strings.Contains(string(body), `"answer":"ok"`) {
		t.Fatalf("relay body = %s, want answer echoed", body)
	}
}

func TestCoordinatorDesktopStatusRelay(t *testing.T) {
	server := NewServer(":0", 2*time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()

	registerWorker(t, conn, "node-status", "worker-status", "dev", heartbeat.Payload{})

	done := make(chan struct{})
	go func() {
		defer close(done)
		var msg ws.Message
		if err := conn.ReadJSON(&msg); err != nil {
			t.Errorf("read desktop_signal: %v", err)
			return
		}
		var sig ws.DesktopSignalPayload
		if err := json.Unmarshal(msg.Payload, &sig); err != nil {
			t.Errorf("decode desktop_signal: %v", err)
			return
		}
		if sig.Method != http.MethodGet || sig.Path != "/status" {
			t.Errorf("got %s %s, want GET /status", sig.Method, sig.Path)
		}
		sendWSMessage(t, conn, ws.Message{
			Type: "desktop_signal_result",
			Payload: mustRawJSON(desktopSignalResult{
				RequestID: sig.RequestID,
				Status:    http.StatusOK,
				Body:      json.RawMessage(`{"ok":true,"turn_enabled":true}`),
			}),
		})
	}()

	waitForSentinel(t, testServer.URL, "node-status", nil)
	body := httpGet(t, testServer.URL+"/api/sentinels/node-status/desktop/status")
	<-done
	if !strings.Contains(string(body), `"turn_enabled":true`) {
		t.Fatalf("status body = %s, want turn_enabled", body)
	}
}

func TestCoordinatorRejectsUnsignedCommandsEvenWithBearerToken(t *testing.T) {
	server := NewServer(":0", time.Second, "transport-only")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()
	for _, operation := range []string{"status", "logs", "restart", "kill", "shell", "start", "stop", "assign"} {
		t.Run(operation, func(t *testing.T) {
			status, body := httpPostJSONWithHeaders(t, testServer.URL+"/api/sentinels/any/command", commandRequest{
				Command: operation, Args: "echo forbidden",
			}, map[string]string{"Authorization": "Bearer transport-only"})
			if status != http.StatusGone || !strings.Contains(string(body), "unsigned_command_disabled") {
				t.Fatalf("status=%d body=%s", status, body)
			}
		})
	}
}

func TestCoordinatorRelaysLegacyCommandsWhenUnsignedAllowed(t *testing.T) {
	server := NewServer(":0", 2*time.Second, "")
	server.SetAllowUnsignedCommands(true)
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()

	registerWorker(t, conn, "node-legacy", "worker-legacy", "dev", heartbeat.Payload{})

	commandDone := make(chan struct{})
	go func() {
		defer close(commandDone)

		var msg ws.Message
		if err := conn.ReadJSON(&msg); err != nil {
			t.Errorf("read command: %v", err)
			return
		}

		var payload ws.CommandPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Errorf("decode command payload: %v", err)
			return
		}
		if payload.Command != "status" || payload.AgentID != "agent-legacy" || payload.Args != "-n 5" {
			t.Errorf("relayed legacy command = %q agent=%q args=%q", payload.Command, payload.AgentID, payload.Args)
		}

		sendWSMessage(t, conn, ws.Message{
			Type: "command_result",
			Payload: mustRawJSON(commandResultPayload{
				RequestID: payload.RequestID,
				Result: map[string]interface{}{
					"success": true,
				},
			}),
		})
	}()

	waitForSentinel(t, testServer.URL, "node-legacy", nil)
	body := httpPostJSON(t, testServer.URL+"/api/sentinels/node-legacy/command", commandRequest{
		Command: "status", AgentID: "agent-legacy", Args: "-n 5",
	})
	<-commandDone

	var resp struct {
		Success bool `json:"success"`
	}
	decodeJSON(t, body, &resp)
	if !resp.Success {
		t.Fatalf("legacy command was not relayed: %s", body)
	}
}

func TestCoordinatorNodeCommandProxy(t *testing.T) {
	server := NewServer(":0", 2*time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()

	registerWorker(t, conn, "node-signed", "worker-signed", "dev", heartbeat.Payload{})

	rawCommand := json.RawMessage(`{"version":"1","command_id":"cmd-1","target":{"node_id":"node-signed"}}`)
	commandDone := make(chan struct{})
	go func() {
		defer close(commandDone)

		var msg ws.Message
		if err := conn.ReadJSON(&msg); err != nil {
			t.Errorf("read command: %v", err)
			return
		}

		var payload ws.CommandPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Errorf("decode command payload: %v", err)
			return
		}
		if payload.Command != "signed_command" {
			t.Errorf("command = %q, want signed_command", payload.Command)
		}
		if payload.AgentID != "" {
			t.Errorf("agent_id = %q, want empty", payload.AgentID)
		}

		var got, want interface{}
		if err := json.Unmarshal([]byte(payload.Args), &got); err != nil {
			t.Errorf("decode proxied node command: %v", err)
			return
		}
		if err := json.Unmarshal(rawCommand, &want); err != nil {
			t.Errorf("decode test node command: %v", err)
			return
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("proxied node command = %#v, want %#v", got, want)
		}

		sendWSMessage(t, conn, ws.Message{
			Type: "command_result",
			Payload: mustRawJSON(commandResultPayload{
				RequestID: payload.RequestID,
				Result: map[string]interface{}{
					"success": true,
				},
			}),
		})
	}()

	waitForSentinel(t, testServer.URL, "node-signed", nil)
	body := httpPostJSON(t, testServer.URL+"/api/sentinels/node-signed/command", commandRequest{
		NodeCommand: rawCommand,
	})
	<-commandDone

	var resp struct {
		Success bool `json:"success"`
	}
	decodeJSON(t, body, &resp)
	if !resp.Success {
		t.Fatal("expected success=true")
	}
}

func TestCoordinatorRejectsMixedNodeCommandAndLegacyFields(t *testing.T) {
	server := NewServer(":0", time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	status, body := httpPostJSONWithHeaders(t, testServer.URL+"/api/sentinels/node-signed/command", commandRequest{
		Command:     "status",
		NodeCommand: json.RawMessage(`{"version":"1"}`),
	}, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("mixed command status = %d, want %d, body=%s", status, http.StatusBadRequest, body)
	}
	if !strings.Contains(string(body), "cannot be combined") {
		t.Fatalf("mixed command body = %s, want conflict error", body)
	}
}

func TestCoordinatorNodeCommandBoundaryRejectsAmbiguousJSON(t *testing.T) {
	server := NewServer(":0", time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "present empty legacy field",
			body: `{"node_command":{},"command":""}`,
			want: "cannot be combined",
		},
		{
			name: "null node command",
			body: `{"node_command":null,"command":"status"}`,
			want: "must be a JSON object",
		},
		{
			name: "trailing top level value",
			body: `{"command":"status"}{"command":"status"}`,
			want: "invalid request body",
		},
		{
			name: "unknown field",
			body: `{"command":"status","future":true}`,
			want: "invalid request body",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := httpPostRaw(t, testServer.URL+"/api/sentinels/node-boundary/command", []byte(tt.body))
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body=%s", status, http.StatusBadRequest, body)
			}
			if !strings.Contains(string(body), tt.want) {
				t.Fatalf("body = %s, want %q", body, tt.want)
			}
		})
	}
}

func TestCoordinatorAPITokenAuthOnHealthAndSentinels(t *testing.T) {
	server := NewServer(":0", time.Second, "test-token")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()
	registerWorker(t, conn, "node-auth", "worker-auth", "dev", heartbeat.Payload{})

	status, _ := httpGetWithHeaders(t, testServer.URL+"/api/health", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("GET /api/health without token status = %d, want %d", status, http.StatusUnauthorized)
	}

	status, _ = httpGetWithHeaders(t, testServer.URL+"/api/sentinels", map[string]string{
		"Authorization": "Bearer wrong-token",
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("GET /api/sentinels with wrong token status = %d, want %d", status, http.StatusUnauthorized)
	}

	waitForSentinel(t, testServer.URL, "node-auth", map[string]string{
		"Authorization": "Bearer test-token",
	})

	status, body := httpGetWithHeaders(t, testServer.URL+"/api/sentinels", map[string]string{
		"Authorization": "Bearer test-token",
	})
	if status != http.StatusOK {
		t.Fatalf("GET /api/sentinels with token status = %d, want %d, body=%s", status, http.StatusOK, string(body))
	}

	var resp struct {
		Count int `json:"count"`
	}
	decodeJSON(t, body, &resp)
	if resp.Count != 1 {
		t.Fatalf("count = %d, want 1", resp.Count)
	}
}

func TestCoordinatorAPITokenAuthOnCommandEndpoint(t *testing.T) {
	server := NewServer(":0", 2*time.Second, "command-token")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	conn := dialTestWebSocket(t, testServer.URL)
	defer conn.Close()
	registerWorker(t, conn, "node-command", "worker-command", "dev", heartbeat.Payload{})

	status, _ := httpPostJSONWithHeaders(t, testServer.URL+"/api/sentinels/node-command/command", commandRequest{
		Command: "signed_command",
		Args:    `{"version":"1","signature":"validated-by-envd"}`,
	}, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("POST /api/sentinels/{id}/command without token status = %d, want %d", status, http.StatusUnauthorized)
	}

	commandDone := make(chan struct{})
	go func() {
		defer close(commandDone)

		var msg ws.Message
		if err := conn.ReadJSON(&msg); err != nil {
			t.Errorf("read command: %v", err)
			return
		}
		if msg.Type != "command" {
			t.Errorf("message type = %q, want command", msg.Type)
			return
		}

		var payload ws.CommandPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Errorf("decode command payload: %v", err)
			return
		}

		sendWSMessage(t, conn, ws.Message{
			Type: "command_result",
			Payload: mustRawJSON(commandResultPayload{
				RequestID: payload.RequestID,
				Result: map[string]interface{}{
					"success": true,
					"output":  "ok\n",
				},
			}),
		})
	}()

	waitForSentinel(t, testServer.URL, "node-command", map[string]string{
		"Authorization": "Bearer command-token",
	})

	status, body := httpPostJSONWithHeaders(t, testServer.URL+"/api/sentinels/node-command/command", commandRequest{
		Command: "signed_command",
		Args:    `{"version":"1","signature":"validated-by-envd"}`,
	}, map[string]string{
		"Authorization": "Bearer command-token",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /api/sentinels/{id}/command with token status = %d, want %d, body=%s", status, http.StatusOK, string(body))
	}
	<-commandDone

	var resp struct {
		Success bool   `json:"success"`
		Output  string `json:"output"`
	}
	decodeJSON(t, body, &resp)
	if !resp.Success {
		t.Fatal("expected success=true")
	}
	if resp.Output != "ok\n" {
		t.Fatalf("output = %q, want ok\\n", resp.Output)
	}
}

func TestCoordinatorAPITokenUnsetKeepsCompatibility(t *testing.T) {
	server := NewServer(":0", time.Second, "")
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	status, body := httpGetWithHeaders(t, testServer.URL+"/api/health", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/health status = %d, want %d, body=%s", status, http.StatusOK, string(body))
	}
}

func waitForSentinel(t *testing.T, baseURL, id string, headers map[string]string) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status, _ := httpGetWithHeaders(t, baseURL+"/api/sentinels/"+id, headers)
		if status == http.StatusOK {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timeout waiting for sentinel %q to be registered", id)
}

func registerWorker(t *testing.T, conn *websocket.Conn, hostID, hostname, version string, hb heartbeat.Payload) {
	t.Helper()
	registerWorkerWithDesktop(t, conn, hostID, hostname, version, "", hb)
}

func registerWorkerWithDesktop(t *testing.T, conn *websocket.Conn, hostID, hostname, version, desktopURL string, hb heartbeat.Payload) {
	t.Helper()

	sendWSMessage(t, conn, ws.Message{
		Type: "register",
		Payload: mustRawJSON(registerPayload{
			HostID:     hostID,
			Hostname:   hostname,
			Version:    version,
			DesktopURL: desktopURL,
		}),
	})

	if hb.HostID == "" && hb.Hostname == "" && hb.Timestamp.IsZero() && hb.System == (heartbeat.SystemInfo{}) &&
		hb.Uptime == 0 && len(hb.Agents) == 0 && hb.RelayLoad == nil {
		return
	}

	sendWSMessage(t, conn, ws.Message{
		Type:    "heartbeat",
		Payload: mustRawJSON(hb),
	})
}

func dialTestWebSocket(t *testing.T, serverURL string) *websocket.Conn {
	t.Helper()

	wsURL := "ws" + strings.TrimPrefix(serverURL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	return conn
}

func sendWSMessage(t *testing.T, conn *websocket.Conn, msg ws.Message) {
	t.Helper()
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatalf("write websocket message: %v", err)
	}
}

func httpGet(t *testing.T, url string) []byte {
	t.Helper()

	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s status = %d, body=%s", url, resp.StatusCode, string(body))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET response: %v", err)
	}
	return body
}

func httpPostJSON(t *testing.T, url string, payload interface{}) []byte {
	t.Helper()

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s status = %d, body=%s", url, resp.StatusCode, string(body))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read POST response: %v", err)
	}
	return body
}

func httpPostRaw(t *testing.T, url string, data []byte) (int, []byte) {
	t.Helper()

	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func httpGetWithHeaders(t *testing.T, url string, headers map[string]string) (int, []byte) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new GET request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	return httpDo(t, req)
}

func httpPostJSONWithHeaders(t *testing.T, url string, payload interface{}, headers map[string]string) (int, []byte) {
	t.Helper()

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("new POST request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	return httpDo(t, req)
}

func httpDo(t *testing.T, req *http.Request) (int, []byte) {
	t.Helper()

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	return resp.StatusCode, body
}

func decodeJSON(t *testing.T, body []byte, out interface{}) {
	t.Helper()
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
}

func TestOmitDesktopStatusOnLegacyTokenCoordinator(t *testing.T) {
	s := NewServer(":0", time.Second, "test-only")
	defer s.manager.Close()
	s.SetAuth(newEdSigner(t), nil)
	if s.OmitDesktopStatus() || s.allowUnsignedCommands {
		t.Fatal("changed the default command policy")
	}
	noToken := NewServer(":0", time.Second, "")
	defer noToken.manager.Close()
	noToken.SetAllowUnsignedCommands(true)
	noToken.SetAuth(newEdSigner(t), nil)
	if noToken.OmitDesktopStatus() {
		t.Fatal("missing API token")
	}
	s.SetAllowUnsignedCommands(true)
	before := s.Handler()
	if !s.OmitDesktopStatus() {
		t.Fatal("failed to restrict routes")
	}
	after := s.Handler()
	request := func(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/sentinels/fixture/desktop/"+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	for _, token := range []string{"", "wrong"} {
		if request(after, "GET", "status", token).Code != http.StatusUnauthorized {
			t.Fatal("changed token protection")
		}
	}
	got := request(after, "GET", "status", "test-only")
	if got.Code != 404 || got.Body.String() != "404 page not found\n" {
		t.Fatal("desktop status still registered")
	}
	if request(before, "GET", "status", "test-only").Body.String() == got.Body.String() {
		t.Fatal("default route lost")
	}
	for path, method := range map[string]string{"ice": "GET", "offer": "POST"} {
		a, b := request(before, method, path, "test-only"), request(after, method, path, "test-only")
		if a.Code != b.Code || a.Body.String() != b.Body.String() || a.Body.String() == got.Body.String() {
			t.Fatal("other desktop route changed")
		}
	}
}
