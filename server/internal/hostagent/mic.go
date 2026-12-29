package hostagent

import (
	"context"
	"encoding/json"
	"time"
	"xdesk/server/internal/hostagent/microphone"
)

var hostMic = microphone.New()

func (ps *peerSession) ActiveMicContext() context.Context {
	if ps.headless || ps.probing.Load() || ps.standby.Load() {
		return nil
	}
	return ps.rootCtx
}

func (ps *peerSession) startMic(id uint32) {
	hostMic.Start(ps, id, func(ok bool, reason string) bool {
		packet, _ := json.Marshal(struct {
			Type  string `json:"type"`
			Mic   uint32 `json:"mic"`
			OK    bool   `json:"ok"`
			Error string `json:"error,omitempty"`
		}{"mic.ack", id, ok, reason})
		// Busy is synchronous on the control reader. All other replies
		// originate on the audio worker and may wait briefly for delivery.
		if reason == "busy" {
			return ps.sendControl(ps.rootCtx, packet, false, false)
		}
		ctx, cancel := context.WithTimeout(ps.rootCtx, 500*time.Millisecond)
		defer cancel()
		return ps.sendControl(ctx, packet, false, true)
	})
}
