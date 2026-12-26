//go:build linux

package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"xdesk/server/internal/product"
)

var (
	linuxEncMu   sync.Mutex
	linuxLastEnc string
)

type linuxCaptureCandidate struct {
	name string
	args []string
}

func isLinuxWayland() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

func hasVAAPIDevice() string {
	for _, dev := range []string{"/dev/dri/renderD128", "/dev/dri/renderD129"} {
		if _, err := os.Stat(dev); err == nil {
			return dev
		}
	}
	return ""
}

func buildLinuxCandidates(fps, bitrateKbps int, drawMouse, chroma444 bool) []linuxCaptureCandidate {
	fpsStr := strconv.Itoa(fps)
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
		if chroma444 {
			cands = append(cands, linuxCaptureCandidate{
				name: "x11grab+h264_nvenc_444",
				args: append(append([]string{}, baseIn...),
					"-c:v", "h264_nvenc", "-profile:v", "high444p", "-preset", "p1", "-tune", "ull",
					"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", fpsStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
					"-vf", idleFilter(fps), "-vsync", "vfr", "-force_key_frames", idleKeyframes,
					"-pix_fmt", "yuv444p", "-f", "h264", "pipe:1",
				),
			})
			cands = append(cands, linuxCaptureCandidate{
				name: "x11grab+libx264_444",
				args: append(append([]string{}, baseIn...),
					"-c:v", "libx264", "-profile:v", "high444", "-preset", "ultrafast", "-tune", "zerolatency",
					"-x264-params", "repeat-headers=1",
					"-bf", "0", "-g", fpsStr, "-b:v", brStr,
					"-vf", idleFilter(fps), "-vsync", "vfr", "-force_key_frames", idleKeyframes,
					"-pix_fmt", "yuv444p", "-f", "h264", "pipe:1",
				),
			})
		}
		// 1. NVIDIA NVENC
		cands = append(cands, linuxCaptureCandidate{
			name: "x11grab+h264_nvenc",
			args: append(append([]string{}, baseIn...),
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", fpsStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
				"-vf", idleFilter(fps), "-vsync", "vfr", "-force_key_frames", idleKeyframes,
				"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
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
					"-g", fpsStr, "-bf", "0",
					"-vsync", "vfr", "-force_key_frames", idleKeyframes,
					"-f", "h264", "pipe:1",
				},
			})
		}
		// 3. Software libx264 fallback
		cands = append(cands, linuxCaptureCandidate{
			name: "x11grab+libx264",
			args: append(append([]string{}, baseIn...),
				"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
				"-x264-params", "repeat-headers=1",
				"-bf", "0", "-g", fpsStr, "-b:v", brStr,
				"-vf", idleFilter(fps), "-vsync", "vfr", "-force_key_frames", idleKeyframes,
				"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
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
				"-g", fpsStr, "-bf", "0",
				"-f", "h264", "pipe:1",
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
	if tryWaylandNativeCapture(ctx, track, fps, bitrateKbps) {
		return
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("[capture] linux ffmpeg unavailable; streaming DataChannel-only")
		return
	}

	ctrl := controls(ctx)
	cands := buildLinuxCandidates(fps, bitrateKbps, ctrl.remoteCursor, ctrl.chroma444)
	linuxEncMu.Lock()
	last := linuxLastEnc
	linuxEncMu.Unlock()
	if last != "" {
		for i, c := range cands {
			if c.name == last && i > 0 {
				cands[0], cands[i] = cands[i], cands[0]
				break
			}
		}
	}

	for _, cand := range cands {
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
	cmd := exec.CommandContext(ctx, ffmpegPath, cand.args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return err
	}
	log.Printf("[capture] started linux %s at %d fps, %d kbps", cand.name, fps, bitrateKbps)

	obs := observeCLICapture(ctx, track, "FFmpeg ("+cand.name+")", fps, bitrateKbps, 0, codecH264)
	frameDuration := time.Second / time.Duration(fps)
	reader := bufio.NewReaderSize(stdout, 256*1024)
	pending := make([]byte, 0, 256*1024)
	chunk := make([]byte, 64*1024)
	gotData := false

	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			if !gotData {
				gotData = true
				linuxEncMu.Lock()
				linuxLastEnc = cand.name
				linuxEncMu.Unlock()
			}
			pending = append(pending, chunk[:n]...)
			pending = flushCompleteNALUs(pending, obs, frameDuration)
		}
		if readErr != nil {
			if readErr != io.EOF && ctx.Err() == nil {
				_ = cmd.Wait()
				return readErr
			}
			break
		}
	}
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return err
	}
	if !gotData {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
