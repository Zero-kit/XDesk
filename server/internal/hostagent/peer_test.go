package hostagent

import (
	"context"
	"github.com/pion/webrtc/v4/pkg/media"
	"strings"
	"testing"
	"time"
)

func TestReplacementRejectsStalePeerCallbacks(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	m := signalingEnvelope{From: "client", SessionID: "first", Type: "quic.offer"}
	old := a.reservePeer(context.Background(), m)
	m.Type = "rtc.offer"
	rtc := a.reservePeer(context.Background(), m)
	if old.ctx.Err() == nil {
		t.Fatal("superseded dial still active")
	}
	ctx, cancel := context.WithCancel(old.ctx)
	if a.attachPeer(old, &peerSession{rootCtx: ctx, cancel: cancel}) {
		t.Fatal("stale dial registered")
	}
	a.retirePeer(old)
	if rtc.ctx.Err() != nil {
		t.Fatal("old QUIC callback killed RTC")
	}
	m.SessionID = "second"
	replacement := a.reservePeer(context.Background(), m)
	m.SessionID = "first"
	a.hangup(m)
	a.retirePeer(rtc)
	if a.peers[m.From] != replacement || replacement.ctx.Err() != nil {
		t.Fatal("stale hangup closed new peer")
	}
	m.SessionID = "second"
	a.hangup(m)
	if len(a.peers) != 0 || replacement.ctx.Err() == nil {
		t.Fatal("current hangup ignored")
	}
}

func TestICEBoundToSignalingSession(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	m := signalingEnvelope{From: "client", SessionID: "1", Type: "relay.request", Payload: []byte(`{"candidate":"test"}`)}
	relay := a.reservePeer(context.Background(), m)
	a.handleRemoteICE(m)
	if len(relay.candidates) != 0 {
		t.Fatal("relay accepted ICE")
	}
	m.Type = "rtc.offer"
	rtc := a.reservePeer(context.Background(), m)
	a.handleRemoteICE(m)
	m.SessionID = "old"
	a.handleRemoteICE(m)
	if len(rtc.candidates) != 1 {
		t.Fatal("wrong early ICE count", len(rtc.candidates))
	}
	a.retirePeer(rtc)
}

func TestPeerKeyframesAreIsolated(t *testing.T) {
	a, b := &peerSession{}, &peerSession{}
	a.keyframes = make(chan struct{}, 1)
	b.keyframes = make(chan struct{}, 1)
	a.requestKeyframe()
	a.requestKeyframe()
	if len(a.keyframes) != 1 || len(b.keyframes) != 0 {
		t.Fatal("request leaked across sessions")
	}
	<-a.keyframes
	a.lastKey = time.Now().Add(-2 * time.Second)
	a.requestKeyframe()
	if len(a.keyframes) != 1 {
		t.Fatal("refresh never rearmed")
	}
}

func TestFFmpegRefreshInterruptsOnlyActiveEncoder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch := make(chan struct{}, 1)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{refresh: ch})
	attempts := 0
	err := refreshableFFmpeg(ctx, func(child context.Context) error {
		attempts++
		w := observeCapture(child, &recordingSampleWriter{}, "FFmpeg", 60, 8000, 0)
		if err := w.WriteSample(media.Sample{Data: []byte{1}}); err != nil {
			return err
		}
		if attempts == 1 {
			ch <- struct{}{}
			<-child.Done()
			return child.Err()
		}
		return nil
	})
	if err != nil || attempts != 2 {
		t.Fatal(attempts, err)
	}
}

func TestVirtualDesktopCoordinates(t *testing.T) {
	for _, tc := range []struct {
		v                           float64
		offset, size, origin, total int
		want                        int32
	}{
		{0, -1920, 1920, -1920, 3840, 0}, {1, 0, 1920, -1920, 3840, 65535},
		{0, 0, 1920, -1920, 3840, 32776}, {1, -1920, 1920, -1920, 3840, 32759},
		{0.5, 0, 1080, 0, 1080, 32768},
	} {
		if got := absoluteAxis(tc.v, tc.offset, tc.size, tc.origin, tc.total); got != tc.want {
			t.Errorf("%+v got %d", tc, got)
		}
	}
}

func TestGPUCandidatesMatchOutput(t *testing.T) {
	for _, c := range windowsDXGICandidates(60, 5000, true, false, false, false, 2, 1) {
		line := strings.Join(c.args, " ")
		if !strings.Contains(line, "ddagrab=output_idx=1:") || (!strings.Contains(line, "d3d11va=d3d:2 ") && !strings.Contains(line, "d3d11va=dx:2 ")) {
			t.Fatal(line)
		}
	}
}

func TestCaptureFPSFollowsSelectedMonitor(t *testing.T) {
	if captureFPS(120, 60) != 60 || captureFPS(120, 144) != 120 || captureFPS(30, 1) != 30 || captureFPS(0, 144) != 120 {
		t.Fatal("incorrect per-monitor cap")
	}
}
