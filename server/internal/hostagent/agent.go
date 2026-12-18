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
	"math"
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
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/quic-go/quic-go"
)

type Config struct {
	ServerURL            string
	Token                string
	Username             string
	Password             string
	DeviceID             string
	DeviceName           string
	FPS                  int
	BitrateKbps          int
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
	LANIP       string          `json:"lan_ip,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

type preferAV1Key struct{}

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
	videoSent         atomic.Uint64
	videoTrack        SampleWriter
	audioTrack        SampleWriter
	audioMuted        atomic.Bool
	audioFailed       atomic.Bool
	audioOnce         sync.Once
	audioChange       chan struct{}
	rootCtx           context.Context
	capCancel         context.CancelFunc
	capDone           chan struct{}
	capLock           sync.Mutex
	switchLock        sync.Mutex
	applied           captureState
	targetQuality     string
	targetCodec       string
	activeDisplayID   uint32
	keyframes         chan struct{}
	lastKey           time.Time
	lastRestart       time.Time
	background        bool
	targetFPS         int
	targetBitrateKbps int
	clipMu            sync.Mutex
	lastClipHash      string
	lastClipImgHash   string
	clipImgAsm        clipboardImageAssembler
	lastKeyMs         atomic.Int64
}

// State belongs to one capture generation. A late callback from a stopped
// encoder must never overwrite the settings of another capture or peer.
type captureState struct {
	Error    string `json:"error,omitempty"`
	Type     string `json:"type"`
	Quality  string `json:"quality,omitempty"`
	FPS      int    `json:"fps_cap,omitempty"`
	Bitrate  int    `json:"bitrate_kbps,omitempty"`
	Pipeline string `json:"pipeline,omitempty"`
	Rotation int    `json:"degrees"`
}

func (a *Agent) sendCaptureState(ps *peerSession, state captureState) {
	state.Type = "stream.state"
	raw, _ := json.Marshal(state)
	a.sendCtrlJSON(ps, raw)
	if state.Error != "" {
		status, _ := json.Marshal(map[string]string{"type": "host.status", "status": "error", "error": state.Error})
		a.sendCtrlJSON(ps, status)
	}
	if state.FPS > 0 {
		rotation, _ := json.Marshal(map[string]any{"type": "video.rotation", "degrees": state.Rotation})
		a.sendCtrlJSON(ps, rotation)
	}
}

func markAudioError(track SampleWriter, failed bool) {
	if w, ok := track.(sessionAudioWriter); ok {
		w.ps.audioFailed.Store(failed)
	}
}

type sessionAudioWriter struct{ ps *peerSession }

func (w sessionAudioWriter) WriteSample(s media.Sample) error {
	if w.ps.audioMuted.Load() || w.ps.audioTrack == nil {
		return nil
	}
	w.ps.audioFailed.Store(false)
	return w.ps.audioTrack.WriteSample(s)
}

type quicAudioWriter struct{ hc *qstream.HostConn }

func (w quicAudioWriter) WriteSample(s media.Sample) error { return w.hc.WriteAudio(s.Data) }

type quicSampleWriter struct {
	sent   *atomic.Uint64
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
	err := w.hc.WriteVideoFrame(s.Data, w.isHEVC.Load())
	if err == nil && w.sent != nil {
		w.sent.Add(1)
	}
	return err
}

type wsSampleWriter struct {
	refresh      func()
	ctx          context.Context
	ch           chan []byte
	frameType    byte
	startTime    time.Time
	droppedDelta atomic.Bool
	isHEVC       atomic.Bool
	isAV1        atomic.Bool
}

func (w *wsSampleWriter) PreferHEVC() bool {
	return false
}

func (w *wsSampleWriter) SetActiveCodec(v bool) {
	w.isHEVC.Store(v)
	w.isAV1.Store(false)
}

func (w *wsSampleWriter) SetActiveCodecName(codec string) {
	switch codec {
	case codecAV1:
		w.isAV1.Store(true)
		w.isHEVC.Store(false)
	case codecHEVC:
		w.isHEVC.Store(true)
		w.isAV1.Store(false)
	default:
		w.isHEVC.Store(false)
		w.isAV1.Store(false)
	}
}

func (w *wsSampleWriter) WriteSample(s media.Sample) error {
	if len(s.Data) == 0 || w.ctx.Err() != nil {
		return nil
	}
	var pkt []byte
	isKey := false
	if w.frameType == 0x01 {
		av1 := w.isAV1.Load()
		hevc := w.isHEVC.Load()
		if av1 {
			isKey = IsAV1Keyframe(s.Data)
		} else {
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
		}
		if !isKey && w.droppedDelta.Load() {
			return nil
		}
		pkt = make([]byte, 6+len(s.Data))
		pkt[0] = 0x01
		if isKey {
			pkt[1] |= 0x01
		}
		if av1 {
			pkt[1] |= 0x04
		} else if hevc {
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
			if w.refresh != nil {
				w.refresh()
			}
		}
	}
	return nil
}

type Agent struct {
	gpu        gpuPool
	cfg        Config
	token      string
	iceMu      sync.RWMutex
	iceServers []webrtc.ICEServer
	wsMu       sync.Mutex
	ws         *websocket.Conn
	peersMu    sync.Mutex
	peers      map[string]*peerSlot
	hadPeer    bool
	mute       localMute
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
		peers: make(map[string]*peerSlot),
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

func captureFPS(requested, hz int) int {
	if requested <= 0 {
		if hz <= 1 {
			return 60
		}
		return min(hz, 120)
	}
	if hz > 1 {
		return min(requested, hz)
	}
	return requested
}

func (a *Agent) Run(ctx context.Context) error {
	if a.cfg.PrivacyScreen {
		defer a.restoreOutput()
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
	} else if err := a.login(ctx); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if err := a.registerDevice(ctx); err != nil {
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

func (a *Agent) login(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{
		"username":    a.cfg.Username,
		"password":    a.cfg.Password,
		"device_name": a.cfg.DeviceName + " (被控端)",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.ServerURL+"/api/auth/login", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := stream.APIClient.Do(req)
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

func (a *Agent) fetchICE(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.ServerURL+"/api/ice", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := stream.APIClient.Do(req)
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

func screenResolution() string {
	w, h := PrimaryScreenInfo()
	if w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf("%dx%d", w, h)
}

func localLANIP() string {
	if conn, err := net.Dial("udp4", "8.8.8.8:80"); err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP.To4() != nil {
			ip := addr.IP.To4()
			// Skip virtual proxy/TUN benchmark ranges like 198.18.0.0/15.
			if !(ip[0] == 198 && (ip[1] == 18 || ip[1] == 19)) {
				return ip.String()
			}
		}
	}
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				if ipNet, ok := a.(*net.IPNet); ok {
					if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLoopback() && !(v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)) {
						return v4.String()
					}
				}
			}
		}
	}
	return ""
}

func (a *Agent) registerDevice(ctx context.Context) error {
	hz := PrimaryRefreshRate()
	body, _ := json.Marshal(map[string]any{
		"id":           a.cfg.DeviceID,
		"name":         a.cfg.DeviceName,
		"os":           runtime.GOOS,
		"gpu":          displayGPU(),
		"resolution":   screenResolution(),
		"refresh_rate": hz,
		"lan_ip":       localLANIP(),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.ServerURL+"/api/devices/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := stream.APIClient.Do(req)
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
	a.fetchICE(ctx)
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
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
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
				a.sendWS(signalingEnvelope{
					Type:        "device.heartbeat",
					Resolution:  screenResolution(),
					RefreshRate: PrimaryRefreshRate(),
					LANIP:       localLANIP(),
				})
			}
		}
	}()

	for {
		_, raw, err := stream.ReadWS(conn)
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
		case "rtc.offer", "quic.offer", "relay.request":
			if env.From == "" || env.SessionID == "" {
				continue
			}
			slot := a.reservePeer(ctx, env)
			go a.connectPeer(slot, env)
		case "rtc.ice":
			a.handleRemoteICE(env)
		case "rtc.hangup":
			a.hangup(env)
		}
	}
}

func (a *Agent) sendWS(env signalingEnvelope) {
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	if a.ws != nil {
		_ = a.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := a.ws.WriteJSON(env); err != nil {
			_ = a.ws.Close()
		}
	}
}

func (a *Agent) handleOffer(slot *peerSlot, env signalingEnvelope) {
	rootCtx := slot.ctx

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: a.getICEServers()})
	if err != nil {
		log.Printf("[rtc] NewPeerConnection error: %v", err)
		return
	}

	videoTrack, err := newRTCWriter(false)
	if err != nil {
		_ = pc.Close()
		return
	}
	rtpSender, err := pc.AddTrack(videoTrack)
	if err != nil {
		_ = pc.Close()
		return
	}
	var audioTrack SampleWriter
	if audio, e := newRTCWriter(true); e == nil {
		if sender, e := pc.AddTrack(audio); e == nil {
			audioTrack = audio
			go func() {
				for {
					if _, _, err := sender.ReadRTCP(); err != nil {
						return
					}
				}
			}()
		}
	}

	sessCtx, cancel := context.WithCancel(rootCtx)
	ps := &peerSession{
		audioChange: make(chan struct{}, 1),
		pc:          pc,
		cancel:      cancel,
		videoTrack:  videoTrack,
		audioTrack:  audioTrack,
		rootCtx:     sessCtx,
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
					ps.requestKeyframe()
				}
			}
		}
	}()

	videoTrack.sent = &ps.videoSent
	if !a.attachPeer(slot, ps) {
		return
	}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || sessCtx.Err() != nil {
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
		if sessCtx.Err() != nil {
			return
		}
		log.Printf("[rtc] peer=%s state=%s", env.From, state.String())
		if state == webrtc.PeerConnectionStateConnected {
			a.muteFor(slot)
			ps.capLock.Lock()
			id, started := ps.activeDisplayID, ps.capDone != nil
			ps.capLock.Unlock()
			if !started {
				a.switchDisplay(ps, id)
			}
			if audioTrack != nil && runtime.GOOS != "darwin" {
				ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
			}
		} else if state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateFailed {
			a.retirePeer(slot)
		} else if state == webrtc.PeerConnectionStateDisconnected {
			time.AfterFunc(6*time.Second, func() {
				if sessCtx.Err() == nil && pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					a.retirePeer(slot)
				}
			})
		}
	})

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == "input-rt" {
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				ps.handleInputPacket(msg.Data)
			})
		} else if dc.Label() == "ctrl-reliable" {
			ps.ctrlLock.Lock()
			ps.ctrlCh = dc
			ps.ctrlLock.Unlock()

			dc.OnOpen(func() {
				ps.capLock.Lock()
				a.sendCaptureState(ps, ps.applied)
				ps.capLock.Unlock()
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
		a.retirePeer(slot)
		return
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		a.retirePeer(slot)
		return
	}
	a.enableICE(slot, pc)
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		a.retirePeer(slot)
		return
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		a.retirePeer(slot)
		return
	}

	if sessCtx.Err() != nil {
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

func (a *Agent) handleRelayRequest(slot *peerSlot, env signalingEnvelope) {
	rootCtx := slot.ctx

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
		audioChange:  make(chan struct{}, 1),
		cancel:       cancel,
		rootCtx:      sessCtx,
		relayWS:      conn,
		relayCtrlCh:  ctrlCh,
		relayMediaCh: mediaCh,
		videoTrack:   &wsSampleWriter{ctx: sessCtx, ch: mediaCh, frameType: 0x01, startTime: now},
		audioTrack:   &wsSampleWriter{ctx: sessCtx, ch: mediaCh, frameType: 0x02, startTime: now},
	}

	ps.videoTrack.(*wsSampleWriter).refresh = ps.requestKeyframe
	if !a.attachPeer(slot, ps) {
		return
	}

	log.Printf("[ws-relay] host connected peer=%s session=%s", env.From, env.SessionID)

	go func() {
		writeBin := func(msg []byte) bool {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			ok := conn.WriteMessage(websocket.BinaryMessage, msg) == nil
			if ok && len(msg) > 6 && msg[0] == 1 {
				ps.videoSent.Add(1)
			}
			return ok
		}
		for {
			// Prioritize control/cursor messages over media frames.
			select {
			case msg := <-ctrlCh:
				if !writeBin(msg) {
					a.retirePeer(slot)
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
					a.retirePeer(slot)
					return
				}
			case msg := <-mediaCh:
				if !writeBin(msg) {
					a.retirePeer(slot)
					return
				}
			}
		}
	}()

	a.muteFor(slot)
	a.switchDisplay(ps, 0)
	if ps.audioTrack != nil && runtime.GOOS != "darwin" {
		ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
	}
	go a.runSmartMouseLoop(sessCtx, ps)
	go a.runClipboardSyncLoop(sessCtx, ps)

	for {
		_, data, err := stream.ReadWS(conn)
		if err != nil {
			a.retirePeer(slot)
			return
		}
		if len(data) < 2 {
			continue
		}
		switch data[0] {
		case 0x04:
			ps.handleInputPacket(data[1:])
		case 0x03:
			a.handleControlPacket(ps, data[1:])
		}
	}
}

func (a *Agent) handleQUICOffer(slot *peerSlot, env signalingEnvelope) {
	rootCtx := slot.ctx

	var req struct {
		AuthToken string `json:"auth_token"`
		Opus      bool   `json:"opus_datagrams"`
		Audio     bool   `json:"audio_enabled"`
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

	if rootCtx.Err() != nil {
		cleanup()
		return
	}
	ansPayload, _ := json.Marshal(map[string]any{
		"endpoints":      endpoints,
		"cert_sha256":    certHash,
		"auth_token":     req.AuthToken,
		"opus_datagrams": req.Opus,
	})
	a.sendWS(signalingEnvelope{
		Type:      "quic.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   ansPayload,
	})

	sessCtx, cancel := context.WithCancel(rootCtx)
	ps := &peerSession{
		audioChange: make(chan struct{}, 1),
		cancel:      cancel,
		rootCtx:     sessCtx,
		quicClose:   cleanup,
	}

	ps.audioMuted.Store(!req.Audio)
	acceptCtx, acceptCancel := context.WithTimeout(sessCtx, 8*time.Second)
	ready := make(chan struct{})
	active := func() bool {
		select {
		case <-ready:
			return sessCtx.Err() == nil
		case <-sessCtx.Done():
			return false
		}
	}
	hc, err := qstream.AcceptHost(
		acceptCtx,
		ln,
		req.AuthToken,
		func(data []byte) {
			if active() {
				a.handleControlPacket(ps, data)
			}
		},
		func(data []byte) {
			if active() {
				ps.handleInputPacket(data)
			}
		},
		func() { a.retirePeer(slot) },
	)
	acceptCancel()
	if err != nil {
		cancel()
		cleanup()
		return
	}

	ps.quicConn = hc
	ps.videoTrack = &quicSampleWriter{hc: hc, sent: &ps.videoSent}
	if req.Opus {
		ps.audioTrack = quicAudioWriter{hc}
	}

	if !a.attachPeer(slot, ps) {
		return
	}
	close(ready)
	if ps.audioTrack != nil && runtime.GOOS != "darwin" {
		ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
	}
	log.Printf("[quic] host connected peer=%s endpoints=%v", env.From, endpoints)
	a.sendDisplayList(ps)
	a.muteFor(slot)
	a.switchDisplay(ps, 0)
	go a.runSmartMouseLoop(sessCtx, ps)
	go a.runClipboardSyncLoop(sessCtx, ps)
}

func (ps *peerSession) shutdown() {
	ps.cancel()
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
	ps.capLock.Lock()
	active := ps.activeDisplayID
	ps.capLock.Unlock()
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

func nativeWindowsCapture() bool {
	return os.Getenv("XDESK_ENCODER") == "native" || os.Getenv("XDESK_NATIVE_ONLY") == "1" || os.Getenv("XDESK_DISABLE_FFMPEG_HW") == "1"
}

func captureFailure() string {
	if runtime.GOOS == "windows" {
		if nativeWindowsCapture() {
			return "Windows 原生 GPU 硬编不可用，请检查 host.log 和显卡驱动，或切到自动以允许 FFmpeg 硬编。"
		}
		return "GPU 采集或硬件编码不可用，请检查显卡驱动、内置 FFmpeg 和 host.log。未切换到 CPU 编码。"
	}
	if runtime.GOOS == "darwin" {
		return "请检查屏幕录制权限和 VideoToolbox 硬件编码是否可用。"
	}
	return "视频采集已停止，请检查 host.log。"
}

func (a *Agent) switchDisplay(ps *peerSession, displayID uint32) {
	ps.switchLock.Lock()
	defer ps.switchLock.Unlock()
	if ps.rootCtx.Err() != nil {
		return
	}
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

	if ps.rootCtx.Err() != nil {
		return
	}
	ps.capLock.Lock()
	ps.activeDisplayID = displayID
	ps.keyframes = make(chan struct{}, 1)
	ps.lastKey = time.Time{}
	capCtx, capCancel := context.WithCancel(ps.rootCtx)
	capCtx = context.WithValue(capCtx, captureControlKey{}, captureControl{displayID, ps.keyframes})
	done := make(chan struct{})
	ps.capCancel = capCancel
	ps.capDone = done
	ps.applied = captureState{}
	quality := ps.targetQuality
	if ps.targetCodec == codecAV1 && ps.relayWS != nil {
		capCtx = context.WithValue(capCtx, preferAV1Key{}, true)
	}
	// A recovery attempt must not rejoin the encoder it is trying to replace.
	if runtime.GOOS == "windows" && time.Since(ps.lastRestart) > 10*time.Second && os.Getenv("XDESK_DISABLE_SHARED_GPU") != "1" {
		capCtx = context.WithValue(capCtx, poolKey{}, &a.gpu)
	}
	track := ps.videoTrack
	fps := ps.targetFPS
	if fps <= 0 {
		fps = a.cfg.FPS
	}
	bitrate := ps.targetBitrateKbps
	if bitrate <= 0 {
		bitrate = a.cfg.BitrateKbps
	}
	ps.capLock.Unlock()

	hz := 0
	if displayID == 0 {
		hz = PrimaryRefreshRate()
	} else {
		for _, d := range ListDisplays() {
			if d.ID == displayID {
				hz = d.RefreshRate
				break
			}
		}
	}
	fps = captureFPS(fps, hz)
	ps.capLock.Lock()
	if ps.background {
		fps = min(fps, 5)
	}
	ps.capLock.Unlock()
	a.sendCaptureState(ps, captureState{})
	capCtx = context.WithValue(capCtx, captureCallbackKey{}, func(state captureState) {
		ps.capLock.Lock()
		defer ps.capLock.Unlock()
		if ps.capDone != done || capCtx.Err() != nil {
			return
		}
		if state.Bitrate == bitrate {
			state.Quality = quality
		}
		ps.applied = state
		a.sendCaptureState(ps, state)
		if state.FPS > 0 {
			log.Printf("[capture] active pipeline=%s quality=%s fps_cap=%d target_kbps=%d", state.Pipeline, state.Quality, state.FPS, state.Bitrate)
		}
	})

	if track != nil {
		meter := &captureCounters{}
		capCtx = context.WithValue(capCtx, captureCounterKey{}, meter)
		go a.reportRates(capCtx, ps, meter)
		go func() {
			defer close(done)
			defer capCancel()
			var audio SampleWriter
			if ps.audioTrack != nil {
				audio = sessionAudioWriter{ps}
			}
			StartScreenCaptureOnDisplay(capCtx, track, audio, displayID, fps, bitrate)
			if capCtx.Err() == nil {
				notifyCapture(capCtx, captureState{Error: captureFailure()})
			}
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
	lastImgHash := ""
	var lastImgSent time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			sample := SampleCursor()
			lastKey := ps.lastKeyMs.Load()
			sample.RecentlyTyped = lastKey > 0 && now.UnixMilli()-lastKey < 1500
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
			if img, ok := CaptureCursorImage(); ok && !img.Empty && img.Hash != "" && img.Hash != lastImgHash {
				if time.Since(lastImgSent) >= 80*time.Millisecond {
					lastImgHash = img.Hash
					lastImgSent = time.Now()
					payload, _ := json.Marshal(map[string]any{
						"type":  "cursor.image",
						"png":   img.PNG,
						"hot_x": img.HotX,
						"hot_y": img.HotY,
						"w":     img.W,
						"h":     img.H,
						"hash":  img.Hash,
					})
					a.sendCtrlJSON(ps, payload)
				}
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
	if initImg, ok := ReadClipboardImagePNG(); ok && len(initImg) > 0 {
		ps.clipMu.Lock()
		ps.lastClipImgHash = sha256Hex(string(initImg))
		ps.clipMu.Unlock()
	}

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	tickCount := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tickCount++
			text := ReadClipboardText()
			if text != "" {
				hash := sha256Hex(text)
				ps.clipMu.Lock()
				same := hash == ps.lastClipHash
				if !same {
					ps.lastClipHash = hash
				}
				ps.clipMu.Unlock()
				if !same {
					payload, _ := json.Marshal(map[string]any{
						"type": "clipboard.text",
						"text": text,
						"hash": hash,
					})
					a.sendCtrlJSON(ps, payload)
				}
			}
			// Check image clipboard every ~1.2s to keep polling overhead low.
			if tickCount%3 == 0 {
				if pngBytes, ok := ReadClipboardImagePNG(); ok && len(pngBytes) > 0 {
					sum := sha256.Sum256(pngBytes)
					hash := hex.EncodeToString(sum[:])
					ps.clipMu.Lock()
					same := hash == ps.lastClipImgHash
					if !same {
						ps.lastClipImgHash = hash
					}
					ps.clipMu.Unlock()
					if !same {
						sendClipboardImage(func(p []byte) { a.sendCtrlJSON(ps, p) }, pngBytes, hash)
					}
				}
			}
		}
	}
}

func (ps *peerSession) handleInputPacket(raw []byte) {
	if ps.rootCtx.Err() != nil {
		return
	}
	var pkt struct {
		T   string  `json:"t"`
		Dx  float64 `json:"dx"`
		Dy  float64 `json:"dy"`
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
		dx := int(math.Round(pkt.Dx))
		dy := int(math.Round(pkt.Dy))
		if dx != 0 || dy != 0 {
			InjectMouseRelative(dx, dy)
		}
	case "ma":
		ps.mouseAbsolute(pkt.X, pkt.Y)
	case "mb":
		InjectMouseButton(pkt.Btn, pkt.Dn)
	case "mw":
		InjectMouseWheel(pkt.D)
	}
}

func (a *Agent) handleControlPacket(ps *peerSession, raw []byte) {
	if ps.rootCtx != nil && ps.rootCtx.Err() != nil {
		return
	}
	var pkt struct {
		Hidden       *bool   `json:"hidden"`
		Type         string  `json:"type"`
		VK           uint16  `json:"vk"`
		Down         bool    `json:"down"`
		Text         string  `json:"text"`
		Hash         string  `json:"hash"`
		ID           string  `json:"id"`
		Size         int     `json:"size"`
		Chunks       int     `json:"chunks"`
		Index        int     `json:"index"`
		Data         string  `json:"data"`
		TS           float64 `json:"ts"`
		Combo        string  `json:"combo"`
		DisplayID    uint32  `json:"display_id"`
		AudioEnabled *bool   `json:"audio_enabled"`
		Quality      string  `json:"quality"`
		Codec        string  `json:"codec"`
		FPSCap       int     `json:"fps_cap"`
		BitrateKbps  int     `json:"bitrate_kbps"`
		Btn          int     `json:"btn"`
		Dn           bool    `json:"dn"`
		HasXY        bool    `json:"has_xy"`
		X            float64 `json:"x"`
		Y            float64 `json:"y"`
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
	case "audio.prefs", "stream.prefs":
		if pkt.AudioEnabled != nil {
			if ps.audioMuted.Swap(!*pkt.AudioEnabled) != !*pkt.AudioEnabled {
				select {
				case ps.audioChange <- struct{}{}:
				default:
				}
			}
		}
		if pkt.Type == "audio.prefs" {
			return
		}
		ps.capLock.Lock()
		newFPS := ps.targetFPS
		if pkt.FPSCap > 0 {
			newFPS = pkt.FPSCap
			newFPS = min(144, max(15, newFPS))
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
		quality := ps.targetQuality
		if pkt.BitrateKbps > 0 {
			quality = ""
			if stream.PresetBitrate(pkt.Quality) == newBitrate || stream.RelayBitrateCap(pkt.Quality) == newBitrate {
				quality = pkt.Quality
			}
		}
		newCodec := ps.targetCodec
		if pkt.Codec == codecAV1 || pkt.Codec == codecHEVC || pkt.Codec == "h265" || pkt.Codec == codecH264 || pkt.Codec == "auto" {
			if pkt.Codec == "h265" {
				newCodec = codecHEVC
			} else {
				newCodec = pkt.Codec
			}
		}
		if newFPS != ps.targetFPS || newBitrate != ps.targetBitrateKbps || quality != ps.targetQuality || newCodec != ps.targetCodec {
			ps.targetQuality = quality
			ps.targetFPS = newFPS
			ps.targetBitrateKbps = newBitrate
			ps.targetCodec = newCodec
			displayID := ps.activeDisplayID
			ps.capLock.Unlock()
			a.switchDisplay(ps, displayID)
		} else {
			a.sendCaptureState(ps, ps.applied)
			ps.capLock.Unlock()
		}
	case "display.select":
		for _, d := range ListDisplays() {
			if d.ID == pkt.DisplayID || pkt.DisplayID == 0 && d.IsMain {
				a.switchDisplay(ps, d.ID)
				return
			}
		}
		a.sendDisplayList(ps)
	case "capture.restart", "stream.visibility":
		ps.capLock.Lock()
		id := ps.activeDisplayID
		if pkt.Type == "capture.restart" {
			if time.Since(ps.lastRestart) < 10*time.Second {
				ps.capLock.Unlock()
				return
			}
			ps.lastRestart = time.Now()
		} else {
			if pkt.Hidden == nil || ps.background == *pkt.Hidden {
				ps.capLock.Unlock()
				return
			}
			ps.background = *pkt.Hidden
		}
		ps.capLock.Unlock()
		a.switchDisplay(ps, id)
	case "keyframe.req":
		ps.requestKeyframe()
	case "key":
		if pkt.VK > 0 {
			ps.lastKeyMs.Store(time.Now().UnixMilli())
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
	case "clipboard.image.start":
		ps.clipImgAsm.start(pkt.ID, pkt.Hash, pkt.Size, pkt.Chunks)
	case "clipboard.image.chunk":
		if pngBytes, hash, done := ps.clipImgAsm.addChunk(pkt.ID, pkt.Index, pkt.Data); done {
			ps.clipMu.Lock()
			same := hash == ps.lastClipImgHash
			if !same {
				ps.lastClipImgHash = hash
			}
			ps.clipMu.Unlock()
			if !same {
				WriteClipboardImagePNG(pngBytes)
			}
		}
	case "mb":
		if pkt.HasXY {
			ps.mouseAbsolute(pkt.X, pkt.Y)
		}
		InjectMouseButton(pkt.Btn, pkt.Dn)
	case "input.reset":
		ResetInputState()
	case "shortcut":
		tap := func(vk uint16) {
			InjectKey(vk, true)
			InjectKey(vk, false)
		}
		combo2 := func(m, k uint16) {
			InjectKey(m, true)
			InjectKey(k, true)
			InjectKey(k, false)
			InjectKey(m, false)
		}
		switch pkt.Combo {
		case "Ctrl+Alt+Del", "Ctrl+Shift+Esc":
			// Ctrl + Shift + Esc opens Task Manager safely on user-mode Windows hosts.
			InjectKey(0x11, true)
			InjectKey(0x10, true)
			InjectKey(0x1B, true)
			InjectKey(0x1B, false)
			InjectKey(0x10, false)
			InjectKey(0x11, false)
		case "Win":
			tap(0x5B)
		case "Win+D":
			combo2(0x5B, 0x44)
		case "Alt+Tab":
			combo2(0x12, 0x09)
		case "PrintScreen":
			tap(0x2C)
		}
	}
}
