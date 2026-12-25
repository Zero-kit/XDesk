package viewer

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/pion/stun/v3"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/stream"
)

func (s *Session) SendStreamPrefs(quality string, fpsCap int) {
	if active := s.routed(); active != s {
		active.SendStreamPrefs(quality, fpsCap)
		return
	}
	s.applyStreamPrefs(quality, fpsCap, true)
}

func (s *Session) changeNativeStreamPrefs(quality string, fpsCap int) {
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

func (s *Session) saveNativePreferences(patch map[string]any) {
	if len(patch) == 0 || os.Getenv("XDESK_TAURI_IPC") == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if response, err := desktopRequest(ctx, "/viewer-preferences", map[string]any{
		"id": s.cfg.DeviceID, "scope": os.Getenv("XDESK_VIEWER_ACCOUNT_SCOPE"), "stream": patch,
	}); err == nil {
		_ = response.Body.Close()
	}
}

func (s *Session) changeNativeChroma444(on bool) {
	s.SetChroma444(on)
	chroma := "420"
	if on {
		chroma = "444"
	}
	s.saveNativePreferences(map[string]any{"chroma": chroma})
}

func (s *Session) applyStreamPrefs(quality string, fpsCap int, updateCeiling bool) {
	s.prefsMu.Lock()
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

	bitrate := stream.PresetBitrate(q)
	if s.getMode() == "ws-relay" || s.preferredTransport() == "turn" {
		if capKbps := stream.RelayBitrateCap(q); capKbps > 0 && (bitrate == 0 || capKbps < bitrate) {
			bitrate = capKbps
		}
	}
	if bitrate == 0 && fps <= 0 {
		s.sendAudioPrefs()
		return
	}
	codec := strings.TrimSpace(s.cfg.Codec)
	if s.preferH264.Load() {
		codec = "h264"
	}
	s.sendControlPacket(map[string]any{
		"type":          "stream.prefs",
		"quality":       q,
		"fps_cap":       fps,
		"bitrate_kbps":  bitrate,
		"audio_enabled": s.audio.on(),
		"abr_enabled":   s.cfg.ABREnabled,
		"remote_cursor": s.remoteCursor.Load() || s.ViewOnly(),
		"chroma_444":    s.chroma444.Load(),
		"ws_hevc":       !s.preferH264.Load() && !s.chroma444.Load(),
		"codec":         codec,
	})
}

// Caller holds modeMu. Outgoing pings must not keep the last reply fresh.
func (s *Session) recentRTT(now time.Time) int64 {
	if s.lastPongAt.IsZero() || now.Sub(s.lastPongAt) >= 3*time.Second {
		return -1
	}
	return s.lastRTTMs
}

// evaluateABR reports 1Hz lightweight telemetry to the Host single-loop ABR controller
// instead of switching discrete quality tiers on the client (which causes encoder restarts).
func (s *Session) evaluateABR(rttMs int64, droppedDelta int64, _ time.Time) {
	if !s.cfg.ABREnabled || !s.connected.Load() {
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
			if !s.gotFirstFrame.Load() {
				s.byteCounter.Swap(0)
				s.audio.bytes.Swap(0)
				continue
			}
			frames := s.frameCounter.Swap(0)
			bytes := s.byteCounter.Swap(0)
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
			s.modeMu.RUnlock()

			modeID, modeLabel := "direct", Localized("直连", "Direct")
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
						} else if pair.Local != nil && pair.Local.Typ == webrtc.ICECandidateTypeHost && pair.Remote.Typ == webrtc.ICECandidateTypeHost {
							modeID, modeLabel = "lan", Localized("局域网直连", "Direct LAN")
						}
						if pair.Remote.Address != "" {
							remoteIP = pair.Remote.Address
						}
					}
				}
			case "ws-relay":
				modeID, modeLabel = "ws-relay", Localized("WS 中转", "WS relay")
				remoteIP = ""
				s.maybeProbeDirectUpgrade(now)
			}
			curDropped := s.droppedFrames.Load()
			droppedDelta := curDropped - prevDropped
			if droppedDelta < 0 {
				droppedDelta = 0
			}
			prevDropped = curDropped
			s.evaluateABR(rttMs, droppedDelta, now)

			s.audio.bytes.Swap(0)
			_, _ = s.audio.received.Swap(0), s.audio.missing.Swap(0)
			s.modeMu.Lock()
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
			s.pingAt = time.Now()
			stamp := s.pingAt.UnixMilli()
			s.modeMu.Unlock()
			s.sendControlPacket(map[string]any{"type": "relay.ping", "ts": stamp})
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
				s.cb.OnStats(statsLine)
			}
		}
	}
}

func (s *Session) maybeProbeDirectUpgrade(now time.Time) {
	pref := s.preferredTransport()
	if pref != "" && pref != "auto" {
		return
	}
	if s.handover != nil {
		s.probeNativeDirect(now)
		return
	}
	if lastIn := s.lastInputUnixMs.Load(); lastIn > 0 && now.UnixMilli()-lastIn < 4000 {
		return
	}

	s.modeMu.Lock()
	since := s.wsRelaySince
	lastProbe := s.lastDirectProbe
	fails := s.directProbeFails
	s.modeMu.Unlock()
	if since.IsZero() {
		return
	}

	interval := 60 * time.Second
	if fails == 1 {
		interval = 180 * time.Second
	} else if fails >= 2 {
		interval = 600 * time.Second
	}
	ref := since
	if !lastProbe.IsZero() && lastProbe.After(ref) {
		ref = lastProbe
	}
	if now.Sub(ref) < interval {
		return
	}
	if !s.probingDirect.CompareAndSwap(false, true) {
		return
	}

	a := s.attempt.Load()
	go func() {
		defer s.probingDirect.Store(false)
		ok := s.probeUDPReachable()
		s.modeMu.Lock()
		s.lastDirectProbe = time.Now()
		// Increment backoff counter on every probe attempt; it only resets to 0
		// once QUIC or WebRTC P2P actually succeeds, preventing 60s reconnect loops
		// behind dual symmetric NATs where STUN responds but P2P still fails.
		s.directProbeFails++
		stillRelay := s.transportMode == "ws-relay"
		s.modeMu.Unlock()
		if ok && stillRelay && s.live(a) {
			s.reconnectAttempt(a, Localized("检测到直连网络恢复，正在切回直连...", "Direct link available. Switching back…"))
		}
	}()
}

func (s *Session) probeUDPReachable() bool {
	targets := iceconfig.STUNAddresses(s.fetchICEServers())
	if len(targets) == 0 {
		return false
	}
	target := targets[0]
	raddr, err := net.ResolveUDPAddr("udp4", target)
	if err != nil {
		return false
	}
	conn, err := net.DialUDP("udp4", nil, raddr)
	if err != nil {
		return false
	}
	defer conn.Close()
	msg, err := stun.Build(stun.TransactionID, stun.BindingRequest)
	if err != nil {
		return false
	}
	_ = conn.SetDeadline(time.Now().Add(400 * time.Millisecond))
	if _, err := conn.Write(msg.Raw); err != nil {
		return false
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil || n < 20 {
		return false
	}
	resp := &stun.Message{Raw: buf[:n]}
	return resp.Decode() == nil && resp.TransactionID == msg.TransactionID
}
