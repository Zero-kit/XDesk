package viewer

import (
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

func (s *Session) sendInputPacket(v any) {
	s.lastInputUnixMs.Store(time.Now().UnixMilli())
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	if s.getMode() == "quic" {
		s.quicMu.Lock()
		qc := s.quicClient
		s.quicMu.Unlock()
		if qc != nil && qc.SendInput(raw) == nil {
			s.inputSent.Add(1)
		}
		return
	}
	if s.getMode() == "ws-relay" {
		s.relayMu.Lock()
		conn := s.relayWS
		if conn != nil {
			pkt := make([]byte, 1+len(raw))
			pkt[0] = 0x04
			copy(pkt[1:], raw)
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteMessage(websocket.BinaryMessage, pkt) == nil {
				s.inputSent.Add(1)
			}
		}
		s.relayMu.Unlock()
		return
	}
	s.pcMu.Lock()
	dc := s.inputDC
	ctrl := s.ctrlDC
	s.pcMu.Unlock()
	if dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen {
		if dc.SendText(string(raw)) == nil {
			s.inputSent.Add(1)
			return
		}
	}
	if ctrl != nil && ctrl.ReadyState() == webrtc.DataChannelStateOpen {
		if ctrl.SendText(string(raw)) == nil {
			s.inputSent.Add(1)
		}
	}
}

func (s *Session) sendControlPacket(v any) bool {
	raw, err := json.Marshal(v)
	if err != nil {
		return false
	}
	if s.getMode() == "quic" {
		s.quicMu.Lock()
		qc := s.quicClient
		s.quicMu.Unlock()
		if qc != nil && qc.SendCtrl(raw) == nil {
			s.inputSent.Add(1)
			return true
		}
		return false
	}
	if s.getMode() == "ws-relay" {
		s.relayMu.Lock()
		defer s.relayMu.Unlock()
		conn := s.relayWS
		if conn != nil {
			pkt := make([]byte, 1+len(raw))
			pkt[0] = 0x03
			copy(pkt[1:], raw)
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteMessage(websocket.BinaryMessage, pkt) == nil {
				s.inputSent.Add(1)
				return true
			}
		}
		return false
	}
	s.pcMu.Lock()
	dc := s.ctrlDC
	s.pcMu.Unlock()
	if dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen {
		if dc.SendText(string(raw)) == nil {
			s.inputSent.Add(1)
			return true
		}
	}
	return false
}

func (s *Session) sendControlRaw(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	if s.getMode() == "quic" {
		s.quicMu.Lock()
		qc := s.quicClient
		s.quicMu.Unlock()
		if qc != nil && qc.SendCtrl(raw) == nil {
			s.inputSent.Add(1)
			return true
		}
		return false
	}
	if s.getMode() == "ws-relay" {
		s.relayMu.Lock()
		defer s.relayMu.Unlock()
		conn := s.relayWS
		if conn != nil {
			pkt := make([]byte, 1+len(raw))
			pkt[0] = 0x03
			copy(pkt[1:], raw)
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteMessage(websocket.BinaryMessage, pkt) == nil {
				s.inputSent.Add(1)
				return true
			}
		}
		return false
	}
	s.pcMu.Lock()
	dc := s.ctrlDC
	s.pcMu.Unlock()
	if dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen {
		if dc.Send(raw) == nil {
			s.inputSent.Add(1)
			return true
		}
	}
	return false
}

func (s *Session) SendClipboard(text string) bool {
	return s.cfg.ClipboardEnabled && text != "" && s.sendControlPacket(map[string]string{"type": "clipboard.text", "text": text})
}

func (s *Session) sendVisibility() {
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
	if s.preferH264.Load() {
		s.RequestCodec("h264")
	}
	if s.remoteCursor.Load() {
		s.SetRemoteCursor(true)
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
			s.sendInputPacket(map[string]any{"t": "mr", "dx": dx, "dy": dy})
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
				s.sendInputPacket(map[string]any{"t": "ma", "x": pt[0], "y": pt[1]})
			} else {
				latest = pt
				pending = true
			}
		case <-absTick.C:
			if pending {
				pending = false
				lastAbsSent = time.Now()
				s.sendInputPacket(map[string]any{"t": "ma", "x": latest[0], "y": latest[1]})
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
	if dx == 0 && dy == 0 {
		return
	}
	pkt := map[string]any{"t": "mw"}
	if dy != 0 {
		pkt["d"] = dy
	}
	if dx != 0 {
		pkt["h"] = dx
	}
	s.sendInputPacket(pkt)
}

func (s *Session) SetCmdCtrlSwap(on bool) {
	s.cmdCtrlSwap.Store(on)
	if on {
		s.notifyTransientStatus("已开启 Cmd / Ctrl 键互换", 2*time.Second)
	} else {
		s.notifyTransientStatus("已关闭 Cmd / Ctrl 键互换", 2*time.Second)
	}
}

func (s *Session) SendKey(vk uint16, down bool) {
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

func (s *Session) CycleDisplay() bool {
	id := s.nextDisplay.Load()
	return id != 0 && s.sendControlPacket(map[string]any{"type": "display.select", "display_id": id})
}

func (s *Session) SendShortcut(combo string) {
	s.sendControlPacket(map[string]any{"type": "shortcut", "combo": combo})
}

func (s *Session) ResetInput() {
	s.sendControlPacket(map[string]any{"type": "input.reset"})
}

func (s *Session) RequestCodec(codec string) {
	if codec == "" {
		return
	}
	s.sendControlPacket(map[string]any{"type": "stream.prefs", "codec": codec})
}

func (s *Session) PreferH264() {
	s.preferH264.Store(true)
	s.RequestCodec("h264")
}

func (s *Session) SetRemoteCursor(on bool) {
	s.remoteCursor.Store(on)
	s.sendControlPacket(map[string]any{"type": "stream.prefs", "remote_cursor": on})
}

func (s *Session) SetChroma444(on bool) {
	s.chroma444.Store(on)
	s.sendControlPacket(map[string]any{"type": "stream.prefs", "chroma_444": on})
}

func (s *Session) RequestKeyframe() {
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
	s.RequestKeyframe()
	s.sendControlPacket(map[string]any{"type": "capture.restart"})
	s.notifyTransientStatus("已请求刷新画面", 2*time.Second)
}

func (s *Session) SendPowerAction(action string) {
	s.sendControlPacket(map[string]any{"type": "system.power", "action": action})
	s.notifyTransientStatus("已发送电源指令: "+action, 2*time.Second)
}

func (s *Session) SetPrivacyBlackout(on bool) {
	s.sendControlPacket(map[string]any{"type": "privacy.toggle", "enabled": on})
	if on {
		s.notifyTransientStatus("已开启远端隐私黑屏", 2*time.Second)
	} else {
		s.notifyTransientStatus("已关闭远端隐私黑屏", 2*time.Second)
	}
}

func (s *Session) MatchResolution(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	s.sendControlPacket(map[string]any{"type": "display.match_resolution", "width": w, "height": h})
	s.notifyTransientStatus("正在请求匹配远端分辨率…", 2*time.Second)
}

func (s *Session) RestoreResolution() {
	s.sendControlPacket(map[string]any{"type": "display.restore_resolution"})
	s.notifyTransientStatus("正在恢复远端原始分辨率…", 2*time.Second)
}

type ViewerMetrics struct {
	Mode        string `json:"mode"`
	RemoteIP    string `json:"remote_ip"`
	Codec       string `json:"codec"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	FPS         int    `json:"fps"`
	FPSCap      int    `json:"fps_cap"`
	BitrateKbps int    `json:"bitrate_kbps"`
	RTTMs       int64  `json:"rtt_ms"`
	Dropped     int64  `json:"dropped"`
	Quality     string `json:"quality"`
	AudioOn     bool   `json:"audio_on"`
	Pipeline    string `json:"pipeline"`
	FPSHistory  []int  `json:"fps_history"`
	RTTHistory  []int  `json:"rtt_history"`
}

func (s *Session) MetricsData(videoW, videoH int) ViewerMetrics {
	s.modeMu.RLock()
	modeLabel := s.lastModeLabel
	if modeLabel == "" {
		modeLabel = s.transportMode
	}
	remoteIP := s.remoteIP
	codec := s.activeCodec
	pipeline := s.pipeline
	rttMs := s.lastRTTMs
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
		modeLabel = "连接中"
	}
	return ViewerMetrics{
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

