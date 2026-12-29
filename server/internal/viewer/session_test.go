package viewer

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"xdesk/server/internal/stream"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

func TestPionToPionMouseDataChannels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pcm := make(chan int, 8)
	sess := NewSession(Config{
		AudioEnabled:  true,
		ClipboardMode: "text_only",
		DeviceID:      "host_test",
		DeviceName:    "TestHost",
		Quality:       "eco",
		FPSCap:        120,
	}, Callbacks{OnPCM: func(data []int16) { pcm <- len(data) }})
	sess.ctx, sess.cancel = context.WithCancel(ctx)
	defer sess.cancel()

	if err := sess.initPeerConnection(sess.attempt.Load(), nil); err != nil {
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
	if err != nil {
		t.Fatal(err)
	}
	if _, err = hostPC.AddTrack(audioTrack); err != nil {
		t.Fatal(err)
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

	// This fixture has no signaling queue. Exchange complete descriptions
	// so fast host candidates cannot arrive before the corresponding SDP.
	exchange := func(from, to *webrtc.PeerConnection, desc webrtc.SessionDescription) {
		t.Helper()
		gathered := webrtc.GatheringCompletePromise(from)
		if err := from.SetLocalDescription(desc); err != nil {
			t.Fatalf("SetLocalDescription %s: %v", desc.Type, err)
		}
		select {
		case <-gathered:
		case <-ctx.Done():
			t.Fatalf("gather %s candidates: %v", desc.Type, ctx.Err())
		}
		if err := to.SetRemoteDescription(*from.LocalDescription()); err != nil {
			t.Fatalf("SetRemoteDescription %s: %v", desc.Type, err)
		}
	}

	offer, err := sess.pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("CreateOffer: %v", err)
	}
	exchange(sess.pc, hostPC, offer)
	ans, err := hostPC.CreateAnswer(nil)
	if err != nil {
		t.Fatalf("CreateAnswer: %v", err)
	}
	exchange(hostPC, sess.pc, ans)

	deadline := time.After(4 * time.Second)
	for !(sess.inputOpen.Load() && sess.ctrlOpen.Load()) {
		select {
		case <-deadline:
			t.Fatalf("DataChannels did not open in time (input=%v ctrl=%v)", sess.inputOpen.Load(), sess.ctrlOpen.Load())
		case <-time.After(20 * time.Millisecond):
		}
	}

	enc, err := opus.NewEncoder(opus.WithChannels(2), opus.WithSampleRate(48000), opus.WithBitrate(96000))
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 1275)
	n, err := enc.Encode(make([]byte, 3840), raw)
	if err != nil {
		t.Fatal(err)
	}
	sendAudio := func() {
		if err := audioTrack.WriteSample(media.Sample{Data: raw[:n], Duration: 20 * time.Millisecond}); err != nil {
			t.Fatal(err)
		}
		select {
		case size := <-pcm:
			if size != 1920 {
				t.Fatal(size)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no decoded WebRTC PCM")
		}
	}
	sendAudio()
	sess.SetAudio(false)
	if size := <-pcm; size != 0 {
		t.Fatal("audio was not flushed")
	}
	sess.audio.Packet(raw[:n])
	if len(pcm) != 0 {
		t.Fatal("muted audio reached player")
	}
	sess.SetAudio(true)
	sendAudio()

	go sess.mouseMoveLoop()
	sess.SendMouseButton(0, true, 0.42, 0.73)
	sess.SendMouseAbs(0.42, 0.73)

	if !sess.SendClipboard("测试文本") {
		t.Fatal("clipboard send failed")
	}
	sess.SendStreamPrefs("eco", 144)
	var initial, changed, seenMA, seenMB, seenClipboard bool
	waitDeadline := time.After(3 * time.Second)
	for !(initial && changed && seenMA && seenMB && seenClipboard) {
		select {
		case raw := <-gotInput:
			if m, ok := stream.DecodeBinaryInput([]byte(raw)); ok && m.Kind == stream.InputBinMouseAbs && m.PointerSeq == 2 && math.Abs(m.X-0.42) < 0.001 && math.Abs(m.Y-0.73) < 0.001 {
				seenMA = true
			}
		case raw := <-gotCtrl:
			var pkt map[string]any
			if json.Unmarshal([]byte(raw), &pkt) == nil && pkt["type"] == "mb" {
				seenMB = pkt["pointer_seq"] == float64(1) && pkt["has_xy"] == true
			} else if pkt["type"] == "clipboard.text" && pkt["text"] == "测试文本" {
				seenClipboard = true
			} else if pkt["type"] == "stream.prefs" && pkt["quality"] == "eco" && pkt["bitrate_kbps"] == float64(5000) {
				if pkt["audio_enabled"] != true {
					t.Fatal("audio preference lost", pkt)
				}
				initial = initial || pkt["fps_cap"] == float64(120)
				changed = changed || pkt["fps_cap"] == float64(144)
			}
		case <-waitDeadline:
			t.Fatalf("timed out waiting for input packets: seenMA=%v seenMB=%v clipboard=%v", seenMA, seenMB, seenClipboard)
		}
	}
}

func TestClipboardReceive(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		var received []string
		s := NewSession(Config{ClipboardMode: map[bool]string{true: "text_only", false: "off"}[enabled]}, Callbacks{OnClipboard: func(text string) { received = append(received, text) }})
		s.handleControlText([]byte(`{"type":"clipboard.text","text":"远端文本"}`))
		s.handleControlText([]byte(`{"type":"clipboard.text","text":""}`))
		if (enabled && (len(received) != 1 || received[0] != "远端文本")) || (!enabled && len(received) != 0) {
			t.Fatalf("enabled=%v received=%v", enabled, received)
		}
	}
}

func TestStreamStateFollowsHost(t *testing.T) {
	var q, backend, display string
	var limit, rate int
	s := NewSession(Config{Quality: "original", FPSCap: 144}, Callbacks{
		OnStreamState: func(quality string, fps, bitrate int, pipeline string) {
			q, limit, rate, backend = quality, fps, bitrate, pipeline
		},
		OnDisplay: func(d string) { display = d },
	})
	s.SendStreamPrefs("eco", 120)
	if q != "" || limit != 0 {
		t.Fatal("unconfirmed request shown as applied")
	}
	s.handleControlText([]byte(`{"type":"stream.state","quality":"eco","fps_cap":60,"bitrate_kbps":5000,"pipeline":"DXGI+MFT"}`))
	s.handleControlText([]byte(`{"type":"displays.list","active_id":3,"displays":[{"id":1,"name":"A"},{"id":3,"name":"B"}]}`))
	if q != "eco" || limit != 60 || rate != 5000 || backend != "DXGI+MFT" || display != "B" {
		t.Fatalf("incorrect state %s %d %d %s %s", q, limit, rate, backend, display)
	}
	s.handleControlText([]byte(`{"type":"stream.state"}`))
	if q != "" || limit != 0 || backend != "" {
		t.Fatal("stale state after reset")
	}
}

func TestStreamMetricsExposesStageLatencies(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	now := time.Unix(3000, 0)
	w := &s.attempt.Load().watch
	w.packet(now)
	w.show(now.Add(18 * time.Millisecond))

	s.handleControlText([]byte(`{"type":"stream.metrics","video_send_kbps":4200,"encode_p50_ms":4.2,"encode_p95_ms":9.5,"queue_p50_ms":0.8,"queue_p95_ms":2.1,"send_p50_ms":1.5,"send_p95_ms":6.3,"keyframe_count":2,"keyframe_avg_kb":120.5,"keyframe_max_kb":180.0}`))
	m := s.MetricsData(1920, 1080)
	if m.VideoSendKbps != 4200 || m.HostEncodeP50Ms != 4.2 || m.HostEncodeP95Ms != 9.5 ||
		m.HostQueueP50Ms != 0.8 || m.HostQueueP95Ms != 2.1 ||
		m.HostSendP50Ms != 1.5 || m.HostSendP95Ms != 6.3 ||
		m.KeyframeCount != 2 || m.KeyframeAvgKB != 120.5 || m.KeyframeMaxKB != 180.0 ||
		m.DecodePresentP50Ms != 18.0 {
		t.Fatalf("unexpected metrics: %+v", m)
	}

	s.handleControlText([]byte(`{"type":"stream.state"}`))
	m = s.MetricsData(1920, 1080)
	if m.HostEncodeP50Ms != 0 || m.KeyframeCount != 0 || m.VideoSendKbps != -1 {
		t.Fatalf("stale stage metrics after stream reset: %+v", m)
	}
}

func TestReconnectRejectsOldCallbacks(t *testing.T) {
	s := NewSession(Config{}, Callbacks{OnDisplay: func(string) {}})
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()
	old := s.attempt.Load()
	s.handleControlText([]byte(`{"type":"displays.list","active_id":4,"displays":[{"id":3},{"id":4}]}`))
	if s.nextDisplay.Load() != 3 {
		t.Fatal("display wrap")
	}
	s.resetAttempt()
	if s.nextDisplay.Load() != 0 {
		t.Fatal("stale display")
	}
	next := s.attempt.Load()
	if next.id == old.id || next.token == old.token {
		t.Fatal("attempt credentials reused")
	}
	s.reconnectAttempt(old, "stale")
	s.startWSRelay(old)
	s.handleQUICAnswer(old, nil)
	if s.getMode() != "p2p" || len(s.reconnectCh) != 0 || next.decided.Load() {
		t.Fatal("old callbacks changed new attempt")
	}
	s.reconnectAttempt(next, "current")
	if len(s.reconnectCh) != 1 {
		t.Fatal("live callback ignored")
	}
}

func TestOfferPrecedesLocalICE(t *testing.T) {
	a := newAttempt()
	var sent []string
	send := func(m signalingMsg) { sent = append(sent, m.Type) }
	a.sendRTC(signalingMsg{Type: "rtc.ice"}, send)
	if len(sent) != 0 {
		t.Fatal("ICE sent before offer")
	}
	a.sendRTC(signalingMsg{Type: "rtc.offer"}, send)
	a.sendRTC(signalingMsg{Type: "rtc.ice"}, send)
	if len(sent) != 3 || sent[0] != "rtc.offer" || sent[1] != "rtc.ice" || sent[2] != "rtc.ice" || len(a.localICE) != 0 {
		t.Fatal(sent)
	}
}

func TestDisplayTabsFollowHostConfirmation(t *testing.T) {
	var tabs []DisplayTab
	s := NewSession(Config{}, Callbacks{OnDisplays: func(next []DisplayTab) { tabs = next }})
	s.handleControlText([]byte(`{"type":"displays.list","active_id":42,"displays":[{"id":42,"name":"A"},{"id":4294967294,"name":"B"}]}`))
	if len(tabs) != 2 || !reflect.DeepEqual(tabs[0], DisplayTab{ID: 42, Name: "A", Active: true}) || tabs[1].ID != 4294967294 || tabs[1].Active {
		t.Fatalf("initial tabs: %+v", tabs)
	}
	s.handleControlText([]byte(`{"type":"displays.list","active_id":4294967294,"displays":[{"id":4294967294,"name":"B"}]}`))
	if len(tabs) != 1 || !tabs[0].Active || s.nextDisplay.Load() != 0 {
		t.Fatalf("hotplug: %+v", tabs)
	}
	s.handleControlText([]byte(`{"type":"displays.list","displays":[]}`))
	if len(tabs) != 0 {
		t.Fatalf("stale tabs: %+v", tabs)
	}
}

func TestDisplayOperationCompletionMatchesRequest(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	refreshes := 0
	op := &displayOperation{id: "2", kind: "display.mode", refresh: func() { refreshes++ }}
	s.displayOperation.Store(op)
	s.handleControlText([]byte(`{"type":"display.operation_done","id":"1"}`))
	if s.displayBusy() == "" || refreshes != 0 {
		t.Fatal("an earlier completion cleared the current operation")
	}
	s.handleControlText([]byte(`{"type":"display.operation_done","id":"2"}`))
	s.handleControlText([]byte(`{"type":"display.operation_done","id":"2"}`))
	if s.displayBusy() != "" || refreshes != 1 {
		t.Fatal("operation should clear exactly once on matching completion")
	}
}

func TestDisplayRemovalDoesNotStartInViewOnly(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.SetViewOnly(true)
	if s.requestDisplayOperation("display.remove", 2, DisplayMode{}, func() {
		t.Fatal("view-only removal changed the display UI")
	}) || s.DisplayOperationPending() {
		t.Fatal("view-only removal started an operation")
	}
}

func TestHiddenDisplayStateIsPrunedAfterRemoval(t *testing.T) {
	stopped := map[uint32]bool{2: true, 3: true}
	detached := map[uint32]bool{3: true, 4: true}
	pruneHiddenDisplays([]DisplayTab{{ID: 1}, {ID: 2}, {ID: 4}}, stopped, detached)
	if !reflect.DeepEqual(stopped, map[uint32]bool{2: true}) || !reflect.DeepEqual(detached, map[uint32]bool{4: true}) {
		t.Fatalf("stopped=%v detached=%v", stopped, detached)
	}
}
