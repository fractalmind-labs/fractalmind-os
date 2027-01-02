package hostresources

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The parsers are not tied to an operating system, so every one of them is
// tested wherever the tests run.

// parseProcStat reads the first line of Linux /proc/stat.
func parseProcStat(raw string) (idle, total uint64, err error) {
	line, _, _ := strings.Cut(raw, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0, fmt.Errorf("unexpected /proc/stat")
	}
	for i, v := range f[1:] {
		// guest and guest_nice are already part of user and nice.
		if i >= 8 {
			break
		}
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("unexpected /proc/stat: %w", err)
		}
		total += n
		// Waiting for a disk leaves the processor free.
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return idle, total, nil
}

// parseMeminfo reads Linux /proc/meminfo.
func parseMeminfo(raw string) (total, available uint64, err error) {
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		n, parseErr := strconv.ParseUint(f[1], 10, 64)
		if parseErr != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n << 10
		case "MemAvailable:":
			available = n << 10
		}
	}
	if total == 0 || available == 0 {
		return 0, 0, fmt.Errorf("unexpected /proc/meminfo")
	}
	return total, available, nil
}

var topIdle = regexp.MustCompile(`(?m)^CPU usage:.*?([0-9]+(?:\.[0-9]+)?)% idle`)

// parseTop reads the last sample of macOS `top -l 2`. The first one covers the
// time since boot.
func parseTop(raw string) (idlePermille uint64, err error) {
	rows := topIdle.FindAllStringSubmatch(raw, -1)
	if len(rows) < 2 {
		return 0, fmt.Errorf("unexpected top output")
	}
	v, err := strconv.ParseFloat(rows[len(rows)-1][1], 64)
	if err != nil || v < 0 || v > 100 {
		return 0, fmt.Errorf("unexpected top output")
	}
	return uint64(v*10 + 0.5), nil
}

var vmPage = regexp.MustCompile(`page size of ([0-9]+) bytes`)
var vmRow = regexp.MustCompile(`(?m)^Pages (free|inactive|speculative):\s+([0-9]+)\.`)

// parseVMStat reads macOS vm_stat. Inactive pages can be used at once, which
// is why macOS looks full when only the free ones are counted.
func parseVMStat(raw string) (available uint64, err error) {
	page := vmPage.FindStringSubmatch(raw)
	rows := vmRow.FindAllStringSubmatch(raw, -1)
	if page == nil || len(rows) != 3 {
		return 0, fmt.Errorf("unexpected vm_stat output")
	}
	size, err := strconv.ParseUint(page[1], 10, 32)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		n, err := strconv.ParseUint(r[2], 10, 40)
		if err != nil {
			return 0, err
		}
		available += n * size
	}
	return available, nil
}
