package viewer

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestDecoderQueuePreservesReferencesAndReportsDrops(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	route := NewSession(Config{ABREnabled: true}, Callbacks{})
	root.handover.active.Store(route)
	conn := stallRelay(t, route)
	q := decoderQueue{frames: make(chan encodedFrame, 3)}
	idr := []byte{0, 0, 1, 0x65, 1}
	delta := []byte{0, 0, 1, 0x61, 2}
	q.push(root, idr, "H.264", false)
	q.push(root, delta, "H.264", false)
	q.push(root, delta, "H.264", false)
	q.push(root, delta, "H.264", false) // overflow
	awaitRelaySignal(t, conn.started)
	if first := <-q.frames; !bytes.Equal(first.data, idr) {
		t.Fatal("queue evicted the only random access frame")
	}
	q.push(root, delta, "H.264", false) // depends on the dropped frame
	if len(q.frames) != 2 || route.droppedFrames.Load() != 2 {
		t.Fatal("queued a delta after losing a reference")
	}
	route.droppedFrames.Add(1) // transport loss is additive
	idr[4] = 3
	q.push(root, idr, "H.264", false) // supersedes two old deltas
	idr[4] = 0
	q.push(root, delta, "H.264", false)
	if len(q.frames) != 2 || (<-q.frames).data[4] != 3 || !bytes.Equal((<-q.frames).data, delta) {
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
	q := decoderQueue{frames: make(chan encodedFrame, 1)}
	q.push(s, []byte{0, 0, 1, 0x61, 2}, "H.264", false)
	active := NewSession(Config{}, Callbacks{})
	s.handover.active.Store(active)
	q.push(s, []byte{0, 0, 1, 0x26, 1}, "H.265", false)
	if f := <-q.frames; f.owner != active.attempt.Load() || f.codec != "H.265" || active.droppedFrames.Load() != 0 {
		t.Fatal("stale frames leaked into the new route")
	}
}

func TestDecoderQueueHDR10RangeSwitch(t *testing.T) {
	s := NewSession(Config{HDR10: true}, Callbacks{})
	q := decoderQueue{frames: make(chan encodedFrame, 3)}
	idr := []byte{0, 0, 1, 0x26, 1}
	delta := []byte{0, 0, 1, 0x02, 1}
	q.push(s, idr, "H.265", false)
	q.push(s, delta, "H.265", true)
	if !q.waitKey || len(q.frames) != 1 {
		t.Fatal("HDR delta depends on a missing HDR reference")
	}
	q.push(s, idr, "H.265", true)
	q.push(s, delta, "H.265", true)
	if len(q.frames) != 2 {
		t.Fatal("old SDR picture retained after switching to HDR")
	}
	if first := <-q.frames; !first.hdr10 || first.owner != s.attempt.Load() || !bytes.Equal(first.data, idr) {
		t.Fatal("first Main10 picture lost its range or decoder owner")
	}
	q.push(s, idr, "H.265", false)
	if len(q.frames) != 1 || (<-q.frames).hdr10 {
		t.Fatal("returning to SDR did not flush queued HDR frames")
	}
	q.push(s, []byte{0, 0, 1, 0x65, 1}, "H.264", true)
	if (<-q.frames).hdr10 {
		t.Fatal("HDR flag applied to AVC")
	}
}

func TestDecoderQueueCodecChangeSkipsStaleBacklog(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	q := decoderQueue{frames: make(chan encodedFrame, 4)}
	q.push(s, []byte{0, 0, 1, 0x65, 1}, "H.264", false)
	q.push(s, []byte{0, 0, 1, 0x61, 1}, "H.264", false)
	q.push(s, []byte{0, 0, 1, 0x26, 1}, "H.265", false)
	if len(q.frames) != 1 || (<-q.frames).codec != "H.265" || s.droppedFrames.Load() != 0 {
		t.Fatal("same-route codec switch replayed stale frames or signaled congestion")
	}
	q.push(s, []byte{0, 0, 1, 0x61, 1}, "H.264", false)
	if !q.waitKey || len(q.frames) != 0 {
		t.Fatal("accepted delta without a reference after codec switch")
	}
	q.push(s, []byte{0, 0, 1, 0x65, 1}, "H.264", false)
	if q.waitKey || len(q.frames) != 1 || (<-q.frames).codec != "H.264" {
		t.Fatal("failed to recover after return to AVC")
	}
}

func TestDecoderQueueHandoverLeavesRoomForDirectBurst(t *testing.T) {
	s := NewSession(Config{ParallelDirect: true}, Callbacks{})
	q := decoderQueue{frames: make(chan encodedFrame, 3)}
	idr := []byte{0, 0, 1, 0x65, 1}
	delta := []byte{0, 0, 1, 0x61, 2}
	q.push(s, idr, "H.264", false)
	q.push(s, delta, "H.264", false)
	direct := NewSession(Config{}, Callbacks{})
	s.handover.active.Store(direct)
	for _, data := range [][]byte{idr, delta, delta} {
		q.push(s, data, "H.264", false)
	}
	if q.waitKey || len(q.frames) != 3 || direct.droppedFrames.Load() != 0 {
		t.Fatalf("direct burst lost after promotion: waitKey=%t queued=%d dropped=%d",
			q.waitKey, len(q.frames), direct.droppedFrames.Load())
	}
	for _, data := range [][]byte{idr, delta, delta} {
		if f := <-q.frames; f.owner != direct.attempt.Load() || !bytes.Equal(f.data, data) {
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
