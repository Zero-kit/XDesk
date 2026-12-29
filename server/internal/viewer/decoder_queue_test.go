package viewer

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"xdesk/server/internal/viewer/decoder"
)

func TestDecoderQueuePreservesReferencesAndReportsDrops(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	route := NewSession(Config{ABREnabled: true}, Callbacks{})
	root.handover.active.Store(route)
	conn := stallRelay(t, route)
	q := decoder.New[*attempt](3)
	idr := []byte{0, 0, 1, 0x65, 1}
	delta := []byte{0, 0, 1, 0x61, 2}
	root.enqueueVideo(&q, idr, "H.264", false)
	root.enqueueVideo(&q, delta, "H.264", false)
	root.enqueueVideo(&q, delta, "H.264", false)
	root.enqueueVideo(&q, delta, "H.264", false) // overflow
	awaitRelaySignal(t, conn.started)
	if first := <-q.Frames(); !bytes.Equal(first.Data, idr) {
		t.Fatal("queue evicted the only random access frame")
	}
	root.enqueueVideo(&q, delta, "H.264", false) // depends on the dropped frame
	if len(q.Frames()) != 2 || route.droppedFrames.Load() != 2 {
		t.Fatal("queued a delta after losing a reference")
	}
	route.droppedFrames.Add(1) // transport loss is additive
	idr[4] = 3
	root.enqueueVideo(&q, idr, "H.264", false) // supersedes two old deltas
	idr[4] = 0
	root.enqueueVideo(&q, delta, "H.264", false)
	if len(q.Frames()) != 2 || (<-q.Frames()).Data[4] != 3 || !bytes.Equal((<-q.Frames()).Data, delta) {
		t.Fatal("recovery frame or its first delta was lost")
	}
	drops := root.MetricsData(0, 0).Dropped
	if root.droppedFrames.Load() != 0 || drops != 5 {
		t.Fatalf("wrong active-route drop count: %d", drops)
	}
	route.evaluateABR(-1, drops, time.Now())
	close(conn.resume)
	route.relayWS.Stop()
	awaitRelaySignal(t, route.relayWS.Done())
	var telemetry struct {
		Type  string
		Drops int64 `json:"dropped_delta"`
	}
	if len(conn.packets) != 2 || string(conn.packets[0][1:]) != `{"type":"keyframe.req"}` ||
		json.Unmarshal(conn.packets[1][1:], &telemetry) != nil || telemetry.Type != "abr.telemetry" || telemetry.Drops != drops {
		t.Fatalf("unexpected recovery messages: %q", conn.packets)
	}
}

func TestDecoderQueueHandoverDoesNotChargeNewRoute(t *testing.T) {
	s := NewSession(Config{ParallelDirect: true}, Callbacks{})
	q := decoder.New[*attempt](1)
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x61, 2}, "H.264", false)
	active := NewSession(Config{}, Callbacks{})
	s.handover.active.Store(active)
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x26, 1}, "H.265", false)
	if f := <-q.Frames(); f.Owner != active.attempt.Load() || f.Codec != "H.265" || active.droppedFrames.Load() != 0 {
		t.Fatal("stale frames leaked into the new route")
	}
}

func TestDecoderQueueHDR10RangeSwitch(t *testing.T) {
	s := NewSession(Config{HDR10: true}, Callbacks{})
	q := decoder.New[*attempt](3)
	idr := []byte{0, 0, 1, 0x26, 1}
	delta := []byte{0, 0, 1, 0x02, 1}
	s.enqueueVideo(&q, idr, "H.265", false)
	s.enqueueVideo(&q, delta, "H.265", true)
	if !q.WaitingForKey() || len(q.Frames()) != 1 {
		t.Fatal("HDR delta depends on a missing HDR reference")
	}
	s.enqueueVideo(&q, idr, "H.265", true)
	s.enqueueVideo(&q, delta, "H.265", true)
	if len(q.Frames()) != 2 {
		t.Fatal("old SDR picture retained after switching to HDR")
	}
	if first := <-q.Frames(); !first.HDR10 || first.Owner != s.attempt.Load() || !bytes.Equal(first.Data, idr) {
		t.Fatal("first Main10 picture lost its range or decoder owner")
	}
	s.enqueueVideo(&q, idr, "H.265", false)
	if len(q.Frames()) != 1 || (<-q.Frames()).HDR10 {
		t.Fatal("returning to SDR did not flush queued HDR frames")
	}
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x65, 1}, "H.264", true)
	if (<-q.Frames()).HDR10 {
		t.Fatal("HDR flag applied to AVC")
	}
}

func TestDecoderQueueCodecChangeSkipsStaleBacklog(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	q := decoder.New[*attempt](4)
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x65, 1}, "H.264", false)
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x61, 1}, "H.264", false)
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x26, 1}, "H.265", false)
	if len(q.Frames()) != 1 || (<-q.Frames()).Codec != "H.265" || s.droppedFrames.Load() != 0 {
		t.Fatal("same-route codec switch replayed stale frames or signaled congestion")
	}
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x61, 1}, "H.264", false)
	if !q.WaitingForKey() || len(q.Frames()) != 0 {
		t.Fatal("accepted delta without a reference after codec switch")
	}
	s.enqueueVideo(&q, []byte{0, 0, 1, 0x65, 1}, "H.264", false)
	if q.WaitingForKey() || len(q.Frames()) != 1 || (<-q.Frames()).Codec != "H.264" {
		t.Fatal("failed to recover after return to AVC")
	}
}

func TestDecoderQueueHandoverLeavesRoomForDirectBurst(t *testing.T) {
	s := NewSession(Config{ParallelDirect: true}, Callbacks{})
	q := decoder.New[*attempt](3)
	idr := []byte{0, 0, 1, 0x65, 1}
	delta := []byte{0, 0, 1, 0x61, 2}
	s.enqueueVideo(&q, idr, "H.264", false)
	s.enqueueVideo(&q, delta, "H.264", false)
	direct := NewSession(Config{}, Callbacks{})
	s.handover.active.Store(direct)
	for _, data := range [][]byte{idr, delta, delta} {
		s.enqueueVideo(&q, data, "H.264", false)
	}
	if q.WaitingForKey() || len(q.Frames()) != 3 || direct.droppedFrames.Load() != 0 {
		t.Fatalf("direct burst lost after promotion: waitKey=%t queued=%d dropped=%d",
			q.WaitingForKey(), len(q.Frames()), direct.droppedFrames.Load())
	}
	for _, data := range [][]byte{idr, delta, delta} {
		if f := <-q.Frames(); f.Owner != direct.attempt.Load() || !bytes.Equal(f.Data, data) {
			t.Fatal("old relay output in promoted decoder queue")
		}
	}
}

func TestDecoderRefreshDoesNotBlockOnQUIC(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.transportMode = "quic"
	// Stall the transport before it can look up the connection. The render
	// loop and the receive callback must both be able to finish immediately.
	s.quicMu.Lock()
	returned := make(chan struct{})
	go func() {
		for range 1000 {
			s.requestDecoderKeyframe()
		}
		close(returned)
	}()
	select {
	case <-returned:
		busy := s.decoderRefresh.busy.Load()
		s.quicMu.Unlock()
		if !busy {
			t.Fatal("expected a single pending refresh")
		}
	case <-time.After(time.Second):
		s.quicMu.Unlock()
		t.Fatal("render thread waited for QUIC")
	}
	deadline := time.Now().Add(time.Second)
	for s.decoderRefresh.busy.Load() {
		if time.Now().After(deadline) {
			t.Fatal("refresh did not complete after transport resumed")
		}
		time.Sleep(time.Millisecond)
	}
}
