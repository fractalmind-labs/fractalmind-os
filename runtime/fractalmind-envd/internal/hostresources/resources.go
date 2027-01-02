// Package hostresources samples how busy this computer is (#51). Every value
// carries the time it was taken: an old sample is history, not the present.
package hostresources

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/fractalmind-labs/fractalmind-os/runtime/fractalmind-envd/internal/heartbeat"
)

// DefaultInterval is how often the computer is sampled, and so the window one
// CPU figure covers.
const DefaultInterval = 30 * time.Second

// Counters is one reading. Idle and Total are CPU time since boot in any one
// unit; only the difference between two readings means something.
type Counters struct {
	Idle, Total                  uint64
	MemoryTotal, MemoryAvailable uint64
}

// Reader reads this computer. It is replaced in tests.
type Reader func(context.Context) (Counters, error)

// Sampler keeps the newest sample. A failed reading keeps the previous one
// with its own time; it never makes an old sample look new.
type Sampler struct {
	read   Reader
	mu     sync.Mutex
	prev   *Counters
	prevAt time.Time
	latest *heartbeat.Resources
}

func New(read Reader) *Sampler {
	if read == nil {
		read = Read
	}
	return &Sampler{read: read}
}

// Sample takes one reading at now.
func (s *Sampler) Sample(ctx context.Context, now time.Time) error {
	c, err := s.read(ctx)
	if err != nil {
		return err
	}
	if c.MemoryTotal == 0 || c.MemoryAvailable > c.MemoryTotal || c.Idle > c.Total {
		return fmt.Errorf("implausible resource counters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := &heartbeat.Resources{SampledAtMS: now.UnixMilli(), MemoryTotalBytes: c.MemoryTotal, MemoryAvailableBytes: c.MemoryAvailable}
	// Counters that went back mean a restart or a wrap: start over instead of
	// reporting a made-up figure. So does a gap the computer slept through.
	if p, window := s.prev, now.Sub(s.prevAt); p != nil && c.Total > p.Total && c.Idle >= p.Idle && c.Idle-p.Idle <= c.Total-p.Total && window > 0 && window <= time.Duration(heartbeat.MaxCPUWindowMS)*time.Millisecond {
		busy := (c.Total - p.Total) - (c.Idle - p.Idle)
		permille := uint32(float64(busy) / float64(c.Total-p.Total) * 1000)
		out.CPUPermille, out.CPUWindowMS = &permille, max(window.Milliseconds(), 1)
	}
	s.prev, s.prevAt, s.latest = &c, now, out
	return nil
}

// Latest returns the newest sample that may still travel with a heartbeat of
// this moment, or nil.
func (s *Sampler) Latest(now time.Time) *heartbeat.Resources {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil || now.UnixMilli()-s.latest.SampledAtMS > heartbeat.FreshnessMS || s.latest.SampledAtMS > now.UnixMilli() {
		return nil
	}
	out := *s.latest
	return &out
}

// Run samples until ctx ends. An unreadable computer is reported once, not
// every time.
func (s *Sampler) Run(ctx context.Context, interval time.Duration, report func(error)) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failing := false
	for {
		bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := s.Sample(bounded, time.Now())
		cancel()
		if err != nil && !failing && ctx.Err() == nil && report != nil {
			report(err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
