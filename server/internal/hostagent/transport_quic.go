package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"

	"xdesk/server/internal/hostagent/adaptation"
)

func (a *Agent) handleQUICOffer(slot *peerSlot, env signalingEnvelope) {
	start := time.Now()
	rootCtx := slot.ctx

	var req struct {
		AuthToken    string                    `json:"auth_token"`
		Opus         bool                      `json:"opus_datagrams"`
		Audio        bool                      `json:"audio_enabled"`
		Capabilities stream.StreamCapabilities `json:"capabilities"`
		videoPreferences
	}
	_ = json.Unmarshal(env.Payload, &req)
	if req.AuthToken == "" {
		return
	}

	// Signaling preloads ICE. Retry a failed lookup in parallel with setup:
	// waiting for /api/ice here can exhaust the viewer's QUIC answer budget.
	a.ice.Prefetch(a.cfg.ServerURL, a.token)
	cert, certHash, err := qstream.GeneratePinnedCert()
	if err != nil {
		log.Printf("[quic] cert gen failed: %v", err)
		return
	}

	udpConn, err := qstream.ListenUDP()
	if err != nil {
		log.Printf("[quic] ListenUDP failed: %v", err)
		return
	}

	stunServers := iceconfig.STUNAddresses(a.ice.Snapshot())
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
	negotiated := stream.NegotiateCapabilities(stream.StreamCapabilities{
		ProtocolVersion: stream.StreamProtocolVersion,
		PerFrameQUIC:    os.Getenv("XDESK_QUIC_PER_FRAME") == "1",
		Chroma444Decode: true,
		HDR10Decode:     true,
	}, req.Capabilities)
	ansPayload, _ := json.Marshal(map[string]any{
		"endpoints":      endpoints,
		"cert_sha256":    certHash,
		"auth_token":     req.AuthToken,
		"opus_datagrams": req.Opus,
		"capabilities":   negotiated,
	})
	if !a.sendWS(signalingEnvelope{
		Type:      "quic.answer",
		To:        env.From,
		SessionID: env.SessionID,
		Payload:   ansPayload,
	}) {
		cleanup()
		log.Printf("[quic] could not send answer peer=%s probe=%t", env.From, env.Candidate)
		return
	}
	answered := time.Now()

	sessCtx, cancel := context.WithCancel(rootCtx)
	ps := &peerSession{
		recoveryID:         env.SessionID,
		audioChange:        make(chan struct{}, 1),
		captureAudioChange: make(chan struct{}, 1),
		cancel:             cancel,
		rootCtx:            sessCtx,
		quicClose:          cleanup,
		abr:                adaptation.New(a.cfg.BitrateKbps),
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
	hc.SetPerFrameStream(negotiated.PerFrameQUIC)
	if !capture.BaselineRecovery {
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
