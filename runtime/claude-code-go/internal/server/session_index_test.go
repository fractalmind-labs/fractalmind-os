package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Other processes read the index while the server updates it.
func TestSessionIndexIsNeverSeenHalfWritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.json")
	store := newSessionIndexStore(path)
	if err := store.touch("first", "/tmp/work"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 300; i++ {
			if err := store.setStatus("first", "/tmp/work", fmt.Sprintf("status-%d", i)); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for running := true; running; {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			running = false
		default:
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var index map[string]sessionIndexEntry
		if err := json.Unmarshal(data, &index); err != nil || len(index) != 1 {
			t.Fatalf("read a partial index (%d bytes): %v", len(data), err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("temporary files left behind: %v %v", files, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("index must stay private: %v %v", info.Mode(), err)
	}
}
