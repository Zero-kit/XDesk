package hostagent

import (
	"context"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestFFmpegRefreshDeadline(t *testing.T) {
	now := time.Unix(5, 0)
	first := now.Add(-time.Second)
	recent := now.Add(-20 * time.Millisecond)
	quiet := now.Add(-400 * time.Millisecond)
	for _, tc := range []struct {
		name      string
		times     ffmpegFrameTimes
		restarted bool
		want      time.Time
	}{
		{"starting", ffmpegFrameTimes{}, false, time.Time{}},
		{"active screen", ffmpegFrameTimes{first: first, latest: recent}, false, now.Add(1400 * time.Millisecond)},
		{"idle screen", ffmpegFrameTimes{first: first, latest: quiet}, false, now.Add(250 * time.Millisecond)},
		{"idle screen resumes", ffmpegFrameTimes{first: first, latest: now.Add(10 * time.Millisecond)}, false, now.Add(1400 * time.Millisecond)},
		{"recent keyframe", ffmpegFrameTimes{first: first, latest: recent, keyframe: recent}, false, time.Time{}},
		{"natural keyframe after request", ffmpegFrameTimes{first: first, latest: now, keyframe: now.Add(time.Second)}, false, time.Time{}},
		{"restart cooldown", ffmpegFrameTimes{first: first, latest: quiet}, true, first.Add(2 * time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.times.refreshDeadline(now, tc.restarted, false); !got.Equal(tc.want) {
				t.Fatalf("deadline = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCLICaptureObservesDecodableKeyframes(t *testing.T) {
	h264IDR := []byte{0, 0, 1, 0x65, 0x80}
	h264 := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x80}
	hevcIDR := []byte{0, 0, 1, 0x26, 1, 0x80}
	hevc := []byte{0, 0, 1, 0x40, 1, 0, 0, 1, 0x42, 1, 0, 0, 1, 0x44, 1, 0, 0, 1, 0x26, 1, 0x80}
	av1Sequence := []byte{0x0A, 0x02, 0, 0}
	av1Key := []byte{0x32, 0x02, 0, 0}
	av1 := append(append([]byte{}, av1Sequence...), av1Key...)
	for _, tc := range []struct {
		name, codec string
		data        []byte
		ready       bool
	}{
		{"H.264 bare IDR", codecH264, h264IDR, false},
		{"H.264 complete", codecH264, h264, true},
		{"HEVC bare IDR", codecHEVC, hevcIDR, false},
		{"HEVC complete", codecHEVC, hevc, true},
		{"AV1 sequence only", codecAV1, av1Sequence, false},
		{"AV1 frame only", codecAV1, av1Key, false},
		{"AV1 complete", codecAV1, av1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := &ffmpegFrameObserver{}
			ctx := context.WithValue(context.Background(), ffmpegRefreshKey{}, frames)
			w := observeCLICapture(ctx, &recordingSampleWriter{}, "test", 60, 8000, 0, tc.codec)
			if err := w.WriteSample(media.Sample{Data: tc.data}); err != nil {
				t.Fatal(err)
			}
			snapshot := frames.snapshot()
			if snapshot.first.IsZero() || (!snapshot.keyframe.IsZero()) != tc.ready {
				t.Fatalf("unexpected observation: %+v", snapshot)
			}
		})
	}
}

func TestFFmpegRefreshKeepsCandidateAfterNaturalKeyframe(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	requests := make(chan struct{})
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{refresh: requests})
	attempts := 0
	err := refreshableFFmpeg(ctx, 6000, func(child context.Context, bitrateKbps int) error {
		attempts++
		frames := child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver)
		frames.observe(false)
		select {
		case requests <- struct{}{}:
		case <-child.Done():
			return child.Err()
		}
		frames.observe(true)
		select {
		case <-time.After(ffmpegActiveWait + 100*time.Millisecond):
			return nil
		case <-child.Done():
			return child.Err()
		}
	})
	if err != nil || attempts != 1 {
		t.Fatalf("attempts = %d, err = %v", attempts, err)
	}
}

func TestFFmpegIdleRefreshCoalescesRequestsAcrossRestart(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	requests := make(chan struct{}, 1)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{refresh: requests})
	attempts := 0
	err := refreshableFFmpeg(ctx, 6000, func(child context.Context, bitrateKbps int) error {
		attempts++
		frames := child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver)
		if attempts == 1 {
			frames.observe(true)
			select {
			case <-time.After(ffmpegFrameActivity + 25*time.Millisecond):
			case <-child.Done():
				return child.Err()
			}
			requests <- struct{}{}
			<-child.Done()
			select {
			case requests <- struct{}{}: // Arrives while the old process is exiting.
			default:
			}
			return child.Err()
		}
		frames.observe(false)
		// A retry just after the new process emits its first sample.
		select {
		case requests <- struct{}{}:
		default:
		}
		select {
		case <-time.After(ffmpegActiveWait + 100*time.Millisecond):
			frames.observe(true)
			return nil
		case <-child.Done():
			return child.Err()
		}
	})
	if err != nil || attempts != 2 {
		t.Fatalf("attempts = %d, err = %v", attempts, err)
	}
}

// The controller updates the authoritative limit before the producer can
// send its notification. Simulate a change between scheduling and firing.
func TestCLIRechecksRateDirectionAtDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan struct{})
	reads := 0
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{ceiling: func() int {
		reads++
		if reads <= 2 {
			return 3000
		}
		if reads == 3 {
			close(done)
		}
		return 12000
	}})
	at, rate, err := waitForFFmpegUpdate(ctx, &cliProcess{kbps: 6000, done: done}, time.Time{})
	if err != nil || !at.IsZero() || rate != 0 || reads < 3 {
		t.Fatalf("unexpected immediate recovery at=%v rate=%d reads=%d err=%v", at, rate, reads, err)
	}
}
