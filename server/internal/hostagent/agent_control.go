package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"time"

	"xdesk/server/internal/stream"
)

func (a *Agent) runSmartMouseLoop(ctx context.Context, ps *peerSession) {
	detector := NewSmartMouseDetector(24)
	ticker := time.NewTicker(8 * time.Millisecond)
	defer ticker.Stop()
	lastShape := ""
	lastImgHash := ""
	var lastImgSent time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			sample := SampleCursor()
			lastKey := ps.lastKeyMs.Load()
			sample.RecentlyTyped = lastKey > 0 && now.UnixMilli()-lastKey < 1500
			next, changed := detector.Evaluate(sample, now.UnixMilli())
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
				if time.Since(lastImgSent) >= 80*time.Millisecond {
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

func (a *Agent) handleControlPacket(ps *peerSession, raw []byte) {
	if ps.rootCtx != nil && ps.rootCtx.Err() != nil {
		return
	}
	// Binary upload chunk frame: [0x01][idLen:1][id:idLen][index:4 BE][rawBytes...]
	if len(raw) > 6 && raw[0] == 0x01 {
		idLen := int(raw[1])
		if len(raw) >= 2+idLen+4 {
			id := string(raw[2 : 2+idLen])
			idx := int(binary.BigEndian.Uint32(raw[2+idLen : 6+idLen]))
			data := raw[6+idLen:]
			if done, savedPath, err := ps.fileRecv.addChunkRaw(id, idx, data); done {
				if err != nil {
					a.sendFileAck(ps, id, false, "", err.Error())
				} else {
					a.sendFileAck(ps, id, true, savedPath, "")
				}
			}
		}
		return
	}
	var pkt struct {
		Hidden       *bool   `json:"hidden"`
		Type         string  `json:"type"`
		VK           uint16  `json:"vk"`
		Down         bool    `json:"down"`
		Text         string  `json:"text"`
		Hash         string  `json:"hash"`
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		NewName      string  `json:"new_name"`
		Dir          string  `json:"dir"`
		Path         string  `json:"path"`
		Bin          bool    `json:"bin"`
		Action       string  `json:"action"`
		Enabled      *bool   `json:"enabled"`
		Width        int     `json:"width"`
		Height       int     `json:"height"`
		Size         int64   `json:"size"`
		Chunks       int     `json:"chunks"`
		Index        int     `json:"index"`
		Offset       int64   `json:"offset"`
		SHA256       string  `json:"sha256"`
		Rate         int     `json:"rate"`
		Data         string  `json:"data"`
		TS           float64 `json:"ts"`
		Combo        string  `json:"combo"`
		DisplayID    uint32  `json:"display_id"`
		AudioEnabled *bool   `json:"audio_enabled"`
		RemoteCursor *bool   `json:"remote_cursor"`
		Chroma444    *bool   `json:"chroma_444"`
		Quality      string  `json:"quality"`
		Codec        string  `json:"codec"`
		FPSCap       int     `json:"fps_cap"`
		BitrateKbps  int     `json:"bitrate_kbps"`
		Btn          int     `json:"btn"`
		Dn           bool    `json:"dn"`
		HasXY        bool    `json:"has_xy"`
		X            float64 `json:"x"`
		Y            float64 `json:"y"`
	}
	if err := json.Unmarshal(raw, &pkt); err != nil {
		return
	}
	switch pkt.Type {
	case "relay.ping":
		pong, _ := json.Marshal(map[string]any{
			"type": "relay.pong",
			"ts":   pkt.TS,
		})
		a.sendCtrlJSON(ps, pong)
	case "audio.prefs", "stream.prefs":
		if pkt.AudioEnabled != nil {
			if ps.audioMuted.Swap(!*pkt.AudioEnabled) != !*pkt.AudioEnabled {
				select {
				case ps.audioChange <- struct{}{}:
				default:
				}
			}
		}
		if pkt.Type == "audio.prefs" {
			return
		}
		ps.capLock.Lock()
		newFPS := ps.targetFPS
		if pkt.FPSCap > 0 {
			newFPS = pkt.FPSCap
			newFPS = min(144, max(15, newFPS))
		}
		newBitrate := ps.targetBitrateKbps
		if pkt.BitrateKbps > 0 {
			newBitrate = pkt.BitrateKbps
			if newBitrate < 1000 {
				newBitrate = 1000
			} else if newBitrate > 50000 {
				newBitrate = 50000
			}
		}
		quality := ps.targetQuality
		if pkt.BitrateKbps > 0 {
			quality = ""
			if stream.PresetBitrate(pkt.Quality) == newBitrate || stream.RelayBitrateCap(pkt.Quality) == newBitrate {
				quality = pkt.Quality
			}
		}
		newCodec := ps.targetCodec
		if pkt.Codec == codecAV1 || pkt.Codec == codecHEVC || pkt.Codec == "h265" || pkt.Codec == codecH264 || pkt.Codec == "auto" {
			if pkt.Codec == "h265" {
				newCodec = codecHEVC
			} else {
				newCodec = pkt.Codec
			}
		}
		newRemoteCursor := ps.remoteCursor
		if pkt.RemoteCursor != nil {
			newRemoteCursor = *pkt.RemoteCursor
		}
		newChroma444 := ps.chroma444
		if pkt.Chroma444 != nil {
			newChroma444 = *pkt.Chroma444
		}
		if ps.abr != nil && newBitrate > 0 {
			ps.abr.SetCeiling(newBitrate)
		}
		// Avoid restarting capture/encoder when a requested higher FPS clamps to the same effective display Hz.
		activeHz := 0
		if ps.activeDisplayID == 0 {
			activeHz = PrimaryRefreshRate()
		} else {
			for _, d := range ListDisplays() {
				if d.ID == ps.activeDisplayID {
					activeHz = d.RefreshRate
					break
				}
			}
		}
		effFPS := captureFPS(newFPS, activeHz)
		if ps.background {
			effFPS = min(effFPS, 5)
		}
		fpsEffectivelyChanged := newFPS != ps.targetFPS && (ps.applied.FPS <= 0 || effFPS != ps.applied.FPS)
		if !fpsEffectivelyChanged {
			ps.targetFPS = newFPS
		}
		onlyBitrateChanged := !fpsEffectivelyChanged &&
			newCodec == ps.targetCodec &&
			newRemoteCursor == ps.remoteCursor &&
			newChroma444 == ps.chroma444 &&
			(newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality)
		if onlyBitrateChanged && ps.bitrateCh != nil && ps.applied.FPS > 0 && supportsHotBitrate(ps.applied.Pipeline) {
			ps.targetQuality = quality
			ps.targetBitrateKbps = newBitrate
			ps.applied.Quality = quality
			ps.applied.Bitrate = newBitrate
			sendLatestBitrate(ps.bitrateCh, newBitrate)
			applied := ps.applied
			ps.capLock.Unlock()
			a.sendCaptureState(ps, applied)
			return
		}
		if fpsEffectivelyChanged || newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality || newCodec != ps.targetCodec || newRemoteCursor != ps.remoteCursor || newChroma444 != ps.chroma444 {
			ps.targetQuality = quality
			ps.targetFPS = newFPS
			ps.targetBitrateKbps = newBitrate
			ps.targetCodec = newCodec
			ps.remoteCursor = newRemoteCursor
			ps.chroma444 = newChroma444
			displayID := ps.activeDisplayID
			ps.capLock.Unlock()
			a.switchDisplay(ps, displayID)
		} else {
			a.sendCaptureState(ps, ps.applied)
			ps.capLock.Unlock()
		}
	case "display.select":
		for _, d := range ListDisplays() {
			if d.ID == pkt.DisplayID || pkt.DisplayID == 0 && d.IsMain {
				a.switchDisplay(ps, d.ID)
				return
			}
		}
		a.sendDisplayList(ps)
	case "display.match_resolution":
		ps.capLock.Lock()
		id := ps.activeDisplayID
		ps.capLock.Unlock()
		go func(displayID uint32, w, h int) {
			aw, ah, err := MatchDisplayResolution(displayID, w, h)
			payload, _ := json.Marshal(map[string]any{
				"type":   "display.resolution.ack",
				"ok":     err == nil,
				"width":  aw,
				"height": ah,
				"error":  errString(err),
			})
			a.sendCtrlJSON(ps, payload)
			if err == nil {
				time.Sleep(350 * time.Millisecond)
				a.switchDisplay(ps, displayID)
			}
		}(id, pkt.Width, pkt.Height)
	case "display.restore_resolution":
		ps.capLock.Lock()
		id := ps.activeDisplayID
		ps.capLock.Unlock()
		go func(displayID uint32) {
			restored, err := RestoreDisplayResolutions()
			payload, _ := json.Marshal(map[string]any{
				"type":     "display.resolution.ack",
				"ok":       err == nil,
				"restored": restored,
				"error":    errString(err),
			})
			a.sendCtrlJSON(ps, payload)
			if err == nil && restored {
				time.Sleep(350 * time.Millisecond)
				a.switchDisplay(ps, displayID)
			}
		}(id)
	case "capture.restart", "stream.visibility":
		ps.capLock.Lock()
		id := ps.activeDisplayID
		if pkt.Type == "capture.restart" {
			if time.Since(ps.lastRestart) < 10*time.Second {
				ps.capLock.Unlock()
				return
			}
			ps.lastRestart = time.Now()
		} else {
			if pkt.Hidden == nil || ps.background == *pkt.Hidden {
				ps.capLock.Unlock()
				return
			}
			ps.background = *pkt.Hidden
		}
		ps.capLock.Unlock()
		a.switchDisplay(ps, id)
	case "keyframe.req":
		ps.requestKeyframe()
	case "key":
		if pkt.VK > 0 {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
			InjectKey(pkt.VK, pkt.Down)
		}
	case "clipboard.text":
		if pkt.Text != "" {
			hash := pkt.Hash
			if hash == "" {
				hash = sha256Hex(pkt.Text)
			}
			ps.clipMu.Lock()
			ps.lastClipHash = hash
			ps.clipMu.Unlock()
			WriteClipboardText(pkt.Text)
		}
	case "clipboard.image.start":
		ps.clipImgAsm.start(pkt.ID, pkt.Hash, int(pkt.Size), pkt.Chunks)
	case "clipboard.image.chunk":
		if pngBytes, hash, done := ps.clipImgAsm.addChunk(pkt.ID, pkt.Index, pkt.Data); done {
			ps.clipMu.Lock()
			same := hash == ps.lastClipImgHash
			if !same {
				ps.lastClipImgHash = hash
			}
			ps.clipMu.Unlock()
			if !same {
				WriteClipboardImagePNG(pngBytes)
			}
		}
	case "file.probe":
		off := ps.fileRecv.probe(pkt.Name, pkt.Dir, pkt.Size, pkt.SHA256)
		resp, _ := json.Marshal(map[string]any{
			"type":   "file.probe.res",
			"id":     pkt.ID,
			"offset": off,
		})
		a.sendCtrlJSON(ps, resp)
	case "file.start":
		if err := ps.fileRecv.start(pkt.ID, pkt.Name, pkt.Dir, pkt.Size, pkt.Chunks, pkt.Offset, pkt.SHA256); err != nil {
			a.sendFileAck(ps, pkt.ID, false, "", err.Error())
		}
	case "file.cancel":
		ps.fileRecv.cancel(pkt.ID)
	case "fs.list":
		go a.handleFSList(ps, pkt.Path)
	case "fs.get":
		go a.handleFSGet(ps, pkt.ID, pkt.Path, pkt.Bin, pkt.Offset)
	case "mic.pcm":
		if pkt.Data != "" {
			if pcm, err := base64.StdEncoding.DecodeString(pkt.Data); err == nil && len(pcm) >= 2 {
				rate := pkt.Rate
				if rate <= 0 {
					rate = 16000
				}
				FeedHostMicPCM(pcm, rate)
			}
		}
	case "mic.stop":
		StopHostMic()
	case "fs.get.cancel":
		ps.cancelFSGet(pkt.ID)
	case "fs.mkdir":
		go a.handleFSMkdir(ps, pkt.Dir, pkt.Name)
	case "fs.delete":
		go a.handleFSDelete(ps, pkt.Path)
	case "fs.rename":
		newName := pkt.NewName
		if newName == "" {
			newName = pkt.Name
		}
		go a.handleFSRename(ps, pkt.Path, newName)
	case "system.power":
		go a.handlePowerAction(ps, pkt.Action)
	case "privacy.toggle":
		if pkt.Enabled != nil {
			SetPrivacyBlackout(*pkt.Enabled)
			if *pkt.Enabled {
				a.peersMu.Lock()
				a.mute.begin(muteOutput)
				a.peersMu.Unlock()
			} else {
				a.restoreOutput()
			}
		}
	case "file.chunk":
		if done, savedPath, err := ps.fileRecv.addChunk(pkt.ID, pkt.Index, pkt.Data); done {
			if err != nil {
				a.sendFileAck(ps, pkt.ID, false, "", err.Error())
			} else {
				a.sendFileAck(ps, pkt.ID, true, savedPath, "")
			}
		}
	case "mb":
		if pkt.HasXY {
			ps.mouseAbsolute(pkt.X, pkt.Y)
		}
		InjectMouseButton(pkt.Btn, pkt.Dn)
	case "input.reset":
		ResetInputState()
	case "shortcut":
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
		switch pkt.Combo {
		case "Ctrl+Alt+Del":
			if hostagentSendCAD := SendCtrlAltDel(); hostagentSendCAD {
				return
			}
			// Fall back to Ctrl + Shift + Esc (Task Manager) on user-mode Windows hosts.
			InjectKey(0x11, true)
			InjectKey(0x10, true)
			InjectKey(0x1B, true)
			InjectKey(0x1B, false)
			InjectKey(0x10, false)
			InjectKey(0x11, false)
		case "Ctrl+Shift+Esc":
			InjectKey(0x11, true)
			InjectKey(0x10, true)
			InjectKey(0x1B, true)
			InjectKey(0x1B, false)
			InjectKey(0x10, false)
			InjectKey(0x11, false)
		case "Win":
			tap(0x5B)
		case "Win+D":
			combo2(0x5B, 0x44)
		case "Alt+Tab":
			combo2(0x12, 0x09)
		case "PrintScreen":
			tap(0x2C)
		}
	}
}
