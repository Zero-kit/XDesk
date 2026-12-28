package viewer

import (
	"time"

	"xdesk/server/internal/stream"
)

type av1HostRate struct {
	at             time.Time
	sent, captured int
}

// All rates refer to one sampling interval. A quiet desktop is not a
// benchmark: compare decoder output with actual arrivals, never FPSCap.
type av1Sample struct {
	owner                          VideoOwner
	mode, codec, quality           string
	fps                            int
	received, shown, dropped, late int
	rtt                            int64
	host                           av1HostRate
	target, sentKbps, receivedKbps int
}

// Owned by the route's existing 1 Hz stats loop. The hardware capability
// survives a handover; workload streaks and network baselines do not.
type av1Feedback struct {
	owner                         VideoOwner
	codec, quality                string
	fps, warmup, slow, pressure   int
	baseline                      int64
	haveRTT                       bool
	lastHost, rttAt, lastPressure time.Time
	pendingRTT                    int64
}

func (f *av1Feedback) observe(x av1Sample, now time.Time) (overloaded, constrained bool) {
	if f.owner != x.owner || f.codec != x.codec || f.quality != x.quality || f.fps != x.fps {
		*f = av1Feedback{owner: x.owner, codec: x.codec, quality: x.quality, fps: x.fps, warmup: 2}
	}
	if x.rtt >= 0 && (!f.haveRTT || x.rtt < f.baseline) {
		f.baseline, f.haveRTT = x.rtt, true
	}
	fresh := x.host.at.After(f.lastHost) && now.Sub(x.host.at) < 2*time.Second
	if f.warmup > 0 || x.received < 20 || (fresh && (x.host.sent < 20 || x.host.captured > 0 && x.host.captured < 15)) {
		f.warmup = max(0, f.warmup-1)
		f.slow, f.pressure = 0, 0
		f.lastHost = x.host.at
		f.rttAt = time.Time{}
		return false, false
	}
	if x.codec == "AV1" {
		// A 60 Hz presenter can deliberately discard half of a 120 Hz
		// stream. Require sustained local queue pressure, not a low ratio
		// or network sequence gaps alone.
		f.lastHost = x.host.at
		backlogged := x.late*3 >= x.received
		slow := x.shown*4 < x.received*3 && x.dropped*20 >= x.received
		if !backlogged && !slow {
			f.slow = 0
			return false, false
		}
		f.slow++
		return f.slow >= 3, false
	}
	// Original quality starts on the native low-latency encoder. Pair
	// independent host reports and pongs. A missing sample neither counts
	// twice nor clears healthy progress between two-second ping intervals.
	if x.mode == "p2p" || x.quality != "original" {
		return false, false
	}
	if now.Sub(f.lastPressure) > 3*time.Second {
		f.pressure = 0
	}
	if x.rtt >= 0 {
		f.pendingRTT, f.rttAt = x.rtt, now
	}
	if !fresh || f.rttAt.IsZero() || now.Sub(f.rttAt) >= 2*time.Second {
		return false, false
	}
	f.lastHost = x.host.at
	f.rttAt = time.Time{}
	if x.target <= 0 || x.sentKbps*4 < x.target*3 || x.receivedKbps*2 < x.target || x.shown*4 < x.received*3 {
		f.pressure = 0
		return false, false
	}
	ceiling := stream.PresetBitrate(x.quality)
	if x.mode == "ws-relay" {
		ceiling = stream.RelayBitrateCap(x.quality)
	}
	if f.pendingRTT-f.baseline < max(20, f.baseline/2) && x.target*4 > ceiling*3 {
		f.pressure = 0
		return false, false
	}
	f.lastPressure = now
	f.pressure++
	return false, f.pressure >= 3
}

func (s *Session) observeAV1(f *av1Feedback, x av1Sample, now time.Time) {
	if !s.cfg.WaitForPresentation || !s.usesAutomaticCodec() || s.hidden.Load() || s.av1.failure.Load() != 0 ||
		!s.av1.root.ownsVideo(x.owner) || x.owner.source != s || !s.connected.Load() {
		*f = av1Feedback{}
		return
	}
	s.prefsMu.Lock()
	x.quality, x.fps = s.quality, s.fpsCap
	s.prefsMu.Unlock()
	overloaded, limited := f.observe(x, now)
	if overloaded {
		s.noteAV1Overload(x.owner, av1DecoderOverloaded)
	} else if limited && s.av1.constrained.CompareAndSwap(false, true) {
		// Keep the efficiency gain after latency recovers. Reconsider
		// only when the user changes the preset, never on a single pong.
		s.recheckAV1(x.owner)
	}
}
