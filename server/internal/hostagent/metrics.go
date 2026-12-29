package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"os"
	"sync/atomic"
	"time"

	"xdesk/server/internal/stream"
)

type captureCounterKey struct{}
type captureCounters struct {
	fresh            atomic.Uint64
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

func (c *captureCounters) recordEncode(d time.Duration) {
	if c != nil {
		c.encodeLatency.Record(d)
	}
}

func (c *captureCounters) recordEncodeMicros(us int64) {
	if c != nil {
		c.encodeLatency.RecordMicros(us)
	}
}

func (c *captureCounters) recordQueue(d time.Duration) {
	if c != nil {
		c.queueLatency.Record(d)
	}
}

func (c *captureCounters) recordSend(d time.Duration) {
	if c != nil {
		c.sendLatency.Record(d)
	}
}

func (c *captureCounters) recordKeyframe(size int) {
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

func newCaptureCounters(ps *peerSession) *captureCounters {
	c := &captureCounters{}
	// WS and RTP have their own congestion feedback. A shared encoder
	// reports QUIC pressure through each subscriber's private queue.
	if _, direct := ps.videoTrack.(*quicSampleWriter); direct && ps.abr != nil {
		c.overflowAt = make(chan time.Time, 2)
	}
	return c
}

// A missing reference discards a run of deltas. Record the transition into
// recovery once and never block the encoder or the shared GPU pool on ABR.
func (c *captureCounters) recordOverflow() {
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

func captureMeter(ctx context.Context) *captureCounters {
	c, _ := ctx.Value(captureCounterKey{}).(*captureCounters)
	if c == nil {
		c = &captureCounters{}
	}
	return c
}

func (a *Agent) reportRates(ctx context.Context, ps *peerSession, c *captureCounters) {
	last := time.Now()
	prev := ps.videoTotals()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-c.overflowAt:
			if ctx.Err() != nil {
				return
			}
			a.observeEncoderBacklog(ps, c, at)
		case <-tick.C:
			now := time.Now()
			dt := now.Sub(last).Seconds()
			if dt <= 0 {
				continue
			}
			n := ps.videoTotals()
			enc := c.encodeLatency.Snapshot()
			q := c.queueLatency.Snapshot()
			snd := c.sendLatency.Snapshot()
			if ps.quicConn != nil {
				snd = ps.quicConn.WriteLatency()
			}
			if traceRecovery {
				if drops := c.overflows.Swap(0); drops > 0 {
					log.Printf("[recovery] host=%s encoder_queue_overflows=%d", ps.recoveryID, drops)
				}
				ps.logRecovery()
				if enc.Count > 0 || q.Count > 0 || snd.Count > 0 {
					log.Printf("[recovery] host=%s enc_p50_ms=%.1f enc_p95_ms=%.1f queue_p95_ms=%.1f send_p95_ms=%.1f",
						ps.recoveryID, enc.P50Ms, enc.P95Ms, q.P95Ms, snd.P95Ms)
				}
			}
			stats := n.rates(prev, dt)
			if enc.Count > 0 {
				stats["encode_p50_ms"] = enc.P50Ms
				stats["encode_p95_ms"] = enc.P95Ms
			}
			if q.Count > 0 {
				stats["queue_p50_ms"] = q.P50Ms
				stats["queue_p95_ms"] = q.P95Ms
			}
			if snd.Count > 0 {
				stats["send_p50_ms"] = snd.P50Ms
				stats["send_p95_ms"] = snd.P95Ms
			}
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
			if c.av1Overloaded(ps, now) {
				stats["av1_overloaded"] = true
			}
			stats["audio_failed"] = ps.audioFailed.Load() && !ps.audioMuted.Load()
			prev, last = n, now
			fresh := c.fresh.Swap(0)
			if c.supported.Load() {
				stats["capture_fps"] = math.Round(float64(fresh) / dt)
			}
			raw, _ := json.Marshal(stats)
			if ctx.Err() == nil {
				a.sendCtrlJSON(ps, raw)
			}
		}
	}
}

// At 120 FPS the four-frame queue can fill in 33 ms. Use event times
// so two separate chain breaks across a stats tick still count together.
func (a *Agent) observeEncoderBacklog(ps *peerSession, c *captureCounters, now time.Time) {
	if c.overflowAt == nil || ps.probing.Load() || ps.standby.Load() {
		c.previousOverflow = time.Time{}
		return
	}
	last := c.previousOverflow
	c.previousOverflow = now
	if last.IsZero() || now.Sub(last) > time.Second {
		return
	}
	if next, ok := ps.abr.OnCongestionDrop(now); ok {
		a.pushHotBitrate(ps, next)
	}
}

var traceRecovery = os.Getenv("XDESK_RECOVERY_STATS") == "1"
var baselineRecovery = os.Getenv("XDESK_RECOVERY_BASELINE") == "1"

// Track payload from complete writes to the selected transport. This excludes
// audio, transport headers, retransmissions and anything still in a queue.
type videoTotals struct{ frames, payloadBytes uint64 }

func (ps *peerSession) videoTotals() videoTotals {
	if ps.quicConn != nil {
		return videoTotals{ps.quicConn.VideoSent(), ps.quicConn.VideoBytesSent()}
	}
	return videoTotals{ps.videoSent.Load(), ps.videoBytesSent.Load()}
}

func (v videoTotals) rates(prev videoTotals, seconds float64) map[string]any {
	return map[string]any{
		"type":            "stream.metrics",
		"send_fps":        math.Round(float64(v.frames-prev.frames) / seconds),
		"video_send_kbps": math.Round(float64(v.payloadBytes-prev.payloadBytes) * 8 / 1000 / seconds),
	}
}

func (ps *peerSession) logRecovery() {
	if ps.quicConn != nil {
		s := ps.quicConn.VideoRecovery()
		log.Printf("[recovery] host=%s quic keys=%d sent=%d waits=%d retries=%d "+
			"waiting_ms=%d recovered=%d last_ms=%d total_ms=%d",
			ps.recoveryID, s.Generated, s.Sent, s.Waits, s.Retries,
			s.Waiting.Milliseconds(), s.Recovered, s.LastRecovery.Milliseconds(), s.TotalRecovery.Milliseconds())
		return
	}
	generated := ps.keysGenerated.Load()
	if w, ok := ps.videoTrack.(*rtcWriter); ok && w.video != nil {
		generated = w.video.keys.Load()
	}
	log.Printf("[recovery] host=%s keys=%d sent=%d", ps.recoveryID, generated, ps.keysSent.Load())
}
