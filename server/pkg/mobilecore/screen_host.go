package mobilecore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer"

	"github.com/gorilla/websocket"
	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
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
	ProtocolVersion int             `json:"protocol_version,omitempty"`
	Type            string          `json:"type"`
	From            string          `json:"from,omitempty"`
	To              string          `json:"to,omitempty"`
	SessionID       string          `json:"session_id,omitempty"`
	DeviceID        string          `json:"device_id,omitempty"`
	AllowRemote     *bool           `json:"allow_remote_control,omitempty"`
	Resolution      string          `json:"resolution,omitempty"`
	RefreshRate     int             `json:"refresh_rate,omitempty"`
	Codecs          string          `json:"codecs,omitempty"`
	Version         string          `json:"version,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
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
// Transport negotiation lives in screen_host_transport.go; media broadcasting in screen_host_media.go.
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
	fresh, _ := iceconfig.Fetch(ctx, h.cfg.ServerURL, h.cfg.Token)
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
		return iceconfig.Fallback()
	}
	cp := make([]webrtc.ICEServer, len(h.iceServers))
	copy(cp, h.iceServers)
	return cp
}

func (h *ScreenHost) run(ctx context.Context) {
	if err := h.registerDevice(ctx, true); err != nil {
		h.notifyError(viewer.Localized("注册共享设备失败: ", "Could not register shared device: ") + err.Error())
		return
	}
	h.notifyStatus("sharing")

	for {
		if ctx.Err() != nil {
			return
		}
		if err := h.runWSLoop(ctx); errors.Is(err, stream.ErrProtocolMismatch) {
			h.notifyError(err.Error())
			h.Stop()
			return
		} else if err != nil && ctx.Err() == nil {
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
	wsURL := stream.HostSignalURL(h.cfg.ServerURL, h.cfg.DeviceID)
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
		case "ws.ready":
			if env.ProtocolVersion != 0 && env.ProtocolVersion != stream.ProtocolVersion {
				return fmt.Errorf("%w: server v%d, host v%d", stream.ErrProtocolMismatch, env.ProtocolVersion, stream.ProtocolVersion)
			}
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
		"pipeline":     fmt.Sprintf("Android MediaProjection · %s", codecDisplayName(c)),
		"degrees":      0,
	})
	return raw
}
