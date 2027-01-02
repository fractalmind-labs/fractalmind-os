package heartbeat

import "fmt"

// FeatureResources is announced by a Coordinator that accepts Resources. A
// Coordinator refuses payload fields it does not know and closes the
// connection, so a Host sends them only after this.
const FeatureResources = "host-resources-v1"

// MaxCPUWindowMS bounds the time one CPU figure may cover.
const MaxCPUWindowMS int64 = 5 * 60_000

// Resources is one sample of the computer's own counters. It describes the
// moment it was taken and nothing later.
type Resources struct {
	SampledAtMS int64 `json:"sampled_at_ms"`
	// CPUPermille is the busy share of all cores over CPUWindowMS. It is absent
	// until two readings exist.
	CPUPermille          *uint32 `json:"cpu_permille,omitempty"`
	CPUWindowMS          int64   `json:"cpu_window_ms,omitempty"`
	MemoryTotalBytes     uint64  `json:"memory_total_bytes"`
	MemoryAvailableBytes uint64  `json:"memory_available_bytes"`
}

func (r *Resources) validate(observedAtMS int64) error {
	if r == nil {
		return nil
	}
	if r.SampledAtMS < 0 || r.SampledAtMS > observedAtMS || observedAtMS-r.SampledAtMS > FreshnessMS ||
		r.MemoryTotalBytes == 0 || r.MemoryTotalBytes > MaxSequence || r.MemoryAvailableBytes > r.MemoryTotalBytes ||
		(r.CPUPermille == nil) != (r.CPUWindowMS == 0) ||
		r.CPUPermille != nil && (*r.CPUPermille > 1000 || r.CPUWindowMS < 1 || r.CPUWindowMS > MaxCPUWindowMS) {
		return fmt.Errorf("invalid Host resource sample")
	}
	return nil
}
