package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"runtime"
	"time"

	"github.com/hashicorp/golang-lru/v2/simplelru"

	hostinput "xdesk/server/internal/hostagent/input"
	"xdesk/server/internal/hostagent/privacy"
	"xdesk/server/internal/stream"
)

type cursorSync struct {
	shape, hash string
	sent        *simplelru.LRU[string, struct{}]
	lastAttempt time.Time
}

// Mirror the viewer LRU only after a packet enters the ordered control
// channel. A full queue or a throttled PNG must not create phantom hits.
func (c *cursorSync) send(ctx context.Context, ps *peerSession, sample hostinput.Observation, now time.Time) {
	if shape := sample.Shape; shape != "" && shape != c.shape {
		payload, _ := json.Marshal(struct {
			Type  string `json:"type"`
			Shape string `json:"shape"`
		}{"cursor.shape", shape})
		if !ps.sendControl(ctx, payload, false, false) {
			return
		}
		c.shape = shape
	}
	img := sample.Image
	if img.Empty || img.Hash == "" || img.Hash == c.hash {
		return
	}
	// Contains leaves recency unchanged until delivery succeeds.
	cached := c.sent != nil && c.sent.Contains(img.Hash)
	msg := struct {
		Type   string `json:"type"`
		Hash   string `json:"hash"`
		Cached bool   `json:"cached,omitempty"`
		HotX   int    `json:"hot_x"`
		HotY   int    `json:"hot_y"`
		PNG    string `json:"png,omitempty"`
		W      int    `json:"w,omitempty"`
		H      int    `json:"h,omitempty"`
	}{Type: "cursor.image", Hash: img.Hash, HotX: img.HotX, HotY: img.HotY, Cached: cached}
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
	if c.sent == nil {
		c.sent, _ = simplelru.NewLRU[string, struct{}](stream.CursorCacheSize, nil)
	}
	c.sent.Add(img.Hash, struct{}{})
	c.hash = img.Hash
}

func (a *Agent) runSmartMouseLoop(ctx context.Context, ps *peerSession) {
	var detector hostinput.SmartMouseDetector
	var sampler cursorSampler
	defer sampler.close()
	start := time.Now()
	ticker := time.NewTicker(hostinput.SampleInterval)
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
				ps.capLock.Unlock()
				retryAck = now.Add(80 * time.Millisecond)
				a.publishCaptureState(ps, nil)
				ps.capLock.Lock()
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
			var sample hostinput.Observation
			ok := true
			if p != nil {
				// Wayland input and coordinates belong to the selected source.
				// Revocation or an unavailable grant must release any auto-lock.
				sample.CursorShowing = true
				if p.cursor != nil && !p.cursorFailed.Load() && pipeline != "" {
					sample = p.cursor()
					if sample.Lost {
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
				detector.CancelUnlock()
				continue
			}
			lastKey := ps.lastKeyMs.Load()
			sample.RecentlyTyped = lastKey > 0 && now.UnixMilli()-lastKey < hostinput.IdleDelay.Milliseconds()
			sample.PrivacyActive = privacy.Active()
			next, changed := detector.Observe(sample, now.Sub(start).Milliseconds())
			if changed || !synced {
				bounds := sample.Bounds
				if !changed {
					// Synchronizing a new route must not warp a free pointer.
					bounds = image.Rectangle{}
				}
				synced = ps.sendControl(ctx, next.Packet(bounds), false, true)
			}
			if !next.Locked && image.Pt(sample.X, sample.Y).In(sample.Bounds) {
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
		if ps.assistance() {
			return
		}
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
		if ps.pads != nil {
			ps.pads.Route(pad)
		}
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
			ps.pointer.Move(m.PointerSeq, m.X, m.Y, ps.mouseAbsolute)
		case stream.InputBinMouseWheel:
			if runtime.GOOS == "linux" {
				m.DX = hostinput.DiscreteWheel(&ps.wheelX, m.DX)
				m.DY = hostinput.DiscreteWheel(&ps.wheelY, m.DY)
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

func (a *Agent) handleShortcutCombo(ps *peerSession, combo string) {
	switch combo {
	case "Ctrl+Shift+Esc":
		a.inputs.shortcut(ps, 0x11, 0x10, 0x1B)
	case "Win", "Super":
		a.inputs.shortcut(ps, 0x5B)
	case "Win+D", "Super+D":
		a.inputs.shortcut(ps, 0x5B, 0x44)
	case "Alt+Tab":
		a.inputs.shortcut(ps, 0x12, 0x09)
	case "PrintScreen":
		a.inputs.shortcut(ps, 0x2C)
	// macOS system shortcuts (0x5B maps to kVK_Command on darwin)
	case "Cmd+Space":
		a.inputs.shortcut(ps, 0x5B, 0x20)
	case "Cmd+Tab":
		a.inputs.shortcut(ps, 0x5B, 0x09)
	case "Cmd+Option+Esc":
		a.inputs.shortcut(ps, 0x5B, 0x12, 0x1B)
	case "Ctrl+Cmd+Q":
		a.inputs.shortcut(ps, 0x11, 0x5B, 0x51)
	case "Cmd+Shift+4":
		a.inputs.shortcut(ps, 0x5B, 0x10, 0x34)
	case "Cmd+H":
		a.inputs.shortcut(ps, 0x5B, 0x48)
	// Linux system shortcuts
	case "Ctrl+Alt+T":
		a.inputs.shortcut(ps, 0x11, 0x12, 0x54)
	}
}
