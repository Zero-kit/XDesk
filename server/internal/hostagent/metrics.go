package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"time"

	"xdesk/server/internal/hostagent/capture"
)

func newCaptureCounters(ps *peerSession) *capture.Counters {
	// WS and RTP have their own congestion feedback. A shared encoder
	// reports QUIC pressure through each subscriber's private queue.
	_, direct := ps.videoTrack.(*quicSampleWriter)
	return capture.NewCounters(direct && ps.abr != nil)
}
func (a *Agent) reportRates(ctx context.Context, ps *peerSession, c *capture.Counters) {
	last := time.Now()
	prev := ps.videoTotals()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-c.Overflows():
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
			enc, q, snd := c.Latencies()
			if ps.quicConn != nil {
				snd = ps.quicConn.WriteLatency()
			}
			if capture.TraceRecovery {
				if drops := c.TakeDrops(); drops > 0 {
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
			c.Report(stats, dt)
			if ps.av1Overloaded(c.RecentAV1Pressure(now)) {
				stats["av1_overloaded"] = true
			}
			stats["audio_failed"] = ps.audioFailed.Load() && !ps.audioMuted.Load()
			prev, last = n, now
			raw, _ := json.Marshal(stats)
			if ctx.Err() == nil {
				a.sendCtrlJSON(ps, raw)
			}
		}
	}
}

// At 120 FPS the four-frame queue can fill in 33 ms. Use event times
// so two separate chain breaks across a stats tick still count together.
func (a *Agent) observeEncoderBacklog(ps *peerSession, c *capture.Counters, now time.Time) {
	if !c.IsBacklogged(now, ps.probing.Load() || ps.standby.Load()) {
		return
	}
	if next, ok := ps.abr.OnCongestionDrop(now); ok {
		a.pushHotBitrate(ps, next)
	}
}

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

func (ps *peerSession) av1Overloaded(recent bool) bool {
	if !recent || ps.probing.Load() || ps.standby.Load() {
		return false
	}
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	return ps.autoAV1 && ps.targetCodec == codecAV1 && ps.applied.EncodedCodec == codecAV1
}
