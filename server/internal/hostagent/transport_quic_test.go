package hostagent

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestQUICOfferReturnsWithoutWaitingWhenSignalingIsUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := Agent{ice: iceCache{fetched: time.Now()}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.handleQUICOffer(&peerSlot{ctx: ctx}, signalingEnvelope{
			Type: "quic.offer", From: "viewer", SessionID: "test",
			Payload: json.RawMessage(`{"auth_token":"fixture"}`),
		})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("QUIC offer waited for a handshake after signaling failed")
	}
}
