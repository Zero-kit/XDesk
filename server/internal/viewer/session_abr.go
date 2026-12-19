package viewer

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/pion/stun/v3"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/stream"
)

func (s *Session) SendStreamPrefs(quality string, fpsCap int) {
	s.applyStreamPrefs(quality, fpsCap, true)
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
	if s.getMode() == "ws-relay" || strings.EqualFold(strings.TrimSpace(s.cfg.TransportMode), "turn") {
		if capKbps := stream.RelayBitrateCap(q); capKbps > 0 && (bitrate == 0 || capKbps < bitrate) {
			bitrate = capKbps
		}
	}
	if bitrate == 0 && fps <= 0 {
		s.sendAudioPrefs()
		return
	}
	s.sendControlPacket(map[string]any{
		"type":          "stream.prefs",
		"quality":       q,
		"fps_cap":       fps,
		"bitrate_kbps":  bitrate,
		"audio_enabled": s.audio.on(),
	})
}

func (s *Session) evaluateABR(rttMs int64, droppedDelta int64, now time.Time) {
	if !s.cfg.ABREnabled || !s.connected.Load() {
		return
	}
	order := []string{"eco", "balanced", "original"}
	indexOf := func(q string) int {
		for i, v := range order {
			if v == q {
				return i
			}
		}
		return -1
	}
	isBad := droppedDelta >= 2 || (rttMs >= 140)
	isGood := droppedDelta == 0 && rttMs >= 0 && rttMs <= 70

	s.prefsMu.Lock()
	if isBad {
		s.abrBadStreak++
		s.abrGoodStreak = 0
	} else if isGood {
		s.abrGoodStreak++
		s.abrBadStreak = 0
	} else {
		s.abrBadStreak = 0
		s.abrGoodStreak = 0
	}
	curIdx := indexOf(s.quality)
	ceilIdx := indexOf(s.ceilingQuality)
	nextQ := ""
	if curIdx > 0 && s.abrBadStreak >= 2 && (s.abrLastSwitch.IsZero() || now.Sub(s.abrLastSwitch) >= 12*time.Second) {
		nextQ = order[curIdx-1]
		s.abrBadStreak = 0
		s.abrGoodStreak = 0
		s.abrLastSwitch = now
	} else if curIdx >= 0 && curIdx < ceilIdx && s.abrGoodStreak >= 12 && (s.abrLastSwitch.IsZero() || now.Sub(s.abrLastSwitch) >= 25*time.Second) {
		nextQ = order[curIdx+1]
		s.abrBadStreak = 0
		s.abrGoodStreak = 0
		s.abrLastSwitch = now
	}
	s.prefsMu.Unlock()

	if nextQ != "" {
		s.applyStreamPrefs(nextQ, 0, false)
	}
}

func (s *Session) statsLoop() {
	var total uint64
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
			if dt <= 0 {
				continue
			}
			if !s.gotFirstFrame.Load() {
				total += uint64(s.byteCounter.Swap(0)) + s.audio.bytes.Swap(0)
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
			rates, pipeline, rtt, rttMs := s.hostRates, s.pipeline, s.rtt, s.lastRTTMs
			s.modeMu.RUnlock()

			modeLabel := "直连"
			switch mode {
			case "quic":
				if ip := net.ParseIP(remoteIP); ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
					modeLabel = "局域网直连"
				} else {
					modeLabel = "P2P 直连"
				}
			case "p2p":
				modeLabel = "P2P 直连"
				s.pcMu.Lock()
				pc := s.pc
				s.pcMu.Unlock()
				if pc != nil && pc.SCTP() != nil && pc.SCTP().Transport() != nil && pc.SCTP().Transport().ICETransport() != nil {
					if pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair(); err == nil && pair != nil && pair.Remote != nil {
						if pair.Local != nil && pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
							modeLabel = "TURN 中转"
						} else if pair.Local != nil && pair.Local.Typ == webrtc.ICECandidateTypeHost && pair.Remote.Typ == webrtc.ICECandidateTypeHost {
							modeLabel = "局域网直连"
						}
						if pair.Remote.Address != "" {
							remoteIP = pair.Remote.Address
						}
					}
				}
			case "ws-relay":
				modeLabel = "WS 中转"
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

			audioBytes := s.audio.bytes.Swap(0)
			_, _ = s.audio.received.Swap(0), s.audio.missing.Swap(0)
			s.modeMu.Lock()
			s.lastFPS = int(float64(frames)/dt + 0.5)
			s.lastBitrateKbps = int(kbps + 0.5)
			s.lastModeLabel = modeLabel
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
			if !s.pingAt.IsZero() && now.Sub(s.pingAt) > 3*time.Second {
				s.rtt = ""
				s.lastRTTMs = -1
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
				statsLine += rtt
				statsLine += fmt.Sprintf(" · %.0f FPS · %s", float64(frames)/dt, rate)
				if codec != "" {
					statsLine += " · " + codec
				}
				if dropped := s.droppedFrames.Load(); dropped > 0 {
					statsLine += fmt.Sprintf(" · 丢帧:%d", dropped)
				}
				if strings.Contains(rates, "远端音频不可用") {
					statsLine += " · 远端音频不可用"
				} else if !s.audio.on() {
					statsLine += " · 静音"
				}
				_ = pipeline
				_ = audioBytes
				_ = total
				s.cb.OnStats(statsLine)
			}
		}
	}
}

func (s *Session) maybeProbeDirectUpgrade(now time.Time) {
	s.prefsMu.Lock()
	pref := strings.ToLower(strings.TrimSpace(s.cfg.TransportMode))
	s.prefsMu.Unlock()
	if pref != "" && pref != "auto" {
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
		if ok {
			s.directProbeFails = 0
		} else {
			s.directProbeFails++
		}
		stillRelay := s.transportMode == "ws-relay"
		s.modeMu.Unlock()
		if ok && stillRelay && s.live(a) {
			s.reconnectAttempt(a, "检测到直连网络恢复，正在切回直连...")
		}
	}()
}

func (s *Session) probeUDPReachable() bool {
	servers := s.fetchICEServers()
	var target string
	for _, srv := range servers {
		for _, u := range srv.URLs {
			low := strings.ToLower(strings.TrimSpace(u))
			if strings.HasPrefix(low, "stun:") {
				hp := u[5:]
				if idx := strings.Index(hp, "?"); idx >= 0 {
					hp = hp[:idx]
				}
				if hp != "" {
					target = hp
					break
				}
			}
		}
		if target != "" {
			break
		}
	}
	if target == "" {
		return false
	}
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
