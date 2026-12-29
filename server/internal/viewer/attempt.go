package viewer

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"sync/atomic"

	"xdesk/server/internal/viewer/recovery"
)

// Callbacks capture the attempt that installed them. A timer or a dial from
// an old signaling socket must never take ownership of its replacement.
type attempt struct {
	watch         videoWatch
	recovery      recovery.Stats
	id, token     string
	decided       atomic.Bool
	decoderDrops  atomic.Int64  // Local queue loss, isolated from RTP corruption.
	lateAV1       atomic.Int64  // AV1 frames stalled in the local decode queue
	videoEpoch    atomic.Uint64 // Invalidates delayed decoder callbacks on relay reactivation.
	outputRange   atomic.Uint32 // Set only after a successful presentation on this route.
	sdrRequest    atomic.Bool   // A warm relay and its direct successor have independent encoders.
	codecRetry    atomic.Bool
	switchRoute   atomic.Bool // one immediate attempt on a different path
	userReconnect atomic.Bool
	rtcOnce       sync.Once
	offerMu       sync.Mutex
	offerSent     bool
	localICE      []signalingMsg
}

func newAttempt() *attempt {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return &attempt{id: randomSessionID(), token: hex.EncodeToString(b[:])}
}
func (s *Session) live(a *attempt) bool {
	return a != nil && !s.closing.Load() && s.attempt.Load() == a && (s.ctx == nil || s.ctx.Err() == nil)
}
func (s *Session) reconnectAttempt(a *attempt, msg string) {
	s.wsMu.Lock()
	if !s.live(a) {
		s.wsMu.Unlock()
		return
	}
	select {
	case s.reconnectCh <- struct{}{}:
	default:
	}
	if s.ws != nil {
		_ = s.ws.Close()
		s.ws = nil
	}
	s.wsMu.Unlock()
	if msg != "" && s.cb.OnStatus != nil {
		s.cb.OnStatus(msg)
	}
}

// Reconnect ends the current route and makes one immediate fresh attempt.
func (s *Session) Reconnect() {
	s.reconnectCurrentRoute(Localized("正在重新连接…", "Reconnecting…"))
}

func (s *Session) reconnectCurrentRoute(msg string) {
	m := s.handover
	if m != nil {
		m.mu.Lock()
	}
	a := s.attempt.Load()
	requested := s.live(a) && a.userReconnect.CompareAndSwap(false, true)
	if requested {
		a.switchRoute.Store(true)
		if m != nil && m.trial != nil {
			m.trial.cancel()
		}
		s.reconnectAttempt(a, "")
	}
	if m != nil {
		m.mu.Unlock()
	}
	if requested && msg != "" {
		if cb := s.routed().cb.OnStatus; cb != nil {
			cb(msg)
		}
	}
}

// Candidate callbacks can run before SetLocalDescription returns.
func (a *attempt) sendRTC(msg signalingMsg, send func(signalingMsg)) {
	a.offerMu.Lock()
	defer a.offerMu.Unlock()
	if msg.Type == "rtc.ice" && !a.offerSent {
		if len(a.localICE) < 64 {
			a.localICE = append(a.localICE, msg)
		}
		return
	}
	send(msg)
	if msg.Type == "rtc.offer" {
		a.offerSent = true
		for _, ice := range a.localICE {
			send(ice)
		}
		a.localICE = nil
	}
}
