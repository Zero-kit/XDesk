package hostagent

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"time"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/stream"
)

func normalizeTargetCodec(c string) string {
	switch c {
	case "", "auto":
		return ""
	case "h265":
		return codecHEVC
	default:
		return c
	}
}

func (a *Agent) handleControlPacket(ps *peerSession, raw []byte) {
	if ps.rootCtx != nil && ps.rootCtx.Err() != nil {
		return
	}
	// Binary upload chunk frame: [0x01][idLen:1][id:idLen][index:4 BE][rawBytes...]
	if len(raw) > 6 && raw[0] == 0x01 {
		if ps.standby.Load() || ps.probing.Load() || !a.permits(ps, "file.chunk") {
			return
		}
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
		RefreshRate  int     `json:"refresh_rate"`
		AddDisplay   bool    `json:"add_display"`
		Width        int     `json:"width"`
		Height       int     `json:"height"`
		Hidden       *bool   `json:"hidden"`
		Standby      *bool   `json:"standby"`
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
		Size         int64   `json:"size"`
		Chunks       int     `json:"chunks"`
		Index        int     `json:"index"`
		Offset       int64   `json:"offset"`
		SHA256       string  `json:"sha256"`
		Rate         int     `json:"rate"`
		Cols         int     `json:"cols"`
		Rows         int     `json:"rows"`
		Data         string  `json:"data"`
		TS           float64 `json:"ts"`
		Combo        string  `json:"combo"`
		DisplayID    uint32  `json:"display_id"`
		AudioEnabled *bool   `json:"audio_enabled"`
		ABREnabled   *bool   `json:"abr_enabled"`
		RemoteCursor *bool   `json:"remote_cursor"`
		Chroma444    *bool   `json:"chroma_444"`
		WSHEVC       *bool   `json:"ws_hevc"`
		Quality      string  `json:"quality"`
		Codec        string  `json:"codec"`
		FPSCap       int     `json:"fps_cap"`
		BitrateKbps  int     `json:"bitrate_kbps"`
		RTTMs        int64   `json:"rtt_ms"`
		LossPct      float64 `json:"loss_pct"`
		DroppedDelta int64   `json:"dropped_delta"`
		Btn          int     `json:"btn"`
		Dn           bool    `json:"dn"`
		HasXY        bool    `json:"has_xy"`
		X            float64 `json:"x"`
		Y            float64 `json:"y"`
	}
	if err := json.Unmarshal(raw, &pkt); err != nil {
		return
	}
	if pkt.Type == "stream.standby" && ps.relayWS != nil && !ps.headless && pkt.Standby != nil {
		old := ps.standby.Swap(*pkt.Standby)
		if !old && *pkt.Standby {
			ps.stopFileClipboard()
			a.stopCapture(ps)
			select {
			case ps.audioChange <- struct{}{}:
			default:
			}
		}
		if old && !*pkt.Standby {
			if a.moveHandoverDisplays(ps, false) {
				a.sendDisplayList(ps)
			}
			select {
			case ps.audioChange <- struct{}{}:
			default:
			}
			a.startCapture(ps, true)
			ps.requestKeyframe()
		}
		return
	}
	if ps.standby.Load() && pkt.Type != "relay.ping" {
		return
	}
	if ps.probing.Load() {
		switch pkt.Type {
		case "stream.promote":
			displayChanged := a.moveHandoverDisplays(ps, true)
			ps.probing.Store(false)
			if displayChanged {
				a.sendDisplayList(ps)
			}
			return
		case "audio.prefs", "relay.ping", "keyframe.req":
		default:
			return
		}
	}
	if a.handleFileClipboard(ps, pkt.Type, raw) {
		return
	}
	if !a.permits(ps, pkt.Type) {
		if !ps.headless && a.cfg.DisableFiles {
			switch pkt.Type {
			case "fs.list", "fs.mkdir", "fs.delete", "fs.rename", "fs.get", "file.start", "file.probe":
				reply := pkt.Type + ".res"
				if pkt.Type == "fs.get" {
					reply = "fs.file.ack"
				}
				if pkt.Type == "file.start" {
					reply = "file.ack"
				}
				b, _ := messages.Marshal(map[string]any{"type": reply, "ok": false, "id": pkt.ID, "error": a.toolDenied("files")})
				a.sendCtrlJSON(ps, b)
			}
		}
		return
	}
	switch pkt.Type {
	case "gamepad.reset":
		ps.resetGamepads()
	case "tool.active":
		a.auditTool(ps, ps.toolMode+".active")
	case "relay.ping":
		pong, _ := json.Marshal(map[string]any{
			"type": "relay.pong",
			"ts":   pkt.TS,
		})
		a.sendCtrlJSON(ps, pong)
	case "abr.telemetry":
		if ps.abr != nil {
			if next, ok := ps.abr.ObserveTelemetry(pkt.RTTMs, pkt.LossPct, pkt.DroppedDelta, time.Now()); ok {
				a.pushHotBitrate(ps, next)
			}
		}
	case "audio.prefs", "stream.prefs":
		if pkt.AudioEnabled != nil {
			wantMuted := !*pkt.AudioEnabled
			changed := ps.audioMuted.Swap(wantMuted) != wantMuted
			// Always notify both audio pipelines when state changes (or on explicit audio.prefs unmute)
			// so toggling audio off -> on reliably restarts capture without channel-stealing races.
			if changed || (pkt.Type == "audio.prefs" && !wantMuted) {
				select {
				case ps.audioChange <- struct{}{}:
				default:
				}
				select {
				case ps.captureAudioChange <- struct{}{}:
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
		preset := pkt.Quality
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
			if stream.PresetBitrate(preset) == newBitrate || stream.RelayBitrateCap(preset) == newBitrate {
				quality = preset
			}
			ps.requestedKbps = newBitrate
			newBitrate = ps.routeBitrate(quality)
		}
		curCodec := normalizeTargetCodec(ps.targetCodec)
		newCodec := curCodec
		if pkt.Codec == codecAV1 || pkt.Codec == codecHEVC || pkt.Codec == "h265" || pkt.Codec == codecH264 || pkt.Codec == "auto" {
			newCodec = normalizeTargetCodec(pkt.Codec)
		}
		newRemoteCursor := ps.remoteCursor
		if pkt.RemoteCursor != nil {
			newRemoteCursor = *pkt.RemoteCursor
		}
		newChroma444 := ps.chroma444
		if pkt.Chroma444 != nil {
			newChroma444 = *pkt.Chroma444
		}
		newWSHEVC := ps.wsHEVC
		if pkt.WSHEVC != nil {
			newWSHEVC = *pkt.WSHEVC
		}
		wsHEVCChanged := ps.relayWS != nil && newWSHEVC != ps.wsHEVC
		restoreBitrate := false
		if ps.abr != nil {
			if newBitrate > 0 {
				ps.abr.SetCeiling(newBitrate)
			}
			if pkt.ABREnabled != nil {
				_, restoreBitrate = ps.abr.SetEnabled(*pkt.ABREnabled)
			}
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
			newCodec == curCodec &&
			newRemoteCursor == ps.remoteCursor &&
			newChroma444 == ps.chroma444 &&
			!wsHEVCChanged &&
			(restoreBitrate || newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality)
		if onlyBitrateChanged && ps.bitrateCh != nil && ps.applied.FPS > 0 && supportsHotBitrate(ps.applied.Pipeline) {
			ps.targetQuality = quality
			ps.targetBitrateKbps = newBitrate
			ps.applied.Quality = quality
			ps.applied.Bitrate = newBitrate
			if ps.abr != nil && newBitrate >= abrFloorKbps {
				ps.applied.Bitrate = ps.abr.Current()
			}
			sendLatestBitrate(ps.bitrateCh, ps.applied.Bitrate)
			applied := ps.applied
			ps.capLock.Unlock()
			a.sendCaptureState(ps, applied)
			return
		}
		if fpsEffectivelyChanged || newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality || newCodec != curCodec || newRemoteCursor != ps.remoteCursor || newChroma444 != ps.chroma444 || wsHEVCChanged {
			ps.targetQuality = quality
			ps.targetFPS = newFPS
			ps.targetBitrateKbps = newBitrate
			ps.targetCodec = newCodec
			ps.remoteCursor = newRemoteCursor
			ps.chroma444 = newChroma444
			ps.wsHEVC = newWSHEVC
			ps.capLock.Unlock()
			a.startCapture(ps, false)
		} else {
			a.sendCaptureState(ps, ps.applied)
			ps.capLock.Unlock()
		}
	case "workspace.list":
		a.sendWorkspace(ps)
	case "app.start":
		a.launchApp(ps, pkt.ID)
	case "display.extend":
		a.requestExtensionMode(ps, pkt.Width, pkt.Height, pkt.RefreshRate, pkt.AddDisplay, pkt.ID)
	case "display.mode", "display.remove":
		a.runDisplayOperation(ps, pkt.ID, func() {
			if pkt.Type == "display.remove" {
				a.removeExtension(ps, pkt.DisplayID)
			} else {
				a.configureExtension(ps, pkt.DisplayID, pkt.Width, pkt.Height, pkt.RefreshRate)
			}
		})
	case "display.select":
		a.selectDisplay(ps, pkt.DisplayID)
	case "display.list":
		a.sendDisplayList(ps)
	case "capture.restart", "stream.visibility":
		ps.capLock.Lock()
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
		a.startCapture(ps, false)
	case "keyframe.req":
		ps.requestKeyframe()
	case "key":
		if pkt.VK > 0 {
			nowMs := time.Now().UnixMilli()
			ps.lastKeyMs.Store(nowMs)
			if pkt.Down && (pkt.VK == 0x1B || pkt.VK == 0x09 || pkt.VK == 0x12 || pkt.VK == 0x4D || pkt.VK == 0x49) {
				ps.lastMenuKeyMs.Store(nowMs)
			}
			InjectKey(pkt.VK, pkt.Down)
		}
	case "input.type":
		if text := sanitizeTypeText(pkt.Text); text != "" {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
			go InjectText(text)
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
		ctx, cleanup := ps.registerFSGet(pkt.ID, pkt.Rate)
		go func() {
			defer cleanup()
			a.handleFSGet(ctx, ps, pkt.ID, pkt.Path, pkt.Bin && !ps.headless, pkt.Offset)
		}()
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
	case "fs.get.rate":
		ps.fsCancelMu.Lock()
		if _, ok := ps.fsRates[pkt.ID]; ok {
			ps.fsRates[pkt.ID] = pkt.Rate
		}
		ps.fsCancelMu.Unlock()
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
			a.setPeerPrivacy(ps, *pkt.Enabled)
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
	case "pty.open":
		a.handlePTYOpen(ps, pkt.ID, pkt.Cols, pkt.Rows)
	case "pty.input":
		a.handlePTYInput(ps, pkt.ID, pkt.Data)
	case "pty.resize":
		a.handlePTYResize(ps, pkt.ID, pkt.Cols, pkt.Rows)
	case "pty.close":
		a.handlePTYClose(ps, pkt.ID)
	case "input.reset":
		ResetInputState()
	case "shortcut":
		if w, h, ok := extensionShortcut(pkt.Combo); ok {
			a.requestExtension(ps, w, h)
			return
		}
		handleShortcutCombo(pkt.Combo)
	}
}
