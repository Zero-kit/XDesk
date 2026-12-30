package viewer

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
	"xdesk/server/internal/relaywire"

	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/relayqueue"
)

func (s *Session) localCapabilities() stream.StreamCapabilities {
	return stream.StreamCapabilities{
		ProtocolVersion: stream.StreamProtocolVersion,
		PerFrameQUIC:    true,
		Chroma444Decode: true,
		HDR10Decode:     !s.cfg.HDR10Unavailable && !s.hdr10Rejected.Load(),
	}
}

func (s *Session) sendQUICOffer() {
	a := s.attempt.Load()
	token := a.token
	payload := map[string]any{
		"auth_token":     token,
		"opus_datagrams": s.cb.OnPCM != nil,
		"audio_enabled":  s.audio.On(),
		"capabilities":   s.localCapabilities(),
	}
	s.addCodecPrefs(payload, s.preferredCodec(), "quic")
	raw, _ := json.Marshal(payload)
	s.sendSignaling(signalingMsg{
		Type:         "quic.offer",
		To:           s.cfg.DeviceID,
		SessionID:    a.id,
		Payload:      raw,
		Candidate:    s.candidateFor != "",
		CandidateFor: s.candidateFor,
	})

	s.quicTimerMu.Lock()
	if s.quicTimer != nil {
		s.quicTimer.Stop()
	}
	s.quicTimer = time.AfterFunc(700*time.Millisecond, func() {
		if a.decided.CompareAndSwap(false, true) {
			log.Printf("[transport] session=%s QUIC answer timeout, trying WebRTC", a.id)
			s.fallbackToWebRTC(a)
		}
	})
	s.quicTimerMu.Unlock()
}

func (s *Session) fallbackToWebRTC(a *attempt) {
	a.rtcOnce.Do(func() {
		if !s.live(a) {
			return
		}
		s.clearQUICTimer()
		if s.ctx.Err() != nil || s.connected.Load() || s.getMode() == "quic" {
			return
		}
		if s.probeHDR10 && !s.hdr10Rejected.Load() {
			// WebRTC is SDR-only. Avoid a second capture and a range
			// downgrade while an HDR relay is delivering video.
			log.Printf("[transport] session=%s retaining HDR10 relay after QUIC probe", a.id)
			s.cancel()
			return
		}
		// QUIC and WS do not need ICE or a PeerConnection. A broken TURN
		// configuration must not prevent connecting via the signaling server.
		servers := s.fetchICEServers()
		if !s.live(a) {
			return
		}
		if err := s.initPeerConnection(a, servers); err != nil {
			s.startWSRelay(a)
			return
		}
		if err := s.sendOffer(a); err != nil {
			s.startWSRelay(a)
		}
	})
}

func (s *Session) handleQUICAnswer(a *attempt, payload json.RawMessage) {
	if !s.live(a) || !a.decided.CompareAndSwap(false, true) {
		return
	}
	s.clearQUICTimer()
	if s.ctx.Err() != nil || s.getMode() == "quic" {
		return
	}
	var ans struct {
		Endpoints    []string                  `json:"endpoints"`
		CertSHA256   string                    `json:"cert_sha256"`
		AuthToken    string                    `json:"auth_token"`
		Opus         bool                      `json:"opus_datagrams"`
		Capabilities stream.StreamCapabilities `json:"capabilities"`
	}
	if json.Unmarshal(payload, &ans) != nil || len(ans.Endpoints) == 0 || ans.CertSHA256 == "" || ans.AuthToken != a.token || (!ans.Opus && s.cb.OnPCM != nil) {
		log.Printf("[transport] session=%s unusable QUIC answer, trying WebRTC", a.id)
		s.fallbackToWebRTC(a)
		return
	}

	negotiated := stream.NegotiateCapabilities(s.localCapabilities(), ans.Capabilities)
	dialCtx, dialCancel := context.WithTimeout(s.ctx, 1200*time.Millisecond)
	cc, err := qstream.DialHappyEyeballsWithOptions(
		dialCtx,
		ans.Endpoints,
		ans.CertSHA256,
		ans.AuthToken,
		qstream.ClientOptions{PerFrameStream: negotiated.PerFrameQUIC},
		func(frame []byte, codec string, hdr10 bool) {
			if !s.live(a) {
				return
			}
			s.gotFirstFrame.Store(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frame)))
			s.mediaBytes.Add(uint64(len(frame)))
			s.modeMu.Lock()
			s.activeCodec = codec
			s.modeMu.Unlock()
			a.watch.packet(time.Now())
			if !s.cfg.WaitForPresentation {
				s.presented()
			}
			s.deliverVideo(frame, codec, hdr10)
		},
		func(seq uint16, p []byte) {
			if s.live(a) {
				s.mediaBytes.Add(uint64(len(p)))
				s.audio.Sequenced(seq, p)
			}
		},
		func(data []byte) {
			if !s.live(a) {
				return
			}
			s.rxCount.Add(1)
			s.handleControlTextFor(a, data)
		},
		func(err error) {
			if s.live(a) {
				log.Printf("[transport] session=%s QUIC media connection ended error_type=%T", a.id, err)
				if !s.gotFirstFrame.Load() {
					s.retryViaRelay.Store(true)
				}
			}
			s.reconnectAttempt(a, Localized("QUIC 连接已断开，正在自动重连...", "QUIC disconnected. Reconnecting…"))
		},
	)
	dialCancel()
	if err != nil {
		if s.live(a) {
			log.Printf("[transport] session=%s QUIC dial failed (%d endpoints), trying WebRTC", a.id, len(ans.Endpoints))
		}
		s.fallbackToWebRTC(a)
		return
	}
	bound := false
	defer func() {
		if !bound {
			s.quicMu.Lock()
			if s.quicClient == cc {
				s.quicClient = nil
			}
			s.quicMu.Unlock()
			cc.Close()
		}
	}()

	s.quicMu.Lock()
	if !s.live(a) {
		s.quicMu.Unlock()
		return
	}
	previous := s.quicClient
	s.quicClient = cc
	s.quicMu.Unlock()
	if previous != nil {
		previous.Close()
	}

	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		return
	}
	pc := s.detachPeerLocked()
	s.pcMu.Unlock()
	if pc != nil {
		_ = pc.Close()
	}
	s.modeMu.Lock()
	if !s.live(a) {
		s.modeMu.Unlock()
		return
	}
	s.transportMode = "quic"
	if addr := cc.RemoteAddr(); addr != "" {
		if host, _, err := net.SplitHostPort(addr); err == nil {
			s.remoteIP = host
		} else {
			s.remoteIP = addr
		}
	}
	s.connected.Store(true)
	bound = true
	s.modeMu.Unlock()
	a.watch.mu.Lock()
	a.watch.windowsQUIC = strings.EqualFold(s.cfg.DeviceOS, "windows")
	a.watch.mu.Unlock()
	a.watch.start(time.Now())
	if s.probeReady != nil {
		// A probe inherits the active capture. The host accepts stream
		// preferences only after stream.promote on the same channel.
		s.probeReady()
	} else {
		s.sendCurrentPrefs()
	}
}

func (s *Session) getMode() string {
	s.modeMu.RLock()
	defer s.modeMu.RUnlock()
	return s.transportMode
}

func (s *Session) preferredTransport() string {
	s.prefsMu.Lock()
	defer s.prefsMu.Unlock()
	return strings.ToLower(strings.TrimSpace(s.cfg.TransportMode))
}

// SetTransportMode updates the preferred transport mode ("auto", "turn", "ws-relay")
// and immediately reconnects the active session using the new mode.
func (s *Session) SetTransportMode(mode string) {
	norm := strings.ToLower(strings.TrimSpace(mode))
	switch norm {
	case "turn", "ws-relay":
	default:
		norm = "auto"
	}
	s.prefsMu.Lock()
	if s.cfg.TransportMode == norm {
		s.prefsMu.Unlock()
		return
	}
	s.cfg.TransportMode = norm
	s.prefsMu.Unlock()

	label := Localized("自动", "Auto")
	if norm == "turn" {
		label = Localized("TURN 中继", "TURN relay")
	} else if norm == "ws-relay" {
		label = Localized("WS 中转", "WS relay")
	}
	s.reconnectCurrentRoute(Localized("正在切换到 ", "Switching to ") + label + "...")
}

func (s *Session) startWSRelay(a *attempt) {
	if s.candidateFor != "" {
		s.reconnectAttempt(a, "")
		return
	}
	s.modeMu.Lock()
	if !s.live(a) || s.transportMode != "p2p" {
		s.modeMu.Unlock()
		return
	}
	a.watch.reset()
	s.transportMode = "ws-relay"
	s.wsRelaySince = time.Now()
	s.modeMu.Unlock()
	log.Printf("[transport] session=%s starting WS relay, preference=%s", a.id, s.preferredTransport())

	s.clearP2PTimer()
	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		return
	}
	pc := s.detachPeerLocked()
	s.connected.Store(false)
	s.gotFirstFrame.Store(false)
	s.pcMu.Unlock()
	s.stopRumble()
	if pc != nil {
		_ = pc.Close()
	}
	if !s.live(a) {
		return
	}
	s.audio.Reset()

	if s.cb.OnStatus != nil {
		switch s.preferredTransport() {
		case "ws-relay":
			s.cb.OnStatus(Localized("正在通过 WS 中转连接...", "Connecting via WS relay…"))
		case "turn":
			s.cb.OnStatus(Localized("TURN 中继未连通，已切换 WS 中转...", "TURN failed. Switched to WS relay…"))
		default:
			// Relay-first automatic mode hasn't tested direct paths yet.
			if s.handover != nil && !a.decided.Load() {
				s.cb.OnStatus(Localized("正在通过 WS 中转连接...", "Connecting via WS relay…"))
			} else {
				s.cb.OnStatus(Localized("P2P 受限，已切换 WS 中转...", "P2P unavailable. Switched to WS relay…"))
			}
		}
	}

	relayURL := stream.RelayURL(s.cfg.ServerURL, a.id, "controller")
	hdr := http.Header{"Authorization": {"Bearer " + s.cfg.Token}}

	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	conn, _, err := stream.WSDialerForURL(relayURL).DialContext(ctx, relayURL, hdr)
	cancel()
	if err != nil {
		s.reconnectAttempt(a, Localized("中继连接失败，正在自动重连...", "Relay failed. Reconnecting…"))
		return
	}

	// Start capture with the requested codec and dynamic range. The normal
	// control packet still synchronizes changes made during the handshake.
	var initial json.RawMessage
	initiallyHidden := s.hidden.Load()
	if !s.fixedShare.Load() {
		s.prefsMu.Lock()
		q, fps := s.quality, s.fpsCap
		s.prefsMu.Unlock()
		fields := s.videoPreferences(q, fps, s.preferredCodec(), "ws-relay")
		fields["hidden"] = initiallyHidden
		initial, _ = json.Marshal(fields)
	}
	s.sendSignaling(signalingMsg{
		Type:      "relay.request",
		Payload:   initial,
		To:        s.cfg.DeviceID,
		SessionID: a.id,
	})
	secure, err := relaywire.Connect(s.ctx, conn, "desktop/"+a.id, false, s.cfg.EndpointKey)
	if err != nil {
		conn.Close()
		if s.live(a) {
			s.reconnectAttempt(a, Localized("中继验证失败，请从设备列表重新连接", "Relay authentication failed. Reconnect from My devices."))
		}
		return
	}
	s.relayMu.Lock()
	if !s.live(a) {
		s.relayMu.Unlock()
		_ = conn.Close()
		return
	}

	writer := relayqueue.New(secure, &s.inputSent)
	s.relayWS = writer
	s.relayMu.Unlock()
	defer writer.Stop()
	defer conn.Close()

	s.sendCurrentPrefs()
	connectedAt := time.Now()
	a.watch.start(connectedAt)
	relayReady := false

	read := secure.ReadMessage
	for {
		_, data, err := read()
		if err != nil {
			if s.ctx.Err() == nil {
				if reason := stream.WSFailure(err); s.live(a) && !a.userReconnect.Load() && reason != "" {
					log.Printf("[transport] session=%s WS relay read ended connected_ms=%d reason=%s", a.id, time.Since(connectedAt).Milliseconds(), reason)
				}
				s.reconnectAttempt(a, Localized("单端口中继已断开，正在自动重连...", "Single-port relay disconnected. Reconnecting…"))
			}
			return
		}
		if !s.live(a) {
			return
		}
		if len(data) < 2 {
			continue
		}
		switch data[0] {
		case stream.RelayVideo:
			frame, codec := relayVideoFrame(data)
			if len(frame) == 0 {
				continue
			}
			// The first preference packet can precede the host joining the relay.
			if !relayReady {
				relayReady = true
				if initiallyHidden && !s.hidden.Load() {
					// A restore sent before the host joined may have been lost.
					s.sendVisibility()
				}
				s.sendCurrentPrefs()
				// Establish a baseline with video flowing before the first
				// automatic probe. The relay writer queues this without a wait.
				if pref := s.preferredTransport(); s.handover != nil && (pref == "auto" || pref == "") {
					s.pingTransport()
				}
			}
			s.modeMu.Lock()
			s.activeCodec = codec
			s.modeMu.Unlock()
			s.connected.Store(true)
			s.gotFirstFrame.Store(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frame)))
			s.mediaBytes.Add(uint64(len(frame)))
			a.watch.packet(time.Now())
			if !s.cfg.WaitForPresentation {
				s.presented()
			}
			s.deliverVideo(frame, codec, data[1]&stream.RelayFlagHDR10 != 0)
		case stream.RelayAudio:
			s.mediaBytes.Add(uint64(len(data) - 1))
			s.audio.Packet(data[1:])
		case stream.RelayControl:
			s.rxCount.Add(1)
			s.handleControlText(data[1:])
		}
	}
}

// Gorilla ReadMessage returns a new owned byte slice for each message.
// Strip the relay header without copying the whole video frame again.
func relayVideoFrame(data []byte) ([]byte, string) {
	if len(data) <= stream.RelayVideoHeader {
		return nil, ""
	}
	codec := "H.264"
	if data[1]&stream.RelayFlagAV1 != 0 {
		codec = "AV1"
	} else if data[1]&stream.RelayFlagHEVC != 0 {
		codec = "H.265"
	}
	return data[stream.RelayVideoHeader:len(data):len(data)], codec
}

// Detach transport handles under their own locks. Close can wait for callbacks
// which need the same locks, so keep all I/O outside the critical sections.
func (s *Session) closeTransports() {
	s.wsMu.Lock()
	ws := s.ws
	s.ws = nil
	s.wsMu.Unlock()
	if ws != nil {
		_ = ws.Close()
	}

	s.pcMu.Lock()
	pc := s.detachPeerLocked()
	s.pcMu.Unlock()
	if pc != nil {
		_ = pc.Close()
	}
	s.closeRelay()

	s.quicMu.Lock()
	client := s.quicClient
	s.quicClient = nil
	s.quicMu.Unlock()
	if client != nil {
		client.Close()
	}
}

// Caller holds pcMu. ICE and data channels belong to the same peer.
func (s *Session) detachPeerLocked() *webrtc.PeerConnection {
	pc := s.pc
	s.pc, s.inputDC, s.ctrlDC = nil, nil, nil
	s.earlyICE, s.remoteDescReady = nil, false
	return pc
}
