package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"time"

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
	id, session, kind string
	source            string
	previousID        string
	previousSession   string
	ctx               context.Context
	cancel            context.CancelFunc
	// All fields below are protected by Agent.peersMu.
	peer       *peerSession
	ice        *webrtc.PeerConnection
	candidates []webrtc.ICECandidateInit
}

func (a *Agent) reservePeer(parent context.Context, env signalingEnvelope) *peerSlot {
	ctx, cancel := context.WithCancel(parent)
	slot := &peerSlot{id: env.From, session: env.SessionID, kind: env.Type, source: env.SourceDevice, ctx: ctx, cancel: cancel}
	if env.Candidate {
		slot.previousID, slot.previousSession = env.CandidatePeer, env.CandidateFor
	}
	a.peersMu.Lock()
	old := a.peers[slot.id]
	a.peers[slot.id] = slot
	a.cancelPendingLockLocked()
	a.peersMu.Unlock()
	if old != nil {
		old.cancel()
		if old.peer != nil {
			go a.shutdownPeer(old.peer)
		}
	}
	return slot
}

func (a *Agent) connectPeer(slot *peerSlot, env signalingEnvelope) {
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
	ps.pads = &a.gamepads
	if isLinuxWayland() {
		ps.portal.Store(blockedPortalInput)
	}
	a.peersMu.Lock()
	var original *peerSession
	if previous := a.peers[slot.previousID]; previous != nil && previous.session == slot.previousSession {
		original = previous.peer
	}
	a.peersMu.Unlock()
	if original != nil {
		ps.handoverFrom = original
		// Start the candidate with the same capture profile so it can join the
		// existing native encoder pool on supported Windows configurations.
		original.capLock.Lock()
		ps.targetQuality = original.targetQuality
		ps.targetFPS = original.targetFPS
		ps.targetBitrateKbps = original.targetBitrateKbps
		if ps.targetCodec == "" {
			ps.targetCodec = original.targetCodec
			ps.chroma444 = original.chroma444
			ps.hdr10 = original.hdr10
		}
		ps.remoteCursor = original.remoteCursor
		ps.cursorOverlay = original.cursorOverlay
		ps.activeDisplayID = original.activeDisplayID
		original.capLock.Unlock()
	}
	a.peersMu.Lock()
	ok := a.peers[slot.id] == slot && slot.ctx.Err() == nil && slot.peer == nil
	if ok {
		slot.peer = ps
		if !ps.headless {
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
		ReleaseGamepads()
		if a.cfg.LockOnDisconnect {
			a.scheduleLockOnDisconnect()
		}
	}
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
