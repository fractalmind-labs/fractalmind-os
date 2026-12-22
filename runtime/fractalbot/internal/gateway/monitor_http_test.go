package gateway

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMonitorAPIOptInAuthAndRequestGuards(t *testing.T) {
	server, err := newTestServer(t)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	server.config.Monitors.Enabled = true
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/monitors", server.handleMonitors)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	body := []byte(`{"agent":"ops","name":"guard","argv":["/bin/echo","ok"],"every":"10s","cwd":"/tmp","path":"/usr/bin:/bin"}`)
	request := func(method string) *http.Request {
		r, err := http.NewRequest(method, ts.URL+"/api/v1/monitors", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	resp, err := http.DefaultClient.Do(request(http.MethodPost))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token=%d", resp.StatusCode)
	}
	r := request(http.MethodPost)
	r.Header.Set("Authorization", "Bearer "+hex.EncodeToString(server.monitorToken))
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("origin=%d", resp.StatusCode)
	}
	r = request(http.MethodPost)
	r.Header.Set("Authorization", "Bearer "+hex.EncodeToString(server.monitorToken))
	resp, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("content type=%d", resp.StatusCode)
	}
	r = request(http.MethodPost)
	r.Header.Set("Authorization", "Bearer "+hex.EncodeToString(server.monitorToken))
	r.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start=%d", resp.StatusCode)
	}

	r, err = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/monitors", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET token=%d", resp.StatusCode)
	}
	server.config.Monitors.Enabled = false
	r, err = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/monitors", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+hex.EncodeToString(server.monitorToken))
	resp, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("disabled=%d", resp.StatusCode)
	}
}
