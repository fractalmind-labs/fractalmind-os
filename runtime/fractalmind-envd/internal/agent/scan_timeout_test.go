package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestTmuxScanDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX fixture")
	}
	original := tmuxBinary()
	t.Cleanup(func() { tmuxPath = original })
	tmuxPath = filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(tmuxPath, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	scanner := NewScanner("tmux")
	scanner.timeout = 100 * time.Millisecond
	for _, run := range []func() error{func() error { _, err := scanner.Scan(); return err }, func() error { return scanner.RestartAgent("example") }} {
		if err := run(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected a timeout, got %v", err)
		}
	}
}
