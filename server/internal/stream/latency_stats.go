package stream

import (
	"math"
	"slices"
	"sync"
	"time"
)

const latencyWindowSize = 128

// LatencySummary summarizes a rolling window of single-machine monotonic
// stage durations in milliseconds.
type LatencySummary struct {
	Count uint64  `json:"count,omitempty"`
	P50Ms float64 `json:"p50_ms,omitempty"`
	P95Ms float64 `json:"p95_ms,omitempty"`
	P99Ms float64 `json:"p99_ms,omitempty"`
	MaxMs float64 `json:"max_ms,omitempty"`
}

// LatencyWindow tracks a bounded rolling window of microsecond durations
// recorded from a single local monotonic clock.
type LatencyWindow struct {
	mu      sync.Mutex
	samples [latencyWindowSize]int64
	idx     int
	filled  int
	count   uint64
	maxUs   int64
}

func (w *LatencyWindow) Record(d time.Duration) {
	if d < 0 {
		return
	}
	w.RecordMicros(d.Microseconds())
}

func (w *LatencyWindow) RecordMicros(us int64) {
	if us < 0 {
		return
	}
	w.mu.Lock()
	w.samples[w.idx] = us
	w.idx = (w.idx + 1) % len(w.samples)
	if w.filled < len(w.samples) {
		w.filled++
	}
	w.count++
	if us > w.maxUs {
		w.maxUs = us
	}
	w.mu.Unlock()
}

func (w *LatencyWindow) Snapshot() LatencySummary {
	w.mu.Lock()
	filled := w.filled
	if filled == 0 {
		w.mu.Unlock()
		return LatencySummary{}
	}
	var sorted [latencyWindowSize]int64
	copy(sorted[:filled], w.samples[:filled])
	count := w.count
	maxUs := w.maxUs
	w.mu.Unlock()

	active := sorted[:filled]
	slices.Sort(active)
	return LatencySummary{
		Count: count,
		P50Ms: roundTenthsMs(percentileUs(active, 50)),
		P95Ms: roundTenthsMs(percentileUs(active, 95)),
		P99Ms: roundTenthsMs(percentileUs(active, 99)),
		MaxMs: roundTenthsMs(maxUs),
	}
}

func (w *LatencyWindow) Reset() {
	w.mu.Lock()
	w.samples = [latencyWindowSize]int64{}
	w.idx = 0
	w.filled = 0
	w.count = 0
	w.maxUs = 0
	w.mu.Unlock()
}

func percentileUs(sorted []int64, pct int) int64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	rank := (pct*n + 99) / 100
	if rank < 1 {
		rank = 1
	} else if rank > n {
		rank = n
	}
	return sorted[rank-1]
}

func roundTenthsMs(us int64) float64 {
	return math.Round(float64(us)/100.0) / 10.0
}
