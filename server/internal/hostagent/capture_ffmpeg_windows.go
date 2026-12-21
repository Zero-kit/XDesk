//go:build windows

package hostagent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func findWindowsFFmpeg() string {
	if env := strings.TrimSpace(os.Getenv("XDESK_FFMPEG_PATH")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, cand := range []string{
			filepath.Join(dir, "ffmpeg.exe"),
			filepath.Join(dir, "resources", "ffmpeg.exe"),
		} {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

func rotationDegreesForDisplayOrientation(orientation uint32) int {
	switch orientation {
	case 1: // DMDO_90 (counter-clockwise 90 deg, e.g. handheld portrait panel in landscape-flipped)
		return 90
	case 2: // DMDO_180
		return 180
	case 3: // DMDO_270 (counter-clockwise 270 deg)
		return 270
	default:
		return 0
	}
}

// Remember only candidates that produced a complete frame in this process.
var (
	errOutputChanged = errors.New("display topology changed before encoder launch")
	workingEncoders  sync.Map // HEVC preference -> successful candidate name
)

func stableCaptureOutput(ctx context.Context) (winOutput, error) {
	for displayTransition.Load() {
		select {
		case <-ctx.Done():
			return winOutput{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return findOutput(controls(ctx).display, nil)
}

func runWindowsFFmpegHardware(ctx context.Context, track SampleWriter, fps, bitrateKbps int) error {
	ffmpegPath := findWindowsFFmpeg()
	if ffmpegPath == "" {
		return errors.New("ffmpeg.exe not found")
	}

	preferHEVC := false
	if cw, ok := track.(CodecAwareSampleWriter); ok && cw.PreferHEVC() {
		preferHEVC = true
	}
	preferAV1, _ := ctx.Value(preferAV1Key{}).(bool)

	var lastErr error
	d, err := stableCaptureOutput(ctx)
	if err != nil {
		return err
	}
	log.Printf("[capture] display=%d adapter=%d output=%d desktop=(%d,%d) size=%dx%d rotation=%d", d.ID, d.adapter, d.index, d.left, d.top, d.Width, d.Height, d.rotation)
	ctrl := controls(ctx)
	candidates := windowsCandidatesForOutputChroma(fps, bitrateKbps, preferHEVC, preferAV1, ctrl.remoteCursor, ctrl.chroma444, d.adapter, d.index)
	cacheKey := fmt.Sprintf("hevc=%v,av1=%v,c444=%v", preferHEVC, preferAV1, ctrl.chroma444)
	cached, _ := workingEncoders.Load(cacheKey)
	last, _ := cached.(string)
	preference := os.Getenv("XDESK_ENCODER")
	sort.SliceStable(candidates, func(i, j int) bool {
		return encoderRank(candidates[i].name, preference, last) < encoderRank(candidates[j].name, preference, last)
	})
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := refreshableFFmpeg(ctx, func(child context.Context) error {
			current, err := stableCaptureOutput(child)
			if err != nil || !reflect.DeepEqual(current, d) {
				log.Printf("[capture] refreshing display output: previous=%+v current=%+v err=%v", d, current, err)
				return errOutputChanged
			}
			return runWindowsFFmpegCandidate(child, ffmpegPath, cand, track, fps, bitrateKbps, d.rotation)
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == errOutputChanged {
			return err
		}
		lastErr = err
		log.Printf("[capture] ffmpeg candidate %s failed: %v", cand.name, err)
		// If a working candidate stopped mid-stream (e.g. UAC desktop switch), return immediately
		// so the outer loop re-runs the preferred encoder on the newly active desktop instead of
		// wasting seconds probing incompatible vendor encoders.
		if err != nil && strings.Contains(err.Error(), "video stream ended") {
			return err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no ffmpeg hardware pipeline succeeded")
	}
	return lastErr
}

func runWindowsFFmpegCandidate(
	ctx context.Context,
	ffmpegPath string,
	cand ffmpegHWCandidate,
	track SampleWriter,
	fps, bitrateKbps, rotation int,
) error {
	candCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var stdout, stderr io.ReadCloser
	var waitProc func()
	var err error
	if desk := activeInputDesktopName(); desk != "" {
		log.Printf("[capture] launching ffmpeg (%s) on winsta0\\%s", cand.name, desk)
		stdout, stderr, waitProc, err = startProcessOnDesktop(candCtx, ffmpegPath, cand.args, desk)
		if err != nil {
			return err
		}
	} else {
		cmd := exec.CommandContext(candCtx, ffmpegPath, cand.args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		stdout, err = cmd.StdoutPipe()
		if err != nil {
			return err
		}
		stderr, err = cmd.StderrPipe()
		if err != nil {
			return err
		}
		if err = cmd.Start(); err != nil {
			return err
		}
		waitProc = func() { cancel(); _ = cmd.Wait() }
	}
	defer func() { cancel(); waitProc() }()

	stats := bufio.NewScanner(stderr)
	// Stop candidates that cannot produce a first frame. Canceling the process
	// also releases either blocked pipe read.
	timeout := time.AfterFunc(3*time.Second, cancel)
	data, err := readVideoPacket(stats, stdout)
	if !timeout.Stop() {
		return errors.New("GPU encoder startup timed out")
	}
	if err != nil {
		return fmt.Errorf("no initial video packet: %w", err)
	}
	preferAV1, _ := ctx.Value(preferAV1Key{}).(bool)
	preferHEVC := false
	if cw, ok := track.(CodecAwareSampleWriter); ok {
		preferHEVC = cw.PreferHEVC()
		if cn, ok2 := track.(interface{ SetActiveCodecName(string) }); ok2 {
			if cand.isAV1 {
				cn.SetActiveCodecName(codecAV1)
			} else if cand.isHEVC {
				cn.SetActiveCodecName(codecHEVC)
			} else {
				cn.SetActiveCodecName(codecH264)
			}
		} else {
			cw.SetActiveCodec(cand.isHEVC)
		}
	}
	workingEncoders.Store(fmt.Sprintf("hevc=%v,av1=%v,c444=%v", preferHEVC, preferAV1, controls(ctx).chroma444), cand.name)
	track = observeCapture(ctx, track, "FFmpeg("+cand.name+")", fps, bitrateKbps, rotation)
	duration := time.Second / time.Duration(fps)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := track.WriteSample(media.Sample{Data: data, Duration: duration}); err != nil {
			return err
		}
		data, err = readVideoPacket(stats, stdout)
		if err != nil {
			return fmt.Errorf("video stream ended: %w", err)
		}
	}
}
