package viewer

import (
	"context"
	"fmt"
	"maps"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/recovery"
)

func (s *Session) SendStreamPrefs(quality string, fpsCap int) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if active := s.routed(); active != s {
		active.SendStreamPrefs(quality, fpsCap)
		return
	}
	s.applyStreamPrefs(quality, fpsCap, true)
}

func (s *Session) changeNativeStreamPrefs(quality string, fpsCap int) {
	if s.fixedScreenShare() {
		return
	}
	s.SendStreamPrefs(quality, fpsCap)
	patch := make(map[string]any, 2)
	if quality != "" {
		patch["quality"] = quality
	}
	if fpsCap > 0 {
		patch["fpsCap"] = fpsCap
	}
	s.saveNativePreferences(patch)
}

// A native menu action must never wait for the desktop IPC server. Use one
// writer only while changes are queued, merging rapid edits in input order.
type nativePreferenceWrites struct {
	mu      sync.Mutex
	pending map[string]any
	done    chan struct{}
}

func (s *Session) saveNativePreferences(patch map[string]any) {
	if len(patch) == 0 || os.Getenv("XDESK_TAURI_IPC") == "" || os.Getenv("XDESK_TAURI_IPC_TOKEN") == "" {
		return
	}
	w := &s.preferenceWrites
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == nil {
		w.pending = maps.Clone(patch)
	} else {
		maps.Copy(w.pending, patch)
	}
	if w.done == nil {
		w.done = make(chan struct{})
		go s.writeNativePreferences()
	}
}

func (s *Session) writeNativePreferences() {
	w := &s.preferenceWrites
	for {
		w.mu.Lock()
		patch := w.pending
		if patch == nil {
			close(w.done)
			w.done = nil
			w.mu.Unlock()
			return
		}
		w.pending = nil
		w.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		response, err := desktopRequest(ctx, "/viewer-preferences", map[string]any{
			"id": s.cfg.DeviceID, "scope": os.Getenv("XDESK_VIEWER_ACCOUNT_SCOPE"), "stream": patch,
		})
		if err == nil {
			_ = response.Body.Close()
		}
		cancel()
		if err != nil || response.StatusCode != 200 {
			s.lifecycleMu.Lock()
			sessionCtx := s.ctx
			s.lifecycleMu.Unlock()
			if sessionCtx != nil && sessionCtx.Err() == nil {
				s.notifyTransientStatus(Localized("本次设置已应用，未保存到设备", "Settings applied for this session only"), 3*time.Second)
			}
		}
	}
}

func (w *nativePreferenceWrites) drain() {
	w.mu.Lock()
	done := w.done
	w.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(600 * time.Millisecond):
		}
	}
}

func (s *Session) changeNativeChroma444(on bool) {
	if s.fixedScreenShare() {
		return
	}
	s.SetChroma444(on)
	chroma := "420"
	if on {
		chroma = "444"
	}
	s.saveNativePreferences(map[string]any{"chroma": chroma})
}

func (s *Session) applyStreamPrefs(quality string, fpsCap int, updateCeiling bool) {
	s.prefsMu.Lock()
	changed := quality != "" && quality != s.quality || fpsCap > 0 && fpsCap != s.fpsCap
	if quality != "" {
		s.quality = quality
		if updateCeiling {
			s.ceilingQuality = quality
			s.abrBadStreak = 0
			s.abrGoodStreak = 0
			s.abrLastSwitch = time.Now()
		}
	}
	if fpsCap > 0 {
		s.fpsCap = fpsCap
	}
	q := s.quality
	fps := s.fpsCap
	s.prefsMu.Unlock()
	codec := s.preferredCodec()

	mode := s.getMode()
	s.configureMouse()
	if updateCeiling && changed {
		s.av1.constrained.Store(false)
		if mode == "p2p" && s.usesAutomaticCodec() && !s.autoAV1Candidate() {
			s.modeMu.RLock()
			av1 := s.activeCodec == "AV1"
			s.modeMu.RUnlock()
			if av1 {
				s.renegotiateVideo()
				return
			}
		}
	}
	if updateCeiling && s.maybeProbeAV1(true) {
		return
	}
	s.sendControlPacket(s.videoPreferences(q, fps, codec, mode))
	if !updateCeiling {
		s.maybeProbeAV1(false)
	}
}

func (s *Session) videoPreferences(q string, fps int, codec, mode string) map[string]any {
	bitrate := stream.PresetBitrate(q)
	if mode == "ws-relay" || s.preferredTransport() == "turn" {
		if capKbps := stream.RelayBitrateCap(q); capKbps > 0 && (bitrate == 0 || capKbps < bitrate) {
			bitrate = capKbps
		}
	}
	limit := s.cfg.VideoLimitKbps
	if limit > 0 {
		limit = max(1200, min(50000, limit))
		if bitrate == 0 || limit < bitrate {
			bitrate = limit
		}
	}
	fields := map[string]any{
		"type":             "stream.prefs",
		"quality":          q,
		"fps_cap":          fps,
		"bitrate_kbps":     bitrate,
		"video_limit_kbps": limit,
		"audio_enabled":    s.audio.on(),
		"abr_enabled":      s.cfg.ABREnabled,
		"remote_cursor":    s.remoteCursor.Load() || s.ViewOnly(),
	}
	s.addCodecPrefs(fields, codec, mode)
	return fields
}

// Caller holds modeMu. Outgoing pings must not keep the last reply fresh.
func (s *Session) recentRTT(now time.Time) int64 {
	if s.lastPongAt.IsZero() || now.Sub(s.lastPongAt) >= 3*time.Second {
		return -1
	}
	return s.lastRTTMs
}

// The HUD may continue displaying the last RTT. A feedback controller must
// never mistake the same reply for consecutive healthy network samples.
// Caller holds modeMu.
func (s *Session) nextRTT(now time.Time, after *time.Time) int64 {
	if !s.lastPongAt.After(*after) {
		return -1
	}
	*after = s.lastPongAt
	return s.recentRTT(now)
}

func (s *Session) pingTransport() time.Time {
	if s.hidden.Load() {
		return time.Time{}
	}
	s.modeMu.Lock()
	now := time.Now()
	// An initial relay frame and the first stats tick can coincide.
	if s.pingAt.After(s.lastPongAt) && now.Sub(s.pingAt) < 500*time.Millisecond {
		s.modeMu.Unlock()
		return time.Time{}
	}
	s.pingAt = now
	s.pingSequence++
	sequence := s.pingSequence
	s.modeMu.Unlock()
	// Hosts echo ts as an opaque value. Only the local monotonic clock measures RTT.
	if !s.sendControlPacket(map[string]any{"type": "relay.ping", "ts": sequence}) {
		s.modeMu.Lock()
		if s.pingSequence == sequence && s.pingAt.After(s.lastPongAt) {
			s.pingAt = time.Time{}
		}
		s.modeMu.Unlock()
		return time.Time{}
	}
	return now
}

// evaluateABR reports 1Hz lightweight telemetry to the Host single-loop ABR controller
// instead of switching discrete quality tiers on the client (which causes encoder restarts).
func (s *Session) evaluateABR(rttMs int64, droppedDelta int64, _ time.Time) {
	if !s.cfg.ABREnabled || !s.connected.Load() || s.fixedShare.Load() || s.hidden.Load() || s.routed() != s {
		return
	}
	if rttMs < 0 && droppedDelta == 0 {
		return
	}
	s.sendControlPacket(map[string]any{
		"type":          "abr.telemetry",
		"rtt_ms":        rttMs,
		"dropped_delta": droppedDelta,
	})
}

func (s *Session) statsLoop() {
	var prevDropped int64
	var prevAttempt *attempt
	var lastFeedback time.Time
	var feedback av1Feedback
	last := time.Now()
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-t.C:
			dt := now.Sub(last).Seconds()
			last = now
			s.watchVideo(now)
			if traceRecovery {
				if a := s.attempt.Load(); a != nil {
					a.logRecovery(now)
				}
			}
			if dt <= 0 {
				continue
			}
			owner := s.VideoOwner()
			s.audio.bytes.Swap(0)
			_, _ = s.audio.received.Swap(0), s.audio.missing.Swap(0)
			if !s.gotFirstFrame.Load() || owner.source != s {
				feedback = av1Feedback{}
				s.frameCounter.Swap(0)
				s.byteCounter.Swap(0)
				continue
			}
			shown := owner.attempt.watch.takePresented()
			late := owner.attempt.lateAV1.Swap(0)
			decodeDrops := owner.attempt.decoderDrops.Swap(0)
			frames := s.frameCounter.Swap(0)
			bytes := s.byteCounter.Swap(0)
			// Transport keepalives are independent of HUD pings. Drain the
			// background sample so it cannot bias ABR or AV1 on restore.
			if s.hidden.Load() {
				feedback = av1Feedback{}
				prevDropped, prevAttempt = s.droppedFrames.Load(), owner.attempt
				lastFeedback = now
				continue
			}
			kbps := float64(bytes*8) / dt / 1000
			rate := fmt.Sprintf("%.1f kbps", kbps)
			if kbps >= 1000 {
				rate = fmt.Sprintf("%.2f Mbps", kbps/1000)
			}
			s.modeMu.RLock()
			mode := s.transportMode
			remoteIP := s.remoteIP
			codec := s.activeCodec
			audioFailed, rttMs := s.hostAudioFailed, s.recentRTT(now)
			feedbackRTT := s.nextRTT(now, &lastFeedback)
			hostRate, target, sent := s.hostRate, s.hostTargetKbps, s.hostSendKbps
			s.modeMu.RUnlock()

			modeID, modeLabel := "direct", Localized("直连", "Direct")
			directICE := false
			switch mode {
			case "quic":
				if ip := net.ParseIP(remoteIP); ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
					modeID, modeLabel = "lan", Localized("局域网直连", "Direct LAN")
				} else {
					modeID, modeLabel = "p2p", Localized("P2P 直连", "Direct P2P")
				}
			case "p2p":
				modeID, modeLabel = "p2p", Localized("P2P 直连", "Direct P2P")
				s.pcMu.Lock()
				pc := s.pc
				s.pcMu.Unlock()
				if pc != nil && pc.SCTP() != nil && pc.SCTP().Transport() != nil && pc.SCTP().Transport().ICETransport() != nil {
					if pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair(); err == nil && pair != nil && pair.Remote != nil {
						if pair.Local != nil && pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
							modeID, modeLabel = "turn", Localized("TURN 中转", "TURN relay")
						} else if pair.Local != nil {
							directICE = true
							if pair.Local.Typ == webrtc.ICECandidateTypeHost && pair.Remote.Typ == webrtc.ICECandidateTypeHost {
								modeID, modeLabel = "lan", Localized("局域网直连", "Direct LAN")
							}
						}
						if pair.Remote.Address != "" {
							remoteIP = pair.Remote.Address
						}
					}
				}
			case "ws-relay":
				modeID, modeLabel = "ws-relay", Localized("WS 中转", "WS relay")
				remoteIP = ""
				s.probeNativeDirect(now)
			}
			if current := s.attempt.Load(); current != prevAttempt {
				prevDropped, prevAttempt = 0, current
			}
			curDropped := s.droppedFrames.Load()
			droppedDelta := curDropped - prevDropped
			if droppedDelta < 0 {
				droppedDelta = 0
			}
			prevDropped = curDropped
			s.evaluateABR(feedbackRTT, droppedDelta, now)
			if dt >= 0.6 && dt <= 1.5 {
				s.observeAV1(&feedback, av1Sample{
					owner: owner, mode: mode, codec: codec, rtt: feedbackRTT,
					received: int(frames), shown: shown, dropped: int(decodeDrops), late: int(late),
					host: hostRate, target: target, sentKbps: sent, receivedKbps: int(kbps),
				}, now)
			} else {
				feedback = av1Feedback{}
			}

			s.modeMu.Lock()
			iceChanged := s.directICE != directICE && s.attempt.Load() == owner.attempt
			if iceChanged {
				s.directICE = directICE
			}
			s.lastFPS = int(float64(frames)/dt + 0.5)
			s.lastBitrateKbps = int(kbps + 0.5)
			s.lastModeID, s.lastModeLabel = modeID, modeLabel
			s.fpsHistory = append(s.fpsHistory, s.lastFPS)
			if len(s.fpsHistory) > 30 {
				s.fpsHistory = s.fpsHistory[len(s.fpsHistory)-30:]
			}
			rttSample := -1
			if rttMs >= 0 {
				rttSample = int(rttMs)
			}
			s.rttHistory = append(s.rttHistory, rttSample)
			if len(s.rttHistory) > 30 {
				s.rttHistory = s.rttHistory[len(s.rttHistory)-30:]
			}
			s.modeMu.Unlock()
			if iceChanged {
				s.configureMouse()
			}
			s.pingTransport()
			if s.cb.OnStats != nil {
				statsLine := modeLabel
				if remoteIP != "" {
					statsLine += " " + remoteIP
				}
				if rttMs >= 0 {
					statsLine += fmt.Sprintf(" · RTT %d ms", rttMs)
				}
				statsLine += fmt.Sprintf(" · %.0f FPS · %s", float64(frames)/dt, rate)
				if codec != "" {
					statsLine += " · " + codec
				}
				if dropped := s.droppedFrames.Load(); dropped > 0 {
					statsLine += fmt.Sprintf(Localized(" · 丢帧:%d", " · Dropped: %d"), dropped)
				}
				if audioFailed {
					statsLine += Localized(" · 远端音频不可用", " · Remote audio unavailable")
				} else if !s.audio.on() {
					statsLine += Localized(" · 静音", " · Muted")
				}
				statsLine += fmt.Sprintf(" · %.1f MiB", float64(s.mediaBytes.Load())/(1<<20))
				s.cb.OnStats(statsLine)
			}
		}
	}
}

func (s *Session) resetRouteMetrics() {
	s.modeMu.Lock()
	s.transportMode = "p2p"
	s.remoteIP = ""
	s.activeCodec = ""
	s.hdr10Active.Store(false)
	s.codecRejected.Store(false)
	s.hostAudioFailed, s.pipeline = false, ""
	s.hostTargetKbps, s.hostEncoderKbps, s.hostSendKbps = 0, 0, -1
	s.hostStage = hostStageMetrics{}
	s.hostFPS, s.directICE = 0, false
	s.hostRate = av1HostRate{}
	s.lastPongAt = time.Time{}
	s.lastFPS, s.lastBitrateKbps = -1, -1
	s.fpsHistory, s.rttHistory = nil, nil
	s.lastModeLabel, s.lastModeID = "", ""
	s.lastRTTMs = -1
	s.pingAt = time.Time{}
	s.gapBudget = recovery.GapBudget{}
	s.wsRelaySince = time.Time{}
	s.modeMu.Unlock()
}
