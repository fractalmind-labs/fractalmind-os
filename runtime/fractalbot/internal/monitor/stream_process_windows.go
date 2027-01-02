//go:build windows

package monitor

import "errors"

// Stream process groups are Unix-only. Returning an error prevents a stream
// from starting without a safe crash-recovery identity on Windows.
func streamProcessStart(int) (string, error) {
	return "", errors.New("stream monitors require Unix process tracking")
}
func killPersistedStreamGroup(int, string) (bool, error) { return false, nil }
