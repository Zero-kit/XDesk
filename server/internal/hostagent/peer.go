package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/consent"
	"xdesk/server/internal/hostagent/gamepad"
	"xdesk/server/internal/hostagent/terminal"

	"github.com/pion/webrtc/v4"
)

var (
	lockOnDisconnectDelay = 5 * time.Second
	lockWorkstationFunc   = LockWorkstation
)

func (a *Agent) cancelPendingLockLocked() {
	if a.lockTimer != nil {
		a.lockTimer.Stop()
		a.lockTimer = nil
	}
}

func (a *Agent) scheduleLockOnDisconnect() {
	a.peersMu.Lock()
	defer a.peersMu.Unlock()
	a.cancelPendingLockLocked()
	if a.powerPending {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(lockOnDisconnectDelay, func() {
		a.peersMu.Lock()
		if a.lockTimer != timer {
			a.peersMu.Unlock()
			return
		}
		a.lockTimer = nil
		for _, s := range a.peers {
			if s.peer == nil || !s.peer.headless {
				a.peersMu.Unlock()
				return
			}
		}
		a.peersMu.Unlock()
		if err := lockWorkstationFunc(); err != nil {
			log.Printf("[host] lock on disconnect failed: %v", err)
		}
	})
	a.lockTimer = timer
}

// Reserve in signaling order, before asynchronous dialing. Even a fallback
// with the same SessionID gets a distinct slot for its transport callbacks.
type peerSlot struct {
	id, session, kind  string
	source             string
	previous           *peerSlot // exact desktop relay that admitted this probe
	ctx                context.Context
	cancel             context.CancelFunc
	assistanceApproved bool // set only by connectPeer after a local decision
	// All fields below are protected by Agent.peersMu.
	peer           *peerSession
	ice            *webrtc.PeerConnection
	candidates     []webrtc.ICECandidateInit
	rtcDisconnect  *time.Timer
	stopRTCContext func() bool
}

// Caller holds peersMu. A tool or a dial still in progress has no
// desktop privacy state to pass on to a direct connection.
func (slot *peerSlot) liveDesktopRelay() bool {
	return slot != nil && !assistanceID(slot.session) && slot.kind == "relay.request" && slot.ctx.Err() == nil &&
		slot.peer != nil && !slot.peer.headless && slot.peer.rootCtx.Err() == nil
}

func (a *Agent) reservePeer(parent context.Context, env signalingEnvelope) *peerSlot {
	assist := assistanceID(env.SessionID)
	if assist && !validAssistanceRequest(env) || assistanceID(env.CandidateFor) {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	slot := &peerSlot{id: env.From, session: env.SessionID, kind: env.Type, source: env.SourceDevice, ctx: ctx, cancel: cancel}
	a.peersMu.Lock()
	// A previously connected controller must not be able to approve a
	// second account's prompt, or use an assistance session as a handover.
	conflict := assist && (len(a.peers) > 0 || a.hadPeer || a.lockTimer != nil || a.privacyActive.Load())
	for _, peer := range a.peers {
		if assistanceID(peer.session) {
			conflict = true
			break
		}
	}
	if a.powerPending || conflict {
		a.peersMu.Unlock()
		cancel()
		return nil
	}
	if env.Candidate {
		previous := a.peers[env.CandidatePeer]
		if (env.Type != "quic.offer" && env.Type != "rtc.offer") || env.CandidatePeer == env.From ||
			env.CandidateFor == "" || env.CandidateFor == env.SessionID || !previous.liveDesktopRelay() ||
			previous.session != env.CandidateFor {
			a.peersMu.Unlock()
			cancel()
			return nil
		}
		slot.previous = previous
	}
	old := a.peers[slot.id]
	if old != nil {
		old.stopRTCDisconnectLocked()
	}
	a.peers[slot.id] = slot
	if !assist {
		a.cancelPendingLockLocked()
	}
	a.peersMu.Unlock()
	if assist {
		context.AfterFunc(ctx, func() { a.retirePeer(slot) })
	}
	if old != nil {
		old.cancel()
		if old.peer != nil {
			go a.shutdownPeer(old.peer)
		}
	}
	return slot
}

func (a *Agent) connectPeer(slot *peerSlot, env signalingEnvelope) {
	a.connectPeerWithApproval(slot, env, confirmAssistance)
}

func (a *Agent) connectPeerWithApproval(slot *peerSlot, env signalingEnvelope, askAssistance func(context.Context) bool) {
	assist := assistanceID(slot.session)
	if assist || a.cfg.ConfirmConnections {
		ask := consent.Prompt
		if assist {
			ask = askAssistance
		}
		// Keep the approved transport rather than opening an unattended upgrade.
		if slot.previous != nil || !a.consentGate.Allow(slot.ctx, ask) {
			if slot.ctx.Err() == nil {
				a.sendWS(signalingEnvelope{Type: "rtc.hangup", To: env.From, SessionID: slot.session})
			}
			a.retirePeer(slot)
			return
		}
		slot.assistanceApproved = assist
	}
	if slot.ctx.Err() == nil {
		switch env.Type {
		case "rtc.offer":
			a.handleOffer(slot, env)
		case "quic.offer":
			a.handleQUICOffer(slot, env)
		case "relay.request":
			a.handleRelayRequest(slot, env)
		}
	}
	a.peersMu.Lock()
	failed := slot.peer == nil
	a.peersMu.Unlock()
	if failed {
		a.retirePeer(slot)
	}
}

func (a *Agent) attachPeer(slot *peerSlot, ps *peerSession) bool {
	if a.permits(ps, "file.start") {
		ps.files = a.fileSession(ps)
	}
	if ps.headless && ps.toolMode == "terminal" {
		ps.terminal = terminal.New(ps.rootCtx, windowsServiceWorker(),
			func(payload []byte) { a.sendCtrlJSON(ps, payload) },
			func(event string) { a.auditTool(ps, event) },
		)
	}
	ps.pads = a.gamepads.Bind(ps.rootCtx, func() bool {
		portal := ps.portal.Load()
		return !ps.headless && !ps.standby.Load() && !ps.probing.Load() && !ps.assistance() && (portal == nil || portal.desktopGranted)
	}, func(raw []byte) bool { return ps.sendControl(ps.rootCtx, raw, false, false) })
	if capture.IsWayland() {
		ps.portal.Store(blockedPortalInput)
	}
	if previous := slot.previous; previous != nil {
		// The slot's attached peer is immutable. Revalidate its membership
		// after copying settings, without nesting peersMu and capLock.
		original := previous.peer
		// Start the candidate with the same capture profile so it can join the
		// existing native encoder pool on supported Windows configurations.
		original.capLock.Lock()
		ps.targetQuality = original.targetQuality
		ps.targetFPS = original.targetFPS
		ps.targetBitrateKbps = original.targetBitrateKbps
		active := original.applied
		if ps.targetCodec == "" {
			ps.targetCodec = original.targetCodec
			ps.autoAV1 = original.autoAV1
			ps.chroma444 = original.chroma444
			ps.hdr10 = original.hdr10
		}
		ps.remoteCursor = original.remoteCursor
		ps.cursorOverlay = original.cursorOverlay
		ps.activeDisplayID = original.activeDisplayID
		original.capLock.Unlock()

		// The pool key tracks the actual rate, or a pending resize target.
		// A queued ABR request is not yet confirmation from the encoder.
		// Keep the inherited hard cap separate: reducing it to the probe
		// rate would also reduce the shared group's reconfiguration limit.
		rate := 0
		if active.FPS > 0 {
			rate = active.PoolBitrate()
			if active.TargetKbps <= 0 && active.EncoderKbps > 0 {
				rate = active.EncoderKbps
			}
		}
		if ps.targetBitrateKbps <= 0 {
			ps.targetBitrateKbps = rate
		}
		if ps.abr != nil && ps.targetBitrateKbps > 0 {
			// Leave requestedKbps unset. The first direct preferences
			// own the actual direct ceiling and handover ramp.
			ps.abr.SetCeilingFrom(ps.targetBitrateKbps, rate)
		}
	}
	a.peersMu.Lock()
	ok := a.peers[slot.id] == slot && slot.ctx.Err() == nil && slot.peer == nil
	if assistanceID(slot.session) {
		ok = ok && slot.assistanceApproved && ps.recoveryID == slot.session && !ps.headless &&
			ps.relayWS != nil && ps.audioTrack == nil && !a.privacyActive.Load()
	}
	if previous := slot.previous; ok && previous != nil {
		ok = a.peers[previous.id] == previous && previous.liveDesktopRelay() && !ps.headless
		if ok {
			ps.handoverFrom = previous.peer
		}
	}
	if ok {
		slot.peer = ps
		if !ps.headless && !ps.assistance() {
			a.hadPeer = true
			a.cancelPendingLockLocked()
		}
	}
	a.peersMu.Unlock()
	if !ok {
		a.shutdownPeer(ps)
	}
	return ok
}

func (a *Agent) hangup(env signalingEnvelope) {
	a.peersMu.Lock()
	slot := a.peers[env.From]
	a.peersMu.Unlock()
	if slot != nil && slot.session == env.SessionID {
		a.retirePeer(slot)
	}
}

func (a *Agent) retirePeer(slot *peerSlot) {
	a.peersMu.Lock()
	if a.peers[slot.id] != slot {
		a.peersMu.Unlock()
		return
	}
	delete(a.peers, slot.id)
	slot.stopRTCDisconnectLocked()
	ps := slot.peer
	a.peersMu.Unlock()
	slot.cancel()
	if ps != nil {
		a.shutdownPeer(ps)
	}
	// A replacement can arrive while capture is draining. Check again before
	// changing machine-wide input, mute or lock state.
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	a.peersMu.Lock()
	desktopPeers := 0
	for _, s := range a.peers {
		if s.peer == nil || !s.peer.headless {
			desktopPeers++
		}
	}
	shouldCleanup := desktopPeers == 0 && a.hadPeer
	if shouldCleanup {
		a.hadPeer = false
	}
	a.peersMu.Unlock()
	if shouldCleanup {
		a.restoreOutputLocked()
		a.inputs.resetIdle()
		gamepad.ReleaseAll()
		if a.cfg.LockOnDisconnect {
			a.scheduleLockOnDisconnect()
		}
	}
}

func (slot *peerSlot) stopRTCDisconnectLocked() {
	if slot.stopRTCContext != nil {
		slot.stopRTCContext()
		slot.stopRTCContext = nil
	}
	if slot.rtcDisconnect != nil {
		slot.rtcDisconnect.Stop()
		slot.rtcDisconnect = nil
	}
}

func (a *Agent) updateRTCDisconnect(slot *peerSlot, pc *webrtc.PeerConnection, state webrtc.PeerConnectionState) {
	a.peersMu.Lock()
	defer a.peersMu.Unlock()
	if a.peers[slot.id] != slot || slot.ctx.Err() != nil || pc.ConnectionState() != state {
		return
	}
	slot.stopRTCDisconnectLocked()
	if state != webrtc.PeerConnectionStateDisconnected {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(6*time.Second, func() {
		a.peersMu.Lock()
		current := slot.rtcDisconnect == timer
		if current {
			slot.stopRTCDisconnectLocked()
		}
		a.peersMu.Unlock()
		if current && slot.ctx.Err() == nil && pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
			a.retirePeer(slot)
		}
	})
	slot.rtcDisconnect = timer
	slot.stopRTCContext = context.AfterFunc(slot.ctx, func() {
		a.peersMu.Lock()
		if slot.rtcDisconnect == timer {
			slot.stopRTCDisconnectLocked()
		}
		a.peersMu.Unlock()
	})
}

func (a *Agent) handleRemoteICE(env signalingEnvelope) {
	var c webrtc.ICECandidateInit
	if json.Unmarshal(env.Payload, &c) != nil {
		return
	}
	a.peersMu.Lock()
	slot := a.peers[env.From]
	if slot == nil || slot.session != env.SessionID || slot.kind != "rtc.offer" {
		a.peersMu.Unlock()
		return
	}
	pc := slot.ice
	if pc == nil && len(slot.candidates) < 64 {
		slot.candidates = append(slot.candidates, c)
	}
	a.peersMu.Unlock()
	if pc != nil {
		_ = pc.AddICECandidate(c)
	}
}
func (a *Agent) enableICE(slot *peerSlot, pc *webrtc.PeerConnection) {
	a.peersMu.Lock()
	if a.peers[slot.id] != slot {
		a.peersMu.Unlock()
		return
	}
	slot.ice = pc
	candidates := slot.candidates
	slot.candidates = nil
	a.peersMu.Unlock()
	for _, c := range candidates {
		_ = pc.AddICECandidate(c)
	}
}
