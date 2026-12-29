package mobilecore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/hostcredential"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer"

	"github.com/gorilla/websocket"
	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
)

const shareOpusPCMBytes = 960 * 2 * 2 // 20ms @ 48kHz stereo PCM16
const shareAudioQueueFrames = 4

// ScreenHostConfig configures a view-only mobile screen sharing host session.
type ScreenHostConfig struct {
	AccountAccess bool // Enable only during an explicitly authorized screen share.
	endpointKey   string
	ServerURL     string
	Token         string
	DeviceID      string
	DeviceName    string
	OS            string
	Version       string
	Width         int
	Height        int
	FPS           int
	Quality       string
	BitrateKbps   int
	Codec         string // "h264" | "h265" | "av1"
	AudioEnabled  bool
}

// SetEndpointKey deliberately has no exported field or getter. Generated
// gomobile bindings include all exported fields in their Java toString.
func (c *ScreenHostConfig) SetEndpointKey(key string) { c.endpointKey = key }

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
	id          string
	sessionID   string
	pc          *webrtc.PeerConnection
	track       *webrtc.TrackLocalStaticSample
	audioTrack  *webrtc.TrackLocalStaticSample
	relayWS     *websocket.Conn
	relayVideo  chan []byte
	relayCtrl   chan []byte
	relayAudio  chan []byte
	directAudio chan []byte
	directVideo chan shareVideoFrame
	mediaMu     sync.Mutex // queue publication, pause and recovery. Never held across I/O.
	quicConn    *qstream.HostConn
	quicClose   func()
	opusAudio   bool
	startTime   time.Time
	cancel      context.CancelFunc
	needKey     atomic.Bool
	paused      atomic.Uint32
	muted       atomic.Bool
}

type shareOffer struct {
	sessionID string
	kind      string
	cancel    context.CancelFunc
	// Protected by viewersMu until the offer is attached.
	candidates []webrtc.ICECandidateInit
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
	stopped chan struct{}
	ws      *websocket.Conn
	wsMu    sync.Mutex

	iceMu      sync.RWMutex
	iceServers []webrtc.ICEServer

	viewersMu  sync.RWMutex
	viewers    map[string]*shareViewer
	offers     map[string]*shareOffer
	codecCfg   []byte
	activeCode string

	audioFailed atomic.Bool
	audioPCM    chan []byte
	opusEnc     *opus.Encoder
	opusPCM     [shareOpusPCMBytes]byte
	opusUsed    int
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
	if c.Quality == "" {
		c.Quality = "balanced"
	}
	if c.BitrateKbps <= 0 {
		c.BitrateKbps = 3000
		if c.Codec == "h264" {
			c.BitrateKbps = 4000
		}
	}
	h := &ScreenHost{
		cfg:        c,
		listener:   listener,
		viewers:    make(map[string]*shareViewer),
		offers:     make(map[string]*shareOffer),
		activeCode: c.Codec,
	}
	if c.AudioEnabled {
		h.audioPCM = make(chan []byte, shareAudioQueueFrames)
	}
	return h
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
		Codecs:      codecDisplayName(h.shareCodec()),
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
	if !h.cfg.AccountAccess || !endpointkey.Valid(h.cfg.endpointKey) {
		h.mu.Unlock()
		h.notifyError(viewer.Localized("请重新授权屏幕共享", "Authorize screen sharing again"))
		h.notifyStatus("stopped")
		return
	}
	h.started = true
	h.ctx, h.cancel = context.WithCancel(context.Background())
	ctx := h.ctx
	registered := h.queueRegistration(ctx, true)
	h.mu.Unlock()

	if h.audioPCM != nil {
		go h.runAudio(ctx)
	}
	go h.run(ctx, registered)
}

func (h *ScreenHost) Stop() {
	h.mu.Lock()
	if h.closed {
		stopped := h.stopped
		h.mu.Unlock()
		<-stopped
		return
	}
	h.closed = true
	h.stopped = make(chan struct{})
	stopped := h.stopped
	cancel := h.cancel
	h.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	h.viewersMu.Lock()
	viewers := h.viewers
	h.viewers = nil
	h.offers = nil
	h.viewersMu.Unlock()
	for _, v := range viewers {
		v.close()
	}

	h.wsMu.Lock()
	if h.ws != nil {
		_ = h.ws.Close()
		h.ws = nil
	}
	h.wsMu.Unlock()

	h.queueRegistration(context.Background(), false)
	close(stopped)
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

func (h *ScreenHost) shareCodec() string {
	h.viewersMu.RLock()
	defer h.viewersMu.RUnlock()
	return h.activeCode
}

func (h *ScreenHost) registerDevice(ctx context.Context, allowRemote bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// queueRegistration serializes enrollment and stop. Once enrolled,
	// the sharing host holds only the grant and can retire it even if the
	// original account session has since expired.
	if !allowRemote && hostcredential.ForDevice(h.cfg.Token, h.cfg.DeviceID) {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, h.cfg.ServerURL+"/api/devices/"+url.PathEscape(h.cfg.DeviceID)+"/host-credential", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
		resp, err := stream.APIClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("retire host http %d", resp.StatusCode)
		}
		return nil
	}
	body, _ := json.Marshal(map[string]any{
		"id":                   h.cfg.DeviceID,
		"name":                 h.cfg.DeviceName,
		"os":                   h.cfg.OS,
		"resolution":           h.resolutionStr(),
		"refresh_rate":         h.cfg.FPS,
		"codecs":               codecDisplayName(h.shareCodec()),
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
	if allowRemote {
		scoped, err := hostcredential.Exchange(ctx, h.cfg.ServerURL, h.cfg.DeviceID, h.cfg.Token)
		if err != nil {
			return err
		}
		h.cfg.Token = scoped
	}
	return nil
}

func (h *ScreenHost) fetchICE(ctx context.Context) {
	fresh, err := iceconfig.Fetch(ctx, h.cfg.ServerURL, h.cfg.Token)
	if err == nil {
		h.iceMu.Lock()
		h.iceServers = fresh
		h.iceMu.Unlock()
	}
}

func (h *ScreenHost) getICEServers() []webrtc.ICEServer {
	h.iceMu.RLock()
	defer h.iceMu.RUnlock()
	cp := make([]webrtc.ICEServer, len(h.iceServers))
	copy(cp, h.iceServers)
	return cp
}

func (h *ScreenHost) run(ctx context.Context, registered <-chan error) {
	var err error
	select {
	case <-ctx.Done():
		return
	case err = <-registered:
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		h.notifyError(viewer.Localized("注册共享设备失败: ", "Could not register shared device: ") + err.Error())
		h.notifyStatus("stopped")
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
	conn, err := stream.DialSignaling(ctx, wsURL, h.cfg.Token)
	if err != nil {
		return err
	}
	h.wsMu.Lock()
	if err := ctx.Err(); err != nil {
		h.wsMu.Unlock()
		_ = conn.Close()
		return err
	}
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
		Codecs:      codecDisplayName(h.shareCodec()),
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
					Codecs:      codecDisplayName(h.shareCodec()),
					Version:     h.cfg.Version,
					AllowRemote: &allowHB,
				})
			}
		}
	}()

	read := stream.NewWSReader(conn)
	for {
		_, raw, err := read()
		if err != nil {
			return err
		}
		var env hostEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		switch env.Type {
		case "account.pair.request":
			if h.cfg.AccountAccess && env.From == "" && env.To == "" && endpointkey.AccountRequestID(env.SessionID) {
				if sealed, err := endpointkey.SealAccountPairing(h.cfg.endpointKey, h.cfg.DeviceID, env.Payload); err == nil {
					h.sendWSContext(ctx, hostEnvelope{Type: "account.pair.response", SessionID: env.SessionID, Payload: sealed})
				}
			}
		case "rtc.offer", "quic.offer", "relay.request":
			if env.From != "" && env.SessionID != "" {
				h.startViewerOffer(ctx, env)
			}
		case "rtc.ice":
			h.handleRemoteICE(env)
		case "rtc.hangup":
			h.hangupViewer(env.From, env.SessionID)
		}
	}
}

func (h *ScreenHost) sendWS(env hostEnvelope) {
	h.sendWSContext(context.Background(), env)
}

func (h *ScreenHost) sendWSContext(ctx context.Context, env hostEnvelope) bool {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	if h.ws == nil || ctx.Err() != nil {
		return false
	}
	_ = h.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := h.ws.WriteJSON(env); err != nil {
		_ = h.ws.Close()
		return false
	}
	return true
}

func (h *ScreenHost) reserveViewerOffer(parent context.Context, env hostEnvelope) (context.Context, *shareOffer) {
	ctx, cancel := context.WithCancel(parent)
	offer := &shareOffer{sessionID: env.SessionID, kind: env.Type, cancel: cancel}
	h.viewersMu.Lock()
	var old *shareOffer
	if h.offers != nil && ctx.Err() == nil {
		old = h.offers[env.From]
		h.offers[env.From] = offer
	} else {
		cancel()
	}
	h.viewersMu.Unlock()
	if old != nil {
		old.cancel()
	}
	return ctx, offer
}

func (h *ScreenHost) startViewerOffer(parent context.Context, env hostEnvelope) {
	switch env.Type {
	case "rtc.offer", "quic.offer":
		raw, err := endpointkey.Open(h.cfg.endpointKey, env.SessionID, env.Type, env.Payload)
		if err != nil {
			return
		}
		env.Payload = raw
	case "relay.request":
		// Screen sharing has no desktop tools. Reject these before reserving
		// a viewer so a tool request cannot replace a live screen share.
		if tool, valid := stream.RelayTool(env.Payload); !valid || tool != "" {
			return
		}
	default:
		return
	}
	ctx, offer := h.reserveViewerOffer(parent, env)
	go func() {
		defer func() {
			h.viewersMu.Lock()
			if h.offers[env.From] == offer {
				delete(h.offers, env.From)
				offer.cancel()
			}
			h.viewersMu.Unlock()
		}()
		if ctx.Err() != nil {
			return
		}
		switch env.Type {
		case "rtc.offer":
			h.handleOffer(ctx, env, offer)
		case "quic.offer":
			h.handleQUICOffer(ctx, env, offer)
		case "relay.request":
			h.handleRelayRequest(ctx, env, offer)
		}
	}()
}

func (h *ScreenHost) hangupViewer(id, session string) {
	h.viewersMu.Lock()
	offer, v := h.offers[id], h.viewers[id]
	if offer != nil && offer.sessionID == session {
		delete(h.offers, id)
		offer.cancel()
	}
	h.viewersMu.Unlock()
	if v != nil && v.sessionID == session {
		h.removeViewer(v)
	}
}

func (h *ScreenHost) addViewer(ctx context.Context, v *shareViewer, offer *shareOffer) bool {
	v.needKey.Store(true)
	var sendAudio func([]byte) error
	if h.audioAvailable() {
		if v.quicConn != nil && v.opusAudio {
			sendAudio = v.quicConn.WriteAudio
		} else if v.audioTrack != nil {
			sendAudio = v.writeWebRTCAudio
		}
	}
	// QUIC control packets may already be arriving while the viewer attaches.
	v.mediaMu.Lock()
	if v.quicConn != nil || v.track != nil {
		v.directVideo = make(chan shareVideoFrame, 2)
	}
	if sendAudio != nil {
		v.directAudio = make(chan []byte, shareAudioQueueFrames)
	}
	v.mediaMu.Unlock()
	h.viewersMu.Lock()
	if h.viewers == nil || h.offers[v.id] != offer || ctx.Err() != nil {
		h.viewersMu.Unlock()
		v.close()
		return false
	}
	delete(h.offers, v.id)
	candidates := offer.candidates
	offer.candidates = nil
	old := h.viewers[v.id]
	h.viewers[v.id] = v
	n := len(h.viewers)
	h.viewersMu.Unlock()
	if v.pc != nil {
		for _, c := range candidates {
			_ = v.pc.AddICECandidate(c)
		}
	}
	if old != nil {
		old.close()
	}
	if v.directVideo != nil {
		go h.sendDirectVideo(ctx, v, v.writeDirectVideo)
	}
	if sendAudio != nil {
		go v.sendDirectAudio(ctx, sendAudio)
	}
	h.notifyViewerCount(n)
	h.requestKeyframe()
	return true
}

func (h *ScreenHost) removeViewer(v *shareViewer) {
	h.viewersMu.Lock()
	if h.viewers[v.id] != v {
		h.viewersMu.Unlock()
		return
	}
	delete(h.viewers, v.id)
	n := len(h.viewers)
	h.viewersMu.Unlock()
	v.close()
	h.notifyViewerCount(n)
}

func (h *ScreenHost) streamStateJSON() []byte {
	c := h.shareCodec()
	raw, _ := json.Marshal(map[string]any{
		"type":          "stream.state",
		"os":            "android",
		"quality":       h.cfg.Quality,
		"fps_cap":       h.cfg.FPS,
		"bitrate_kbps":  h.cfg.BitrateKbps,
		"audio_enabled": h.audioAvailable(),
		"pipeline":      fmt.Sprintf("Android MediaProjection · %s", codecDisplayName(c)),
		"degrees":       0,
	})
	return raw
}
