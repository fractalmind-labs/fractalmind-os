package monitor

import (
	"context"
	"testing"
	"time"
)

func streamAlive(s *Scheduler, k string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.processes[k] != nil
}

// Old stop timers must only ever kill the process they were created for.
func TestR11ReplaceDoesNotKillNewProcess(t *testing.T) {
	st, s, _, _, m := setup(t, func(m *Monitor) { m.Mode = ModeStream; m.Argv = []string{"/bin/sleep", "30"} })
	s.stopGrace = 300 * time.Millisecond
	s.ensureStream(context.Background(), m)
	if err := s.StopMonitorWait(context.Background(), m.Agent, m.Name); err != nil {
		t.Fatal(err)
	}
	n := m
	n.CreatedAt = m.CreatedAt.Add(time.Second)
	if _, err := st.Put(n, true); err != nil {
		t.Fatal(err)
	}
	s.Activate(n)
	s.ensureStream(context.Background(), n)
	if !streamAlive(s, n.Key()) {
		t.Fatal("replacement did not start")
	}
	time.Sleep(600 * time.Millisecond)
	g, _ := st.Get("ops", "check")
	if !streamAlive(s, n.Key()) || g.Status != StatusActive {
		t.Errorf("replacement killed by old stop timer: status=%s", g.Status)
	}
	s.StopMonitor(n.Agent, n.Name)
	time.Sleep(100 * time.Millisecond)
}

// Pause then resume while the old process is still shutting down.
func TestR12ResumeDuringShutdown(t *testing.T) {
	st, s, _, _, m := setup(t, func(m *Monitor) {
		m.Mode = ModeStream
		m.Argv = []string{"/bin/sh", "-c", "trap 'sleep 0.2; exit 0' TERM; while :; do sleep 0.05; done"}
	})
	s.stopGrace = 600 * time.Millisecond
	s.ensureStream(context.Background(), m)
	time.Sleep(100 * time.Millisecond)
	_, _ = st.Update("ops", "check", func(x *Monitor) error { x.Status = StatusPaused; return nil })
	s.StopMonitor(m.Agent, m.Name)
	r, err := st.Resume("ops", "check", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.Activate(r)
	time.Sleep(500 * time.Millisecond)
	g, _ := st.Get("ops", "check")
	if g.Status != StatusActive {
		t.Errorf("resumed monitor became %s when the old process exited", g.Status)
	}
	s.StopMonitor(m.Agent, m.Name)
	time.Sleep(700 * time.Millisecond)
}
