package monitor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func setup(t *testing.T, mut func(*Monitor)) (*Store, *Scheduler, *[]string, *time.Time, Monitor) {
	t.Helper()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := testMonitor(t, now)
	if mut != nil {
		mut(&m)
	}
	if _, err := st.Put(m, false); err != nil {
		t.Fatal(err)
	}
	d := &[]string{}
	s := NewScheduler(st, "UTC", nil, func(string) bool { return true }, func(_ context.Context, m Monitor, x string) error { *d = append(*d, m.PendingID+"|"+x); return nil })
	s.now = func() time.Time { return now }
	// This is an injected scheduler-only grace; production still uses five
	// seconds for manual StopMonitor and two seconds for gateway shutdown.
	s.stopGrace, s.waitDelay = 30*time.Millisecond, 30*time.Millisecond
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Stop(ctx)
	})
	return st, s, d, &now, m
}
func flush(st *Store, s *Scheduler, now time.Time) {
	m, _ := st.Get("ops", "check")
	if m.Pending != "" {
		s.tryDelivery(context.Background(), m, now)
	}
}

func TestR1CooldownChangedOutput(t *testing.T) {
	st, s, d, now, m := setup(t, func(m *Monitor) { m.Cooldown = "6h" })
	for i := 0; i < 4; i++ {
		s.finishPoll(m, CommandResult{Stdout: fmt.Sprintf("%dh left", 40-i)})
		flush(st, s, *now)
		*now = now.Add(time.Hour)
	}
	if len(*d) != 1 {
		t.Errorf("deliveries in cooldown=%d want 1", len(*d))
	}
}
func TestR2ReminderSameID(t *testing.T) {
	st, s, d, now, m := setup(t, nil)
	s.finishPoll(m, CommandResult{Stdout: "x"})
	flush(st, s, *now)
	*now = now.Add(2 * time.Minute)
	s.finishPoll(m, CommandResult{Stdout: "x"})
	flush(st, s, *now)
	if len(*d) != 2 {
		t.Fatalf("deliveries=%d want 2", len(*d))
	}
	if (*d)[0][:32] == (*d)[1][:32] {
		t.Error("two separate reminders share one event id")
	}
}
func TestR3RunawayTellsResume(t *testing.T) {
	st, s, d, now, m := setup(t, func(m *Monitor) { m.Cooldown = "" })
	for i := 0; i < 13; i++ {
		s.finishPoll(m, CommandResult{Stdout: fmt.Sprint(i)})
		flush(st, s, *now)
		*now = now.Add(time.Second)
	}
	last := (*d)[len(*d)-1]
	if !strings.Contains(last, "monitor resume") {
		t.Error("runaway notice lacks resume command")
	}
	if _, err := st.Resume("ops", "check", *now); err != nil {
		t.Fatal(err)
	}
	s.finishPoll(m, CommandResult{Stdout: "after resume"})
	g, _ := st.Get("ops", "check")
	if g.Status == StatusPaused {
		t.Error("re-paused by first event right after resume")
	}
}
func TestR4SteadyStreamStarves(t *testing.T) {
	st, s, d, now, m := setup(t, func(m *Monitor) { m.Mode = ModeStream; m.Cooldown = "" })
	s.processes[m.Key()] = &exec.Cmd{}
	for i := 0; i < 120; i++ {
		s.appendStream(m, "ERROR")
		s.Tick(context.Background())
		*now = now.Add(500 * time.Millisecond)
	}
	delete(s.processes, m.Key())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	_ = st
	if len(*d) == 0 {
		t.Error("60s of steady lines: nothing delivered")
	}
}
func TestR5LongLineHangs(t *testing.T) {
	st, s, _, _, m := setup(t, func(m *Monitor) {
		m.Mode = ModeStream
		m.Argv = []string{"/bin/sh", "-c", "head -c 300000 /dev/zero | tr '\\0' a; echo; echo tail; exit 3"}
	})
	s.now = time.Now
	s.ensureStream(context.Background(), m)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		g, _ := st.Get("ops", "check")
		if g.Status == StatusExited {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	g, _ := st.Get("ops", "check")
	if g.Status != StatusExited {
		t.Errorf("status=%s lines=%d: long line wedged the stream silently", g.Status, len(g.StreamLines))
	}
	s.mu.Lock()
	c := s.processes[m.Key()]
	s.mu.Unlock()
	killProcess(c)
}
func TestR6StopIgnoringTERM(t *testing.T) {
	_, s, _, _, m := setup(t, func(m *Monitor) {
		m.Mode = ModeStream
		m.Argv = []string{"/bin/sh", "-c", "trap '' TERM; while :; do sleep 0.02; done"}
	})
	s.ensureStream(context.Background(), m)
	time.Sleep(30 * time.Millisecond)
	s.StopMonitor(m.Agent, m.Name)
	time.Sleep(150 * time.Millisecond)
	s.mu.Lock()
	c := s.processes[m.Key()]
	s.mu.Unlock()
	if c != nil {
		t.Error("stream still alive after TERM grace and KILL")
		killProcess(c)
	}
}
func TestR7PollOrphanOnShutdown(t *testing.T) {
	pidf := t.TempDir() + "/pid"
	_, s, _, _, _ := setup(t, func(m *Monitor) {
		m.Argv = []string{"/bin/sh", "-c", "trap '' TERM; echo $$ > " + pidf + "; i=0; while [ $i -lt 100 ]; do sleep 0.02; i=$((i+1)); done"}
	})
	s.now = time.Now
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	c, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	st := time.Now()
	err := s.Stop(c)
	b, _ := os.ReadFile(pidf)
	pid := strings.TrimSpace(string(b))
	if pid != "" && exec.Command("kill", "-0", pid).Run() == nil {
		t.Errorf("Stop returned after %s err=%v with poll child still running", time.Since(st), err)
		_ = exec.Command("kill", "-9", pid).Run()
	}
}
func TestR8DetachedGrandchildHang(t *testing.T) {
	m := testMonitor(t, time.Now())
	m.Timeout = "20ms"
	m.Argv = []string{"/usr/bin/python3", "-c", "import os,time\nif os.fork()==0:\n os.setsid(); time.sleep(20)\n"}
	done := make(chan CommandResult, 1)
	go func() { done <- RunOnce(context.Background(), m) }()
	select {
	case r := <-done:
		t.Logf("%+v", r)
	case <-time.After(4 * time.Second):
		t.Error("RunOnce timeout still blocked: poll slot leaked")
	}
}
func TestR9QuietHoldsNotices(t *testing.T) {
	st, s, d, now, m := setup(t, func(m *Monitor) { m.Quiet = "23:00-08:00"; m.Timezone = "UTC" })
	*now = time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	_, _ = st.Update("ops", "check", func(x *Monitor) error { x.ExpiresAt = now.Add(-time.Second); return nil })
	_ = m
	s.Tick(context.Background())
	if len(*d) != 0 {
		t.Error("expiry notice delivered at 03:00 inside quiet window")
	}
}
func TestR10RestartAfterStop(t *testing.T) {
	st, _, _, _, m := setup(t, nil)
	_, _ = st.Update("ops", "check", func(x *Monitor) error { x.Status = StatusStopped; return nil })
	if _, err := st.Put(m, false); err != nil {
		t.Errorf("start after stop: %v", err)
	}
}
