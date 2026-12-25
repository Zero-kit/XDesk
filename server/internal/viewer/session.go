package viewer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/displayprotocol"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/messages"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

type Config struct {
	WaitForPresentation bool
	NativeFileClipboard bool
	ParallelDirect      bool
	AudioEnabled        bool
	ViewOnly            bool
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

type DisplayMode = displayprotocol.Mode

type DisplayTab struct {
	Modes       []DisplayMode `json:"modes"`
	Width       int           `json:"width"`
	Height      int           `json:"height"`
	RefreshRate int           `json:"refresh_rate"`
	Main        bool          `json:"is_main"`
	Virtual     bool          `json:"is_virtual"`
	Managed     bool          `json:"managed"`
	Removable   bool          `json:"removable"`
	NameEN      string        `json:"name_en,omitempty"`
	ID          uint32        `json:"id"`
	Name        string        `json:"name"`
	Active      bool          `json:"active"`
}

type Callbacks struct {
	OnDisplays       func([]DisplayTab)
	OnPCM            func([]int16)
	OnStreamState    func(quality string, fps, bitrate int, pipeline string)
	OnDisplay        func(string)
	OnClipboard      func(string)
	OnClipboardImage func([]byte)
	OnVideoFrame     func(annexB []byte, codec string)
	OnVideoPresented func()
	OnStatus         func(status string)
	OnStats          func(statsLine string)
	OnCursorShape    func(shape string)
	OnCursorImage    func(pngBase64 string, hotX, hotY int)
	OnCursorState    func(locked bool, x, y int)
	OnVideoRotation  func(degrees int)
	OnGamepadRumble  func(index int, large, small uint8)
	OnError          func(msg string)
}

type signalingMsg struct {
	Type            string          `json:"type"`
	ProtocolVersion int             `json:"protocol_version,omitempty"`
	From            string          `json:"from,omitempty"`
	To              string          `json:"to,omitempty"`
	SessionID       string          `json:"session_id,omitempty"`
	Candidate       bool            `json:"candidate,omitempty"`
	CandidateFor    string          `json:"candidate_for,omitempty"`
	DirectUpgrade   bool            `json:"direct_upgrade,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	Error           string          `json:"error,omitempty"`
}

type Session struct {
	cfg                  Config
	cb                   Callbacks
	attempt              atomic.Pointer[attempt]
	displayOperation     atomic.Pointer[displayOperation]
	nextDisplayOperation atomic.Uint64
	handover             *nativeHandover
	candidateFor         string
	fileSending          atomic.Int32
	mainDisplay          atomic.Bool
	privacyMode          atomic.Bool
	peerHandover         atomic.Bool
	initialRelayTried    atomic.Bool
	promotedDirect       atomic.Bool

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

	modeMu           sync.RWMutex
	transportMode    string // "quic" | "p2p" | "ws-relay"
	remoteIP         string
	remoteOS         string
	activeCodec      string
	hostAudioFailed  bool
	pipeline         string
	lastPongAt       time.Time
	lastRTTMs        int64
	lastFPS          int
	lastBitrateKbps  int
	lastModeLabel    string
	lastModeID       string
	fpsHistory       []int
	rttHistory       []int
	pingAt           time.Time
	gapBudget        gapBudget
	wsRelaySince     time.Time
	lastDirectProbe  time.Time
	directProbeFails int
	probingDirect    atomic.Bool
	lastInputUnixMs  atomic.Int64
	connected        atomic.Bool
	gotFirstFrame    atomic.Bool
	retryViaRelay    atomic.Bool
	hidden           atomic.Bool
	preferH264       atomic.Bool
	remoteCursor     atomic.Bool
	viewOnly         atomic.Bool
	inputGamepads    uint32
	inputPolicyMu    sync.Mutex
	heldKeys         map[uint16]bool
	heldButtons      map[int]bool
	chroma444        atomic.Bool
	cmdCtrlSwap      atomic.Bool
	clipImgAsm       viewerClipImageAssembler
	fileClipboard    *stream.ClipboardLink
	fileClipboardMu  sync.Mutex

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

		transportMode:   "p2p",
		lastRTTMs:       -1,
		lastFPS:         -1,
		lastBitrateKbps: -1,
		quality:         cfg.Quality,
		ceilingQuality:  cfg.Quality,
		fpsCap:          cfg.FPSCap,
		mouseAbsCh:      make(chan [2]float64, 1),
		mouseRelCh:      make(chan struct{}, 1),
		reconnectCh:     make(chan struct{}, 1),
	}
	s.viewOnly.Store(cfg.ViewOnly)
	s.cmdCtrlSwap.Store(cfg.CmdCtrlSwap)
	s.chroma444.Store(cfg.Chroma444)
	s.preferH264.Store(strings.EqualFold(strings.TrimSpace(cfg.Codec), "h264"))
	s.attempt.Store(newAttempt())
	if cfg.ParallelDirect {
		s.handover = &nativeHandover{original: cb}
		s.cb = gatedCallbacks(func() bool { return s.handover.active.Load() == nil }, cb)
		if cb.OnVideoFrame != nil {
			s.cb.OnVideoFrame = func(data []byte, codec string) {
				s.handover.frameMu.Lock()
				defer s.handover.frameMu.Unlock()
				if s.handover.active.Load() == nil {
					cb.OnVideoFrame(data, codec)
				}
			}
		}
		s.audio.play = s.cb.OnPCM
	}
	return s
}

func (s *Session) Start(parentCtx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(parentCtx)
	return s.run()
}

// StartAsync installs cancellation before returning so an immediate Close
// from the Android activity cannot race startup or leave a session running.
func (s *Session) StartAsync(parentCtx context.Context) {
	s.ctx, s.cancel = context.WithCancel(parentCtx)
	go s.run()
}

func (s *Session) run() error {
	go s.mouseMoveLoop()
	go s.statsLoop()
	go s.gamepadLoop()

	for {
		if s.ctx.Err() != nil {
			return nil
		}
		err := s.runAttempt()
		if s.candidateFor != "" {
			return err
		}
		if errors.Is(err, stream.ErrProtocolMismatch) || errors.Is(err, errHostDisconnected) {
			s.resetAttempt()
			s.cancel()
			return err
		}
		if s.ctx.Err() != nil {
			return nil
		}
		s.waitNativeDirect()
		if s.ctx.Err() != nil {
			return nil
		}
		select {
		case <-s.reconnectCh:
		default:
			if err != nil && s.cb.OnStatus != nil {
				s.cb.OnStatus(fmt.Sprintf(Localized("连接中断（%v），正在重试…", "Disconnected (%v). Retrying…"), err))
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
	s.stopFileClipboard()
	s.mainDisplay.Store(false)
	s.peerHandover.Store(false)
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

	s.finishDisplayOperation(s.displayOperation.Load())
	s.connected.Store(false)
	s.inputPolicyMu.Lock()
	clear(s.heldKeys)
	clear(s.heldButtons)
	s.inputGamepads = 0
	s.inputPolicyMu.Unlock()
	s.gotFirstFrame.Store(false)
	s.frameCounter.Store(0)

	s.audio.received.Store(0)
	s.audio.missing.Store(0)
	if s.cb.OnDisplay != nil {
		s.cb.OnDisplay("")
	}
	if s.cb.OnDisplays != nil {
		s.cb.OnDisplays(nil)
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
	s.hostAudioFailed, s.pipeline = false, ""
	s.lastPongAt = time.Time{}
	s.lastFPS, s.lastBitrateKbps = -1, -1
	s.fpsHistory, s.rttHistory = nil, nil
	s.lastModeLabel, s.lastModeID = "", ""
	s.lastRTTMs = -1
	s.pingAt = time.Time{}
	s.gapBudget = gapBudget{}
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
		s.cb.OnStatus(fmt.Sprintf(Localized("正在连接 %s...", "Connecting to %s…"), s.cfg.DeviceName))
	}

	wsURL := stream.ControllerSignalURL(s.cfg.ServerURL)
	hdr := http.Header{"Authorization": {"Bearer " + s.cfg.Token}}

	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, wsURL, hdr)
	cancel()
	if err != nil && resp != nil {
		return fmt.Errorf(Localized("信令握手失败 HTTP %d", "Signaling handshake failed HTTP %d"), resp.StatusCode)
	}
	if err != nil {
		return fmt.Errorf(Localized("信令连接失败: %w", "Signaling connection failed: %w"), err)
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

	// A proxy can complete the upgrade without forwarding the server greeting.
	ready := false
	timeout := time.AfterFunc(10*time.Second, func() { _ = conn.Close() })
	defer timeout.Stop()
	for {
		_, raw, err := stream.ReadWS(conn)
		if err != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			if !ready {
				return fmt.Errorf("%s", Localized("未收到信令服务就绪消息", "No signaling welcome received"))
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
			if ready {
				continue
			}
			if msg.ProtocolVersion != 0 && msg.ProtocolVersion != stream.ProtocolVersion {
				timeout.Stop()
				errMsg := fmt.Sprintf("%s (protocol v%d != v%d)", Localized("协议版本不匹配，请更新客户端或服务端", "Protocol version mismatch. Please update client or server"), msg.ProtocolVersion, stream.ProtocolVersion)
				if s.cb.OnError != nil {
					s.cb.OnError(errMsg)
				}
				return fmt.Errorf("%w: %s", stream.ErrProtocolMismatch, errMsg)
			}
			ready = true
			timeout.Stop()
			mode := s.preferredTransport()
			if s.handover != nil && msg.DirectUpgrade && (mode == "" || mode == "auto") && !s.initialRelayTried.Swap(true) {
				mode = "ws-relay"
			}
			if s.retryViaRelay.Swap(false) && (mode == "" || mode == "auto") {
				mode = "ws-relay"
			}
			switch mode {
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
		case "host.disconnect":
			if msg.From == s.cfg.DeviceID {
				if s.cb.OnError != nil {
					s.cb.OnError(errHostDisconnected.Error())
				}
				return errHostDisconnected
			}
		case "rtc.error":
			s.clearQUICTimer()
			s.clearP2PTimer()
			switch msg.Error {
			case "host_remote_control_disabled":
				s.reconnectAttempt(a, Localized("目标设备未开启被控权限，正在重试...", "Remote access disabled. Retrying…"))
				return nil
			case "target_offline":
				s.reconnectAttempt(a, Localized("设备离线，等待重新上线...", "Waiting for device to come online…"))
				return nil
			default:
				s.reconnectAttempt(a, Localized("连接异常 (", "Connection error (")+msg.Error+Localized(")，正在自动重连...", "). Reconnecting…"))
				return nil
			}
		}
	}
}

var errHostDisconnected = errors.New("remote device ended the session")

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
	servers, _ := iceconfig.Fetch(s.ctx, s.cfg.ServerURL, s.cfg.Token)
	if len(servers) == 0 {
		return iceconfig.Fallback()
	}
	return servers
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
	var pkt struct {
		TS          int64                     `json:"ts"`
		AudioFailed bool                      `json:"audio_failed"`
		Capture     *int                      `json:"capture_fps"`
		Send        *int                      `json:"send_fps"`
		OS          string                    `json:"os"`
		Quality     string                    `json:"quality"`
		FPS         int                       `json:"fps_cap"`
		Bitrate     int                       `json:"bitrate_kbps"`
		Pipeline    string                    `json:"pipeline"`
		Chroma444   bool                      `json:"chroma_444"`
		ActiveID    uint32                    `json:"active_id"`
		Displays    []displayprotocol.Display `json:"displays"`
		Text        string                    `json:"text"`
		Type        string                    `json:"type"`
		Status      string                    `json:"status"`
		messages.Fields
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
	if s.handleFileClipboard(pkt.Type, raw) {
		return
	}
	if pkt.ErrorCode != "" {
		pkt.Error = messages.Text(pkt.ErrorCode, pkt.ErrorArgs, pkt.ErrorCode, english.Load())
	}
	if pkt.MessageCode != "" {
		pkt.Message = messages.Text(pkt.MessageCode, pkt.MessageArgs, pkt.MessageCode, english.Load())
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
		if !s.ViewOnly() && s.cb.OnGamepadRumble != nil {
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
			s.notifyTransientStatus(Localized("远端显卡不支持 4:4:4 硬编，已自动回退 4:2:0", "Remote GPU lacks 4:4:4 encoding. Switched to 4:2:0"), 3*time.Second)
		}
		w := &s.attempt.Load().watch
		w.mu.Lock()
		w.demandOnly = strings.Contains(pkt.Pipeline, "ddagrab")
		w.failed = pkt.Error != ""
		if w.failed {
			w.presented = false
		}
		w.mu.Unlock()
		if pkt.Error != "" && s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("被控端采集异常: ", "Host capture error: ") + pkt.Error)
		}
	}
	if pkt.Type == "stream.state" && s.cb.OnStreamState != nil {
		s.modeMu.Lock()
		s.pipeline = pkt.Pipeline
		s.hostAudioFailed = false
		s.modeMu.Unlock()
		s.cb.OnStreamState(pkt.Quality, pkt.FPS, pkt.Bitrate, pkt.Pipeline)
		return
	}
	if pkt.Type == "displays.list" {
		name := ""
		maxHz := 0
		main := false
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
				main = d.IsMain && !d.Managed
				name = label
				maxHz = d.RefreshRate
				if len(pkt.Displays) > 1 {
					s.nextDisplay.Store(pkt.Displays[(i+1)%len(pkt.Displays)].ID)
				}
			}
		}
		s.mainDisplay.Store(main)
		SetNativeMaxFPS(maxHz)
		if s.cb.OnDisplays != nil {
			s.cb.OnDisplays(tabs)
		}
		if s.cb.OnDisplay != nil {
			s.cb.OnDisplay(name)
		}
		return
	}
	if pkt.Type == "transport.capabilities" {
		s.peerHandover.Store(true)
		return
	}
	if pkt.Type == "clipboard.text" {
		if !s.ViewOnly() && s.cfg.ClipboardEnabled && s.cb.OnClipboard != nil && pkt.Text != "" && !strings.ContainsRune(pkt.Text, 0) {
			s.cb.OnClipboard(pkt.Text)
		}
		return
	}
	if pkt.Type == "clipboard.image.start" {
		if !s.ViewOnly() && s.cfg.ClipboardEnabled {
			s.clipImgAsm.start(pkt.ID, pkt.Hash, pkt.Size, pkt.Chunks)
		}
		return
	}
	if pkt.Type == "clipboard.image.chunk" {
		if !s.ViewOnly() && s.cfg.ClipboardEnabled {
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
	if pkt.Type == "host.status" && pkt.Status == "ok" && pkt.ErrorCode == "h265_fallback" {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("H.265 编码未启用，已回退: ", "H.265 unavailable. Using fallback: ") + pkt.Error)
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
			msg := Localized("文件已发送至远端 Downloads/XDesk", "File sent to Downloads/XDesk on remote device")
			if pkt.Path != "" {
				msg = Localized("已发送至远端: ", "Sent to remote device: ") + pkt.Path
			}
			s.notifyTransientStatus(msg, 3*time.Second)
		} else if pkt.Error != "" {
			s.notifyTransientStatus(Localized("文件传输失败: ", "Transfer failed: ")+pkt.Error, 3*time.Second)
		}
		return
	}
	if pkt.Type == "host.status" && pkt.Status == "error" && pkt.Error != "" {
		if s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("被控端采集异常: ", "Host capture error: ") + pkt.Error)
		}
	}
}

func (s *Session) RemoteOS() string {
	if active := s.routed(); active != s {
		return active.RemoteOS()
	}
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
