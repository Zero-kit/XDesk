package capture

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capturetest"
	"xdesk/server/internal/hostagent/encode"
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
	out := capturetest.SyntheticVideo(t, in, "-f", "rawvideo", "-pix_fmt", "yuv444p", "-s", "64x64", "-r", "60", "-i", "pipe:0",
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
	var states []State
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), captureCallbackKey{}, func(s State) { states = append(states, s) }))
	defer cancel()
	writer := Observe(ctx, &recordingSampleWriter{}, "DXGI+MFT", 60, 5000, 90, H264)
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
	Observe(ctx, &recordingSampleWriter{}, "stale", 120, 35000, 0, H264).WriteSample(media.Sample{Data: []byte{1}})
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

func TestEncodedRateIsIndependentOfCaptureAndDelivery(t *testing.T) {
	meter := NewCounters(false)
	stats := map[string]any{"send_fps": 42.0}
	meter.recordEncode(3 * time.Millisecond)
	meter.Report(stats, 1)
	if stats["encode_fps"] != nil || stats["capture_fps"] != nil {
		t.Fatal("inferred a frame rate from unsupported capture or latency evidence")
	}
	writer := ObserveCLI(WithMeter(t.Context(), meter), &recordingSampleWriter{}, "fixture", 144, 3000, 0, H264)
	if err := writer.WriteSample(media.Sample{}); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		if err := writer.WriteSample(media.Sample{Data: []byte{1}}); err != nil {
			t.Fatal(err)
		}
	}
	meter.supported.Store(true)
	meter.fresh.Add(45)
	meter.Report(stats, 0.5)
	if stats["capture_fps"] != 90.0 || stats["encode_fps"] != 60.0 || stats["send_fps"] != 42.0 {
		t.Fatalf("independent rates: %v", stats)
	}
	meter.Report(stats, 1)
	if stats["encode_fps"] != 0.0 {
		t.Fatal("idle encoder retained previous rate")
	}
}
