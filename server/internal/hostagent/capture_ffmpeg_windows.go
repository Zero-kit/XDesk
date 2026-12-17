//go:build windows

package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type boundedStderr struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *boundedStderr) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	const maxBytes = 8192
	if b.buf.Len() < maxBytes {
		rem := maxBytes - b.buf.Len()
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *boundedStderr) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

type ffmpegHWCandidate struct {
	name   string
	isHEVC bool
	args   []string
}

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

func windowsRawCaptureRotationDegrees() int {
	return rotationDegreesForDisplayOrientation(PrimaryDisplayOrientation())
}

func buildFFmpegEncoderArgs(fpsStr, gopStr, brStr, bufStr, grab string, isHEVC bool) (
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
			"-hide_banner", "-loglevel", "warning",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_amf", "-usage", "ultralowlatency", "-quality", "speed",
			"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr,
		}
		if !isHEVC {
			args = append(args, "-bf", "0", "-aud", "1")
		}
		return append(args, "-header_insertion_mode", "gop", "-f", outFmt, "pipe:1")
	}

	amfMinArgs = func(filterExpr string) []string {
		return []string{
			"-hide_banner", "-loglevel", "warning",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_amf", "-rc", "cbr",
			"-b:v", brStr, "-g", gopStr,
			"-f", outFmt, "pipe:1",
		}
	}

	nvencArgs = func(filterExpr string) []string {
		return []string{
			"-hide_banner", "-loglevel", "warning",
			"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_nvenc", "-preset", "p1", "-tune", "ull",
			"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-aud", "1",
			"-f", outFmt, "pipe:1",
		}
	}

	qsvArgs = func(hwInit []string, filterExpr string) []string {
		args := []string{"-hide_banner", "-loglevel", "warning"}
		args = append(args, hwInit...)
		args = append(args,
			"-filter_complex", filterExpr,
			"-c:v", codecPrefix + "_qsv", "-preset", "veryfast",
			"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-g", gopStr, "-bf", "0", "-aud", "1",
			"-f", outFmt, "pipe:1",
		)
		return args
	}

	return amfArgs, amfMinArgs, nvencArgs, qsvArgs
}

func buildZeroCopyCodecCandidates(fpsStr, gopStr, brStr, bufStr, grab string, isHEVC bool) []ffmpegHWCandidate {
	codecPrefix := "h264"
	if isHEVC {
		codecPrefix = "hevc"
	}
	amfArgs, amfMinArgs, nvencArgs, qsvArgs := buildFFmpegEncoderArgs(fpsStr, gopStr, brStr, bufStr, grab, isHEVC)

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
				[]string{"-init_hw_device", "d3d11va=d3d", "-init_hw_device", "qsv=qs@d3d", "-filter_hw_device", "qs"},
				grab+",hwmap=derive_device=qsv,format=qsv",
			),
		},
	)
	return cands
}

func buildSWFallbackCodecCandidates(fpsStr, gopStr, brStr, bufStr, grab string, isHEVC bool) []ffmpegHWCandidate {
	codecPrefix := "h264"
	if isHEVC {
		codecPrefix = "hevc"
	}
	amfArgs, _, nvencArgs, _ := buildFFmpegEncoderArgs(fpsStr, gopStr, brStr, bufStr, grab, isHEVC)

	grabSW := grab + ",hwdownload,format=bgra,format=nv12"
	cands := []ffmpegHWCandidate{
		{name: "ddagrab+hwdownload+" + codecPrefix + "_amf", isHEVC: isHEVC, args: amfArgs(grabSW)},
		{name: "ddagrab+hwdownload+" + codecPrefix + "_nvenc", isHEVC: isHEVC, args: nvencArgs(grabSW)},
	}
	if !isHEVC {
		cands = append(cands, ffmpegHWCandidate{
			name:   "ddagrab+hwdownload+h264_mf",
			isHEVC: false,
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va=dx", "-filter_hw_device", "dx",
				"-filter_complex", grabSW,
				"-c:v", "h264_mf", "-rate_control", "cbr",
				"-b:v", brStr, "-g", gopStr,
				"-f", "h264", "pipe:1",
			},
		})
	}
	return cands
}

func buildWindowsFFmpegCandidates(fps, bitrateKbps int, preferHEVC bool) []ffmpegHWCandidate {
	fpsStr := strconv.Itoa(fps)
	gopStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps) + "k"
	bufStr := strconv.Itoa(bitrateKbps*2) + "k"
	grab := fmt.Sprintf("ddagrab=output_idx=0:framerate=%s:draw_mouse=0", fpsStr)

	var all []ffmpegHWCandidate
	// Tier 1: zero-copy GPU HEVC
	if preferHEVC {
		all = append(all, buildZeroCopyCodecCandidates(fpsStr, gopStr, brStr, bufStr, grab, true)...)
	}
	// Tier 2: zero-copy GPU H.264
	all = append(all, buildZeroCopyCodecCandidates(fpsStr, gopStr, brStr, bufStr, grab, false)...)
	// Tier 3: CPU hwdownload fallback only when all zero-copy GPU pipelines fail
	if preferHEVC {
		all = append(all, buildSWFallbackCodecCandidates(fpsStr, gopStr, brStr, bufStr, grab, true)...)
	}
	all = append(all, buildSWFallbackCodecCandidates(fpsStr, gopStr, brStr, bufStr, grab, false)...)
	return all
}

// skipNotes records why HEVC candidates failed so the viewer can show it.
var (
	skipNotesMu sync.Mutex
	skipNotes   []string
)

func runWindowsFFmpegHardware(ctx context.Context, track SampleWriter, fps, bitrateKbps int) error {
	ffmpegPath := findWindowsFFmpeg()
	if ffmpegPath == "" {
		return errors.New("ffmpeg.exe not found")
	}

	preferHEVC := false
	if cw, ok := track.(CodecAwareSampleWriter); ok && cw.PreferHEVC() {
		preferHEVC = true
	}

	var lastErr error
	skipNotesMu.Lock()
	skipNotes = nil
	skipNotesMu.Unlock()
	for _, cand := range buildWindowsFFmpegCandidates(fps, bitrateKbps, preferHEVC) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := runWindowsFFmpegCandidate(ctx, ffmpegPath, cand, track, fps, bitrateKbps)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = err
		log.Printf("[capture] ffmpeg candidate %s failed: %v", cand.name, err)
		if cand.isHEVC && err != nil {
			msg := strings.Join(strings.Fields(err.Error()), " ")
			if len(msg) > 200 {
				msg = msg[len(msg)-200:]
			}
			skipNotesMu.Lock()
			if len(skipNotes) < 2 {
				skipNotes = append(skipNotes, cand.name+": "+msg)
			}
			skipNotesMu.Unlock()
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
	fps, bitrateKbps int,
) error {
	candCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(candCtx, ffmpegPath, cand.args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderrBuf boundedStderr
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return err
	}

	reader := bufio.NewReaderSize(stdout, 256*1024)
	firstChunk := make([]byte, 64*1024)
	type firstRead struct {
		n   int
		err error
	}
	firstCh := make(chan firstRead, 1)
	go func() {
		n, rErr := reader.Read(firstChunk)
		firstCh <- firstRead{n: n, err: rErr}
	}()

	var initRes firstRead
	select {
	case <-ctx.Done():
		cancel()
		_ = cmd.Wait()
		return ctx.Err()
	case <-time.After(3 * time.Second):
		cancel()
		_ = cmd.Wait()
		return fmt.Errorf("startup timeout (stderr=%s)", strings.TrimSpace(stderrBuf.String()))
	case initRes = <-firstCh:
	}

	if initRes.n <= 0 || initRes.err != nil {
		cancel()
		_ = cmd.Wait()
		if initRes.err == nil {
			initRes.err = io.EOF
		}
		return fmt.Errorf("no initial stream (%v; stderr=%s)", initRes.err, strings.TrimSpace(stderrBuf.String()))
	}

	log.Printf("[capture] started FFmpeg GPU pipeline %s at %dfps %dkbps", cand.name, fps, bitrateKbps)
	if cw, ok := track.(CodecAwareSampleWriter); ok {
		cw.SetActiveCodec(cand.isHEVC)
	}
	okDetail := fmt.Sprintf("FFmpeg(%s) %dfps", cand.name, fps)
	if !cand.isHEVC {
		skipNotesMu.Lock()
		if len(skipNotes) > 0 {
			okDetail += " | 跳过 " + strings.Join(skipNotes, " ; ")
		}
		skipNotesMu.Unlock()
	}
	ReportCaptureStatus("ok", okDetail)
	ReportVideoRotation(windowsRawCaptureRotationDegrees())

	frameDur := time.Second / time.Duration(fps)
	pending := make([]byte, 0, 512*1024)
	pending = append(pending, firstChunk[:initRes.n]...)
	pending = flushCompleteNALUsCodec(pending, track, frameDur, cand.isHEVC)

	chunk := make([]byte, 64*1024)
	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			pending = append(pending, chunk[:n]...)
			pending = flushCompleteNALUsCodec(pending, track, frameDur, cand.isHEVC)
		}
		if readErr != nil {
			_ = cmd.Wait()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("stream ended (%v; stderr=%s)", readErr, strings.TrimSpace(stderrBuf.String()))
		}
	}
}
