//go:build cgo && (darwin || (linux && !android))

package viewer

import "testing"

func TestHiddenMetricsNoAllocations(t *testing.T) {
	if nativeMetricsVisible.Load() {
		t.Fatal("performance panel should start hidden")
	}
	if n := testing.AllocsPerRun(100, refreshNativeMetrics); n != 0 {
		t.Fatalf("hidden metrics refresh allocated %v times", n)
	}
}

func BenchmarkHiddenMetricsRefresh(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		refreshNativeMetrics()
	}
}
