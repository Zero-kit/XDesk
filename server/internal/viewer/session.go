package viewer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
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
	"xdesk/server/internal/stream"
)

type Config struct {
	WaitForPresentation bool
	AudioEnabled        bool
	ClipboardEnabled    bool
	ABREnabled          bool
	CmdCtrlSwap         bool
	TransportMode       string
	ServerURL           string
	Token               string
	DeviceID            string
	DeviceName          string
	Quality             string
	FPSCap              int
}

type Callbacks struct {
	OnPCM           func([]int16)
	OnStreamState   func(quality string, fps, bitrate int, pipeline string)
	OnDisplay       func(string)
	OnClipboard     func(string)
	OnVideoFrame    func(annexB []byte, codec string)
	OnStatus        func(status string)
	OnStats         func(statsLine string)
	OnCursorShape   func(shape string)
	OnCursorImage   func(pngBase64 string, hotX, hotY int)
	OnCursorState   func(locked bool, x, y int)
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
	cfg     Config
	cb      Callbacks
	attempt atomic.Pointer[attempt]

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

	quicMu      sync.Mutex
	quicClient  *qstream.ClientConn
	quicTimerMu sync.Mutex
	quicTimer   *time.Timer

	modeMu        sync.RWMutex
	transportMode string // "quic" | "p2p" | "ws-relay"
	remoteIP      string
	activeCodec   string
	hostRates     string
	pipeline      string
	rtt           string
	lastRTTMs     int64
	pingAt        time.Time
	connected     atomic.Bool
	gotFirstFrame atomic.Bool
	hidden        atomic.Bool

	nextDisplay atomic.Uint32
	videoSSRC   atomic.Uint32
	earlyICE    []webrtc.ICECandidateInit

	p2pTimerMu sync.Mutex
	p2pTimer   *time.Timer

	frameCounter  atomic.Int64
	byteCounter   atomic.Int64
	droppedFrames atomic.Int64
	inputOpen     atomic.Bool
	ctrlOpen      atomic.Bool
	inputSent     atomic.Int64
	rxCount       atomic.Int64
	lastPtMu      sync.Mutex
	lastPtX       float64
	lastPtY       float64

	audio          audioPlayback
	prefsMu        sync.Mutex
	quality        string
	ceilingQuality string
	fpsCap         int
	abrBadStreak   int
	abrGoodStreak  int
	abrLastSwitch  time.Time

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
	s := &Session{
		cfg:   cfg,
		audio: audioPlayback{enabled: cfg.AudioEnabled, play: cb.OnPCM},
		cb:    cb,

		transportMode:  "p2p",
		lastRTTMs:      -1,
		quality:        cfg.Quality,
		ceilingQuality: cfg.Quality,
		fpsCap:         cfg.FPSCap,
		mouseAbsCh:     make(chan [2]float64, 1),
		reconnectCh:    make(chan struct{}, 1),
	}
	s.attempt.Store(newAttempt())
	return s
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

func (s *Session) resetAttempt() {
	s.attempt.Store(newAttempt())
	s.nextDisplay.Store(0)
	s.videoSSRC.Store(0)
	s.audio.reset()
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
	s.frameCounter.Store(0)

	s.audio.received.Store(0)
	s.audio.missing.Store(0)
	if s.cb.OnDisplay != nil {
		s.cb.OnDisplay("")
	}
	if s.cb.OnStreamState != nil {
		s.cb.OnStreamState("", 0, 0, "")
	}
	if s.cb.OnVideoRotation != nil {
		s.cb.OnVideoRotation(0)
	}
	s.droppedFrames.Store(0)
	s.inputOpen.Store(false)
	s.ctrlOpen.Store(false)

	s.modeMu.Lock()
	s.transportMode = "p2p"
	s.remoteIP = ""
	s.activeCodec = ""
	s.hostRates, s.pipeline, s.rtt = "", "", ""
	s.lastRTTMs = -1
	s.pingAt = time.Time{}
	s.modeMu.Unlock()

	s.prefsMu.Lock()
	s.quality = s.ceilingQuality
	s.abrBadStreak = 0
	s.abrGoodStreak = 0
	s.abrLastSwitch = time.Time{}
	s.prefsMu.Unlock()

	for {
		select {
		case <-s.reconnectCh:
		default:
			return
		}
	}
}

func (s *Session) runAttempt() error {
	a := s.attempt.Load()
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
	if !s.live(a) {
		s.wsMu.Unlock()
		_ = conn.Close()
		return nil
	}
	s.ws = conn
	stop := context.AfterFunc(s.ctx, func() { _ = conn.Close() })
	defer stop()
	s.wsMu.Unlock()

	for {
		_, raw, err := stream.ReadWS(conn)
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
		if msg.SessionID != "" && msg.SessionID != a.id {
			continue
		}
		switch msg.Type {
		case "ws.ready":
			switch strings.TrimSpace(strings.ToLower(s.cfg.TransportMode)) {
			case "ws-relay":
				go s.startWSRelay(a)
			case "turn":
				a.decided.Store(true)
				go s.fallbackToWebRTC(a)
			default:
				s.sendQUICOffer()
			}
		case "quic.answer":
			go s.handleQUICAnswer(a, msg.Payload)
		case "rtc.answer":
			s.handleAnswer(msg.Payload)
		case "rtc.ice":
			s.handleICE(msg.Payload)
		case "rtc.error":
			s.clearQUICTimer()
			s.clearP2PTimer()
			switch msg.Error {
			case "host_remote_control_disabled":
				s.reconnectAttempt(a, "目标设备未开启被控权限，正在重试...")
				return nil
			case "target_offline":
				s.reconnectAttempt(a, "设备离线，等待重新上线...")
				return nil
			default:
				s.reconnectAttempt(a, "连接异常 ("+msg.Error+")，正在自动重连...")
				return nil
			}
		}
	}
}

func (s *Session) Close() {
	s.closedOnce.Do(func() {
		s.audio.set(false)
		s.clearQUICTimer()
		s.clearP2PTimer()
		s.sendSignaling(signalingMsg{
			Type:      "rtc.hangup",
			To:        s.cfg.DeviceID,
			SessionID: s.attempt.Load().id,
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
	ctx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.ServerURL+"/api/ice", nil)
	if err != nil {
		return fallback
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.Token)
	resp, err := stream.APIClient.Do(req)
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
	a := s.attempt.Load()
	active := func() bool { return s.live(a) && s.getMode() == "p2p" }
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
	rtcCfg := webrtc.Configuration{ICEServers: iceServers}
	if strings.EqualFold(strings.TrimSpace(s.cfg.TransportMode), "turn") {
		rtcCfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	pc, err := api.NewPeerConnection(rtcCfg)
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
		if !active() {
			return
		}
		s.inputOpen.Store(true)
	})
	inputDC.OnClose(func() {
		if !active() {
			return
		}
		s.inputOpen.Store(false)
	})

	ctrlDC, err := pc.CreateDataChannel("ctrl-reliable", nil)
	if err != nil {
		_ = pc.Close()
		return err
	}
	ctrlDC.OnOpen(func() {
		if !active() {
			return
		}
		s.ctrlOpen.Store(true)
		s.sendCurrentPrefs()
	})
	ctrlDC.OnClose(func() {
		if !active() {
			return
		}
		s.ctrlOpen.Store(false)
	})
	ctrlDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		if !active() {
			return
		}
		s.rxCount.Add(1)
		s.handleControlText(msg.Data)
	})

	s.pcMu.Lock()
	s.earlyICE = nil
	s.pc = pc
	s.inputDC = inputDC
	s.ctrlDC = ctrlDC
	s.pcMu.Unlock()

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if !active() {
			return
		}
		if c == nil {
			return
		}
		raw, _ := json.Marshal(c.ToJSON())
		a.sendRTC(signalingMsg{
			Type:      "rtc.ice",
			To:        s.cfg.DeviceID,
			SessionID: a.id,
			Payload:   raw,
		}, s.sendSignaling)
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if !active() {
			return
		}
		switch state {
		case webrtc.PeerConnectionStateConnected:
			s.clearP2PTimer()
			s.connected.Store(true)
			a.watch.start(time.Now())
			if s.gotFirstFrame.Load() && s.cb.OnStatus != nil && !s.cfg.WaitForPresentation {
				s.cb.OnStatus("")
			}
		case webrtc.PeerConnectionStateFailed:
			if s.getMode() == "p2p" {
				go s.startWSRelay(a)
			} else {
				s.reconnectAttempt(a, "连接已中断，正在自动重连...")
			}
		case webrtc.PeerConnectionStateDisconnected:
			time.AfterFunc(3*time.Second, func() {
				if active() && pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					s.startWSRelay(a)
				}
			})
			if s.getMode() == "p2p" && s.cb.OnStatus != nil {
				a.watch.mu.Lock()
				a.watch.presented = false
				a.watch.mu.Unlock()
				s.cb.OnStatus("WebRTC 网络波动，正在重连...")
			}
		}
	})

	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if !active() {
			return
		}
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			go s.readVideoTrack(pc, track, active)
		} else if track.Kind() == webrtc.RTPCodecTypeAudio && strings.EqualFold(track.Codec().MimeType, webrtc.MimeTypeOpus) {
			go s.readOpus(track, active)
		}
	})

	return nil
}

func (s *Session) readVideoTrack(pc *webrtc.PeerConnection, track *webrtc.TrackRemote, active func() bool) {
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
				if !active() || s.gotFirstFrame.Load() {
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
		if !active() {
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
			s.gotFirstFrame.Store(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frameCopy)))
			s.attempt.Load().watch.packet(time.Now())
			if !s.cfg.WaitForPresentation {
				s.presented()
			}
			if s.cb.OnVideoFrame != nil {
				s.cb.OnVideoFrame(frameCopy, codecLabel)
			}
		}
	}
}

func (s *Session) sendOffer(a *attempt) error {
	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		return nil
	}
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
	a.sendRTC(signalingMsg{
		Type:      "rtc.offer",
		To:        s.cfg.DeviceID,
		SessionID: a.id,
		Payload:   raw,
	}, s.sendSignaling)

	s.p2pTimerMu.Lock()
	if s.p2pTimer != nil {
		s.p2pTimer.Stop()
	}
	wait := 5 * time.Second
	if strings.EqualFold(strings.TrimSpace(s.cfg.TransportMode), "turn") {
		wait = 8 * time.Second
	}
	s.p2pTimer = time.AfterFunc(wait, func() {
		if s.live(a) && !s.connected.Load() && s.getMode() == "p2p" {
			go s.startWSRelay(a)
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
	if pc != nil && pc.SetRemoteDescription(ans) == nil {
		s.pcMu.Lock()
		if s.pc == pc {
			for _, c := range s.earlyICE {
				_ = pc.AddICECandidate(c)
			}
			s.earlyICE = nil
		}
		s.pcMu.Unlock()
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
	if pc != nil && pc.RemoteDescription() == nil {
		if len(s.earlyICE) < 64 {
			s.earlyICE = append(s.earlyICE, cand)
		}
		s.pcMu.Unlock()
		return
	}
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
	s.quicTimer = time.AfterFunc(1800*time.Millisecond, func() {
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
	dialCtx, dialCancel := context.WithTimeout(s.ctx, 2500*time.Millisecond)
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

func (s *Session) handleControlText(raw []byte) {
	var pkt struct {
		TS          int64  `json:"ts"`
		AudioFailed bool   `json:"audio_failed"`
		Capture     *int   `json:"capture_fps"`
		Send        *int   `json:"send_fps"`
		Quality     string `json:"quality"`
		FPS         int    `json:"fps_cap"`
		Bitrate     int    `json:"bitrate_kbps"`
		Pipeline    string `json:"pipeline"`
		ActiveID    uint32 `json:"active_id"`
		Displays    []struct {
			ID   uint32 `json:"id"`
			Name string `json:"name"`
		} `json:"displays"`
		Text    string `json:"text"`
		Type    string `json:"type"`
		Status  string `json:"status"`
		Error   string `json:"error"`
		Shape   string `json:"shape"`
		PNG     string `json:"png"`
		HotX    int    `json:"hot_x"`
		HotY    int    `json:"hot_y"`
		Locked  *bool  `json:"locked"`
		X       int    `json:"x"`
		Y       int    `json:"y"`
		Degrees int    `json:"degrees"`
	}
	if json.Unmarshal(raw, &pkt) != nil {
		return
	}
	if pkt.Type == "cursor.image" && pkt.PNG != "" {
		if s.cb.OnCursorImage != nil {
			s.cb.OnCursorImage(pkt.PNG, pkt.HotX, pkt.HotY)
		}
		return
	}
	if pkt.Type == "cursor.state" && pkt.Locked != nil {
		if s.cb.OnCursorState != nil {
			s.cb.OnCursorState(*pkt.Locked, pkt.X, pkt.Y)
		}
		return
	}
	if pkt.Type == "relay.pong" {
		s.modeMu.Lock()
		if !s.pingAt.IsZero() && pkt.TS == s.pingAt.UnixMilli() {
			rttMs := time.Since(s.pingAt).Milliseconds()
			s.lastRTTMs = rttMs
			s.rtt = fmt.Sprintf(" · RTT %d ms", rttMs)
		}
		s.modeMu.Unlock()
		return
	}
	if pkt.Type == "stream.metrics" {
		rates := ""
		if pkt.AudioFailed {
			rates = " · 远端音频不可用"
		}
		if pkt.Capture != nil {
			rates += fmt.Sprintf(" · 采集 %d FPS", *pkt.Capture)
		}
		if pkt.Send != nil {
			rates += fmt.Sprintf(" · 发送 %d FPS", *pkt.Send)
		}
		s.modeMu.Lock()
		s.hostRates = rates
		s.modeMu.Unlock()
		return
	}
	if pkt.Type == "stream.state" {
		w := &s.attempt.Load().watch
		w.mu.Lock()
		w.demandOnly = strings.Contains(pkt.Pipeline, "ddagrab")
		w.failed = pkt.Error != ""
		w.mu.Unlock()
	}
	if pkt.Type == "stream.state" && s.cb.OnStreamState != nil {
		s.modeMu.Lock()
		s.pipeline = pkt.Pipeline
		s.hostRates = ""
		s.modeMu.Unlock()
		s.cb.OnStreamState(pkt.Quality, pkt.FPS, pkt.Bitrate, pkt.Pipeline)
		return
	}
	if pkt.Type == "displays.list" && s.cb.OnDisplay != nil {
		name := ""
		s.nextDisplay.Store(0)
		for i, d := range pkt.Displays {
			if d.ID == pkt.ActiveID {
				name = d.Name
				if len(pkt.Displays) > 1 {
					s.nextDisplay.Store(pkt.Displays[(i+1)%len(pkt.Displays)].ID)
				}
				break
			}
		}
		s.cb.OnDisplay(name)
		return
	}
	if pkt.Type == "clipboard.text" {
		if s.cfg.ClipboardEnabled && s.cb.OnClipboard != nil && pkt.Text != "" && !strings.ContainsRune(pkt.Text, 0) {
			s.cb.OnClipboard(pkt.Text)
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
	if s.ws != nil && msg.SessionID == s.attempt.Load().id {
		_ = s.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := s.ws.WriteJSON(msg); err != nil {
			_ = s.ws.Close()
		}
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

func (s *Session) SendMouseRel(dx, dy int) {
	if dx == 0 && dy == 0 {
		return
	}
	s.sendInputPacket(map[string]any{"t": "mr", "dx": dx, "dy": dy})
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
	s.sendInputPacket(map[string]any{"t": "mw", "d": delta})
}

func (s *Session) SendKey(vk uint16, down bool) {
	if vk == 0 {
		return
	}
	if s.cfg.CmdCtrlSwap {
		switch vk {
		case 0x11:
			vk = 0x5B
		case 0x5B, 0x5C:
			vk = 0x11
		}
	}
	s.sendControlPacket(map[string]any{"type": "key", "vk": vk, "down": down})
}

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

func (s *Session) CycleDisplay() bool {
	id := s.nextDisplay.Load()
	return id != 0 && s.sendControlPacket(map[string]any{"type": "display.select", "display_id": id})
}

func (s *Session) SendShortcut(combo string) {
	s.sendControlPacket(map[string]any{"type": "shortcut", "combo": combo})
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
			s.pingAt = time.Now()
			stamp := s.pingAt.UnixMilli()
			s.rtt = ""
			s.lastRTTMs = -1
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
