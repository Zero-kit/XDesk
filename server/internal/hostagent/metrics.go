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
	fresh     atomic.Uint64
	supported atomic.Bool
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
		case <-tick.C:
			now := time.Now()
			dt := now.Sub(last).Seconds()
			if dt <= 0 {
				continue
			}
			n := ps.videoTotals()
			if traceRecovery {
				ps.logRecovery()
			}
			stats := n.rates(prev, dt)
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
