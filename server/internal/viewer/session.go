package viewer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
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
	Chroma444           bool
	Codec               string
	SmartMouseMode      string
	TransportMode       string
	Theme               string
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
	OnDisplay        func(string)
	OnClipboard      func(string)
	OnClipboardImage func([]byte)
	OnVideoFrame     func(annexB []byte, codec string)
	OnStatus        func(status string)
	OnStats         func(statsLine string)
	OnCursorShape   func(shape string)
	OnCursorImage   func(pngBase64 string, hotX, hotY int)
	OnCursorState   func(locked bool, x, y int)
	OnVideoRotation func(degrees int)
	OnGamepadRumble func(index int, large, small uint8)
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
	remoteOS      string
	activeCodec   string
	hostRates     string
	pipeline         string
	rtt              string
	lastRTTMs        int64
	lastFPS          int
	lastBitrateKbps  int
	lastModeLabel    string
	fpsHistory       []int
	rttHistory       []int
	pingAt           time.Time
	wsRelaySince     time.Time
	lastDirectProbe  time.Time
	directProbeFails int
	probingDirect    atomic.Bool
	lastInputUnixMs  atomic.Int64
	connected        atomic.Bool
	gotFirstFrame    atomic.Bool
	hidden           atomic.Bool
	preferH264       atomic.Bool
	remoteCursor     atomic.Bool
	chroma444        atomic.Bool
	cmdCtrlSwap      atomic.Bool
	clipImgAsm       viewerClipImageAssembler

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
	mouseRelMu  sync.Mutex
	mouseRelDX  int
	mouseRelDY  int
	mouseRelCh  chan struct{}
	reconnectCh chan struct{}

	cursorCacheMu sync.Mutex
	cursorCache   map[string]cachedCursorImg
	cursorOrder   []string

	fmMu sync.Mutex
	fm   *FileManager

	probeMu      sync.Mutex
	probeWaiters map[string]chan int64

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
		mouseRelCh:     make(chan struct{}, 1),
		reconnectCh:    make(chan struct{}, 1),
	}
	s.cmdCtrlSwap.Store(cfg.CmdCtrlSwap)
	s.chroma444.Store(cfg.Chroma444)
	s.preferH264.Store(strings.EqualFold(strings.TrimSpace(cfg.Codec), "h264"))
	s.attempt.Store(newAttempt())
	return s
}

func (s *Session) Start(parentCtx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(parentCtx)
	go s.mouseMoveLoop()
	go s.statsLoop()
	go s.gamepadLoop()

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
	s.wsRelaySince = time.Time{}
	s.lastDirectProbe = time.Time{}
	s.modeMu.Unlock()

	s.cursorCacheMu.Lock()
	s.cursorCache = nil
	s.cursorOrder = nil
	s.cursorCacheMu.Unlock()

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
	wsURL := fmt.Sprintf("%s/ws?role=controller", wsBase)
	hdr := http.Header{"Authorization": {"Bearer " + s.cfg.Token}}

	conn, _, err := websocket.DefaultDialer.DialContext(s.ctx, wsURL, hdr)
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

func (s *Session) OpenFileManager() (string, error) {
	s.fmMu.Lock()
	defer s.fmMu.Unlock()
	if s.fm == nil {
		fm, err := newFileManager(s)
		if err != nil {
			return "", err
		}
		s.fm = fm
	}
	return s.fm.URL(), nil
}

func (s *Session) Close() {
	s.closedOnce.Do(func() {
		s.fmMu.Lock()
		fm := s.fm
		s.fm = nil
		s.fmMu.Unlock()
		if fm != nil {
			fm.Close()
		}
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

func (s *Session) handleControlText(raw []byte) {
	s.fmMu.Lock()
	fm := s.fm
	s.fmMu.Unlock()
	if fm != nil && fm.handleControlPacket(raw) {
		return
	}
	var pkt struct {
		TS          int64  `json:"ts"`
		AudioFailed bool   `json:"audio_failed"`
		Capture     *int   `json:"capture_fps"`
		Send        *int   `json:"send_fps"`
		OS          string `json:"os"`
		Quality     string `json:"quality"`
		FPS         int    `json:"fps_cap"`
		Bitrate     int    `json:"bitrate_kbps"`
		Pipeline    string `json:"pipeline"`
		Chroma444   bool   `json:"chroma_444"`
		ActiveID    uint32 `json:"active_id"`
		Displays    []struct {
			ID          uint32 `json:"id"`
			Name        string `json:"name"`
			RefreshRate int    `json:"refresh_rate"`
		} `json:"displays"`
		Text     string `json:"text"`
		Type     string `json:"type"`
		Status   string `json:"status"`
		Error    string `json:"error"`
		OK       bool   `json:"ok"`
		Path     string `json:"path"`
		Shape    string `json:"shape"`
		PNG      string `json:"png"`
		Cached   bool   `json:"cached"`
		HotX     int    `json:"hot_x"`
		HotY     int    `json:"hot_y"`
		Locked   *bool  `json:"locked"`
		X        int    `json:"x"`
		Y        int    `json:"y"`
		Degrees  int    `json:"degrees"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
		Restored bool   `json:"restored"`
		ID       string `json:"id"`
		Hash     string `json:"hash"`
		Size     int    `json:"size"`
		Chunks   int    `json:"chunks"`
		Index    int    `json:"index"`
		Data     string `json:"data"`
		Offset   int64  `json:"offset"`
		I        int    `json:"i"`
		Large    uint8  `json:"large"`
		Small    uint8  `json:"small"`
		Message  string `json:"message"`
	}
	if json.Unmarshal(raw, &pkt) != nil {
		return
	}
	if pkt.Type == "gp.rumble" {
		if s.cb.OnGamepadRumble != nil {
			s.cb.OnGamepadRumble(pkt.I, pkt.Large, pkt.Small)
		}
		return
	}
	if pkt.Type == "gp.notice" && pkt.Message != "" {
		s.notifyTransientStatus(pkt.Message, 5*time.Second)
		return
	}
	if pkt.Type == "cursor.image" {
		if pkt.PNG != "" {
			if pkt.Hash != "" {
				s.putCursorCache(pkt.Hash, cachedCursorImg{PNG: pkt.PNG, HotX: pkt.HotX, HotY: pkt.HotY})
			}
			if s.cb.OnCursorImage != nil {
				s.cb.OnCursorImage(pkt.PNG, pkt.HotX, pkt.HotY)
			}
			return
		}
		if pkt.Cached && pkt.Hash != "" {
			if entry, ok := s.getCursorCache(pkt.Hash); ok && s.cb.OnCursorImage != nil {
				s.cb.OnCursorImage(entry.PNG, entry.HotX, entry.HotY)
			}
			return
		}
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
		if pkt.OS != "" {
			s.modeMu.Lock()
			s.remoteOS = strings.ToLower(strings.TrimSpace(pkt.OS))
			s.modeMu.Unlock()
		}
		if pkt.Pipeline != "" && !pkt.Chroma444 && s.chroma444.CompareAndSwap(true, false) {
			s.notifyTransientStatus("远端显卡不支持 4:4:4 硬编，已自动回退 4:2:0", 3*time.Second)
		}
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
		maxHz := 0
		s.nextDisplay.Store(0)
		for i, d := range pkt.Displays {
			if d.ID == pkt.ActiveID {
				name = d.Name
				maxHz = d.RefreshRate
				if len(pkt.Displays) > 1 {
					s.nextDisplay.Store(pkt.Displays[(i+1)%len(pkt.Displays)].ID)
				}
				break
			}
		}
		SetNativeMaxFPS(maxHz)
		s.cb.OnDisplay(name)
		return
	}
	if pkt.Type == "clipboard.text" {
		if s.cfg.ClipboardEnabled && s.cb.OnClipboard != nil && pkt.Text != "" && !strings.ContainsRune(pkt.Text, 0) {
			s.cb.OnClipboard(pkt.Text)
		}
		return
	}
	if pkt.Type == "clipboard.image.start" {
		if s.cfg.ClipboardEnabled {
			s.clipImgAsm.start(pkt.ID, pkt.Hash, pkt.Size, pkt.Chunks)
		}
		return
	}
	if pkt.Type == "clipboard.image.chunk" {
		if s.cfg.ClipboardEnabled {
			if pngBytes, done := s.clipImgAsm.addChunk(pkt.ID, pkt.Index, pkt.Data); done && s.cb.OnClipboardImage != nil {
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
	if pkt.Type == "host.status" && pkt.Status == "ok" && strings.Contains(pkt.Error, "跳过") {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus("H.265 编码未启用，已回退: " + pkt.Error)
		}
		return
	}
	if pkt.Type == "file.probe.res" && pkt.ID != "" {
		s.probeMu.Lock()
		ch := s.probeWaiters[pkt.ID]
		s.probeMu.Unlock()
		if ch != nil {
			select {
			case ch <- pkt.Offset:
			default:
			}
		}
		return
	}
	if pkt.Type == "file.ack" {
		if pkt.OK {
			msg := "文件已发送至远端 Downloads/XDesk"
			if pkt.Path != "" {
				msg = "已发送至远端: " + pkt.Path
			}
			s.notifyTransientStatus(msg, 3*time.Second)
		} else if pkt.Error != "" {
			s.notifyTransientStatus("文件传输失败: "+pkt.Error, 3*time.Second)
		}
		return
	}
	if pkt.Type == "host.status" && pkt.Status == "error" && pkt.Error != "" {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus("被控端采集异常: " + pkt.Error)
		}
	}
}

func (s *Session) RemoteOS() string {
	s.modeMu.RLock()
	defer s.modeMu.RUnlock()
	return s.remoteOS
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

