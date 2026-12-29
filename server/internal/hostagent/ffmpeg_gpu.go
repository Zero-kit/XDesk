package hostagent

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"xdesk/server/internal/stream"
)

const packetPrefix = "XDESK-"

// With dup_frames=0 an Annex B stream may stop at the last slice indefinitely.
// Read the muxer's packet sizes from stderr to deliver that slice immediately.
// Never infer packet boundaries from pipe reads, which may split a large IDR.
func readVideoPacket(stats *bufio.Reader, video io.Reader) ([]byte, error) {
	// Keep the first errors, since FFmpeg often ends with a generic muxer summary.
	var diagnostics []string
	for {
		part, readErr := stats.ReadSlice('\n')
		line := strings.TrimSpace(string(part))
		if size, ok := strings.CutPrefix(line, packetPrefix); ok {
			n, err := strconv.Atoi(strings.TrimSpace(size))
			if readErr == bufio.ErrBufferFull || err != nil || n <= 0 || n > stream.MaxVideoFrameSize {
				return nil, fmt.Errorf("invalid encoded packet size %q", size[:min(len(size), 64)])
			}
			data := make([]byte, n)
			if _, err = io.ReadFull(video, data); err != nil {
				return nil, err
			}
			return data, nil
		}
		if line != "" && len(diagnostics) < 6 {
			diagnostics = append(diagnostics, line[:min(len(line), 512)])
		}
		// Drain oversized driver diagnostics in bounded chunks. A continuation
		// cannot be a packet-size record, even if it starts with the prefix.
		for readErr == bufio.ErrBufferFull {
			_, readErr = stats.ReadSlice('\n')
		}
		if readErr != nil {
			if len(diagnostics) != 0 {
				return nil, fmt.Errorf("ffmpeg: %s: %w", strings.Join(diagnostics, " | "), readErr)
			}
			return nil, readErr
		}
	}
}

type ffmpegHWCandidate struct {
	name   string
	isHEVC bool
	isAV1  bool
	args   []string
}

func buildFFmpegEncoderArgs(gopStr, brStr, bufStr string, isHEVC bool) (
	amfArgs func(string) []string,
	amfMinArgs func(string) []string,
	nvencArgs func(string) []string,
	qsvArgs func([]string, string) []string,
) {
	codecPrefix := "h264"
	outFmt := "h264"
	if isHEVC {
		codecPrefix = "hevc"
		outFmt = "hevc"
	}

	amfArgs = func(filterExpr string) []string {
		args := []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_amf", "-usage", "ultralowlatency", "-quality", "speed",
			"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr,
		}
		if !isHEVC {
			args = append(args, "-bf", "0", "-aud", "1")
		}
		return append(args, "-header_insertion_mode", "gop", "-f", outFmt, "pipe:1")
	}

	amfMinArgs = func(filterExpr string) []string {
		return []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_amf", "-rc", "cbr",
			"-b:v", brStr, "-g", gopStr,
			"-f", outFmt, "pipe:1",
		}
	}

	nvencArgs = func(filterExpr string) []string {
		return []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_nvenc", "-preset", "p1", "-tune", "ull",
			"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
			"-f", outFmt, "pipe:1",
		}
	}

	qsvArgs = func(hwInit []string, filterExpr string) []string {
		args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin"}
		args = append(args, hwInit...)
		args = append(args,
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix+"_qsv", "-preset", "veryfast", "-async_depth", "1",
			"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr, "-bf", "0", "-aud", "1",
			"-f", outFmt, "pipe:1",
		)
		return args
	}

	return amfArgs, amfMinArgs, nvencArgs, qsvArgs
}

func buildZeroCopyCodecCandidates(gopStr, brStr, bufStr, grab string, isHEVC bool) []ffmpegHWCandidate {
	codecPrefix := "h264"
	if isHEVC {
		codecPrefix = "hevc"
	}
	amfArgs, amfMinArgs, nvencArgs, qsvArgs := buildFFmpegEncoderArgs(gopStr, brStr, bufStr, isHEVC)

	cands := []ffmpegHWCandidate{
		{name: "ddagrab+" + codecPrefix + "_amf", isHEVC: isHEVC, args: amfArgs(grab)},
		{name: "ddagrab+" + codecPrefix + "_amf_min", isHEVC: isHEVC, args: amfMinArgs(grab)},
	}
	cands = append(cands,
		ffmpegHWCandidate{name: "ddagrab+" + codecPrefix + "_nvenc", isHEVC: isHEVC, args: nvencArgs(grab)},
		ffmpegHWCandidate{
			name:   "ddagrab+" + codecPrefix + "_qsv",
			isHEVC: isHEVC,
			args: qsvArgs(
				[]string{"-init_hw_device", "d3d11va=d3d", "-init_hw_device", "qsv=qs@d3d", "-filter_hw_device", "d3d"},
				grab+",hwmap=derive_device=qsv,format=qsv,vpp_qsv=format=nv12:async_depth=1",
			),
		},
	)
	return cands
}

func buildAV1Candidates(gopStr, brStr, bufStr, grab string) []ffmpegHWCandidate {
	cands := []ffmpegHWCandidate{
		{
			name:  "ddagrab+av1_amf",
			isAV1: true,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", grab,
				"-c:v", "av1_amf", "-usage", "ultralowlatency", "-quality", "speed",
				"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-f", "ivf", "pipe:1",
			},
		},
		{
			name:  "ddagrab+av1_nvenc",
			isAV1: true,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", grab,
				"-c:v", "av1_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-delay", "0", "-f", "ivf", "pipe:1",
			},
		},
		{
			name:  "ddagrab+av1_qsv",
			isAV1: true,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=d3d", "-init_hw_device", "qsv=qs@d3d", "-filter_hw_device", "d3d",
				"-filter_complex", grab + ",hwmap=derive_device=qsv,format=qsv,vpp_qsv=format=nv12:async_depth=1",
				"-c:v", "av1_qsv", "-preset", "veryfast", "-async_depth", "1",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-f", "ivf", "pipe:1",
			},
		},
	}
	// Some drivers advertise D3D11 input but only accept NV12 for AV1.
	// Keep direct D3D11 candidates first and avoid a software AV1 encoder.
	for _, c := range cands {
		c.args = append([]string(nil), c.args...)
		if c.name == "ddagrab+av1_qsv" {
			// Let QSV open its own device for CPU NV12 input, as in the
			// download paths for H.264 and HEVC.
			i := slices.Index(c.args, "-init_hw_device")
			filter := slices.Index(c.args, "-filter_complex")
			c.args = slices.Replace(c.args, i, filter, "-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx")
		}
		c.name = strings.Replace(c.name, "ddagrab+", "ddagrab+hwdownload+", 1)
		for i, arg := range c.args {
			if arg == "-filter_complex" {
				c.args[i+1] = grab + ",hwdownload,format=bgra,format=nv12"
				break
			}
		}
		cands = append(cands, c)
	}
	return cands
}

func buildChroma444Candidates(gopStr, brStr, bufStr, grab string, preferHEVC bool) []ffmpegHWCandidate {
	dl444 := grab + ",hwdownload,format=bgra,format=yuv444p"
	var cands []ffmpegHWCandidate
	if preferHEVC {
		cands = append(cands, ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+hevc_nvenc_444",
			isHEVC: true,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dl444,
				"-c:v", "hevc_nvenc", "-profile:v", "rext", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
				"-f", "hevc", "pipe:1",
			},
		})
	}
	cands = append(cands, ffmpegHWCandidate{
		name:   "ddagrab+hwdownload+h264_nvenc_444",
		isHEVC: false,
		args: []string{
			"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", dl444,
			"-c:v", "h264_nvenc", "-profile:v", "high444p", "-preset", "p1", "-tune", "ull",
			"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
			"-f", "h264", "pipe:1",
		},
	})
	if preferHEVC {
		cands = append(cands, ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+hevc_qsv_444",
			isHEVC: true,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", grab + ",hwdownload,format=bgra,format=vuyx",
				"-c:v", "hevc_qsv", "-profile:v", "rext", "-preset", "veryfast", "-async_depth", "1",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-f", "hevc", "pipe:1",
			},
		})
	}
	return cands
}

func windowsDXGICandidates(fps, bitrateKbps int, preferHEVC, preferAV1, drawMouse, chroma444 bool, adapter, output int) []ffmpegHWCandidate {
	fpsStr := strconv.Itoa(fps)
	dm := 0
	if drawMouse {
		dm = 1
	}
	grab := fmt.Sprintf("ddagrab=output_idx=%d:framerate=%s:draw_mouse=%d:dup_frames=0", output, fpsStr, dm)
	return windowsCaptureCandidates(fps, bitrateKbps, preferHEVC, preferAV1, chroma444, adapter, grab)
}

type graphicsCaptureOptions struct {
	supported bool
	dupFrames bool
}

func parseGraphicsCaptureOptions(help string) graphicsCaptureOptions {
	return graphicsCaptureOptions{
		supported: strings.Contains(help, "capture_cursor") && strings.Contains(help, "hmonitor") &&
			strings.Contains(help, "max_framerate"),
		dupFrames: strings.Contains(help, "dup_frames"),
	}
}

func windowsGraphicsCaptureSource(monitor uintptr, fps int, captureCursor, disableDuplicateFrames bool) string {
	cursor := 0
	if captureCursor {
		cursor = 1
	}
	source := fmt.Sprintf("gfxcapture=hmonitor=%d:max_framerate=%d:capture_cursor=%d", monitor, fps, cursor)
	if disableDuplicateFrames {
		source += ":dup_frames=0"
	}
	return source
}

func windowsCaptureCandidates(fps, bitrateKbps int, preferHEVC, preferAV1, chroma444 bool, adapter int, grab string) []ffmpegHWCandidate {
	gopStr := strconv.Itoa(max(fps, 15))
	brStr := strconv.Itoa(bitrateKbps) + "k"
	bufStr := strconv.Itoa(bitrateKbps*2) + "k"
	var all []ffmpegHWCandidate
	if chroma444 {
		all = append(all, buildChroma444Candidates(gopStr, brStr, bufStr, grab, preferHEVC)...)
	}
	if preferAV1 {
		all = append(all, buildAV1Candidates(gopStr, brStr, bufStr, grab)...)
	}
	if preferHEVC {
		all = append(all, buildZeroCopyCodecCandidates(gopStr, brStr, bufStr, grab, true)...)
	}
	all = append(all, buildZeroCopyCodecCandidates(gopStr, brStr, bufStr, grab, false)...)
	// Stage-2 fallback: download BGRA from D3D11 and convert to NV12 when a
	// driver rejects direct D3D11 BGRA frames in h264_amf / h264_nvenc.
	dlFilter := grab + ",hwdownload,format=bgra,format=nv12"
	if preferHEVC {
		all = append(all,
			ffmpegHWCandidate{
				name:   "ddagrab+hwdownload+hevc_amf",
				isHEVC: true,
				args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
					"-filter_complex", dlFilter,
					"-c:v", "hevc_amf", "-usage", "ultralowlatency", "-quality", "speed",
					"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-header_insertion_mode", "gop",
					"-f", "hevc", "pipe:1",
				},
			},
			ffmpegHWCandidate{
				name:   "ddagrab+hwdownload+hevc_nvenc",
				isHEVC: true,
				args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
					"-filter_complex", dlFilter,
					"-c:v", "hevc_nvenc", "-preset", "p1", "-tune", "ull",
					"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
					"-f", "hevc", "pipe:1",
				},
			},
			ffmpegHWCandidate{
				name:   "ddagrab+hwdownload+hevc_qsv",
				isHEVC: true,
				args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
					"-filter_complex", dlFilter,
					"-c:v", "hevc_qsv", "-preset", "veryfast", "-async_depth", "1",
					"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-aud", "1",
					"-f", "hevc", "pipe:1",
				},
			},
		)
	}
	all = append(all,
		ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+h264_amf_vbr",
			isHEVC: false,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_amf", "-usage", "ultralowlatency", "-quality", "speed",
				"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-header_insertion_mode", "gop",
				"-f", "h264", "pipe:1",
			},
		},
		ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+h264_amf",
			isHEVC: false,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_amf", "-rc", "cbr",
				"-b:v", brStr, "-g", gopStr,
				"-f", "h264", "pipe:1",
			},
		},
		ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+h264_nvenc",
			isHEVC: false,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+h264_qsv",
			isHEVC: false,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_qsv", "-preset", "veryfast", "-async_depth", "1",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+h264_mf",
			isHEVC: false,
			args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_mf", "-rate_control", "cbr",
				"-b:v", brStr, "-g", gopStr, "-hw_encoding", "true",
				"-f", "h264", "pipe:1",
			},
		},
	)
	source, _, _ := strings.Cut(grab, "=")
	for i := range all {
		all[i].name = source + strings.TrimPrefix(all[i].name, "ddagrab")
		args := all[i].args
		for j, arg := range args {
			if strings.HasPrefix(arg, "d3d11va=") {
				args[j] = arg + ":" + strconv.Itoa(adapter)
			}
			if arg == "-c:v" {
				all[i].args = append(args[:j:j], "-fps_mode", "vfr", "-force_key_frames", idleKeyframes,
					"-flush_packets", "1")
				if !all[i].isAV1 {
					all[i].args = append(all[i].args, "-stats_mux_pre", "pipe:2", "-stats_mux_pre_fmt", packetPrefix+"{size}")
				}
				all[i].args = append(all[i].args, args[j:]...)
				break
			}
		}
	}
	return all
}
