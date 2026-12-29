package hostagent

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/adaptation"
)

func TestRTCMediaQueueRecovery(t *testing.T) {
	base := time.Unix(100, 0)
	for _, overflow := range []bool{false, true} {
		q := new(rtcVideoQueue)
		count := 2
		if overflow {
			count = rtcQueueLimit + 1
		}
		for i := 0; i < count; i++ {
			q.push(rtcFrame{data: []byte{1}, at: base})
		}
		now := base
		if !overflow {
			now = now.Add(rtcQueueAge + time.Millisecond)
		}
		if f, refresh := q.next(now); !refresh || len(f.data) != 0 {
			t.Fatal("expected stale GOP to be discarded")
		}
		q.push(rtcFrame{data: []byte{2}, at: now})
		if _, refresh := q.next(now); !refresh {
			t.Fatal("dependent frame accepted after loss")
		}
		q.push(rtcFrame{data: []byte{3}, at: now, headersOnly: true})
		q.push(rtcFrame{data: []byte{4}, at: now, key: true})
		q.push(rtcFrame{data: []byte{5}, at: now})
		for _, want := range []byte{3, 4, 5} {
			if f, refresh := q.next(now); refresh || !bytes.Equal(f.data, []byte{want}) {
				t.Fatalf("lost recovery frame %d", want)
			}
		}
	}
}

func TestRTCKeyReplacesQueuedVideo(t *testing.T) {
	for _, hevc := range []bool{false, true} {
		delta := []byte{0, 0, 1, 0x41, 1}
		idr := []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}
		if hevc {
			delta[3] = 2
			idr = []byte{0, 0, 1, 64, 1, 0, 0, 1, 66, 1, 0, 0, 1, 68, 1, 0, 0, 1, 38, 1}
		}
		q := new(rtcVideoQueue)
		q.enqueueTracked(delta, hevc, nil)
		buf := bytes.Clone(idr)
		q.enqueueTracked(buf, hevc, nil)
		clear(buf)
		q.writeFailed()
		f, refresh := q.next(time.Now())
		if refresh || !f.key || !bytes.Equal(f.data, idr) {
			t.Fatal("latest independent frame must survive a failed send")
		}
		q.enqueueTracked(delta, hevc, nil)
		q.writeFailed()
		if _, refresh := q.next(time.Now()); !refresh {
			t.Fatal("missing refresh after failed send")
		}
	}
}

func TestRTCQueueAgeRetainsFreshKeyAndHeaders(t *testing.T) {
	base := time.Unix(100, 0)
	now := base.Add(rtcQueueAge + time.Millisecond)
	q := new(rtcVideoQueue)
	q.push(rtcFrame{data: []byte{1}, at: base, headersOnly: true})
	q.push(rtcFrame{data: []byte{2}, at: now, key: true})
	q.push(rtcFrame{data: []byte{3}, at: now})
	for _, want := range []byte{1, 2, 3} {
		if f, refresh := q.next(now); refresh || !bytes.Equal(f.data, []byte{want}) {
			t.Fatalf("lost decodable suffix at frame %d: %+v refresh=%t", want, f, refresh)
		}
	}
}

func TestRTCQueueAgeKeepsTrailingHeadersWhileWaitingForKey(t *testing.T) {
	base := time.Unix(100, 0)
	now := base.Add(rtcQueueAge + time.Millisecond)
	q := new(rtcVideoQueue)
	q.push(rtcFrame{data: []byte{1}, at: base, key: true})
	q.push(rtcFrame{data: []byte{2}, at: now})
	q.push(rtcFrame{data: []byte{3}, at: now, headersOnly: true})
	if _, refresh := q.next(now); !refresh {
		t.Fatal("stale keyframe reused as a recovery point")
	}
	q.push(rtcFrame{data: []byte{4}, at: now, key: true})
	for _, want := range []byte{3, 4} {
		if f, refresh := q.next(now); refresh || !bytes.Equal(f.data, []byte{want}) {
			t.Fatalf("lost recovery frame %d: %+v refresh=%t", want, f, refresh)
		}
	}
}

func TestRTCPaceBudget(t *testing.T) {
	for _, tc := range []struct {
		size, kbps int
		key        bool
		want       time.Duration
	}{
		{10000, 5000, false, 8 * time.Millisecond},
		{10000, 20000, false, 2 * time.Millisecond},
		{300000, 2000, true, 20 * time.Millisecond},
		{300000, 2000, false, 10 * time.Millisecond},
		{500, 0, false, 0},
	} {
		if got := rtcPaceSpan(tc.size, tc.kbps, tc.key); got != tc.want {
			t.Fatalf("span %s, want %s", got, tc.want)
		}
	}
}

func TestRTCPacerRefreshAndStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := newRTCWriter(ctx, false, codecH264)
	if err != nil {
		t.Fatal(err)
	}
	ps := &peerSession{abr: adaptation.New(6000), keyframes: make(chan struct{}, 1)}
	w.sent = &ps.videoSent
	var first atomic.Bool
	for i := 0; i < rtcQueueLimit+1; i++ {
		if err := w.WriteSample(media.Sample{Data: []byte{0, 0, 1, 0x41, 1}}); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	drops := 0
	go func() { defer close(done); w.paceLoop(ps, func() { drops++ }) }()
	select {
	case <-ps.keyframes:
	case <-time.After(time.Second):
		t.Fatal("no recovery request")
	}
	select {
	case <-ps.keyframes:
	case <-time.After(2 * time.Second):
		t.Fatal("missing retry")
	}
	frame := append([]byte{0, 0, 1, 0x65}, bytes.Repeat([]byte{42}, 30000)...)
	if err := writeCapture(w, media.Sample{Data: frame}, &first); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(time.Second); !first.Load() && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if w.sent.Load() != 1 || !first.Load() {
		t.Fatal("recovery frame not sent")
	}
	cancel()
	select {
	case <-done:
		var want uint64
		for _, packet := range w.packets.Packetize(frame, 0) {
			want += uint64(len(packet.Payload))
		}
		if got := ps.videoTotals(); got.frames != 1 || got.payloadBytes != want || want == 0 {
			t.Fatalf("sent %+v, want one frame with %d RTP payload bytes", got, want)
		}
		if drops != 1 {
			t.Fatalf("got %d congestion events for one backlog", drops)
		}
	case <-time.After(time.Second):
		t.Fatal("sender did not stop")
	}
}
