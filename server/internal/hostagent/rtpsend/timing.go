// Package rtpsend handles packetization and timing for outgoing media.
// The owning session supplies the clock rate and current bitrate.
package rtpsend

import "time"

// Clock tracks wall time between completed frames, measured with Go's monotonic clock.
// Advancing before packetization accounts for an idle gap on the first frame
// after it, without holding back the last frame to find its duration.
type Clock struct {
	rate   uint32
	origin time.Time
	ticks  uint64
}

func NewClock(rate uint32) Clock { return Clock{rate: rate} }

// Advance reports the number of RTP ticks since the last completed frame.
func (c *Clock) Advance(now time.Time) uint32 {
	if c.origin.IsZero() {
		c.origin = now
		return 0
	}
	elapsed := max(now.Sub(c.origin), 0)
	ticks := uint64(elapsed/time.Second)*uint64(c.rate) + uint64(elapsed%time.Second)*uint64(c.rate)/1e9
	if c.rate == 48000 {
		// Keep the exact 20 ms Opus cadence even if WASAPI delivers several
		// packets in a batch. Outside the window, use monotonic elapsed
		// time while keeping RTP timestamps strictly forward-moving.
		expected := c.ticks + 960
		if max(ticks, expected)-min(ticks, expected) < 4800 {
			ticks = expected
		}
	}
	ticks = max(ticks, c.ticks+1)
	delta := ticks - c.ticks
	c.ticks = ticks
	return uint32(delta)
}

// PaceSpan allows short bursts at twice the encoder target, capped per frame so an
// oversized keyframe cannot monopolize the sender for hundreds of milliseconds.
func PaceSpan(size, kbps int, key bool) time.Duration {
	if size <= 0 || kbps <= 0 {
		return 0
	}
	limit := 10 * time.Millisecond
	if key {
		limit = 20 * time.Millisecond
	}
	return min(limit, time.Duration(size)*4*time.Millisecond/time.Duration(kbps))
}
