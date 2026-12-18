package hostagent

import "sync"

type CursorLockState struct {
	Locked bool `json:"locked"`
	X      int  `json:"x"`
	Y      int  `json:"y"`
}

type CursorSample struct {
	CursorShowing      bool
	ClippedTinyRect    bool
	CenterWarpDetected bool
	TransparentCursor  bool
	RecentlyTyped      bool
	X                  int
	Y                  int
}

// SmartMouseDetector implements asymmetric debounce (0ms lock, ~40ms unlock)
// to mirror UU GameViewer's seamless FPS 3D camera <-> UI menu switching.
type SmartMouseDetector struct {
	unlockDebounceMs  int64
	locked            bool
	hasLastPos        bool
	lastX             int
	lastY             int
	unlockCandidateAt int64
	hasUnlockCand     bool
}

func NewSmartMouseDetector(unlockDebounceMs int64) *SmartMouseDetector {
	return &SmartMouseDetector{
		unlockDebounceMs: unlockDebounceMs,
	}
}

func (d *SmartMouseDetector) CurrentState() CursorLockState {
	return CursorLockState{Locked: d.locked, X: d.lastX, Y: d.lastY}
}

// Evaluate processes a sample at timestamp nowMs and returns (nextState, changed).
func (d *SmartMouseDetector) Evaluate(s CursorSample, nowMs int64) (CursorLockState, bool) {
	// Strong signals always lock immediately (even while typing or stationary).
	strongLock := s.ClippedTinyRect || s.CenterWarpDetected || s.TransparentCursor
	// Bare !CursorShowing can come from Windows hiding the pointer while typing
	// (SPI_SETMOUSEVANISH) or from idle video players. Only treat it as a fresh
	// 3D lock when the pointer actually moved while hidden and the user wasn't typing.
	movedWhileHidden := d.hasLastPos && (s.X != d.lastX || s.Y != d.lastY)
	hiddenLock := !s.CursorShowing && (d.locked || (!s.RecentlyTyped && movedWhileHidden))
	shouldLock := strongLock || hiddenLock
	if shouldLock {
		d.hasUnlockCand = false
		if !d.locked {
			d.locked = true
			d.lastX = s.X
			d.lastY = s.Y
			d.hasLastPos = true
			return CursorLockState{Locked: true, X: s.X, Y: s.Y}, true
		}
		return CursorLockState{Locked: true, X: d.lastX, Y: d.lastY}, false
	}

	if !d.locked {
		d.hasUnlockCand = false
		d.lastX = s.X
		d.lastY = s.Y
		d.hasLastPos = true
		return CursorLockState{Locked: false, X: s.X, Y: s.Y}, false
	}

	if !d.hasUnlockCand {
		d.hasUnlockCand = true
		d.unlockCandidateAt = nowMs
		return CursorLockState{Locked: true, X: d.lastX, Y: d.lastY}, false
	}

	if nowMs-d.unlockCandidateAt >= d.unlockDebounceMs {
		d.locked = false
		d.hasUnlockCand = false
		d.lastX = s.X
		d.lastY = s.Y
		return CursorLockState{Locked: false, X: s.X, Y: s.Y}, true
	}

	return CursorLockState{Locked: true, X: d.lastX, Y: d.lastY}, false
}

// centerWarpTracker detects repeated cursor warps back to a window or screen center
// (common in 3D/FPS games across Windows, macOS, and Linux).
type centerWarpTracker struct {
	mu       sync.Mutex
	prevX    int
	prevY    int
	hasPrev  bool
	hits     int
	lastHit  int64
	lastMove int64
}

func (w *centerWarpTracker) observe(x, y, cx, cy int, nowMs int64) bool {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hasPrev {
		prevDist := max(abs(w.prevX-cx), abs(w.prevY-cy))
		currDist := max(abs(x-cx), abs(y-cy))
		if prevDist >= 30 && currDist <= 1 {
			if nowMs-w.lastHit > 800 {
				w.hits = 1
			} else {
				w.hits++
			}
			w.lastHit = nowMs
		} else if prevDist >= 12 && currDist >= 12 {
			w.lastMove = nowMs
			if w.lastHit > 0 && w.lastMove-w.lastHit > 250 {
				w.hits = 0
			}
		}
	}
	w.prevX = x
	w.prevY = y
	w.hasPrev = true
	return w.hits >= 3 && nowMs-w.lastHit <= 800
}

func (w *centerWarpTracker) reset() {
	w.mu.Lock()
	w.hasPrev = false
	w.hits = 0
	w.lastHit = 0
	w.lastMove = 0
	w.mu.Unlock()
}
