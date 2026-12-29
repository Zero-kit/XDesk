package stream

import (
	"testing"
	"time"
)

func TestLatencyWindowBasicAndReset(t *testing.T) {
	var w LatencyWindow
	if s := w.Snapshot(); s != (LatencySummary{}) {
		t.Fatalf("empty window = %+v, want zero", s)
	}

	// Negative samples must be ignored.
	w.Record(-5 * time.Millisecond)
	w.RecordMicros(-1)
	if s := w.Snapshot(); s.Count != 0 {
		t.Fatalf("negative samples recorded: %+v", s)
	}

	w.Record(12500 * time.Microsecond)
	s := w.Snapshot()
	if s.Count != 1 || s.P50Ms != 12.5 || s.P95Ms != 12.5 || s.P99Ms != 12.5 || s.MaxMs != 12.5 {
		t.Fatalf("single sample = %+v, want 12.5ms across percentiles", s)
	}

	w.Reset()
	if s := w.Snapshot(); s != (LatencySummary{}) {
		t.Fatalf("after Reset() = %+v, want zero", s)
	}
}

func TestLatencyWindowPercentilesUnordered(t *testing.T) {
	var w LatencyWindow
	for i := 100; i >= 1; i-- {
		w.Record(time.Duration(i) * time.Millisecond)
	}
	s := w.Snapshot()
	if s.Count != 100 || s.P50Ms != 50 || s.P95Ms != 95 || s.P99Ms != 99 || s.MaxMs != 100 {
		t.Fatalf("1..100ms summary = %+v, want count=100 p50=50 p95=95 p99=99 max=100", s)
	}
}

func TestLatencyWindowWraparound(t *testing.T) {
	var w LatencyWindow
	// First push 128 large values, then overwrite all of them with small values.
	for range latencyWindowSize {
		w.Record(500 * time.Millisecond)
	}
	for i := 1; i <= latencyWindowSize; i++ {
		w.Record(time.Duration(i) * 100 * time.Microsecond)
	}
	s := w.Snapshot()
	if s.Count != 2*latencyWindowSize {
		t.Fatalf("count = %d, want %d", s.Count, 2*latencyWindowSize)
	}
	// Old 500ms samples should have been evicted from the rolling percentiles,
	// while MaxMs preserves the historical max.
	if s.P50Ms != 6.4 || s.P95Ms != 12.2 || s.P99Ms != 12.7 || s.MaxMs != 500 {
		t.Fatalf("wraparound summary = %+v, want p50=6.4 p95=12.2 p99=12.7 max=500", s)
	}
}
