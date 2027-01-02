package hostresources

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestParsersReadRealOutputAndRefuseAnythingElse(t *testing.T) {
	idle, total, err := parseProcStat("cpu  100 5 50 800 20 1 2 3 40 4\ncpu0 1 1 1 1\n")
	if err != nil || idle != 820 || total != 981 {
		t.Fatal(idle, total, err)
	}
	memory, available, err := parseMeminfo("MemTotal:       16384000 kB\nMemFree:          100000 kB\nMemAvailable:    8192000 kB\nHugePages_Total:       0\n")
	if err != nil || memory != 16384000<<10 || available != 8192000<<10 {
		t.Fatal(memory, available, err)
	}
	// The first top sample covers the time since boot and is not used.
	permille, err := parseTop("Processes: 600 total\nCPU usage: 10.0% user, 10.0% sys, 80.0% idle \n\nProcesses: 600 total\nCPU usage: 5.26% user, 10.52% sys, 84.21% idle \n")
	if err != nil || permille != 842 {
		t.Fatal(permille, err)
	}
	free, err := parseVMStat("Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free:                               10000.\nPages active:                            500000.\nPages inactive:                          200000.\nPages speculative:                         1000.\nPages throttled:                              0.\n")
	if err != nil || free != 211000*16384 {
		t.Fatal(free, err)
	}
	for _, raw := range []string{"", "cpu a b c d", "MemTotal: 1 kB", "CPU usage: 1% user, 2% sys, 97% idle", "Pages free: 1."} {
		if _, _, err := parseProcStat(raw); err == nil {
			t.Fatal("stat accepted", raw)
		}
		if _, _, err := parseMeminfo(raw); err == nil {
			t.Fatal("meminfo accepted", raw)
		}
		if _, err := parseTop(raw); err == nil {
			t.Fatal("top accepted", raw)
		}
		if _, err := parseVMStat(raw); err == nil {
			t.Fatal("vm_stat accepted", raw)
		}
	}
}

func TestSamplerReportsOnlyWhatTwoReadingsShow(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	next, fail := Counters{Idle: 1000, Total: 2000, MemoryTotal: 100, MemoryAvailable: 40}, error(nil)
	s := New(func(context.Context) (Counters, error) { return next, fail })
	if s.Latest(now) != nil {
		t.Fatal("a sample before any reading")
	}
	step := func(d time.Duration, c Counters) {
		t.Helper()
		now = now.Add(d)
		next = c
		if err := s.Sample(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
	step(0, next)
	// One reading says nothing about how busy the processor is.
	if r := s.Latest(now); r == nil || r.CPUPermille != nil || r.MemoryAvailableBytes != 40 {
		t.Fatalf("%+v", r)
	}
	step(30*time.Second, Counters{Idle: 1750, Total: 3000, MemoryTotal: 100, MemoryAvailable: 30})
	if r := s.Latest(now); *r.CPUPermille != 250 || r.CPUWindowMS != 30_000 || r.SampledAtMS != now.UnixMilli() {
		t.Fatalf("%+v", r)
	}
	// A computer that slept, restarted or wrapped its counters starts over.
	step(time.Hour, Counters{Idle: 1800, Total: 4000, MemoryTotal: 100, MemoryAvailable: 30})
	if s.Latest(now).CPUPermille != nil {
		t.Fatal("a figure over a sleep")
	}
	step(30*time.Second, Counters{Idle: 1, Total: 2, MemoryTotal: 100, MemoryAvailable: 30})
	if s.Latest(now).CPUPermille != nil {
		t.Fatal("a figure over a restart")
	}
	// A reading that fails does not renew the last one.
	taken := now
	fail = errors.New("unreadable")
	if s.Sample(context.Background(), now.Add(20*time.Second)) == nil || s.Latest(now.Add(20*time.Second)).SampledAtMS != taken.UnixMilli() {
		t.Fatal("an old sample was renewed")
	}
	if s.Latest(taken.Add(61*time.Second)) != nil {
		t.Fatal("an old sample still travels")
	}
	fail, next = nil, Counters{Idle: 3, Total: 4, MemoryTotal: 10, MemoryAvailable: 11}
	if s.Sample(context.Background(), now) == nil {
		t.Fatal("implausible memory accepted")
	}
}

func TestReadsThisComputer(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("no source on this system")
	}
	s := New(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for range 2 {
		if err := s.Sample(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	r := s.Latest(time.Now())
	if r == nil || r.MemoryTotalBytes < 64<<20 || r.CPUPermille == nil || *r.CPUPermille > 1000 {
		t.Fatalf("%+v", r)
	}
}
