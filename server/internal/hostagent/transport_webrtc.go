package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"runtime"
	"strings"
	"time"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/hostnet"
	"xdesk/server/internal/hostagent/winservice"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/rtcmedia"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/rtcp"
	"github.com/pion/transport/v3/stdnet"
	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/hostagent/adaptation"
)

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
	nativeOnly := runtime.GOOS == "windows" && prefs.Codec == codecAV1 && capture.NativeWindows(winservice.EncoderPreference(a.cfg.SessionSettings))
	codec := rtcCaptureCodec(offer.SDP, prefs.Codec, runtime.GOOS, capture.IsWayland(), nativeOnly)

	a.ice.EnsureFresh(rootCtx, a.cfg.ServerURL, a.token, env.Candidate)
	if rootCtx.Err() != nil {
		return
	}

	me := rtcmedia.NewMediaEngine()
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
	settings.SetNet(hostnet.SessionNet(sessCtx, network))
	servers := a.ice.Snapshot()
	if env.Candidate {
		// A relay-to-direct upgrade cannot promote a TURN pair. Do not
		// allocate a second relay or start capture for that unusable route.
		servers = iceconfig.DirectOnly(servers)
	}
	pc, err := rtcmedia.NewHostPeer(me, settings, ir, servers)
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
		abr:                adaptation.New(a.cfg.BitrateKbps),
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

	signals := iceconfig.AnswerSignals{Send: func(kind string, payload json.RawMessage) bool {
		a.wsMu.Lock()
		defer a.wsMu.Unlock()
		if sessCtx.Err() != nil || a.ws == nil {
			return false
		}
		return a.sendWSLocked(signalingEnvelope{Type: kind, To: env.From, SessionID: env.SessionID, Payload: payload})
	}}
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if sessCtx.Err() == nil && iceconfig.AllowCandidate(c) {
			raw, _ := json.Marshal(c.ToJSON())
			signals.Candidate(raw)
		}
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if sessCtx.Err() != nil {
			return
		}
		a.updateRTCDisconnect(slot, pc, state)
		log.Printf("[rtc] peer=%s state=%s", env.From, state.String())
		if state == webrtc.PeerConnectionStateConnected {
			a.muteFor(slot)
			a.startCapture(ps, true)
			if audioTrack != nil {
				ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
			}
		} else if state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateFailed {
			a.retirePeer(slot)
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
				a.publishCaptureState(ps, nil)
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
	if !signals.Answer(ansRaw) {
		a.retirePeer(slot)
	}
}
