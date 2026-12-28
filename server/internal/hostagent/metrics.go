package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"os"
	"sync/atomic"
	"time"
)

type captureCounterKey struct{}
type captureCounters struct {
	fresh            atomic.Uint64
	av1SlowAt        atomic.Int64
	overflows        atomic.Uint64
	supported        atomic.Bool
	overflowAt       chan time.Time
	previousOverflow time.Time // owned by reportRates for this capture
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
			if traceRecovery {
				if drops := c.overflows.Swap(0); drops > 0 {
					log.Printf("[recovery] host=%s encoder_queue_overflows=%d", ps.recoveryID, drops)
				}
				ps.logRecovery()
			}
			stats := n.rates(prev, dt)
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
