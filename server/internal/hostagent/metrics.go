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
	prev := ps.sentFrames()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			dt := now.Sub(last).Seconds()
			if dt <= 0 {
				continue
			}
			n := ps.sentFrames()
			if traceRecovery {
				ps.logRecovery()
			}
			stats := map[string]any{"type": "stream.metrics", "send_fps": math.Round(float64(n-prev) / dt)}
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

func (ps *peerSession) sentFrames() uint64 {
	if ps.quicConn != nil {
		return ps.quicConn.VideoSent()
	}
	return ps.videoSent.Load()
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
