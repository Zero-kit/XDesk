// Package encode selects hardware and software encoders and manages rate and resolution transitions.
package encode

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// A preference changes probe order, never the name shown to a viewer.
func Rank(name, preference, last string) int {
	rank := 0
	switch preference {
	case "amf", "nvenc", "qsv":
		if !strings.Contains(name, "_"+preference) {
			rank += 2
		}
	}
	if name != last {
		rank++
	}
	return rank
}

// Keep one of every fps consecutive identical input frames. VFR output is
// required or the muxer can duplicate frames removed by this filter.
func IdleFilter(fps int) string {
	return IdleFilterFor(fps, "yuv420p")
}

func IdleFilterFor(fps int, pixelFormat string) string {
	return "format=" + pixelFormat + ",mpdecimate=hi=0:lo=0:frac=0:max=" + strconv.Itoa(max(1, fps-1))
}

// Only for RGB desktop sources. Select the matrix at conversion time,
// then describe the resulting samples to the encoder. AVFoundation may
// already supply YUV, so it must not use this RGB input contract.
const (
	desktopScale      = "scale=in_range=full:out_range=tv:out_color_matrix=bt709"
	desktopSDR        = "setparams=range=limited:colorspace=bt709:color_primaries=bt709:color_trc=iec61966-2-1"
	desktopX264Params = "repeat-headers=1:colorprim=bt709:transfer=iec61966-2-1:colormatrix=bt709"
)

func desktopIdleFilter(fps int, pixelFormat string) string {
	return desktopScale + "," + IdleFilterFor(fps, pixelFormat) + "," + desktopSDR
}

// The encoder GOP still bounds recovery during motion. During idle, a forced
// full image every two seconds can account for nearly all of the video traffic.
const IdleKeyframes = "expr:if(isnan(prev_forced_t),1,gte(t,prev_forced_t+15))"

func FFmpegArgs(fps, bitrateKbps int, drawMouse bool) []string {
	fpsStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps) + "k"
	mouseFlag := "0"
	if drawMouse {
		mouseFlag = "1"
	}

	switch runtime.GOOS {
	case "darwin":
		return []string{
			"-f", "avfoundation", "-framerate", fpsStr, "-capture_cursor", mouseFlag, "-i", "1:none",
			"-c:v", "h264_videotoolbox", "-realtime", "1", "-allow_sw", "0",
			"-bf", "0", "-g", strconv.Itoa(max(15, fps)), "-b:v", brStr,
			"-vf", IdleFilter(fps), "-force_key_frames", IdleKeyframes,
			"-pix_fmt", "yuv420p",
		}
	default:
		disp := os.Getenv("DISPLAY")
		if disp == "" {
			disp = ":0.0"
		}
		return []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-f", "x11grab", "-draw_mouse", mouseFlag, "-framerate", fpsStr, "-i", disp,
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
			"-x264-params", desktopX264Params, "-maxrate", brStr, "-bufsize", x264Buffer(bitrateKbps),
			"-bf", "0", "-g", strconv.Itoa(max(15, fps)), "-b:v", brStr,
			"-vf", desktopIdleFilter(fps, "yuv420p"), "-force_key_frames", IdleKeyframes,
			"-pix_fmt", "yuv420p",
		}
	}
}
func MatchesVendor(pref string, vendor uint32) bool {
	switch pref {
	case "amf":
		return vendor == 0x1002
	case "nvenc":
		return vendor == 0x10de
	case "qsv":
		return vendor == 0x8086
	}
	return true
}
