package hostagent

import (
	"encoding/json"
	"log"
	"time"

	"xdesk/server/internal/hostagent/controlwire"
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
		if !ps.assistance() {
			hostMic.push(ps, raw)
		}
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
	msg, err := controlwire.Parse(raw)
	if err != nil {
		return
	}
	// Standby and the file clipboard are dispatched before the normal
	// desktop/tool split, so enforce the narrower invitation first.
	if ps.assistance() && !assistanceControl(msg.Type) {
		return
	}
	if msg.Type == "stream.standby" && ps.relayWS != nil && !ps.headless && msg.Standby != nil {
		old := ps.standby.Swap(*msg.Standby)
		if old != *msg.Standby {
			log.Printf("[transport] host session=%s WS standby=%t", ps.recoveryID, *msg.Standby)
		}
		if !old && *msg.Standby {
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
		if old && !*msg.Standby {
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
	if ps.standby.Load() && msg.Type != "relay.ping" {
		return
	}
	if ps.probing.Load() {
		switch msg.Type {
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
	if a.handleFileClipboard(ps, msg.Type, raw) {
		return
	}
	if !a.permits(ps, msg.Type) {
		if !ps.headless && a.cfg.DisableFiles {
			switch msg.Type {
			case "fs.list", "fs.mkdir", "fs.delete", "fs.rename", "fs.get", "file.start", "file.probe":
				reply := msg.Type + ".res"
				if msg.Type == "fs.get" {
					reply = "fs.file.ack"
				}
				if msg.Type == "file.start" {
					reply = "file.ack"
				}
				b, _ := messages.Marshal(map[string]any{"type": reply, "ok": false, "id": msg.ID, "error": a.toolDenied("files")})
				a.sendCtrlJSON(ps, b)
			}
		}
		return
	}
	payload, err := msg.Payload()
	if err != nil {
		return
	}
	switch pkt := payload.(type) {
	case nil:
		switch msg.Type {
		case "tool.active":
			a.auditTool(ps, ps.toolMode+".active")
		case "workspace.list":
			a.sendWorkspace(ps)
		case "app.start":
			a.launchApp(ps, msg.ID)
		case "display.list":
			a.sendDisplayList(ps)
		case "input.reset":
			a.inputs.release(ps)
		}
	case *controlwire.Ping:
		pong, _ := json.Marshal(map[string]any{
			"type": "relay.pong",
			"ts":   pkt.TS,
		})
		a.sendCtrlJSON(ps, pong)
	case *controlwire.Telemetry:
		if ps.abr != nil {
			if next, ok := ps.abr.ObserveTelemetry(pkt.RTTMs, pkt.LossPct, pkt.DroppedDelta, time.Now()); ok {
				a.pushHotBitrate(ps, next)
			}
		}
	case *controlwire.Preferences:
		if pkt.ClipboardMode != nil && msg.Type != "audio.prefs" {
			ps.setClipboardMode(*pkt.ClipboardMode)
		}
		if msg.Type == "clipboard.prefs" {
			return
		}
		if pkt.AudioEnabled != nil {
			wantMuted := !*pkt.AudioEnabled
			changed := ps.audioMuted.Swap(wantMuted) != wantMuted
			// Always notify both audio pipelines when state changes (or on explicit audio.prefs unmute)
			// so toggling audio off -> on reliably restarts capture without channel-stealing races.
			if changed || (msg.Type == "audio.prefs" && !wantMuted) {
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
		if msg.Type == "audio.prefs" {
			return
		}
		if a.applyVideoPreferences(ps, pkt.VideoPreferences) {
			a.startCapture(ps, false)
		}
	case *controlwire.Display:
		a.handleDisplayControl(ps, msg.Type, msg.ID, pkt)
	case *controlwire.Capture:
		ps.capLock.Lock()
		if msg.Type == "capture.restart" {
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
	case *controlwire.Refresh:
		a.recoverRelayVideo(ps, pkt.RelayCongested)
	case *controlwire.Input:
		a.handleInputControl(ps, msg.Type, pkt)
	case *controlwire.Clipboard:
		a.handleClipboardControl(ps, msg.Type, msg.ID, pkt)
	case *controlwire.Files:
		a.handleFilesControl(ps, msg.Type, msg.ID, pkt)
	case *controlwire.Microphone:
		a.handleMicrophoneControl(ps, msg.Type, pkt)
	case *controlwire.Power:
		go a.handlePowerAction(ps, pkt.Action)
	case *controlwire.Privacy:
		if pkt.Enabled != nil && msg.ID != "" && len(msg.ID) <= 64 && !ps.headless && ps.privacyChanging.CompareAndSwap(false, true) {
			// Platform display and audio operations can take seconds. Keep the
			// control reader available for input and allow one request per peer.
			go func(enabled bool, id string) {
				defer ps.privacyChanging.Store(false)
				a.setPeerPrivacy(ps, enabled, id)
			}(*pkt.Enabled, msg.ID)
		}
	case *controlwire.Terminal:
		a.handleTerminalControl(ps, msg.Type, msg.ID, pkt)
	}
}

func (a *Agent) handleDisplayControl(ps *peerSession, kind, id string, pkt *controlwire.Display) {
	switch kind {
	case "display.extend":
		a.requestExtensionMode(ps, pkt.Width, pkt.Height, pkt.RefreshRate, pkt.AddDisplay, id)
	case "display.mode", "display.remove":
		a.runDisplayOperation(ps, id, func() {
			if kind == "display.remove" {
				a.removeExtension(ps, pkt.DisplayID)
			} else {
				a.configureExtension(ps, pkt.DisplayID, pkt.Width, pkt.Height, pkt.RefreshRate)
			}
		})
	case "display.select":
		a.selectDisplay(ps, pkt.DisplayID)
	}
}

func (a *Agent) handleInputControl(ps *peerSession, kind string, pkt *controlwire.Input) {
	switch kind {
	case "gamepad.reset":
		ps.resetGamepadsThrough(pkt.GamepadSeq)
	case "key":
		if pkt.VK > 0 && pkt.VK <= 0xff {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
			a.inputs.set(ps, heldControl{vk: pkt.VK}, pkt.Down)
		}
	case "input.type":
		if text := sanitizeTypeText(pkt.Text); text != "" {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
			portal := ps.portal.Load()
			if !a.typedText.submit(func() { ps.injectText(text, portal) }) {
				payload, _ := messages.Marshal(map[string]any{"type": "input.notice", "message": "input_type_busy"})
				ps.sendControl(ps.rootCtx, payload, false, false)
			}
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
		a.handleShortcutCombo(ps, pkt.Combo)
	}
}

func (a *Agent) handleClipboardControl(ps *peerSession, kind, id string, pkt *controlwire.Clipboard) {
	switch kind {
	case "clipboard.text":
		ps.applyClipboardText(pkt.PasteID, pkt.Text, WriteClipboardText)
	case "clipboard.image.start":
		ps.clipImgAsm.Start(id, pkt.Hash, int(pkt.Size), pkt.Chunks)
	case "clipboard.image.chunk":
		pngBytes, hash, done := ps.clipImgAsm.Add(id, pkt.Index, pkt.Data)
		if done || pkt.PasteID != "" {
			ps.applyClipboardImage(pkt.PasteID, pngBytes, hash, WriteClipboardImagePNG)
		}
	}
}

func (a *Agent) handleFilesControl(ps *peerSession, kind, id string, pkt *controlwire.Files) {
	switch kind {
	case "file.probe":
		off := ps.fileRecv.probe(pkt.Name, pkt.Dir, pkt.Size, pkt.SHA256)
		resp, _ := json.Marshal(map[string]any{
			"type":   "file.probe.res",
			"id":     id,
			"offset": off,
		})
		a.sendCtrlJSON(ps, resp)
	case "file.start":
		if err := ps.fileRecv.start(id, pkt.Name, pkt.Dir, pkt.Size, pkt.Chunks, pkt.Offset, pkt.SHA256); err != nil {
			a.sendFileAck(ps, id, false, "", err.Error())
		}
	case "file.cancel":
		ps.fileRecv.cancel(id)
	case "fs.list":
		go a.handleFSList(ps, pkt.Path)
	case "fs.get":
		ctx, cleanup := ps.registerFSGet(id, pkt.Rate)
		go func() {
			defer cleanup()
			a.handleFSGet(ctx, ps, id, pkt.Path, pkt.Offset)
		}()
	case "fs.get.rate":
		ps.fsCancelMu.Lock()
		if download := ps.fsDownloads[id]; download != nil {
			download.rate = pkt.Rate
		}
		ps.fsCancelMu.Unlock()
	case "fs.get.cancel":
		ps.cancelFSGet(id)
	case "fs.mkdir":
		go a.handleFSMkdir(ps, pkt.Dir, pkt.Name)
	case "fs.delete":
		go a.handleFSDelete(ps, pkt.Path)
	case "fs.rename":
		go a.handleFSRename(ps, pkt.Path, pkt.NewName)
	}
}

func (a *Agent) handleMicrophoneControl(ps *peerSession, kind string, pkt *controlwire.Microphone) {
	switch kind {
	case "mic.start":
		ps.startMic(pkt.Mic)
	case "mic.stop":
		if pkt.Mic != 0 {
			hostMic.stop(ps, pkt.Mic)
		}
	}
}

func (a *Agent) handleTerminalControl(ps *peerSession, kind, id string, pkt *controlwire.Terminal) {
	if ps.terminal == nil {
		return
	}
	switch kind {
	case "pty.open":
		ps.terminal.Open(id, pkt.Cols, pkt.Rows)
	case "pty.input":
		ps.terminal.Input(id, pkt.Data)
	case "pty.resize":
		ps.terminal.Resize(id, pkt.Cols, pkt.Rows)
	case "pty.close":
		ps.terminal.Close(id)
	}
}
