package mobilecore

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/quic-go/quic-go"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/rtcmedia"
	"xdesk/server/internal/stream"
)

func (h *ScreenHost) handleQUICOffer(sessCtx context.Context, env hostEnvelope, offer *shareOffer) {
	var req struct {
		AuthToken    string                    `json:"auth_token"`
		Opus         bool                      `json:"opus_datagrams"`
		Audio        bool                      `json:"audio_enabled"`
		Capabilities stream.StreamCapabilities `json:"capabilities"`
	}
	_ = json.Unmarshal(env.Payload, &req)
	if req.AuthToken == "" {
		return
	}

	cert, certHash, err := qstream.GeneratePinnedCert()
	if err != nil {
		return
	}
	udpConn, err := qstream.ListenUDP()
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

	negotiated := stream.NegotiateCapabilities(stream.StreamCapabilities{
		ProtocolVersion: stream.StreamProtocolVersion,
	}, req.Capabilities)
	ansPayload, _ := json.Marshal(map[string]any{
		"endpoints":      endpoints,
		"cert_sha256":    certHash,
		"auth_token":     req.AuthToken,
		"opus_datagrams": req.Opus,
		"capabilities":   negotiated,
	})
	sealed, err := endpointkey.Seal(h.cfg.endpointKey, env.SessionID, "quic.answer", ansPayload)
	if err != nil || !h.sendWSContext(sessCtx, hostEnvelope{
		Type:      "quic.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   sealed,
	}) {
		cleanup()
		return
	}

	cancel := offer.cancel
	v := &shareViewer{
		id:        env.From,
		sessionID: env.SessionID,
		quicClose: cleanup,
		opusAudio: req.Opus,
		startTime: time.Now(),
		cancel:    cancel,
	}
	v.muted.Store(!req.Audio)
	acceptCtx, acceptCancel := context.WithTimeout(sessCtx, 8*time.Second)
	ready := make(chan struct{})
	hc, err := qstream.AcceptHost(
		acceptCtx,
		ln,
		req.AuthToken,
		func(data []byte) {
			h.replyShareQUICControl(sessCtx, ready, v, data, func(reply []byte) {
				v.quicConn.SendCtrl(reply)
			})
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
			if sessCtx.Err() == nil && v.paused.Load() == 0 {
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
	close(ready)
}

func (h *ScreenHost) replyShareQUICControl(
	ctx context.Context, ready <-chan struct{}, v *shareViewer, data []byte, send func([]byte),
) {
	// Authentication is acknowledged before the host has attached its viewer.
	// Keep early packets on the control reader until attachment or cancellation.
	select {
	case <-ready:
	case <-ctx.Done():
		return
	}
	if ctx.Err() == nil {
		if reply := h.handleShareControl(v, data); reply != nil {
			send(reply)
		}
	}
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

	me := rtcmedia.NewMediaEngine()
	pc, err := rtcmedia.NewHostPeer(me, webrtc.SettingEngine{}, nil, h.getICEServers())
	if err != nil {
		return
	}

	attached := false
	defer func() {
		if !attached {
			_ = pc.Close()
		}
	}()
	var options []func(*webrtc.TrackLocalStaticRTP)
	if mime == webrtc.MimeTypeAV1 {
		options = append(options, webrtc.WithPayloader(func(webrtc.RTPCodecCapability) (rtp.Payloader, error) {
			return stream.AV1Payloader{}, nil
		}))
	}
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: mime, ClockRate: 90000},
		"video",
		"xdesk-android-screen",
		options...,
	)
	if err != nil {
		return
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		return
	}

	var audioTrack *webrtc.TrackLocalStaticSample
	if h.audioAvailable() {
		if at, aerr := webrtc.NewTrackLocalStaticSample(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
			"audio",
			"xdesk-android-audio",
		); aerr == nil {
			if audioSender, serr := pc.AddTrack(at); serr == nil {
				audioTrack = at
				go func() {
					for {
						if _, _, err := audioSender.ReadRTCP(); err != nil {
							return
						}
					}
				}()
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
					if v.paused.Load() == 0 {
						h.requestKeyframe()
					}
				}
			}
		}
	}()

	signal := iceconfig.AnswerSignals{Send: func(kind string, payload json.RawMessage) bool {
		return h.sendWSContext(sessCtx, hostEnvelope{
			Type: kind, To: env.From, SessionID: env.SessionID, Payload: payload,
		})
	}}
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if sessCtx.Err() == nil && iceconfig.AllowCandidate(c) {
			raw, _ := json.Marshal(c.ToJSON())
			signal.Candidate(raw)
		}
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
				if reply := h.handleShareControl(v, msg.Data); reply != nil {
					_ = dc.SendText(string(reply))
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
	ansRaw, err := json.Marshal(ans)
	if err != nil {
		return
	}
	sealed, err := endpointkey.Seal(h.cfg.endpointKey, env.SessionID, "rtc.answer", ansRaw)
	if err != nil {
		return
	}
	attached = h.addViewer(sessCtx, v, pending)
	if !attached {
		return
	}
	if !signal.Answer(sealed) {
		h.removeViewer(v)
	}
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

	conn, _, err := stream.WSDialerForURL(relayURL).DialContext(sessCtx, relayURL, hdr)
	if err != nil {
		return
	}
	secure, err := relaywire.Connect(sessCtx, conn, "desktop/"+env.SessionID, true, h.cfg.endpointKey)
	if err != nil {
		conn.Close()
		return
	}
	v := &shareViewer{
		id:         env.From,
		sessionID:  env.SessionID,
		relayWS:    conn,
		relayVideo: make(chan []byte, 4),
		relayCtrl:  make(chan []byte, 2),
		relayAudio: make(chan []byte, shareAudioQueueFrames),
		startTime:  time.Now(),
		cancel:     offer.cancel,
	}
	write := func(pkt []byte) error {
		_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
		return secure.WriteMessage(websocket.BinaryMessage, pkt)
	}
	if err := write(append([]byte{stream.RelayControl}, h.streamStateJSON()...)); err != nil {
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
			if pkt == nil {
				return
			}
			if pkt[0] != stream.RelayControl && (v.paused.Load() != 0 || (pkt[0] == stream.RelayAudio && v.muted.Load())) {
				continue
			}
			if write(pkt) != nil {
				return
			}
		}
	}()

	read := secure.ReadMessage
	for {
		_, data, err := read()
		if err != nil {
			h.removeViewer(v)
			return
		}
		if len(data) > 1 && data[0] == stream.RelayControl {
			if reply := h.handleShareControl(v, data[1:]); reply != nil {
				select {
				case v.relayCtrl <- append([]byte{stream.RelayControl}, reply...):
				default:
				}
			}
		}
	}
}

// One encoder feeds all viewers. A viewer may pause its own stream or opt
// out of audio, but must never reconfigure somebody else's encoder or input.
func (h *ScreenHost) handleShareControl(v *shareViewer, data []byte) []byte {
	var pkt struct {
		Type    string  `json:"type"`
		Hidden  *bool   `json:"hidden"`
		Standby *bool   `json:"standby"`
		TS      float64 `json:"ts"`
		Audio   *bool   `json:"audio_enabled"`
	}
	if json.Unmarshal(data, &pkt) != nil {
		return nil
	}
	switch pkt.Type {
	case "relay.ping":
		reply, _ := json.Marshal(map[string]any{"type": "relay.pong", "ts": pkt.TS})
		return reply
	case "audio.prefs", "stream.prefs":
		if pkt.Audio != nil {
			v.mediaMu.Lock()
			v.muted.Store(!*pkt.Audio)
			if !*pkt.Audio {
				discardShareQueue(v.relayAudio)
				discardShareQueue(v.directAudio)
			}
			v.mediaMu.Unlock()
		}
	case "stream.visibility", "stream.standby":
		flag, pause := uint32(1), pkt.Hidden
		if pkt.Type == "stream.standby" {
			flag, pause = 2, pkt.Standby
		}
		if pause == nil {
			return nil
		}
		request := false
		v.mediaMu.Lock()
		if *pause {
			if v.paused.Or(flag) == 0 {
				discardShareQueue(v.relayVideo)
				discardShareQueue(v.relayAudio)
				discardShareQueue(v.directVideo)
				discardShareQueue(v.directAudio)
			}
		} else if v.paused.Load()&flag != 0 {
			v.needKey.Store(true)
			request = v.paused.And(^flag) == flag
		}
		v.mediaMu.Unlock()
		if request {
			h.requestKeyframe()
		}
	case "keyframe.req", "capture.restart":
		if v.paused.Load() == 0 {
			h.requestKeyframe()
		}
	}
	return nil
}

func discardShareQueue[T any](queue chan T) {
	for n := len(queue); n > 0; n-- {
		select {
		case <-queue:
		default:
			return
		}
	}
}

func (v *shareViewer) nextRelayPacket(ctx context.Context) []byte {
	if ctx.Err() != nil {
		return nil
	}
	select {
	case pkt := <-v.relayCtrl:
		return pkt
	default:
	}
	select {
	case pkt := <-v.relayAudio:
		return pkt
	default:
	}
	select {
	case <-ctx.Done():
		return nil
	case pkt := <-v.relayCtrl:
		return pkt
	case pkt := <-v.relayAudio:
		return pkt
	case pkt := <-v.relayVideo:
		return pkt
	}
}
