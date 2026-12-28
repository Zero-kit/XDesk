package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/messages"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/rtcp"
	"github.com/pion/transport/v3/stdnet"
	"github.com/pion/webrtc/v4"
	"github.com/quic-go/quic-go"
)

func supportsHotBitrate(pipeline string) bool {
	return strings.HasPrefix(pipeline, "ScreenCaptureKit + VideoToolbox") ||
		strings.HasPrefix(pipeline, "DXGI + D3D11 + Hardware MFT")
}

func supportsAdaptiveBitrate(pipeline string) bool {
	return supportsHotBitrate(pipeline) || supportsCLIBitrate(pipeline)
}

func sendLatestBitrate(ch chan int, kbps int) {
	if ch == nil || kbps <= 0 {
		return
	}
	select {
	case ch <- kbps:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- kbps:
		default:
		}
	}
}

func (a *Agent) pushHotBitrate(ps *peerSession, kbps int) {
	ps.capLock.Lock()
	// A route or preference change may have superseded this feedback.
	if ps.abr != nil && kbps != ps.abr.Current() {
		ps.capLock.Unlock()
		return
	}
	if ps.bitrateCh == nil || ps.applied.FPS <= 0 || !supportsAdaptiveBitrate(ps.applied.Pipeline) {
		ps.capLock.Unlock()
		return
	}
	// Let the active encoder consume the target. Native pipelines adjust
	// in place. CLI pipelines debounce and reuse the same source and codec.
	ps.applied.Bitrate = kbps
	sendLatestBitrate(ps.bitrateCh, kbps)
	// Serialize the requested target with the subsequent encoder acknowledgement.
	a.sendCaptureState(ps, ps.applied)
	ps.capLock.Unlock()
}

// The viewer may request a direct preset before ICE selects a relay.
func (ps *peerSession) routeBitrate(quality string) int {
	if cap := stream.RelayBitrateCap(quality); ps.usingTURN && cap > 0 {
		return min(ps.requestedKbps, cap)
	}
	return ps.requestedKbps
}

func (a *Agent) selectedPairChanged(ps *peerSession, pair *webrtc.ICECandidatePair) {
	if pair == nil || pair.Local == nil || pair.Remote == nil {
		return
	}
	relay := pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay
	ps.capLock.Lock()
	if ps.abr != nil {
		ps.abr.selectPath(fmt.Sprintf("%s:%d/%d/%d|%s:%d/%d/%d",
			pair.Local.Address, pair.Local.Port, pair.Local.Protocol, pair.Local.Typ,
			pair.Remote.Address, pair.Remote.Port, pair.Remote.Protocol, pair.Remote.Typ))
	}
	ps.usingTURN = relay
	target := ps.routeBitrate(ps.targetQuality)
	if target <= 0 || target == ps.targetBitrateKbps {
		ps.capLock.Unlock()
		return
	}
	ps.targetBitrateKbps = target
	ps.abr.SetCeiling(target)
	if ps.bitrateCh != nil && ps.applied.FPS > 0 && supportsAdaptiveBitrate(ps.applied.Pipeline) {
		ps.applied.Bitrate = target
		sendLatestBitrate(ps.bitrateCh, target)
		a.sendCaptureState(ps, ps.applied)
		ps.capLock.Unlock()
		return
	}
	running := ps.capDone != nil
	ps.capLock.Unlock()
	if running {
		go a.startCapture(ps, false)
	}
}

func rtcOfferCodec(sdp, requested string) string {
	requested = normalizeTargetCodec(requested)
	av1, hevc := false, false
	for _, line := range strings.Split(sdp, "\n") {
		if !strings.HasPrefix(line, "a=rtpmap:") {
			continue
		}
		_, fmt, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(fmt)) {
		case "AV1/90000":
			av1 = true
		case "H265/90000":
			hevc = true
		}
	}
	if requested == codecAV1 && av1 {
		return codecAV1
	}
	if hevc && requested != codecH264 && requested != codecAV1 {
		return codecHEVC
	}
	return codecH264
}

// A negotiated RTP payload is immutable. Do not start a track the host
// cannot encode, even if the viewer offers it ahead of AVC.
func rtcCaptureCodec(sdp, request, platform string, wayland, nativeOnly bool) string {
	codec := rtcOfferCodec(sdp, request)
	if codec == codecAV1 && (platform != "windows" && platform != "linux" || wayland || nativeOnly) {
		codec = rtcOfferCodec(sdp, "")
	}
	if codec == codecHEVC && platform != "windows" && platform != "darwin" {
		return codecH264
	}
	return codec
}

func (a *Agent) handleOffer(slot *peerSlot, env signalingEnvelope) {
	rootCtx := slot.ctx
	var offer webrtc.SessionDescription
	if err := json.Unmarshal(env.Payload, &offer); err != nil {
		a.retirePeer(slot)
		return
	}
	var prefs struct {
		Codec     string `json:"codec"`
		AutoAV1   bool   `json:"auto_av1"`
		Chroma444 bool   `json:"chroma_444"`
	}
	_ = json.Unmarshal(env.Payload, &prefs)
	nativeOnly := runtime.GOOS == "windows" && prefs.Codec == codecAV1 && nativeWindowsCapture(captureEncoderPreference(a.cfg.SessionSettings))
	codec := rtcCaptureCodec(offer.SDP, prefs.Codec, runtime.GOOS, isLinuxWayland(), nativeOnly)

	a.ice.ensureFresh(rootCtx, a.cfg.ServerURL, a.token, env.Candidate)
	if rootCtx.Err() != nil {
		return
	}

	me := &webrtc.MediaEngine{}
	_ = me.RegisterDefaultCodecs()
	// Register H265 with empty SDPFmtpLine (wildcard match across Chrome/Safari/Viewer)
	// and PayloadType 116 to avoid colliding with default RTX/VP9 payload types.
	_ = me.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeH265,
			ClockRate: 90000,
		},
		PayloadType: 116,
	}, webrtc.RTPCodecTypeVideo)
	ir := &interceptor.Registry{}
	initBps := max(a.cfg.BitrateKbps, 5000) * 1000
	bweCh := make(chan cc.BandwidthEstimator, 1)
	if ccf, cerr := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) {
		return gcc.NewSendSideBWE(
			gcc.SendSideBWEInitialBitrate(initBps),
			gcc.SendSideBWEMinBitrate(1_000_000),
			gcc.SendSideBWEMaxBitrate(50_000_000),
			gcc.SendSideBWEPacer(gcc.NewNoOpPacer()),
		)
	}); cerr == nil {
		ccf.OnNewPeerConnection(func(_ string, estimator cc.BandwidthEstimator) {
			select {
			case bweCh <- estimator:
			default:
			}
		})
		ir.Add(ccf)
		_ = webrtc.ConfigureTWCCHeaderExtensionSender(me, ir)
	}
	_ = webrtc.RegisterDefaultInterceptors(me, ir)
	network, err := stdnet.NewNet()
	if err != nil {
		log.Printf("[rtc] enumerate network interfaces: %v", err)
		return
	}
	sessCtx, cancel := context.WithCancel(rootCtx)
	var settings webrtc.SettingEngine
	settings.SetNet(sessionNet{Net: network, ctx: sessCtx})
	settings.SetIPFilter(stream.AllowICEIP)
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithInterceptorRegistry(ir), webrtc.WithSettingEngine(settings))
	servers := a.ice.snapshot()
	if env.Candidate {
		// A relay-to-direct upgrade cannot promote a TURN pair. Do not
		// allocate a second relay or start capture for that unusable route.
		servers = iceconfig.DirectOnly(servers)
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{
		ICEServers:    servers,
		BundlePolicy:  webrtc.BundlePolicyMaxBundle,
		RTCPMuxPolicy: webrtc.RTCPMuxPolicyRequire,
	})
	if err != nil {
		cancel()
		log.Printf("[rtc] NewPeerConnection error: %v", err)
		return
	}

	videoTrack, err := newRTCWriter(sessCtx, false, codec)
	if err != nil {
		cancel()
		_ = pc.Close()
		return
	}
	rtpSender, err := pc.AddTrack(videoTrack)
	if err != nil {
		cancel()
		_ = pc.Close()
		return
	}
	var audioTrack SampleWriter
	if audio, e := newRTCWriter(sessCtx, true, ""); e == nil {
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

	ps := &peerSession{
		recoveryID:         env.SessionID,
		audioChange:        make(chan struct{}, 1),
		captureAudioChange: make(chan struct{}, 1),
		pc:                 pc,
		cancel:             cancel,
		videoTrack:         videoTrack,
		targetCodec:        codec,
		autoAV1:            codec == codecAV1 && prefs.AutoAV1,
		chroma444:          codec == codecH264 && prefs.Chroma444,
		audioTrack:         audioTrack,
		rootCtx:            sessCtx,
		abr:                newHostABR(a.cfg.BitrateKbps),
	}
	ps.probing.Store(env.Candidate)

	if dtls := rtpSender.Transport(); dtls != nil && dtls.ICETransport() != nil {
		dtls.ICETransport().OnSelectedCandidatePairChange(func(pair *webrtc.ICECandidatePair) {
			if pair != nil && pair.Local != nil && pair.Remote != nil {
				log.Printf("[rtc] selected pair peer=%s probe=%t local=%s remote=%s", env.From, env.Candidate, pair.Local.Typ, pair.Remote.Typ)
			}
			a.selectedPairChanged(ps, pair)
		})
	}

	startedAt := time.Now()
	go func() {
		select {
		case <-sessCtx.Done():
			return
		case est := <-bweCh:
			est.OnTargetBitrateChange(func(bps int) {
				if sessCtx.Err() != nil || ps.abr == nil || bps <= 0 {
					return
				}
				now := time.Now()
				if now.Sub(startedAt) < 3*time.Second {
					return
				}
				if next, ok := ps.abr.ObserveBandwidth(bps/1000, now); ok {
					a.pushHotBitrate(ps, next)
				}
			})
		}
	}()
	go func() {
		for {
			pkts, _, rtcpErr := rtpSender.ReadRTCP()
			if rtcpErr != nil {
				return
			}
			now := time.Now()
			for _, pkt := range pkts {
				switch p := pkt.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					ps.requestKeyframe()
				case *rtcp.ReceiverEstimatedMaximumBitrate:
					// Ignore browser WebRTC cold-start REMB estimates during the first 4s ramp-up.
					if ps.abr != nil && p.Bitrate > 0 && now.Sub(startedAt) >= 4*time.Second {
						if next, ok := ps.abr.ObserveBandwidth(int(p.Bitrate/1000), now); ok {
							a.pushHotBitrate(ps, next)
						}
					}
				case *rtcp.ReceiverReport:
					if ps.abr != nil && len(p.Reports) > 0 {
						lossPct := float64(p.Reports[0].FractionLost) * 100.0 / 256.0
						if next, ok := ps.abr.ObserveLoss(lossPct, now); ok {
							a.pushHotBitrate(ps, next)
						}
					}
				}
			}
		}
	}()

	videoTrack.sent = &ps.videoSent
	go videoTrack.paceLoop(ps, func() {
		if next, ok := ps.abr.OnCongestionDrop(time.Now()); ok {
			a.pushHotBitrate(ps, next)
		}
	})
	if !a.attachPeer(slot, ps) {
		return
	}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if sessCtx.Err() != nil || !iceconfig.AllowCandidate(c) {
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
			a.startCapture(ps, true)
			if audioTrack != nil {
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
				go a.sendCurrentPrivacy(ps)
				go a.runSmartMouseLoop(sessCtx, ps)
				go a.runClipboardSyncLoop(sessCtx, ps)
			})
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				a.handleControlPacket(ps, msg.Data)
			})
		}
	})

	if err := pc.SetRemoteDescription(offer); err != nil {
		log.Printf("[rtc] SetRemoteDescription failed: %v", err)
		a.retirePeer(slot)
		return
	}
	a.enableICE(slot, pc)
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		log.Printf("[rtc] CreateAnswer failed: %v", err)
		a.retirePeer(slot)
		return
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		log.Printf("[rtc] SetLocalDescription failed: %v", err)
		a.retirePeer(slot)
		return
	}
	log.Printf("[rtc] answer created peer=%s codec=%s", env.From, codec)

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

	mode, valid := stream.RelayTool(env.Payload)
	if !valid {
		return
	}
	headless := mode != ""

	relayURL := stream.RelayURL(a.cfg.ServerURL, env.SessionID, "host")
	hdr := http.Header{"Authorization": {"Bearer " + a.token}}

	conn, _, err := stream.WSDialer().DialContext(rootCtx, relayURL, hdr)
	if err != nil {
		log.Printf("[ws-relay] host dial failed: %v", err)
		return
	}

	sessCtx, cancel := context.WithCancel(rootCtx)
	ctrlCh := make(chan []byte, 128)
	var videoCh, audioCh chan relayFrame
	var wsVideo *wsSampleWriter
	var videoTrack, audioTrack SampleWriter
	var abr *hostABR
	if !headless {
		videoCh = make(chan relayFrame, stream.RelayVideoQueueFrames)
		audioCh = make(chan relayFrame, 4)
		now := time.Now()
		wsVideo = &wsSampleWriter{ctx: sessCtx, ch: videoCh, frameType: 0x01, startTime: now}
		videoTrack = wsVideo
		audioTrack = &wsSampleWriter{ctx: sessCtx, ch: audioCh, frameType: 0x02, startTime: now}
		abr = newHostABR(a.cfg.BitrateKbps)
	}
	ps := &peerSession{
		recoveryID:         env.SessionID,
		audioChange:        make(chan struct{}, 1),
		captureAudioChange: make(chan struct{}, 1),
		cancel:             cancel,
		rootCtx:            sessCtx,
		relayWS:            conn,
		relayCtrlCh:        ctrlCh,
		videoTrack:         videoTrack,
		audioTrack:         audioTrack,
		abr:                abr,
		headless:           headless,
		toolMode:           mode,
	}

	if wsVideo != nil {
		wsVideo.refresh = func(r stream.RelayRefresh) { a.recoverRelayVideo(ps, r == stream.RelayCongested) }
		wsVideo.keys = &ps.keysGenerated
		wsVideo.standby = &ps.standby
	}
	if !a.attachPeer(slot, ps) {
		return
	}

	log.Printf("[ws-relay] host connected peer=%s session=%s mode=%s", env.From, env.SessionID, mode)

	if reason := a.toolDenied(mode); reason != "" {
		a.auditTool(ps, mode+".denied")
		b, _ := messages.Marshal(map[string]any{"type": "session.denied", "error": reason})
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if conn.WriteMessage(websocket.BinaryMessage, append([]byte{3}, b...)) == nil {
			// Give the controller time to consume the denial before the relay closes both sockets.
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, _, _ = conn.ReadMessage()
		}
		a.retirePeer(slot)
		return
	}

	go func() {
		writeBin := func(msg []byte) bool {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			return conn.WriteMessage(websocket.BinaryMessage, msg) == nil

		}
		for {
			// Control and audio must not wait behind a backlog of pictures.
			var frame relayFrame
			select {
			case <-sessCtx.Done():
				return
			case msg := <-ctrlCh:
				frame.data = msg
			case frame = <-audioCh:
			default:
				select {
				case <-sessCtx.Done():
					return
				case msg := <-ctrlCh:
					frame.data = msg
				case frame = <-audioCh:
				case frame = <-videoCh:
					if !wsVideo.takeVideo(frame, time.Now()) {
						continue
					}
				}
			}
			if !frame.at.IsZero() && (ps.standby.Load() ||
				frame.data[0] == 2 && (ps.audioMuted.Load() || time.Since(frame.at) > 80*time.Millisecond)) {
				continue
			}
			if !writeBin(frame.data) {
				a.retirePeer(slot)
				return
			}
			frame.sent(ps)
		}
	}()

	if headless {
		readyMsg, _ := json.Marshal(map[string]any{
			"type": "session.ready",
			"mode": mode,
			"os":   runtime.GOOS,
		})
		a.sendCtrlJSON(ps, readyMsg)
	} else {
		a.muteFor(slot)
		a.seedRelayMedia(ps, env.Payload)
		a.startCapture(ps, true)
		if ps.audioTrack != nil {
			ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
		}
		go a.runSmartMouseLoop(sessCtx, ps)
		go a.runClipboardSyncLoop(sessCtx, ps)
	}

	read := stream.NewWSReader(conn)
	for {
		_, data, err := read()
		if err != nil {
			a.retirePeer(slot)
			return
		}
		if len(data) < 2 {
			continue
		}
		switch data[0] {
		case 0x04:
			if !headless {
				ps.handleInputPacket(data[1:])
			}
		case 0x03:
			a.handleControlPacket(ps, data[1:])
		}
	}
}

func (a *Agent) handleQUICOffer(slot *peerSlot, env signalingEnvelope) {
	start := time.Now()
	rootCtx := slot.ctx

	var req struct {
		AuthToken string `json:"auth_token"`
		Opus      bool   `json:"opus_datagrams"`
		Audio     bool   `json:"audio_enabled"`
		videoPreferences
	}
	_ = json.Unmarshal(env.Payload, &req)
	if req.AuthToken == "" {
		return
	}

	// Signaling preloads ICE. Retry a failed lookup in parallel with setup:
	// waiting for /api/ice here can exhaust the viewer's QUIC answer budget.
	a.ice.prefetch(a.cfg.ServerURL, a.token)
	cert, certHash, err := qstream.GeneratePinnedCert()
	if err != nil {
		log.Printf("[quic] cert gen failed: %v", err)
		return
	}

	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	if err != nil {
		udpConn, err = net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	}
	if err != nil {
		log.Printf("[quic] ListenUDP failed: %v", err)
		return
	}

	stunServers := iceconfig.STUNAddresses(a.ice.snapshot())
	endpoints := qstream.DiscoverEndpoints(udpConn, stunServers)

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
	answered := time.Now()

	sessCtx, cancel := context.WithCancel(rootCtx)
	ps := &peerSession{
		recoveryID:         env.SessionID,
		audioChange:        make(chan struct{}, 1),
		captureAudioChange: make(chan struct{}, 1),
		cancel:             cancel,
		rootCtx:            sessCtx,
		quicClose:          cleanup,
		abr:                newHostABR(a.cfg.BitrateKbps),
	}
	ps.probing.Store(env.Candidate)

	ps.audioMuted.Store(!req.Audio)
	ps.seedQUICMedia(req.videoPreferences)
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
		log.Printf("[quic] handshake ended peer=%s probe=%t endpoints=%d stun_servers=%d answer_ms=%d wait_ms=%d err=%v",
			env.From, env.Candidate, len(endpoints), len(stunServers), answered.Sub(start).Milliseconds(), time.Since(answered).Milliseconds(), err)
		cancel()
		cleanup()
		return
	}

	ps.quicConn = hc
	if !baselineRecovery {
		hc.SetKeyframeRetry(ps.requestKeyframe)
	}
	hc.SetOnCongestion(func(needIDR bool) {
		if needIDR {
			ps.requestKeyframe()
		}
		if ps.abr != nil {
			if next, ok := ps.abr.OnCongestionDrop(time.Now()); ok {
				a.pushHotBitrate(ps, next)
			}
		}
	})
	hc.SetOnHealthy(func() {
		if ps.abr != nil {
			if next, ok := ps.abr.ObserveLoss(0, time.Now()); ok {
				a.pushHotBitrate(ps, next)
			}
		}
	})
	ps.videoTrack = &quicSampleWriter{hc: hc}
	if req.Opus {
		ps.audioTrack = quicAudioWriter{hc}
	}

	if !a.attachPeer(slot, ps) {
		return
	}
	close(ready)
	if ps.audioTrack != nil {
		ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
	}
	log.Printf("[quic] host connected peer=%s probe=%t endpoints=%d answer_ms=%d elapsed_ms=%d",
		env.From, env.Candidate, len(endpoints), answered.Sub(start).Milliseconds(), time.Since(start).Milliseconds())
	a.sendDisplayList(ps)
	a.muteFor(slot)
	a.startCapture(ps, true)
	go a.runSmartMouseLoop(sessCtx, ps)
	go a.runClipboardSyncLoop(sessCtx, ps)
}
