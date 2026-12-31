package encode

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
func ReadVideoPacket(stats *bufio.Reader, video io.Reader) ([]byte, error) {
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

type Candidate struct {
	Name string
	HEVC bool
	AV1  bool
	Args []string
}

const amdH264Readback = "ddagrab+hwdownload+h264_amf_vbr"

// WithAMDVideoProcessor keeps the unmodified CPU readback candidate for
// older FFmpeg builds and drivers. Preserve capture, codec and rate options.
func WithAMDVideoProcessor(candidates []Candidate) []Candidate {
	const readback = ",hwdownload,format=bgra,format=nv12"
	const vpp = ",vpp_amf=format=nv12:color_profile=bt709,format=amf,setparams=range=limited:colorspace=bt709:color_primaries=bt709:color_trc=bt709"
	for _, candidate := range candidates {
		if !strings.HasSuffix(candidate.Name, "+hwdownload+h264_amf_vbr") || candidate.AV1 || candidate.HEVC {
			continue
		}
		i := slices.Index(candidate.Args, "-filter_complex")
		if i < 0 || i+1 >= len(candidate.Args) {
			break
		}
		grab, ok := strings.CutSuffix(candidate.Args[i+1], readback)
		if !ok {
			break
		}
		candidate.Name = strings.Replace(candidate.Name, "+hwdownload+", "+vpp_amf+", 1)
		candidate.Args = slices.Clone(candidate.Args)
		candidate.Args[i+1] = grab + vpp
		return slices.Concat([]Candidate{candidate}, candidates)
	}
	return candidates
}

// Rotated AMD outputs can reject direct BGRA submission. Try the NV12
// readback path first, with a separate retry for a quiet desktop that
// supplies too few frames to initialize the encoder.
func PrioritizeAMDReadback(candidates []Candidate) []Candidate {
	for i, original := range candidates {
		if original.Name != amdH264Readback {
			continue
		}
		refresh := original
		refresh.Name += "_refresh"
		refresh.Args = slices.Clone(original.Args)
		for j, arg := range refresh.Args {
			if strings.HasPrefix(arg, "ddagrab=") {
				refresh.Args[j] = strings.Replace(arg, ":dup_frames=0,", ":dup_frames=1,", 1)
				return slices.Concat([]Candidate{original, refresh}, candidates[:i], candidates[i+1:])
			}
		}
	}
	return candidates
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

func buildZeroCopyCodecCandidates(gopStr, brStr, bufStr, grab string, isHEVC bool) []Candidate {
	codecPrefix := "h264"
	if isHEVC {
		codecPrefix = "hevc"
	}
	amfArgs, amfMinArgs, nvencArgs, qsvArgs := buildFFmpegEncoderArgs(gopStr, brStr, bufStr, isHEVC)

	cands := []Candidate{
		{Name: "ddagrab+" + codecPrefix + "_amf", HEVC: isHEVC, Args: amfArgs(grab)},
		{Name: "ddagrab+" + codecPrefix + "_amf_min", HEVC: isHEVC, Args: amfMinArgs(grab)},
	}
	cands = append(cands,
		Candidate{Name: "ddagrab+" + codecPrefix + "_nvenc", HEVC: isHEVC, Args: nvencArgs(grab)},
		Candidate{
			Name: "ddagrab+" + codecPrefix + "_qsv",
			HEVC: isHEVC,
			Args: qsvArgs(
				[]string{"-init_hw_device", "d3d11va=d3d", "-init_hw_device", "qsv=qs@d3d", "-filter_hw_device", "d3d"},
				grab+",hwmap=derive_device=qsv,format=qsv,vpp_qsv=format=nv12:async_depth=1",
			),
		},
	)
	return cands
}

func buildAV1Candidates(gopStr, brStr, bufStr, grab string) []Candidate {
	cands := []Candidate{
		{
			Name: "ddagrab+av1_amf",
			AV1:  true,
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", grab,
				"-c:v", "av1_amf", "-usage", "ultralowlatency", "-quality", "speed",
				"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-f", "ivf", "pipe:1",
			},
		},
		{
			Name: "ddagrab+av1_nvenc",
			AV1:  true,
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", grab,
				"-c:v", "av1_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-delay", "0", "-f", "ivf", "pipe:1",
			},
		},
		{
			Name: "ddagrab+av1_qsv",
			AV1:  true,
			Args: []string{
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
		c.Args = append([]string(nil), c.Args...)
		if c.Name == "ddagrab+av1_qsv" {
			// Let QSV open its own device for CPU NV12 input, as in the
			// download paths for H.264 and HEVC.
			i := slices.Index(c.Args, "-init_hw_device")
			filter := slices.Index(c.Args, "-filter_complex")
			c.Args = slices.Replace(c.Args, i, filter, "-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx")
		}
		c.Name = strings.Replace(c.Name, "ddagrab+", "ddagrab+hwdownload+", 1)
		for i, arg := range c.Args {
			if arg == "-filter_complex" {
				c.Args[i+1] = grab + ",hwdownload,format=bgra,format=nv12"
				break
			}
		}
		cands = append(cands, c)
	}
	return cands
}

func buildChroma444Candidates(gopStr, brStr, bufStr, grab string, preferHEVC bool) []Candidate {
	dl444 := grab + ",hwdownload,format=bgra,format=yuv444p"
	var cands []Candidate
	if preferHEVC {
		cands = append(cands, Candidate{
			Name: "ddagrab+hwdownload+hevc_nvenc_444",
			HEVC: true,
			Args: []string{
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
	cands = append(cands, Candidate{
		Name: "ddagrab+hwdownload+h264_nvenc_444",
		HEVC: false,
		Args: []string{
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
		cands = append(cands, Candidate{
			Name: "ddagrab+hwdownload+hevc_qsv_444",
			HEVC: true,
			Args: []string{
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

func DXGICandidates(fps, bitrateKbps int, preferHEVC, preferAV1, drawMouse, chroma444 bool, adapter, output int) []Candidate {
	fpsStr := strconv.Itoa(fps)
	dm := 0
	if drawMouse {
		dm = 1
	}
	grab := fmt.Sprintf("ddagrab=output_idx=%d:framerate=%s:draw_mouse=%d:dup_frames=0", output, fpsStr, dm)
	return WindowsCandidates(fps, bitrateKbps, preferHEVC, preferAV1, chroma444, adapter, grab)
}

type GraphicsCaptureOptions struct {
	Supported bool
	DupFrames bool
}

func ParseGraphicsCaptureOptions(help string) GraphicsCaptureOptions {
	return GraphicsCaptureOptions{
		Supported: strings.Contains(help, "capture_cursor") && strings.Contains(help, "hmonitor") &&
			strings.Contains(help, "max_framerate"),
		DupFrames: strings.Contains(help, "dup_frames"),
	}
}

func GraphicsCaptureSource(monitor uintptr, fps int, captureCursor, disableDuplicateFrames bool) string {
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

func WindowsCandidates(fps, bitrateKbps int, preferHEVC, preferAV1, chroma444 bool, adapter int, grab string) []Candidate {
	gopStr := strconv.Itoa(max(fps, 15))
	brStr := strconv.Itoa(bitrateKbps) + "k"
	bufStr := strconv.Itoa(bitrateKbps*2) + "k"
	var all []Candidate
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
			Candidate{
				Name: "ddagrab+hwdownload+hevc_amf",
				HEVC: true,
				Args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
					"-filter_complex", dlFilter,
					"-c:v", "hevc_amf", "-usage", "ultralowlatency", "-quality", "speed",
					"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-header_insertion_mode", "gop",
					"-f", "hevc", "pipe:1",
				},
			},
			Candidate{
				Name: "ddagrab+hwdownload+hevc_nvenc",
				HEVC: true,
				Args: []string{
					"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
					"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
					"-filter_complex", dlFilter,
					"-c:v", "hevc_nvenc", "-preset", "p1", "-tune", "ull",
					"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
					"-f", "hevc", "pipe:1",
				},
			},
			Candidate{
				Name: "ddagrab+hwdownload+hevc_qsv",
				HEVC: true,
				Args: []string{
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
		Candidate{
			Name: amdH264Readback,
			HEVC: false,
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_amf", "-usage", "ultralowlatency", "-quality", "speed",
				"-rc", "vbr_peak", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-header_insertion_mode", "gop",
				"-f", "h264", "pipe:1",
			},
		},
		Candidate{
			Name: "ddagrab+hwdownload+h264_amf",
			HEVC: false,
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_amf", "-rc", "cbr",
				"-b:v", brStr, "-g", gopStr,
				"-f", "h264", "pipe:1",
			},
		},
		Candidate{
			Name: "ddagrab+hwdownload+h264_nvenc",
			HEVC: false,
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "vbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		Candidate{
			Name: "ddagrab+hwdownload+h264_qsv",
			HEVC: false,
			Args: []string{
				"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", dlFilter,
				"-c:v", "h264_qsv", "-preset", "veryfast", "-async_depth", "1",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		Candidate{
			Name: "ddagrab+hwdownload+h264_mf",
			HEVC: false,
			Args: []string{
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
		all[i].Name = source + strings.TrimPrefix(all[i].Name, "ddagrab")
		args := all[i].Args
		for j, arg := range args {
			if strings.HasPrefix(arg, "d3d11va=") {
				args[j] = arg + ":" + strconv.Itoa(adapter)
			}
			if arg == "-c:v" {
				all[i].Args = append(args[:j:j], "-fps_mode", "vfr", "-force_key_frames", IdleKeyframes,
					"-flush_packets", "1")
				if !all[i].AV1 {
					all[i].Args = append(all[i].Args, "-stats_mux_pre", "pipe:2", "-stats_mux_pre_fmt", packetPrefix+"{size}")
				}
				all[i].Args = append(all[i].Args, args[j:]...)
				break
			}
		}
	}
	return all
}
