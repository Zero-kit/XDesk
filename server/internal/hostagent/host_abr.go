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
	abrHandoverInterval = 800 * time.Millisecond // allow jitter in the 1 Hz receiver clock
	abrChangeRatioDelta = 0.15
)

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
	maxLong := encodeLongLimit(bitrateKbps, false)
	if maxLong == 0 {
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

type abrEstimate struct {
	at   time.Time
	kbps int
}

// hostABR is the single control-loop authority for adaptive bitrate on the host.
// It consumes transport-layer feedback (WebRTC GCC/TWCC, RTCP loss, QUIC stall)
// and lightweight client telemetry (RTT, packet loss, dropped frames), outputting
// smoothed, hysteresis-filtered bitrate targets within [abrFloorKbps, ceiling].
type hostABR struct {
	mu               sync.Mutex
	enabled          bool
	ceilingKbps      int
	currentKbps      int
	lastChange       time.Time
	lastDrop         time.Time
	path             string
	previous, latest abrEstimate
	badStreak        int
	goodStreak       int
	rttWindow        [30]int64 // most recent valid 1 Hz samples
	rttIndex         int
	lastRTT          time.Time
	holdGrowthUntil  time.Time
	nextHandoverStep time.Time
}

func newHostABR(ceilingKbps int) *hostABR {
	if ceilingKbps < abrFloorKbps {
		ceilingKbps = abrFloorKbps
	}
	return &hostABR{
		enabled:     true,
		ceilingKbps: ceilingKbps,
		currentKbps: ceilingKbps,
	}
}

func (a *hostABR) SetEnabled(enabled bool) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.enabled == enabled {
		return 0, false
	}
	a.resetFeedback()
	a.enabled = enabled
	if !enabled && a.currentKbps != a.ceilingKbps {
		a.currentKbps = a.ceilingKbps
		a.lastChange = time.Now()
		return a.currentKbps, true
	}
	return 0, false
}

func (a *hostABR) SetCeiling(ceilingKbps int) {
	a.setCeiling(ceilingKbps, 0)
}

// Only a live encoder continuing from the relay has a known startup rate.
// Ordinary preference changes still apply the requested ceiling immediately.
func (a *hostABR) setCeiling(ceilingKbps, startKbps int) {
	if ceilingKbps < abrFloorKbps {
		ceilingKbps = abrFloorKbps
	}
	a.mu.Lock()
	if a.ceilingKbps == ceilingKbps && startKbps == 0 {
		a.mu.Unlock()
		return
	}
	a.resetFeedback()
	a.ceilingKbps = ceilingKbps
	a.currentKbps = ceilingKbps
	if a.enabled && startKbps >= abrFloorKbps && startKbps < ceilingKbps {
		a.currentKbps = startKbps
		a.nextHandoverStep = time.Now().Add(abrHandoverInterval)
	}
	a.mu.Unlock()
}

func (a *hostABR) resetFeedback() {
	a.resetDelay()
	a.previous, a.latest = abrEstimate{}, abrEstimate{}
	a.lastChange, a.lastDrop, a.nextHandoverStep = time.Time{}, time.Time{}, time.Time{}
	a.badStreak, a.goodStreak = 0, 0
}

// ICE can switch paths without changing the user or TURN cap. Keep the
// current encoder rate but never carry feedback across different pairs.
func (a *hostABR) selectPath(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.path != "" && a.path != path {
		a.resetFeedback()
	}
	a.path = path
}

// Give the receiver's 1 Hz feedback priority over fast local writes. If
// telemetry stops, return to the ordinary transport feedback loop.
func (a *hostABR) ramping(now time.Time) bool {
	if a.nextHandoverStep.IsZero() {
		return false
	}
	if now.Sub(a.nextHandoverStep) > abrRecoverCooldown {
		a.nextHandoverStep = time.Time{}
		return false
	}
	return true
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
	if !a.enabled {
		return 0, false
	}

	// Coalesce estimator callbacks and REMB reports from the same burst.
	if now.Before(a.latest.at) {
		return 0, false
	}
	if now.Sub(a.latest.at) >= 250*time.Millisecond {
		a.previous = a.latest
		a.latest.at = now
	}
	a.latest.kbps = estKbps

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
		if ratio < abrChangeRatioDelta {
			return 0, false
		}
		// GCC includes our headroom margin. Only a material reduction
		// should end the receiver-driven handover ramp.
		a.nextHandoverStep = time.Time{}
		if !a.lastDrop.IsZero() && now.Sub(a.lastDrop) < abrDropCooldown {
			return 0, false
		}
		a.currentKbps = target
		a.lastChange, a.lastDrop = now, now
		return target, true
	}

	if target > cur {
		if now.Before(a.holdGrowthUntil) || a.ramping(now) {
			return 0, false
		}
		if !a.lastChange.IsZero() && now.Sub(a.lastChange) < abrRecoverCooldown {
			return 0, false
		}
		ratio := float64(target-cur) / float64(cur)
		// Allow snapping all the way back to ceiling even when remaining gap < 15%,
		// avoiding Zeno's-paradox stall below the user's chosen quality cap.
		if ratio < abrChangeRatioDelta && target < a.ceilingKbps {
			return 0, false
		}
		next := cur + (target-cur)/2
		if target == a.ceilingKbps && float64(a.ceilingKbps-cur)/float64(a.ceilingKbps) <= abrChangeRatioDelta {
			next = a.ceilingKbps
		}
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
	a.nextHandoverStep = time.Time{}
	if !a.enabled {
		return 0, false
	}

	if !a.lastDrop.IsZero() && now.Sub(a.lastDrop) < abrDropCooldown {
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
	a.lastChange, a.lastDrop = now, now
	return next, true
}

// Loss-free delivery alone cannot justify growing past sustained GCC/REMB
// feedback. Two recent independent estimates are required. A sender-limited
// estimate tracking our own throughput still allows a small capacity probe.
func (a *hostABR) recoveryRate(now time.Time) int {
	cur := a.currentKbps
	next := min(a.ceilingKbps, int(float64(cur)*1.15))
	if a.previous.at.IsZero() || now.Sub(a.previous.at) > abrRecoverCooldown || now.Before(a.latest.at) {
		return next
	}
	est := max(a.previous.kbps, a.latest.kbps)
	limit := int(float64(est) * 0.88)
	if est >= cur*99/100 && est <= cur*105/100 {
		limit = min(est, cur) * 102 / 100
	}
	return max(cur, min(next, limit))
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
	if !a.enabled || now.Before(a.holdGrowthUntil) || a.currentKbps >= a.ceilingKbps || a.ramping(now) {
		return 0, false
	}
	if !a.lastChange.IsZero() && now.Sub(a.lastChange) < abrRecoverCooldown {
		return 0, false
	}
	next := a.recoveryRate(now)
	if next == a.currentKbps {
		return 0, false
	}
	a.currentKbps = next
	a.lastChange = now
	return next, true
}

func (a *hostABR) resetDelay() {
	a.rttWindow = [30]int64{}
	a.rttIndex = 0
	a.lastRTT = time.Time{}
	a.holdGrowthUntil = time.Time{}
}

// Estimate excess delay relative to the recent path, ignoring missing RTT.
// Expire old samples after a pause so a new route can learn its own baseline.
func (a *hostABR) excessDelay(ms int64, now time.Time) int64 {
	if ms <= 0 {
		return 0
	}
	if now.Sub(a.lastRTT) > 5*time.Second {
		a.resetDelay()
	}
	a.lastRTT = now
	a.rttWindow[a.rttIndex] = ms
	a.rttIndex = (a.rttIndex + 1) % len(a.rttWindow)
	base := ms
	for _, sample := range a.rttWindow {
		if sample > 0 && sample < base {
			base = sample
		}
	}
	return ms - base
}

// ObserveTelemetry consumes 1Hz client-reported RTT, packet loss, and dropped-frame deltas
// so Web/Viewer clients act purely as telemetry reporters under Host single-loop ABR.
func (a *hostABR) ObserveTelemetry(rttMs int64, lossPct float64, droppedDelta int64, now time.Time) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled {
		return 0, false
	}
	delay := a.excessDelay(rttMs, now)
	isBad := lossPct >= 3.0 || droppedDelta >= 2 || delay >= 30
	isGood := lossPct <= 0.5 && droppedDelta == 0 && delay < 15
	if !isGood {
		if !a.nextHandoverStep.IsZero() {
			a.holdGrowthUntil = now.Add(abrRecoverCooldown)
		}
		a.nextHandoverStep = time.Time{}
	} else if a.ramping(now) {
		if rttMs < 0 || now.Before(a.nextHandoverStep) {
			return 0, false
		}
		// Do not start a drop cooldown here. If the new path cannot carry
		// this step, congestion feedback must be able to reverse it at once.
		a.currentKbps = min(a.ceilingKbps, a.currentKbps+a.currentKbps/4)
		a.nextHandoverStep = now.Add(abrHandoverInterval)
		if a.currentKbps == a.ceilingKbps {
			a.nextHandoverStep = time.Time{}
		}
		return a.currentKbps, true
	}
	if delay >= 15 || isBad {
		a.holdGrowthUntil = now.Add(abrRecoverCooldown)
	}
	if isBad {
		a.badStreak++
		a.goodStreak = 0
	} else if isGood {
		a.goodStreak++
		a.badStreak = 0
	} else {
		a.badStreak = 0
		a.goodStreak = 0
	}
	if a.badStreak >= 2 && (a.lastDrop.IsZero() || now.Sub(a.lastDrop) >= abrDropCooldown) {
		a.badStreak = 0
		factor := 0.78
		if delay >= 60 {
			factor = 0.60
		}
		next := int(float64(a.currentKbps) * factor)
		if next < abrFloorKbps {
			next = abrFloorKbps
		}
		if next != a.currentKbps {
			a.currentKbps = next
			a.lastChange, a.lastDrop = now, now
			return next, true
		}
	} else if a.goodStreak >= 5 && !now.Before(a.holdGrowthUntil) && a.currentKbps < a.ceilingKbps && (a.lastChange.IsZero() || now.Sub(a.lastChange) >= abrRecoverCooldown) {
		a.goodStreak = 0
		next := a.recoveryRate(now)
		if next != a.currentKbps {
			a.currentKbps = next
			a.lastChange = now
			return next, true
		}
	}
	return 0, false
}
