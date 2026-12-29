package viewer

import (
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func TestGapBudget(t *testing.T) {
	now := time.Now()
	var b gapBudget
	check := func(ms int) {
		t.Helper()
		if got := b.wait(now); got != time.Duration(ms)*time.Millisecond {
			t.Fatalf("wait %v want %dms", got, ms)
		}
	}
	check(75)
	b.observe(now, 2*time.Millisecond)
	check(30)
	now = now.Add(time.Second)
	b.observe(now, 42*time.Millisecond)
	check(88)
	now = now.Add(time.Second)
	b.observe(now, 150*time.Millisecond)
	check(180)
	now = now.Add(4 * time.Second)
	check(75)
	b.observe(now, 20*time.Millisecond)
	check(45)
}

func TestGapRepairAndExpiry(t *testing.T) {
	for _, late := range []bool{false, true} {
		now := time.Now()
		var b gapBudget
		b.observe(now, 60*time.Millisecond)
		a := newRTPFrameAssembler(false, b.wait(now))
		stats := &recoveryStats{}
		a.OnTimeout = stats.timeout
		push := func(seq uint16, ms int) (int, bool) {
			pkt := makeSingleNAL(seq, uint32(seq)*90, true, 0x61, 1)
			at := now.Add(time.Duration(ms) * time.Millisecond)
			stats.packet(1, seq, at, a.Discards(pkt), true, a.MaxWait)
			frames, pli := a.Push(pkt, at)
			return len(frames), pli
		}
		if n, p := push(1, 0); n != 1 || p {
			t.Fatal("in-order frame delayed")
		}
		if n, p := push(3, 1); n != 0 || p {
			t.Fatal("premature PLI")
		}
		if n, p := push(4, 50); n != 0 || p {
			t.Fatal("old 30ms deadline still active")
		}
		if late {
			if _, p := push(5, 110); !p {
				t.Fatal("missing PLI after deadline")
			}
			if n, _ := push(2, 120); n != 0 || stats.expired != 1 || stats.late != 1 {
				t.Fatal("late frame accepted or wrong counters")
			}
		} else {
			if n, p := push(2, 80); n != 3 || p || stats.rtx != 1 || stats.filled != 1 {
				t.Fatal("timely recovery failed")
			}
		}
	}
}

func TestRecoverySequenceWrap(t *testing.T) {
	var r recoveryStats
	now := time.Now()
	for _, s := range []uint16{65534, 1, 0, 65535, 0} {
		r.packet(1, s, now, false, false, 0)
	}
	if r.gaps != 2 || r.filled != 2 || r.rtx != 0 {
		t.Fatal("duplicate or reorder counted as RTX")
	}
}

func TestRecoveryInterceptors(t *testing.T) {
	var reg interceptor.Registry
	var stats recoveryStats
	reg.Add(&stats)
	if err := registerRecovery(&webrtc.MediaEngine{}, &reg); err != nil {
		t.Fatal(err)
	}
	chain, err := reg.Build("test")
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	w := chain.BindRTCPWriter(interceptor.RTCPWriterFunc(func([]rtcp.Packet, interceptor.Attributes) (int, error) { return 1, nil }))
	if _, err = w.Write([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: 42}}, nil); err != nil {
		t.Fatal(err)
	}
	info := &interceptor.StreamInfo{SSRC: 42, ClockRate: 90000, RTCPFeedback: []interceptor.RTCPFeedback{{Type: "nack"}}}
	seq := uint16(1)
	reader := chain.BindRemoteStream(info, interceptor.RTPReaderFunc(func(buf []byte, _ interceptor.Attributes) (int, interceptor.Attributes, error) {
		p := rtp.Packet{Header: rtp.Header{Version: 2, SSRC: 42, SequenceNumber: seq}, Payload: []byte{1}}
		n, e := p.MarshalTo(buf)
		return n, nil, e
	}))
	defer chain.UnbindRemoteStream(info)
	for _, s := range []uint16{1, 3} {
		seq = s
		if _, _, err = reader.Read(make([]byte, 100), nil); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		stats.mu.Lock()
		done := stats.nack >= 3
		stats.mu.Unlock()
		if done {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(4 * nackInterval)
	stats.mu.Lock()
	defer stats.mu.Unlock()
	if stats.nack != 3 || stats.requested != 1 || stats.repeated != 2 || stats.pli != 1 {
		t.Fatalf("nack=%d unique=%d repeats=%d pli=%d", stats.nack, stats.requested, stats.repeated, stats.pli)
	}
}

func TestFreezeExcludesIdleDesktop(t *testing.T) {
	w := videoWatch{demandOnly: true}
	now := time.Now()
	w.show(now)
	now = now.Add(time.Minute)
	if w.freezeDuration(now) != 0 {
		t.Fatal("idle counted as frozen")
	}
	w.packet(now)
	w.show(now.Add(350 * time.Millisecond))
	if w.freezes != 1 || w.frozen != 350*time.Millisecond {
		t.Fatal("decoder freeze lost")
	}
}
