package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"time"

	"xdesk/server/internal/stream"
)

const maxHostCursorCache = 64

func touchCursorLRU(order []string, hash string) ([]string, bool) {
	for i, h := range order {
		if h == hash {
			order = append(append(order[:i], order[i+1:]...), hash)
			return order, true
		}
	}
	if len(order) >= maxHostCursorCache {
		order = order[1:]
	}
	return append(order, hash), false
}

func (a *Agent) runSmartMouseLoop(ctx context.Context, ps *peerSession) {
	detector := NewSmartMouseDetector(24)
	ticker := time.NewTicker(8 * time.Millisecond)
	defer ticker.Stop()
	lastShape := ""
	lastImgHash := ""
	var sentHashes []string
	var lastImgSent time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			nowMs := now.UnixMilli()
			sample := SampleCursor()
			lastKey := ps.lastKeyMs.Load()
			sample.RecentlyTyped = lastKey > 0 && nowMs-lastKey < 1500
			lastMenu := ps.lastMenuKeyMs.Load()
			sample.MenuKeyFastUnlock = lastMenu > 0 && nowMs-lastMenu < 300
			sample.PrivacyActive = IsPrivacyBlackoutActive()
			next, changed := detector.Evaluate(sample, nowMs)
			if changed {
				payload, _ := json.Marshal(map[string]any{
					"type":   "cursor.state",
					"locked": next.Locked,
					"x":      next.X,
					"y":      next.Y,
				})
				a.sendCtrlJSON(ps, payload)
			}
			shape := CurrentCursorShape()
			if shape != "" && shape != lastShape {
				lastShape = shape
				payload, _ := json.Marshal(map[string]any{
					"type":  "cursor.shape",
					"shape": shape,
				})
				a.sendCtrlJSON(ps, payload)
			}
			if img, ok := CaptureCursorImage(); ok && !img.Empty && img.Hash != "" && img.Hash != lastImgHash {
				var hit bool
				sentHashes, hit = touchCursorLRU(sentHashes, img.Hash)
				if hit {
					lastImgHash = img.Hash
					payload, _ := json.Marshal(map[string]any{
						"type":   "cursor.image",
						"hash":   img.Hash,
						"cached": true,
						"hot_x":  img.HotX,
						"hot_y":  img.HotY,
					})
					a.sendCtrlJSON(ps, payload)
				} else if time.Since(lastImgSent) >= 60*time.Millisecond {
					lastImgHash = img.Hash
					lastImgSent = time.Now()
					payload, _ := json.Marshal(map[string]any{
						"type":  "cursor.image",
						"png":   img.PNG,
						"hot_x": img.HotX,
						"hot_y": img.HotY,
						"w":     img.W,
						"h":     img.H,
						"hash":  img.Hash,
					})
					a.sendCtrlJSON(ps, payload)
				} else {
					// Rate-limited miss: remove from sentHashes so the next tick sends the full PNG.
					sentHashes = sentHashes[:len(sentHashes)-1]
				}
			}
		}
	}
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (a *Agent) runClipboardSyncLoop(ctx context.Context, ps *peerSession) {
	// Seed initial clipboard hash so connecting does not immediately push stale content.
	if initText := ReadClipboardText(); initText != "" {
		ps.clipMu.Lock()
		ps.lastClipHash = sha256Hex(initText)
		ps.clipMu.Unlock()
	}
	if initImg, ok := ReadClipboardImagePNG(); ok && len(initImg) > 0 {
		ps.clipMu.Lock()
		ps.lastClipImgHash = sha256Hex(string(initImg))
		ps.clipMu.Unlock()
	}

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	tickCount := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tickCount++
			text := ReadClipboardText()
			if text != "" {
				hash := sha256Hex(text)
				ps.clipMu.Lock()
				same := hash == ps.lastClipHash
				if !same {
					ps.lastClipHash = hash
				}
				ps.clipMu.Unlock()
				if !same {
					payload, _ := json.Marshal(map[string]any{
						"type": "clipboard.text",
						"text": text,
						"hash": hash,
					})
					a.sendCtrlJSON(ps, payload)
				}
			}
			// Check image clipboard every ~1.2s to keep polling overhead low.
			if tickCount%3 == 0 {
				if pngBytes, ok := ReadClipboardImagePNG(); ok && len(pngBytes) > 0 {
					sum := sha256.Sum256(pngBytes)
					hash := hex.EncodeToString(sum[:])
					ps.clipMu.Lock()
					same := hash == ps.lastClipImgHash
					if !same {
						ps.lastClipImgHash = hash
					}
					ps.clipMu.Unlock()
					if !same {
						sendClipboardImage(func(p []byte) { a.sendCtrlJSON(ps, p) }, pngBytes, hash)
					}
				}
			}
		}
	}
}

func (ps *peerSession) handleInputPacket(raw []byte) {
	if ps.rootCtx.Err() != nil {
		return
	}
	// Fast path: 5-byte compact binary input frame (zero JSON reflection/allocation).
	if kind, a, b, nx, ny, ok := stream.DecodeBinaryInput(raw); ok {
		switch kind {
		case stream.InputBinMouseRel:
			if a != 0 || b != 0 {
				InjectMouseRelative(a, b)
			}
		case stream.InputBinMouseAbs:
			ps.mouseAbsolute(nx, ny)
		case stream.InputBinMouseWheel:
			InjectMouseWheelXY(a, b)
		}
		return
	}
	var pkt struct {
		T   string  `json:"t"`
		Dx  float64 `json:"dx"`
		Dy  float64 `json:"dy"`
		X   float64 `json:"x"`
		Y   float64 `json:"y"`
		Btn int     `json:"btn"`
		Dn  bool    `json:"dn"`
		D   int     `json:"d"`
		H   int     `json:"h"`
		I   int     `json:"i"`
		B   uint16  `json:"b"`
		LT  uint8   `json:"lt"`
		RT  uint8   `json:"rt"`
		LX  int16   `json:"lx"`
		LY  int16   `json:"ly"`
		RX  int16   `json:"rx"`
		RY  int16   `json:"ry"`
	}
	if err := json.Unmarshal(raw, &pkt); err != nil {
		return
	}
	switch pkt.T {
	case "mr":
		dx := int(math.Round(pkt.Dx))
		dy := int(math.Round(pkt.Dy))
		if dx != 0 || dy != 0 {
			InjectMouseRelative(dx, dy)
		}
	case "ma":
		ps.mouseAbsolute(pkt.X, pkt.Y)
	case "mb":
		InjectMouseButton(pkt.Btn, pkt.Dn)
	case "mw":
		InjectMouseWheelXY(pkt.H, pkt.D)
	case "gp":
		InjectGamepadState(pkt.I, pkt.B, pkt.LT, pkt.RT, pkt.LX, pkt.LY, pkt.RX, pkt.RY)
	}
}

func handleShortcutCombo(combo string) {
	tap := func(vk uint16) {
		InjectKey(vk, true)
		InjectKey(vk, false)
	}
	combo2 := func(m, k uint16) {
		InjectKey(m, true)
		InjectKey(k, true)
		InjectKey(k, false)
		InjectKey(m, false)
	}
	combo3 := func(m1, m2, k uint16) {
		InjectKey(m1, true)
		InjectKey(m2, true)
		InjectKey(k, true)
		InjectKey(k, false)
		InjectKey(m2, false)
		InjectKey(m1, false)
	}
	switch combo {
	case "Ctrl+Alt+Del":
		if hostagentSendCAD := SendCtrlAltDel(); hostagentSendCAD {
			return
		}
		// Fall back to Ctrl + Shift + Esc (Task Manager) on user-mode Windows hosts.
		combo3(0x11, 0x10, 0x1B)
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
