package viewer

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"xdesk/server/internal/stream"
)

func (s *Session) SendClipboard(text string) bool {
	if active := s.routed(); active != s {
		return active.SendClipboard(text)
	}
	return s.effectiveClipboard() != clipOff && text != "" && s.sendControlPacket(map[string]string{"type": "clipboard.text", "text": text})
}

func (s *Session) SetHidden(hidden bool) {
	// Window resize events can report the same visibility hundreds of times.
	// Only an actual transition should reset the video watchdog.
	if s.hidden.Swap(hidden) == hidden {
		return
	}
	if hidden {
		s.markInputRelease(releaseHidden)
	}
	go s.sendVisibility()
}

func (s *Session) sendVisibility() {
	// Serialize visibility with held input and handover. Read the current
	// value under the lock so a late worker cannot leave the host at 1 FPS.
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	s.flushInputReleaseLocked()
	if active := s.routed(); active != s {
		active.hidden.Store(s.hidden.Load())
		active.sendVisibility()
		return
	}
	hidden := s.hidden.Load()
	if hidden {
		s.releaseInputLocked()
	} else {
		s.attempt.Load().watch.resume(time.Now())
	}
	s.sendControlPacket(map[string]any{"type": "stream.visibility", "hidden": hidden})
	if !s.fixedShare.Load() {
		s.sendClipboardPreference()
	}
}
func (s *Session) sendCurrentPrefs() {
	if s.hidden.Load() {
		s.sendVisibility()
	}
	if s.fixedShare.Load() {
		s.sendAudioPrefs()
		return
	}
	s.inputPolicyMu.Lock()
	s.sendClipboardPreference()
	s.inputPolicyMu.Unlock()
	s.applyStreamPrefs("", 0, false)
	s.updateFileClipboard()
}

func (s *Session) SendMouseButton(btn int, down bool, nx, ny float64) {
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
	s.sendMouseWheelIf(dx, dy, nil)
}

func (s *Session) sendMouseWheelIf(dx, dy int, valid func() bool) {
	if dx == 0 && dy == 0 {
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if valid != nil && !valid() {
		return
	}
	s.flushInputReleaseLocked()
	if active := s.routed(); active != s {
		active.sendMouseWheelIf(dx, dy, valid)
		return
	}
	if s.ViewOnly() || s.hidden.Load() || (valid != nil && !valid()) {
		return
	}
	pkt := stream.EncodeMouseWheel(dx, dy)
	// Scroll the window under the latest pointer, even inside the mouse
	// batch interval. Order zoom/scroll with its modifier key edges too.
	s.mouse.mu.Lock()
	hover := s.mouse.takeAbsoluteLocked(time.Now())
	s.mouse.mu.Unlock()
	if hover != nil && !s.sendControlRaw(hover) {
		return
	}
	if hover != nil || len(s.heldKeys) != 0 || len(s.heldButtons) != 0 {
		s.sendControlRaw(pkt[:])
		return
	}
	s.sendInputBinary(pkt[:])
}

func (s *Session) SetCmdCtrlSwap(on bool) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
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

// Bind each physical key to the virtual key actually sent on key-down.
// A preference change must not translate a repeat or release differently.
type keyBindings map[uint16]uint16

type keyboardPacket struct {
	Type string `json:"type"`
	VK   uint16 `json:"vk"`
	Down bool   `json:"down"`
}

func (keys keyBindings) dispatch(physical uint16, down, swap bool, send func(any) bool) {
	remote, held := keys[physical]
	if !held {
		if !down {
			return
		}
		remote = physical
		if swap {
			switch physical {
			case 0x11:
				remote = 0x5B
			case 0x5B, 0x5C:
				remote = 0x11
			}
		}
	}
	// Both Command keys can target the same remote Control. Release
	// only when its last owner goes up, retaining ordinary key repeats.
	if !down || !held {
		for other, bound := range keys {
			if physical != other && bound == remote {
				if down {
					keys[physical] = remote
				} else {
					delete(keys, physical)
				}
				return
			}
		}
	}
	if !send(keyboardPacket{Type: "key", VK: remote, Down: down}) {
		return
	}
	if down {
		keys[physical] = remote
	} else {
		delete(keys, physical)
	}
}

func (s *Session) SendKey(vk uint16, down bool) {
	s.sendKeyIf(vk, down, nil)
}

func (s *Session) sendKeyIf(vk uint16, down bool, valid func() bool) {
	if vk == 0 || vk > 0xff {
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if valid != nil && !valid() {
		return
	}
	s.flushInputReleaseLocked()
	if active := s.routed(); active != s {
		active.sendKeyIf(vk, down, valid)
		return
	}
	if s.ViewOnly() || s.hidden.Load() || (valid != nil && !valid()) {
		return
	}
	if s.heldKeys == nil {
		if !down {
			return
		}
		s.heldKeys = make(keyBindings)
	}
	s.heldKeys.dispatch(vk, down, s.cmdCtrlSwap.Load(), s.sendControlUnchecked)
}

// SendGamepadState sends the latest state immediately. Only a stable state
// is repeated, so continuous thumbstick motion incurs no extra traffic.
func (s *Session) SendGamepadState(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) {
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	s.flushInputReleaseLocked()
	if s.gamepadBlurred.Load() || s.hidden.Load() {
		return
	}
	if active := s.routed(); active != s {
		active.SendGamepadState(index, buttons, lt, rt, lx, ly, rx, ry)
		return
	}
	if index < 0 || index > 3 || !s.connected.Load() || s.ViewOnly() || s.hidden.Load() {
		return
	}
	state := stream.GamepadState{Index: index}
	if gamepadIdle(buttons, lt, rt, lx, ly, rx, ry) {
		if s.inputGamepads&(1<<index) == 0 {
			return // Ignore stick jitter inside the neutral zone, including between retries.
		}
		s.inputGamepads &^= 1 << index
	} else {
		s.inputGamepads |= 1 << index
		state.Buttons, state.LT, state.RT = buttons, lt, rt
		state.LX, state.LY, state.RX, state.RY = lx, ly, rx, ry
	}
	s.sendGamepadLocked(state)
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
	s.sendControlPacket(map[string]any{"type": "shortcut", "combo": combo})
}

func (s *Session) SendTypeText(text string) bool {
	return text != "" && s.sendControlPacket(map[string]any{"type": "input.type", "text": text})
}

func (s *Session) ResetInput() {
	s.sendControlPacket(map[string]any{"type": "input.reset"})
}

const (
	releaseHidden uint32 = 1 << iota
	releaseFocus
)

// Publish the edge synchronously, even when writing the reset would block
// a window callback. A rapid restore must not lose the release or let a late
// worker release keys pressed after focus returned.
func (s *Session) markInputRelease(reason uint32) {
	active := s.routed()
	active.mouse.reset()
	active.stopRumble()
	s.inputRelease.Or(reason)
}

func (s *Session) resetInputAsync() {
	s.markInputRelease(releaseFocus)
	go func() {
		s.inputPolicyMu.Lock()
		defer s.inputPolicyMu.Unlock()
		s.flushInputReleaseLocked()
	}()
}

func (s *Session) flushInputReleaseLocked() {
	if s.inputRelease.Load() == 0 {
		return
	}
	reason := s.inputRelease.Swap(0)
	active := s.routed()
	if active != s {
		active.inputPolicyMu.Lock()
		defer active.inputPolicyMu.Unlock()
	}
	// The pre-blur motion batch was already cleared in markInputRelease.
	// Preserve any newly sampled motion while waiting for the input lock.
	active.releaseHeldInputLocked()
	if reason&releaseFocus != 0 && !active.ViewOnly() {
		active.sendControlUnchecked(map[string]any{"type": "input.reset"})
	}
}

func (s *Session) RequestCodec(codec string) {
	if active := s.routed(); active != s {
		active.RequestCodec(codec)
		return
	}
	if codec == "" {
		return
	}
	fields := map[string]any{"type": "stream.prefs"}
	s.addCodecPrefs(fields, s.allowedCodec(codec), s.getMode())
	s.sendControlPacket(fields)
}

func (s *Session) PreferH264() {
	if s.fixedScreenShare() {
		return
	}
	if active := s.routed(); active != s {
		s.preferH264.Store(true)
		active.PreferH264()
		return
	}
	if s.preferH264.Swap(true) {
		return
	}
	s.codecRejected.Store(true)
	// WebRTC locks the codec in SDP. Changing it in-band would feed
	// H.264 payloads into an AV1 or HEVC depacketizer.
	if s.getMode() != "p2p" {
		s.RequestCodec("h264")
	} else {
		s.renegotiateVideo()
	}
}

func (s *Session) SetRemoteCursor(on bool) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if active := s.routed(); active != s {
		active.SetRemoteCursor(on)
		return
	}
	s.remoteCursor.Store(on)
	s.sendCursorPreference()
}

func (s *Session) sendCursorPreference() {
	fields := map[string]any{"type": "stream.prefs", "remote_cursor": s.remoteCursor.Load() || s.ViewOnly()}
	if s.cfg.HDR10 {
		s.addCodecPrefs(fields, s.preferredCodec(), s.getMode())
	}
	s.sendControlPacket(fields)
}

func (s *Session) ViewOnly() bool { return s.routed().viewOnly.Load() }

func (s *Session) SetViewOnly(on bool) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if active := s.routed(); active != s {
		active.SetViewOnly(on)
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if !on && s.fixedShare.Load() {
		return
	}
	if s.viewOnly.Swap(on) == on {
		return
	}
	if on {
		s.stopFileClipboard()
		s.releaseInputLocked()
	}
	s.sendCursorPreference()
	s.sendClipboardPreference()
	s.updateFileClipboard()
}

// Closing a window can precede focus loss. Gate further input and release
// held controls on the active route before the transport drains.
func (s *Session) closeInput() {
	s.hidden.Store(true)
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if active := s.routed(); active != s {
		active.closeInput()
		return
	}
	s.releaseInputLocked()
}

// Release the actual keys before input.reset. Some platform resets clear
// tracking state or modifiers only and never emit a key-up for ordinary keys.
// The caller holds inputPolicyMu to keep the release ahead of new input.
func (s *Session) releaseInputLocked() {
	s.mouse.reset()
	s.releaseHeldInputLocked()
}

func (s *Session) releaseHeldInputLocked() {
	s.stopRumble()
	for physical := range s.heldKeys {
		s.heldKeys.dispatch(physical, false, false, s.sendControlUnchecked)
	}
	for button := range s.heldButtons {
		s.sendControlUnchecked(map[string]any{"type": "mb", "btn": button, "dn": false})
	}
	clear(s.heldKeys)
	clear(s.heldButtons)
	if s.connected.Load() {
		// One reliable reset covers every slot, including lost neutral reports.
		for _, report := range s.gamepads {
			if report.seq != 0 {
				s.sendControlUnchecked(map[string]any{"type": "gamepad.reset", "gamepad_seq": s.nextGamepadSeq()})
				break
			}
		}
	}
	s.inputGamepads = 0
	s.clearGamepadRetries()
}

func (s *Session) SetChroma444(on bool) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	active := s.routed()
	if active.fixedShare.Load() || active.chroma444.Load() == on {
		return
	}
	s.chroma444.Store(on)
	active.chroma444.Store(on)
	active.modeMu.RLock()
	mode, codec := active.transportMode, active.activeCodec
	active.modeMu.RUnlock()
	if mode == "p2p" && (on && codec != "" && codec != "H.264" || !on && codec == "H.264" && !s.preferH264.Load()) {
		active.renegotiateVideo()
		return
	}
	active.applyStreamPrefs("", 0, false)
}

func (s *Session) RequestKeyframe() {
	if s.hidden.Load() {
		return
	}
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
	if s.hidden.Load() {
		return
	}
	if active := s.routed(); active != s {
		active.RefreshStream()
		return
	}
	s.RequestKeyframe()
	s.sendControlPacket(map[string]any{"type": "capture.restart"})
	s.notifyTransientStatus(Localized("已请求刷新画面", "Video refresh requested"), 2*time.Second)
}

func (s *Session) SendPowerAction(action string) {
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
	s.routed().notifyTransientStatus(Localized("已发送电源指令: ", "Power command sent: ")+label, 2*time.Second)
}

type privacyRequest struct {
	id string
	on bool

	mu    sync.Mutex
	timer *time.Timer
}

func (req *privacyRequest) stop() {
	if req == nil {
		return
	}
	req.mu.Lock()
	defer req.mu.Unlock()
	if req.timer != nil {
		req.timer.Stop()
		req.timer = nil
	}
}

func (s *Session) clearPrivacyRequest() {
	s.privacyPending.Swap(nil).stop()
}

// Privacy is host-wide. Read menu checkmarks from the host's last known state,
// and only show success for a complete response matching our own request.
func (s *Session) SetPrivacyBlackout(on bool) bool {
	if s.closing.Load() {
		return false
	}
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if active := s.routed(); active != s {
		return active.SetPrivacyBlackout(on)
	}
	if s.ViewOnly() || s.closing.Load() {
		return false
	}
	attempt := s.attempt.Load()
	req := &privacyRequest{id: randomSessionID(), on: on}
	if !s.privacyPending.CompareAndSwap(nil, req) {
		s.notifyTransientStatus(Localized("等待远端确认隐私模式", "Waiting for the host to confirm privacy mode"), 2*time.Second)
		return false
	}
	if !s.live(attempt) {
		s.privacyPending.CompareAndSwap(req, nil)
		return false
	}
	if !s.sendControlPacket(map[string]any{"type": "privacy.toggle", "id": req.id, "enabled": on}) {
		s.privacyPending.CompareAndSwap(req, nil)
		s.notifyTransientStatus(Localized("隐私模式请求发送失败", "Could not send privacy request"), 3*time.Second)
		return false
	}
	req.mu.Lock()
	if s.privacyPending.Load() == req {
		req.timer = time.AfterFunc(10*time.Second, func() {
			if s.privacyPending.CompareAndSwap(req, nil) && s.live(attempt) {
				s.notifyTransientStatus(Localized("未收到远端确认，请检查隐私模式", "No reply from host. Check privacy mode."), 4*time.Second)
			}
		})
	}
	req.mu.Unlock()
	return true
}

func (s *Session) receivePrivacyState(id string, enabled, complete bool) {
	s.privacyMode.Store(enabled)
	req := s.privacyPending.Load()
	if req == nil || req.id != id || !s.privacyPending.CompareAndSwap(req, nil) {
		return
	}
	req.stop()
	if !complete || enabled != req.on {
		s.notifyTransientStatus(Localized("远端隐私模式未完全生效，请检查屏幕和声音", "Privacy change incomplete. Check the host display and audio."), 4*time.Second)
	} else if enabled {
		s.notifyTransientStatus(Localized("已开启远端隐私黑屏", "Remote screen blanked"), 2*time.Second)
	} else {
		s.notifyTransientStatus(Localized("已关闭远端隐私黑屏", "Physical screen restored"), 2*time.Second)
	}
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
	target, encoder, sent := s.hostTargetKbps, s.hostEncoderKbps, s.hostSendKbps
	stage := s.hostStage
	fpsHist := append([]int(nil), s.fpsHistory...)
	rttHist := append([]int(nil), s.rttHistory...)
	s.modeMu.RUnlock()

	var freezes uint64
	var frozen time.Duration
	var decodeP50, decodeP95, decodeP99 float64
	if a := s.attempt.Load(); a != nil {
		var ds stream.LatencySummary
		freezes, frozen, ds = a.watch.stats(time.Now())
		decodeP50, decodeP95, decodeP99 = ds.P50Ms, ds.P95Ms, ds.P99Ms
	}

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
	fallbackCode, fallbackReason := s.videoFallback(codec, q, fpsCap)
	return ViewerMetrics{
		FallbackCode:   fallbackCode,
		FallbackReason: fallbackReason,
		MediaBytes:     s.mediaBytes.Load(),
		TargetKbps:     target, EncoderKbps: encoder, VideoSendKbps: sent,
		VideoLimitKbps:     s.cfg.VideoLimitKbps,
		ModeID:             modeID,
		Mode:               modeLabel,
		RemoteIP:           remoteIP,
		Codec:              codec,
		Width:              videoW,
		Height:             videoH,
		FPS:                curFPS,
		FPSCap:             fpsCap,
		BitrateKbps:        curKbps,
		RTTMs:              rttMs,
		Dropped:            s.droppedFrames.Load(),
		Quality:            q,
		AudioOn:            s.audio.on(),
		Pipeline:           pipeline,
		FPSHistory:         fpsHist,
		RTTHistory:         rttHist,
		HostEncodeP50Ms:    stage.encodeP50Ms,
		HostEncodeP95Ms:    stage.encodeP95Ms,
		HostQueueP50Ms:     stage.queueP50Ms,
		HostQueueP95Ms:     stage.queueP95Ms,
		HostSendP50Ms:      stage.sendP50Ms,
		HostSendP95Ms:      stage.sendP95Ms,
		DecodePresentP50Ms: decodeP50,
		DecodePresentP95Ms: decodeP95,
		DecodePresentP99Ms: decodeP99,
		KeyframeCount:      stage.keyframeCount,
		KeyframeAvgKB:      stage.keyframeAvgKB,
		KeyframeMaxKB:      stage.keyframeMaxKB,
		FreezeCount:        freezes,
		FreezeTotalMs:      frozen.Milliseconds(),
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

func (s *Session) resetAttemptInput() {
	s.inputPolicyMu.Lock()
	s.inputRelease.Store(0)
	clear(s.heldKeys)
	clear(s.heldButtons)
	s.mouse.reset()
	s.inputGamepads = 0
	s.clearGamepadRetries()
	s.inputPolicyMu.Unlock()
}
