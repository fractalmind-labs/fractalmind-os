package localruntime

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalbot/internal/monitor"
)

// Monitor occurrences with identical text must retain distinct durable inbox
// identities. This exercises the real relay dedupe index, not merely a mock
// delivery callback.
func TestMonitorSameTextTwiceReachesRelayTwice(t *testing.T) {
	inbox := filepath.Join(t.TempDir(), "inbox")
	if err := prepareRelayInbox(inbox); err != nil {
		t.Fatal(err)
	}
	m := monitor.Monitor{Agent: "ops", Name: "disk", CreatedAt: time.Now().UTC()}
	for _, id := range []string{monitor.EventID(m, "90% full"), monitor.EventID(m, "90% full")} {
		env := Envelope{ID: id, Channel: "monitor", Source: "monitor", SelectedAgent: "ops", Text: "90% full"}
		if _, err := WriteInbox(inbox, env, "90% full"); err != nil {
			t.Fatal(err)
		}
	}
	var delivered []string
	n, err := drainInboxWithOptions(inbox, BatchOptions{Disabled: true}, func(prompt string) error { delivered = append(delivered, prompt); return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(delivered) != 2 {
		t.Fatalf("relay delivered %d/%d identical monitor events", n, len(delivered))
	}
}
