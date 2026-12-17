package hostagent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/qstream"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/quic-go/quic-go"
)

type Config struct {
	ServerURL        string
	Token            string
	Username         string
	Password         string
	DeviceID         string
	DeviceName       string
	FPS              int
	BitrateKbps      int
	LockOnDisconnect     bool
	VirtualDisplay       bool
	VirtualDisplayWidth  int
	VirtualDisplayHeight int
	PrivacyScreen        bool
}

type signalingEnvelope struct {
	Type        string          `json:"type"`
	From        string          `json:"from,omitempty"`
	To          string          `json:"to,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	DeviceID    string          `json:"device_id,omitempty"`
	Resolution  string          `json:"resolution,omitempty"`
	RefreshRate int             `json:"refresh_rate,omitempty"`
	Codecs      string          `json:"codecs,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

type peerSession struct {
	pc                *webrtc.PeerConnection
	cancel            context.CancelFunc
	ctrlCh            *webrtc.DataChannel
	ctrlLock          sync.Mutex
	relayWS           *websocket.Conn
	relayCtrlCh       chan []byte
	relayMediaCh      chan []byte
	quicConn          *qstream.HostConn
	quicClose         func()
	videoTrack        SampleWriter
	audioTrack        SampleWriter
	rootCtx           context.Context
	capCancel         context.CancelFunc
	capDone           chan struct{}
	capLock           sync.Mutex
	activeDisplayID   uint32
	targetFPS         int
	targetBitrateKbps int
	clipMu            sync.Mutex
	lastClipHash      string
}

var (
	captureStatusMu  sync.RWMutex
	captureStatusFns = make(map[*peerSession]func(status, detail string))
	videoRotationMu  sync.RWMutex
	videoRotationFns = make(map[*peerSession]func(degrees int))
)

func setCaptureStatusReporter(ps *peerSession, fn func(status, detail string)) {
	if ps == nil {
		return
	}
	captureStatusMu.Lock()
	if fn == nil {
		delete(captureStatusFns, ps)
	} else {
		captureStatusFns[ps] = fn
	}
	captureStatusMu.Unlock()
}

// ReportCaptureStatus broadcasts capture backend status/error to all active peer sessions.
func ReportCaptureStatus(status, detail string) {
	captureStatusMu.RLock()
	fns := make([]func(status, detail string), 0, len(captureStatusFns))
	for _, fn := range captureStatusFns {
		fns = append(fns, fn)
	}
	captureStatusMu.RUnlock()
	for _, fn := range fns {
		fn(status, detail)
	}
}

func setVideoRotationReporter(ps *peerSession, fn func(degrees int)) {
	if ps == nil {
		return
	}
	videoRotationMu.Lock()
	if fn == nil {
		delete(videoRotationFns, ps)
	} else {
		videoRotationFns[ps] = fn
	}
	videoRotationMu.Unlock()
}

// ReportVideoRotation broadcasts clockwise video rotation degrees to all active peer sessions.
func ReportVideoRotation(degrees int) {
	videoRotationMu.RLock()
	fns := make([]func(degrees int), 0, len(videoRotationFns))
	for _, fn := range videoRotationFns {
		fns = append(fns, fn)
	}
	videoRotationMu.RUnlock()
	for _, fn := range fns {
		fn(degrees)
	}
}

type quicSampleWriter struct {
	hc     *qstream.HostConn
	isHEVC atomic.Bool
}

func (w *quicSampleWriter) PreferHEVC() bool {
	return true
}

func (w *quicSampleWriter) SetActiveCodec(v bool) {
	w.isHEVC.Store(v)
}

func (w *quicSampleWriter) WriteSample(s media.Sample) error {
	if w.hc == nil || len(s.Data) == 0 {
		return nil
	}
	return w.hc.WriteVideoFrame(s.Data, w.isHEVC.Load())
}

type wsSampleWriter struct {
	ctx          context.Context
	ch           chan []byte
	frameType    byte
	startTime    time.Time
	droppedDelta atomic.Bool
	isHEVC       atomic.Bool
}

func (w *wsSampleWriter) SetActiveCodec(v bool) {
	w.isHEVC.Store(v)
}

func (w *wsSampleWriter) WriteSample(s media.Sample) error {
	if len(s.Data) == 0 || w.ctx.Err() != nil {
		return nil
	}
	var pkt []byte
	isKey := false
	if w.frameType == 0x01 {
		hevc := w.isHEVC.Load()
		for _, nalu := range SplitAnnexB(s.Data) {
			if len(nalu) > 0 {
				if hevc {
					nt := (nalu[0] >> 1) & 0x3F
					if nt == 19 || nt == 20 || nt == 21 || nt == 32 {
						isKey = true
						break
					}
				} else {
					nt := nalu[0] & 0x1F
					if nt == 5 || nt == 7 {
						isKey = true
						break
					}
				}
			}
		}
		if !isKey && w.droppedDelta.Load() {
			return nil
		}
		pkt = make([]byte, 6+len(s.Data))
		pkt[0] = 0x01
		if isKey {
			pkt[1] |= 0x01
		}
		if hevc {
			pkt[1] |= 0x02
		}
		elapsedMs := uint32(time.Since(w.startTime).Milliseconds())
		binary.BigEndian.PutUint32(pkt[2:6], elapsedMs)
		copy(pkt[6:], s.Data)
	} else {
		pkt = make([]byte, 1+len(s.Data))
		pkt[0] = 0x02
		copy(pkt[1:], s.Data)
	}

	select {
	case <-w.ctx.Done():
		return nil
	case w.ch <- pkt:
		if isKey {
			w.droppedDelta.Store(false)
		}
	default:
		if w.frameType == 0x01 && isKey {
			// Evict one stale frame to let the keyframe through promptly.
			select {
			case <-w.ch:
			default:
			}
			select {
			case <-w.ctx.Done():
			case w.ch <- pkt:
				w.droppedDelta.Store(false)
			default:
			}
		} else if w.frameType == 0x01 {
			w.droppedDelta.Store(true)
			RequestScreenKeyframe()
		}
	}
	return nil
}

type Agent struct {
	cfg        Config
	token      string
	iceMu      sync.RWMutex
	iceServers []webrtc.ICEServer
	wsMu       sync.Mutex
	ws         *websocket.Conn
	peersMu    sync.Mutex
	peers      map[string]*peerSession
}

func NewAgent(cfg Config) *Agent {
	cfg.ServerURL = strings.TrimRight(cfg.ServerURL, "/")
	if cfg.BitrateKbps <= 0 {
		cfg.BitrateKbps = 8000
	}
	if cfg.DeviceName == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "XDesk-Host"
		}
		cfg.DeviceName = host
	}
	if cfg.DeviceID == "" {
		buf := make([]byte, 4)
		_, _ = rand.Read(buf)
		cfg.DeviceID = "host_" + sanitizeID(cfg.DeviceName) + "_" + hex.EncodeToString(buf)
	}
	return &Agent{
		cfg:   cfg,
		peers: make(map[string]*peerSession),
	}
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func (a *Agent) effectiveFPS() int {
	if a.cfg.FPS > 0 {
		return a.cfg.FPS
	}
	hz := PrimaryRefreshRate()
	if hz <= 0 {
		return 60
	}
	if hz > 120 {
		return 120
	}
	return hz
}

func (a *Agent) Run(ctx context.Context) error {
	if a.cfg.PrivacyScreen {
		defer SetLocalAudioMuted(false)
	}
	if a.cfg.VirtualDisplay {
		vw, vh := a.cfg.VirtualDisplayWidth, a.cfg.VirtualDisplayHeight
		if vw <= 0 || vh <= 0 {
			vw, vh = 2560, 1440
		}
		if id := SetVirtualDisplay(true, vw, vh, 120); id != 0 {
			log.Printf("[host] virtual display enabled (id=%d, %dx%d @ 120Hz)", id, vw, vh)
		}
		defer SetVirtualDisplay(false, 0, 0, 0)
	}
	if strings.TrimSpace(a.cfg.Token) != "" {
		a.token = strings.TrimSpace(a.cfg.Token)
	} else if err := a.login(); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	a.fetchICE()
	if err := a.registerDevice(); err != nil {
		return fmt.Errorf("register device: %w", err)
	}
	log.Printf("[host] registered device id=%s name=%s (%s)", a.cfg.DeviceID, a.cfg.DeviceName, runtime.GOOS)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := a.runWebSocketLoop(ctx); err != nil && ctx.Err() == nil {
			log.Printf("[host] ws disconnected: %v (reconnecting in 3s)", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (a *Agent) login() error {
	body, _ := json.Marshal(map[string]string{
		"username":    a.cfg.Username,
		"password":    a.cfg.Password,
		"device_name": a.cfg.DeviceName + " (被控端)",
	})
	resp, err := http.Post(a.cfg.ServerURL+"/api/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct {
		Token string `json:"token"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK || out.Token == "" {
		return fmt.Errorf("http %d: %s", resp.StatusCode, out.Error)
	}
	a.token = out.Token
	return nil
}

func (a *Agent) getICEServers() []webrtc.ICEServer {
	a.iceMu.RLock()
	defer a.iceMu.RUnlock()
	out := make([]webrtc.ICEServer, len(a.iceServers))
	copy(out, a.iceServers)
	return out
}

func (a *Agent) fetchICE() {
	req, err := http.NewRequest(http.MethodGet, a.cfg.ServerURL+"/api/ice", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.iceMu.Lock()
		if len(a.iceServers) == 0 {
			a.iceServers = []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
		}
		a.iceMu.Unlock()
		return
	}
	defer resp.Body.Close()
	var out struct {
		ICEServers []struct {
			URLs       any    `json:"urls"`
			Username   string `json:"username"`
			Credential string `json:"credential"`
		} `json:"ice_servers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return
	}
	fresh := make([]webrtc.ICEServer, 0, len(out.ICEServers))
	for _, s := range out.ICEServers {
		var urls []string
		switch v := s.URLs.(type) {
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
			fresh = append(fresh, webrtc.ICEServer{
				URLs:       urls,
				Username:   s.Username,
				Credential: s.Credential,
			})
		}
	}
	if len(fresh) > 0 {
		a.iceMu.Lock()
		a.iceServers = fresh
		a.iceMu.Unlock()
	}
}

func (a *Agent) registerDevice() error {
	w, h := PrimaryScreenInfo()
	hz := PrimaryRefreshRate()
	body, _ := json.Marshal(map[string]any{
		"id":           a.cfg.DeviceID,
		"name":         a.cfg.DeviceName,
		"os":           runtime.GOOS,
		"gpu":          "Native Host Agent",
		"resolution":   fmt.Sprintf("%dx%d", w, h),
		"refresh_rate": hz,
		"codecs":       "H.264",
	})
	req, err := http.NewRequest(http.MethodPost, a.cfg.ServerURL+"/api/devices/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("register device http %d", resp.StatusCode)
	}
	return nil
}

func (a *Agent) runWebSocketLoop(ctx context.Context) error {
	a.fetchICE()
	wsURL := strings.Replace(a.cfg.ServerURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	wsURL += fmt.Sprintf(
		"/ws?token=%s&role=host&device_id=%s",
		url.QueryEscape(a.token),
		url.QueryEscape(a.cfg.DeviceID),
	)

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	a.wsMu.Lock()
	a.ws = conn
	a.wsMu.Unlock()
	defer func() {
		a.wsMu.Lock()
		a.ws = nil
		a.wsMu.Unlock()
		_ = conn.Close()
	}()

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				w, h := PrimaryScreenInfo()
				codecsStr := "H.264"
				if runtime.GOOS == "windows" {
					codecsStr = "H.264, H.265"
				}
				a.sendWS(signalingEnvelope{
					Type:        "device.heartbeat",
					Resolution:  fmt.Sprintf("%dx%d", w, h),
					RefreshRate: PrimaryRefreshRate(),
					Codecs:      codecsStr,
				})
			}
		}
	}()

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var env signalingEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		switch env.Type {
		case "ws.ready":
			log.Printf("[host] signaling ready, waiting for controller connections")
		case "rtc.offer":
			go a.handleOffer(ctx, env)
		case "quic.offer":
			go a.handleQUICOffer(ctx, env)
		case "relay.request":
			go a.handleRelayRequest(ctx, env)
		case "rtc.ice":
			a.handleRemoteICE(env)
		case "rtc.hangup":
			a.closePeer(env.From)
		}
	}
}

func (a *Agent) sendWS(env signalingEnvelope) {
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	if a.ws != nil {
		_ = a.ws.WriteJSON(env)
	}
}

func (a *Agent) handleOffer(rootCtx context.Context, env signalingEnvelope) {
	if env.From == "" {
		return
	}
	a.closePeer(env.From)

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: a.getICEServers()})
	if err != nil {
		log.Printf("[rtc] NewPeerConnection error: %v", err)
		return
	}

	videoTrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264},
		"video",
		"xdesk-stream",
	)
	if err != nil {
		_ = pc.Close()
		return
	}
	rtpSender, err := pc.AddTrack(videoTrack)
	if err != nil {
		_ = pc.Close()
		return
	}
	go func() {
		for {
			pkts, _, rtcpErr := rtpSender.ReadRTCP()
			if rtcpErr != nil {
				return
			}
			for _, pkt := range pkts {
				switch pkt.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					RequestScreenKeyframe()
				}
			}
		}
	}()

	audioTrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus},
		"audio",
		"xdesk-stream",
	)
	if err == nil {
		_, _ = pc.AddTrack(audioTrack)
	}

	sessCtx, cancel := context.WithCancel(rootCtx)
	ps := &peerSession{
		pc:         pc,
		cancel:     cancel,
		videoTrack: videoTrack,
		audioTrack: audioTrack,
		rootCtx:    sessCtx,
	}

	a.peersMu.Lock()
	a.peers[env.From] = ps
	a.peersMu.Unlock()

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		raw, _ := json.Marshal(c.ToJSON())
		a.sendWS(signalingEnvelope{
			Type:      "rtc.ice",
			To:        env.From,
			SessionID: env.SessionID,
			Payload:   raw,
		})
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("[rtc] peer=%s state=%s", env.From, state.String())
		if state == webrtc.PeerConnectionStateConnected {
			if a.cfg.PrivacyScreen {
				SetLocalAudioMuted(true)
			}
			a.switchDisplay(ps, ps.activeDisplayID)
			if audioTrack != nil && runtime.GOOS != "darwin" {
				go StartAudioCapture(sessCtx, audioTrack)
			}
		} else if state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateDisconnected {
			a.closePeer(env.From)
		}
	})

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == "input-rt" {
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				handleInputPacket(msg.Data)
			})
		} else if dc.Label() == "ctrl-reliable" {
			ps.ctrlLock.Lock()
			ps.ctrlCh = dc
			ps.ctrlLock.Unlock()

			dc.OnOpen(func() {
				a.sendDisplayList(ps)
				go a.runSmartMouseLoop(sessCtx, ps)
				go a.runClipboardSyncLoop(sessCtx, ps)
			})
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				a.handleControlPacket(ps, msg.Data)
			})
		}
	})

	var offer webrtc.SessionDescription
	if err := json.Unmarshal(env.Payload, &offer); err != nil {
		a.closePeer(env.From)
		return
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		a.closePeer(env.From)
		return
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		a.closePeer(env.From)
		return
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		a.closePeer(env.From)
		return
	}

	ansRaw, _ := json.Marshal(answer)
	a.sendWS(signalingEnvelope{
		Type:      "rtc.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   ansRaw,
	})
}

func (a *Agent) handleRemoteICE(env signalingEnvelope) {
	a.peersMu.Lock()
	ps := a.peers[env.From]
	a.peersMu.Unlock()
	if ps == nil {
		return
	}
	var cand webrtc.ICECandidateInit
	if err := json.Unmarshal(env.Payload, &cand); err == nil {
		_ = ps.pc.AddICECandidate(cand)
	}
}

func (a *Agent) handleRelayRequest(rootCtx context.Context, env signalingEnvelope) {
	if env.From == "" || env.SessionID == "" {
		return
	}
	a.closePeer(env.From)

	wsBase := strings.Replace(a.cfg.ServerURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	relayURL := fmt.Sprintf(
		"%s/ws/relay?token=%s&session_id=%s&role=host",
		wsBase,
		url.QueryEscape(a.token),
		url.QueryEscape(env.SessionID),
	)

	conn, _, err := websocket.DefaultDialer.DialContext(rootCtx, relayURL, nil)
	if err != nil {
		log.Printf("[ws-relay] host dial failed: %v", err)
		return
	}

	sessCtx, cancel := context.WithCancel(rootCtx)
	ctrlCh := make(chan []byte, 64)
	mediaCh := make(chan []byte, 8)
	now := time.Now()
	ps := &peerSession{
		cancel:       cancel,
		rootCtx:      sessCtx,
		relayWS:      conn,
		relayCtrlCh:  ctrlCh,
		relayMediaCh: mediaCh,
		videoTrack:   &wsSampleWriter{ctx: sessCtx, ch: mediaCh, frameType: 0x01, startTime: now},
		audioTrack:   &wsSampleWriter{ctx: sessCtx, ch: mediaCh, frameType: 0x02, startTime: now},
	}

	a.peersMu.Lock()
	a.peers[env.From] = ps
	a.peersMu.Unlock()

	log.Printf("[ws-relay] host connected peer=%s session=%s", env.From, env.SessionID)

	go func() {
		writeBin := func(msg []byte) bool {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			return conn.WriteMessage(websocket.BinaryMessage, msg) == nil
		}
		for {
			// Prioritize control/cursor messages over media frames.
			select {
			case msg := <-ctrlCh:
				if !writeBin(msg) {
					a.closePeer(env.From)
					return
				}
				continue
			default:
			}
			select {
			case <-sessCtx.Done():
				return
			case msg := <-ctrlCh:
				if !writeBin(msg) {
					a.closePeer(env.From)
					return
				}
			case msg := <-mediaCh:
				if !writeBin(msg) {
					a.closePeer(env.From)
					return
				}
			}
		}
	}()

	if a.cfg.PrivacyScreen {
		SetLocalAudioMuted(true)
	}
	a.switchDisplay(ps, ps.activeDisplayID)
	if ps.audioTrack != nil && runtime.GOOS != "darwin" {
		go StartAudioCapture(sessCtx, ps.audioTrack)
	}
	go a.runSmartMouseLoop(sessCtx, ps)
	go a.runClipboardSyncLoop(sessCtx, ps)

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			a.closePeer(env.From)
			return
		}
		if len(data) < 2 {
			continue
		}
		switch data[0] {
		case 0x04:
			handleInputPacket(data[1:])
		case 0x03:
			a.handleControlPacket(ps, data[1:])
		}
	}
}

func (a *Agent) handleQUICOffer(rootCtx context.Context, env signalingEnvelope) {
	if env.From == "" {
		return
	}
	a.closePeer(env.From)

	var req struct {
		AuthToken string `json:"auth_token"`
	}
	_ = json.Unmarshal(env.Payload, &req)
	if req.AuthToken == "" {
		return
	}

	cert, certHash, err := qstream.GeneratePinnedCert()
	if err != nil {
		log.Printf("[quic] cert gen failed: %v", err)
		return
	}

	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	if err != nil {
		log.Printf("[quic] ListenUDP failed: %v", err)
		return
	}

	var stunURLs []string
	for _, srv := range a.getICEServers() {
		for _, u := range srv.URLs {
			if strings.HasPrefix(strings.ToLower(u), "stun:") {
				stunURLs = append(stunURLs, u)
			}
		}
	}
	endpoints := qstream.DiscoverEndpoints(udpConn, stunURLs)

	tr := &quic.Transport{Conn: udpConn}
	ln, err := tr.Listen(qstream.ServerTLSConfig(cert), qstream.QUICConfig())
	if err != nil {
		_ = tr.Close()
		_ = udpConn.Close()
		log.Printf("[quic] Listen failed: %v", err)
		return
	}

	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			_ = ln.Close()
			_ = tr.Close()
			_ = udpConn.Close()
		})
	}

	ansPayload, _ := json.Marshal(map[string]any{
		"endpoints":   endpoints,
		"cert_sha256": certHash,
		"auth_token":  req.AuthToken,
	})
	a.sendWS(signalingEnvelope{
		Type:      "quic.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   ansPayload,
	})

	sessCtx, cancel := context.WithCancel(rootCtx)
	ps := &peerSession{
		cancel:    cancel,
		rootCtx:   sessCtx,
		quicClose: cleanup,
	}

	acceptCtx, acceptCancel := context.WithTimeout(sessCtx, 8*time.Second)
	hc, err := qstream.AcceptHost(
		acceptCtx,
		ln,
		req.AuthToken,
		func(data []byte) { a.handleControlPacket(ps, data) },
		func(data []byte) { handleInputPacket(data) },
		func() { a.closePeer(env.From) },
	)
	acceptCancel()
	if err != nil {
		cancel()
		cleanup()
		return
	}

	ps.quicConn = hc
	ps.videoTrack = &quicSampleWriter{hc: hc}

	a.peersMu.Lock()
	if existing := a.peers[env.From]; existing != nil {
		a.peersMu.Unlock()
		hc.Close()
		cleanup()
		cancel()
		return
	}
	a.peers[env.From] = ps
	a.peersMu.Unlock()

	log.Printf("[quic] host connected peer=%s endpoints=%v", env.From, endpoints)
	a.sendDisplayList(ps)
	if a.cfg.PrivacyScreen {
		SetLocalAudioMuted(true)
	}
	a.switchDisplay(ps, 0)
	go a.runSmartMouseLoop(sessCtx, ps)
	go a.runClipboardSyncLoop(sessCtx, ps)
}

func (a *Agent) closePeer(peerID string) {
	a.peersMu.Lock()
	ps := a.peers[peerID]
	if ps != nil {
		delete(a.peers, peerID)
	}
	remaining := len(a.peers)
	a.peersMu.Unlock()

	if ps != nil {
		ps.capLock.Lock()
		prevCancel := ps.capCancel
		prevDone := ps.capDone
		ps.capCancel = nil
		ps.capDone = nil
		ps.capLock.Unlock()
		if prevCancel != nil {
			prevCancel()
			if prevDone != nil {
				select {
				case <-prevDone:
				case <-time.After(500 * time.Millisecond):
				}
			}
		}
		ps.cancel()
		if ps.pc != nil {
			_ = ps.pc.Close()
		}
		if ps.relayWS != nil {
			_ = ps.relayWS.Close()
		}
		if ps.quicConn != nil {
			ps.quicConn.Close()
		}
		if ps.quicClose != nil {
			ps.quicClose()
		}
		SetActiveDisplay(0)
		setCaptureStatusReporter(ps, nil)
		setVideoRotationReporter(ps, nil)
		if remaining == 0 {
			ResetInputState()
			if a.cfg.PrivacyScreen {
				SetLocalAudioMuted(false)
			}
			if a.cfg.LockOnDisconnect {
				LockWorkstation()
			}
		}
	}
}

func (a *Agent) sendCtrlJSON(ps *peerSession, payload []byte) {
	if ps.quicConn != nil {
		ps.quicConn.SendCtrl(payload)
		return
	}
	if ps.relayCtrlCh != nil {
		pkt := make([]byte, 1+len(payload))
		pkt[0] = 0x03
		copy(pkt[1:], payload)
		select {
		case <-ps.rootCtx.Done():
		case ps.relayCtrlCh <- pkt:
		default:
		}
		return
	}
	ps.ctrlLock.Lock()
	ch := ps.ctrlCh
	ps.ctrlLock.Unlock()
	if ch != nil {
		_ = ch.SendText(string(payload))
	}
}

func (a *Agent) sendDisplayList(ps *peerSession) {
	displays := ListDisplays()
	active := ps.activeDisplayID
	if active == 0 {
		for _, d := range displays {
			if d.IsMain {
				active = d.ID
				break
			}
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"type":      "displays.list",
		"displays":  displays,
		"active_id": active,
	})
	a.sendCtrlJSON(ps, payload)
}

func (a *Agent) switchDisplay(ps *peerSession, displayID uint32) {
	ps.capLock.Lock()
	prevCancel := ps.capCancel
	prevDone := ps.capDone
	ps.capCancel = nil
	ps.capDone = nil
	ps.capLock.Unlock()

	if prevCancel != nil {
		prevCancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-time.After(2 * time.Second):
			}
		}
	}

	ps.capLock.Lock()
	ps.activeDisplayID = displayID
	SetActiveDisplay(displayID)
	capCtx, capCancel := context.WithCancel(ps.rootCtx)
	done := make(chan struct{})
	ps.capCancel = capCancel
	ps.capDone = done
	track := ps.videoTrack
	fps := ps.targetFPS
	if fps <= 0 {
		fps = a.effectiveFPS()
	}
	bitrate := ps.targetBitrateKbps
	if bitrate <= 0 {
		bitrate = a.cfg.BitrateKbps
	}
	ps.capLock.Unlock()

	setCaptureStatusReporter(ps, func(status, detail string) {
		payload, _ := json.Marshal(map[string]any{
			"type":   "host.status",
			"status": status,
			"error":  detail,
		})
		a.sendCtrlJSON(ps, payload)
	})
	setVideoRotationReporter(ps, func(degrees int) {
		payload, _ := json.Marshal(map[string]any{
			"type":    "video.rotation",
			"degrees": degrees,
		})
		a.sendCtrlJSON(ps, payload)
	})

	if track != nil {
		go func() {
			defer close(done)
			StartScreenCaptureOnDisplay(capCtx, track, ps.audioTrack, displayID, fps, bitrate)
		}()
	} else {
		close(done)
	}
	a.sendDisplayList(ps)
}

func (a *Agent) runSmartMouseLoop(ctx context.Context, ps *peerSession) {
	detector := NewSmartMouseDetector(40)
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	lastShape := ""

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			sample := SampleCursor()
			next, changed := detector.Evaluate(sample, now.UnixMilli())
			if changed {
				payload, _ := json.Marshal(map[string]any{
					"type":   "cursor.state",
					"locked": next.Locked,
					"x":      next.X,
					"y":      next.Y,
				})
				a.sendCtrlJSON(ps, payload)
			}
			shape := CurrentCursorShape()
			if shape != "" && shape != lastShape {
				lastShape = shape
				payload, _ := json.Marshal(map[string]any{
					"type":  "cursor.shape",
					"shape": shape,
				})
				a.sendCtrlJSON(ps, payload)
			}
		}
	}
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (a *Agent) runClipboardSyncLoop(ctx context.Context, ps *peerSession) {
	// Seed initial clipboard hash so connecting does not immediately push stale content.
	if initText := ReadClipboardText(); initText != "" {
		ps.clipMu.Lock()
		ps.lastClipHash = sha256Hex(initText)
		ps.clipMu.Unlock()
	}

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			text := ReadClipboardText()
			if text == "" {
				continue
			}
			hash := sha256Hex(text)
			ps.clipMu.Lock()
			same := hash == ps.lastClipHash
			if !same {
				ps.lastClipHash = hash
			}
			ps.clipMu.Unlock()
			if same {
				continue
			}
			payload, _ := json.Marshal(map[string]any{
				"type": "clipboard.text",
				"text": text,
				"hash": hash,
			})
			a.sendCtrlJSON(ps, payload)
		}
	}
}

func handleInputPacket(raw []byte) {
	var pkt struct {
		T   string  `json:"t"`
		Dx  int     `json:"dx"`
		Dy  int     `json:"dy"`
		X   float64 `json:"x"`
		Y   float64 `json:"y"`
		Btn int     `json:"btn"`
		Dn  bool    `json:"dn"`
		D   int     `json:"d"`
	}
	if err := json.Unmarshal(raw, &pkt); err != nil {
		return
	}
	switch pkt.T {
	case "mr":
		InjectMouseRelative(pkt.Dx, pkt.Dy)
	case "ma":
		InjectMouseAbsolute(pkt.X, pkt.Y)
	case "mb":
		InjectMouseButton(pkt.Btn, pkt.Dn)
	case "mw":
		InjectMouseWheel(pkt.D)
	}
}

func (a *Agent) handleControlPacket(ps *peerSession, raw []byte) {
	var pkt struct {
		Type        string  `json:"type"`
		VK          uint16  `json:"vk"`
		Down        bool    `json:"down"`
		Text        string  `json:"text"`
		Hash        string  `json:"hash"`
		TS          float64 `json:"ts"`
		Combo       string  `json:"combo"`
		DisplayID   uint32  `json:"display_id"`
		FPSCap      int     `json:"fps_cap"`
		BitrateKbps int     `json:"bitrate_kbps"`
		Btn         int     `json:"btn"`
		Dn          bool    `json:"dn"`
		HasXY       bool    `json:"has_xy"`
		X           float64 `json:"x"`
		Y           float64 `json:"y"`
	}
	if err := json.Unmarshal(raw, &pkt); err != nil {
		return
	}
	switch pkt.Type {
	case "relay.ping":
		pong, _ := json.Marshal(map[string]any{
			"type": "relay.pong",
			"ts":   pkt.TS,
		})
		a.sendCtrlJSON(ps, pong)
	case "stream.prefs":
		maxFPS := PrimaryRefreshRate()
		if maxFPS < 60 {
			maxFPS = 60
		}
		if maxFPS > 144 {
			maxFPS = 144
		}
		newFPS := ps.targetFPS
		if pkt.FPSCap > 0 {
			newFPS = pkt.FPSCap
			if newFPS < 15 {
				newFPS = 15
			} else if newFPS > maxFPS {
				newFPS = maxFPS
			}
		}
		newBitrate := ps.targetBitrateKbps
		if pkt.BitrateKbps > 0 {
			newBitrate = pkt.BitrateKbps
			if newBitrate < 1000 {
				newBitrate = 1000
			} else if newBitrate > 50000 {
				newBitrate = 50000
			}
		}
		if newFPS != ps.targetFPS || newBitrate != ps.targetBitrateKbps {
			ps.capLock.Lock()
			ps.targetFPS = newFPS
			ps.targetBitrateKbps = newBitrate
			displayID := ps.activeDisplayID
			ps.capLock.Unlock()
			a.switchDisplay(ps, displayID)
		}
	case "display.select":
		a.switchDisplay(ps, pkt.DisplayID)
	case "keyframe.req":
		RequestScreenKeyframe()
	case "key":
		if pkt.VK > 0 {
			InjectKey(pkt.VK, pkt.Down)
		}
	case "clipboard.text":
		if pkt.Text != "" {
			hash := pkt.Hash
			if hash == "" {
				hash = sha256Hex(pkt.Text)
			}
			ps.clipMu.Lock()
			ps.lastClipHash = hash
			ps.clipMu.Unlock()
			WriteClipboardText(pkt.Text)
		}
	case "mb":
		if pkt.HasXY {
			InjectMouseAbsolute(pkt.X, pkt.Y)
		}
		InjectMouseButton(pkt.Btn, pkt.Dn)
	case "shortcut":
		if pkt.Combo == "Ctrl+Alt+Del" {
			// Ctrl + Alt + Esc opens Task Manager safely on user-mode Windows hosts
			InjectKey(0x11, true)
			InjectKey(0x10, true)
			InjectKey(0x1B, true)
			InjectKey(0x1B, false)
			InjectKey(0x10, false)
			InjectKey(0x11, false)
		}
	}
}
