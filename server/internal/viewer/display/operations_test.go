package display

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOperationCompletionAndRouteCloseRace(t *testing.T) {
	var o Operations
	if o.Begin("display.select", nil) != nil {
		t.Fatal("selection treated as a managed operation")
	}
	var refresh atomic.Int32
	request := o.Begin("display.extend", func() { refresh.Add(1); _ = o.Pending() })
	pkt := request.Packet(0, Mode{Width: 1920, Height: 1080, RefreshRate: 120})
	if pkt["id"] != "1" || pkt["add_display"] != true || pkt["refresh_rate"] != 120 || o.Begin("display.remove", nil) != nil {
		t.Fatal(pkt)
	}
	request.Arm(time.Hour, nil)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { o.Acknowledge("1") })
		wg.Go(o.Cancel)
		wg.Go(func() { request.Finish() })
	}
	wg.Wait()
	request.Arm(time.Hour, nil)
	if o.Pending() != "" || request.timer != nil || refresh.Load() != 1 {
		t.Fatal("request did not finish exactly once")
	}
	next := o.Begin("display.mode", nil)
	if o.Acknowledge("1") || request.Finish() || o.Pending() != "display.mode" {
		t.Fatal("old request consumed the new operation")
	}
	next.Finish()
}

func TestOperationTimeoutReleasesSlot(t *testing.T) {
	var o Operations
	done := make(chan struct{})
	request := o.Begin("display.remove", nil)
	request.Arm(0, func() { close(done) })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("request did not expire")
	}
	if o.Pending() != "" || request.Finish() || request.timer != nil {
		t.Fatal("expired request remained pending")
	}
}
