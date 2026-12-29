package hostagent

import (
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"
)

func TestCapturePublicationLeavesStateAvailableWhileControlIsBlocked(t *testing.T) {
	ps := &peerSession{rootCtx: t.Context(), applied: capture.State{Pipeline: "Wayland"}}
	ps.portal.Store(&portalInput{})
	a := new(Agent)
	published := make(chan struct{})
	ps.ctrlLock.Lock()
	defer func() {
		ps.ctrlLock.Unlock()
		<-published
	}()
	go func() {
		defer close(published)
		a.publishCaptureState(ps, nil)
	}()

	// The pending receipt indicates that the publisher has entered the
	// capture critical section and is about to access the control channel.
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !ps.cursorAckPending.Load() {
		select {
		case <-deadline.C:
			t.Fatal("publisher did not reach the control send")
		case <-tick.C:
		}
	}
	for !ps.capLock.TryLock() {
		select {
		case <-deadline.C:
			t.Fatal("capture state remained locked during the control send")
		case <-tick.C:
		}
	}
	ps.capLock.Unlock()
	select {
	case <-published:
		t.Fatal("control send returned before the channel lock was released")
	default:
	}
}

func TestCapturePublicationSkipsRetiredGeneration(t *testing.T) {
	a := new(Agent)
	retired := make(chan struct{})
	ps := &peerSession{
		rootCtx: t.Context(), capDone: make(chan struct{}),
		relayCtrlCh: make(chan []byte, 2), applied: capture.State{Pipeline: "new"},
	}
	a.publishCaptureState(ps, retired)
	if len(ps.relayCtrlCh) != 0 {
		t.Fatal("retired capture published state")
	}
	a.publishCaptureState(ps, ps.capDone)
	if len(ps.relayCtrlCh) != 1 {
		t.Fatal("active capture did not publish")
	}
}
