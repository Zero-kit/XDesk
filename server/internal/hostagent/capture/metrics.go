package capture

import (
	"context"
	"math"
	"os"
	"sync/atomic"
	"time"

	"xdesk/server/internal/stream"
)

type captureCounterKey struct{}
type Counters struct {
	fresh            atomic.Uint64
	encoded          atomic.Uint64
	encodeAvailable  atomic.Bool
	av1SlowAt        atomic.Int64
	overflows        atomic.Uint64
	supported        atomic.Bool
	overflowAt       chan time.Time
	previousOverflow time.Time // owned by reportRates for this capture
	encodeLatency    stream.LatencyWindow
	queueLatency     stream.LatencyWindow
	sendLatency      stream.LatencyWindow
	keyframes        atomic.Uint64
	keyframeBytes    atomic.Uint64
	keyframeMaxBytes atomic.Uint64
}

// Count complete outputs from the active encoder before transport queueing.
// A latency sample or a sent packet does not necessarily represent one frame.
func (c *Counters) recordEncoded(frames uint64) {
	if c != nil && frames != 0 {
		c.encoded.Add(frames)
		c.encodeAvailable.Store(true)
	}
}

func (c *Counters) recordEncode(d time.Duration) {
	if c != nil {
		c.encodeLatency.Record(d)
	}
}

func (c *Counters) recordEncodeMicros(us int64) {
	if c != nil {
		c.encodeLatency.RecordMicros(us)
	}
}

func (c *Counters) recordQueue(d time.Duration) {
	if c != nil {
		c.queueLatency.Record(d)
	}
}

func (c *Counters) recordSend(d time.Duration) {
	if c != nil {
		c.sendLatency.Record(d)
	}
}

func (c *Counters) recordKeyframe(size int) {
	if c == nil || size <= 0 {
		return
	}
	c.keyframes.Add(1)
	sz := uint64(size)
	c.keyframeBytes.Add(sz)
	for {
		cur := c.keyframeMaxBytes.Load()
		if sz <= cur || c.keyframeMaxBytes.CompareAndSwap(cur, sz) {
			break
		}
	}
}

// A missing reference discards a run of deltas. Record the transition into
// recovery once and never block the encoder or the shared GPU pool on ABR.
func (c *Counters) RecordOverflow() {
	if c == nil {
		return
	}
	c.overflows.Add(1)
	if c.overflowAt != nil {
		select {
		case c.overflowAt <- time.Now():
		default:
		}
	}
}

func captureMeter(ctx context.Context) *Counters {
	c, _ := ctx.Value(captureCounterKey{}).(*Counters)
	if c == nil {
		c = &Counters{}
	}
	return c
}

var TraceRecovery = os.Getenv("XDESK_RECOVERY_STATS") == "1"
var BaselineRecovery = os.Getenv("XDESK_RECOVERY_BASELINE") == "1"

func NewCounters(direct bool) *Counters {
	c := &Counters{}
	if direct {
		c.overflowAt = make(chan time.Time, 2)
	}
	return c
}
func (c *Counters) Overflows() <-chan time.Time { return c.overflowAt }
func (c *Counters) DropCount() uint64           { return c.overflows.Load() }
func (c *Counters) TakeDrops() uint64           { return c.overflows.Swap(0) }
func (c *Counters) IsBacklogged(at time.Time, inactive bool) bool {
	if c.overflowAt == nil || inactive {
		c.previousOverflow = time.Time{}
		return false
	}
	last := c.previousOverflow
	c.previousOverflow = at
	return !last.IsZero() && at.Sub(last) <= time.Second
}
func (c *Counters) Report(stats map[string]any, dt float64) {
	if kf := c.keyframes.Swap(0); kf > 0 {
		kfBytes := c.keyframeBytes.Swap(0)
		kfMax := c.keyframeMaxBytes.Swap(0)
		stats["keyframe_count"] = kf
		stats["keyframe_avg_kb"] = math.Round(float64(kfBytes)/float64(kf)/1024.0*10) / 10
		stats["keyframe_max_kb"] = math.Round(float64(kfMax)/1024.0*10) / 10
	} else {
		c.keyframeBytes.Store(0)
		c.keyframeMaxBytes.Store(0)
	}
	if c.encodeAvailable.Load() {
		stats["encode_fps"] = math.Round(float64(c.encoded.Swap(0)) / dt)
	}
	fresh := c.fresh.Swap(0)
	if c.supported.Load() {
		stats["capture_fps"] = math.Round(float64(fresh) / dt)
	}
}
func (c *Counters) Latencies() (stream.LatencySummary, stream.LatencySummary, stream.LatencySummary) {
	return c.encodeLatency.Snapshot(), c.queueLatency.Snapshot(), c.sendLatency.Snapshot()
}
