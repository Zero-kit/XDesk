package hostagent

import (
	"bytes"
	"context"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/encode"

	"github.com/pion/webrtc/v4/pkg/media"
)

type recordingSampleWriter struct {
	samples [][]byte
}

func (r *recordingSampleWriter) WriteSample(s media.Sample) error {
	r.samples = append(r.samples, append([]byte(nil), s.Data...))
	return nil
}

// Reversing a one-pixel chroma pattern leaves luma and 4:2:0 chroma
// unchanged. A 4:4:4 filter must keep both distinct frames and drop only
// the exact duplicates, including when desktop content is otherwise idle.
func TestIdleFilterPreserves444(t *testing.T) {
	const pixels = 64 * 64
	first := bytes.Repeat([]byte{128}, 3*pixels)
	second := bytes.Clone(first)
	for i := pixels; i < 2*pixels; i += 2 {
		first[i], first[i+1] = 32, 224
		second[i], second[i+1] = 224, 32
	}
	in := bytes.Join([][]byte{first, first, second, second}, nil)
	out := syntheticVideo(t, in, "-f", "rawvideo", "-pix_fmt", "yuv444p", "-s", "64x64", "-r", "60", "-i", "pipe:0",
		"-vf", encode.IdleFilterFor(60, "yuv444p"), "-fps_mode", "vfr", "-pix_fmt", "yuv444p", "-f", "rawvideo", "pipe:1")
	if !bytes.Equal(out, append(first, second...)) {
		t.Fatalf("unexpected 4:4:4 content or duplicate count, got %d bytes", len(out))
	}
}

func TestIdleFrames(t *testing.T) {
	for _, fps := range []int{60, 120, 144} {
		var last time.Time
		start := time.Unix(10, 0)

		for i := 0; i < fps*4; i++ {
			now := start.Add(time.Duration(i) * time.Second / time.Duration(fps))
			due := desktopDue(last, now, false, false)
			if due {
				last = now
			}
			if due != (i%fps == 0) {
				t.Fatalf("%d fps: frame %d", fps, i)
			}
		}

		now := start.Add(3500 * time.Millisecond)
		if !desktopDue(last, now, true, false) || !desktopDue(last, now.Add(time.Millisecond), false, true) {
			t.Fatal("lost desktop update or keyframe request")
		}
	}
}

func TestCaptureReportsActualBackendAfterFirstSample(t *testing.T) {
	var states []captureState
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), captureCallbackKey{}, func(s captureState) { states = append(states, s) }))
	defer cancel()
	writer := observeCapture(ctx, &recordingSampleWriter{}, "DXGI+MFT", 60, 5000, 90, codecH264)
	writer.WriteSample(media.Sample{})
	if len(states) != 0 {
		t.Fatal("empty sample confirmed state")
	}
	for i := 0; i < 2; i++ {
		writer.WriteSample(media.Sample{Data: []byte{1}})
	}
	if len(states) != 1 || states[0].FPS != 60 || states[0].Bitrate != 5000 || states[0].Rotation != 90 || states[0].Pipeline != "DXGI+MFT" {
		t.Fatalf("states: %+v", states)
	}
	cancel()
	observeCapture(ctx, &recordingSampleWriter{}, "stale", 120, 35000, 0, codecH264).WriteSample(media.Sample{Data: []byte{1}})
	if len(states) != 1 {
		t.Fatal("canceled session reported active")
	}
}

func TestEncoderPreference(t *testing.T) {
	for _, pref := range []string{"amf", "nvenc", "qsv"} {
		name := "ddagrab+hwdownload+h264_" + pref
		other := "ddagrab+hwdownload+h264_mf"
		if encode.Rank(name, pref, other) >= encode.Rank(other, pref, other) {
			t.Errorf("preference ignored: %s", pref)
		}
		if encode.Rank(name, "auto", name) >= encode.Rank(other, "auto", name) {
			t.Errorf("working encoder ignored: %s", name)
		}
	}
}

func TestMutedAudioStopsTransmission(t *testing.T) {
	rec := &recordingSampleWriter{}
	ps := &peerSession{audioTrack: rec}
	a := &Agent{}
	w := sessionAudioWriter{ps}
	for _, raw := range []string{`{"type":"audio.prefs","audio_enabled":false}`, `{"type":"audio.prefs","audio_enabled":true}`} {
		a.handleControlPacket(ps, []byte(raw))
		w.WriteSample(media.Sample{Data: []byte{1}})
	}
	if len(rec.samples) != 1 {
		t.Fatalf("sent %d samples", len(rec.samples))
	}
}
