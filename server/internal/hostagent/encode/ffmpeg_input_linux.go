package encode

import (
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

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

func linuxKMSDevice(wayland, drawMouse, chroma444, av1 bool) string {
	if !wayland || drawMouse || chroma444 || av1 {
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

func LinuxCandidates(fps, bitrateKbps int, wayland, drawMouse, chroma444, av1 bool) []Candidate {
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
	var cands []Candidate

	addX11 := func() {
		baseIn := []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
		}
		if av1 && !wayland {
			args := append(baseIn[:len(baseIn):len(baseIn)], "-vf", desktopIdleFilter(fps, "yuv420p")+",format=nv12",
				"-c:v", "av1_nvenc", "-preset", "p1", "-tune", "ull", "-zerolatency", "1", "-delay", "0",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr, "-g", gopStr, "-bf", "0", "-force_key_frames", IdleKeyframes)
			cands = append(cands, Candidate{Name: "x11grab+av1_nvenc", AV1: true, Args: args})
			if vaapiDev != "" {
				args = []string{"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin", "-vaapi_device", vaapiDev,
					"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
					"-vf", desktopIdleFilter(fps, "yuv420p") + ",format=nv12,hwupload", "-c:v", "av1_vaapi", "-async_depth", "1",
					"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr, "-g", gopStr, "-bf", "0", "-force_key_frames", IdleKeyframes}
				cands = append(cands, Candidate{Name: "x11grab+av1_vaapi", AV1: true, Args: args})
			}
		}
		if chroma444 {
			cands = append(cands, Candidate{
				Name: "x11grab+h264_nvenc_444",
				Args: append(append([]string{}, baseIn...),
					"-c:v", "h264_nvenc", "-profile:v", "high444p", "-preset", "p1", "-tune", "ull",
					"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-delay", "0", "-aud", "1",
					"-vf", desktopIdleFilter(fps, "yuv444p"), "-force_key_frames", IdleKeyframes,
					"-pix_fmt", "yuv444p",
				),
			})
			cands = append(cands, Candidate{
				Name: "x11grab+libx264_444",
				Args: append(append([]string{}, baseIn...),
					"-c:v", "libx264", "-profile:v", "high444", "-preset", "ultrafast", "-tune", "zerolatency",
					"-x264-params", desktopX264Params,
					"-bf", "0", "-g", gopStr, "-b:v", brStr, "-maxrate", brStr, "-bufsize", x264Buffer(bitrateKbps),
					"-vf", desktopIdleFilter(fps, "yuv444p"), "-force_key_frames", IdleKeyframes,
					"-pix_fmt", "yuv444p",
				),
			})
		}
		// 1. NVIDIA NVENC
		cands = append(cands, Candidate{
			Name: "x11grab+h264_nvenc",
			Args: append(append([]string{}, baseIn...),
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-delay", "0", "-aud", "1",
				"-vf", desktopIdleFilter(fps, "yuv420p"), "-force_key_frames", IdleKeyframes,
				"-pix_fmt", "yuv420p",
			),
		})
		// 2. Intel/AMD VAAPI
		if vaapiDev != "" {
			cands = append(cands, Candidate{
				Name: "x11grab+h264_vaapi",
				Args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-vaapi_device", vaapiDev,
					"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
					"-vf", desktopIdleFilter(fps, "yuv420p") + ",format=nv12,hwupload",
					"-c:v", "h264_vaapi", "-async_depth", "1", "-rc_mode", "VBR",
					"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0",
					"-force_key_frames", IdleKeyframes,
				},
			})
		}
		// 3. Software libx264 fallback
		cands = append(cands, Candidate{
			Name: "x11grab+libx264",
			Args: append(append([]string{}, baseIn...),
				"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
				"-x264-params", desktopX264Params,
				"-bf", "0", "-g", gopStr, "-b:v", brStr, "-maxrate", brStr, "-bufsize", x264Buffer(bitrateKbps),
				"-vf", desktopIdleFilter(fps, "yuv420p"), "-force_key_frames", IdleKeyframes,
				"-pix_fmt", "yuv420p",
			),
		})
	}

	if device := linuxKMSDevice(wayland, drawMouse, chroma444, av1); device != "" {
		// On Wayland, prefer DRM/KMS hardware capture + VAAPI when permitted,
		// then fall back to XWayland x11grab cascade.
		cands = append(cands, Candidate{
			Name: "kmsgrab+h264_vaapi",
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-f", "kmsgrab", "-device", device, "-framerate", fpsStr, "-i", "-",
				"-vf", "hwmap=derive_device=vaapi,scale_vaapi=format=nv12:out_color_matrix=bt709:out_range=tv:out_color_primaries=bt709:out_color_transfer=iec61966-2-1",
				"-c:v", "h264_vaapi", "-async_depth", "1", "-rc_mode", "VBR",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0",
			},
		})
	}
	addX11()
	return cands
}
