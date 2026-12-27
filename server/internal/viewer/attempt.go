package viewer

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"sync/atomic"
)

// Callbacks capture the attempt that installed them. A timer or a dial from
// an old signaling socket must never take ownership of its replacement.
type attempt struct {
	watch       videoWatch
	recovery    recoveryStats
	id, token   string
	decided     atomic.Bool
	codecRetry  atomic.Bool
	switchRoute atomic.Bool // one immediate attempt on a different path
	rtcOnce     sync.Once
	offerMu     sync.Mutex
	offerSent   bool
	localICE    []signalingMsg
}

func newAttempt() *attempt {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return &attempt{id: randomSessionID(), token: hex.EncodeToString(b[:])}
}
func (s *Session) live(a *attempt) bool {
	return a != nil && s.attempt.Load() == a && (s.ctx == nil || s.ctx.Err() == nil)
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
