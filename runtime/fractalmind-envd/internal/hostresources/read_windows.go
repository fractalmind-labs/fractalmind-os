package hostresources

import (
	"context"
	"fmt"
	"syscall"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	getSystemTimes       = kernel32.NewProc("GetSystemTimes")
	globalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

// memoryStatus is MEMORYSTATUSEX.
type memoryStatus struct {
	length, load                                                                                      uint32
	totalPhys, availPhys, totalPageFile, availPageFile, totalVirtual, availVirtual, availExtendedVirt uint64
}

func ticks(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }

func Read(context.Context) (Counters, error) {
	var idle, kernel, user syscall.Filetime
	if ok, _, err := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); ok == 0 {
		return Counters{}, fmt.Errorf("GetSystemTimes: %w", err)
	}
	m := memoryStatus{}
	m.length = uint32(unsafe.Sizeof(m))
	if ok, _, err := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); ok == 0 {
		return Counters{}, fmt.Errorf("GlobalMemoryStatusEx: %w", err)
	}
	// Kernel time includes idle time.
	return Counters{Idle: ticks(idle), Total: ticks(kernel) + ticks(user), MemoryTotal: m.totalPhys, MemoryAvailable: m.availPhys}, nil
}
