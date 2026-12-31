package hostagent

import (
	"sync"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"
)

func TestVideoPreferencesRecheckDisplayAfterRefreshQuery(t *testing.T) {
	queried, proceed := make(chan struct{}), make(chan struct{})
	var first sync.Once
	old := xDisplay
	xDisplay = func() DisplayInfo {
		hz := 120
		first.Do(func() {
			close(queried)
			<-proceed
			hz = 60
		})
		return DisplayInfo{ID: 1, Name: "DP-1", Width: 1920, Height: 1080, RefreshRate: hz, IsMain: true}
	}
	t.Cleanup(func() { xDisplay = old })
	ps := &peerSession{rootCtx: t.Context(), capDone: make(chan struct{}), targetFPS: 60, applied: capture.State{FPS: 60}}
	done := make(chan struct{})
	var restart bool
	go func() {
		defer close(done)
		restart = new(Agent).applyVideoPreferences(ps, videoPreferences{FPSCap: 120})
	}()
	unblock := sync.OnceFunc(func() { close(proceed) })
	defer func() { unblock(); <-done }()
	select {
	case <-queried:
	case <-time.After(time.Second):
		t.Fatal("display refresh query was not called")
	}
	if !ps.capLock.TryLock() {
		t.Fatal("display refresh query holds the capture lock")
	}
	ps.activeDisplayID = 1
	ps.capDone = make(chan struct{})
	ps.capLock.Unlock()
	unblock()
	<-done
	if !restart {
		t.Fatal("refresh rate of the retired capture suppressed restart")
	}
}
