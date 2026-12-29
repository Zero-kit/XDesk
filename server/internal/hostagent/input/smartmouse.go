package input

import (
	"encoding/json"
	"image"
	"time"
)

const (
	SampleInterval = 8 * time.Millisecond
	UnlockDelay    = 40 * time.Millisecond
	IdleDelay      = 1500 * time.Millisecond
)

type CursorLockState struct {
	Locked bool
	X, Y   int
}

// cursor.state uses the same unsigned 16-bit axes as absolute mouse input.
// Desktop pixels may be negative, scaled, or on a different monitor. Omit
// both axes when the viewer cannot align to a point in its capture.
func (state CursorLockState) Packet(bounds image.Rectangle) []byte {
	msg := map[string]any{"type": "cursor.state", "locked": state.Locked}
	if image.Pt(state.X, state.Y).In(bounds) && bounds.Dx() > 1 && bounds.Dy() > 1 {
		axis := func(pixel, size int) int {
			return (pixel*65535 + (size-1)/2) / (size - 1)
		}
		msg["x"] = axis(state.X-bounds.Min.X, bounds.Dx())
		msg["y"] = axis(state.Y-bounds.Min.Y, bounds.Dy())
	}
	raw, _ := json.Marshal(msg)
	return raw
}

type CursorSample struct {
	CursorShowing      bool
	ClippedTinyRect    bool
	ClippedWindow      bool
	CenterWarpDetected bool
	TransparentCursor  bool
	RecentlyTyped      bool
	PrivacyActive      bool
	X                  int
	Y                  int
}

type Observation struct {
	CursorSample
	Bounds                       image.Rectangle // capture in the cursor's OS coordinate space
	WarpTarget                   image.Rectangle // foreground window or display
	Shape                        string
	Image                        CursorImage
	Missing, Lost                bool
	hiddenMotion, unprovenHidden bool
}

// Each session has its own monotonic clock, capture area and warp history.
type SmartMouseDetector struct {
	locked            bool
	hasLastPos        bool
	lastX, lastY      int
	lastMotionAt      int64
	unlockCandidateAt int64
	hasUnlockCand     bool
	warp              centerWarpTracker
	bounds            image.Rectangle
}

func (d *SmartMouseDetector) Observe(o Observation, nowMs int64) (CursorLockState, bool) {
	if o.Bounds != d.bounds {
		*d = SmartMouseDetector{locked: d.locked, bounds: o.Bounds, lastX: d.lastX, lastY: d.lastY}
	}
	if !o.Bounds.Empty() && !image.Pt(o.X, o.Y).In(o.Bounds) {
		// Another monitor's game must not capture this viewer's mouse.
		d.warp = centerWarpTracker{}
		return d.Evaluate(CursorSample{CursorShowing: true, X: o.X, Y: o.Y}, nowMs)
	}
	o.CenterWarpDetected = d.warp.observe(image.Pt(o.X, o.Y), o.WarpTarget, nowMs)
	o.TransparentCursor = o.Image.Empty || o.hiddenMotion
	if o.unprovenHidden {
		o.CursorShowing = true
		o.TransparentCursor = false
	}
	return d.Evaluate(o.CursorSample, nowMs)
}

// Evaluate locks on the first positive sample. All exits, including menu
// keys, require a continuous 40 ms of unlocked samples.
func (d *SmartMouseDetector) Evaluate(s CursorSample, nowMs int64) (CursorLockState, bool) {
	moved := d.hasLastPos && (s.X != d.lastX || s.Y != d.lastY)
	if !d.hasLastPos || moved {
		d.lastMotionAt = nowMs
	}
	// A stationary pointer hidden by a keystroke or an idle video player
	// isn't evidence of camera control. Movement while hidden always is.
	hidden := !s.CursorShowing && (d.locked || s.ClippedWindow || moved ||
		(!s.RecentlyTyped && nowMs-d.lastMotionAt < IdleDelay.Milliseconds()))
	strong := s.ClippedTinyRect || s.CenterWarpDetected
	lock := strong || (!s.PrivacyActive && (hidden || s.TransparentCursor))
	if d.locked && !lock {
		if !d.hasUnlockCand {
			d.hasUnlockCand = true
			d.unlockCandidateAt = nowMs
		}
		if nowMs-d.unlockCandidateAt < UnlockDelay.Milliseconds() {
			return CursorLockState{Locked: true, X: d.lastX, Y: d.lastY}, false
		}
	}
	changed := d.locked != lock
	d.locked = lock
	d.hasUnlockCand = false
	d.hasLastPos = true
	d.lastX, d.lastY = s.X, s.Y
	return CursorLockState{Locked: lock, X: s.X, Y: s.Y}, changed
}

// Two snaps to the same center distinguish a game warp from ordinary
// movement. The history window is not a hold timer for the locked state.
type centerWarpTracker struct {
	target  image.Rectangle
	prev    image.Point
	hasHit  bool
	lastHit int64
}

func (w *centerWarpTracker) observe(p image.Point, target image.Rectangle, nowMs int64) bool {
	if target != w.target || target.Dx() < 100 || target.Dy() < 100 {
		*w = centerWarpTracker{target: target, prev: p}
		return false
	}
	center := target.Min.Add(target.Size().Div(2))
	dist := func(pos image.Point) int {
		d := pos.Sub(center)
		return max(d.X, -d.X, d.Y, -d.Y)
	}
	snapped := dist(w.prev) >= 12 && dist(p) <= 4
	w.prev = p
	if !snapped {
		return false
	}
	warped := w.hasHit && nowMs-w.lastHit <= 600
	w.hasHit, w.lastHit = true, nowMs
	return warped
}

// Missing observations interrupt a continuous unlock confirmation.
func (d *SmartMouseDetector) CancelUnlock() { d.hasUnlockCand = false }
