package mobilecore

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestShareAudioCaptureQueueKeepsRecentFrames(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, nil)
	buf := make([]byte, shareOpusPCMBytes)
	for i := 0; i <= shareAudioQueueFrames; i++ {
		buf[0] = byte(i)
		h.PushAudioPCM(buf)
	}
	buf[0] = 255
	if got := len(h.audioPCM); got != shareAudioQueueFrames {
		t.Fatalf("queued %d frames, want %d", got, shareAudioQueueFrames)
	}
	for i := 1; i <= shareAudioQueueFrames; i++ {
		if got := (<-h.audioPCM)[0]; got != byte(i) {
			t.Fatalf("queued frame begins with %d, want %d", got, i)
		}
	}
}

func TestSlowShareViewerDoesNotBlockOtherAudio(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, nil)
	slow := &shareViewer{directAudio: make(chan []byte, shareAudioQueueFrames)}
	fast := &shareViewer{directAudio: make(chan []byte, shareAudioQueueFrames)}
	h.viewers["slow"], h.viewers["fast"] = slow, fast
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocked := make(chan struct{})
	go slow.sendDirectAudio(ctx, func([]byte) error {
		close(blocked)
		<-ctx.Done()
		return nil
	})
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	select {
	case <-blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("slow viewer did not enter its write")
	}
	for i := 0; i < shareAudioQueueFrames*2; i++ {
		h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	}
	if len(slow.directAudio) != shareAudioQueueFrames || len(fast.directAudio) != shareAudioQueueFrames {
		t.Fatal("audio should keep flowing through independent bounded queues")
	}
}

func TestOldShareViewerCannotRemoveReplacement(t *testing.T) {
	h := NewScreenHost(nil, nil)
	oldCtx, oldOffer := h.reserveViewerOffer(context.Background(), hostEnvelope{From: "viewer", SessionID: "old"})
	defer oldOffer.cancel()
	old := &shareViewer{id: "viewer", sessionID: "old", cancel: oldOffer.cancel}
	if !h.addViewer(oldCtx, old, oldOffer) {
		t.Fatal("could not attach original viewer")
	}
	staleCtx, staleOffer := h.reserveViewerOffer(context.Background(), hostEnvelope{From: old.id, SessionID: "pending"})
	defer staleOffer.cancel()
	newCtx, newOffer := h.reserveViewerOffer(context.Background(), hostEnvelope{From: old.id, SessionID: "new"})
	defer newOffer.cancel()
	replacement := &shareViewer{id: old.id, sessionID: "new", cancel: newOffer.cancel}
	if !h.addViewer(newCtx, replacement, newOffer) {
		t.Fatal("could not attach viewers")
	}
	if h.addViewer(staleCtx, &shareViewer{id: old.id, sessionID: "pending", cancel: staleOffer.cancel}, staleOffer) {
		t.Fatal("an older offer was able to attach after the new one")
	}
	h.hangupViewer(old.id, old.sessionID)
	h.removeViewer(old)
	if h.viewers[old.id] != replacement || newCtx.Err() != nil || oldCtx.Err() == nil {
		t.Fatal("old transport cleanup affected its replacement")
	}
	h.removeViewer(replacement)
	if len(h.viewers) != 0 || newCtx.Err() == nil {
		t.Fatal("current transport was not cleaned up")
	}
}

func TestScreenShareRejectsToolRelaysBeforeViewerReservation(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{}, nil)
	ctx, existing := h.reserveViewerOffer(context.Background(), hostEnvelope{From: "viewer", SessionID: "live", Type: "rtc.offer"})
	defer existing.cancel()
	for _, payload := range []string{`{"mode":"files"}`, `{"mode":"terminal"}`, `{"mode":"workspace"}`, `{"mode":1}`} {
		h.startViewerOffer(ctx, hostEnvelope{From: "viewer", SessionID: "tool", Type: "relay.request", Payload: json.RawMessage(payload)})
		if ctx.Err() != nil || h.offers["viewer"] != existing {
			t.Fatalf("tool request replaced a screen share: %s", payload)
		}
	}
}

func TestShareEarlyICEFollowsPendingRTCOffer(t *testing.T) {
	h := NewScreenHost(nil, nil)
	env := hostEnvelope{From: "viewer", SessionID: "current", Type: "rtc.offer"}
	_, offer := h.reserveViewerOffer(context.Background(), env)
	defer offer.cancel()
	ice := hostEnvelope{From: env.From, SessionID: "stale", Payload: []byte(`{"candidate":"candidate:1 1 udp 1 192.0.2.5 12345 typ host"}`)}
	h.handleRemoteICE(ice)
	if len(offer.candidates) != 0 {
		t.Fatal("stale ICE reached the current offer")
	}
	ice.SessionID = env.SessionID
	for i := 0; i < 80; i++ {
		h.handleRemoteICE(ice)
	}
	if len(offer.candidates) != 64 {
		t.Fatalf("expected a bounded early ICE queue, got %d candidates", len(offer.candidates))
	}
	env.Type = "relay.request"
	_, relay := h.reserveViewerOffer(context.Background(), env)
	defer relay.cancel()
	h.handleRemoteICE(ice)
	if len(relay.candidates) != 0 {
		t.Fatal("replacement relay accepted ICE for the superseded RTC offer")
	}
}

func TestShareVideoUsesOnlyTheEncoderCodec(t *testing.T) {
	offer := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: "v=0\r\n" +
		"o=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\n" +
		"m=video 9 UDP/TLS/RTP/SAVPF 96 97\r\n" +
		"a=rtpmap:96 H264/90000\r\na=rtpmap:97 AV1/90000\r\n"}
	for codec, want := range map[string]string{"h264": webrtc.MimeTypeH264, "av1": webrtc.MimeTypeAV1, "h265": ""} {
		if got := offeredShareVideoCodec(&offer, codec); got != want {
			t.Errorf("encoder %s negotiated %q, want %q", codec, got, want)
		}
	}
}

func TestShareAV1OfferAttachesNegotiatedTrack(t *testing.T) {
	receiver, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	if _, err := receiver.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		t.Fatal(err)
	}
	sdp, err := receiver.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := receiver.SetLocalDescription(sdp); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"type": sdp.Type, "sdp": sdp.SDP, "codec": "av1"})
	if err != nil {
		t.Fatal(err)
	}
	env := hostEnvelope{From: "viewer", SessionID: "av1", Type: "rtc.offer", Payload: payload}
	h := NewScreenHost(&ScreenHostConfig{Codec: "av1"}, nil)
	ctx, pending := h.reserveViewerOffer(context.Background(), env)
	defer pending.cancel()
	h.handleRemoteICE(hostEnvelope{From: env.From, SessionID: env.SessionID, Payload: []byte(`{"candidate":"candidate:1 1 udp 1 192.0.2.5 12345 typ host"}`)})
	h.handleOffer(ctx, env, pending)
	h.viewersMu.RLock()
	v := h.viewers[env.From]
	h.viewersMu.RUnlock()
	if v == nil {
		t.Fatal("AV1 offer never attached")
	}
	defer h.removeViewer(v)
	if codec := v.track.Codec().MimeType; codec != webrtc.MimeTypeAV1 {
		t.Fatalf("got %s track for the AV1 encoder", codec)
	}
	if answer := v.pc.LocalDescription(); answer == nil || receiver.SetRemoteDescription(*answer) != nil {
		t.Fatal("receiver could not apply the AV1 answer")
	}
}

func TestShareRelayKeepsAudioWhenVideoQueueIsFull(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, nil)
	v := &shareViewer{
		relayVideo: make(chan []byte, 1),
		relayAudio: make(chan []byte, shareAudioQueueFrames),
	}
	h.viewers["relay"] = v

	h.PushEncodedFrame("h264", []byte{11}, false)
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	h.PushEncodedFrame("h264", []byte{12}, true)
	if len(v.relayAudio) != 1 || len(v.relayVideo) != 1 {
		t.Fatal("expected independent queued audio and video packets")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if pkt := v.nextRelayPacket(ctx); len(pkt) < 2 || pkt[0] != 0x02 {
		t.Fatalf("expected Opus packet ahead of video, got %v", pkt)
	}
	if pkt := v.nextRelayPacket(ctx); len(pkt) != 7 || pkt[0] != 0x01 || pkt[6] != 12 {
		t.Fatalf("expected newest video keyframe, got %v", pkt)
	}
}

func TestShareAV1ConfigurationAndIndependentKeyframe(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{Codec: "av1"}, nil)
	v := &shareViewer{relayVideo: make(chan []byte, 3), startTime: time.Now()}
	v.needKey.Store(true)
	h.viewers["relay"] = v
	// av1C then an unsized sequence header. No sequence alone, or frame
	// without a sequence, may satisfy a new viewer's recovery request.
	h.PushEncodedFrame("av1", []byte{0x32, 1, 0x10}, true)
	if !v.needKey.Load() || len(v.relayVideo) != 0 {
		t.Fatal("accepted AV1 without sequence header")
	}
	h.PushCodecConfig("av1", []byte{0x81, 0, 0, 0, 0x08, 0x01})
	h.PushEncodedFrame("av1", []byte{0x12, 0, 0x30, 0x10}, true)
	want := []byte{0x12, 0, 0x0a, 1, 0x01, 0x32, 1, 0x10}
	for i := 0; i < 2; i++ {
		if i == 1 {
			h.PushEncodedFrame("av1", want, true)
		}
		select {
		case pkt := <-v.relayVideo:
			if v.needKey.Load() || pkt[1] != 5 || !bytes.Equal(pkt[6:], want) {
				t.Fatalf("unexpected AV1 access unit: %x", pkt)
			}
		default:
			t.Fatal("missing AV1 keyframe")
		}
	}
}

func TestShareAV1BoundsAndZeroCopy(t *testing.T) {
	data := []byte{0x32, 1, 0x30}
	if got := normalizeShareAV1(data, false); len(got) == 0 || &got[0] != &data[0] {
		t.Fatal("valid low-overhead data was copied")
	}
	for _, broken := range [][]byte{{0x0a, 3, 1}, {0x80}, {0x36}, {0x32, 0x80}} {
		if got := normalizeShareAV1(broken, false); got != nil {
			t.Fatalf("malformed OBU accepted: %x", broken)
		}
	}
}

func TestScreenShareBlockedVideoWriterIsolatedAndUsesOwnedFrames(t *testing.T) {
	listener := &shareKeyframes{}
	h := NewScreenHost(&ScreenHostConfig{FPS: 120}, listener)
	slow := &shareViewer{directVideo: make(chan shareVideoFrame, 2)}
	fast := &shareViewer{directVideo: make(chan shareVideoFrame, 2)}
	h.viewers["slow"], h.viewers["fast"] = slow, fast
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocked := make(chan shareVideoFrame, 1)
	go h.sendDirectVideo(ctx, slow, func(frame shareVideoFrame) error {
		blocked <- frame
		<-ctx.Done()
		return nil
	})
	capture := []byte{1}
	h.PushEncodedFrame("h265", capture, true)
	capture[0] = 2
	select {
	case slowFrame := <-blocked:
		fastFrame := <-fast.directVideo
		if slowFrame.data[0] != 1 || &slowFrame.data[0] != &fastFrame.data[0] || !fastFrame.key ||
			fastFrame.period != time.Second/120 {
			t.Fatal("direct viewers must share one Go-owned copy and retain the frame period")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("direct writer did not start")
	}
	for i := byte(2); i < 9; i++ {
		h.PushEncodedFrame("h265", []byte{i}, false)
		if len(fast.directVideo) != 1 || (<-fast.directVideo).data[0] != i {
			t.Fatalf("healthy viewer missed frame %d", i)
		}
	}
	if listener.count != 1 || !slow.needKey.Load() || len(slow.directVideo) != 0 {
		t.Fatal("slow viewer should abandon broken references and request a single keyframe")
	}
	h.PushEncodedFrame("h265", []byte{9}, true)
	if slow.needKey.Load() || len(slow.directVideo) != 1 || !(<-slow.directVideo).key {
		t.Fatal("slow viewer did not recover")
	}
}

func TestScreenShareDropsQueuedDirectMediaOnPause(t *testing.T) {
	listener := &shareKeyframes{}
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, listener)
	v := &shareViewer{directVideo: make(chan shareVideoFrame, 2), directAudio: make(chan []byte, 2)}
	h.viewers["viewer"] = v
	h.PushEncodedFrame("h264", []byte{1}, true)
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	if len(v.directVideo) != 1 || len(v.directAudio) != 1 {
		t.Fatal("missing queued direct media")
	}
	h.handleShareControl(v, []byte(`{"type":"stream.visibility","hidden":true}`))
	if len(v.directVideo) != 0 || len(v.directAudio) != 0 || h.NeedsVideoFrame(true) || h.NeedsAudioFrame() {
		t.Fatal("paused direct viewer retained queued media")
	}
	h.handleShareControl(v, []byte(`{"type":"stream.visibility","hidden":false}`))
	h.PushEncodedFrame("h264", []byte{2}, false)
	if len(v.directVideo) != 0 || listener.count != 1 {
		t.Fatal("resume must wait for a fresh keyframe")
	}
}
