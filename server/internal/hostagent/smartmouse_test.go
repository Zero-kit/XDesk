package hostagent

import "testing"

func TestSmartMouseAsymmetricDebounce(t *testing.T) {
	d := NewSmartMouseDetector(40)

	// 0ms immediate lock when cursor hides
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, ClippedTinyRect: true, X: 960, Y: 540}, 100)
	if !changed || !st.Locked {
		t.Fatalf("expected immediate lock, got st=%+v changed=%v", st, changed)
	}

	// Single-frame flicker to visible at 116ms must NOT unlock
	_, changed = d.Evaluate(CursorSample{CursorShowing: true, X: 400, Y: 300}, 116)
	if changed || !d.CurrentState().Locked {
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
	d := NewSmartMouseDetector(40)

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

func TestSmartMouseIgnoresIdleVideoHide(t *testing.T) {
	d := NewSmartMouseDetector(40)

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
	d := NewSmartMouseDetector(24)
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, ClippedWindow: true, RecentlyTyped: true, X: 960, Y: 540}, 100)
	if !changed || !st.Locked {
		t.Fatalf("expected clipped hidden window cursor to lock immediately, got st=%+v changed=%v", st, changed)
	}
}

func TestSmartMouseMenuKeyFastUnlock(t *testing.T) {
	d := NewSmartMouseDetector(80)
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, ClippedTinyRect: true, X: 960, Y: 540}, 100)
	if !changed || !st.Locked {
		t.Fatalf("expected lock, got st=%+v changed=%v", st, changed)
	}
	// Menu key pressed + cursor reappears -> 0ms immediate unlock without waiting 80ms.
	st, changed = d.Evaluate(CursorSample{CursorShowing: true, MenuKeyFastUnlock: true, X: 640, Y: 360}, 108)
	if !changed || st.Locked || st.X != 640 || st.Y != 360 {
		t.Fatalf("expected immediate menu-key unlock, got st=%+v changed=%v", st, changed)
	}
}

func TestSmartMouseIgnoresPrivacyBlackoutGlitch(t *testing.T) {
	d := NewSmartMouseDetector(40)
	_, _ = d.Evaluate(CursorSample{CursorShowing: true, X: 400, Y: 400}, 100)
	st, changed := d.Evaluate(CursorSample{CursorShowing: false, PrivacyActive: true, X: 420, Y: 410}, 120)
	if changed || st.Locked {
		t.Fatalf("expected privacy blackout hidden cursor not to lock, got st=%+v changed=%v", st, changed)
	}
}

func TestSplitAnnexB(t *testing.T) {
	stream := []byte{
		0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0x00, 0x1f,
		0x00, 0x00, 0x01, 0x68, 0xce, 0x3c, 0x80,
		0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84,
	}
	nalus := SplitAnnexB(stream)
	if len(nalus) != 3 {
		t.Fatalf("expected 3 NALUs, got %d", len(nalus))
	}
	if nalus[0][0] != 0x67 || nalus[1][0] != 0x68 || nalus[2][0] != 0x65 {
		t.Fatalf("unexpected NALU headers: %x %x %x", nalus[0][0], nalus[1][0], nalus[2][0])
	}
}
