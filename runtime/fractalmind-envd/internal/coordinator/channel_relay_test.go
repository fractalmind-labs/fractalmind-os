package coordinator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnlyADeviceThatManagesHostsReachesTheChannelRoute(t *testing.T) {
	host := "0x" + strings.Repeat("5", 64)
	body := `{"op":"status"}`
	for _, mode := range []string{"valid", "replay", "body changed", "command path", "other scope", "another Host"} {
		t.Run(mode, func(t *testing.T) {
			a, device, request, _ := deviceReadFixture(t)
			hash := sha256.Sum256([]byte(body))
			request.Method, request.Path, request.CommandScope, request.CommandHash = "POST", "/api/sentinels/"+host+"/channel", "channel", hex.EncodeToString(hash[:])
			if request.RequiredDeviceAction() != 4 {
				t.Fatal("a device that cannot manage Hosts is enough")
			}
			refused := func(r DeviceReadRequest) {
				raw, _ := json.Marshal(r)
				w := httptest.NewRecorder()
				a.issue(w, httptest.NewRequest("POST", "/api/device-challenge", strings.NewReader(string(raw))))
				if w.Code != 400 {
					t.Fatal(w.Code)
				}
			}
			switch mode {
			case "command path":
				// The weaker check of this scope must not open the command route.
				request.Path = "/api/sentinels/" + host + "/command"
				refused(request)
				return
			case "other scope":
				request.CommandScope = "control"
				refused(request)
				return
			}
			challenge := issueRead(t, a, request)
			sent, path := body, request.Path
			if mode == "body changed" {
				sent = `{"op":"statux"}`
			}
			if mode == "another Host" {
				path = "/api/sentinels/0x" + strings.Repeat("6", 64) + "/channel"
			}
			calls := 0
			handler := a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if got, err := io.ReadAll(r.Body); err != nil || string(got) != body {
					t.Fatal("the Host gets other bytes than the device signed")
				}
				w.Write([]byte(`{"code":"ok"}`))
			}))
			send := func() int {
				incoming := httptest.NewRequest("POST", path, strings.NewReader(sent))
				incoming.Header.Set("Authorization", proofRead(t, device, challenge))
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, incoming)
				return w.Code
			}
			code := send()
			if ok := mode == "valid" || mode == "replay"; ok != (code == 200 && calls == 1) {
				t.Fatal(code, calls)
			}
			if mode == "replay" && (send() != 403 || calls != 1) {
				t.Fatal("one proof sent the message twice")
			}
		})
	}
}

func TestABearerTokenCannotReachAHostsChannels(t *testing.T) {
	server := NewServer("127.0.0.1:0", 0, "token")
	request := httptest.NewRequest("POST", "/api/sentinels/0x"+strings.Repeat("5", 64)+"/channel", strings.NewReader(`{"op":"status"}`))
	request.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, request)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "device_proof_required") {
		t.Fatal(w.Code, w.Body.String())
	}
}
