package hostagent

import (
	"encoding/json"
	"image"
	"testing"
	"time"
)

func TestSmartMouseAsymmetricDebounce(t *testing.T) {
	var d SmartMouseDetector

	// 0ms immediate lock when cursor hides
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, ClippedTinyRect: true, X: 960, Y: 540}, 100)
	if !changed || !st.Locked {
		t.Fatalf("expected immediate lock, got st=%+v changed=%v", st, changed)
	}

	// Single-frame flicker to visible at 116ms must NOT unlock
	st, changed = d.Evaluate(CursorSample{CursorShowing: true, X: 400, Y: 300}, 116)
	if changed || !st.Locked {
		t.Fatalf("expected flicker not to unlock")
	}

	// Returning to locked resets unlock candidate timer
	_, changed = d.Evaluate(CursorSample{CursorShowing: false, X: 960, Y: 540}, 132)
	if changed {
		t.Fatalf("expected no state change returning to locked")
	}

	// Sustained visible cursor >= 40ms unlocks with coordinates
	_, changed = d.Evaluate(CursorSample{CursorShowing: true, X: 640, Y: 360}, 200)
	if changed {
		t.Fatalf("expected debounce wait at 200ms")
	}
	_, changed = d.Evaluate(CursorSample{CursorShowing: true, X: 642, Y: 362}, 220)
	if changed {
		t.Fatalf("expected debounce wait at 220ms")
	}
	st, changed = d.Evaluate(CursorSample{CursorShowing: true, X: 645, Y: 365}, 240)
	if !changed || st.Locked || st.X != 645 || st.Y != 365 {
		t.Fatalf("expected debounced unlock at 240ms, got st=%+v changed=%v", st, changed)
	}
}

func TestSmartMouseIgnoresTypingHide(t *testing.T) {
	var d SmartMouseDetector

	// Bare hidden cursor right after typing (Windows SPI_SETMOUSEVANISH) must NOT lock.
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, RecentlyTyped: true, X: 500, Y: 100}, 100)
	if changed || st.Locked {
		t.Fatalf("expected typing cursor vanish not to lock, got st=%+v changed=%v", st, changed)
	}

	// Real 3D game lock signal (e.g. ClippedTinyRect while pressing WASD) MUST still lock immediately.
	st, changed = d.Evaluate(CursorSample{CursorShowing: false, ClippedTinyRect: true, RecentlyTyped: true, X: 960, Y: 540}, 120)
	if !changed || !st.Locked {
		t.Fatalf("expected strong lock signal during key input to lock, got st=%+v changed=%v", st, changed)
	}
}

func TestSmartMouseKeepsLastPositionAcrossCaptureBoundsChange(t *testing.T) {
	var d SmartMouseDetector
	d.observe(cursorObservation{
		bounds:       image.Rect(-1920, 0, 0, 1080),
		CursorSample: CursorSample{X: -900, Y: 500, ClippedTinyRect: true},
	}, 0)
	visible := cursorObservation{
		bounds:       image.Rect(0, 0, 1920, 1080),
		CursorSample: CursorSample{X: 420, Y: 380, CursorShowing: true},
		img:          CursorImage{Hash: "visible"},
	}
	for _, now := range []int64{8, 40} {
		st, changed := d.observe(visible, now)
		if changed || !st.Locked || st.X != -900 || st.Y != 500 {
			t.Fatalf("capture change lost the last lock position at %d ms: %+v", now, st)
		}
	}
	if st, changed := d.observe(visible, 48); !changed || st.Locked || st.X != 420 || st.Y != 380 {
		t.Fatalf("unlock did not use the current cursor position: %+v", st)
	}
}

func TestSmartMouseIgnoresIdleVideoHide(t *testing.T) {
	var d SmartMouseDetector

	// Normal visible cursor establishes baseline position.
	st, changed := d.Evaluate(CursorSample{CursorShowing: true, X: 500, Y: 500}, 100)
	if changed || st.Locked {
		t.Fatalf("expected unlocked baseline, got st=%+v changed=%v", st, changed)
	}

	// Video player hides stationary cursor after idle timeout -> MUST NOT lock.
	st, changed = d.Evaluate(CursorSample{CursorShowing: false, X: 500, Y: 500}, 2500)
	if changed || st.Locked {
		t.Fatalf("expected stationary hidden cursor not to lock, got st=%+v changed=%v", st, changed)
	}

	// Moving cursor while hidden -> SHOULD lock immediately even right after pressing WASD/Tab/Esc.
	st, changed = d.Evaluate(CursorSample{CursorShowing: false, RecentlyTyped: true, X: 520, Y: 510}, 2520)
	if !changed || !st.Locked {
		t.Fatalf("expected moving hidden cursor to lock even after key press, got st=%+v changed=%v", st, changed)
	}
}

func TestSmartMouseLocksOnClippedHiddenWindow(t *testing.T) {
	var d SmartMouseDetector
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, ClippedWindow: true, RecentlyTyped: true, X: 960, Y: 540}, 100)
	if !changed || !st.Locked {
		t.Fatalf("expected clipped hidden window cursor to lock immediately, got st=%+v changed=%v", st, changed)
	}
}

func TestSmartMouseMenuKeysRespectDebounce(t *testing.T) {
	var d SmartMouseDetector
	if cursorUnlockDelay < 30*time.Millisecond || cursorUnlockDelay+cursorSampleInterval > 50*time.Millisecond {
		t.Fatalf("unlock timing out of range: delay=%v interval=%v", cursorUnlockDelay, cursorSampleInterval)
	}
	d.Evaluate(CursorSample{ClippedTinyRect: true}, 100)
	for _, now := range []int64{108, 132, 147, 148} {
		st, changed := d.Evaluate(CursorSample{CursorShowing: true, RecentlyTyped: true, X: int(now), Y: 360}, now)
		if changed != (now == 148) || st.Locked == changed {
			t.Fatalf("unexpected unlock timing at %d: %+v changed=%v", now, st, changed)
		}
		if changed && (st.X != 148 || st.Y != 360) {
			t.Fatalf("stale unlock coordinates: %+v", st)
		}
	}
}

func TestSmartMouseImmediateSignals(t *testing.T) {
	for name, s := range map[string]CursorSample{
		"hidden":      {},
		"clipped":     {CursorShowing: true, ClippedTinyRect: true},
		"warped":      {CursorShowing: true, CenterWarpDetected: true},
		"transparent": {CursorShowing: true, TransparentCursor: true},
	} {
		t.Run(name, func(t *testing.T) {
			var d SmartMouseDetector
			st, changed := d.Evaluate(s, 0)
			if !changed || !st.Locked {
				t.Fatalf("first sample did not lock: %+v changed=%v", st, changed)
			}
			if _, changed := d.Evaluate(s, 8); changed {
				t.Fatal("duplicate lock")
			}
		})
	}
}

func TestSmartMouseWarpExpiresWithDebounce(t *testing.T) {
	var d SmartMouseDetector
	b := image.Rect(-1920, -200, 0, 880)
	o := cursorObservation{bounds: b, warpTarget: b, CursorSample: CursorSample{CursorShowing: true, Y: 340}}
	for i, x := range []int{-850, -960, -880, -960, -960, -960, -960, -960, -960, -960} {
		o.X = x
		st, changed := d.observe(o, int64(i)*8)
		if st.Locked != (i >= 3 && i < 9) || changed != (i == 3 || i == 9) {
			t.Fatalf("unexpected warp or stale signal at step %d: %+v changed=%v", i, st, changed)
		}
	}
}

func TestSmartMouseCaptureCoordinates(t *testing.T) {
	b := image.Rect(-1920, -1080, 0, 0)
	for _, tc := range []struct{ x, y, nx, ny int }{
		{-1920, -1080, 0, 0}, {-1, -1, 65535, 65535},
		{-960, -540, 32785, 32798}, {0, -100, -1, -1}, {-1, 0, -1, -1},
	} {
		var msg struct {
			Type   string
			Locked bool
			X, Y   *int
		}
		packet := CursorLockState{X: tc.x, Y: tc.y}.packet(b)
		if err := json.Unmarshal(packet, &msg); err != nil || msg.Type != "cursor.state" || msg.Locked {
			t.Fatalf("invalid state: %s (%v)", packet, err)
		}
		if tc.nx < 0 {
			if msg.X != nil || msg.Y != nil {
				t.Fatalf("off-screen alignment: %s", packet)
			}
		} else if msg.X == nil || msg.Y == nil || *msg.X != tc.nx || *msg.Y != tc.ny {
			t.Fatalf("expected (%d,%d), got %s", tc.nx, tc.ny, packet)
		}
	}
}

func TestSmartMouseIndependentDisplays(t *testing.T) {
	var d SmartMouseDetector
	o := cursorObservation{
		bounds:       image.Rect(0, 0, 1920, 1080),
		CursorSample: CursorSample{X: -960, Y: 540, CursorShowing: true},
		img:          CursorImage{Empty: true},
	}
	if st, _ := d.observe(o, 0); st.Locked {
		t.Fatal("game on non-captured display locked mouse")
	}
	o.bounds = image.Rect(-1920, 0, 0, 1080)
	if st, changed := d.observe(o, 8); !changed || !st.Locked {
		t.Fatal("transparent cursor on selected display missed")
	}
	o.bounds = image.Rect(0, 0, 1920, 1080)
	if st, _ := d.observe(o, 16); !st.Locked {
		t.Fatal("switch bypassed unlock debounce")
	}
	if st, changed := d.observe(o, 56); !changed || st.Locked {
		t.Fatal("game on previous display retained lock")
	}
}

func TestSmartMouseIgnoresPrivacyBlackoutGlitch(t *testing.T) {
	var d SmartMouseDetector
	_, _ = d.Evaluate(CursorSample{CursorShowing: true, X: 400, Y: 400}, 100)
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, PrivacyActive: true, X: 420, Y: 410}, 120)
	if changed || st.Locked {
		t.Fatalf("expected privacy blackout hidden cursor not to lock, got st=%+v changed=%v", st, changed)
	}
}
