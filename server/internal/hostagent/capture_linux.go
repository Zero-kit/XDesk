//go:build linux

package hostagent

import (
	"bufio"
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"xdesk/server/internal/product"
)

var (
	linuxEncMu   sync.Mutex
	linuxLastEnc string
)

type linuxCaptureCandidate struct {
	av1  bool
	name string
	args []string
}

func findDRMDevice(pattern string) string {
	nodes, _ := filepath.Glob(pattern)
	for _, node := range nodes {
		info, err := os.Stat(node)
		if err == nil && info.Mode()&os.ModeCharDevice != 0 &&
			unix.Faccessat(unix.AT_FDCWD, node, unix.R_OK|unix.W_OK, unix.AT_EACCESS) == nil {
			return node
		}
	}
	return ""
}

func linuxKMSDevice(drawMouse, chroma444, av1 bool) string {
	if !isLinuxWayland() || drawMouse || chroma444 || av1 {
		return ""
	}
	// A separate FFmpeg process cannot use the compositor's DRM master.
	// Check the effective capability instead of assuming UID 0 grants it.
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if unix.Capget(&hdr, &caps[0]) != nil || caps[0].Effective&(1<<unix.CAP_SYS_ADMIN) == 0 {
		return ""
	}
	return findDRMDevice("/dev/dri/card[0-9]*")
}

func buildLinuxCandidates(fps, bitrateKbps int, drawMouse, chroma444, av1 bool) []linuxCaptureCandidate {
	fpsStr := strconv.Itoa(fps)
	// At one background frame per second, avoid making every frame an IDR.
	gopStr := strconv.Itoa(max(15, fps))
	brStr := strconv.Itoa(bitrateKbps) + "k"
	bufStr := strconv.Itoa(bitrateKbps*2) + "k"
	mouseFlag := "0"
	if drawMouse {
		mouseFlag = "1"
	}
	disp := os.Getenv("DISPLAY")
	if disp == "" {
		disp = ":0.0"
	}

	vaapiDev := findDRMDevice("/dev/dri/renderD[0-9]*")
	var cands []linuxCaptureCandidate

	addX11 := func() {
		baseIn := []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
		}
		if av1 && !isLinuxWayland() {
			args := append(baseIn[:len(baseIn):len(baseIn)], "-vf", idleFilter(fps)+",format=nv12",
				"-c:v", "av1_nvenc", "-preset", "p1", "-tune", "ull", "-zerolatency", "1", "-delay", "0",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr, "-g", gopStr, "-bf", "0", "-force_key_frames", idleKeyframes)
			cands = append(cands, linuxCaptureCandidate{name: "x11grab+av1_nvenc", av1: true, args: args})
			if vaapiDev != "" {
				args = []string{"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin", "-vaapi_device", vaapiDev,
					"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
					"-vf", idleFilter(fps) + ",format=nv12,hwupload", "-c:v", "av1_vaapi", "-async_depth", "1",
					"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr, "-g", gopStr, "-bf", "0", "-force_key_frames", idleKeyframes}
				cands = append(cands, linuxCaptureCandidate{name: "x11grab+av1_vaapi", av1: true, args: args})
			}
		}
		if chroma444 {
			cands = append(cands, linuxCaptureCandidate{
				name: "x11grab+h264_nvenc_444",
				args: append(append([]string{}, baseIn...),
					"-c:v", "h264_nvenc", "-profile:v", "high444p", "-preset", "p1", "-tune", "ull",
					"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-delay", "0", "-aud", "1",
					"-vf", idleFilterFor(fps, "yuv444p"), "-force_key_frames", idleKeyframes,
					"-pix_fmt", "yuv444p",
				),
			})
			cands = append(cands, linuxCaptureCandidate{
				name: "x11grab+libx264_444",
				args: append(append([]string{}, baseIn...),
					"-c:v", "libx264", "-profile:v", "high444", "-preset", "ultrafast", "-tune", "zerolatency",
					"-x264-params", "repeat-headers=1",
					"-bf", "0", "-g", gopStr, "-b:v", brStr, "-maxrate", brStr, "-bufsize", x264Buffer(bitrateKbps),
					"-vf", idleFilterFor(fps, "yuv444p"), "-force_key_frames", idleKeyframes,
					"-pix_fmt", "yuv444p",
				),
			})
		}
		// 1. NVIDIA NVENC
		cands = append(cands, linuxCaptureCandidate{
			name: "x11grab+h264_nvenc",
			args: append(append([]string{}, baseIn...),
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-delay", "0", "-aud", "1",
				"-vf", idleFilter(fps), "-force_key_frames", idleKeyframes,
				"-pix_fmt", "yuv420p",
			),
		})
		// 2. Intel/AMD VAAPI
		if vaapiDev != "" {
			cands = append(cands, linuxCaptureCandidate{
				name: "x11grab+h264_vaapi",
				args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-vaapi_device", vaapiDev,
					"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
					"-vf", idleFilter(fps) + ",format=nv12,hwupload",
					"-c:v", "h264_vaapi", "-async_depth", "1", "-rc_mode", "VBR",
					"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0",
					"-force_key_frames", idleKeyframes,
				},
			})
		}
		// 3. Software libx264 fallback
		cands = append(cands, linuxCaptureCandidate{
			name: "x11grab+libx264",
			args: append(append([]string{}, baseIn...),
				"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
				"-x264-params", "repeat-headers=1",
				"-bf", "0", "-g", gopStr, "-b:v", brStr, "-maxrate", brStr, "-bufsize", x264Buffer(bitrateKbps),
				"-vf", idleFilter(fps), "-force_key_frames", idleKeyframes,
				"-pix_fmt", "yuv420p",
			),
		})
	}

	if device := linuxKMSDevice(drawMouse, chroma444, av1); device != "" {
		// On Wayland, prefer DRM/KMS hardware capture + VAAPI when permitted,
		// then fall back to XWayland x11grab cascade.
		cands = append(cands, linuxCaptureCandidate{
			name: "kmsgrab+h264_vaapi",
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-f", "kmsgrab", "-device", device, "-framerate", fpsStr, "-i", "-",
				"-vf", "hwmap=derive_device=vaapi,scale_vaapi=format=nv12",
				"-c:v", "h264_vaapi", "-async_depth", "1", "-rc_mode", "VBR",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0",
			},
		})
	}
	addX11()
	return cands
}

func linuxWarmPolicy(name string, fps int) *cliWarmPolicy {
	if fps <= 1 || !strings.HasPrefix(name, "x11grab+") {
		return nil
	}
	encoder := strings.TrimSuffix(name, "_444")
	switch {
	case strings.HasSuffix(encoder, "+libx264"):
		return &cliWarmPolicy{admit: softwareHeadroom}
	case strings.HasSuffix(encoder, "_nvenc"), strings.HasSuffix(encoder, "_vaapi"):
		return &cliWarmPolicy{}
	}
	return nil
}

// Sample only on an actual bitrate change. A busy machine should spend its
// remaining CPU on the live capture and input rather than a second x264.
func softwareHeadroom(ctx context.Context) bool {
	if runtime.GOMAXPROCS(0) < 2 || runtime.NumCPU() < 2 {
		return false
	}
	_, available := linuxMemoryUsage()
	if available < 512*1024 {
		return false
	}
	first, ok := readLinuxCPUTime()
	if !ok {
		return false
	}
	timer := time.NewTimer(75 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
	}
	last, ok := readLinuxCPUTime()
	return ok && cpuCanOverlap(first, last)
}

func cpuCanOverlap(first, last linuxCPUTime) bool {
	if last.total <= first.total || last.idle < first.idle {
		return false
	}
	total, idle := last.total-first.total, last.idle-first.idle
	// Exclude iowait. Reserve at least half the CPU for the extra encoder.
	return idle <= total && idle*2 >= total
}

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = product.CaptureBitrateKbps
	}
	ctrl := controls(ctx)
	if tryMediaX11(ctx, track, fps, bitrateKbps) || ctx.Err() != nil {
		return
	}
	rtc, locked := track.(*rtcWriter)
	// Native Wayland capture currently emits only AVC. Do not replace it
	// with an XWayland-only capture to satisfy an AV1 preference.
	if locked && (ctrl.av1 && isLinuxWayland() || rtc.IsLockedHEVC()) {
		return
	}
	if cw, ok := track.(CodecAwareSampleWriter); ok && (!ctrl.av1 || isLinuxWayland()) {
		cw.SetActiveCodec(false)
	}
	if tryWaylandNativeCapture(ctx, track, fps, bitrateKbps) {
		return
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("[capture] linux ffmpeg unavailable; streaming DataChannel-only")
		return
	}

	cands := buildLinuxCandidates(fps, bitrateKbps, ctrl.remoteCursor, ctrl.chroma444, ctrl.av1)
	linuxEncMu.Lock()
	last := linuxLastEnc
	linuxEncMu.Unlock()
	if last != "" {
		for i, c := range cands {
			if c.name == last && i > 0 && cands[0].av1 == c.av1 && strings.HasSuffix(cands[0].name, "_444") == strings.HasSuffix(c.name, "_444") {
				cands[0], cands[i] = cands[i], cands[0]
				break
			}
		}
	}

	// Skip known-unavailable NVENC probes without assuming that the
	// first device is nvidia0 (containers can expose a different index).
	_, nvErr := os.Stat("/dev/nvidiactl")
	for _, cand := range cands {
		if os.IsNotExist(nvErr) && strings.Contains(cand.name, "_nvenc") && (!cand.av1 || ctrl.autoAV1) {
			continue
		}
		if locked && ctrl.av1 && !cand.av1 {
			return
		}
		if ctx.Err() != nil {
			return
		}
		var failureKey string
		if cand.av1 {
			failureKey = ffmpegPath + "|" + os.Getenv("DISPLAY") + "|" + cand.name + "|" + strconv.Itoa(fps) + "|" + strconv.FormatBool(ctrl.autoAV1)
			if failedAV1.skip(failureKey, time.Now()) {
				continue
			}
		}
		warm := linuxWarmPolicy(cand.name, fps)
		err := refreshableCLI(ctx, bitrateKbps, warm, func(child context.Context, bitrateKbps int) error {
			active := cand
			active.args = ffmpegRateArgs(cand.args, bitrateKbps)
			err := runLinuxFFmpegCandidate(child, ffmpegPath, active, track, fps, bitrateKbps)
			if cand.av1 && err != nil && child.Err() == nil {
				if frames, ok := child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver); ok && frames.ready == nil && frames.snapshot().first.IsZero() {
					failedAV1.remember(failureKey, time.Now())
				}
			}
			return err
		})
		if ctx.Err() != nil {
			return
		}
		log.Printf("[capture] linux candidate %s exited: %v", cand.name, err)
	}
}

func runLinuxFFmpegCandidate(ctx context.Context, ffmpegPath string, cand linuxCaptureCandidate, track SampleWriter, fps, bitrateKbps int) error {
	codec := codecH264
	if cand.av1 {
		codec = codecAV1
	}
	if cw, ok := track.(interface{ SetActiveCodecName(string) }); ok {
		cw.SetActiveCodecName(codec)
	}
	// A speculative process can discard packets until it has an
	// independent keyframe. Cache only the encoder that reached the wire.
	confirmed := context.WithValue(ctx, captureCallbackKey{}, func(state captureState) {
		linuxEncMu.Lock()
		linuxLastEnc = cand.name
		linuxEncMu.Unlock()
		log.Printf("[capture] started linux %s at %d fps, %d kbps", cand.name, fps, bitrateKbps)
		notifyCapture(ctx, state)
	})
	writer := observeCLICapture(confirmed, track, "FFmpeg ("+cand.name+")", fps, bitrateKbps, 0, codec)
	if cand.av1 {
		ivf := newAV1IVFReader(ctx)
		options := append(cand.args[:len(cand.args):len(cand.args)], "-fps_mode", "vfr", "-flush_packets", "1", "-f", "ivf", "pipe:1")
		return streamVideoProcess(ctx, ffmpegPath, options, func(r *bufio.Reader) ([]byte, error) { return ivf.read(r) }, writer, fps)
	}
	return streamFFmpegH264(ctx, ffmpegPath, cand.args, writer, fps)
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
