//go:build windows

package capture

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

	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/hostagent/winservice"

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

func RotationDegrees(orientation uint32) int {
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
	graphicsCaptureFilters sync.Map // FFmpeg path -> encode.GraphicsCaptureOptions
)

func stableCaptureOutput(ctx context.Context) (Output, error) {
	for desktop(ctx).Transitioning() {
		select {
		case <-ctx.Done():
			return Output{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return findOutput(ctx, OptionsFrom(ctx).Display, nil)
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

func windowsGraphicsCaptureDesktop(ctx context.Context) bool {
	desk := winservice.ActiveInputDesktopName()
	return desk == "" || strings.EqualFold(desk, "Default")
}

func canWarmWindowsOutput(d Output, fps int, encoder, desktop string) bool {
	return fps > 1 && d.ID != 0 && d.monitor != 0 && d.Width > 0 && d.Height > 0 &&
		!strings.Contains(encoder, "hwdownload") && strings.EqualFold(desktop, "Default")
}

// A virtual monitor can disappear or be replaced while a second process
// is opening. Verify the actual output (including HMONITOR, device name,
// adapter and geometry) before letting its first frame reach the viewer.
func windowsWarmPolicy(ctx context.Context, d Output, fps int, encoder string) *cliWarmPolicy {
	if !canWarmWindowsOutput(d, fps, encoder, winservice.ActiveInputDesktopName()) {
		return nil
	}
	return &cliWarmPolicy{
		admit: func(context.Context) bool {
			return !desktop(ctx).Transitioning() && strings.EqualFold(winservice.ActiveInputDesktopName(), "Default")
		},
		validate: func() bool {
			if desktop(ctx).Transitioning() || ctx.Err() != nil {
				return false
			}
			current, err := findOutput(ctx, OptionsFrom(ctx).Display, nil)
			return err == nil && reflect.DeepEqual(current, d) && !desktop(ctx).Transitioning() &&
				strings.EqualFold(winservice.ActiveInputDesktopName(), "Default")
		},
	}
}

func tryWindowsVirtualCapture(ctx context.Context, track SampleWriter, fps, bitrateKbps int) {
	d, err := stableCaptureOutput(ctx)
	if err != nil || !d.IsVirtual {
		return
	}
	switch {
	case !windowsGraphicsCaptureDesktop(ctx):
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
	if err != nil || !options.Supported {
		if ctx.Err() == nil {
			log.Printf("[capture] display=%d: gfxcapture unavailable in %q (required options present=%v, probe error=%v); DXGI may include a composited cursor",
				d.ID, path, options.Supported, err)
		}
		return
	}
	// DXGI can return a cursor already composited into the virtual output.
	// Windows Graphics Capture applies the per-session cursor setting at source.
	grab := encode.GraphicsCaptureSource(d.monitor, fps, OptionsFrom(ctx).RemoteCursor, options.DupFrames)
	if err := runWindowsFFmpegOutput(ctx, track, fps, bitrateKbps, path, d, grab); err != nil && ctx.Err() == nil {
		log.Printf("[capture] display=%d: gfxcapture stopped, falling back to DXGI: %v", d.ID, err)
	}
}

func probeWindowsGraphicsCapture(ctx context.Context, path string) (encode.GraphicsCaptureOptions, error) {
	if cached, ok := graphicsCaptureFilters.Load(path); ok {
		return cached.(encode.GraphicsCaptureOptions), nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "-hide_banner", "-h", "filter=gfxcapture")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return encode.GraphicsCaptureOptions{}, err
	}
	options := encode.ParseGraphicsCaptureOptions(string(out))
	graphicsCaptureFilters.Store(path, options)
	return options, nil
}

func runWindowsFFmpegOutput(ctx context.Context, track SampleWriter, fps, bitrateKbps int, ffmpegPath string, d Output, graphicsSource string) error {
	preferHEVC := false
	if cw, ok := track.(CodecAwareSampleWriter); ok && cw.PreferHEVC() {
		preferHEVC = true
	}
	_, locked := track.(fixedCodecWriter)

	var lastErr error
	ctrl := OptionsFrom(ctx)
	graphicsCapture := graphicsSource != ""
	source := "ddagrab"
	rotation := d.rotation
	var candidates []encode.Candidate
	if graphicsCapture {
		source = "gfxcapture"
		// Windows Graphics Capture already returns the monitor's oriented image.
		rotation = 0
		candidates = encode.WindowsCandidates(fps, bitrateKbps, preferHEVC, ctrl.AV1, ctrl.Chroma444, d.adapter, graphicsSource)
	} else {
		candidates = encode.DXGICandidates(fps, bitrateKbps, preferHEVC, ctrl.AV1, ctrl.RemoteCursor, ctrl.Chroma444, d.adapter, d.index)
	}
	log.Printf("[capture] display=%d adapter=%d output=%d desktop=(%d,%d) size=%dx%d rotation=%d source=%s remote_cursor=%v",
		d.ID, d.adapter, d.index, d.Left, d.Top, d.Width, d.Height, d.rotation, source, ctrl.RemoteCursor)
	cacheKey := fmt.Sprintf("%s,adapter=%d,hevc=%v,av1=%v,c444=%v", source, d.adapter, preferHEVC, ctrl.AV1, ctrl.Chroma444)
	cacheKey += ",encoder=" + ctrl.Encoder
	cached, _ := workingEncoders.Load(cacheKey)
	last, _ := cached.(string)
	preference := ctrl.Encoder
	sort.SliceStable(candidates, func(i, j int) bool {
		if ctrl.Chroma444 {
			wantI, wantJ := strings.HasSuffix(candidates[i].Name, "_444"), strings.HasSuffix(candidates[j].Name, "_444")
			if wantI != wantJ {
				return wantI
			}
		}
		return encode.Rank(candidates[i].Name, preference, last) < encode.Rank(candidates[j].Name, preference, last)
	})
	if !preferHEVC && !ctrl.AV1 && !ctrl.Chroma444 && d.vendor == 0x1002 &&
		(preference == "" || preference == "auto" || preference == "amf") {
		if !graphicsCapture && (rotation == 90 || rotation == 270) {
			candidates = encode.PrioritizeAMDReadback(candidates)
		}
		// Opt in until limited-range BT.709 has passed end-to-end color checks.
		if os.Getenv("XDESK_AMD_VPP") == "1" && windowsGraphicsCaptureDesktop(ctx) {
			candidates = encode.WithAMDVideoProcessor(candidates)
		}
	}
	probeStarted := time.Now()
	for _, cand := range candidates {
		if cand.AV1 != ctrl.AV1 || locked && cand.HEVC != preferHEVC {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failureKey string
		if cand.AV1 {
			if ctrl.AutoAV1 && !encode.FastAV1Candidate(cand.Name, ctrl.Encoder, d.vendor) {
				continue
			}
			failureKey = fmt.Sprintf("%s|%s|%x|%dx%d@%d|%s|%t", ffmpegPath, cacheKey, d.vendor, d.Width, d.Height, fps, cand.Name, ctrl.AutoAV1)
			if encode.FailedAV1.Skip(failureKey, time.Now()) {
				continue
			}
		}
		if graphicsCapture && time.Since(probeStarted) >= 6*time.Second {
			break
		}
		warm := windowsWarmPolicy(ctx, d, fps, cand.Name)
		err := refreshableCLI(ctx, bitrateKbps, warm, func(child context.Context, bitrateKbps int) error {
			current, err := stableCaptureOutput(child)
			if err != nil || !reflect.DeepEqual(current, d) {
				log.Printf("[capture] refreshing display output: previous=%+v current=%+v err=%v", d, current, err)
				return errOutputChanged
			}
			if (graphicsCapture || warm != nil) && !windowsGraphicsCaptureDesktop(ctx) {
				return errOutputChanged
			}
			active := cand
			active.Args = encode.RateArgs(cand.Args, bitrateKbps)
			return runWindowsFFmpegCandidate(child, ffmpegPath, active, track, fps, bitrateKbps, rotation, cacheKey)
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == errOutputChanged {
			return err
		}
		if cand.AV1 && errors.Is(err, errEncoderStartup) {
			encode.FailedAV1.Remember(failureKey, time.Now())
		}
		lastErr = err
		log.Printf("[capture] ffmpeg candidate %s failed: %v", cand.Name, err)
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
	cand encode.Candidate,
	track SampleWriter,
	fps, bitrateKbps, rotation int,
	cacheKey string,
) error {
	candCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var stdout, stderr io.ReadCloser
	var waitProc func()
	var err error
	desk := winservice.ActiveInputDesktopName()
	if observer, _ := ctx.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver); observer != nil && observer.ready != nil &&
		(desktop(ctx).Transitioning() || !strings.EqualFold(desk, "Default")) {
		return errOutputChanged
	}
	if winservice.WorkerMode() && desk != "" {
		log.Printf("[capture] launching ffmpeg (%s) on winsta0\\%s", cand.Name, desk)
		stdout, stderr, waitProc, err = winservice.StartProcessOnDesktop(candCtx, ffmpegPath, cand.Args, desk)
		if err != nil {
			return err
		}
	} else {
		cmd := exec.CommandContext(candCtx, ffmpegPath, cand.Args...)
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

	stats := bufio.NewReader(stderr)
	read := func() ([]byte, error) { return encode.ReadVideoPacket(stats, stdout) }
	if cand.AV1 {
		// IVF carries post-mux packet lengths on stdout. Drain diagnostics
		// separately so a verbose driver cannot block the video pipe.
		go func() { _, _ = io.Copy(io.Discard, stderr) }()
		ivf := newAV1IVFReader(ctx)
		read = func() ([]byte, error) { return ivf.read(stdout) }
	}
	// Stop candidates that cannot produce a first frame. Canceling the process
	// also releases either blocked pipe read.
	wait := 3 * time.Second
	if cand.AV1 && OptionsFrom(ctx).AutoAV1 {
		wait = encode.AutoAV1StartTimeout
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

	codec := H264
	if cand.AV1 {
		codec = AV1
	} else if cand.HEVC {
		codec = HEVC
	}
	if cw, ok := track.(CodecAwareSampleWriter); ok {
		if cn, ok2 := track.(interface{ SetActiveCodecName(string) }); ok2 {
			cn.SetActiveCodecName(codec)
		} else {
			cw.SetActiveCodec(cand.HEVC)
		}
	}
	workingEncoders.Store(cacheKey, cand.Name)
	track = ObserveCLI(ctx, track, "FFmpeg("+cand.Name+")", fps, bitrateKbps, rotation, codec)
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
