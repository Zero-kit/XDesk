//go:build linux

package hostagent

import (
	"bufio"
	"context"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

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

func hasVAAPIDevice() string {
	for _, dev := range []string{"/dev/dri/renderD128", "/dev/dri/renderD129"} {
		if _, err := os.Stat(dev); err == nil {
			return dev
		}
	}
	return ""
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

	vaapiDev := hasVAAPIDevice()
	var cands []linuxCaptureCandidate

	addX11 := func() {
		baseIn := []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
		}
		if av1 {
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
					"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
					"-vf", idleFilter(fps), "-force_key_frames", idleKeyframes,
					"-pix_fmt", "yuv444p",
				),
			})
			cands = append(cands, linuxCaptureCandidate{
				name: "x11grab+libx264_444",
				args: append(append([]string{}, baseIn...),
					"-c:v", "libx264", "-profile:v", "high444", "-preset", "ultrafast", "-tune", "zerolatency",
					"-x264-params", "repeat-headers=1",
					"-bf", "0", "-g", gopStr, "-b:v", brStr,
					"-vf", idleFilter(fps), "-force_key_frames", idleKeyframes,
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
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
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
					"-c:v", "h264_vaapi", "-rc_mode", "VBR",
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
				"-bf", "0", "-g", gopStr, "-b:v", brStr,
				"-vf", idleFilter(fps), "-force_key_frames", idleKeyframes,
				"-pix_fmt", "yuv420p",
			),
		})
	}

	if isLinuxWayland() && vaapiDev != "" {
		// On Wayland, prefer DRM/KMS hardware capture + VAAPI when permitted,
		// then fall back to XWayland x11grab cascade.
		cands = append(cands, linuxCaptureCandidate{
			name: "kmsgrab+h264_vaapi",
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-device", vaapiDev, "-f", "kmsgrab", "-framerate", fpsStr, "-i", "-",
				"-vf", "hwmap=derive_device=vaapi,scale_vaapi=format=nv12",
				"-c:v", "h264_vaapi", "-rc_mode", "VBR",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0",
			},
		})
	}
	addX11()
	return cands
}

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = product.CaptureBitrateKbps
	}
	ctrl := controls(ctx)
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

	cands := buildLinuxCandidates(fps, bitrateKbps, ctrl.remoteCursor, ctrl.chroma444, ctrl.av1 && !isLinuxWayland())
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

	for _, cand := range cands {
		if locked && ctrl.av1 && !cand.av1 {
			return
		}
		if ctx.Err() != nil {
			return
		}
		err := refreshableFFmpeg(ctx, func(child context.Context) error {
			return runLinuxFFmpegCandidate(child, ffmpegPath, cand, track, fps, bitrateKbps)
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
	obs := observeCLICapture(ctx, track, "FFmpeg ("+cand.name+")", fps, bitrateKbps, 0, codec)
	writer := &confirmedWriter{SampleWriter: obs, confirm: func([]byte) {
		linuxEncMu.Lock()
		linuxLastEnc = cand.name
		linuxEncMu.Unlock()
		log.Printf("[capture] started linux %s at %d fps, %d kbps", cand.name, fps, bitrateKbps)
	}}
	if cand.av1 {
		var ivf av1IVFReader
		options := append(cand.args[:len(cand.args):len(cand.args)], "-fps_mode", "vfr", "-flush_packets", "1", "-f", "ivf", "pipe:1")
		return streamVideoProcess(ctx, ffmpegPath, options, func(r *bufio.Reader) ([]byte, error) { return ivf.read(r) }, writer, fps)
	}
	return streamFFmpegH264(ctx, ffmpegPath, cand.args, writer, fps)
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
