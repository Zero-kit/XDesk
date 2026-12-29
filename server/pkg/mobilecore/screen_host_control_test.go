package mobilecore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestScreenHostStopReturnsWhileRegistrationStaysOrdered(t *testing.T) {
	credential := "xdh1." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user","device":"screen","grant":"hostgrant_screen"}`)) + ".fixture"
	registrations := make(chan bool, 2)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/devices/screen/host-credential" {
			if r.Method == "POST" && r.Header.Get("Authorization") == "Bearer login" {
				_ = json.NewEncoder(w).Encode(map[string]string{"token": credential})
				return
			}
			if r.Method == "DELETE" && r.Header.Get("Authorization") == "Bearer "+credential {
				registrations <- false
				return
			}
			t.Error("unexpected credential request")
			w.WriteHeader(403)
			return
		}
		var request struct {
			Enabled bool `json:"allow_remote_control"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		registrations <- request.Enabled
		if !request.Enabled {
			<-release
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	cfg := &ScreenHostConfig{ServerURL: server.URL, DeviceID: "screen", Token: "login"}
	h := NewScreenHost(cfg, nil)
	stop := func() <-chan struct{} {
		done := make(chan struct{})
		go func() { h.Stop(); close(done) }()
		return done
	}
	first := stop()
	select {
	case enabled := <-registrations:
		if enabled {
			t.Fatal("stopping enabled the device")
		}
	case <-time.After(time.Second):
		t.Fatal("stopping did not queue unregistration")
	}
	for _, done := range []<-chan struct{}{first, stop()} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("local stop waited for the server")
		}
	}
	restarted := NewScreenHost(cfg, nil)
	restart := restarted.queueRegistration(context.Background(), true)
	select {
	case <-registrations:
		t.Fatal("restart overtook the in-flight unregistration")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-restart:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("restart did not register")
	}
	if enabled := <-registrations; !enabled {
		t.Fatal("duplicate unregistration")
	}
	if restarted.cfg.Token != credential {
		t.Fatal("sharing host retained account token")
	}
	if err := <-restarted.queueRegistration(context.Background(), false); err != nil {
		t.Fatalf("failed to retire grant: %v", err)
	}
	if <-registrations {
		t.Fatal("sharing host still enabled")
	}
}

type shareKeyframes struct{ count int }

func (*shareKeyframes) OnStatus(string)      {}
func (*shareKeyframes) OnError(string)       {}
func (*shareKeyframes) OnViewerCount(int)    {}
func (f *shareKeyframes) OnKeyframeRequest() { f.count++ }

func TestShareControlVisibilityAndStandbyAreIndependent(t *testing.T) {
	listener := &shareKeyframes{}
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, listener)
	v := &shareViewer{relayAudio: make(chan []byte, 4), relayVideo: make(chan []byte, 4)}
	peer := &shareViewer{directAudio: make(chan []byte, 4), relayVideo: make(chan []byte, 4)}
	h.viewers["mobile"] = v
	h.viewers["desktop"] = peer
	h.PushEncodedFrame("h264", []byte{1}, true)
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	control := func(msg string) { h.handleShareControl(v, []byte(msg)) }
	control(`{"type":"stream.visibility","hidden":true}`)
	control(`{"type":"stream.standby","standby":true}`)
	control(`{"type":"stream.visibility","hidden":false}`)
	control(`{"type":"keyframe.req"}`)
	h.PushEncodedFrame("h264", []byte{2}, true)
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	if listener.count != 0 || len(v.relayAudio) != 0 || len(v.relayVideo) != 0 {
		t.Fatal("paused viewer kept media or requested a keyframe")
	}
	if len(peer.directAudio) != 2 || len(peer.relayVideo) != 2 {
		t.Fatal("other viewer interrupted")
	}
	control(`{"type":"stream.standby","standby":false}`)
	control(`{"type":"stream.standby","standby":false}`)
	h.PushEncodedFrame("h264", []byte{3}, false)
	if listener.count != 1 || len(v.relayVideo) != 0 {
		t.Fatal("resume should request exactly one keyframe and skip stale deltas")
	}
	h.PushEncodedFrame("h264", []byte{4}, true)
	if len(v.relayVideo) != 1 || (<-v.relayVideo)[6] != 4 {
		t.Fatal("missing fresh keyframe")
	}
}

func TestShareControlMuteAvoidsOpusUntilNeeded(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, nil)
	v := &shareViewer{relayAudio: make(chan []byte, 4)}
	h.viewers["viewer"] = v
	h.handleShareControl(v, []byte(`{"type":"stream.prefs","audio_enabled":false}`))
	h.handleShareControl(v, []byte(`{"type":"stream.prefs","quality":"original"}`))
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	if h.opusEnc != nil || len(v.relayAudio) != 0 {
		t.Fatal("muted viewer caused Opus encoding")
	}
	h.handleShareControl(v, []byte(`{"type":"audio.prefs","audio_enabled":true}`))
	h.broadcastAudio(make([]byte, shareOpusPCMBytes))
	if len(v.relayAudio) != 1 {
		t.Fatal("unmuting did not resume audio")
	}
	h.handleShareControl(v, []byte(`{"type":"audio.prefs","audio_enabled":false}`))
	if len(v.relayAudio) != 0 {
		t.Fatal("stale audio remained queued after muting")
	}
}

func TestShareControlPingAndEncoderState(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{Codec: "h265", Quality: "original", FPS: 60, BitrateKbps: 6000}, nil)
	reply := h.handleShareControl(&shareViewer{}, []byte(`{"type":"relay.ping","ts":17.25}`))
	var pong struct {
		Type string
		TS   float64
	}
	if json.Unmarshal(reply, &pong) != nil || pong.Type != "relay.pong" || pong.TS != 17.25 {
		t.Fatalf("bad ping reply %s", reply)
	}
	var state map[string]any
	if json.Unmarshal(h.streamStateJSON(), &state) != nil || state["fps_cap"] != float64(60) || state["bitrate_kbps"] != float64(6000) || state["quality"] != "original" {
		t.Fatalf("bad state %v", state)
	}
	if clipboardMode(true) != "text_only" || clipboardMode(false) != "off" {
		t.Fatal("Android must only request plain text or disable the clipboard")
	}
}

func TestShareRelayDroppingDeltaRequiresNewKeyframe(t *testing.T) {
	listener := &shareKeyframes{}
	h := NewScreenHost(nil, listener)
	v := &shareViewer{relayVideo: make(chan []byte, 1)}
	h.viewers["viewer"] = v
	h.PushEncodedFrame("h264", []byte{1}, true)
	h.PushEncodedFrame("h264", []byte{2}, false)
	h.PushEncodedFrame("h264", []byte{3}, false)
	if len(v.relayVideo) != 0 || listener.count != 1 {
		t.Fatal("relay failed to discard stale frames and wait for keyframe")
	}
	h.PushEncodedFrame("h264", []byte{4}, true)
	if len(v.relayVideo) != 1 || (<-v.relayVideo)[6] != 4 {
		t.Fatal("relay did not recover on fresh keyframe")
	}
}

func BenchmarkShareAudioDispatch(b *testing.B) {
	for _, state := range []string{"playing", "muted", "hidden"} {
		b.Run(state, func(b *testing.B) {
			h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, nil)
			v := &shareViewer{relayAudio: make(chan []byte, shareAudioQueueFrames)}
			h.viewers["viewer"] = v
			switch state {
			case "muted":
				h.handleShareControl(v, []byte(`{"type":"audio.prefs","audio_enabled":false}`))
			case "hidden":
				h.handleShareControl(v, []byte(`{"type":"stream.visibility","hidden":true}`))
			}
			pcm := make([]byte, shareOpusPCMBytes)
			for i := range pcm {
				pcm[i] = byte(i)
			}
			h.broadcastAudio(pcm)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				h.broadcastAudio(pcm)
			}
		})
	}
}

func TestShareCaptureDemandBeforeJNICopy(t *testing.T) {
	h := NewScreenHost(&ScreenHostConfig{AudioEnabled: true}, nil)
	check := func(audio, key, delta bool) {
		t.Helper()
		if h.NeedsAudioFrame() != audio || h.NeedsVideoFrame(true) != key || h.NeedsVideoFrame(false) != delta {
			t.Fatalf("expected audio=%v key=%v delta=%v", audio, key, delta)
		}
	}
	check(false, false, false)
	v := &shareViewer{relayAudio: make(chan []byte, 2), relayVideo: make(chan []byte, 2)}
	h.viewers["mobile"] = v
	check(true, true, true)
	v.muted.Store(true)
	check(false, true, true)
	v.paused.Store(1)
	check(false, false, false)
	second := &shareViewer{directAudio: make(chan []byte, 2)}
	second.needKey.Store(true)
	h.viewers["second"] = second
	check(true, true, false)
	second.needKey.Store(false)
	check(true, true, true)
	h.AudioCaptureStopped()
	check(false, true, true)
	var state struct {
		Audio *bool `json:"audio_enabled"`
	}
	if json.Unmarshal(h.streamStateJSON(), &state) != nil || state.Audio == nil || *state.Audio {
		t.Fatal("a failed playback capture was still advertised to new viewers")
	}
}
