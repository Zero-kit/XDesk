package hostagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestCLIIndependentHandover(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var cap atomic.Int32
	cap.Store(6000)
	rates := make(chan int, 1)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: rates, ceiling: func() int { return int(cap.Load()) }})
	var applied []int
	ctx = context.WithValue(ctx, captureCallbackKey{}, func(s captureState) { applied = append(applied, s.Bitrate) })
	w := new(recordingSampleWriter)
	sentDelta, gotDelta := make(chan struct{}), make(chan struct{})
	key := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x80}
	delta := []byte{0, 0, 1, 0x41, 0x80}
	var late atomic.Bool
	err := refreshableCLI(ctx, 6000, &cliWarmPolicy{}, func(child context.Context, kbps int) error {
		out := observeCLICapture(child, w, "FFmpeg", 120, kbps, 0, codecH264)
		write := func(data []byte, id byte) error {
			return out.WriteSample(media.Sample{Data: append(data[:len(data):len(data)], id)})
		}
		if kbps == 6000 {
			if err := write(key, 1); err != nil {
				return err
			}
			cap.Store(4500)
			rates <- 4500
			select {
			case <-sentDelta:
			case <-child.Done():
				return child.Err()
			}
			if err := write(delta, 2); err != nil {
				return err
			}
			close(gotDelta)
			<-child.Done()
			late.Store(errors.Is(write(delta, 4), context.Canceled))
			return child.Err()
		}
		if err := write(delta, 9); err != nil {
			return err
		}
		close(sentDelta)
		select {
		case <-gotDelta:
		case <-child.Done():
			return child.Err()
		}
		return write(key, 3)
	})
	var delivered []byte
	for _, data := range w.samples {
		delivered = append(delivered, data[len(data)-1])
	}
	if err != nil || !slices.Equal(delivered, []byte{1, 2, 3}) || !slices.Equal(applied, []int{6000, 4500}) || !late.Load() {
		t.Fatalf("delivery=%v, applied=%v, late blocked=%t, error=%v", delivered, applied, late.Load(), err)
	}
}

func TestCLIRejectedWarmupRetainsLiveProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var ceiling atomic.Int32
	ceiling.Store(4500)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{ceiling: func() int { return int(ceiling.Load()) }})
	var lock sync.Mutex
	p := launchCLI(ctx, 6000, time.Time{}, &lock, false, func(c context.Context, _ int) error {
		<-c.Done()
		return c.Err()
	})
	defer p.stop()
	for _, broken := range []bool{true, false} {
		next, failed := p.warmReplacement(ctx, 4500, &cliWarmPolicy{}, func(c context.Context, rate int) error {
			if broken {
				return errors.New("no second session")
			}
			ceiling.Store(6000)
			// This candidate is decodable, but its rate is already stale.
			w := observeCLICapture(c, new(recordingSampleWriter), "FFmpeg", 120, rate, 0, codecAV1)
			return w.WriteSample(media.Sample{Data: av1Sample})
		})
		if next != nil || failed != broken || cliWarmBusy.Load() {
			t.Fatal("bad warmup result", next, failed)
		}
		select {
		case <-p.done:
			t.Fatal("retired a healthy encoder")
		default:
		}
	}
}

// A synthetic source exercises the actual FFmpeg pipe, framing and process
// cancellation without requiring a GPU or reading the user's desktop.
func TestCLIRealFFmpegHandover(t *testing.T) {
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG to test CLI retuning")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var cap atomic.Int32
	cap.Store(2000)
	rates := make(chan int, 1)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: rates, ceiling: func() int { return int(cap.Load()) }})
	out := new(recordingSampleWriter)
	changed := 0
	ctx = context.WithValue(ctx, captureCallbackKey{}, func(s captureState) {
		if s.Bitrate == 1400 {
			changed = len(out.samples)
			cancel()
		}
	})
	err := refreshableCLI(ctx, 2000, &cliWarmPolicy{}, func(c context.Context, kbps int) error {
		w := observeCLICapture(c, out, "FFmpeg", 60, kbps, 0, codecH264)
		if kbps == 2000 {
			w = &confirmedWriter{SampleWriter: w, confirm: func([]byte) {
				cap.Store(1400)
				rates <- 1400
			}}
		} else if c.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver).ready == nil {
			return errors.New("unexpected serial reopen")
		}
		args := []string{"-nostdin", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=60", "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-pix_fmt", "yuv420p", "-b:v", fmt.Sprintf("%dk", kbps), "-g", "60", "-bf", "0", "-threads", "1"}
		return streamFFmpegH264(c, bin, args, w, 60)
	})
	if !errors.Is(err, context.Canceled) || changed < 2 || len(out.samples) != changed || !decoderReady(out.samples[changed-1], false) {
		t.Fatalf("frames=%d, transition=%d, error=%v", len(out.samples), changed, err)
	}
	t.Logf("delivered %d original frames before the new encoder's independent keyframe", changed-1)
}

func TestCLIWarmEligibilityAndRefresh(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	meter := &captureCounters{}
	ps := &peerSession{}
	ctx = context.WithValue(ctx, captureCounterKey{}, meter)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{peer: ps})
	if !canWarmCLI(ctx) {
		t.Fatal("refused idle encoder")
	}
	ps.probing.Store(true)
	if canWarmCLI(ctx) {
		t.Fatal("extra process on an unselected route")
	}
	ps.probing.Store(false)
	ps.standby.Store(true)
	if canWarmCLI(ctx) {
		t.Fatal("extra process on a standby route")
	}
	var inactive cliProcess
	if next, failed := inactive.warmReplacement(ctx, 3000, &cliWarmPolicy{}, func(context.Context, int) error {
		t.Error("started a candidate after switching to standby during admission")
		return nil
	}); next != nil || failed {
		t.Fatal("standby is not a failed capability probe")
	}
	ps.standby.Store(false)
	now := time.Now()
	meter.av1SlowAt.Store(now.UnixMilli())
	if canWarmCLI(ctx) {
		t.Fatal("extra process during encoder overload")
	}

	// A failed candidate leaves the original CLI responsible for any
	// refresh it owed when the rate timer fired.
	owed := now.Add(-500 * time.Millisecond)
	active := &cliProcess{kbps: 6000, pendingRefresh: owed}
	active.frames.times = ffmpegFrameTimes{first: now.Add(-5 * time.Second), latest: now.Add(-2 * time.Second)}
	got, rate, err := waitForFFmpegUpdate(ctx, active, now)
	if err != nil || got != owed || rate != 0 {
		t.Fatalf("lost refresh, time=%s rate=%d err=%v", got, rate, err)
	}
}

func TestCLIRecheckBeforeSwitch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var output sync.Mutex
	p := launchCLI(ctx, 6000, time.Time{}, &output, false, func(c context.Context, _ int) error {
		<-c.Done()
		return c.Err()
	})
	defer p.stop()
	w := new(recordingSampleWriter)
	checked := false
	policy := &cliWarmPolicy{validate: func() bool {
		checked = true // the original virtual output was removed during preheat
		return false
	}}
	next, failed := p.warmReplacement(ctx, 4500, policy, func(c context.Context, kbps int) error {
		return observeCLICapture(c, w, "FFmpeg", 120, kbps, 0, codecAV1).WriteSample(media.Sample{Data: av1Sample})
	})
	if !checked || next != nil || failed || len(w.samples) != 0 {
		t.Fatal("candidate escaped an invalidated display")
	}
	select {
	case <-p.done:
		t.Fatal("canceled live process on superseded candidate")
	default:
	}
}

func TestCLIRepeatedRequestWarmsAtSameRate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	requests := make(chan struct{}, 2)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{refresh: requests})
	var attempts atomic.Int32
	out := new(recordingSampleWriter)
	begin := time.Now()
	err := refreshableCLI(ctx, 3000, &cliWarmPolicy{}, func(child context.Context, kbps int) error {
		f := child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver)
		if attempts.Add(1) == 1 {
			f.observe(false)
			requests <- struct{}{}
			requests <- struct{}{}
			<-child.Done()
			return child.Err()
		}
		if f.ready == nil || kbps != 3000 {
			return errors.New("expected same-rate warm replacement")
		}
		return observeCLICapture(child, out, "FFmpeg", 120, kbps, 0, codecAV1).WriteSample(media.Sample{Data: av1Sample})
	})
	if err != nil || len(out.samples) != 1 || attempts.Load() != 2 || time.Since(begin) >= ffmpegActiveWait {
		t.Fatalf("attempts=%d frames=%d duration=%s err=%v", attempts.Load(), len(out.samples), time.Since(begin), err)
	}
}

func TestCLILimitedHostFallsBackOnce(t *testing.T) {
	for _, admit := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow-second-session=%t", admit), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			rates := make(chan int, 1)
			var ceiling atomic.Int32
			ceiling.Store(6000)
			ctx = context.WithValue(ctx, captureControlKey{}, captureControl{
				bitrate: rates, ceiling: func() int { return int(ceiling.Load()) },
			})
			policy := &cliWarmPolicy{admit: func(context.Context) bool { return admit }}
			var attempts atomic.Int32
			stopped := make(chan struct{})
			err := refreshableCLI(ctx, 6000, policy, func(child context.Context, kbps int) error {
				f := child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver)
				attempts.Add(1)
				if kbps == 6000 {
					f.observe(true)
					ceiling.Store(3000)
					rates <- 3000
					<-child.Done()
					close(stopped)
					return child.Err()
				}
				if f.ready != nil {
					return errors.New("driver only permits one session")
				}
				select {
				case <-stopped:
				default:
					return errors.New("serial replacement overlapped old capture")
				}
				if kbps != 3000 {
					return fmt.Errorf("unexpected rate %d", kbps)
				}
				return nil
			})
			want := int32(2)
			if admit {
				want++
			}
			if err != nil || attempts.Load() != want || cliWarmBusy.Load() {
				t.Fatalf("attempts=%d want=%d err=%v", attempts.Load(), want, err)
			}
		})
	}
}

func TestCLISerialRestartKeepsRequestedBitrate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	rates := make(chan int, 1)
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: rates})
	opened := make(chan int, 3)
	done := make(chan error, 1)
	go func() {
		done <- refreshableCLI(ctx, 6000, nil, func(child context.Context, kbps int) error {
			opened <- kbps
			<-child.Done()
			return child.Err()
		})
	}()
	for _, want := range []int{6000, 3000} {
		select {
		case got := <-opened:
			if got != want {
				t.Fatalf("encoder opened at %d kbps, want %d", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("encoder did not open at %d kbps", want)
		}
		if want == 6000 {
			rates <- 3000
		}
	}
	cancel()
	<-done
}
