//go:build !windows

package monitor

import (
	"context"
	"sync"
	"testing"
	"time"
)

// After a reboot a persisted PID may belong to another user's process. That
// must be treated as a stale record, never stop the whole gateway starting.
func TestR13ForeignPIDDoesNotBlockStart(t *testing.T) {
	st, s, _, _, m := setup(t, func(m *Monitor) { m.Mode = ModeStream; m.Argv = []string{"/bin/sleep", "30"} })
	if _, err := st.Update(m.Agent, m.Name, func(x *Monitor) error {
		x.Status, x.StreamPID, x.StreamProcessStart = StatusPaused, 1, "not the real start time"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.reapOrphanStreams(); err != nil {
		t.Fatalf("stale pid owned by another user blocks startup: %v", err)
	}
	if g, _ := st.Get(m.Agent, m.Name); g.StreamPID != 0 {
		t.Fatalf("stale pid kept: %d", g.StreamPID)
	}
}

// A pause that lands while the stream is being launched must stay a pause.
func TestR14PauseDuringLaunchStaysPaused(t *testing.T) {
	st, s, _, now, m := setup(t, func(m *Monitor) { m.Mode = ModeStream; m.Argv = []string{"/bin/sleep", "30"} })
	fixed := *now
	m.NextRunAt = fixed.Add(-time.Second) // makes ensureStream read the clock after its first check
	paused := make(chan struct{})
	var once sync.Once
	s.now = func() time.Time {
		once.Do(func() {
			go func() {
				defer close(paused)
				_, _ = st.Update(m.Agent, m.Name, func(x *Monitor) error { x.Status = StatusPaused; return nil })
				s.StopMonitor(m.Agent, m.Name)
			}()
		})
		return fixed
	}
	s.ensureStream(context.Background(), m)
	<-paused
	time.Sleep(400 * time.Millisecond)
	g, _ := st.Get(m.Agent, m.Name)
	if g.Status != StatusPaused || g.Pending != "" {
		t.Fatalf("paused monitor became %s, notice=%q", g.Status, g.Pending)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.processes[m.Key()] != nil {
		t.Fatal("paused stream is still running")
	}
}
