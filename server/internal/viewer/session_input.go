package viewer

import (
	"encoding/json"
	"time"

	"github.com/pion/rtcp"
	"xdesk/server/internal/stream"
)

func (s *Session) SendClipboard(text string) bool {
	if active := s.routed(); active != s {
		return active.SendClipboard(text)
	}
	return s.cfg.ClipboardEnabled && text != "" && s.sendControlPacket(map[string]string{"type": "clipboard.text", "text": text})
}

func (s *Session) SetHidden(hidden bool) {
	s.hidden.Store(hidden)
	go s.sendVisibility()
}

func (s *Session) sendVisibility() {
	if active := s.routed(); active != s {
		active.hidden.Store(s.hidden.Load())
		active.sendVisibility()
		return
	}
	s.sendControlPacket(map[string]any{"type": "stream.visibility", "hidden": s.hidden.Load()})
}
func (s *Session) sendCurrentPrefs() {
	if s.hidden.Load() {
		s.sendVisibility()
	}
	s.prefsMu.Lock()
	q := s.quality
	fps := s.fpsCap
	s.prefsMu.Unlock()
	s.SendStreamPrefs(q, fps)
	s.updateFileClipboard()
	if s.preferH264.Load() {
		s.RequestCodec("h264")
	}
	if s.chroma444.Load() {
		s.SetChroma444(true)
	}
}

func (s *Session) mouseMoveLoop() {
	absTick := time.NewTicker(8 * time.Millisecond)
	relTick := time.NewTicker(2 * time.Millisecond)
	defer absTick.Stop()
	defer relTick.Stop()
	var pending bool
	var latest [2]float64
	var lastAbsSent time.Time
	var lastRelSent time.Time
	flushRel := func() {
		s.mouseRelMu.Lock()
		dx, dy := s.mouseRelDX, s.mouseRelDY
		s.mouseRelDX, s.mouseRelDY = 0, 0
		s.mouseRelMu.Unlock()
		if dx != 0 || dy != 0 {
			lastRelSent = time.Now()
			pkt := stream.EncodeMouseRel(dx, dy)
			s.sendInputBinary(pkt[:])
		}
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case pt := <-s.mouseAbsCh:
			if time.Since(lastAbsSent) >= 8*time.Millisecond {
				lastAbsSent = time.Now()
				pending = false
				pkt := stream.EncodeMouseAbs(pt[0], pt[1])
				s.sendInputBinary(pkt[:])
			} else {
				latest = pt
				pending = true
			}
		case <-absTick.C:
			if pending {
				pending = false
				lastAbsSent = time.Now()
				pkt := stream.EncodeMouseAbs(latest[0], latest[1])
				s.sendInputBinary(pkt[:])
			}
		case <-s.mouseRelCh:
			if time.Since(lastRelSent) >= 2*time.Millisecond {
				flushRel()
			}
		case <-relTick.C:
			flushRel()
		}
	}
}

func (s *Session) SendMouseAbs(nx, ny float64) {
	if active := s.routed(); active != s {
		active.SendMouseAbs(nx, ny)
		return
	}
	if s.ViewOnly() {
		return
	}
	s.lastPtMu.Lock()
	s.lastPtX = nx
	s.lastPtY = ny
	s.lastPtMu.Unlock()
	pt := [2]float64{nx, ny}
	select {
	case s.mouseAbsCh <- pt:
	default:
		select {
		case <-s.mouseAbsCh:
		default:
		}
		select {
		case s.mouseAbsCh <- pt:
		default:
		}
	}
}

func (s *Session) SendMouseRel(dx, dy int) {
	if active := s.routed(); active != s {
		active.SendMouseRel(dx, dy)
		return
	}
	if s.ViewOnly() {
		return
	}
	if dx == 0 && dy == 0 {
		return
	}
	s.mouseRelMu.Lock()
	s.mouseRelDX += dx
	s.mouseRelDY += dy
	s.mouseRelMu.Unlock()
	select {
	case s.mouseRelCh <- struct{}{}:
	default:
	}
}

func (s *Session) SendMouseButton(btn int, down bool, nx, ny float64) {
	if active := s.routed(); active != s {
		active.SendMouseButton(btn, down, nx, ny)
		return
	}
	s.sendControlPacket(map[string]any{
		"type":   "mb",
		"btn":    btn,
		"dn":     down,
		"has_xy": true,
		"x":      nx,
		"y":      ny,
	})
}

func (s *Session) SendMouseButtonRel(btn int, down bool) {
	if active := s.routed(); active != s {
		active.SendMouseButtonRel(btn, down)
		return
	}
	s.sendControlPacket(map[string]any{
		"type": "mb",
		"btn":  btn,
		"dn":   down,
	})
}

func (s *Session) SendMouseWheel(delta int) {
	s.SendMouseWheelXY(0, delta)
}

func (s *Session) SendMouseWheelXY(dx, dy int) {
	if active := s.routed(); active != s {
		active.SendMouseWheelXY(dx, dy)
		return
	}
	if dx == 0 && dy == 0 {
		return
	}
	pkt := stream.EncodeMouseWheel(dx, dy)
	s.sendInputBinary(pkt[:])
}

func (s *Session) SetCmdCtrlSwap(on bool) {
	if active := s.routed(); active != s {
		active.SetCmdCtrlSwap(on)
		return
	}
	s.cmdCtrlSwap.Store(on)
	if on {
		s.notifyTransientStatus(Localized("已开启 Cmd / Ctrl 键互换", "Cmd / Ctrl swap enabled"), 2*time.Second)
	} else {
		s.notifyTransientStatus(Localized("已关闭 Cmd / Ctrl 键互换", "Cmd / Ctrl swap disabled"), 2*time.Second)
	}
}

func (s *Session) SendKey(vk uint16, down bool) {
	if active := s.routed(); active != s {
		active.SendKey(vk, down)
		return
	}
	if vk == 0 {
		return
	}
	s.lastInputUnixMs.Store(time.Now().UnixMilli())
	if s.cmdCtrlSwap.Load() {
		switch vk {
		case 0x11:
			vk = 0x5B
		case 0x5B, 0x5C:
			vk = 0x11
		}
	}
	s.sendControlPacket(map[string]any{"type": "key", "vk": vk, "down": down})
}

// SendGamepadState forwards an XUSB-compatible controller report as a compact 14-byte binary frame.
func (s *Session) SendGamepadState(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) {
	if active := s.routed(); active != s {
		active.SendGamepadState(index, buttons, lt, rt, lx, ly, rx, ry)
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if index < 0 || index > 3 || !s.connected.Load() || s.ViewOnly() {
		return
	}
	s.inputGamepads |= 1 << index
	pkt := stream.EncodeGamepad(index, buttons, lt, rt, lx, ly, rx, ry)
	s.sendInputBinary(pkt[:])
}

func (s *Session) CycleDisplay() bool {
	if active := s.routed(); active != s {
		return active.CycleDisplay()
	}
	id := s.nextDisplay.Load()
	return id != 0 && s.SelectDisplay(id)
}

func (s *Session) SelectDisplay(id uint32) bool {
	if active := s.routed(); active != s {
		return active.SelectDisplay(id)
	}
	return s.sendControlPacket(map[string]any{"type": "display.select", "display_id": id})
}

func (s *Session) SendShortcut(combo string) {
	if active := s.routed(); active != s {
		active.SendShortcut(combo)
		return
	}
	s.sendControlPacket(map[string]any{"type": "shortcut", "combo": combo})
}

func (s *Session) SendTypeText(text string) bool {
	if active := s.routed(); active != s {
		return active.SendTypeText(text)
	}
	return text != "" && s.sendControlPacket(map[string]any{"type": "input.type", "text": text})
}

func (s *Session) ResetInput() {
	if active := s.routed(); active != s {
		active.ResetInput()
		return
	}
	s.sendControlPacket(map[string]any{"type": "input.reset"})
}

func (s *Session) RequestCodec(codec string) {
	if active := s.routed(); active != s {
		active.RequestCodec(codec)
		return
	}
	if codec == "" {
		return
	}
	wsHEVC := codec != "h264" && !s.chroma444.Load()
	s.sendControlPacket(map[string]any{"type": "stream.prefs", "codec": codec, "ws_hevc": wsHEVC})
}

func (s *Session) PreferH264() {
	if active := s.routed(); active != s {
		active.PreferH264()
		return
	}
	was := s.preferH264.Swap(true)
	s.RequestCodec("h264")
	// On WebRTC, the video track is locked to H.265 from the initial SDP offer;
	// trigger a reconnect so the new offer negotiates H.264 cleanly.
	if !was && s.getMode() == "p2p" {
		if a := s.attempt.Load(); a != nil {
			go s.reconnectAttempt(a, Localized("正在切换 H.264 解码...", "Switching to H.264 decoding…"))
		}
	}
}

func (s *Session) SetRemoteCursor(on bool) {
	if active := s.routed(); active != s {
		active.SetRemoteCursor(on)
		return
	}
	s.remoteCursor.Store(on)
	s.sendCursorPreference()
}

func (s *Session) sendCursorPreference() {
	s.sendControlPacket(map[string]any{"type": "stream.prefs", "remote_cursor": s.remoteCursor.Load() || s.ViewOnly()})
}

func (s *Session) ViewOnly() bool { return s.routed().viewOnly.Load() }

func (s *Session) SetViewOnly(on bool) {
	if active := s.routed(); active != s {
		active.SetViewOnly(on)
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if s.viewOnly.Swap(on) == on {
		return
	}
	if on {
		s.stopFileClipboard()
		for key := range s.heldKeys {
			s.sendControlUnchecked(map[string]any{"type": "key", "vk": key, "down": false})
		}
		for button := range s.heldButtons {
			s.sendControlUnchecked(map[string]any{"type": "mb", "btn": button, "dn": false})
		}
		clear(s.heldKeys)
		clear(s.heldButtons)
		if s.connected.Load() {
			hadGamepads := s.inputGamepads != 0
			for i := 0; i < 4; i++ {
				if s.inputGamepads&(1<<i) != 0 {
					pkt := stream.EncodeGamepad(i, 0, 0, 0, 0, 0, 0, 0)
					s.activeTransport().SendInputRaw(pkt[:], true)
				}
			}
			if hadGamepads {
				s.sendControlUnchecked(map[string]any{"type": "gamepad.reset"})
			}
		}
		s.inputGamepads = 0
		s.mouseRelMu.Lock()
		s.mouseRelDX, s.mouseRelDY = 0, 0
		s.mouseRelMu.Unlock()
		select {
		case <-s.mouseAbsCh:
		default:
		}
	}
	s.sendCursorPreference()
	s.updateFileClipboard()
}

func (s *Session) SetChroma444(on bool) {
	s.chroma444.Store(on)
	active := s.routed()
	active.chroma444.Store(on)
	active.sendControlPacket(map[string]any{"type": "stream.prefs", "chroma_444": on})
}

func (s *Session) RequestKeyframe() {
	if active := s.routed(); active != s {
		active.RequestKeyframe()
		return
	}
	if s.getMode() != "p2p" || s.videoSSRC.Load() == 0 {
		s.sendControlPacket(map[string]any{"type": "keyframe.req"})
		return
	}
	ssrc := s.videoSSRC.Load()
	if ssrc == 0 {
		return
	}
	s.pcMu.Lock()
	pc := s.pc
	s.pcMu.Unlock()
	if pc != nil {
		_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
	}
}

// RefreshStream requests an immediate keyframe and asks the host to restart capture if needed.
func (s *Session) RefreshStream() {
	if active := s.routed(); active != s {
		active.RefreshStream()
		return
	}
	s.RequestKeyframe()
	s.sendControlPacket(map[string]any{"type": "capture.restart"})
	s.notifyTransientStatus(Localized("已请求刷新画面", "Video refresh requested"), 2*time.Second)
}

func (s *Session) SendPowerAction(action string) {
	if active := s.routed(); active != s {
		active.SendPowerAction(action)
		return
	}
	if !s.sendControlPacket(map[string]any{"type": "system.power", "action": action}) {
		return
	}
	label := map[string]string{
		"lock": Localized("锁屏", "Lock"), "sleep": Localized("睡眠", "Sleep"),
		"restart": Localized("重启", "Restart"), "shutdown": Localized("关机", "Shut down"),
	}[action]
	if label == "" {
		label = action
	}
	s.notifyTransientStatus(Localized("已发送电源指令: ", "Power command sent: ")+label, 2*time.Second)
}

func (s *Session) SetPrivacyBlackout(on bool) bool {
	if active := s.routed(); active != s {
		return active.SetPrivacyBlackout(on)
	}
	if !s.sendControlPacket(map[string]any{"type": "privacy.toggle", "enabled": on}) {
		return false
	}
	s.privacyMode.Store(on)
	if on {
		s.notifyTransientStatus(Localized("已开启远端隐私黑屏", "Remote screen blanked"), 2*time.Second)
	} else {
		s.notifyTransientStatus(Localized("已关闭远端隐私黑屏", "Physical screen restored"), 2*time.Second)
	}
	return true
}

func (s *Session) MetricsData(videoW, videoH int) ViewerMetrics {
	if active := s.routed(); active != s {
		return active.MetricsData(videoW, videoH)
	}
	s.modeMu.RLock()
	modeID, modeLabel := s.lastModeID, s.lastModeLabel
	if modeLabel == "" {
		modeID = s.transportMode
	}
	remoteIP := s.remoteIP
	codec := s.activeCodec
	pipeline := s.pipeline
	rttMs := s.recentRTT(time.Now())
	curFPS := s.lastFPS
	curKbps := s.lastBitrateKbps
	fpsHist := append([]int(nil), s.fpsHistory...)
	rttHist := append([]int(nil), s.rttHistory...)
	s.modeMu.RUnlock()

	s.prefsMu.Lock()
	q := s.quality
	fpsCap := s.fpsCap
	s.prefsMu.Unlock()

	if codec == "" {
		codec = "—"
	}
	if modeLabel == "" {
		modeLabel = Localized("连接中", "Connecting")
	}
	return ViewerMetrics{
		ModeID:      modeID,
		Mode:        modeLabel,
		RemoteIP:    remoteIP,
		Codec:       codec,
		Width:       videoW,
		Height:      videoH,
		FPS:         curFPS,
		FPSCap:      fpsCap,
		BitrateKbps: curKbps,
		RTTMs:       rttMs,
		Dropped:     s.droppedFrames.Load(),
		Quality:     q,
		AudioOn:     s.audio.on(),
		Pipeline:    pipeline,
		FPSHistory:  fpsHist,
		RTTHistory:  rttHist,
	}
}

func (s *Session) MetricsJSON(videoW, videoH int) string {
	b, err := json.Marshal(s.MetricsData(videoW, videoH))
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (s *Session) MetricsSnapshot(videoW, videoH int) string {
	return s.MetricsJSON(videoW, videoH)
}
