//go:build !windows

package monitor

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// streamProcessStart returns the operating system's process start timestamp.
// lstart is deliberately persisted verbatim: comparing the same representation
// avoids PID-reuse cleanup based on a PID alone.
func streamProcessStart(pid int) (string, error) {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	// Fixed locale and zone keep the text comparable across gateway restarts.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	start := strings.TrimSpace(string(out))
	if start == "" {
		return "", errors.New("process start time is unavailable")
	}
	return start, nil
}

// killPersistedStreamGroup kills only when the process still has the exact
// start timestamp persisted by us. A missing or reused PID is a harmless stale
// record and returns matched=false.
func killPersistedStreamGroup(pid int, start string) (matched bool, err error) {
	if err := syscall.Kill(pid, 0); err != nil {
		// EPERM means the PID now belongs to another user: also a stale record.
		if errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM) {
			return false, nil
		}
		return false, err
	}
	current, err := streamProcessStart(pid)
	if err != nil {
		return false, err
	}
	if current != start {
		return false, nil
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return true, err
	}
	return true, nil
}
