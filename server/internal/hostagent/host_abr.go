package hostagent

import (
	"math"
	"sync"
	"time"
)

const (
	abrFloorKbps        = 1200
	abrDropCooldown     = 1500 * time.Millisecond
	abrRecoverCooldown  = 3000 * time.Millisecond
	abrChangeRatioDelta = 0.15
)

// drsTier maps bitrate (kbps) to a Dynamic Resolution Scaling bucket so ABR can
// decide when to trigger a resolution rescale vs. a zero-restart bitrate update.
func drsTier(bitrateKbps int) int {
	if bitrateKbps <= 0 {
		return 2
	}
	switch {
	case bitrateKbps <= 3500:
		return 0 // 720p cap
	case bitrateKbps <= 6000:
		return 1 // 1080p cap
	default:
		return 2 // native
	}
}

// ScaledEncodeSize computes hardware-friendly even dimensions for Dynamic Resolution Scaling (DRS).
// Under constrained bandwidth, downscaling in GPU before encoding avoids macroblock artifacts
// while keeping normalized (0..1) mouse coordinates invariant.
func ScaledEncodeSize(srcW, srcH, bitrateKbps int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return srcW, srcH
	}
	even := func(v int) int {
		v &^= 1
		if v < 2 {
			return 2
		}
		return v
	}
	if bitrateKbps <= 0 {
		return even(srcW), even(srcH)
	}

	maxLong := 0
	switch {
	case bitrateKbps <= 3500:
		maxLong = 1280
	case bitrateKbps <= 6000:
		maxLong = 1920
	default:
		return even(srcW), even(srcH)
	}

	longSide := max(srcW, srcH)
	if longSide <= maxLong {
		return even(srcW), even(srcH)
	}
	scale := float64(maxLong) / float64(longSide)
	encW := even(int(math.Round(float64(srcW) * scale)))
	encH := even(int(math.Round(float64(srcH) * scale)))
	return encW, encH
}

// hostABR tracks host-side congestion feedback (WebRTC GCC/TWCC or QUIC stall signals)
// and outputs smoothed, hysteresis-filtered bitrate targets within [abrFloorKbps, ceiling].
type hostABR struct {
	mu          sync.Mutex
	ceilingKbps int
	currentKbps int
	lastChange  time.Time
}

func newHostABR(ceilingKbps int) *hostABR {
	if ceilingKbps < abrFloorKbps {
		ceilingKbps = abrFloorKbps
	}
	return &hostABR{
		ceilingKbps: ceilingKbps,
		currentKbps: ceilingKbps,
	}
}

func (a *hostABR) SetCeiling(ceilingKbps int) {
	if ceilingKbps < abrFloorKbps {
		ceilingKbps = abrFloorKbps
	}
	a.mu.Lock()
	a.ceilingKbps = ceilingKbps
	a.currentKbps = ceilingKbps
	a.lastChange = time.Time{}
	a.mu.Unlock()
}

func (a *hostABR) Current() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentKbps
}

// ObserveBandwidth consumes a real-time bandwidth estimate (in kbps) from WebRTC GCC/TWCC.
// It returns (nextKbps, true) only when the bitrate should be hot-updated on the encoder.
func (a *hostABR) ObserveBandwidth(estKbps int, now time.Time) (int, bool) {
	if estKbps <= 0 {
		return 0, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	// Leave ~12% headroom for audio, input/control channels, and RTP/QUIC framing overhead.
	target := int(float64(estKbps) * 0.88)
	if target > a.ceilingKbps {
		target = a.ceilingKbps
	}
	if target < abrFloorKbps {
		target = abrFloorKbps
	}

	cur := a.currentKbps
	if cur <= 0 {
		a.currentKbps = target
		a.lastChange = now
		return target, true
	}

	if target < cur {
		ratio := float64(cur-target) / float64(cur)
		if ratio < abrChangeRatioDelta || (!a.lastChange.IsZero() && now.Sub(a.lastChange) < abrDropCooldown) {
			return 0, false
		}
		a.currentKbps = target
		a.lastChange = now
		return target, true
	}

	if target > cur {
		ratio := float64(target-cur) / float64(cur)
		if ratio < abrChangeRatioDelta || (!a.lastChange.IsZero() && now.Sub(a.lastChange) < abrRecoverCooldown) {
			return 0, false
		}
		// Ramp up conservatively (halfway toward target) to avoid oscillation.
		next := cur + (target-cur)/2
		if next > a.ceilingKbps {
			next = a.ceilingKbps
		}
		if next == cur {
			return 0, false
		}
		a.currentKbps = next
		a.lastChange = now
		return next, true
	}

	return 0, false
}

// OnCongestionDrop reduces bitrate by 25% on transport backpressure (e.g., QUIC stream stall or RTCP loss).
func (a *hostABR) OnCongestionDrop(now time.Time) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.lastChange.IsZero() && now.Sub(a.lastChange) < abrDropCooldown {
		return 0, false
	}
	next := int(float64(a.currentKbps) * 0.75)
	if next < abrFloorKbps {
		next = abrFloorKbps
	}
	if next == a.currentKbps {
		return 0, false
	}
	a.currentKbps = next
	a.lastChange = now
	return next, true
}

// ObserveLoss processes RTCP ReceiverReport packet-loss percentage (0..100).
// Loss >= 3% triggers an immediate step-down; sustained 0% loss gradually recovers toward ceiling.
func (a *hostABR) ObserveLoss(lossPct float64, now time.Time) (int, bool) {
	if lossPct >= 3.0 {
		return a.OnCongestionDrop(now)
	}
	if lossPct > 0.5 {
		return 0, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.currentKbps >= a.ceilingKbps {
		return 0, false
	}
	if !a.lastChange.IsZero() && now.Sub(a.lastChange) < abrRecoverCooldown {
		return 0, false
	}
	next := int(float64(a.currentKbps) * 1.15)
	if next > a.ceilingKbps {
		next = a.ceilingKbps
	}
	if next == a.currentKbps {
		return 0, false
	}
	a.currentKbps = next
	a.lastChange = now
	return next, true
}
