package hostagent

import (
	"context"
	"time"
)

// Cancel the capture process even when it is blocked waiting for PCM. Wait
// for shutdown before allowing a new reader on the same session.
func (ps *peerSession) runAudio(ctx context.Context) {
	for ctx.Err() == nil {
		if ps.audioMuted.Load() || ps.standby.Load() {
			select {
			case <-ctx.Done():
				return
			case <-ps.audioChange:
				continue
			}
		}
		child, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); StartAudioCapture(child, sessionAudioWriter{ps}) }()
		select {
		case <-ctx.Done():
		case <-ps.audioChange:
		case <-done:
			select {
			case <-ctx.Done():
			case <-ps.audioChange:
			case <-time.After(3 * time.Second):
			}
		}
		cancel()
		<-done
	}
}
