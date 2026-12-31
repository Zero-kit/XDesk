package hostagent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestDisplayPowerHandover(t *testing.T) {
	var a Agent
	var starts, stops int
	a.displayPower.request = func() func() {
		starts++
		return func() { stops++ }
	}
	check := func(wantStarts, wantStops int) {
		t.Helper()
		if starts != wantStarts || stops != wantStops {
			t.Fatalf("requests/releases = %d/%d, want %d/%d", starts, stops, wantStarts, wantStops)
		}
	}
	ctx := context.Background()
	var relay, direct peerSession
	direct.probing.Store(true)
	endDirect := a.trackDisplayPower(ctx, &direct, true)
	check(0, 0)
	endRelay := a.trackDisplayPower(ctx, &relay, true)
	check(1, 0)
	direct.probing.Store(false)
	a.refreshDisplayPower()
	relay.standby.Store(true)
	a.refreshDisplayPower()
	endRelay()
	check(1, 0)

	// The retired generation must not release the replacement's request.
	replacement := a.trackDisplayPower(ctx, &direct, true)
	endDirect()
	check(1, 0)
	a.setPrivacyActive(true)
	check(1, 1)
	relay.standby.Store(false)
	endRelay = a.trackDisplayPower(ctx, &relay, true)
	check(1, 1)
	a.setPrivacyActive(false)
	check(2, 1)
	replacement()
	check(2, 1)
	endRelay()
	check(2, 2)
}

func TestDisplayPowerExclusions(t *testing.T) {
	var a Agent
	a.displayPower.request = func() func() {
		t.Fatal("unexpected physical display wake")
		return nil
	}
	ctx := context.Background()
	a.trackDisplayPower(ctx, &peerSession{headless: true}, true)()
	a.trackDisplayPower(ctx, &peerSession{recoveryID: "assist_test"}, true)()
	a.trackDisplayPower(ctx, &peerSession{}, false)()
	var standby peerSession
	standby.standby.Store(true)
	a.trackDisplayPower(ctx, &standby, true)()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	a.trackDisplayPower(cancelled, &peerSession{}, true)()
	if NewAgent(Config{PrivacyScreen: true}).displayPower.request != nil {
		t.Fatal("privacy by default must disable display requests")
	}
	t.Setenv("XDESK_KEEP_DISPLAY_ON", "0")
	if NewAgent(Config{}).displayPower.request != nil {
		t.Fatal("display request opt-out was ignored")
	}
}

func TestDisplayPowerCancelledBeforeEncoderDrains(t *testing.T) {
	var a Agent
	var releases atomic.Int32
	released := make(chan struct{})
	a.displayPower.request = func() func() {
		return func() {
			if releases.Add(1) == 1 {
				close(released)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	end := a.trackDisplayPower(ctx, &peerSession{}, true)
	cancel()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("display request survived cancellation")
	}
	end()
	a.refreshDisplayPower()
	if releases.Load() != 1 {
		t.Fatal("display request released twice")
	}
}
