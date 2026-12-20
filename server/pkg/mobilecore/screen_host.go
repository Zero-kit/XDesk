package mobilecore

import (
	"bytes"
	"context"
	"encoding/binary"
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
	"github.com/pion/opus"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/quic-go/quic-go"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

const shareOpusPCMBytes = 960 * 2 * 2 // 20ms @ 48kHz stereo PCM16

// ScreenHostConfig configures a view-only mobile screen sharing host session.
type ScreenHostConfig struct {
	ServerURL    string
	Token        string
	DeviceID     string
	DeviceName   string
	OS           string
	Version      string
	Width        int
	Height       int
	FPS          int
	Codec        string // "h264" | "h265" | "av1"
	AudioEnabled bool
}

// ScreenHostListener receives lifecycle and viewer callbacks for mobile screen sharing.
type ScreenHostListener interface {
	OnStatus(status string)
	OnViewerCount(count int)
	OnKeyframeRequest()
	OnError(msg string)
}

type hostEnvelope struct {
	Type        string          `json:"type"`
	From        string          `json:"from,omitempty"`
	To          string          `json:"to,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	DeviceID    string          `json:"device_id,omitempty"`
	AllowRemote *bool           `json:"allow_remote_control,omitempty"`
	Resolution  string          `json:"resolution,omitempty"`
	RefreshRate int             `json:"refresh_rate,omitempty"`
	Codecs      string          `json:"codecs,omitempty"`
	Version     string          `json:"version,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

type shareViewer struct {
	id         string
	pc         *webrtc.PeerConnection
	track      *webrtc.TrackLocalStaticSample
	audioTrack *webrtc.TrackLocalStaticSample
	ctrlCh     *webrtc.DataChannel
	relayWS    *websocket.Conn
	relayCh    chan []byte
	quicConn   *qstream.HostConn
	quicClose  func()
	opusAudio  bool
	startTime  time.Time
	cancel     context.CancelFunc
	needKey    atomic.Bool
}

// ScreenHost publishes Android MediaProjection H.264/H.265/AV1 frames and optional
// internal playback audio (Opus) to XDesk viewers via WebRTC, QUIC, or WS-Relay (view-only).
type ScreenHost struct {
	cfg      ScreenHostConfig
	listener ScreenHostListener

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	started bool
	closed  bool
	ws      *websocket.Conn
	wsMu    sync.Mutex

	iceMu      sync.RWMutex
	iceServers []webrtc.ICEServer

	viewersMu  sync.RWMutex
	viewers    map[string]*shareViewer
	codecCfg   []byte
	activeCode string

	opusMu   sync.Mutex
	opusEnc  *opus.Encoder
	opusPCM  [shareOpusPCMBytes]byte
	opusUsed int
}

func normalizeShareCodec(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "h265", "hevc":
		return "h265"
	case "av1", "av01":
		return "av1"
	default:
		return "h264"
	}
}

func codecDisplayName(c string) string {
	switch normalizeShareCodec(c) {
	case "h265":
		return "H265"
	case "av1":
		return "AV1"
	default:
		return "H264"
	}
}

func NewScreenHost(cfg *ScreenHostConfig, listener ScreenHostListener) *ScreenHost {
	c := ScreenHostConfig{}
	if cfg != nil {
		c = *cfg
	}
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	if c.FPS <= 0 {
		c.FPS = 30
	}
	if c.OS == "" {
		c.OS = "Android"
	}
	c.Codec = normalizeShareCodec(c.Codec)
	return &ScreenHost{
		cfg:        c,
		listener:   listener,
		viewers:    make(map[string]*shareViewer),
		activeCode: c.Codec,
	}
}

func (h *ScreenHost) UpdateResolution(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	h.mu.Lock()
	h.cfg.Width = width
	h.cfg.Height = height
	h.mu.Unlock()
	allow := true
	h.sendWS(hostEnvelope{
		Type:        "device.heartbeat",
		Resolution:  fmt.Sprintf("%dx%d", width, height),
		RefreshRate: h.cfg.FPS,
		Codecs:      codecDisplayName(h.activeCode),
		Version:     h.cfg.Version,
		AllowRemote: &allow,
	})
}

func (h *ScreenHost) Start() {
	h.mu.Lock()
	if h.started || h.closed {
		h.mu.Unlock()
		return
	}
	h.started = true
	h.ctx, h.cancel = context.WithCancel(context.Background())
	ctx := h.ctx
	h.mu.Unlock()

	go h.run(ctx)
}

func (h *ScreenHost) Stop() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	cancel := h.cancel
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	h.viewersMu.Lock()
	for id, v := range h.viewers {
		v.close()
		delete(h.viewers, id)
	}
	h.viewersMu.Unlock()

	h.wsMu.Lock()
	if h.ws != nil {
		_ = h.ws.Close()
		h.ws = nil
	}
	h.wsMu.Unlock()

	bg, bgCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer bgCancel()
	_ = h.registerDevice(bg, false)
	h.notifyStatus("stopped")
	h.notifyViewerCount(0)
}

func (h *ScreenHost) notifyStatus(s string) {
	if h.listener != nil {
		h.listener.OnStatus(s)
	}
}

func (h *ScreenHost) notifyError(msg string) {
	if h.listener != nil {
		h.listener.OnError(msg)
	}
}

func (h *ScreenHost) notifyViewerCount(n int) {
	if h.listener != nil {
		h.listener.OnViewerCount(n)
	}
}

func (h *ScreenHost) requestKeyframe() {
	if h.listener != nil {
		h.listener.OnKeyframeRequest()
	}
}

func (v *shareViewer) close() {
	if v.cancel != nil {
		v.cancel()
	}
	if v.pc != nil {
		_ = v.pc.Close()
	}
	if v.relayWS != nil {
		_ = v.relayWS.Close()
	}
	if v.quicConn != nil {
		v.quicConn.Close()
	}
	if v.quicClose != nil {
		v.quicClose()
	}
}

func (h *ScreenHost) resolutionStr() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg.Width > 0 && h.cfg.Height > 0 {
		return fmt.Sprintf("%dx%d", h.cfg.Width, h.cfg.Height)
	}
	return ""
}

func (h *ScreenHost) registerDevice(ctx context.Context, allowRemote bool) error {
	body, _ := json.Marshal(map[string]any{
		"id":                   h.cfg.DeviceID,
		"name":                 h.cfg.DeviceName,
		"os":                   h.cfg.OS,
		"resolution":           h.resolutionStr(),
		"refresh_rate":         h.cfg.FPS,
		"codecs":               codecDisplayName(h.activeCode),
		"allow_remote_control": allowRemote,
		"version":              h.cfg.Version,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.cfg.ServerURL+"/api/devices/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	resp, err := stream.APIClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("register http %d", resp.StatusCode)
	}
	return nil
}

func (h *ScreenHost) fetchICE(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, h.cfg.ServerURL+"/api/ice", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	resp, err := stream.APIClient.Do(req)
	if err != nil {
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
		h.iceMu.Lock()
		h.iceServers = fresh
		h.iceMu.Unlock()
	}
}

func (h *ScreenHost) getICEServers() []webrtc.ICEServer {
	h.iceMu.RLock()
	defer h.iceMu.RUnlock()
	if len(h.iceServers) == 0 {
		return []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
	}
	cp := make([]webrtc.ICEServer, len(h.iceServers))
	copy(cp, h.iceServers)
	return cp
}

func (h *ScreenHost) run(ctx context.Context) {
	if err := h.registerDevice(ctx, true); err != nil {
		h.notifyError("注册共享设备失败: " + err.Error())
		return
	}
	h.notifyStatus("sharing")

	for {
		if ctx.Err() != nil {
			return
		}
		if err := h.runWSLoop(ctx); err != nil && ctx.Err() == nil {
			h.notifyStatus("reconnecting")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (h *ScreenHost) runWSLoop(ctx context.Context) error {
	h.fetchICE(ctx)
	wsURL := strings.Replace(h.cfg.ServerURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	wsURL += fmt.Sprintf("/ws?role=host&device_id=%s", url.QueryEscape(h.cfg.DeviceID))
	hdr := http.Header{"Authorization": {"Bearer " + h.cfg.Token}}

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, hdr)
	if err != nil {
		return err
	}
	h.wsMu.Lock()
	h.ws = conn
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	h.wsMu.Unlock()
	defer func() {
		h.wsMu.Lock()
		if h.ws == conn {
			h.ws = nil
		}
		h.wsMu.Unlock()
		_ = conn.Close()
	}()

	allow := true
	h.sendWS(hostEnvelope{
		Type:        "device.heartbeat",
		Resolution:  h.resolutionStr(),
		RefreshRate: h.cfg.FPS,
		Codecs:      codecDisplayName(h.activeCode),
		Version:     h.cfg.Version,
		AllowRemote: &allow,
	})
	h.notifyStatus("sharing")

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
				allowHB := true
				h.sendWS(hostEnvelope{
					Type:        "device.heartbeat",
					Resolution:  h.resolutionStr(),
					RefreshRate: h.cfg.FPS,
					Codecs:      codecDisplayName(h.activeCode),
					Version:     h.cfg.Version,
					AllowRemote: &allowHB,
				})
			}
		}
	}()

	for {
		_, raw, err := stream.ReadWS(conn)
		if err != nil {
			return err
		}
		var env hostEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		switch env.Type {
		case "rtc.offer":
			if env.From != "" && env.SessionID != "" {
				go h.handleOffer(ctx, env)
			}
		case "quic.offer":
			if env.From != "" && env.SessionID != "" {
				go h.handleQUICOffer(ctx, env)
			}
		case "rtc.ice":
			h.handleRemoteICE(env)
		case "relay.request":
			if env.From != "" && env.SessionID != "" {
				go h.handleRelayRequest(ctx, env)
			}
		case "rtc.hangup":
			h.removeViewer(env.From)
		}
	}
}

func (h *ScreenHost) sendWS(env hostEnvelope) {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	if h.ws != nil {
		_ = h.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := h.ws.WriteJSON(env); err != nil {
			_ = h.ws.Close()
		}
	}
}

func (h *ScreenHost) addViewer(v *shareViewer) {
	v.needKey.Store(true)
	h.viewersMu.Lock()
	if old, ok := h.viewers[v.id]; ok {
		old.close()
	}
	h.viewers[v.id] = v
	n := len(h.viewers)
	h.viewersMu.Unlock()
	h.notifyViewerCount(n)
	h.requestKeyframe()
}

func (h *ScreenHost) removeViewer(id string) {
	h.viewersMu.Lock()
	v, ok := h.viewers[id]
	if ok {
		delete(h.viewers, id)
	}
	n := len(h.viewers)
	h.viewersMu.Unlock()
	if ok && v != nil {
		v.close()
		h.notifyViewerCount(n)
	}
}

func (h *ScreenHost) streamStateJSON() []byte {
	c := normalizeShareCodec(h.activeCode)
	raw, _ := json.Marshal(map[string]any{
		"type":         "stream.state",
		"os":           "android",
		"quality":      "balanced",
		"fps_cap":      h.cfg.FPS,
		"bitrate_kbps": 4000,
		"pipeline":     fmt.Sprintf("Android MediaProjection · %s (仅观看)", codecDisplayName(c)),
		"degrees":      0,
	})
	return raw
}

func (h *ScreenHost) handleQUICOffer(rootCtx context.Context, env hostEnvelope) {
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
		return
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	if err != nil {
		udpConn, err = net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	}
	if err != nil {
		return
	}
	var stunURLs []string
	for _, srv := range h.getICEServers() {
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
		"endpoints":      endpoints,
		"cert_sha256":    certHash,
		"auth_token":     req.AuthToken,
		"opus_datagrams": req.Opus,
	})
	h.sendWS(hostEnvelope{
		Type:      "quic.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   ansPayload,
	})

	sessCtx, cancel := context.WithCancel(rootCtx)
	acceptCtx, acceptCancel := context.WithTimeout(sessCtx, 8*time.Second)
	hc, err := qstream.AcceptHost(
		acceptCtx,
		ln,
		req.AuthToken,
		func(data []byte) {
			var pkt struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &pkt) == nil && (pkt.Type == "stream.keyframe" || pkt.Type == "stream.refresh" || pkt.Type == "keyframe.req") {
				h.requestKeyframe()
			}
		},
		func([]byte) {}, // View-only: ignore all remote input packets.
		func() { h.removeViewer(env.From) },
	)
	acceptCancel()
	if err != nil {
		cancel()
		cleanup()
		return
	}

	v := &shareViewer{
		id:        env.From,
		quicConn:  hc,
		quicClose: cleanup,
		opusAudio: req.Opus,
		startTime: time.Now(),
		cancel:    cancel,
	}
	h.addViewer(v)
	hc.SendCtrl(h.streamStateJSON())
	h.requestKeyframe()
}

func (h *ScreenHost) handleOffer(rootCtx context.Context, env hostEnvelope) {
	var offer webrtc.SessionDescription
	if err := json.Unmarshal(env.Payload, &offer); err != nil {
		return
	}

	me := &webrtc.MediaEngine{}
	_ = me.RegisterDefaultCodecs()
	_ = me.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeH265,
			ClockRate: 90000,
		},
		PayloadType: 116,
	}, webrtc.RTPCodecTypeVideo)
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me))

	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: h.getICEServers()})
	if err != nil {
		return
	}

	mime := webrtc.MimeTypeH264
	if normalizeShareCodec(h.activeCode) == "h265" && strings.Contains(strings.ToUpper(offer.SDP), "H265/90000") {
		mime = webrtc.MimeTypeH265
	}
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: mime, ClockRate: 90000},
		"video",
		"xdesk-android-screen",
	)
	if err != nil {
		_ = pc.Close()
		return
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		_ = pc.Close()
		return
	}

	var audioTrack *webrtc.TrackLocalStaticSample
	if h.cfg.AudioEnabled {
		if at, aerr := webrtc.NewTrackLocalStaticSample(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
			"audio",
			"xdesk-android-audio",
		); aerr == nil {
			if _, serr := pc.AddTrack(at); serr == nil {
				audioTrack = at
			}
		}
	}

	sessCtx, cancel := context.WithCancel(rootCtx)
	v := &shareViewer{
		id:         env.From,
		pc:         pc,
		track:      track,
		audioTrack: audioTrack,
		startTime:  time.Now(),
		cancel:     cancel,
	}
	h.addViewer(v)

	go func() {
		for {
			pkts, _, rerr := sender.ReadRTCP()
			if rerr != nil {
				return
			}
			for _, pkt := range pkts {
				switch pkt.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					h.requestKeyframe()
				}
			}
		}
	}()

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || sessCtx.Err() != nil {
			return
		}
		raw, _ := json.Marshal(c.ToJSON())
		h.sendWS(hostEnvelope{
			Type:      "rtc.ice",
			To:        env.From,
			SessionID: env.SessionID,
			Payload:   raw,
		})
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected {
			h.requestKeyframe()
		} else if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			h.removeViewer(env.From)
		}
	})

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == "ctrl-reliable" {
			v.ctrlCh = dc
			dc.OnOpen(func() {
				_ = dc.SendText(string(h.streamStateJSON()))
			})
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				var pkt struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(msg.Data, &pkt) == nil && (pkt.Type == "stream.keyframe" || pkt.Type == "stream.refresh" || pkt.Type == "keyframe.req") {
					h.requestKeyframe()
				}
			})
		}
	})

	if err := pc.SetRemoteDescription(offer); err != nil {
		h.removeViewer(env.From)
		return
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		h.removeViewer(env.From)
		return
	}
	if err := pc.SetLocalDescription(ans); err != nil {
		h.removeViewer(env.From)
		return
	}
	ansRaw, _ := json.Marshal(ans)
	h.sendWS(hostEnvelope{
		Type:      "rtc.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   ansRaw,
	})
}

func (h *ScreenHost) handleRemoteICE(env hostEnvelope) {
	var cand webrtc.ICECandidateInit
	if err := json.Unmarshal(env.Payload, &cand); err != nil {
		return
	}
	h.viewersMu.RLock()
	v := h.viewers[env.From]
	h.viewersMu.RUnlock()
	if v != nil && v.pc != nil {
		_ = v.pc.AddICECandidate(cand)
	}
}

func (h *ScreenHost) handleRelayRequest(rootCtx context.Context, env hostEnvelope) {
	wsBase := strings.Replace(h.cfg.ServerURL, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	relayURL := fmt.Sprintf("%s/ws/relay?session_id=%s&role=host", wsBase, url.QueryEscape(env.SessionID))
	hdr := http.Header{"Authorization": {"Bearer " + h.cfg.Token}}

	conn, _, err := websocket.DefaultDialer.DialContext(rootCtx, relayURL, hdr)
	if err != nil {
		return
	}
	sessCtx, cancel := context.WithCancel(rootCtx)
	ch := make(chan []byte, 16)
	v := &shareViewer{
		id:        env.From,
		relayWS:   conn,
		relayCh:   ch,
		startTime: time.Now(),
		cancel:    cancel,
	}
	h.addViewer(v)

	stateRaw := h.streamStateJSON()
	ctrlPkt := make([]byte, 1+len(stateRaw))
	ctrlPkt[0] = 0x03
	copy(ctrlPkt[1:], stateRaw)
	ch <- ctrlPkt

	go func() {
		defer h.removeViewer(env.From)
		for {
			select {
			case <-sessCtx.Done():
				return
			case pkt := <-ch:
				_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
				if err := conn.WriteMessage(websocket.BinaryMessage, pkt); err != nil {
					return
				}
			}
		}
	}()

	for {
		_, data, err := stream.ReadWS(conn)
		if err != nil {
			h.removeViewer(env.From)
			return
		}
		if len(data) > 1 && data[0] == 0x03 {
			var pkt struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data[1:], &pkt) == nil && (pkt.Type == "stream.keyframe" || pkt.Type == "stream.refresh" || pkt.Type == "keyframe.req") {
				h.requestKeyframe()
			}
		}
	}
}

// PushH264Config preserves backwards compatibility with H.264 callers.
func (h *ScreenHost) PushH264Config(spsPps []byte) {
	h.PushCodecConfig("h264", spsPps)
}

// PushCodecConfig caches Annex-B SPS/PPS/VPS parameter sets for newly joined viewers.
func (h *ScreenHost) PushCodecConfig(codec string, cfg []byte) {
	if len(cfg) == 0 {
		return
	}
	cp := make([]byte, len(cfg))
	copy(cp, cfg)
	h.viewersMu.Lock()
	h.activeCode = normalizeShareCodec(codec)
	h.codecCfg = cp
	h.viewersMu.Unlock()
}

// PushH264Frame preserves backwards compatibility with H.264 callers.
func (h *ScreenHost) PushH264Frame(annexB []byte, isKey bool) {
	h.PushEncodedFrame("h264", annexB, isKey)
}

// PushEncodedFrame broadcasts an encoded Annex-B H.264 / H.265 / AV1 frame to all active viewers.
func (h *ScreenHost) PushEncodedFrame(codec string, annexB []byte, isKey bool) {
	if len(annexB) == 0 {
		return
	}
	norm := normalizeShareCodec(codec)
	h.viewersMu.RLock()
	if len(h.viewers) == 0 {
		h.viewersMu.RUnlock()
		return
	}
	payload := annexB
	if isKey && len(h.codecCfg) > 0 {
		buf := make([]byte, len(h.codecCfg)+len(annexB))
		copy(buf, h.codecCfg)
		copy(buf[len(h.codecCfg):], annexB)
		payload = buf
	}
	list := make([]*shareViewer, 0, len(h.viewers))
	for _, v := range h.viewers {
		list = append(list, v)
	}
	h.viewersMu.RUnlock()

	dur := time.Second / time.Duration(max(1, h.cfg.FPS))
	var flag byte
	if isKey {
		flag |= 0x01
	}
	qCodec := qstream.CodecH264
	if norm == "h265" {
		flag |= 0x02
		qCodec = qstream.CodecH265
	} else if norm == "av1" {
		flag |= 0x04
		qCodec = qstream.CodecAV1
	}

	for _, v := range list {
		if v.needKey.Load() && !isKey {
			continue
		}
		if isKey {
			v.needKey.Store(false)
		}
		if v.quicConn != nil {
			_ = v.quicConn.WriteVideoFrameCodec(payload, byte(qCodec), isKey)
		} else if v.track != nil {
			_ = v.track.WriteSample(media.Sample{Data: payload, Duration: dur})
		} else if v.relayCh != nil {
			pkt := make([]byte, 6+len(payload))
			pkt[0] = 0x01
			pkt[1] = flag
			elapsedMs := uint32(time.Since(v.startTime).Milliseconds())
			binary.BigEndian.PutUint32(pkt[2:6], elapsedMs)
			copy(pkt[6:], payload)
			select {
			case v.relayCh <- pkt:
			default:
				if isKey {
					select {
					case <-v.relayCh:
					default:
					}
					select {
					case v.relayCh <- pkt:
					default:
					}
				}
			}
		}
	}
}

// PushAudioPCM encodes 48kHz stereo PCM16 LE samples into 20ms Opus packets
// and forwards them to all active viewers with audio enabled.
func (h *ScreenHost) PushAudioPCM(pcm16LE []byte) {
	if !h.cfg.AudioEnabled || len(pcm16LE) == 0 {
		return
	}
	h.viewersMu.RLock()
	hasViewers := len(h.viewers) > 0
	var list []*shareViewer
	if hasViewers {
		list = make([]*shareViewer, 0, len(h.viewers))
		for _, v := range h.viewers {
			list = append(list, v)
		}
	}
	h.viewersMu.RUnlock()
	if !hasViewers {
		return
	}

	h.opusMu.Lock()
	defer h.opusMu.Unlock()
	if h.opusEnc == nil {
		enc, err := opus.NewEncoder(
			opus.WithSampleRate(48000),
			opus.WithChannels(2),
			opus.WithBitrate(96000),
			opus.WithVBR(true),
		)
		if err != nil {
			return
		}
		h.opusEnc = enc
	}

	data := pcm16LE
	for len(data) > 0 {
		n := copy(h.opusPCM[h.opusUsed:], data)
		h.opusUsed += n
		data = data[n:]
		if h.opusUsed < len(h.opusPCM) {
			continue
		}
		h.opusUsed = 0
		pkt := make([]byte, 1275)
		size, err := h.opusEnc.Encode(h.opusPCM[:], pkt)
		if err != nil || size <= 0 {
			continue
		}
		opusData := pkt[:size]
		for _, v := range list {
			if v.quicConn != nil && v.opusAudio {
				_ = v.quicConn.WriteAudio(opusData)
			} else if v.audioTrack != nil {
				_ = v.audioTrack.WriteSample(media.Sample{Data: opusData, Duration: 20 * time.Millisecond})
			} else if v.relayCh != nil {
				buf := make([]byte, 1+len(opusData))
				buf[0] = 0x02
				copy(buf[1:], opusData)
				select {
				case v.relayCh <- buf:
				default:
				}
			}
		}
	}
}
