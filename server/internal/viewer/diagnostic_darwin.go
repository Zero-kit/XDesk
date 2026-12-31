//go:build darwin && xdesk_quic_diagnostic

package viewer

import (
	"context"
	"log"
	"time"
)

// RunQUICRecoveryDiagnostic samples actual native presentations, drops only
// the promoted QUIC connection, then sends distinct input on the new relay.
// Run it only with the Windows input probe in the foreground.
func (s *Session) RunQUICRecoveryDiagnostic(ctx context.Context) {
	if s.handover == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var original *attempt
	var droppedAt time.Time
	for {
		select {
		case <-ctx.Done():
			log.Printf("[quic-diagnostic] timeout after_drop=%t", original != nil)
			return
		case <-ticker.C:
		}
		active := s.routed()
		a := active.attempt.Load()
		if a == nil || !active.live(a) || !active.connected.Load() || active.ViewOnly() || active.hidden.Load() {
			continue
		}
		a.watch.mu.Lock()
		presentedAt := a.watch.last
		presented := a.watch.presented
		a.watch.mu.Unlock()
		if !presented || time.Since(presentedAt) > 3*time.Second {
			continue
		}
		if original != nil {
			if active == s && a != original && active.getMode() == "ws-relay" && presentedAt.After(droppedAt) {
				log.Printf("[quic-diagnostic] replacement WS frame presented after %s session=%s", presentedAt.Sub(droppedAt).Round(time.Millisecond), a.id)
				s.sendRecoveryDiagnosticInput('2')
				return
			}
			continue
		}
		s.handover.mu.Lock()
		retired := s.handover.retired && s.handover.active.Load() == active
		s.handover.mu.Unlock()
		if active == s || !retired || active.getMode() != "quic" {
			continue
		}
		active.quicMu.Lock()
		client := active.quicClient
		active.quicMu.Unlock()
		if client == nil {
			continue
		}
		log.Printf("[quic-diagnostic] QUIC frame presented session=%s", a.id)
		s.sendRecoveryDiagnosticInput('1')
		select {
		case <-ctx.Done():
			return
		case <-time.After(900 * time.Millisecond):
		}
		if s.routed() != active || !active.live(a) {
			log.Printf("[quic-diagnostic] QUIC changed before controlled drop")
			return
		}
		original = s.attempt.Load()
		droppedAt = time.Now()
		log.Printf("[quic-diagnostic] closing current QUIC wire session=%s", a.id)
		if err := client.DropForDiagnostic(); err != nil {
			log.Printf("[quic-diagnostic] close failed: %v", err)
			return
		}
	}
}

func (s *Session) sendRecoveryDiagnosticInput(digit uint16) {
	s.SendMouseButton(0, true, 0.5, 0.5)
	s.SendMouseButton(0, false, 0.5, 0.5)
	s.SendKey(digit, true)
	s.SendKey(digit, false)
	log.Printf("[quic-diagnostic] sent click and key %c", digit)
}
