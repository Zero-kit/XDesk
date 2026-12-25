package mobilecore

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/quic-go/quic-go"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

func (h *ScreenHost) handleQUICOffer(sessCtx context.Context, env hostEnvelope, offer *shareOffer) {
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
	endpoints := qstream.DiscoverEndpoints(udpConn, iceconfig.STUNAddresses(h.getICEServers()))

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

	cancel := offer.cancel
	v := &shareViewer{
		id:        env.From,
		sessionID: env.SessionID,
		quicClose: cleanup,
		opusAudio: req.Opus,
		startTime: time.Now(),
		cancel:    cancel,
	}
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
		func() {
			cancel()
			h.removeViewer(v)
		},
	)
	acceptCancel()
	if err != nil {
		cancel()
		cleanup()
		return
	}

	if os.Getenv("XDESK_RECOVERY_BASELINE") != "1" {
		request := func() {
			if sessCtx.Err() == nil {
				h.requestKeyframe()
			}
		}
		hc.SetKeyframeRetry(request)
		hc.SetOnCongestion(func(needIDR bool) {
			if needIDR {
				request()
			}
		})
	}

	v.quicConn = hc
	if !h.addViewer(sessCtx, v, offer) {
		return
	}
	hc.SendCtrl(h.streamStateJSON())
	h.requestKeyframe()
}

func offeredShareVideoCodec(offer *webrtc.SessionDescription, codec string) string {
	mime := webrtc.MimeTypeH264
	switch codec {
	case "h265":
		mime = webrtc.MimeTypeH265
	case "av1":
		mime = webrtc.MimeTypeAV1
	}
	sdp, err := offer.Unmarshal()
	if err != nil {
		return ""
	}
	rtpmap := strings.TrimPrefix(mime, "video/") + "/90000"
	for _, media := range sdp.MediaDescriptions {
		if media.MediaName.Media != "video" || media.MediaName.Port.Value == 0 {
			continue
		}
		for _, attr := range media.Attributes {
			fields := strings.Fields(attr.Value)
			if attr.Key == "rtpmap" && len(fields) == 2 && strings.EqualFold(fields[1], rtpmap) {
				return mime
			}
		}
	}
	return ""
}

func (h *ScreenHost) handleOffer(sessCtx context.Context, env hostEnvelope, pending *shareOffer) {
	var offer webrtc.SessionDescription
	if err := json.Unmarshal(env.Payload, &offer); err != nil {
		return
	}
	mime := offeredShareVideoCodec(&offer, h.shareCodec())
	if mime == "" {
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
	var settings webrtc.SettingEngine
	settings.SetIPFilter(stream.AllowICEIP)
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(settings))

	pc, err := api.NewPeerConnection(webrtc.Configuration{
		ICEServers:    h.getICEServers(),
		BundlePolicy:  webrtc.BundlePolicyMaxBundle,
		RTCPMuxPolicy: webrtc.RTCPMuxPolicyRequire,
	})
	if err != nil {
		return
	}

	attached := false
	defer func() {
		if !attached {
			_ = pc.Close()
		}
	}()
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: mime, ClockRate: 90000},
		"video",
		"xdesk-android-screen",
	)
	if err != nil {
		return
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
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

	v := &shareViewer{
		id:         env.From,
		sessionID:  env.SessionID,
		pc:         pc,
		track:      track,
		audioTrack: audioTrack,
		startTime:  time.Now(),
		cancel:     pending.cancel,
	}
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
			pending.cancel()
			h.removeViewer(v)
		}
	})

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == "ctrl-reliable" {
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
		return
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		return
	}
	if err := pc.SetLocalDescription(ans); err != nil {
		return
	}
	attached = h.addViewer(sessCtx, v, pending)
	if !attached {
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
	h.viewersMu.Lock()
	if offer := h.offers[env.From]; offer != nil && offer.sessionID == env.SessionID {
		if offer.kind == "rtc.offer" && len(offer.candidates) < 64 {
			offer.candidates = append(offer.candidates, cand)
		}
		h.viewersMu.Unlock()
		return
	}
	v := h.viewers[env.From]
	h.viewersMu.Unlock()
	if v != nil && v.sessionID == env.SessionID && v.pc != nil {
		_ = v.pc.AddICECandidate(cand)
	}
}

func (h *ScreenHost) handleRelayRequest(sessCtx context.Context, env hostEnvelope, offer *shareOffer) {
	relayURL := stream.RelayURL(h.cfg.ServerURL, env.SessionID, "host")
	hdr := http.Header{"Authorization": {"Bearer " + h.cfg.Token}}

	conn, _, err := websocket.DefaultDialer.DialContext(sessCtx, relayURL, hdr)
	if err != nil {
		return
	}
	v := &shareViewer{
		id:         env.From,
		sessionID:  env.SessionID,
		relayWS:    conn,
		relayVideo: make(chan []byte, 16),
		relayAudio: make(chan []byte, shareAudioQueueFrames),
		startTime:  time.Now(),
		cancel:     offer.cancel,
	}
	write := func(pkt []byte) error {
		_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, pkt)
	}
	if err := write(append([]byte{0x03}, h.streamStateJSON()...)); err != nil {
		v.close()
		return
	}
	if !h.addViewer(sessCtx, v, offer) {
		return
	}

	go func() {
		defer h.removeViewer(v)
		for {
			pkt := v.nextRelayPacket(sessCtx)
			if pkt == nil || write(pkt) != nil {
				return
			}
		}
	}()

	for {
		_, data, err := stream.ReadWS(conn)
		if err != nil {
			h.removeViewer(v)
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

func (v *shareViewer) nextRelayPacket(ctx context.Context) []byte {
	if ctx.Err() != nil {
		return nil
	}
	select {
	case pkt := <-v.relayAudio:
		return pkt
	default:
	}
	select {
	case <-ctx.Done():
		return nil
	case pkt := <-v.relayAudio:
		return pkt
	case pkt := <-v.relayVideo:
		return pkt
	}
}
