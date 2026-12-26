package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"runtime"
	"slices"
	"time"

	"xdesk/server/internal/stream"
)

const maxHostCursorCache = 64

type cursorSync struct {
	shape, hash string
	order       []string
	lastAttempt time.Time
}

// Mirror the viewer LRU only after a packet enters the ordered control
// channel. A full queue or a throttled PNG must not create phantom hits.
func (c *cursorSync) send(ctx context.Context, ps *peerSession, sample cursorObservation, now time.Time) {
	if shape := sample.shape; shape != "" && shape != c.shape {
		payload, _ := json.Marshal(struct {
			Type  string `json:"type"`
			Shape string `json:"shape"`
		}{"cursor.shape", shape})
		if !ps.sendControl(ctx, payload, false, false) {
			return
		}
		c.shape = shape
	}
	img := sample.img
	if img.Empty || img.Hash == "" || img.Hash == c.hash {
		return
	}
	index := slices.Index(c.order, img.Hash)
	msg := struct {
		Type   string `json:"type"`
		Hash   string `json:"hash"`
		Cached bool   `json:"cached,omitempty"`
		HotX   int    `json:"hot_x"`
		HotY   int    `json:"hot_y"`
		PNG    string `json:"png,omitempty"`
		W      int    `json:"w,omitempty"`
		H      int    `json:"h,omitempty"`
	}{Type: "cursor.image", Hash: img.Hash, HotX: img.HotX, HotY: img.HotY, Cached: index >= 0}
	if !msg.Cached {
		if img.PNG == "" || now.Sub(c.lastAttempt) < 60*time.Millisecond {
			return
		}
		c.lastAttempt = now
		msg.PNG, msg.W, msg.H = img.PNG, img.W, img.H
	}
	payload, _ := json.Marshal(msg)
	if !ps.sendControl(ctx, payload, false, false) {
		return
	}
	if index < 0 && len(c.order) >= maxHostCursorCache {
		index = 0
	}
	if index >= 0 {
		c.order = slices.Delete(c.order, index, index+1)
	}
	c.order = append(c.order, img.Hash)
	c.hash = img.Hash
}

func (a *Agent) runSmartMouseLoop(ctx context.Context, ps *peerSession) {
	var detector SmartMouseDetector
	var sampler cursorSampler
	defer sampler.close()
	start := time.Now()
	ticker := time.NewTicker(cursorSampleInterval)
	defer ticker.Stop()
	synced := false
	var cursor cursorSync
	var pos overlayPositionSync
	var retryAck time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ps.probing.Load() || ps.standby.Load() {
				synced = false
				cursor = cursorSync{}
				pos = overlayPositionSync{}
				continue
			}
			now := time.Now()
			ps.capLock.Lock()
			if ps.cursorAckPending.Load() && ps.applied.Pipeline != "" && !now.Before(retryAck) {
				retryAck = now.Add(80 * time.Millisecond)
				a.sendCaptureState(ps, ps.applied)
			}
			id, pipeline := ps.activeDisplayID, ps.applied.Pipeline
			p := ps.portal.Load()
			overlayRevision := ps.cursorOverlayRev
			overlay := ps.applied.CursorOverlay && !ps.cursorAckPending.Load() && p != nil && p.cursor != nil
			ps.capLock.Unlock()
			if !overlay {
				pos = overlayPositionSync{}
			} else if pos.source != p || pos.revision != overlayRevision {
				pos = overlayPositionSync{source: p, revision: overlayRevision}
				cursor.hash = ""
			}
			var sample cursorObservation
			ok := true
			if p != nil {
				// Wayland input and coordinates belong to the selected source.
				// Revocation or an unavailable grant must release any auto-lock.
				sample.CursorShowing = true
				if p.cursor != nil && !p.cursorFailed.Load() && pipeline != "" {
					sample = p.cursor()
					if sample.cursorLost {
						a.cursorObserverLost(ps, p)
						overlay = false
					}
					if p != ps.portal.Load() {
						continue
					}
				}
			} else {
				sample, ok = sampler.read(id, pipeline)
			}
			if !ok {
				detector.hasUnlockCand = false
				continue
			}
			lastKey := ps.lastKeyMs.Load()
			sample.RecentlyTyped = lastKey > 0 && now.UnixMilli()-lastKey < cursorIdleDelay.Milliseconds()
			sample.PrivacyActive = IsPrivacyBlackoutActive()
			next, changed := detector.observe(sample, now.Sub(start).Milliseconds())
			if changed || !synced {
				bounds := sample.bounds
				if !changed {
					// Synchronizing a new route must not warp a free pointer.
					bounds = image.Rectangle{}
				}
				synced = ps.sendControl(ctx, next.packet(bounds), false, true)
			}
			if !next.Locked && image.Pt(sample.X, sample.Y).In(sample.bounds) {
				cursor.send(ctx, ps, sample, now)
			}
			if overlay && ps.portal.Load() == p {
				pos.send(ctx, ps, sample, next.Locked, now)
			}
		}
	}
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Signed subtraction handles sequence wraparound. Caller holds gamepadMu.
func (ps *peerSession) acceptGamepad(idx int, seq uint32) bool {
	last := ps.gamepadSeq[idx]
	if seq == 0 || (last != 0 && int32(seq-last) <= 0) {
		return false
	}
	ps.gamepadSeq[idx] = seq
	return true
}

func (ps *peerSession) handleInputPacket(raw []byte) {
	if ps.headless || ps.rootCtx == nil || ps.rootCtx.Err() != nil || ps.standby.Load() || ps.probing.Load() {
		return
	}
	if pad, seq, ok := stream.DecodeBinaryGamepad(raw); ok {
		ps.gamepadMu.Lock()
		defer ps.gamepadMu.Unlock()
		if p := ps.portal.Load(); p != nil && !p.desktopGranted {
			return
		}
		if ps.standby.Load() || ps.rootCtx.Err() != nil || !ps.acceptGamepad(pad.Index, seq) {
			return
		}
		if pad == (stream.GamepadState{Index: pad.Index}) {
			ps.activeGamepads.And(^(uint32(1) << pad.Index))
		} else {
			ps.activeGamepads.Or(1 << pad.Index)
		}
		ps.routeGamepad(pad)
		return
	}
	if m, ok := stream.DecodeBinaryInput(raw); ok {
		ps.pointerMu.Lock()
		defer ps.pointerMu.Unlock()
		if ps.standby.Load() || ps.rootCtx.Err() != nil || ps.portal.Load() == blockedPortalInput {
			return
		}
		switch m.Kind {
		case stream.InputBinMouseRel:
			if m.DX != 0 || m.DY != 0 {
				if p := ps.portal.Load(); p != nil {
					p.send('R', float64(m.DX), float64(m.DY))
				} else {
					InjectMouseRelative(m.DX, m.DY)
				}
			}
		case stream.InputBinMouseAbs:
			ps.pointer.move(m.PointerSeq, m.X, m.Y, ps.mouseAbsolute)
		case stream.InputBinMouseWheel:
			if runtime.GOOS == "linux" {
				m.DX = discreteWheel(&ps.wheelX, m.DX)
				m.DY = discreteWheel(&ps.wheelY, m.DY)
				if m.DX == 0 && m.DY == 0 {
					return
				}
			}
			if p := ps.portal.Load(); p != nil {
				p.send('W', float64(m.DX), float64(m.DY))
			} else {
				InjectMouseWheelXY(m.DX, m.DY)
			}
		}
	}
}

// X11 button events and the portal discrete axis use whole notches.
// Keep fractions per peer under pointerMu and cap a single injection burst.
func discreteWheel(remainder *int, delta int) int {
	sum := *remainder + delta
	*remainder = sum % 120
	return max(-12, min(12, sum/120)) * 120
}

const maxInjectTextRunes = 4096

// sanitizeTypeText normalizes CRLF to LF, removes NUL bytes, and caps length for safe keystroke injection.
func sanitizeTypeText(text string) string {
	if text == "" {
		return ""
	}
	out := make([]rune, 0, min(len(text), maxInjectTextRunes))
	prevCR := false
	for _, r := range text {
		if r == 0 {
			continue
		}
		if r == '\r' {
			out = append(out, '\n')
			prevCR = true
			if len(out) >= maxInjectTextRunes {
				break
			}
			continue
		}
		if r == '\n' && prevCR {
			prevCR = false
			continue
		}
		prevCR = false
		out = append(out, r)
		if len(out) >= maxInjectTextRunes {
			break
		}
	}
	return string(out)
}

func (ps *peerSession) handleShortcutCombo(combo string) {
	input := ps.portal.Load()
	key := func(vk uint16, down bool) { heldControl{vk: vk, portal: input}.inject(down) }
	tap := func(vk uint16) {
		key(vk, true)
		key(vk, false)
	}
	combo2 := func(m, k uint16) {
		key(m, true)
		key(k, true)
		key(k, false)
		key(m, false)
	}
	combo3 := func(m1, m2, k uint16) {
		key(m1, true)
		key(m2, true)
		key(k, true)
		key(k, false)
		key(m2, false)
		key(m1, false)
	}
	switch combo {
	case "Ctrl+Shift+Esc":
		combo3(0x11, 0x10, 0x1B)
	case "Win", "Super":
		tap(0x5B)
	case "Win+D", "Super+D":
		combo2(0x5B, 0x44)
	case "Alt+Tab":
		combo2(0x12, 0x09)
	case "PrintScreen":
		tap(0x2C)
	// macOS system shortcuts (0x5B maps to kVK_Command on darwin)
	case "Cmd+Space":
		combo2(0x5B, 0x20)
	case "Cmd+Tab":
		combo2(0x5B, 0x09)
	case "Cmd+Option+Esc":
		combo3(0x5B, 0x12, 0x1B)
	case "Ctrl+Cmd+Q":
		combo3(0x11, 0x5B, 0x51)
	case "Cmd+Shift+4":
		combo3(0x5B, 0x10, 0x34)
	case "Cmd+H":
		combo2(0x5B, 0x48)
	// Linux system shortcuts
	case "Ctrl+Alt+T":
		combo3(0x11, 0x12, 0x54)
	}
}
