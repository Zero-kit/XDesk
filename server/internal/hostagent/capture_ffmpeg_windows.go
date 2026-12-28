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
	"golang.org/x/sys/windows"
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

var (
	errOutputChanged       = errors.New("display topology changed before encoder launch")
	workingEncoders        sync.Map // capture source and codec preferences -> candidate that produced a frame
	graphicsCaptureFilters sync.Map // FFmpeg path -> graphicsCaptureOptions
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
	d, err := stableCaptureOutput(ctx)
	if err != nil {
		return err
	}
	return runWindowsFFmpegOutput(ctx, track, fps, bitrateKbps, ffmpegPath, d, "")
}

func windowsGraphicsCaptureDesktop() bool {
	desk := activeInputDesktopName()
	return desk == "" || strings.EqualFold(desk, "Default")
}

func canWarmWindowsOutput(d winOutput, fps int, encoder, desktop string) bool {
	return fps > 1 && d.ID != 0 && d.monitor != 0 && d.Width > 0 && d.Height > 0 &&
		!strings.Contains(encoder, "hwdownload") && strings.EqualFold(desktop, "Default")
}

// A virtual monitor can disappear or be replaced while a second process
// is opening. Verify the actual output (including HMONITOR, device name,
// adapter and geometry) before letting its first frame reach the viewer.
func windowsWarmPolicy(ctx context.Context, d winOutput, fps int, encoder string) *cliWarmPolicy {
	if !canWarmWindowsOutput(d, fps, encoder, activeInputDesktopName()) {
		return nil
	}
	return &cliWarmPolicy{
		admit: func(context.Context) bool {
			return !displayTransition.Load() && strings.EqualFold(activeInputDesktopName(), "Default")
		},
		validate: func() bool {
			if displayTransition.Load() || ctx.Err() != nil {
				return false
			}
			current, err := findOutput(controls(ctx).display, nil)
			return err == nil && reflect.DeepEqual(current, d) && !displayTransition.Load() &&
				strings.EqualFold(activeInputDesktopName(), "Default")
		},
	}
}

func tryWindowsVirtualCapture(ctx context.Context, track SampleWriter, fps, bitrateKbps int) {
	d, err := stableCaptureOutput(ctx)
	if err != nil || !d.IsVirtual {
		return
	}
	switch {
	case !windowsGraphicsCaptureDesktop():
		log.Printf("[capture] display=%d: gfxcapture skipped on secure desktop", d.ID)
		return
	case windows.RtlGetVersion().BuildNumber < 19041:
		log.Printf("[capture] display=%d: gfxcapture requires Windows build 19041 or newer", d.ID)
		return
	case d.monitor == 0:
		log.Printf("[capture] display=%d: gfxcapture skipped because DXGI did not report a monitor handle", d.ID)
		return
	}
	path := findWindowsFFmpeg()
	if path == "" {
		log.Printf("[capture] display=%d: gfxcapture unavailable because ffmpeg.exe was not found", d.ID)
		return
	}
	options, err := probeWindowsGraphicsCapture(ctx, path)
	if err != nil || !options.supported {
		if ctx.Err() == nil {
			log.Printf("[capture] display=%d: gfxcapture unavailable in %q (required options present=%v, probe error=%v); DXGI may include a composited cursor",
				d.ID, path, options.supported, err)
		}
		return
	}
	// DXGI can return a cursor already composited into the virtual output.
	// Windows Graphics Capture applies the per-session cursor setting at source.
	grab := windowsGraphicsCaptureSource(d.monitor, fps, controls(ctx).remoteCursor, options.dupFrames)
	if err := runWindowsFFmpegOutput(ctx, track, fps, bitrateKbps, path, d, grab); err != nil && ctx.Err() == nil {
		log.Printf("[capture] display=%d: gfxcapture stopped, falling back to DXGI: %v", d.ID, err)
	}
}

func probeWindowsGraphicsCapture(ctx context.Context, path string) (graphicsCaptureOptions, error) {
	if cached, ok := graphicsCaptureFilters.Load(path); ok {
		return cached.(graphicsCaptureOptions), nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "-hide_banner", "-h", "filter=gfxcapture")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return graphicsCaptureOptions{}, err
	}
	options := parseGraphicsCaptureOptions(string(out))
	graphicsCaptureFilters.Store(path, options)
	return options, nil
}

func runWindowsFFmpegOutput(ctx context.Context, track SampleWriter, fps, bitrateKbps int, ffmpegPath string, d winOutput, graphicsSource string) error {
	preferHEVC := false
	if cw, ok := track.(CodecAwareSampleWriter); ok && cw.PreferHEVC() {
		preferHEVC = true
	}
	_, locked := track.(*rtcWriter)

	var lastErr error
	ctrl := controls(ctx)
	graphicsCapture := graphicsSource != ""
	source := "ddagrab"
	rotation := d.rotation
	var candidates []ffmpegHWCandidate
	if graphicsCapture {
		source = "gfxcapture"
		// Windows Graphics Capture already returns the monitor's oriented image.
		rotation = 0
		candidates = windowsCaptureCandidates(fps, bitrateKbps, preferHEVC, ctrl.av1, ctrl.chroma444, d.adapter, graphicsSource)
	} else {
		candidates = windowsDXGICandidates(fps, bitrateKbps, preferHEVC, ctrl.av1, ctrl.remoteCursor, ctrl.chroma444, d.adapter, d.index)
	}
	log.Printf("[capture] display=%d adapter=%d output=%d desktop=(%d,%d) size=%dx%d rotation=%d source=%s remote_cursor=%v",
		d.ID, d.adapter, d.index, d.left, d.top, d.Width, d.Height, d.rotation, source, ctrl.remoteCursor)
	cacheKey := fmt.Sprintf("%s,adapter=%d,hevc=%v,av1=%v,c444=%v", source, d.adapter, preferHEVC, ctrl.av1, ctrl.chroma444)
	cacheKey += ",encoder=" + ctrl.encoder
	cached, _ := workingEncoders.Load(cacheKey)
	last, _ := cached.(string)
	preference := ctrl.encoder
	sort.SliceStable(candidates, func(i, j int) bool {
		if ctrl.chroma444 {
			wantI, wantJ := strings.HasSuffix(candidates[i].name, "_444"), strings.HasSuffix(candidates[j].name, "_444")
			if wantI != wantJ {
				return wantI
			}
		}
		return encoderRank(candidates[i].name, preference, last) < encoderRank(candidates[j].name, preference, last)
	})
	probeStarted := time.Now()
	for _, cand := range candidates {
		if cand.isAV1 != ctrl.av1 || locked && cand.isHEVC != preferHEVC {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failureKey string
		if cand.isAV1 {
			if ctrl.autoAV1 && !fastAV1Candidate(cand.name, ctrl.encoder, d.vendor) {
				continue
			}
			failureKey = fmt.Sprintf("%s|%s|%x|%dx%d@%d|%s|%t", ffmpegPath, cacheKey, d.vendor, d.Width, d.Height, fps, cand.name, ctrl.autoAV1)
			if failedAV1.skip(failureKey, time.Now()) {
				continue
			}
		}
		if graphicsCapture && time.Since(probeStarted) >= 6*time.Second {
			break
		}
		warm := windowsWarmPolicy(ctx, d, fps, cand.name)
		err := refreshableCLI(ctx, bitrateKbps, warm, func(child context.Context, bitrateKbps int) error {
			current, err := stableCaptureOutput(child)
			if err != nil || !reflect.DeepEqual(current, d) {
				log.Printf("[capture] refreshing display output: previous=%+v current=%+v err=%v", d, current, err)
				return errOutputChanged
			}
			if (graphicsCapture || warm != nil) && !windowsGraphicsCaptureDesktop() {
				return errOutputChanged
			}
			active := cand
			active.args = ffmpegRateArgs(cand.args, bitrateKbps)
			return runWindowsFFmpegCandidate(child, ffmpegPath, active, track, fps, bitrateKbps, rotation, cacheKey)
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == errOutputChanged {
			return err
		}
		if cand.isAV1 && errors.Is(err, errEncoderStartup) {
			failedAV1.remember(failureKey, time.Now())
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

var errEncoderStartup = errors.New("GPU encoder failed before its first frame")

func runWindowsFFmpegCandidate(
	ctx context.Context,
	ffmpegPath string,
	cand ffmpegHWCandidate,
	track SampleWriter,
	fps, bitrateKbps, rotation int,
	cacheKey string,
) error {
	candCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var stdout, stderr io.ReadCloser
	var waitProc func()
	var err error
	desk := activeInputDesktopName()
	if observer, _ := ctx.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver); observer != nil && observer.ready != nil &&
		(displayTransition.Load() || !strings.EqualFold(desk, "Default")) {
		return errOutputChanged
	}
	if serviceWorkerMode.Load() && desk != "" {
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
	read := func() ([]byte, error) { return readVideoPacket(stats, stdout) }
	if cand.isAV1 {
		// IVF carries post-mux packet lengths on stdout. Drain diagnostics
		// separately so a verbose driver cannot block the video pipe.
		go func() { _, _ = io.Copy(io.Discard, stderr) }()
		ivf := newAV1IVFReader(ctx)
		read = func() ([]byte, error) { return ivf.read(stdout) }
	}
	// Stop candidates that cannot produce a first frame. Canceling the process
	// also releases either blocked pipe read.
	wait := 3 * time.Second
	if cand.isAV1 && controls(ctx).autoAV1 {
		wait = autoAV1StartTimeout
	}
	timeout := time.AfterFunc(wait, cancel)
	data, err := read()
	if !timeout.Stop() {
		if err != nil {
			return fmt.Errorf("%w: timeout: %w", errEncoderStartup, err)
		}
		return fmt.Errorf("%w: timeout", errEncoderStartup)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errEncoderStartup, err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	codec := codecH264
	if cand.isAV1 {
		codec = codecAV1
	} else if cand.isHEVC {
		codec = codecHEVC
	}
	if cw, ok := track.(CodecAwareSampleWriter); ok {
		if cn, ok2 := track.(interface{ SetActiveCodecName(string) }); ok2 {
			cn.SetActiveCodecName(codec)
		} else {
			cw.SetActiveCodec(cand.isHEVC)
		}
	}
	workingEncoders.Store(cacheKey, cand.name)
	track = observeCLICapture(ctx, track, "FFmpeg("+cand.name+")", fps, bitrateKbps, rotation, codec)
	duration := time.Second / time.Duration(fps)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := track.WriteSample(media.Sample{Data: data, Duration: duration}); err != nil {
			return err
		}
		data, err = read()
		if err != nil {
			return fmt.Errorf("video stream ended: %w", err)
		}
	}
}
