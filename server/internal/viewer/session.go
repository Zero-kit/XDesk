package viewer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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
	ClipboardMode       string
	DeviceOS            string
	ABREnabled          bool
	VideoLimitKbps      int
	CmdCtrlSwap         bool
	Chroma444           bool
	Codec               string
	AV1                 bool        // Viewer can decode AV1, including a fixed-codec mobile share.
	DisableHEVC         bool        // Viewer cannot decode HEVC, including AV1 fallback.
	AV1MaxFPS           int         // Decoder capability for the active display. -1 unsupported, 0 unknown.
	DeviceRefresh       int         // Refresh rate of the remote display, when reported.
	ProbeAV1            func() bool // Optional deferred local hardware check after changing quality.
	AV1Unavailable      bool        // An explicit AV1 request failed the local capability check.
	HDR10Unavailable    bool        // An explicit HDR request failed the local capability check.
	HDR10               bool        // HEVC Main10 with PQ on QUIC or relay only.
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
	OnDisplays                func([]DisplayTab)
	OnPCM                     func([]int16)
	OnStreamState             func(quality string, fps, bitrate int, pipeline string)
	OnRemoteCursorUnavailable func()
	OnChroma444               func(requested, active bool)
	OnDisplay                 func(string)
	OnClipboard               func(string)
	OnClipboardImage          func([]byte)
	OnVideoFrame              func(data []byte, codec string)
	OnHDR10                   func(active bool)
	OnVideoPresented          func()
	OnStatus                  func(status string)
	OnNotice                  func(message string) // Optional transient UI separate from connection state.
	OnStats                   func(statsLine string)
	OnCursorShape             func(shape string)
	OnCursorImage             func(pngBase64 string, hotX, hotY int)
	OnCursorState             func(locked bool, x, y int) // Capture-relative 0..65535, or (-1, -1) without an unlock target.
	OnVideoRotation           func(degrees int)
	OnGamepadRumble           func(index int, large, small uint8)
	OnError                   func(msg string)
}

type signalingMsg struct {
	SuccessorSessionID string          `json:"successor_session_id,omitempty"`
	Type               string          `json:"type"`
	From               string          `json:"from,omitempty"`
	To                 string          `json:"to,omitempty"`
	SessionID          string          `json:"session_id,omitempty"`
	Candidate          bool            `json:"candidate,omitempty"`
	CandidateFor       string          `json:"candidate_for,omitempty"`
	Payload            json.RawMessage `json:"payload,omitempty"`
	Error              string          `json:"error,omitempty"`
}

type Session struct {
	cfg                  Config
	cb                   Callbacks
	attempt              atomic.Pointer[attempt]
	displayOperation     atomic.Pointer[displayOperation]
	nextDisplayOperation atomic.Uint64
	handover             *nativeHandover
	candidateFor         string
	probeReady           func() // signals that control and input can accompany the first video frame
	probeHDR10           bool   // Do not replace an active HDR stream with an SDR-only RTC candidate.
	probeCodec           string // initial codec for seamless handover, guarded by prefsMu
	upload               atomic.Pointer[fileUpload]
	mainDisplay          atomic.Bool
	activeDisplayKnown   atomic.Bool
	canSendCAD           atomic.Bool
	fixedShare           atomic.Bool
	clipboardMode        atomic.Uint32
	privacyMode          atomic.Bool
	privacyPending       atomic.Pointer[privacyRequest]
	decoderRefresh       decoderRefresh
	preferenceWrites     nativePreferenceWrites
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
	relayWS *relayWriter

	quicMu      sync.Mutex
	quicClient  *qstream.ClientConn
	quicTimerMu sync.Mutex
	quicTimer   *time.Timer

	modeMu          sync.RWMutex
	transportMode   string // "quic" | "p2p" | "ws-relay"
	remoteIP        string
	remoteOS        string
	activeCodec     string
	hostAudioFailed bool
	hostTargetKbps  int
	hostFPS         int
	directICE       bool // Both selected ICE candidates are known to be non-relay.
	hostEncoderKbps int
	hostRate        av1HostRate // latest independent capture/send sample, guarded by modeMu
	hostSendKbps    int
	pipeline        string
	lastPongAt      time.Time
	lastRTTMs       int64
	lastFPS         int
	lastBitrateKbps int
	lastModeLabel   string
	lastModeID      string
	fpsHistory      []int
	rttHistory      []int
	pingAt          time.Time
	gapBudget       gapBudget
	wsRelaySince    time.Time
	connected       atomic.Bool
	gotFirstFrame   atomic.Bool
	retryViaRelay   atomic.Bool
	hidden          atomic.Bool
	preferH264      atomic.Bool
	hdr10Active     atomic.Bool
	hdr10Notified   atomic.Bool
	av1             *av1Capability
	hdr10Rejected   *atomic.Bool // Local output failure applies to every route of this viewer.
	codecRejected   atomic.Bool
	remoteCursor    atomic.Bool
	viewOnly        atomic.Bool
	inputGamepads   uint32
	gamepadSeq      uint32
	gamepadPending  atomic.Bool
	gamepadWake     chan struct{}
	gamepads        [4]gamepadReport
	feedback        gamepadFeedback
	gamepadBlurred  atomic.Bool
	inputPolicyMu   sync.Mutex
	inputRelease    atomic.Uint32 // Focus/visibility edge awaiting the input lock.
	heldKeys        keyBindings
	heldButtons     map[int]bool
	chroma444       atomic.Bool
	cmdCtrlSwap     atomic.Bool
	clipImgAsm      stream.ClipboardImageAssembler
	fileClipboard   *stream.ClipboardLink
	fileClipboardMu sync.Mutex

	nextDisplay atomic.Uint32
	videoSSRC   atomic.Uint32
	earlyICE    []webrtc.ICECandidateInit

	p2pTimerMu sync.Mutex
	p2pTimer   *time.Timer

	frameCounter  atomic.Int64
	byteCounter   atomic.Int64
	mediaBytes    *atomic.Uint64 // shared by the active and probing transports
	droppedFrames atomic.Int64
	inputOpen     atomic.Bool
	ctrlOpen      atomic.Bool
	inputSent     atomic.Int64
	rxCount       atomic.Int64

	audio          audioPlayback
	prefsMu        sync.Mutex
	quality        string
	ceilingQuality string
	fpsCap         int
	abrBadStreak   int
	abrGoodStreak  int
	abrLastSwitch  time.Time

	mouse       mouseMotion
	mouseWake   chan struct{}
	reconnectCh chan struct{}

	cursorCacheMu sync.Mutex
	cursorCache   map[string]cachedCursorImg
	cursorOrder   []string

	uploadGate chan struct{}

	closedOnce sync.Once
}

func randomSessionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "v_" + hex.EncodeToString(b[:])
}

func NewSession(cfg Config, cb Callbacks) *Session {
	cfg.HDR10 = cfg.HDR10 && !cfg.DisableHEVC
	cfg.AV1 = !cfg.AV1Unavailable && (cfg.AV1 || strings.EqualFold(strings.TrimSpace(cfg.Codec), "av1"))
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	s := &Session{
		cfg:           cfg,
		mediaBytes:    new(atomic.Uint64),
		hdr10Rejected: new(atomic.Bool),
		av1:           new(av1Capability),
		audio:         audioPlayback{enabled: cfg.AudioEnabled, play: cb.OnPCM},
		cb:            cb,

		transportMode:   "p2p",
		lastRTTMs:       -1,
		lastFPS:         -1,
		lastBitrateKbps: -1,
		hostSendKbps:    -1,
		quality:         cfg.Quality,
		ceilingQuality:  cfg.Quality,
		fpsCap:          cfg.FPSCap,
		mouseWake:       make(chan struct{}, 1),
		gamepadWake:     make(chan struct{}, 1),
		uploadGate:      make(chan struct{}, 1),
		reconnectCh:     make(chan struct{}, 1),
	}
	s.av1.root = s
	s.av1.available.Store(cfg.AV1)
	s.av1.display.Store(&av1Display{cfg.AV1MaxFPS, cfg.DeviceRefresh})
	s.remoteOS = strings.ToLower(strings.TrimSpace(cfg.DeviceOS))
	s.fixedShare.Store(IsMobileShare(s.remoteOS))
	s.viewOnly.Store(cfg.ViewOnly || s.fixedShare.Load())
	s.clipboardMode.Store(parseClipboardMode(cfg.ClipboardMode))
	s.cmdCtrlSwap.Store(cfg.CmdCtrlSwap)
	s.chroma444.Store(cfg.Chroma444 && !s.fixedShare.Load())
	s.preferH264.Store(!s.fixedShare.Load() && strings.EqualFold(strings.TrimSpace(cfg.Codec), "h264"))
	s.attempt.Store(newAttempt())
	if cfg.ParallelDirect {
		s.handover = &nativeHandover{original: cb}
		s.cb = gatedCallbacks(func() bool { return s.handover.active.Load() == nil }, cb)
		if cb.OnVideoFrame != nil {
			s.cb.OnVideoFrame = func(data []byte, codec string) {
				s.handover.frameMu.Lock()
				defer s.handover.frameMu.Unlock()
				if s.handover.active.Load() == nil {
					s.notifyHDR10(s.hdr10Active.Load(), cb.OnHDR10)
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
	defer s.stopRumble()
	go s.mouseMoveLoop()
	go s.statsLoop()
	// The root polls once and routes input to the current transport.
	if s.candidateFor == "" {
		go s.gamepadLoop()
	}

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
		// Switching away from a failed direct path or honoring a user's
		// route choice needs no redial delay. The fresh attempt has no
		// such exemption if signaling or the replacement relay fails.
		previous := s.attempt.Load()
		switching := previous.codecRetry.Load() || previous.switchRoute.Load()
		s.resetAttempt()
		if switching {
			continue
		}
		select {
		case <-s.ctx.Done():
			return nil
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Session) resetAttempt() {
	s.attempt.Store(newAttempt())
	s.connected.Store(false)
	s.stopRumble()
	if upload := s.upload.Load(); upload != nil {
		upload.finish("", errors.New(Localized("会话已断开", "Session disconnected")))
	}
	s.stopFileClipboard()
	s.privacyPending.Store(nil)
	s.privacyMode.Store(false)
	s.canSendCAD.Store(false)
	s.mainDisplay.Store(false)
	s.activeDisplayKnown.Store(false)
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

	s.closeRelay()

	s.quicMu.Lock()
	if s.quicClient != nil {
		s.quicClient.Close()
		s.quicClient = nil
	}
	s.quicMu.Unlock()

	s.finishDisplayOperation(s.displayOperation.Load())
	s.inputPolicyMu.Lock()
	s.inputRelease.Store(0)
	clear(s.heldKeys)
	clear(s.heldButtons)
	s.mouse.reset()
	s.inputGamepads = 0
	s.clearGamepadRetries()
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
	s.hdr10Active.Store(false)
	s.codecRejected.Store(false)
	s.hostAudioFailed, s.pipeline = false, ""
	s.hostTargetKbps, s.hostEncoderKbps, s.hostSendKbps = 0, 0, -1
	s.hostFPS, s.directICE = 0, false
	s.hostRate = av1HostRate{}
	s.lastPongAt = time.Time{}
	s.lastFPS, s.lastBitrateKbps = -1, -1
	s.fpsHistory, s.rttHistory = nil, nil
	s.lastModeLabel, s.lastModeID = "", ""
	s.lastRTTMs = -1
	s.pingAt = time.Time{}
	s.gapBudget = gapBudget{}
	s.wsRelaySince = time.Time{}
	s.modeMu.Unlock()
	s.configureMouse()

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
	conn, err := stream.DialSignaling(s.ctx, wsURL, s.cfg.Token)
	if errors.Is(err, stream.ErrProtocolMismatch) {
		if s.cb.OnError != nil {
			s.cb.OnError(Localized("信令握手异常，请检查服务地址并同步更新各端", "Invalid signaling handshake. Check the server address and update all devices"))
		}
		return err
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

	mode := s.preferredTransport()
	// Mobile screen shares have no display list or secondary capture.
	// Start direct instead of waiting for an impossible relay promotion.
	if s.handover != nil && !s.fixedShare.Load() && (mode == "" || mode == "auto") && !s.initialRelayTried.Swap(true) {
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

	read := stream.NewWSReader(conn)
	for {
		_, raw, err := read()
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

// Let teardown continue in the background if a transport stalls.
func waitForShutdown(timeout time.Duration, fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (s *Session) Close() {
	s.closedOnce.Do(func() {
		s.routed().stopRumble()
		if s.cancel != nil {
			// Closing the signaling socket via its context interrupts a
			// blocked hangup, including one waiting on an earlier writer.
			fallback := time.AfterFunc(250*time.Millisecond, s.cancel)
			defer fallback.Stop()
		}
		s.privacyPending.Store(nil)
		s.audio.set(false)
		s.clearQUICTimer()
		s.clearP2PTimer()
		waitForShutdown(100*time.Millisecond, s.closeInput)
		s.drainRelay()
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

		s.closeRelay()

		s.quicMu.Lock()
		if s.quicClient != nil {
			s.quicClient.Close()
			s.quicClient = nil
		}
		s.quicMu.Unlock()
		s.preferenceWrites.drain()
	})
}

func (s *Session) fetchICEServers() []webrtc.ICEServer {
	ctx := s.ctx
	if s.candidateFor != "" {
		// A probe can try LAN host candidates even if the ICE endpoint
		// stalls. Keep the full lookup budget for foreground TURN sessions.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Second)
		defer cancel()
	}
	servers, _ := iceconfig.Fetch(ctx, s.cfg.ServerURL, s.cfg.Token)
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
		TS                int64                     `json:"ts"`
		AudioFailed       bool                      `json:"audio_failed"`
		VideoSendKbps     *int                      `json:"video_send_kbps"`
		TargetKbps        int                       `json:"target_kbps"`
		EncoderKbps       int                       `json:"encoder_kbps"`
		Capture           *int                      `json:"capture_fps"`
		Send              *int                      `json:"send_fps"`
		OS                string                    `json:"os"`
		Quality           string                    `json:"quality"`
		FPS               int                       `json:"fps_cap"`
		Bitrate           int                       `json:"bitrate_kbps"`
		Pipeline          string                    `json:"pipeline"`
		AV1Overloaded     bool                      `json:"av1_overloaded"`
		AV1Fallback       bool                      `json:"av1_fallback"`
		Chroma444         bool                      `json:"chroma_444"`
		CursorUnavailable bool                      `json:"remote_cursor_unavailable"`
		Requested444      bool                      `json:"requested_chroma_444"`
		CanSendCAD        bool                      `json:"can_send_cad"`
		ActiveID          uint32                    `json:"active_id"`
		Displays          []displayprotocol.Display `json:"displays"`
		Text              string                    `json:"text"`
		Type              string                    `json:"type"`
		Status            string                    `json:"status"`
		messages.Fields
		Error    string          `json:"error"`
		OK       bool            `json:"ok"`
		Enabled  *bool           `json:"enabled"`
		Complete *bool           `json:"complete"`
		Path     string          `json:"path"`
		Shape    string          `json:"shape"`
		PNG      string          `json:"png"`
		Cached   bool            `json:"cached"`
		HotX     int             `json:"hot_x"`
		HotY     int             `json:"hot_y"`
		Locked   *bool           `json:"locked"`
		X        json.RawMessage `json:"x"`
		Y        json.RawMessage `json:"y"`
		Degrees  int             `json:"degrees"`
		Width    int             `json:"width"`
		Height   int             `json:"height"`
		Restored bool            `json:"restored"`
		ID       string          `json:"id"`
		Hash     string          `json:"hash"`
		Size     int             `json:"size"`
		Chunks   int             `json:"chunks"`
		Index    int             `json:"index"`
		Data     string          `json:"data"`
		Offset   int64           `json:"offset"`
		I        *int            `json:"i"`
		Large    uint8           `json:"large"`
		Small    uint8           `json:"small"`
		Message  string          `json:"message"`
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
	if pkt.Type == "privacy.state" {
		if pkt.Enabled != nil && pkt.Complete != nil {
			s.receivePrivacyState(pkt.ID, *pkt.Enabled, *pkt.Complete)
		}
		return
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
		if pkt.I != nil {
			s.receiveRumble(*pkt.I, pkt.Large, pkt.Small)
		}
		return
	}
	if (pkt.Type == "gp.notice" || pkt.Type == "shortcut.notice") && pkt.Message != "" {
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
			x, y := -1, -1
			// A missing or malformed coordinate must never prevent unlocking
			// or silently turn into a jump to the desktop's top-left corner.
			if !*pkt.Locked && len(pkt.X) <= 5 && len(pkt.Y) <= 5 {
				u, xErr := strconv.ParseUint(string(pkt.X), 10, 16)
				v, yErr := strconv.ParseUint(string(pkt.Y), 10, 16)
				if xErr == nil && yErr == nil {
					x, y = int(u), int(v)
				}
			}
			s.cb.OnCursorState(*pkt.Locked, x, y)
		}
		return
	}
	if pkt.Type == "relay.pong" {
		s.modeMu.Lock()
		if s.pingAt.After(s.lastPongAt) && pkt.TS == s.pingAt.UnixMilli() {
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
		s.hostSendKbps = -1
		if pkt.Send != nil {
			s.hostRate = av1HostRate{at: time.Now(), sent: *pkt.Send}
			if pkt.Capture != nil {
				s.hostRate.captured = *pkt.Capture
			}
		}
		if pkt.VideoSendKbps != nil {
			s.hostSendKbps = *pkt.VideoSendKbps
		}
		s.modeMu.Unlock()
		if pkt.AV1Overloaded {
			s.noteAV1Overload(s.VideoOwner(), av1HostOverloaded)
		}
		return
	}
	if pkt.Type == "stream.state" {
		// Only a matching host acknowledgement can establish an encoder
		// fallback. A delayed frame from before a preferences change cannot.
		if pkt.AV1Fallback && pkt.Error == "" && pkt.Pipeline != "" && !s.fixedShare.Load() && s.routed() == s &&
			(s.candidateFor == "" || s.promotedDirect.Load()) {
			s.av1.failure.CompareAndSwap(0, av1HostFallback)
		}
		s.canSendCAD.Store(pkt.CanSendCAD && strings.EqualFold(pkt.OS, "windows"))
		if pkt.OS != "" {
			deviceOS := strings.ToLower(strings.TrimSpace(pkt.OS))
			s.modeMu.Lock()
			s.remoteOS = deviceOS
			s.modeMu.Unlock()
			if IsMobileShare(deviceOS) && !s.fixedShare.Swap(true) {
				s.chroma444.Store(false)
				s.SetViewOnly(true)
			}
		}
		if pkt.CursorUnavailable && pkt.Pipeline != "" && pkt.Error == "" && !s.fixedShare.Load() && s.remoteCursor.CompareAndSwap(true, false) {
			if s.cb.OnRemoteCursorUnavailable != nil {
				s.cb.OnRemoteCursorUnavailable()
			}
			s.notifyTransientStatus(Localized("编码器不支持远程光标，已恢复本地指针", "Remote cursor unavailable. Using the local pointer."), 3*time.Second)
		}
		// A relay can deliver its initial 4:2:0 pipeline before receiving
		// our preferences. Only the matching request can confirm a fallback.
		if pkt.Pipeline != "" && pkt.Error == "" && !s.fixedShare.Load() && pkt.Requested444 == s.chroma444.Load() {
			if pkt.Requested444 && !pkt.Chroma444 && s.chroma444.CompareAndSwap(true, false) {
				// Drop the temporary AVC constraint on variable-codec
				// transports, without altering the user's stored preference.
				if s.routed() == s && (s.candidateFor == "" || s.promotedDirect.Load()) && s.getMode() != "p2p" {
					s.applyStreamPrefs("", 0, false)
				}
				s.notifyTransientStatus(Localized("当前串流不支持 4:4:4，已回退到 4:2:0", "4:4:4 unavailable on this stream. Switched to 4:2:0"), 3*time.Second)
			}
			if s.cb.OnChroma444 != nil {
				s.cb.OnChroma444(pkt.Requested444, pkt.Chroma444)
			}
		}
		w := &s.attempt.Load().watch
		w.mu.Lock()
		w.demandOnly = strings.Contains(pkt.Pipeline, "ddagrab")
		w.idleRefresh = strings.HasPrefix(pkt.Pipeline, "ScreenCaptureKit + VideoToolbox")
		w.failed = pkt.Error != ""
		if w.failed {
			w.presented = false
		}
		w.mu.Unlock()
		if pkt.Error != "" && s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("被控端采集异常: ", "Host capture error: ") + pkt.Error)
		}
		s.modeMu.Lock()
		s.pipeline = pkt.Pipeline
		s.hostTargetKbps, s.hostEncoderKbps = pkt.TargetKbps, pkt.EncoderKbps
		s.hostFPS = pkt.FPS
		if pkt.FPS == 0 {
			s.hostAudioFailed = false
			s.hostSendKbps = -1
		}
		s.modeMu.Unlock()
		s.configureMouse()
		if s.cb.OnStreamState != nil {
			s.cb.OnStreamState(pkt.Quality, pkt.FPS, pkt.Bitrate, pkt.Pipeline)
		}
		return
	}
	if pkt.Type == "displays.list" {
		name := ""
		maxHz := 0
		main, known := false, false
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
				known = true
				main = d.IsMain && !d.Managed
				name = label
				maxHz = d.RefreshRate
				if len(pkt.Displays) > 1 {
					s.nextDisplay.Store(pkt.Displays[(i+1)%len(pkt.Displays)].ID)
				}
			}
		}
		s.mainDisplay.Store(main)
		s.activeDisplayKnown.Store(known)
		SetNativeMaxFPS(maxHz)
		if s.cb.OnDisplays != nil {
			s.cb.OnDisplays(tabs)
		}
		if s.cb.OnDisplay != nil {
			s.cb.OnDisplay(name)
		}
		return
	}
	if pkt.Type == "clipboard.text" {
		if s.effectiveClipboard() != clipOff && s.cb.OnClipboard != nil && pkt.Text != "" && !strings.ContainsRune(pkt.Text, 0) {
			s.cb.OnClipboard(pkt.Text)
		}
		return
	}
	if pkt.Type == "clipboard.image.start" {
		if s.clipboardImages() {
			s.clipImgAsm.Start(pkt.ID, pkt.Hash, pkt.Size, pkt.Chunks)
		}
		return
	}
	if pkt.Type == "clipboard.image.chunk" {
		if s.clipboardImages() {
			if pngBytes, _, done := s.clipImgAsm.Add(pkt.ID, pkt.Index, pkt.Data); done && s.cb.OnClipboardImage != nil {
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
	if pkt.Type == "file.probe.res" || pkt.Type == "file.ack" {
		upload := s.upload.Load()
		if upload == nil || upload.id != pkt.ID {
			return
		}
		if pkt.Type == "file.probe.res" {
			select {
			case upload.offset <- pkt.Offset:
			default:
			}
		} else if pkt.OK {
			upload.finish(pkt.Path, nil)
		} else {
			msg := Localized("文件传输失败", "Transfer failed")
			if pkt.Error != "" {
				msg += ": " + pkt.Error
			}
			upload.finish("", errors.New(msg))
		}
		return
	}
	if pkt.Type == "host.status" && pkt.Status == "error" && pkt.Error != "" {
		if (pkt.Error == "av1_unavailable" || pkt.Error == "hevc_unavailable") && !s.fixedScreenShare() && !s.preferH264.Load() {
			if s.routed() == s {
				if pkt.Error == "av1_unavailable" {
					s.rejectAV1(av1HostFallback)
				} else {
					s.PreferH264()
				}
			}
			return
		}
		if s.cb.OnStatus != nil {
			s.cb.OnStatus(Localized("被控端采集异常: ", "Host capture error: ") + pkt.Error)
		}
	}
}

// IsMobileShare recognizes mobile OS names with optional versions, such as
// Android 14. These hosts share a single view-only encoder among all viewers.
func IsMobileShare(os string) bool {
	name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(os)), " ")
	switch name {
	case "android", "ios", "iphone", "ipad", "ipados":
		return true
	}
	return false
}

func (s *Session) fixedScreenShare() bool { return s.routed().fixedShare.Load() }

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
