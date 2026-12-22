package monitor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPollDoesNotExecuteDuringQuietHours(t *testing.T) {
	st, s, _, now, m := setup(t, func(m *Monitor) {
		m.Quiet, m.Timezone, m.NextRunAt = "23:00-08:00", "UTC", time.Time{}
		m.Argv = []string{"/bin/sh", "-c", "echo ran > " + filepath.Join(t.TempDir(), "ran")}
	})
	_ = st
	*now = time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	marker := strings.TrimPrefix(m.Argv[2], "echo ran > ")
	s.Tick(context.Background())
	time.Sleep(40 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("poll command ran inside quiet window: %v", err)
	}
	got, err := st.Get(m.Agent, m.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !got.NextRunAt.Equal(time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("next run=%s, want quiet release", got.NextRunAt)
	}
}

func TestStreamBatchesQuietLinesAndDropsBoundedly(t *testing.T) {
	st, s, d, now, m := setup(t, func(m *Monitor) {
		m.Mode, m.Every, m.Quiet, m.Timezone = ModeStream, "", "23:00-08:00", "UTC"
	})
	s.processes[m.Key()] = nil // prevent process launch while exercising buffering.
	*now = time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	for i := 0; i < maxStreamLines+10; i++ {
		s.appendStream(m, "line")
	}
	*now = now.Add(time.Second)
	s.Tick(context.Background())
	got, err := st.Get(m.Agent, m.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.StreamLines) != maxStreamLines || got.DroppedLines != 10 {
		t.Fatalf("buffered lines=%d dropped=%d", len(got.StreamLines), got.DroppedLines)
	}
	if len(*d) != 0 {
		t.Fatal("quiet stream output was delivered")
	}
	*now = time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	s.Tick(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*d) != 1 || !strings.Contains((*d)[0], "dropped 10") {
		t.Fatalf("delivery=%q", *d)
	}
}

func TestStreamBatchSurvivesStoreRestart(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := testMonitor(t, now)
	m.Mode, m.Every = ModeStream, ""
	if _, err := st.Put(m, false); err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(st, "UTC", nil, func(string) bool { return true }, nil)
	s.now = func() time.Time { return now }
	s.appendStream(m, "persist me")
	now = now.Add(time.Second)
	s.commitStreamBatch(m, now, false)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var got []string
	s = NewScheduler(st, "UTC", nil, func(string) bool { return true }, func(_ context.Context, _ Monitor, text string) error { got = append(got, text); return nil })
	s.now = func() time.Time { return now }
	persisted, _ := st.Get(m.Agent, m.Name)
	s.flushStream(persisted, now)
	persisted, _ = st.Get(m.Agent, m.Name)
	s.tryDelivery(context.Background(), persisted, now)
	if len(got) != 1 || !strings.Contains(got[0], "persist me") {
		t.Fatalf("restart delivery=%q", got)
	}
}

func TestListSummaryAndOutputBounds(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	for i := 0; i < 20; i++ {
		m := testMonitor(t, now)
		m.Name = "m" + strings.Repeat("x", i) + "a"
		if i == 0 {
			m.Name = "m0"
		}
		m.Runs = []Run{{Kind: "failure", Stdout: strings.Repeat("x", 64<<10), Stderr: strings.Repeat("y", 64<<10)}}
		m.Path, m.Cwd, m.PendingOutput = "/secret/path", "/secret/cwd", strings.Repeat("z", 64<<10)
		if _, err := st.Put(m, false); err != nil {
			t.Fatal(err)
		}
	}
	summary := st.ListSummary("ops", true)
	data, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= 128<<10 {
		t.Fatalf("summary is %d bytes", len(data))
	}
	for _, m := range summary {
		if len(m.Runs) != 0 || m.Path != "" || m.Cwd != "" || m.PendingOutput != "" {
			t.Fatalf("list leaked detail: %#v", m)
		}
	}
	if got := capUTF8(strings.Repeat("你", 100), 17); !utf8.ValidString(got) {
		t.Fatalf("not UTF-8 after truncation: %q", got)
	}
}

func TestTimedOutPollKillsGrandchild(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires /bin/sh")
	}
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	m := testMonitor(t, time.Now())
	m.Timeout = "20ms"
	m.Argv = []string{"/bin/sh", "-c", "sleep 30 & echo $! > " + pidFile + "; wait"}
	result := RunOnce(context.Background(), m)
	if !result.TimedOut {
		t.Fatalf("result=%+v", result)
	}
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run(); err == nil {
		_ = exec.Command("kill", "-9", strings.TrimSpace(string(pid))).Run()
		t.Fatal("timed-out poll left its grandchild alive")
	}
}

func TestNegativeDurationsAndIdenticalRetryAreRejectedOrPreserved(t *testing.T) {
	base := Spec{Agent: "ops", Name: "negative", Argv: []string{"/bin/echo"}, Every: "10s", Cwd: t.TempDir(), Path: os.Getenv("PATH"), Expires: "0"}
	badCooldown := base
	badCooldown.Cooldown = "-1h"
	if _, err := ValidateSpec(badCooldown, time.Now()); err == nil {
		t.Fatal("negative cooldown accepted")
	}
	badExpiry := base
	badExpiry.Expires = "-1h"
	if _, err := ValidateSpec(badExpiry, time.Now()); err == nil {
		t.Fatal("negative expiry accepted")
	}

	_, s, _, now, m := setup(t, nil)
	s.queue(&m, "event", "same", *now)
	m.DeliveryAttempts, m.NextDeliveryAt = 3, now.Add(time.Minute)
	beforeID, beforeAt := m.PendingID, m.NextDeliveryAt
	s.queue(&m, "event", "same", *now)
	if m.PendingID != beforeID || !m.NextDeliveryAt.Equal(beforeAt) || m.DeliveryAttempts != 3 {
		t.Fatalf("identical retry was reset: %#v", m)
	}
}

func TestDeliveryRaceRecordsOldEventAndKeepsNewPending(t *testing.T) {
	st, s, _, now, m := setup(t, func(m *Monitor) { m.Cooldown = "1h" })
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	calls := 0
	s.deliver = func(_ context.Context, _ Monitor, _ string) error {
		calls++
		close(started)
		<-release
		return nil
	}
	s.finishPoll(m, CommandResult{Stdout: "old event"})
	old, _ := st.Get(m.Agent, m.Name)
	go func() { s.tryDelivery(context.Background(), old, *now); close(done) }()
	<-started
	_, err := st.Update(m.Agent, m.Name, func(x *Monitor) error { s.queue(x, "event", "new event", *now); return nil })
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	got, err := st.Get(m.Agent, m.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastDeliveryAt.IsZero() || got.LastDelivered != "old event" {
		t.Fatalf("old delivery was lost: %#v", got)
	}
	if got.PendingOutput != "new event" {
		t.Fatalf("new pending event was lost: %#v", got)
	}
	*now = now.Add(time.Minute)
	s.tryDelivery(context.Background(), got, *now)
	if calls != 1 {
		t.Fatalf("cooldown did not hold replacement event; calls=%d", calls)
	}
}

func TestTailBufferKeepsNewestStderr(t *testing.T) {
	var b tailBuffer
	b.limit = 64
	_, _ = b.Write([]byte(strings.Repeat("old-", 30) + "NEWEST-STDERR"))
	got := b.String()
	if len(got) > b.limit {
		t.Fatalf("stderr bound exceeded: %d", len(got))
	}
	if !strings.HasPrefix(got, "[truncated monitor output]") || !strings.HasSuffix(got, "NEWEST-STDERR") {
		t.Fatalf("tail lost newest stderr: %q", got)
	}
}

func TestExitOneFailureExplainsQuietSuccess(t *testing.T) {
	message := failureMessage(CommandResult{ExitCode: 1}, "")
	if !strings.Contains(message, "exit 0 with no output") {
		t.Fatalf("missing quiet-success hint: %q", message)
	}
}

func TestSummaryOmitsZeroTimesAndCommandFields(t *testing.T) {
	st, _, _, _, m := setup(t, nil)
	summary := st.ListSummary(m.Agent, true)
	data, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, unwanted := range []string{"0001-01-01T00:00:00Z", `"argv"`, `"cwd"`} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("summary contains %q: %s", unwanted, text)
		}
	}
}

func TestCrashRecoveryReapsOnlyMatchingStreamProcess(t *testing.T) {
	if _, err := os.Stat("/bin/sleep"); err != nil {
		t.Skip("requires /bin/sleep")
	}
	now := time.Now().UTC()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := testMonitor(t, now)
	m.Mode, m.Every, m.NextRunAt = ModeStream, "", time.Time{}
	m.Argv = []string{"/bin/sleep", "30"}
	old := exec.Command(m.Argv[0], m.Argv[1:]...)
	prepareProcess(old)
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	start, err := streamProcessStart(old.Process.Pid)
	if err != nil {
		killProcess(old)
		_ = old.Wait()
		t.Fatal(err)
	}
	m.StreamPID, m.StreamProcessStart = old.Process.Pid, start
	if _, err := st.Put(m, false); err != nil {
		killProcess(old)
		_ = old.Wait()
		t.Fatal(err)
	}
	s := NewScheduler(st, "UTC", nil, func(string) bool { return true }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		killProcess(old)
		_ = old.Wait()
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- old.Wait() }()
	select {
	case <-waited:
	case <-time.After(time.Second):
		killProcess(old)
		t.Fatal("crash recovery left matching old stream alive")
	}
	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err := s.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
}

func TestCrashRecoveryNeverKillsPIDWithoutMatchingStartTime(t *testing.T) {
	if _, err := os.Stat("/bin/sleep"); err != nil {
		t.Skip("requires /bin/sleep")
	}
	cmd := exec.Command("/bin/sleep", "30")
	prepareProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { killProcess(cmd); _ = cmd.Wait() }()
	start, err := streamProcessStart(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	matched, err := killPersistedStreamGroup(cmd.Process.Pid, start+"-different")
	if err != nil || matched {
		t.Fatalf("mismatched identity result matched=%v err=%v", matched, err)
	}
	if err := cmd.Process.Signal(os.Signal(syscall.Signal(0))); err != nil {
		t.Fatalf("mismatched start killed live pid: %v", err)
	}
}
