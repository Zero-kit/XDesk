package viewer

import "time"

func (s *Session) closeRelay() {
	s.relayMu.Lock()
	w := s.relayWS
	s.relayWS = nil
	s.relayMu.Unlock()
	if w != nil {
		_ = w.Close()
	}
}

// Give already accepted releases a short opportunity to reach a healthy
// relay before hanging up. A broken connection must not delay cancellation.
func (s *Session) drainRelay() {
	s.relayMu.Lock()
	w := s.relayWS
	s.relayMu.Unlock()
	if w != nil {
		w.Stop()
		select {
		case <-w.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}
