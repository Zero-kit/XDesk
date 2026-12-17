package viewer

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestPionToPionMouseDataChannels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sess := NewSession(Config{
		DeviceID:   "host_test",
		DeviceName: "TestHost",
		Quality:    "original",
		FPSCap:     60,
	}, Callbacks{})
	sess.ctx, sess.cancel = context.WithCancel(ctx)
	defer sess.cancel()

	if err := sess.initPeerConnection(nil); err != nil {
		t.Fatalf("initPeerConnection: %v", err)
	}
	defer func() {
		if sess.pc != nil {
			_ = sess.pc.Close()
		}
	}()

	hostPC, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("host NewPeerConnection: %v", err)
	}
	defer hostPC.Close()

	videoTrack, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "xdesk-stream")
	if err != nil {
		t.Fatalf("NewTrackLocalStaticSample: %v", err)
	}
	if _, err := hostPC.AddTrack(videoTrack); err != nil {
		t.Fatalf("AddTrack video: %v", err)
	}
	audioTrack, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "audio", "xdesk-stream")
	if err == nil {
		_, _ = hostPC.AddTrack(audioTrack)
	}

	var mu sync.Mutex
	gotInput := make(chan string, 16)
	gotCtrl := make(chan string, 16)

	hostPC.OnDataChannel(func(dc *webrtc.DataChannel) {
		switch dc.Label() {
		case "input-rt":
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				mu.Lock()
				defer mu.Unlock()
				select {
				case gotInput <- string(msg.Data):
				default:
				}
			})
		case "ctrl-reliable":
			dc.OnMessage(func(msg webrtc.DataChannelMessage) {
				mu.Lock()
				defer mu.Unlock()
				select {
				case gotCtrl <- string(msg.Data):
				default:
				}
			})
		}
	})

	sess.pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil {
			_ = hostPC.AddICECandidate(c.ToJSON())
		}
	})
	hostPC.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil {
			_ = sess.pc.AddICECandidate(c.ToJSON())
		}
	})

	offer, err := sess.pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("CreateOffer: %v", err)
	}
	if err := sess.pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("SetLocalDescription offer: %v", err)
	}
	if err := hostPC.SetRemoteDescription(offer); err != nil {
		t.Fatalf("host SetRemoteDescription: %v", err)
	}
	ans, err := hostPC.CreateAnswer(nil)
	if err != nil {
		t.Fatalf("CreateAnswer: %v", err)
	}
	if err := hostPC.SetLocalDescription(ans); err != nil {
		t.Fatalf("host SetLocalDescription: %v", err)
	}
	if err := sess.pc.SetRemoteDescription(ans); err != nil {
		t.Fatalf("SetRemoteDescription answer: %v", err)
	}

	deadline := time.After(4 * time.Second)
	for !(sess.inputOpen.Load() && sess.ctrlOpen.Load()) {
		select {
		case <-deadline:
			t.Fatalf("DataChannels did not open in time (input=%v ctrl=%v)", sess.inputOpen.Load(), sess.ctrlOpen.Load())
		case <-time.After(20 * time.Millisecond):
		}
	}

	go sess.mouseMoveLoop()
	sess.SendMouseAbs(0.42, 0.73)
	sess.SendMouseButton(0, true, 0.42, 0.73)

	var seenMA, seenMB bool
	waitDeadline := time.After(3 * time.Second)
	for !(seenMA && seenMB) {
		select {
		case raw := <-gotInput:
			var pkt map[string]any
			if json.Unmarshal([]byte(raw), &pkt) == nil && pkt["t"] == "ma" {
				seenMA = true
			}
		case raw := <-gotCtrl:
			var pkt map[string]any
			if json.Unmarshal([]byte(raw), &pkt) == nil && pkt["type"] == "mb" {
				seenMB = true
			}
		case <-waitDeadline:
			t.Fatalf("timed out waiting for input packets: seenMA=%v seenMB=%v", seenMA, seenMB)
		}
	}
}
