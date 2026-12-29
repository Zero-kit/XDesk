package viewer

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/fileclipboard"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/clipboard"
)

func TestSessionCloseBeforeStartPreventsStartup(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.Close()
	s.StartAsync(context.Background())
	if s.started || s.ctx != nil {
		t.Fatal("closed session was restarted")
	}
}

func TestSessionStartAndCloseRace(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	for range 50 {
		s := NewSession(Config{}, Callbacks{})
		var done sync.WaitGroup
		done.Add(2)
		go func() { defer done.Done(); s.StartAsync(parent) }()
		go func() { defer done.Done(); s.Close() }()
		done.Wait()
		if !s.closing.Load() || s.ctx != nil && s.ctx.Err() == nil {
			t.Fatal("session survived close")
		}
	}
}

func TestCloseReleasesSessionWork(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	link := stream.NewClipboardLink(context.Background(), nil, nil, nil)
	s.clipboard.Set(clipboard.Rich)
	s.clipboard.HandleFile(fileclipboard.ReadyType, nil, func() bool { return true }, func() *stream.ClipboardLink { return link })
	upload := &fileUpload{id: "pending", ack: make(chan uploadResult, 1)}
	s.upload.Store(upload)
	refreshed := false
	op := s.displayOps.Begin("display.mode", func() { refreshed = true })
	op.Arm(time.Hour, nil)
	s.p2pDisconnectTimer = time.AfterFunc(time.Hour, func() {})
	s.Close()
	if s.upload.Load() != nil || s.DisplayOperationPending() || !refreshed ||
		op.Finish() || s.p2pDisconnectTimer != nil {
		t.Fatal("close left pending session work")
	}
	select {
	case <-link.Done():
	default:
		t.Fatal("clipboard link was not canceled")
	}
	select {
	case result := <-upload.ack:
		if result.err == nil {
			t.Fatal("pending upload did not fail")
		}
	default:
		t.Fatal("pending upload did not receive a completion")
	}
}

func TestICEQueuesUntilRemoteDescriptionReplayCompletes(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	defer s.Close()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	s.pc = pc
	other, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.CreateDataChannel("probe", nil); err != nil {
		t.Fatal(err)
	}
	offer, err := other.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		t.Fatal(err)
	}
	// The SDP is visible in Pion, but application-level replay is still pending.
	s.handleICE([]byte(`{"candidate":"candidate:1 1 udp 1 192.0.2.1 10000 typ host"}`))
	if len(s.earlyICE) != 1 {
		t.Fatal("candidate bypassed replay")
	}
}
