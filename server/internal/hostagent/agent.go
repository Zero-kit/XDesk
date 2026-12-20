package hostagent

import (
	"bytes"
	"context"
	"crypto/rand"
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
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

const Version = "0.4.0"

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
	MACAddress  string          `json:"mac_address,omitempty"`
	Version     string          `json:"version,omitempty"`
	CPUPercent  int             `json:"cpu_percent,omitempty"`
	MemPercent  int             `json:"mem_percent,omitempty"`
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
	audioOnce          sync.Once
	audioChange        chan struct{}
	captureAudioChange chan struct{}
	rootCtx            context.Context
	capCancel         context.CancelFunc
	capDone           chan struct{}
	capLock           sync.Mutex
	switchLock        sync.Mutex
	applied           captureState
	targetQuality     string
	targetCodec       string
	activeDisplayID   uint32
	keyframes         chan struct{}
	bitrateCh         chan int
	abr               *hostABR
	remoteCursor      bool
	chroma444         bool
	wsHEVC            bool
	lastKey           time.Time
	lastRestart       time.Time
	background        bool
	targetFPS         int
	targetBitrateKbps int
	clipMu            sync.Mutex
	lastClipHash      string
	lastClipImgHash   string
	clipImgAsm        clipboardImageAssembler
	fileRecv          fileReceiver
	fsCancelMu        sync.Mutex
	fsCancels         map[string]context.CancelFunc
	lastKeyMs         atomic.Int64
	lastMenuKeyMs     atomic.Int64
}

// State belongs to one capture generation. A late callback from a stopped
// encoder must never overwrite the settings of another capture or peer.
type captureState struct {
	Error     string `json:"error,omitempty"`
	Type      string `json:"type"`
	OS        string `json:"os,omitempty"`
	Quality   string `json:"quality,omitempty"`
	FPS       int    `json:"fps_cap,omitempty"`
	Bitrate   int    `json:"bitrate_kbps,omitempty"`
	Pipeline  string `json:"pipeline,omitempty"`
	Rotation  int    `json:"degrees"`
	Chroma444 bool   `json:"chroma_444,omitempty"`
}

func (a *Agent) sendCaptureState(ps *peerSession, state captureState) {
	state.Type = "stream.state"
	state.OS = runtime.GOOS
	if !state.Chroma444 && strings.Contains(strings.ToLower(state.Pipeline), "444") {
		state.Chroma444 = true
	}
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

type Agent struct {
	gpu          gpuPool
	cfg          Config
	token        string
	iceMu        sync.RWMutex
	iceServers   []webrtc.ICEServer
	lastICEFetch time.Time
	wsMu         sync.Mutex
	ws         *websocket.Conn
	peersMu       sync.Mutex
	peers         map[string]*peerSlot
	hadPeer       bool
	mute          localMute
	privacyActive atomic.Bool
	previewBusy   atomic.Bool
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
	SetGamepadRumbleHandler(a.broadcastGamepadRumble)
	SetGamepadNoticeHandler(a.broadcastGamepadNotice)
	defer func() {
		SetGamepadRumbleHandler(nil)
		SetGamepadNoticeHandler(nil)
	}()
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

func (a *Agent) ensureFreshICE(ctx context.Context) {
	a.iceMu.RLock()
	stale := len(a.iceServers) == 0 || time.Since(a.lastICEFetch) > 30*time.Second
	a.iceMu.RUnlock()
	if stale {
		a.fetchICE(ctx)
	}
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
		a.lastICEFetch = time.Now()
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
	lanIP := localLANIP()
	body, _ := json.Marshal(map[string]any{
		"id":           a.cfg.DeviceID,
		"name":         a.cfg.DeviceName,
		"os":           runtime.GOOS,
		"gpu":          displayGPU(),
		"resolution":   screenResolution(),
		"refresh_rate": hz,
		"lan_ip":       lanIP,
		"mac_address":  localMACAddress(lanIP),
		"version":      Version,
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
		"/ws?role=host&device_id=%s",
		url.QueryEscape(a.cfg.DeviceID),
	)
	hdr := http.Header{"Authorization": {"Bearer " + a.token}}

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, hdr)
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
				cpuPct, memPct := CollectSystemMetrics()
				a.sendWS(signalingEnvelope{
					Type:        "device.heartbeat",
					Resolution:  screenResolution(),
					RefreshRate: PrimaryRefreshRate(),
					LANIP:       localLANIP(),
					Version:     Version,
					CPUPercent:  cpuPct,
					MemPercent:  memPct,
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
			go func() { _, _ = CollectSystemMetrics() }()
		case "device.preview.req":
			go a.handlePreviewRequest(ctx)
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
		case "device.wake":
			if mac := strings.TrimSpace(env.MACAddress); mac != "" {
				go func(targetMAC, targetDev string) {
					if err := sendWakeOnLAN(targetMAC); err != nil {
						log.Printf("[wol] failed to wake %s (%s): %v", targetDev, targetMAC, err)
					} else {
						log.Printf("[wol] magic packet sent for %s (%s)", targetDev, targetMAC)
					}
				}(mac, env.DeviceID)
			}
		case "device.command":
			var cmd struct {
				Action string `json:"action"`
			}
			if err := json.Unmarshal(env.Payload, &cmd); err == nil {
				act := strings.ToLower(strings.TrimSpace(cmd.Action))
				if act == "restart" || act == "shutdown" {
					go func(a string) {
						if err := executePowerAction(a); err != nil {
							log.Printf("[command] power action=%s failed: %v", a, err)
						} else {
							log.Printf("[command] power action=%s executed", a)
						}
					}(act)
				}
			}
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

func (ps *peerSession) shutdown() {
	ps.fileRecv.close()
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

func (a *Agent) broadcastGamepadRumble(index int, large, small uint8) {
	payload, err := json.Marshal(map[string]any{
		"type":  "gp.rumble",
		"i":     index,
		"large": large,
		"small": small,
	})
	if err != nil {
		return
	}
	a.broadcastCtrlJSON(payload)
}

func (a *Agent) broadcastGamepadNotice(msg string) {
	if msg == "" {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"type":    "gp.notice",
		"message": msg,
	})
	if err != nil {
		return
	}
	a.broadcastCtrlJSON(payload)
}

func (a *Agent) broadcastCtrlJSON(payload []byte) {
	a.peersMu.Lock()
	peers := make([]*peerSession, 0, len(a.peers))
	for _, slot := range a.peers {
		if slot != nil && slot.peer != nil {
			peers = append(peers, slot.peer)
		}
	}
	a.peersMu.Unlock()
	for _, ps := range peers {
		a.sendCtrlJSON(ps, payload)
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

func (a *Agent) sendCtrlBinary(ps *peerSession, payload []byte) {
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
		}
		return
	}
	ps.ctrlLock.Lock()
	ch := ps.ctrlCh
	ps.ctrlLock.Unlock()
	if ch != nil {
		_ = ch.Send(payload)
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
	ps.bitrateCh = make(chan int, 1)
	ps.lastKey = time.Time{}
	capCtx, capCancel := context.WithCancel(ps.rootCtx)
	capCtx = context.WithValue(capCtx, captureControlKey{}, captureControl{
		display:      displayID,
		refresh:      ps.keyframes,
		bitrate:      ps.bitrateCh,
		remoteCursor: ps.remoteCursor,
		chroma444:    ps.chroma444,
	})
	done := make(chan struct{})
	ps.capCancel = capCancel
	ps.capDone = done
	ps.applied = captureState{}
	quality := ps.targetQuality
	if ps.targetCodec == codecAV1 && (ps.relayWS != nil || ps.quicConn != nil) {
		capCtx = context.WithValue(capCtx, preferAV1Key{}, true)
	}
	if qw, ok := ps.videoTrack.(*quicSampleWriter); ok {
		qw.forceH264.Store(ps.targetCodec == codecH264)
	}
	if ww, ok := ps.videoTrack.(*wsSampleWriter); ok {
		ww.preferHEVC.Store(ps.wsHEVC && ps.targetCodec != codecH264)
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
	if ps.abr != nil {
		if cur := ps.abr.Current(); cur > 0 && cur < bitrate {
			bitrate = cur
		}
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

