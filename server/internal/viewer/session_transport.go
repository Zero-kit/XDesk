package viewer

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

func (s *Session) sendQUICOffer() {
	a := s.attempt.Load()
	token := a.token
	raw, _ := json.Marshal(map[string]any{"auth_token": token, "opus_datagrams": s.cb.OnPCM != nil, "audio_enabled": s.audio.on()})
	s.sendSignaling(signalingMsg{
		Type:      "quic.offer",
		To:        s.cfg.DeviceID,
		SessionID: a.id,
		Payload:   raw,
	})

	s.quicTimerMu.Lock()
	if s.quicTimer != nil {
		s.quicTimer.Stop()
	}
	s.quicTimer = time.AfterFunc(700*time.Millisecond, func() {
		if a.decided.CompareAndSwap(false, true) {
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
		if err := s.sendOffer(a); err != nil && s.cb.OnError != nil {
			s.cb.OnError(err.Error())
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
		Endpoints  []string `json:"endpoints"`
		CertSHA256 string   `json:"cert_sha256"`
		AuthToken  string   `json:"auth_token"`
		Opus       bool     `json:"opus_datagrams"`
	}
	if json.Unmarshal(payload, &ans) != nil || len(ans.Endpoints) == 0 || ans.CertSHA256 == "" || ans.AuthToken != a.token || !supportsQUICAudio(s.audio.on(), ans.Opus) {
		s.fallbackToWebRTC(a)
		return
	}

	a.legacyAudio.Store(!ans.Opus)
	dialCtx, dialCancel := context.WithTimeout(s.ctx, 1200*time.Millisecond)
	cc, err := qstream.DialHappyEyeballs(
		dialCtx,
		ans.Endpoints,
		ans.CertSHA256,
		ans.AuthToken,
		func(frame []byte, codec string) {
			if !s.live(a) {
				return
			}
			s.gotFirstFrame.Store(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frame)))
			s.modeMu.Lock()
			s.activeCodec = codec
			s.modeMu.Unlock()
			s.attempt.Load().watch.packet(time.Now())
			if !s.cfg.WaitForPresentation {
				s.presented()
			}
			if s.cb.OnVideoFrame != nil {
				s.cb.OnVideoFrame(frame, codec)
			}
		},
		func(seq uint16, p []byte) {
			if s.live(a) {
				s.audio.sequenced(seq, p)
			}
		},
		func(data []byte) {
			if !s.live(a) {
				return
			}
			s.rxCount.Add(1)
			s.handleControlText(data)
		},
		func(_ error) {
			s.reconnectAttempt(a, "QUIC 连接已断开，正在自动重连...")
		},
	)
	dialCancel()
	if err != nil {
		s.fallbackToWebRTC(a)
		return
	}
	if s.ctx.Err() != nil {
		cc.Close()
		return
	}

	s.quicMu.Lock()
	if !s.live(a) {
		s.quicMu.Unlock()
		cc.Close()
		return
	}
	s.quicClient = cc
	s.quicMu.Unlock()

	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		cc.Close()
		return
	}
	if s.pc != nil {
		_ = s.pc.Close()
		s.pc = nil
	}
	s.inputDC = nil
	s.ctrlDC = nil
	s.pcMu.Unlock()
	s.modeMu.Lock()
	if !s.live(a) {
		s.modeMu.Unlock()
		return
	}
	s.transportMode = "quic"
	s.directProbeFails = 0
	if addr := cc.RemoteAddr(); addr != "" {
		if host, _, err := net.SplitHostPort(addr); err == nil {
			s.remoteIP = host
		} else {
			s.remoteIP = addr
		}
	}
	s.modeMu.Unlock()
	s.connected.Store(true)
	a.watch.start(time.Now())
	s.sendCurrentPrefs()
}

func (s *Session) getMode() string {
	s.modeMu.RLock()
	defer s.modeMu.RUnlock()
	return s.transportMode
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

	label := "自动"
	if norm == "turn" {
		label = "TURN 中继"
	} else if norm == "ws-relay" {
		label = "WS 中转"
	}
	a := s.attempt.Load()
	if a != nil {
		s.reconnectAttempt(a, "正在切换到 "+label+"...")
	}
}

func (s *Session) startWSRelay(a *attempt) {
	s.modeMu.Lock()
	if !s.live(a) || s.transportMode != "p2p" {
		s.modeMu.Unlock()
		return
	}
	a.watch.reset()
	s.transportMode = "ws-relay"
	s.wsRelaySince = time.Now()
	s.modeMu.Unlock()

	s.clearP2PTimer()
	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		return
	}
	pc := s.pc
	s.pc = nil
	s.inputDC = nil
	s.ctrlDC = nil
	s.connected.Store(false)
	s.gotFirstFrame.Store(false)
	s.pcMu.Unlock()
	if pc != nil {
		_ = pc.Close()
	}
	if !s.live(a) {
		return
	}
	s.audio.reset()

	if s.cb.OnStatus != nil {
		switch strings.ToLower(strings.TrimSpace(s.cfg.TransportMode)) {
		case "ws-relay":
			s.cb.OnStatus("正在通过 WS 中转连接...")
		case "turn":
			s.cb.OnStatus("TURN 中继未连通，已切换 WS 中转...")
		default:
			s.cb.OnStatus("P2P 受限，已切换 WS 中转...")
		}
	}

	wsBase := strings.Replace(s.cfg.ServerURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	relayURL := fmt.Sprintf("%s/ws/relay?token=%s&session_id=%s&role=controller",
		wsBase, url.QueryEscape(s.cfg.Token), url.QueryEscape(a.id))

	conn, _, err := websocket.DefaultDialer.DialContext(s.ctx, relayURL, nil)
	if err != nil {
		s.reconnectAttempt(a, "中继连接失败，正在自动重连...")
		return
	}

	s.relayMu.Lock()
	if !s.live(a) {
		s.relayMu.Unlock()
		_ = conn.Close()
		return
	}
	s.relayWS = conn
	s.relayMu.Unlock()

	s.sendSignaling(signalingMsg{
		Type:      "relay.request",
		To:        s.cfg.DeviceID,
		SessionID: a.id,
	})
	s.sendCurrentPrefs()
	a.watch.start(time.Now())
	relayReady := false

	for {
		_, data, err := stream.ReadWS(conn)
		if err != nil {
			if s.ctx.Err() == nil {
				s.reconnectAttempt(a, "单端口中继已断开，正在自动重连...")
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
		case 0x01:
			if len(data) <= 6 {
				continue
			}
			// The first preference packet can precede the host joining the relay.
			if !relayReady {
				relayReady = true
				s.sendCurrentPrefs()
			}
			codec := "H.264"
			if data[1]&2 != 0 {
				codec = "H.265"
			}
			s.modeMu.Lock()
			s.activeCodec = codec
			s.modeMu.Unlock()
			payload := data[6:]
			frameCopy := make([]byte, len(payload))
			copy(frameCopy, payload)
			s.connected.Store(true)
			s.gotFirstFrame.Store(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frameCopy)))
			s.attempt.Load().watch.packet(time.Now())
			if !s.cfg.WaitForPresentation {
				s.presented()
			}
			if s.cb.OnVideoFrame != nil {
				s.cb.OnVideoFrame(frameCopy, codec)
			}
		case 0x02:
			s.audio.packet(data[1:])
		case 0x03:
			s.rxCount.Add(1)
			s.handleControlText(data[1:])
		}
	}
}
