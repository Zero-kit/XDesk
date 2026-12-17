package hostagent

import (
	"context"
	"encoding/json"
	"math"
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
	prev := ps.videoSent.Load()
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
			n := ps.videoSent.Load()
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
