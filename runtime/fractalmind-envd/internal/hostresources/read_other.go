//go:build !linux && !darwin && !windows

package hostresources

import (
	"context"
	"fmt"
	"runtime"
)

// Read has no source here. The Host then reports no usage, never a guess.
func Read(context.Context) (Counters, error) {
	return Counters{}, fmt.Errorf("resource usage is not available on %s", runtime.GOOS)
}
