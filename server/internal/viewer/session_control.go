package viewer

import (
	cursorimg "xdesk/server/internal/viewer/cursor"

	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"xdesk/server/internal/displayprotocol"
	"xdesk/server/internal/messages"
)

func (s *Session) handleControlText(raw []byte) {
	var pkt struct {
		TS                int64                     `json:"ts"`
		AudioFailed       bool                      `json:"audio_failed"`
		VideoSendKbps     *int                      `json:"video_send_kbps"`
		EncodeP50Ms       *float64                  `json:"encode_p50_ms"`
		EncodeP95Ms       *float64                  `json:"encode_p95_ms"`
		QueueP50Ms        *float64                  `json:"queue_p50_ms"`
		QueueP95Ms        *float64                  `json:"queue_p95_ms"`
		SendP50Ms         *float64                  `json:"send_p50_ms"`
		SendP95Ms         *float64                  `json:"send_p95_ms"`
		KeyframeCount     *uint64                   `json:"keyframe_count"`
		KeyframeAvgKB     *float64                  `json:"keyframe_avg_kb"`
		KeyframeMaxKB     *float64                  `json:"keyframe_max_kb"`
		TargetKbps        int                       `json:"target_kbps"`
		EncoderKbps       int                       `json:"encoder_kbps"`
		Capture           *int                      `json:"capture_fps"`
		Send              *int                      `json:"send_fps"`
		OS                string                    `json:"os"`
		Quality           string                    `json:"quality"`
		FPS               int                       `json:"fps_cap"`
		Bitrate           int                       `json:"bitrate_kbps"`
		Pipeline          string                    `json:"pipeline"`
		AV1Overloaded     bool                      `json:"av1_overloaded"`
		AV1Fallback       bool                      `json:"av1_fallback"`
		Chroma444         bool                      `json:"chroma_444"`
		CursorUnavailable bool                      `json:"remote_cursor_unavailable"`
		Requested444      bool                      `json:"requested_chroma_444"`
		CanSendCAD        bool                      `json:"can_send_cad"`
		ActiveID          uint32                    `json:"active_id"`
		Displays          []displayprotocol.Display `json:"displays"`
		Text              string                    `json:"text"`
		Type              string                    `json:"type"`
		Status            string                    `json:"status"`
		messages.Fields
		Error    string          `json:"error"`
		OK       bool            `json:"ok"`
		Enabled  *bool           `json:"enabled"`
		Complete *bool           `json:"complete"`
		Path     string          `json:"path"`
		Shape    string          `json:"shape"`
		PNG      string          `json:"png"`
		Cached   bool            `json:"cached"`
		HotX     int             `json:"hot_x"`
		HotY     int             `json:"hot_y"`
		Locked   *bool           `json:"locked"`
		X        json.RawMessage `json:"x"`
		Y        json.RawMessage `json:"y"`
		Degrees  int             `json:"degrees"`
		Width    int             `json:"width"`
		Height   int             `json:"height"`
		Restored bool            `json:"restored"`
		ID       string          `json:"id"`
		Hash     string          `json:"hash"`
		Size     int             `json:"size"`
		Chunks   int             `json:"chunks"`
		Index    int             `json:"index"`
		Data     string          `json:"data"`
		Offset   int64           `json:"offset"`
		I        *int            `json:"i"`
		Large    uint8           `json:"large"`
		Small    uint8           `json:"small"`
		Message  string          `json:"message"`
	}
	if json.Unmarshal(raw, &pkt) != nil {
		return
	}
	if s.handleFileClipboard(pkt.Type, raw) {
		return
	}
	if pkt.ErrorCode != "" {
		pkt.Error = messages.Text(pkt.ErrorCode, pkt.ErrorArgs, pkt.ErrorCode, english.Load())
	}
	if pkt.MessageCode != "" {
		pkt.Message = messages.Text(pkt.MessageCode, pkt.MessageArgs, pkt.MessageCode, english.Load())
	}
	if pkt.Type == "privacy.state" {
		if pkt.Enabled != nil && pkt.Complete != nil {
			s.receivePrivacyState(pkt.ID, *pkt.Enabled, *pkt.Complete)
		}
		return
	}
	if pkt.Type == "system.power.ack" {
		if pkt.Error != "" {
			s.notifyTransientStatus(Localized("电源操作失败: ", "Power action failed: ")+pkt.Error, 4*time.Second)
		}
		return
	}
	if pkt.Type == "display.operation_done" {
		if op := s.displayOperation.Load(); op != nil && op.id == pkt.ID {
			s.finishDisplayOperation(op)
		}
		return
	}
	if pkt.Type == "gp.rumble" {
		if pkt.I != nil {
			s.receiveRumble(*pkt.I, pkt.Large, pkt.Small)
		}
		return
	}
	if (pkt.Type == "gp.notice" || pkt.Type == "shortcut.notice" || pkt.Type == "input.notice") && pkt.Message != "" {
		s.notifyTransientStatus(pkt.Message, 5*time.Second)
		return
	}
	if pkt.Type == "cursor.image" {
		if pkt.PNG != "" {
			if pkt.Hash != "" {
				s.cursorCache.Put(pkt.Hash, cursorimg.Image{PNG: pkt.PNG, HotX: pkt.HotX, HotY: pkt.HotY})
			}
			if s.cb.OnCursorImage != nil {
				s.cb.OnCursorImage(pkt.PNG, pkt.HotX, pkt.HotY)
			}
			return
		}
		if pkt.Cached && pkt.Hash != "" {
			if entry, ok := s.cursorCache.Get(pkt.Hash); ok && s.cb.OnCursorImage != nil {
				s.cb.OnCursorImage(entry.PNG, entry.HotX, entry.HotY)
			}
			return
		}
	}
	if pkt.Type == "cursor.state" && pkt.Locked != nil {
		if s.cb.OnCursorState != nil {
			x, y := -1, -1
			// A missing or malformed coordinate must never prevent unlocking
			// or silently turn into a jump to the desktop's top-left corner.
			if !*pkt.Locked && len(pkt.X) <= 5 && len(pkt.Y) <= 5 {
				u, xErr := strconv.ParseUint(string(pkt.X), 10, 16)
				v, yErr := strconv.ParseUint(string(pkt.Y), 10, 16)
				if xErr == nil && yErr == nil {
					x, y = int(u), int(v)
				}
			}
			s.cb.OnCursorState(*pkt.Locked, x, y)
		}
		return
	}
	if pkt.Type == "relay.pong" {
		s.modeMu.Lock()
		if s.pingAt.After(s.lastPongAt) && pkt.TS == s.pingSequence {
			now := time.Now()
			rtt := now.Sub(s.pingAt)
			s.gapBudget.observe(now, rtt)
			rttMs := rtt.Milliseconds()
			s.lastRTTMs = rttMs
			s.lastPongAt = now
		}
		s.modeMu.Unlock()
		return
	}
	if pkt.Type == "stream.metrics" {
		s.modeMu.Lock()
		s.hostAudioFailed = pkt.AudioFailed
		s.hostSendKbps = -1
		if pkt.Send != nil {
			s.hostRate = av1HostRate{at: time.Now(), sent: *pkt.Send}
			if pkt.Capture != nil {
				s.hostRate.captured = *pkt.Capture
			}
		}
		if pkt.VideoSendKbps != nil {
			s.hostSendKbps = *pkt.VideoSendKbps
		}
		if pkt.EncodeP50Ms != nil {
			s.hostStage.encodeP50Ms = *pkt.EncodeP50Ms
		}
		if pkt.EncodeP95Ms != nil {
			s.hostStage.encodeP95Ms = *pkt.EncodeP95Ms
		}
		if pkt.QueueP50Ms != nil {
			s.hostStage.queueP50Ms = *pkt.QueueP50Ms
		}
		if pkt.QueueP95Ms != nil {
			s.hostStage.queueP95Ms = *pkt.QueueP95Ms
		}
		if pkt.SendP50Ms != nil {
			s.hostStage.sendP50Ms = *pkt.SendP50Ms
		}
		if pkt.SendP95Ms != nil {
			s.hostStage.sendP95Ms = *pkt.SendP95Ms
		}
		if pkt.KeyframeCount != nil {
			s.hostStage.keyframeCount = *pkt.KeyframeCount
		}
		if pkt.KeyframeAvgKB != nil {
			s.hostStage.keyframeAvgKB = *pkt.KeyframeAvgKB
		}
		if pkt.KeyframeMaxKB != nil {
			s.hostStage.keyframeMaxKB = *pkt.KeyframeMaxKB
		}
		s.modeMu.Unlock()
		if pkt.AV1Overloaded {
			s.noteAV1Overload(s.VideoOwner(), av1HostOverloaded)
		}
		return
	}
	if pkt.Type == "stream.state" {
		// Only a matching host acknowledgement can establish an encoder
		// fallback. A delayed frame from before a preferences change cannot.
		if pkt.AV1Fallback && pkt.Error == "" && pkt.Pipeline != "" && !s.fixedShare.Load() && s.routed() == s &&
			(s.candidateFor == "" || s.promotedDirect.Load()) {
			s.av1.failure.CompareAndSwap(0, av1HostFallback)
		}
		s.canSendCAD.Store(pkt.CanSendCAD && strings.EqualFold(pkt.OS, "windows"))
		if pkt.OS != "" {
			deviceOS := strings.ToLower(strings.TrimSpace(pkt.OS))
			s.modeMu.Lock()
			s.remoteOS = deviceOS
			s.modeMu.Unlock()
			if IsMobileShare(deviceOS) && !s.fixedShare.Swap(true) {
				s.chroma444.Store(false)
				s.SetViewOnly(true)
			}
		}
		if pkt.CursorUnavailable && pkt.Pipeline != "" && pkt.Error == "" && !s.fixedShare.Load() && s.remoteCursor.CompareAndSwap(true, false) {
			if s.cb.OnRemoteCursorUnavailable != nil {
				s.cb.OnRemoteCursorUnavailable()
			}
			s.notifyTransientStatus(Localized("编码器不支持远程光标，已恢复本地指针", "Remote cursor unavailable. Using the local pointer."), 3*time.Second)
		}
		// A relay can deliver its initial 4:2:0 pipeline before receiving
		// our preferences. Only the matching request can confirm a fallback.
		if pkt.Pipeline != "" && pkt.Error == "" && !s.fixedShare.Load() && pkt.Requested444 == s.chroma444.Load() {
			if pkt.Requested444 && !pkt.Chroma444 && s.chroma444.CompareAndSwap(true, false) {
				// Drop the temporary AVC constraint on variable-codec
				// transports, without altering the user's stored preference.
				if s.routed() == s && (s.candidateFor == "" || s.promotedDirect.Load()) && s.getMode() != "p2p" {
					s.applyStreamPrefs("", 0, false)
				}
				s.notifyTransientStatus(Localized("当前串流不支持 4:4:4，已回退到 4:2:0", "4:4:4 unavailable on this stream. Switched to 4:2:0"), 3*time.Second)
			}
			if s.cb.OnChroma444 != nil {
				s.cb.OnChroma444(pkt.Requested444, pkt.Chroma444)
			}
		}
		w := &s.attempt.Load().watch
		w.mu.Lock()
		w.demandOnly = strings.Contains(pkt.Pipeline, "ddagrab")
		w.idleRefresh = strings.HasPrefix(pkt.Pipeline, "ScreenCaptureKit + VideoToolbox")
		w.failed = pkt.Error != ""
		if w.failed {
			w.presented = false
		}
		w.mu.Unlock()
		if pkt.Error != "" && s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("被控端采集异常: ", "Host capture error: ") + pkt.Error)
		}
		s.modeMu.Lock()
		s.pipeline = pkt.Pipeline
		s.hostTargetKbps, s.hostEncoderKbps = pkt.TargetKbps, pkt.EncoderKbps
		s.hostFPS = pkt.FPS
		if pkt.FPS == 0 {
			s.hostAudioFailed = false
			s.hostSendKbps = -1
			s.hostStage = hostStageMetrics{}
		}
		s.modeMu.Unlock()
		s.configureMouse()
		if s.cb.OnStreamState != nil {
			s.cb.OnStreamState(pkt.Quality, pkt.FPS, pkt.Bitrate, pkt.Pipeline)
		}
		return
	}
	if pkt.Type == "displays.list" {
		name := ""
		maxHz := 0
		main, known := false, false
		s.nextDisplay.Store(0)
		tabs := make([]DisplayTab, 0, len(pkt.Displays))
		for i, d := range pkt.Displays {
			label := d.Name
			if d.NameEN != "" {
				label = Localized(d.Name, d.NameEN)
			}
			tabs = append(tabs, DisplayTab{
				ID: d.ID, Name: label, NameEN: d.NameEN, Width: d.Width, Height: d.Height,
				RefreshRate: d.RefreshRate, Main: d.IsMain, Virtual: d.IsVirtual, Managed: d.Managed,
				Removable: d.Removable, Modes: d.Modes, Active: d.ID == pkt.ActiveID,
			})
			if d.ID == pkt.ActiveID {
				known = true
				main = d.IsMain && !d.Managed
				name = label
				maxHz = d.RefreshRate
				if len(pkt.Displays) > 1 {
					s.nextDisplay.Store(pkt.Displays[(i+1)%len(pkt.Displays)].ID)
				}
			}
		}
		s.mainDisplay.Store(main)
		s.activeDisplayKnown.Store(known)
		SetNativeMaxFPS(maxHz)
		if s.cb.OnDisplays != nil {
			s.cb.OnDisplays(tabs)
		}
		if s.cb.OnDisplay != nil {
			s.cb.OnDisplay(name)
		}
		return
	}
	if pkt.Type == "clipboard.text" {
		if s.effectiveClipboard() != clipOff && s.cb.OnClipboard != nil && pkt.Text != "" && !strings.ContainsRune(pkt.Text, 0) {
			s.cb.OnClipboard(pkt.Text)
		}
		return
	}
	if pkt.Type == "clipboard.image.start" {
		if s.clipboardImages() {
			s.clipImgAsm.Start(pkt.ID, pkt.Hash, pkt.Size, pkt.Chunks)
		}
		return
	}
	if pkt.Type == "clipboard.image.chunk" {
		if s.clipboardImages() {
			if pngBytes, _, done := s.clipImgAsm.Add(pkt.ID, pkt.Index, pkt.Data); done && s.cb.OnClipboardImage != nil {
				s.cb.OnClipboardImage(pngBytes)
			}
		}
		return
	}
	if pkt.Type == "cursor.shape" && pkt.Shape != "" {
		if s.cb.OnCursorShape != nil {
			s.cb.OnCursorShape(pkt.Shape)
		}
		return
	}
	if pkt.Type == "video.rotation" {
		if s.cb.OnVideoRotation != nil {
			s.cb.OnVideoRotation(pkt.Degrees)
		}
		return
	}
	if pkt.Type == "host.status" && pkt.Status == "ok" && pkt.ErrorCode == "h265_fallback" {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("H.265 编码未启用，已回退: ", "H.265 unavailable. Using fallback: ") + pkt.Error)
		}
		return
	}
	if pkt.Type == "file.probe.res" || pkt.Type == "file.ack" {
		upload := s.upload.Load()
		if upload == nil || upload.id != pkt.ID {
			return
		}
		if pkt.Type == "file.probe.res" {
			select {
			case upload.offset <- pkt.Offset:
			default:
			}
		} else if pkt.OK {
			upload.finish(pkt.Path, nil)
		} else {
			msg := Localized("文件传输失败", "Transfer failed")
			if pkt.Error != "" {
				msg += ": " + pkt.Error
			}
			upload.finish("", errors.New(msg))
		}
		return
	}
	if pkt.Type == "host.status" && pkt.Status == "error" && pkt.Error != "" {
		if (pkt.Error == "av1_unavailable" || pkt.Error == "hevc_unavailable") && !s.fixedScreenShare() && !s.preferH264.Load() {
			if s.routed() == s {
				if pkt.Error == "av1_unavailable" {
					s.rejectAV1(av1HostFallback)
				} else {
					s.PreferH264()
				}
			}
			return
		}
		if s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("被控端采集异常: ", "Host capture error: ") + pkt.Error)
		}
	}
}

// IsMobileShare recognizes mobile OS names with optional versions, such as
// Android 14. These hosts share a single view-only encoder among all viewers.
