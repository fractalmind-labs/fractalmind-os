package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/ws"
)

func TestLocalHealthOptIn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".local", "state", "fractalmind-envd")
	writeLocalHealth("example", ws.HealthStatus{})
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("unexpected state directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(dir, "health.json")
	for _, connected := range []bool{true, false} {
		writeLocalHealth("example", ws.HealthStatus{Connected: connected, ReconnectCount: 1})
		var report struct {
			PID      int
			Hostname string
			WS       ws.HealthStatus
		}
		data, err := os.ReadFile(filename)
		if err != nil || json.Unmarshal(data, &report) != nil || report.PID != os.Getpid() || report.Hostname != "example" || report.WS.Connected != connected || report.WS.ReconnectCount != 1 {
			t.Fatalf("invalid health snapshot: %s (%v)", data, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected leftover temporary file")
	}
	st, err := os.Stat(filename)
	if err != nil || st.Mode().Perm()&0077 != 0 {
		t.Fatal("expected a private health file")
	}
}
