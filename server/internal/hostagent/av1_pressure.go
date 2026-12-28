package hostagent

import (
	"context"
	"time"
)

// IVF carries presentation time, not capture or GPU timestamps. A low
// frame count alone says nothing about load on a variable-rate desktop.
// Count only sustained growth of output delay relative to media time.
// One reader owns this clock, including across an overlapping CLI retune.
type av1Pressure struct {
	tick    time.Duration
	prevPTS uint64
	prevOut time.Time
	wait    time.Duration
	media   time.Duration
	frames  int
	windows int
}

func (p *av1Pressure) sample(pts uint64, readStart, out time.Time) bool {
	delta := pts - p.prevPTS
	gap := readStart.Sub(p.prevOut)
	wait := out.Sub(readStart)
	valid := p.tick > 0 && p.tick <= 50*time.Millisecond && !p.prevOut.IsZero() &&
		pts > p.prevPTS && delta <= uint64(150*time.Millisecond/p.tick) &&
		gap >= 0 && gap <= 4*time.Millisecond && wait >= 0 && wait <= 150*time.Millisecond
	p.prevPTS, p.prevOut = pts, out
	if !valid {
		// A blocked transport, idle display, clock reset or timestamp
		// discontinuity cannot be attributed to the encoder.
		p.wait, p.media, p.frames, p.windows = 0, 0, 0, 0
		return false
	}
	p.wait += wait // never include the previous transport write
	p.media += time.Duration(delta) * p.tick
	p.frames++
	if p.wait >= 500*time.Millisecond {
		if p.frames >= 10 && p.media >= 200*time.Millisecond && p.wait-p.media >= 45*time.Millisecond {
			p.windows++
		} else {
			p.windows = 0
		}
		p.wait, p.media, p.frames = 0, 0, 0
	}
	return p.windows >= 3
}

func newAV1IVFReader(ctx context.Context) *av1IVFReader {
	d := &av1IVFReader{}
	if c := controls(ctx); c.av1 && c.autoAV1 {
		d.ctx, d.meter = ctx, captureMeter(ctx)
	}
	return d
}

func (c *captureCounters) recentAV1Pressure(now time.Time) bool {
	at := c.av1SlowAt.Load()
	age := now.UnixMilli() - at
	return at > 0 && age >= 0 && age <= 200
}

func (c *captureCounters) av1Overloaded(ps *peerSession, now time.Time) bool {
	if !c.recentAV1Pressure(now) || ps.probing.Load() || ps.standby.Load() {
		return false
	}
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	return ps.autoAV1 && ps.targetCodec == codecAV1 && ps.applied.encodedCodec == codecAV1
}
