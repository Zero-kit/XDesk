package hostagent

import (
	"encoding/json"

	"xdesk/server/internal/stream"

	"xdesk/server/internal/hostagent/adaptation"
)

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
	newFPS := ps.targetFPS
	if pkt.FPSCap > 0 {
		newFPS = min(144, max(15, pkt.FPSCap))
	}
	// Resolve the refresh rate before changing any preferences. A display
	// switch can replace the capture while a system query is in flight.
	fpsEffectivelyChanged := newFPS != ps.targetFPS
	var queried bool
	var displayID uint32
	var generation chan struct{}
	var hz int
	for fpsEffectivelyChanged && ps.applied.FPS > 0 {
		if ps.background {
			fpsEffectivelyChanged = ps.applied.FPS != backgroundFPS
			break
		}
		if queried && displayID == ps.activeDisplayID && generation == ps.capDone {
			fpsEffectivelyChanged = captureFPS(newFPS, hz) != ps.applied.FPS
			break
		}
		displayID, generation = ps.activeDisplayID, ps.capDone
		ps.capLock.Unlock()
		hz = displayRefreshRate(displayID)
		queried = true
		ps.capLock.Lock()
		fpsEffectivelyChanged = newFPS != ps.targetFPS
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
			limit := min(50000, max(adaptation.FloorKbps, pkt.VideoLimitKbps))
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
			ps.abr.SetCeilingFrom(newBitrate, startKbps)
		}
		if pkt.ABREnabled != nil {
			_, restoreBitrate = ps.abr.SetEnabled(*pkt.ABREnabled)
		}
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
		if ps.abr != nil && (restoreBitrate || newBitrate >= adaptation.FloorKbps) {
			ps.applied.Bitrate = ps.abr.Current()
		}
		sendLatestBitrate(ps.bitrateCh, ps.applied.Bitrate)
		ps.capLock.Unlock()
		a.publishCaptureState(ps, nil)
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
		ps.capLock.Unlock()
		return true
	}
	ps.capLock.Unlock()
	a.publishCaptureState(ps, nil)
	return false
}

func displayRefreshRate(id uint32) int {
	if id == 0 {
		return PrimaryRefreshRate()
	}
	for _, display := range ListDisplays() {
		if display.ID == id {
			return display.RefreshRate
		}
	}
	return 0
}
