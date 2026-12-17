package viewer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/qstream"
)

type Config struct {
	ServerURL  string
	Token      string
	DeviceID   string
	DeviceName string
	Quality    string
	FPSCap     int
}

type Callbacks struct {
	OnVideoFrame    func(annexB []byte, codec string)
	OnStatus        func(status string)
	OnStats         func(statsLine string)
	OnCursorShape   func(shape string)
	OnVideoRotation func(degrees int)
	OnError         func(msg string)
}

type signalingMsg struct {
	Type      string          `json:"type"`
	From      string          `json:"from,omitempty"`
	To        string          `json:"to,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Error     string          `json:"error,omitempty"`
}

type Session struct {
	cfg       Config
	cb        Callbacks
	sessionID string

	ctx    context.Context
	cancel context.CancelFunc

	wsMu sync.Mutex
	ws   *websocket.Conn

	pcMu    sync.Mutex
	pc      *webrtc.PeerConnection
	inputDC *webrtc.DataChannel
	ctrlDC  *webrtc.DataChannel

	relayMu sync.Mutex
	relayWS *websocket.Conn

	quicMu        sync.Mutex
	quicClient    *qstream.ClientConn
	quicTimerMu   sync.Mutex
	quicTimer     *time.Timer
	quicAuthToken string
	fallbackOnce  sync.Once

	modeMu        sync.RWMutex
	transportMode string // "quic" | "p2p" | "ws-relay"
	activeCodec   string
	connected     atomic.Bool
	gotFirstFrame atomic.Bool

	videoSSRC atomic.Uint32

	p2pTimerMu sync.Mutex
	p2pTimer   *time.Timer

	frameCounter  atomic.Int64
	byteCounter   atomic.Int64
	droppedFrames atomic.Int64
	inputOpen     atomic.Bool
	ctrlOpen     atomic.Bool
	inputSent    atomic.Int64
	rxCount      atomic.Int64
	lastPtMu     sync.Mutex
	lastPtX      float64
	lastPtY      float64

	prefsMu sync.Mutex
	quality string
	fpsCap  int

	mouseAbsCh  chan [2]float64
	reconnectCh chan struct{}

	closedOnce sync.Once
}

func randomSessionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "v_" + hex.EncodeToString(b[:])
}

func NewSession(cfg Config, cb Callbacks) *Session {
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if cfg.Quality == "" {
		cfg.Quality = "original"
	}
	if cfg.FPSCap <= 0 {
		cfg.FPSCap = 60
	}
	return &Session{
		cfg:           cfg,
		cb:            cb,
		sessionID:     randomSessionID(),
		transportMode: "p2p",
		activeCodec:   "H.264",
		quality:       cfg.Quality,
		fpsCap:        cfg.FPSCap,
		mouseAbsCh:    make(chan [2]float64, 1),
		reconnectCh:   make(chan struct{}, 1),
	}
}

func (s *Session) Start(parentCtx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(parentCtx)
	go s.mouseMoveLoop()
	go s.statsLoop()

	for {
		if s.ctx.Err() != nil {
			return nil
		}
		err := s.runAttempt()
		if s.ctx.Err() != nil {
			return nil
		}
		select {
		case <-s.reconnectCh:
		default:
			if err != nil && s.cb.OnStatus != nil {
				s.cb.OnStatus("连接已断开，正在自动重连...")
			}
		}
		s.resetAttempt()
		select {
		case <-s.ctx.Done():
			return nil
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Session) triggerReconnect(statusMsg string) {
	if s.ctx != nil && s.ctx.Err() != nil {
		return
	}
	if statusMsg != "" && s.cb.OnStatus != nil {
		s.cb.OnStatus(statusMsg)
	}
	select {
	case s.reconnectCh <- struct{}{}:
	default:
	}
	s.wsMu.Lock()
	if s.ws != nil {
		_ = s.ws.Close()
		s.ws = nil
	}
	s.wsMu.Unlock()
}

func (s *Session) resetAttempt() {
	s.clearQUICTimer()
	s.clearP2PTimer()

	s.wsMu.Lock()
	if s.ws != nil {
		_ = s.ws.Close()
		s.ws = nil
	}
	s.wsMu.Unlock()

	s.pcMu.Lock()
	if s.pc != nil {
		_ = s.pc.Close()
		s.pc = nil
	}
	s.inputDC = nil
	s.ctrlDC = nil
	s.pcMu.Unlock()

	s.relayMu.Lock()
	if s.relayWS != nil {
		_ = s.relayWS.Close()
		s.relayWS = nil
	}
	s.relayMu.Unlock()

	s.quicMu.Lock()
	if s.quicClient != nil {
		s.quicClient.Close()
		s.quicClient = nil
	}
	s.quicMu.Unlock()

	s.connected.Store(false)
	s.gotFirstFrame.Store(false)
	if s.cb.OnVideoRotation != nil {
		s.cb.OnVideoRotation(0)
	}
	s.droppedFrames.Store(0)
	s.inputOpen.Store(false)
	s.ctrlOpen.Store(false)
	s.fallbackOnce = sync.Once{}

	s.modeMu.Lock()
	s.transportMode = "p2p"
	s.modeMu.Unlock()

	s.sessionID = randomSessionID()
	for {
		select {
		case <-s.reconnectCh:
		default:
			return
		}
	}
}

func (s *Session) runAttempt() error {
	if s.cb.OnStatus != nil {
		s.cb.OnStatus(fmt.Sprintf("正在连接 %s...", s.cfg.DeviceName))
	}

	iceServers := s.fetchICEServers()

	if err := s.initPeerConnection(iceServers); err != nil {
		return err
	}

	wsBase := strings.Replace(s.cfg.ServerURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	wsURL := fmt.Sprintf("%s/ws?token=%s&role=controller", wsBase, url.QueryEscape(s.cfg.Token))

	conn, _, err := websocket.DefaultDialer.DialContext(s.ctx, wsURL, nil)
	if err != nil {
		return fmt.Errorf("信令连接失败: %w", err)
	}
	s.wsMu.Lock()
	s.ws = conn
	s.wsMu.Unlock()

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case <-s.reconnectCh:
			return nil
		default:
		}
		var msg signalingMsg
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "ws.ready":
			s.sendQUICOffer()
		case "quic.answer":
			go s.handleQUICAnswer(msg.Payload)
		case "rtc.answer":
			s.handleAnswer(msg.Payload)
		case "rtc.ice":
			s.handleICE(msg.Payload)
		case "rtc.error":
			s.clearQUICTimer()
			s.clearP2PTimer()
			switch msg.Error {
			case "host_remote_control_disabled":
				s.triggerReconnect("目标设备未开启被控权限，正在重试...")
				return nil
			case "target_offline":
				s.triggerReconnect("设备离线，等待重新上线...")
				return nil
			default:
				s.triggerReconnect("连接异常 (" + msg.Error + ")，正在自动重连...")
				return nil
			}
		}
	}
}

func (s *Session) Close() {
	s.closedOnce.Do(func() {
		s.clearQUICTimer()
		s.clearP2PTimer()
		s.sendSignaling(signalingMsg{
			Type:      "rtc.hangup",
			To:        s.cfg.DeviceID,
			SessionID: s.sessionID,
		})
		if s.cancel != nil {
			s.cancel()
		}
		s.wsMu.Lock()
		if s.ws != nil {
			_ = s.ws.Close()
			s.ws = nil
		}
		s.wsMu.Unlock()

		s.pcMu.Lock()
		if s.pc != nil {
			_ = s.pc.Close()
			s.pc = nil
		}
		s.inputDC = nil
		s.ctrlDC = nil
		s.pcMu.Unlock()

		s.relayMu.Lock()
		if s.relayWS != nil {
			_ = s.relayWS.Close()
			s.relayWS = nil
		}
		s.relayMu.Unlock()

		s.quicMu.Lock()
		if s.quicClient != nil {
			s.quicClient.Close()
			s.quicClient = nil
		}
		s.quicMu.Unlock()
	})
}

func (s *Session) fetchICEServers() []webrtc.ICEServer {
	fallback := []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
	req, err := http.NewRequestWithContext(s.ctx, http.MethodGet, s.cfg.ServerURL+"/api/ice", nil)
	if err != nil {
		return fallback
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fallback
	}
	defer resp.Body.Close()

	var out struct {
		ICEServers []struct {
			URLs       any    `json:"urls"`
			Username   string `json:"username"`
			Credential string `json:"credential"`
		} `json:"ice_servers"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return fallback
	}
	var res []webrtc.ICEServer
	for _, srv := range out.ICEServers {
		var urls []string
		switch v := srv.URLs.(type) {
		case string:
			urls = []string{v}
		case []any:
			for _, item := range v {
				if str, ok := item.(string); ok {
					urls = append(urls, str)
				}
			}
		}
		if len(urls) > 0 {
			res = append(res, webrtc.ICEServer{
				URLs:       urls,
				Username:   srv.Username,
				Credential: srv.Credential,
			})
		}
	}
	if len(res) == 0 {
		return fallback
	}
	return res
}

func (s *Session) initPeerConnection(iceServers []webrtc.ICEServer) error {
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		return err
	}
	// Register H265/HEVC explicitly so SDP offer supports both H.265 and H.264.
	_ = m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeH265,
			ClockRate:   90000,
			SDPFmtpLine: "level-id=120;profile-id=1;tier-flag=0",
		},
		PayloadType: 108,
	}, webrtc.RTPCodecTypeVideo)

	i := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(m, i); err != nil {
		return err
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(i))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: iceServers})
	if err != nil {
		return err
	}

	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		_ = pc.Close()
		return err
	}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		_ = pc.Close()
		return err
	}

	orderedFalse := false
	maxRetrans := uint16(0)
	inputDC, err := pc.CreateDataChannel("input-rt", &webrtc.DataChannelInit{
		Ordered:        &orderedFalse,
		MaxRetransmits: &maxRetrans,
	})
	if err != nil {
		_ = pc.Close()
		return err
	}
	inputDC.OnOpen(func() {
		s.inputOpen.Store(true)
	})
	inputDC.OnClose(func() {
		s.inputOpen.Store(false)
	})

	ctrlDC, err := pc.CreateDataChannel("ctrl-reliable", nil)
	if err != nil {
		_ = pc.Close()
		return err
	}
	ctrlDC.OnOpen(func() {
		s.ctrlOpen.Store(true)
		s.sendCurrentPrefs()
	})
	ctrlDC.OnClose(func() {
		s.ctrlOpen.Store(false)
	})
	ctrlDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		s.rxCount.Add(1)
		s.handleControlText(msg.Data)
	})

	s.pcMu.Lock()
	s.pc = pc
	s.inputDC = inputDC
	s.ctrlDC = ctrlDC
	s.pcMu.Unlock()

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		raw, _ := json.Marshal(c.ToJSON())
		s.sendSignaling(signalingMsg{
			Type:      "rtc.ice",
			To:        s.cfg.DeviceID,
			SessionID: s.sessionID,
			Payload:   raw,
		})
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			s.clearP2PTimer()
			s.connected.Store(true)
			if s.cb.OnStatus != nil {
				s.cb.OnStatus("")
			}
		case webrtc.PeerConnectionStateFailed:
			if s.getMode() == "p2p" {
				go s.startWSRelay()
			} else {
				s.triggerReconnect("连接已中断，正在自动重连...")
			}
		case webrtc.PeerConnectionStateDisconnected:
			if s.getMode() == "p2p" && s.cb.OnStatus != nil {
				s.cb.OnStatus("WebRTC 网络波动，正在重连...")
			}
		}
	})

	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			go s.readVideoTrack(pc, track)
		}
	})

	return nil
}

func (s *Session) readVideoTrack(pc *webrtc.PeerConnection, track *webrtc.TrackRemote) {
	ssrc := uint32(track.SSRC())
	s.videoSSRC.Store(ssrc)

	mime := strings.ToLower(track.Codec().MimeType)
	isHEVC := strings.Contains(mime, "h265") || strings.Contains(mime, "hevc")
	codecLabel := "H.264"
	if isHEVC {
		codecLabel = "H.265"
	}
	s.modeMu.Lock()
	s.activeCodec = codecLabel
	s.modeMu.Unlock()

	_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
	go func() {
		t := time.NewTicker(1500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
				if s.gotFirstFrame.Load() {
					return
				}
				_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
			}
		}
	}()

	asm := newRTPFrameAssembler(isHEVC, 30*time.Millisecond)
	var lastPLI time.Time

	for {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		frames, needPLI := asm.Push(pkt, time.Now())
		if asm.droppedFrames != s.droppedFrames.Load() {
			s.droppedFrames.Store(asm.droppedFrames)
		}
		if needPLI && time.Since(lastPLI) >= 350*time.Millisecond {
			lastPLI = time.Now()
			_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
		}
		for _, frameCopy := range frames {
			wasFirst := s.gotFirstFrame.Swap(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frameCopy)))
			if !wasFirst && s.cb.OnStatus != nil {
				s.cb.OnStatus("")
			}
			if s.cb.OnVideoFrame != nil {
				s.cb.OnVideoFrame(frameCopy, codecLabel)
			}
		}
	}
}

func (s *Session) sendOffer() error {
	s.pcMu.Lock()
	pc := s.pc
	s.pcMu.Unlock()
	if pc == nil {
		return fmt.Errorf("PeerConnection 未初始化")
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	raw, _ := json.Marshal(offer)
	s.sendSignaling(signalingMsg{
		Type:      "rtc.offer",
		To:        s.cfg.DeviceID,
		SessionID: s.sessionID,
		Payload:   raw,
	})

	s.p2pTimerMu.Lock()
	if s.p2pTimer != nil {
		s.p2pTimer.Stop()
	}
	s.p2pTimer = time.AfterFunc(5*time.Second, func() {
		if !s.connected.Load() && s.getMode() == "p2p" {
			go s.startWSRelay()
		}
	})
	s.p2pTimerMu.Unlock()
	return nil
}

func (s *Session) handleAnswer(payload json.RawMessage) {
	if len(payload) == 0 {
		return
	}
	var ans webrtc.SessionDescription
	if json.Unmarshal(payload, &ans) != nil {
		return
	}
	s.pcMu.Lock()
	pc := s.pc
	s.pcMu.Unlock()
	if pc != nil {
		_ = pc.SetRemoteDescription(ans)
	}
}

func (s *Session) handleICE(payload json.RawMessage) {
	if len(payload) == 0 {
		return
	}
	var cand webrtc.ICECandidateInit
	if json.Unmarshal(payload, &cand) != nil {
		return
	}
	s.pcMu.Lock()
	pc := s.pc
	s.pcMu.Unlock()
	if pc != nil {
		_ = pc.AddICECandidate(cand)
	}
}

func (s *Session) clearP2PTimer() {
	s.p2pTimerMu.Lock()
	if s.p2pTimer != nil {
		s.p2pTimer.Stop()
		s.p2pTimer = nil
	}
	s.p2pTimerMu.Unlock()
}

func (s *Session) clearQUICTimer() {
	s.quicTimerMu.Lock()
	if s.quicTimer != nil {
		s.quicTimer.Stop()
		s.quicTimer = nil
	}
	s.quicTimerMu.Unlock()
}

func (s *Session) sendQUICOffer() {
	var b [16]byte
	_, _ = rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	s.quicAuthToken = token

	raw, _ := json.Marshal(map[string]string{"auth_token": token})
	s.sendSignaling(signalingMsg{
		Type:      "quic.offer",
		To:        s.cfg.DeviceID,
		SessionID: s.sessionID,
		Payload:   raw,
	})

	s.quicTimerMu.Lock()
	if s.quicTimer != nil {
		s.quicTimer.Stop()
	}
	s.quicTimer = time.AfterFunc(1800*time.Millisecond, func() {
		s.fallbackToWebRTC()
	})
	s.quicTimerMu.Unlock()
}

func (s *Session) fallbackToWebRTC() {
	s.fallbackOnce.Do(func() {
		s.clearQUICTimer()
		if s.ctx.Err() != nil || s.connected.Load() || s.getMode() == "quic" {
			return
		}
		if err := s.sendOffer(); err != nil && s.cb.OnError != nil {
			s.cb.OnError(err.Error())
		}
	})
}

func (s *Session) handleQUICAnswer(payload json.RawMessage) {
	s.clearQUICTimer()
	if s.ctx.Err() != nil || s.getMode() == "quic" {
		return
	}
	var ans struct {
		Endpoints  []string `json:"endpoints"`
		CertSHA256 string   `json:"cert_sha256"`
		AuthToken  string   `json:"auth_token"`
	}
	if json.Unmarshal(payload, &ans) != nil || len(ans.Endpoints) == 0 || ans.CertSHA256 == "" || ans.AuthToken != s.quicAuthToken {
		s.fallbackToWebRTC()
		return
	}

	dialCtx, dialCancel := context.WithTimeout(s.ctx, 2500*time.Millisecond)
	cc, err := qstream.DialHappyEyeballs(
		dialCtx,
		ans.Endpoints,
		ans.CertSHA256,
		ans.AuthToken,
		func(frame []byte, codec string) {
			wasFirst := s.gotFirstFrame.Swap(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frame)))
			s.modeMu.Lock()
			s.activeCodec = codec
			s.modeMu.Unlock()
			if !wasFirst && s.cb.OnStatus != nil {
				s.cb.OnStatus("")
			}
			if s.cb.OnVideoFrame != nil {
				s.cb.OnVideoFrame(frame, codec)
			}
		},
		func(data []byte) {
			s.rxCount.Add(1)
			s.handleControlText(data)
		},
		func(_ error) {
			s.triggerReconnect("QUIC 连接已断开，正在自动重连...")
		},
	)
	dialCancel()
	if err != nil {
		s.fallbackToWebRTC()
		return
	}
	if s.ctx.Err() != nil {
		cc.Close()
		return
	}

	s.quicMu.Lock()
	s.quicClient = cc
	s.quicMu.Unlock()

	s.pcMu.Lock()
	if s.pc != nil {
		_ = s.pc.Close()
		s.pc = nil
	}
	s.inputDC = nil
	s.ctrlDC = nil
	s.pcMu.Unlock()

	s.modeMu.Lock()
	s.transportMode = "quic"
	s.modeMu.Unlock()
	s.connected.Store(true)
	if s.cb.OnStatus != nil {
		s.cb.OnStatus("")
	}
	s.sendCurrentPrefs()
}

func (s *Session) getMode() string {
	s.modeMu.RLock()
	defer s.modeMu.RUnlock()
	return s.transportMode
}

func (s *Session) startWSRelay() {
	s.modeMu.Lock()
	if s.transportMode == "ws-relay" {
		s.modeMu.Unlock()
		return
	}
	s.transportMode = "ws-relay"
	s.modeMu.Unlock()

	s.clearP2PTimer()
	s.pcMu.Lock()
	if s.pc != nil {
		_ = s.pc.Close()
		s.pc = nil
	}
	s.inputDC = nil
	s.ctrlDC = nil
	s.pcMu.Unlock()

	if s.cb.OnStatus != nil {
		s.cb.OnStatus("P2P 受限，已切换同端口中继...")
	}

	wsBase := strings.Replace(s.cfg.ServerURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	relayURL := fmt.Sprintf("%s/ws/relay?token=%s&session_id=%s&role=controller",
		wsBase, url.QueryEscape(s.cfg.Token), url.QueryEscape(s.sessionID))

	conn, _, err := websocket.DefaultDialer.DialContext(s.ctx, relayURL, nil)
	if err != nil {
		s.triggerReconnect("中继连接失败，正在自动重连...")
		return
	}

	s.relayMu.Lock()
	s.relayWS = conn
	s.relayMu.Unlock()

	s.sendSignaling(signalingMsg{
		Type:      "relay.request",
		To:        s.cfg.DeviceID,
		SessionID: s.sessionID,
	})
	s.sendCurrentPrefs()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if s.ctx.Err() == nil {
				s.triggerReconnect("单端口中继已断开，正在自动重连...")
			}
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
			payload := data[6:]
			frameCopy := make([]byte, len(payload))
			copy(frameCopy, payload)
			s.connected.Store(true)
			wasFirst := s.gotFirstFrame.Swap(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frameCopy)))
			if !wasFirst && s.cb.OnStatus != nil {
				s.cb.OnStatus("")
			}
			if s.cb.OnVideoFrame != nil {
				s.cb.OnVideoFrame(frameCopy, "H.264")
			}
		case 0x03:
			s.rxCount.Add(1)
			s.handleControlText(data[1:])
		}
	}
}

func (s *Session) handleControlText(raw []byte) {
	var pkt struct {
		Type    string `json:"type"`
		Status  string `json:"status"`
		Error   string `json:"error"`
		Shape   string `json:"shape"`
		Degrees int    `json:"degrees"`
	}
	if json.Unmarshal(raw, &pkt) != nil {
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
	if pkt.Type == "host.status" && pkt.Status == "ok" && strings.Contains(pkt.Error, "跳过") {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus("H.265 编码未启用，已回退: " + pkt.Error)
		}
		return
	}
	if pkt.Type == "host.status" && pkt.Status == "error" && pkt.Error != "" {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus("被控端采集异常: " + pkt.Error)
		}
	}
}

func (s *Session) sendSignaling(msg signalingMsg) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	if s.ws != nil {
		_ = s.ws.WriteJSON(msg)
	}
}

func (s *Session) sendInputPacket(v any) {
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

func (s *Session) sendControlPacket(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	if s.getMode() == "quic" {
		s.quicMu.Lock()
		qc := s.quicClient
		s.quicMu.Unlock()
		if qc != nil && qc.SendCtrl(raw) == nil {
			s.inputSent.Add(1)
		}
		return
	}
	if s.getMode() == "ws-relay" {
		s.relayMu.Lock()
		conn := s.relayWS
		if conn != nil {
			pkt := make([]byte, 1+len(raw))
			pkt[0] = 0x03
			copy(pkt[1:], raw)
			if conn.WriteMessage(websocket.BinaryMessage, pkt) == nil {
				s.inputSent.Add(1)
			}
		}
		s.relayMu.Unlock()
		return
	}
	s.pcMu.Lock()
	dc := s.ctrlDC
	s.pcMu.Unlock()
	if dc != nil && dc.ReadyState() == webrtc.DataChannelStateOpen {
		if dc.SendText(string(raw)) == nil {
			s.inputSent.Add(1)
		}
	}
}

func (s *Session) sendCurrentPrefs() {
	s.prefsMu.Lock()
	q := s.quality
	fps := s.fpsCap
	s.prefsMu.Unlock()
	s.SendStreamPrefs(q, fps)
}

func (s *Session) mouseMoveLoop() {
	t := time.NewTicker(8 * time.Millisecond)
	defer t.Stop()
	var pending bool
	var latest [2]float64
	var lastSent time.Time
	for {
		select {
		case <-s.ctx.Done():
			return
		case pt := <-s.mouseAbsCh:
			if time.Since(lastSent) >= 8*time.Millisecond {
				lastSent = time.Now()
				pending = false
				s.sendInputPacket(map[string]any{"t": "ma", "x": pt[0], "y": pt[1]})
			} else {
				latest = pt
				pending = true
			}
		case <-t.C:
			if pending {
				pending = false
				lastSent = time.Now()
				s.sendInputPacket(map[string]any{"t": "ma", "x": latest[0], "y": latest[1]})
			}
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

func (s *Session) SendMouseWheel(delta int) {
	s.sendInputPacket(map[string]any{"t": "mw", "d": delta})
}

func (s *Session) SendKey(vk uint16, down bool) {
	if vk == 0 {
		return
	}
	s.sendControlPacket(map[string]any{"type": "key", "vk": vk, "down": down})
}

func (s *Session) SendStreamPrefs(quality string, fpsCap int) {
	s.prefsMu.Lock()
	if quality != "" {
		s.quality = quality
	}
	if fpsCap > 0 {
		s.fpsCap = fpsCap
	}
	q := s.quality
	fps := s.fpsCap
	s.prefsMu.Unlock()

	bitrate := 35000
	switch q {
	case "balanced":
		bitrate = 15000
	case "eco":
		bitrate = 5000
	}
	s.sendControlPacket(map[string]any{
		"type":         "stream.prefs",
		"quality":      q,
		"fps_cap":      fps,
		"bitrate_kbps": bitrate,
	})
}

func (s *Session) SendShortcut(combo string) {
	s.sendControlPacket(map[string]any{"type": "shortcut", "combo": combo})
}

func (s *Session) RequestKeyframe() {
	if s.getMode() == "quic" {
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

func (s *Session) statsLoop() {
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			frames := s.frameCounter.Swap(0)
			bytes := s.byteCounter.Swap(0)
			mbps := float64(bytes*8) / 1_000_000.0
			s.modeMu.RLock()
			modeLabel := "P2P"
			switch s.transportMode {
			case "quic":
				modeLabel = "QUIC"
			case "ws-relay":
				modeLabel = "WS中继"
			}
			codec := s.activeCodec
			s.modeMu.RUnlock()
			if s.cb.OnStats != nil {
				statsLine := fmt.Sprintf("%s · %d FPS · %.1f Mbps · %s · 原生硬解", modeLabel, frames, mbps, codec)
				if dropped := s.droppedFrames.Load(); dropped > 0 {
					statsLine = fmt.Sprintf("%s · 丢帧:%d", statsLine, dropped)
				}
				s.cb.OnStats(statsLine)
			}
		}
	}
}
