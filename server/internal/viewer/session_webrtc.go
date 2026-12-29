package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/rtcmedia"
	"xdesk/server/internal/stream"
)

func (s *Session) initPeerConnection(a *attempt, iceServers []webrtc.ICEServer) error {
	active := func() bool { return s.live(a) && s.getMode() == "p2p" }
	checkProbe := func() {
		if s.probeReady != nil && s.connected.Load() && s.inputOpen.Load() && s.ctrlOpen.Load() {
			s.probeReady()
		}
	}
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		return err
	}
	// Register H265/HEVC only when neither H.264-only nor 4:4:4 chroma (H.264-only) is requested.
	if s.preferredCodec() != "h264" {
		_ = rtcmedia.RegisterHEVC(m)
	}

	i := &interceptor.Registry{}
	if traceRecovery {
		i.Add(&a.recovery)
	}
	register := registerRecovery
	if baselineRecovery {
		register = webrtc.RegisterDefaultInterceptors
	}
	if err := register(m, i); err != nil {
		return err
	}
	var settings webrtc.SettingEngine
	settings.SetIPFilter(stream.AllowICEIP)
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(i), webrtc.WithSettingEngine(settings))
	rtcCfg := webrtc.Configuration{
		ICEServers:    iceServers,
		BundlePolicy:  webrtc.BundlePolicyMaxBundle,
		RTCPMuxPolicy: webrtc.RTCPMuxPolicyRequire,
	}
	if s.preferredTransport() == "turn" {
		rtcCfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	} else if s.candidateFor != "" {
		rtcCfg.ICEServers = iceconfig.DirectOnly(iceServers)
	}
	pc, err := api.NewPeerConnection(rtcCfg)
	if err != nil {
		return err
	}

	video, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	})
	if err == nil {
		err = video.SetCodecPreferences(s.rtcVideoCodecs(video.Receiver().GetParameters().Codecs))
	}
	if err != nil {
		_ = pc.Close()
		return err
	}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		_ = pc.Close()
		return err
	}

	orderedFalse := false
	maxRetrans := uint16(0)
	inputDC, err := pc.CreateDataChannel("input-rt", &webrtc.DataChannelInit{
		Ordered:        &orderedFalse,
		MaxRetransmits: &maxRetrans,
	})
	if err != nil {
		_ = pc.Close()
		return err
	}
	inputDC.OnOpen(func() {
		if !active() {
			return
		}
		s.inputOpen.Store(true)
		checkProbe()
	})
	inputDC.OnClose(func() {
		if !active() {
			return
		}
		s.inputOpen.Store(false)
		if s.candidateFor != "" {
			s.cancel()
		}
	})

	ctrlDC, err := pc.CreateDataChannel("ctrl-reliable", nil)
	if err != nil {
		_ = pc.Close()
		return err
	}
	ctrlDC.OnOpen(func() {
		if !active() {
			return
		}
		s.ctrlOpen.Store(true)
		if s.probeReady == nil {
			s.sendCurrentPrefs()
		} else {
			checkProbe()
		}
	})
	ctrlDC.OnClose(func() {
		if !active() {
			return
		}
		s.ctrlOpen.Store(false)
		if s.candidateFor != "" {
			s.cancel()
		}
	})
	ctrlDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		if !active() {
			return
		}
		s.rxCount.Add(1)
		s.handleControlText(msg.Data)
	})

	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		_ = pc.Close()
		return context.Canceled
	}
	s.earlyICE, s.remoteDescReady = nil, false
	s.pc = pc
	s.inputDC = inputDC
	s.ctrlDC = ctrlDC
	s.pcMu.Unlock()

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if !active() || !iceconfig.AllowCandidate(c) {
			return
		}
		raw, _ := json.Marshal(c.ToJSON())
		a.sendRTC(signalingMsg{
			Type:      "rtc.ice",
			To:        s.cfg.DeviceID,
			SessionID: a.id,
			Payload:   raw,
		}, s.sendSignaling)
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if !active() || pc.ConnectionState() != state {
			return
		}
		switch state {
		case webrtc.PeerConnectionStateConnected:
			s.clearP2PTimer()
			s.connected.Store(true)
			a.watch.start(time.Now())
			checkProbe()
			if s.gotFirstFrame.Load() && s.cb.OnStatus != nil && !s.cfg.WaitForPresentation {
				s.cb.OnStatus("")
			}
		case webrtc.PeerConnectionStateFailed:
			s.clearP2PTimer()
			if s.getMode() == "p2p" {
				go s.startWSRelay(a)
			} else {
				s.reconnectAttempt(a, Localized("连接已中断，正在自动重连...", "Connection lost. Reconnecting…"))
			}
		case webrtc.PeerConnectionStateDisconnected:
			s.scheduleP2PDisconnect(a, pc)
			if s.getMode() == "p2p" && s.cb.OnStatus != nil {
				a.watch.mu.Lock()
				a.watch.presented = false
				a.watch.mu.Unlock()
				s.cb.OnStatus(Localized("WebRTC 网络波动，正在重连...", "WebRTC unstable. Reconnecting…"))
			}
		}
	})

	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if !active() {
			return
		}
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			go s.readVideoTrack(pc, track, active, a)
		} else if track.Kind() == webrtc.RTPCodecTypeAudio && strings.EqualFold(track.Codec().MimeType, webrtc.MimeTypeOpus) {
			go s.readOpus(track, active)
		}
	})

	return nil
}

func (s *Session) scheduleP2PDisconnect(a *attempt, pc *webrtc.PeerConnection) {
	s.p2pTimerMu.Lock()
	defer s.p2pTimerMu.Unlock()
	if !s.live(a) || s.getMode() != "p2p" || pc.ConnectionState() != webrtc.PeerConnectionStateDisconnected {
		return
	}
	if s.p2pDisconnectTimer != nil {
		s.p2pDisconnectTimer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(3*time.Second, func() {
		s.p2pTimerMu.Lock()
		current := s.p2pDisconnectTimer == timer
		if current {
			s.p2pDisconnectTimer = nil
		}
		s.p2pTimerMu.Unlock()
		if current && s.live(a) && pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
			go s.startWSRelay(a)
		}
	})
	s.p2pDisconnectTimer = timer
}

func (s *Session) readVideoTrack(pc *webrtc.PeerConnection, track *webrtc.TrackRemote, active func() bool, a *attempt) {
	ssrc := uint32(track.SSRC())
	s.videoSSRC.Store(ssrc)

	mime := strings.ToLower(track.Codec().MimeType)
	isHEVC := strings.Contains(mime, "h265") || strings.Contains(mime, "hevc")
	codecLabel := "H.264"
	switch {
	case isHEVC:
		codecLabel = "H.265"
	case strings.EqualFold(mime, webrtc.MimeTypeAV1):
		codecLabel = "AV1"
	case !strings.EqualFold(mime, webrtc.MimeTypeH264):
		s.decoderUnavailable()
		return
	}
	s.modeMu.Lock()
	s.activeCodec = codecLabel
	s.modeMu.Unlock()

	s.readVideoPackets(track, active, a, ssrc, codecLabel, func() {
		_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
	})
}

type videoRTPReader interface {
	ReadRTP() (*rtp.Packet, interceptor.Attributes, error)
	SetReadDeadline(time.Time) error
	HasRTX() bool
}

// A local deadline wakes the assembler without terminating the track. Pion
// checks its RTX queue only on entry to ReadRTP, so give a repair received
// during the blocking primary read a chance before declaring the gap lost.
func readVideoPacket(track videoRTPReader, armed bool) (*rtp.Packet, interceptor.Attributes, error) {
	for retry := false; ; retry = true {
		pkt, attrs, err := track.ReadRTP()
		if err == nil || !armed {
			return pkt, attrs, err
		}
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			return nil, nil, err
		}
		if retry || !track.HasRTX() {
			return nil, nil, nil
		}
	}
}

const startupPLIRetry = 1500 * time.Millisecond

type videoFeedback struct {
	startup, nextPLI time.Time
	pending          bool
}

func (f *videoFeedback) deadline(reorder time.Time) time.Time {
	due := f.startup
	if f.pending && (due.IsZero() || f.nextPLI.Before(due)) {
		due = f.nextPLI
	}
	if !reorder.IsZero() && (due.IsZero() || reorder.Before(due)) {
		return reorder
	}
	return due
}

func (f *videoFeedback) request(now time.Time, needPLI bool, frames [][]byte, codec string) bool {
	if len(frames) != 0 {
		f.startup = time.Time{}
	}
	// Coalesce losses during the cooldown. A complete random access frame
	// arriving in the meantime makes the deferred PLI redundant.
	if needPLI {
		f.pending = true
	} else if f.pending {
		for _, frame := range frames {
			if decoderReady(frame, codec) {
				f.pending = false
				break
			}
		}
	}
	retryDue := !f.startup.IsZero() && !now.Before(f.startup)
	lossDue := f.pending && !now.Before(f.nextPLI)
	if !retryDue && !lossDue {
		return false
	}
	f.pending = false
	f.nextPLI = now.Add(350 * time.Millisecond)
	if !f.startup.IsZero() {
		f.startup = now.Add(startupPLIRetry)
	}
	return true
}

// Keep packet delivery, loss expiry and PLI feedback on the same goroutine.
// TrackRemote reuses its read timer, and blocks indefinitely on an idle desktop
// with no incomplete frame or outstanding repair.
func (s *Session) readVideoPackets(track videoRTPReader, active func() bool, a *attempt, ssrc uint32, codecLabel string, requestPLI func()) {
	asm := newRTPFrameAssembler(codecLabel == "H.265", 30*time.Millisecond)
	asm.isAV1 = codecLabel == "AV1"
	if traceRecovery {
		asm.stats = &a.recovery
	}
	if !s.hidden.Load() {
		requestPLI()
	}
	now := time.Now()
	feedback := videoFeedback{startup: now.Add(startupPLIRetry)}
	var armed, nextBudget time.Time

	for {
		deadline := feedback.deadline(asm.deadline())
		// While a long frame is arriving, keep the existing earlier wakeup
		// and recheck progress there rather than resetting on each fragment.
		if deadline != armed && (deadline.IsZero() || !now.Before(armed) || deadline.Before(armed)) {
			if err := track.SetReadDeadline(deadline); err != nil {
				return
			}
			armed = deadline
		}
		pkt, attrs, err := readVideoPacket(track, !armed.IsZero())
		if err != nil || !active() {
			return
		}
		now = time.Now()
		before := asm.droppedFrames
		var frames [][]byte
		var needPLI bool
		if pkt == nil {
			frames, needPLI = asm.drainReady(now)
		} else {
			s.mediaBytes.Add(uint64(len(pkt.Payload)))
			if !baselineRecovery && !now.Before(nextBudget) {
				s.modeMu.RLock()
				asm.maxWait = s.gapBudget.wait(now)
				s.modeMu.RUnlock()
				nextBudget = now.Add(100 * time.Millisecond)
			}
			if asm.stats != nil {
				discarded := asm.hasExpected && seqBefore(pkt.SequenceNumber, asm.expectedSeq) || asm.hasDroppedTS && pkt.Timestamp == asm.droppedTS
				asm.stats.packet(ssrc, pkt.SequenceNumber, now, discarded, attrs.Get(webrtc.AttributeRtxSsrc) != nil, asm.maxWait)
			}
			frames, needPLI = asm.Push(pkt, now)
		}
		if dropped := asm.droppedFrames - before; dropped > 0 {
			s.droppedFrames.Add(dropped)
		}
		if feedback.request(now, needPLI, frames, codecLabel) && !s.hidden.Load() {
			requestPLI()
		}
		for _, frameCopy := range frames {
			s.gotFirstFrame.Store(true)
			s.frameCounter.Add(1)
			s.byteCounter.Add(int64(len(frameCopy)))
			a.watch.packet(time.Now())
			if !s.cfg.WaitForPresentation {
				s.presented()
			}
			s.deliverVideo(frameCopy, codecLabel, false)
		}
	}
}

func (s *Session) sendOffer(a *attempt) error {
	s.pcMu.Lock()
	if !s.live(a) {
		s.pcMu.Unlock()
		return nil
	}
	pc := s.pc
	s.pcMu.Unlock()
	if pc == nil {
		return errors.New(Localized("PeerConnection 未初始化", "PeerConnection not initialized"))
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	codec := s.rtcOfferCodec()
	raw, _ := json.Marshal(struct {
		webrtc.SessionDescription
		Codec     string `json:"codec"`
		AutoAV1   bool   `json:"auto_av1,omitempty"`
		Chroma444 bool   `json:"chroma_444"`
	}{offer, codec, s.automaticAV1Request(codec), s.chroma444.Load()})
	a.sendRTC(signalingMsg{
		Type:         "rtc.offer",
		To:           s.cfg.DeviceID,
		SessionID:    a.id,
		Payload:      raw,
		Candidate:    s.candidateFor != "",
		CandidateFor: s.candidateFor,
	}, s.sendSignaling)

	s.p2pTimerMu.Lock()
	if !s.live(a) || s.connected.Load() {
		s.p2pTimerMu.Unlock()
		return nil
	}
	if s.p2pTimer != nil {
		s.p2pTimer.Stop()
	}
	wait := 5 * time.Second
	if s.preferredTransport() == "turn" {
		wait = 8 * time.Second
	}
	s.p2pTimer = time.AfterFunc(wait, func() {
		if s.live(a) && !s.connected.Load() && s.getMode() == "p2p" {
			go s.startWSRelay(a)
		}
	})
	s.p2pTimerMu.Unlock()
	return nil
}

func (s *Session) handleAnswer(payload json.RawMessage) {
	if len(payload) == 0 {
		return
	}
	var ans webrtc.SessionDescription
	if json.Unmarshal(payload, &ans) != nil {
		return
	}
	s.pcMu.Lock()
	pc := s.pc
	s.pcMu.Unlock()
	if pc != nil && pc.SetRemoteDescription(ans) == nil {
		s.pcMu.Lock()
		if s.pc == pc {
			for _, c := range s.earlyICE {
				_ = pc.AddICECandidate(c)
			}
			s.earlyICE = nil
			s.remoteDescReady = true
		}
		s.pcMu.Unlock()
	}
}

func (s *Session) handleICE(payload json.RawMessage) {
	if len(payload) == 0 {
		return
	}
	var cand webrtc.ICECandidateInit
	if json.Unmarshal(payload, &cand) != nil {
		return
	}
	s.pcMu.Lock()
	defer s.pcMu.Unlock()
	if s.pc == nil {
		return
	}
	if !s.remoteDescReady {
		if len(s.earlyICE) < 64 {
			s.earlyICE = append(s.earlyICE, cand)
		}
		return
	}
	_ = s.pc.AddICECandidate(cand)
}
