package hostagent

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
	X                  int
	Y                  int
}

// SmartMouseDetector implements asymmetric debounce (0ms lock, ~40ms unlock)
// to mirror UU GameViewer's seamless FPS 3D camera <-> UI menu switching.
type SmartMouseDetector struct {
	unlockDebounceMs  int64
	locked            bool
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
	shouldLock := !s.CursorShowing || s.ClippedTinyRect || s.CenterWarpDetected || s.TransparentCursor
	if shouldLock {
		d.hasUnlockCand = false
		if !d.locked {
			d.locked = true
			d.lastX = s.X
			d.lastY = s.Y
			return CursorLockState{Locked: true, X: s.X, Y: s.Y}, true
		}
		return CursorLockState{Locked: true, X: d.lastX, Y: d.lastY}, false
	}

	if !d.locked {
		d.hasUnlockCand = false
		d.lastX = s.X
		d.lastY = s.Y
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
