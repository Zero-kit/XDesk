package viewer

import (
	"bytes"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/transport/v3/packetio"
)

// Use the same blocking read, timeout error and deadline implementation as
// Pion's SRTP read stream. No network or background packet generator needed.
type quietVideoTrack struct {
	*packetio.Buffer
	repair    *rtp.Packet
	timedOut  bool
	deadlines []time.Time
}

func (r *quietVideoTrack) HasRTX() bool { return r.repair != nil }

func (r *quietVideoTrack) SetReadDeadline(d time.Time) error {
	r.deadlines = append(r.deadlines, d)
	return r.Buffer.SetReadDeadline(d)
}

func (r *quietVideoTrack) ReadRTP() (*rtp.Packet, interceptor.Attributes, error) {
	if r.repair != nil && r.timedOut {
		p := r.repair
		r.repair = nil
		return p, nil, nil
	}
	var b [1500]byte
	n, err := r.Read(b[:])
	if err != nil {
		r.timedOut = true
		return nil, nil, err
	}
	p := new(rtp.Packet)
	return p, nil, p.Unmarshal(b[:n])
}

func (r *quietVideoTrack) send(t *testing.T, pkts ...*rtp.Packet) {
	t.Helper()
	for _, pkt := range pkts {
		b, err := pkt.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = r.Write(b); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRTPDeadlineSilentGapAndDeferredPLI(t *testing.T) {
	track := &quietVideoTrack{Buffer: packetio.NewBuffer()}
	defer time.AfterFunc(2*time.Second, func() { _ = track.Close() }).Stop()
	track.send(t,
		makeSingleNAL(10, 1, true, 0x61, 1),
		makeFUA(11, 2, false, 0x7c, 0x81, 1),
		makeFUA(13, 2, true, 0x7c, 0x41, 3),
		makeSingleNAL(14, 3, true, 0x61, 4),
	)
	var frames []byte
	s := NewSession(Config{}, Callbacks{OnVideoFrame: func(data []byte, _ string) {
		frames = append(frames, data[len(data)-1])
	}})
	s.droppedFrames.Store(7) // decoder drops must survive a network drop
	s.gapBudget.observe(time.Now(), time.Millisecond)
	var requests []time.Time
	s.readVideoPackets(track, func() bool { return true }, s.attempt.Load(), 1, "H.264", func() {
		requests = append(requests, time.Now())
		switch len(requests) {
		case 2: // First loss expires with no further packet. Then lose the final fragment.
			track.send(t, makeFUA(15, 4, false, 0x7c, 0x81, 5))
		case 3:
			_ = track.Close()
		}
	})
	if len(requests) != 3 || requests[1].Sub(requests[0]) < 29*time.Millisecond ||
		requests[2].Sub(requests[1]) < 349*time.Millisecond {
		t.Fatalf("expected initial, gap and coalesced PLI, got %v", requests)
	}
	if !bytes.Equal(frames, []byte{1, 4}) || s.droppedFrames.Load() != 9 {
		t.Fatalf("frames %x, drops %d", frames, s.droppedFrames.Load())
	}
	if last := track.deadlines[len(track.deadlines)-1]; !last.IsZero() {
		t.Fatalf("idle read still armed at %v", last)
	}
}

func TestRTPDeadlineRepairArrivedDuringBlockedRead(t *testing.T) {
	track := &quietVideoTrack{Buffer: packetio.NewBuffer(), repair: makeFUA(1, 1, false, 0x7c, 0x01, 2)}
	defer time.AfterFunc(2*time.Second, func() { _ = track.Close() }).Stop()
	track.send(t, makeFUA(0, 1, false, 0x7c, 0x81, 1), makeFUA(2, 1, true, 0x7c, 0x41, 3))
	var frame []byte
	s := NewSession(Config{}, Callbacks{OnVideoFrame: func(data []byte, _ string) {
		frame = data
		_ = track.Close()
	}})
	pli := 0
	s.readVideoPackets(track, func() bool { return true }, s.attempt.Load(), 1, "H.264", func() { pli++ })
	if !bytes.Equal(frame, []byte{0, 0, 0, 1, 0x61, 1, 2, 3}) || pli != 1 || s.droppedFrames.Load() != 0 {
		t.Fatalf("frame %x, PLI %d, drops %d", frame, pli, s.droppedFrames.Load())
	}
}

func TestRTPDeadlineFollowsGapAndProgress(t *testing.T) {
	now := time.Unix(1000, 0)
	wait := 90 * time.Millisecond
	a := newRTPFrameAssembler(false, wait)
	a.Push(makeFUA(65534, 1, false, 0x7c, 0x81, 1), now)
	a.Push(makeFUA(65535, 1, false, 0x7c, 0x01, 2), now.Add(wait/2))
	if _, pli := a.drainReady(now.Add(wait)); pli {
		t.Fatal("dropped a frame that was still arriving")
	}
	gap := now.Add(wait)
	tail := makeFUA(1, 1, true, 0x7c, 0x41, 4)
	a.Push(tail, gap)
	a.Push(tail, gap.Add(wait/2))
	if got := a.deadline(); got != gap.Add(wait) {
		t.Fatalf("duplicate shifted deadline to %v", got)
	}
	if _, pli := a.drainReady(gap.Add(wait)); !pli || !a.deadline().IsZero() {
		t.Fatal("missing middle fragment never expired")
	}
}

func TestRTPDeadlineCountsRepairAsTailProgress(t *testing.T) {
	start := time.Unix(1000, 0)
	wait := 30 * time.Millisecond
	a := newRTPFrameAssembler(false, wait)
	a.Push(makeFUA(1, 1, false, 0x7c, 0x81, 1), start)
	tail := makeFUA(3, 1, false, 0x7c, 0x01, 3)
	a.Push(tail, start.Add(time.Millisecond))
	repair := start.Add(28 * time.Millisecond)
	a.Push(makeFUA(2, 1, false, 0x7c, 0x01, 2), repair)
	a.Push(tail, start.Add(29*time.Millisecond)) // duplicate is not progress
	if got := a.deadline(); got != repair.Add(wait) {
		t.Fatalf("tail deadline measured from %v instead of the repair", got.Add(-wait).Sub(start))
	}
	if _, pli := a.drainReady(start.Add(31 * time.Millisecond)); pli {
		t.Fatal("abandoned a newly repaired frame at its old gap deadline")
	}
	frames, pli := a.Push(makeFUA(4, 1, true, 0x7c, 0x41, 4), start.Add(33*time.Millisecond))
	if pli || len(frames) != 1 || !bytes.Equal(frames[0], []byte{0, 0, 0, 1, 0x61, 1, 2, 3, 4}) {
		t.Fatalf("frames=%x pli=%t", frames, pli)
	}
}

func TestRTPDeadlineReusesTimerAcrossLongFrame(t *testing.T) {
	track := &quietVideoTrack{Buffer: packetio.NewBuffer()}
	defer time.AfterFunc(2*time.Second, func() { _ = track.Close() }).Stop()
	for seq := uint16(0); seq < 250; seq++ {
		flags := byte(0x05)
		if seq == 0 {
			flags |= 0x80
		} else if seq == 249 {
			flags |= 0x40
		}
		track.send(t, makeFUA(seq, 1, seq == 249, 0x7c, flags, 1))
	}
	s := NewSession(Config{}, Callbacks{OnVideoFrame: func([]byte, string) { _ = track.Close() }})
	s.gapBudget.observe(time.Now(), 120*time.Millisecond)
	s.readVideoPackets(track, func() bool { return true }, s.attempt.Load(), 1, "H.264", func() {})
	// First-frame retry, one tail deadline for all 250 fragments, then idle.
	if s.frameCounter.Load() != 1 || len(track.deadlines) != 3 || !track.deadlines[2].IsZero() {
		t.Fatalf("frames %d, deadline changes %v", s.frameCounter.Load(), track.deadlines)
	}
}

func TestRTPDeadlineCancelsDeferredPLIOnKeyframe(t *testing.T) {
	now := time.Unix(1000, 0)
	f := videoFeedback{}
	if !f.request(now, true, nil, "H.264") || f.request(now.Add(time.Millisecond), true, nil, "H.264") {
		t.Fatal("PLI cooldown did not coalesce loss")
	}
	if want := now.Add(350 * time.Millisecond); f.deadline(time.Time{}) != want {
		t.Fatal("deferred PLI not armed")
	}
	key := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}
	if f.request(now.Add(20*time.Millisecond), false, [][]byte{key}, "H.264") || !f.deadline(time.Time{}).IsZero() {
		t.Fatal("complete keyframe must suppress redundant PLI")
	}
}
