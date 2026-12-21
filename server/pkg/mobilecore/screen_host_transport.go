package mobilecore

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/quic-go/quic-go"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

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
