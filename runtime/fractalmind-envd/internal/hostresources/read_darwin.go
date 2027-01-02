package hostresources

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// macOS has no CPU counters without cgo, so each reading measures one second
// with the system's own top and adds it to running totals.
var (
	totals    sync.Mutex
	sumIdle   uint64
	sumPermil uint64
)

func Read(ctx context.Context) (Counters, error) {
	var c Counters
	top, err := exec.CommandContext(ctx, "/usr/bin/top", "-l", "2", "-n", "0", "-s", "1").Output()
	if err != nil {
		return c, err
	}
	idle, err := parseTop(string(top))
	if err != nil {
		return c, err
	}
	vm, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return c, err
	}
	if c.MemoryAvailable, err = parseVMStat(string(vm)); err != nil {
		return c, err
	}
	size, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return c, err
	}
	if c.MemoryTotal, err = strconv.ParseUint(strings.TrimSpace(string(size)), 10, 64); err != nil {
		return c, err
	}
	totals.Lock()
	defer totals.Unlock()
	sumIdle += idle
	sumPermil += 1000
	c.Idle, c.Total = sumIdle, sumPermil
	return c, nil
}
