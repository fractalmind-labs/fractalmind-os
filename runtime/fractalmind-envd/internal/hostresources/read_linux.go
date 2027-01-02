package hostresources

import (
	"context"
	"os"
)

// Read reads the whole computer. In a container that is the machine it runs
// on, not the container's own share.
func Read(context.Context) (Counters, error) {
	var c Counters
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return c, err
	}
	if c.Idle, c.Total, err = parseProcStat(string(stat)); err != nil {
		return c, err
	}
	mem, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return c, err
	}
	c.MemoryTotal, c.MemoryAvailable, err = parseMeminfo(string(mem))
	return c, err
}
