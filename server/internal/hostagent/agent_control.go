package hostagent

import (
	"encoding/json"
	"log"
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
	case codecH264, codecHEVC, codecAV1:
		return c
	default:
		return ""
	}
}

// Both the upstream WS writer and the downstream relay can drop a video
// chain. Ordinary decoder refreshes and retries must leave the target alone.
func (a *Agent) recoverRelayVideo(ps *peerSession, congested bool) {
	if congested && ps.relayCtrlCh != nil && ps.abr != nil {
		if next, ok := ps.abr.OnCongestionDrop(time.Now()); ok {
			a.pushHotBitrate(ps, next)
		}
	}
	ps.requestKeyframe()
}

func (a *Agent) handleControlPacket(ps *peerSession, raw []byte) {
	if ps.rootCtx != nil && ps.rootCtx.Err() != nil {
		return
	}
	// Native WebRTC viewers use ctrl-reliable when input-rt isn't writable.
	// Apply the same session and ordering checks as on the real-time channel.
	if len(raw) > 0 && raw[0] == micTag {
		hostMic.push(ps, raw)
		return
	}
	if stream.IsBinaryInput(raw) {
		ps.handleInputPacket(raw)
		return
	}
	if len(raw) > 0 && raw[0] == stream.FileChunkUpload {
		if ps.standby.Load() || ps.probing.Load() || !a.permits(ps, "file.chunk") {
			return
		}
		if id, idx, data, ok := stream.DecodeFileChunk(raw); ok {
			if done, savedPath, err := ps.fileRecv.addChunk(id, idx, data); done {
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
		RelayCongested bool    `json:"relay_congested"`
		Mic            uint32  `json:"mic"`
		RefreshRate    int     `json:"refresh_rate"`
		AddDisplay     bool    `json:"add_display"`
		Width          int     `json:"width"`
		Height         int     `json:"height"`
		Hidden         *bool   `json:"hidden"`
		GamepadSeq     uint32  `json:"gamepad_seq"`
		Standby        *bool   `json:"standby"`
		Type           string  `json:"type"`
		VK             uint16  `json:"vk"`
		Down           bool    `json:"down"`
		Text           string  `json:"text"`
		Hash           string  `json:"hash"`
		PasteID        string  `json:"paste_id"`
		ID             string  `json:"id"`
		Name           string  `json:"name"`
		NewName        string  `json:"new_name"`
		Dir            string  `json:"dir"`
		Path           string  `json:"path"`
		Action         string  `json:"action"`
		Enabled        *bool   `json:"enabled"`
		Size           int64   `json:"size"`
		Chunks         int     `json:"chunks"`
		Index          int     `json:"index"`
		Offset         int64   `json:"offset"`
		SHA256         string  `json:"sha256"`
		Rate           int     `json:"rate"`
		Cols           int     `json:"cols"`
		Rows           int     `json:"rows"`
		Data           string  `json:"data"`
		TS             float64 `json:"ts"`
		Combo          string  `json:"combo"`
		DisplayID      uint32  `json:"display_id"`
		AudioEnabled   *bool   `json:"audio_enabled"`
		ClipboardMode  *string `json:"clipboard_mode"`
		videoPreferences
		RTTMs        int64   `json:"rtt_ms"`
		LossPct      float64 `json:"loss_pct"`
		DroppedDelta int64   `json:"dropped_delta"`
		Btn          int     `json:"btn"`
		Dn           bool    `json:"dn"`
		HasXY        bool    `json:"has_xy"`
		PointerSeq   uint32  `json:"pointer_seq"`
		X            float64 `json:"x"`
		Y            float64 `json:"y"`
	}
	if err := json.Unmarshal(raw, &pkt); err != nil {
		return
	}
	if pkt.Type == "stream.standby" && ps.relayWS != nil && !ps.headless && pkt.Standby != nil {
		old := ps.standby.Swap(*pkt.Standby)
		if old != *pkt.Standby {
			log.Printf("[transport] host session=%s WS standby=%t", ps.recoveryID, *pkt.Standby)
		}
		if !old && *pkt.Standby {
			hostMic.stop(ps, 0)
			a.inputs.release(ps)
			ps.resetGamepads()
			ps.setClipboardMode("off")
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
			go a.sendCurrentPrivacy(ps)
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
			route := "webrtc"
			if ps.quicConn != nil {
				route = "quic"
			}
			log.Printf("[transport] host session=%s candidate promoted via %s", ps.recoveryID, route)
			// A probing controller can discard control snapshots before
			// switching to this channel. Report the current state again.
			go a.sendCurrentPrivacy(ps)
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
		ps.resetGamepadsThrough(pkt.GamepadSeq)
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
	case "clipboard.prefs", "audio.prefs", "stream.prefs":
		if pkt.ClipboardMode != nil && pkt.Type != "audio.prefs" {
			ps.setClipboardMode(*pkt.ClipboardMode)
		}
		if pkt.Type == "clipboard.prefs" {
			return
		}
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
		if a.applyVideoPreferences(ps, pkt.videoPreferences) {
			a.startCapture(ps, false)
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
			if portal := ps.portal.Load(); portal != nil && portal.setFPS != nil {
				fps := ps.targetFPS
				if fps <= 0 {
					fps = a.cfg.FPS
				}
				if ps.background {
					fps = backgroundFPS
				}
				if portal.setFPS(fps) {
					ps.capLock.Unlock()
					return
				}
			}
		}
		ps.capLock.Unlock()
		a.startCapture(ps, false)
	case "keyframe.req":
		a.recoverRelayVideo(ps, pkt.RelayCongested)
	case "key":
		if pkt.VK > 0 && pkt.VK <= 0xff {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
			a.inputs.set(ps, heldControl{vk: pkt.VK}, pkt.Down)
		}
	case "input.type":
		if text := sanitizeTypeText(pkt.Text); text != "" {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
			go ps.injectText(text, ps.portal.Load())
		}
	case "clipboard.text":
		ps.applyClipboardText(pkt.PasteID, pkt.Text, WriteClipboardText)
	case "clipboard.image.start":
		ps.clipImgAsm.Start(pkt.ID, pkt.Hash, int(pkt.Size), pkt.Chunks)
	case "clipboard.image.chunk":
		pngBytes, hash, done := ps.clipImgAsm.Add(pkt.ID, pkt.Index, pkt.Data)
		if done || pkt.PasteID != "" {
			ps.applyClipboardImage(pkt.PasteID, pngBytes, hash, WriteClipboardImagePNG)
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
			a.handleFSGet(ctx, ps, pkt.ID, pkt.Path, pkt.Offset)
		}()
	case "mic.start":
		ps.startMic(pkt.Mic)
	case "mic.stop":
		if pkt.Mic != 0 {
			hostMic.stop(ps, pkt.Mic)
		}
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
		go a.handleFSRename(ps, pkt.Path, pkt.NewName)
	case "system.power":
		go a.handlePowerAction(ps, pkt.Action)
	case "privacy.toggle":
		if pkt.Enabled != nil && pkt.ID != "" && len(pkt.ID) <= 64 && !ps.headless && ps.privacyChanging.CompareAndSwap(false, true) {
			// Platform display and audio operations can take seconds. Keep the
			// control reader available for input and allow one request per peer.
			go func(enabled bool, id string) {
				defer ps.privacyChanging.Store(false)
				a.setPeerPrivacy(ps, enabled, id)
			}(*pkt.Enabled, pkt.ID)
		}
	case "mb":
		if pkt.Btn < 0 || pkt.Btn >= 32 {
			return
		}
		ps.pointerMu.Lock()
		defer ps.pointerMu.Unlock()
		if ps.rootCtx == nil || ps.rootCtx.Err() != nil || ps.standby.Load() || ps.probing.Load() || ps.portal.Load() == blockedPortalInput {
			return
		}
		apply := func() { a.inputs.set(ps, heldControl{button: pkt.Btn}, pkt.Dn) }
		if pkt.HasXY {
			ps.pointer.button(pkt.PointerSeq, pkt.X, pkt.Y, ps.mouseAbsolute, apply)
		} else {
			apply()
		}
	case "pty.open":
		a.handlePTYOpen(ps, pkt.ID, pkt.Cols, pkt.Rows)
	case "pty.input":
		a.handlePTYInput(ps, pkt.ID, pkt.Data)
	case "pty.resize":
		a.handlePTYResize(ps, pkt.ID, pkt.Cols, pkt.Rows)
	case "pty.close":
		a.handlePTYClose(ps, pkt.ID)
	case "input.reset":
		a.inputs.release(ps)
	case "shortcut":
		if w, h, ok := extensionShortcut(pkt.Combo); ok {
			a.requestExtension(ps, w, h)
			return
		}
		if pkt.Combo == "Ctrl+Alt+Del" {
			if !SendCtrlAltDel() {
				notice, _ := messages.Marshal(map[string]any{"type": "shortcut.notice", "message": "secure_attention_unavailable"})
				a.sendCtrlJSON(ps, notice)
			}
			return
		}
		ps.handleShortcutCombo(pkt.Combo)
	}
}

// Only capture settings may be applied from relay signaling. Keep input,
// clipboard and tool commands on their own authorized channels.
type videoPreferences struct {
	ABREnabled     *bool  `json:"abr_enabled"`
	RemoteCursor   *bool  `json:"remote_cursor"`
	CursorOverlay  *bool  `json:"cursor_overlay"`
	HDR10          *bool  `json:"hdr10"`
	Chroma444      *bool  `json:"chroma_444"`
	WSHEVC         *bool  `json:"ws_hevc"`
	Quality        string `json:"quality"`
	Codec          string `json:"codec"`
	AutoAV1        bool   `json:"auto_av1"`
	FPSCap         int    `json:"fps_cap"`
	VideoLimitKbps int    `json:"video_limit_kbps"`
	BitrateKbps    int    `json:"bitrate_kbps"`
}

// ws_hevc also advertises HEVC support for AV1 fallback over QUIC.
// Missing means the route default, explicit false always vetoes HEVC.
func allowHEVC(hint *bool, quic, hdr bool) bool {
	if hint != nil {
		return *hint
	}
	return quic || hdr
}

func (ps *peerSession) seedQUICMedia(pkt videoPreferences) {
	ps.targetCodec = normalizeTargetCodec(pkt.Codec)
	ps.autoAV1 = ps.targetCodec == codecAV1 && pkt.AutoAV1
	ps.chroma444 = pkt.Chroma444 != nil && *pkt.Chroma444 && ps.targetCodec == codecH264
	ps.hevcHint = pkt.WSHEVC
	ps.hdr10 = pkt.HDR10 != nil && *pkt.HDR10 && allowHEVC(ps.hevcHint, true, true) &&
		supportsHDR10(true, ps.targetCodec, ps.chroma444)
}

func (a *Agent) seedRelayMedia(ps *peerSession, payload json.RawMessage) {
	if ps.headless || len(payload) == 0 {
		return
	}
	var request struct {
		Type         string `json:"type"`
		AudioEnabled *bool  `json:"audio_enabled"`
		Hidden       *bool  `json:"hidden"`
		videoPreferences
	}
	if json.Unmarshal(payload, &request) == nil && request.Type == "stream.prefs" {
		if request.AudioEnabled != nil {
			ps.audioMuted.Store(!*request.AudioEnabled)
		}
		if request.Hidden != nil {
			ps.capLock.Lock()
			ps.background = *request.Hidden
			ps.capLock.Unlock()
		}
		a.applyVideoPreferences(ps, request.videoPreferences)
	}
}

// Return true if an existing capture must restart. Initial and live settings
// use the same codec, frame-rate and bitrate validation.
func (a *Agent) applyVideoPreferences(ps *peerSession, pkt videoPreferences) bool {
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	newFPS := ps.targetFPS
	if pkt.FPSCap > 0 {
		newFPS = pkt.FPSCap
		newFPS = min(144, max(15, newFPS))
	}
	preset := pkt.Quality
	firstDirectPrefs := ps.handoverFrom != nil && ps.requestedKbps == 0 && pkt.BitrateKbps > 0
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
		direct, relay := stream.PresetBitrate(preset), stream.RelayBitrateCap(preset)
		if pkt.VideoLimitKbps > 0 {
			limit := min(50000, max(abrFloorKbps, pkt.VideoLimitKbps))
			newBitrate = min(newBitrate, limit)
			direct, relay = min(direct, limit), min(relay, limit)
		}
		if direct == newBitrate || relay == newBitrate {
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
	newRemoteCursor, newOverlay := ps.cursorPreferences(pkt.RemoteCursor, pkt.CursorOverlay)
	cursorChanged := ps.updateCursorMode(newRemoteCursor, newOverlay)
	// The RTP payload type is fixed for the lifetime of this track. Only
	// renegotiation may change it, even after a route switch.
	newAutoAV1 := ps.autoAV1
	if rtc, ok := ps.videoTrack.(*rtcWriter); ok {
		newCodec = rtc.codec
	} else if pkt.Codec != "" {
		newAutoAV1 = newCodec == codecAV1 && pkt.AutoAV1
	}
	codecChanged := newCodec != curCodec || newAutoAV1 != ps.autoAV1
	newChroma444 := ps.chroma444
	if pkt.Chroma444 != nil {
		newChroma444 = *pkt.Chroma444
	}
	hdr10 := ps.hdr10
	if pkt.HDR10 != nil {
		hdr10 = *pkt.HDR10
	}
	quic := ps.quicConn != nil
	variableCodec := ps.relayWS != nil || quic
	previousHEVC := allowHEVC(ps.hevcHint, quic, ps.hdr10)
	if pkt.WSHEVC != nil {
		ps.hevcHint = pkt.WSHEVC
	}
	hdr10 = hdr10 && !newRemoteCursor && supportsHDR10(variableCodec, newCodec, newChroma444)
	hevc := allowHEVC(ps.hevcHint, quic, hdr10)
	hdr10 = hdr10 && hevc
	hevcChanged := variableCodec && newCodec != codecH264 && hevc != previousHEVC
	// A viewer acknowledging our AV1 fallback can keep the live encoder.
	// Further changes to HDR, chroma, cursor and frame rate still apply.
	if curCodec == codecAV1 && ps.applied.AV1Fallback && ps.applied.FPS > 0 &&
		(newCodec == "" || newCodec == ps.applied.encodedCodec) &&
		(ps.applied.encodedCodec != codecHEVC || hevc) {
		ps.targetCodec, ps.autoAV1 = newCodec, false
		ps.applied.AV1Fallback = false
		codecChanged, hevcChanged = false, false
	}
	restoreBitrate := false
	if ps.abr != nil {
		if newBitrate > 0 {
			startKbps := 0
			if firstDirectPrefs && !ps.usingTURN && pkt.ABREnabled != nil && *pkt.ABREnabled &&
				ps.bitrateCh != nil && ps.applied.FPS > 0 && supportsAdaptiveBitrate(ps.applied.Pipeline) &&
				newBitrate > ps.targetBitrateKbps {
				startKbps = min(ps.targetBitrateKbps, ps.applied.Bitrate)
			}
			ps.abr.setCeiling(newBitrate, startKbps)
		}
		if pkt.ABREnabled != nil {
			_, restoreBitrate = ps.abr.SetEnabled(*pkt.ABREnabled)
		}
	}
	// Cursor-only changes must not wait on display enumeration. Linux
	// can require an external xrandr round trip to read the refresh rate.
	fpsEffectivelyChanged := newFPS != ps.targetFPS
	if fpsEffectivelyChanged && ps.applied.FPS > 0 {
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
			effFPS = min(effFPS, backgroundFPS)
		}
		fpsEffectivelyChanged = effFPS != ps.applied.FPS
	}
	if !fpsEffectivelyChanged {
		ps.targetFPS = newFPS
	}
	onlyBitrateChanged := !fpsEffectivelyChanged &&
		!codecChanged &&
		!cursorChanged &&
		newChroma444 == ps.chroma444 && hdr10 == ps.hdr10 &&
		!hevcChanged &&
		(restoreBitrate || newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality)
	if onlyBitrateChanged && ps.bitrateCh != nil && ps.applied.FPS > 0 && supportsAdaptiveBitrate(ps.applied.Pipeline) {
		ps.targetQuality = quality
		ps.targetBitrateKbps = newBitrate
		ps.applied.Quality = quality
		ps.applied.Bitrate = newBitrate
		if ps.abr != nil && (restoreBitrate || newBitrate >= abrFloorKbps) {
			ps.applied.Bitrate = ps.abr.Current()
		}
		sendLatestBitrate(ps.bitrateCh, ps.applied.Bitrate)
		a.sendCaptureState(ps, ps.applied)
		return false
	}
	if fpsEffectivelyChanged || newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality || codecChanged || cursorChanged || newChroma444 != ps.chroma444 || hdr10 != ps.hdr10 || hevcChanged {
		ps.targetQuality = quality
		ps.targetFPS = newFPS
		ps.targetBitrateKbps = newBitrate
		ps.targetCodec = newCodec
		ps.autoAV1 = newAutoAV1
		ps.remoteCursor = newRemoteCursor
		ps.cursorOverlay = newOverlay
		ps.chroma444 = newChroma444
		ps.hdr10 = hdr10
		return true
	}
	a.sendCaptureState(ps, ps.applied)
	return false
}
