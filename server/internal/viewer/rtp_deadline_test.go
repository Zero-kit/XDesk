package viewer

import (
	"bytes"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/transport/v3/packetio"
)

func deadlinePacket(seq uint16, ts uint32, marker bool, payload ...byte) *rtp.Packet {
	return &rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: ts, Marker: marker}, Payload: payload}
}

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
		deadlinePacket(10, 1, true, 0x61, 1),
		deadlinePacket(11, 2, false, 0x7c, 0x81, 1),
		deadlinePacket(13, 2, true, 0x7c, 0x41, 3),
		deadlinePacket(14, 3, true, 0x61, 4),
	)
	var frames []byte
	s := NewSession(Config{}, Callbacks{OnVideoFrame: func(data []byte, _ string) {
		frames = append(frames, data[len(data)-1])
	}})
	s.droppedFrames.Store(7) // decoder drops must survive a network drop
	s.gapBudget.Observe(time.Now(), time.Millisecond)
	var requests []time.Time
	s.readVideoPackets(track, func() bool { return true }, s.attempt.Load(), 1, "H.264", func() {
		requests = append(requests, time.Now())
		switch len(requests) {
		case 2: // First loss expires with no further packet. Then lose the final fragment.
			track.send(t, deadlinePacket(15, 4, false, 0x7c, 0x81, 5))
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
	track := &quietVideoTrack{Buffer: packetio.NewBuffer(), repair: deadlinePacket(1, 1, false, 0x7c, 0x01, 2)}
	defer time.AfterFunc(2*time.Second, func() { _ = track.Close() }).Stop()
	track.send(t, deadlinePacket(0, 1, false, 0x7c, 0x81, 1), deadlinePacket(2, 1, true, 0x7c, 0x41, 3))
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
		track.send(t, deadlinePacket(seq, 1, seq == 249, 0x7c, flags, 1))
	}
	s := NewSession(Config{}, Callbacks{OnVideoFrame: func([]byte, string) { _ = track.Close() }})
	s.gapBudget.Observe(time.Now(), 120*time.Millisecond)
	s.readVideoPackets(track, func() bool { return true }, s.attempt.Load(), 1, "H.264", func() {})
	// First-frame retry, one tail deadline for all 250 fragments, then idle.
	if s.frameCounter.Load() != 1 || len(track.deadlines) != 3 || !track.deadlines[2].IsZero() {
		t.Fatalf("frames %d, deadline changes %v", s.frameCounter.Load(), track.deadlines)
	}
}
