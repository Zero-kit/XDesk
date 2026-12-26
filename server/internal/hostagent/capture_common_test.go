package hostagent

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

type recordingSampleWriter struct {
	samples [][]byte
}

func (r *recordingSampleWriter) WriteSample(s media.Sample) error {
	r.samples = append(r.samples, append([]byte(nil), s.Data...))
	return nil
}

func TestFlushCompleteNALUsCodecHEVC(t *testing.T) {
	vps := []byte{0x00, 0x00, 0x00, 0x01, 0x40, 0x01, 0x11}
	sps := []byte{0x00, 0x00, 0x00, 0x01, 0x42, 0x01, 0x22}
	pps := []byte{0x00, 0x00, 0x00, 0x01, 0x44, 0x01, 0x33}
	idr := []byte{0x00, 0x00, 0x00, 0x01, 0x26, 0x01, 0x80, 0x44}
	trail := []byte{0x00, 0x00, 0x00, 0x01, 0x02, 0x01, 0x80, 0x55}
	tail := []byte{0x00, 0x00, 0x00, 0x01, 0x02, 0x01, 0x80}

	var buf []byte
	buf = append(buf, vps...)
	buf = append(buf, sps...)
	buf = append(buf, pps...)
	buf = append(buf, idr...)
	buf = append(buf, trail...)
	buf = append(buf, tail...)

	rec := &recordingSampleWriter{}
	rem := flushCompleteNALUsCodec(buf, rec, time.Second/60, true)

	if len(rec.samples) != 2 {
		t.Fatalf("expected 2 HEVC Access Units, got %d", len(rec.samples))
	}

	wantAU1 := append(append(append([]byte{}, vps...), sps...), pps...)
	wantAU1 = append(wantAU1, idr...)
	if !bytes.Equal(rec.samples[0], wantAU1) {
		t.Fatalf("unexpected AU1: got %x want %x", rec.samples[0], wantAU1)
	}
	if !bytes.Equal(rec.samples[1], trail) {
		t.Fatalf("unexpected AU2: got %x want %x", rec.samples[1], trail)
	}
	if !bytes.Equal(rem, tail) {
		t.Fatalf("unexpected remainder: got %x want %x", rem, tail)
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
		if encoderRank(name, pref, other) >= encoderRank(other, pref, other) {
			t.Errorf("preference ignored: %s", pref)
		}
		if encoderRank(name, "auto", name) >= encoderRank(other, "auto", name) {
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
