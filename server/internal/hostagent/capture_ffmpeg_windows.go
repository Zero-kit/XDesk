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
	name string
	args []string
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

func buildWindowsFFmpegCandidates(fps, bitrateKbps int) []ffmpegHWCandidate {
	fpsStr := strconv.Itoa(fps)
	gopStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps) + "k"
	bufStr := strconv.Itoa(bitrateKbps*2) + "k"
	grab := fmt.Sprintf("ddagrab=output_idx=0:framerate=%s:draw_mouse=0", fpsStr)

	rotFilter := ""
	switch PrimaryDisplayOrientation() {
	case 1: // DMDO_90
		rotFilter = "transpose=2"
	case 2: // DMDO_180
		rotFilter = "hflip,vflip"
	case 3: // DMDO_270 (e.g. handheld portrait panel in landscape-flipped)
		rotFilter = "transpose=1"
	}

	if rotFilter != "" {
		grabRot := fmt.Sprintf("%s,hwdownload,format=bgra,%s,format=nv12", grab, rotFilter)
		return []ffmpegHWCandidate{
			{
				name: "ddagrab+rot+h264_amf",
				args: []string{
					"-hide_banner", "-loglevel", "warning",
					"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
					"-filter_complex", grabRot,
					"-c:v", "h264_amf", "-usage", "ultralowlatency", "-quality", "speed",
					"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-header_insertion_mode", "gop", "-aud", "1",
					"-f", "h264", "pipe:1",
				},
			},
			{
				name: "ddagrab+rot+h264_nvenc",
				args: []string{
					"-hide_banner", "-loglevel", "warning",
					"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
					"-filter_complex", grabRot,
					"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
					"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-repeat_headers", "1", "-aud", "1",
					"-f", "h264", "pipe:1",
				},
			},
			{
				name: "ddagrab+rot+h264_qsv",
				args: []string{
					"-hide_banner", "-loglevel", "warning",
					"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
					"-filter_complex", grabRot,
					"-c:v", "h264_qsv", "-preset", "veryfast",
					"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
					"-g", gopStr, "-bf", "0", "-aud", "1",
					"-f", "h264", "pipe:1",
				},
			},
			{
				name: "ddagrab+rot+h264_mf",
				args: []string{
					"-hide_banner", "-loglevel", "warning",
					"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
					"-filter_complex", grabRot,
					"-c:v", "h264_mf", "-rate_control", "cbr",
					"-b:v", brStr, "-g", gopStr,
					"-f", "h264", "pipe:1",
				},
			},
		}
	}

	grabSW := grab + ",hwdownload,format=bgra,format=nv12"
	return []ffmpegHWCandidate{
		{
			name: "ddagrab+h264_amf",
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
				"-filter_complex", grab,
				"-c:v", "h264_amf", "-usage", "ultralowlatency", "-quality", "speed",
				"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-header_insertion_mode", "gop", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		{
			name: "ddagrab+h264_nvenc",
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
				"-filter_complex", grab,
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-repeat_headers", "1", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		{
			name: "ddagrab+h264_qsv",
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va=d3d", "-init_hw_device", "qsv=qs@d3d", "-filter_hw_device", "qs",
				"-filter_complex", grab + ",hwmap=derive_device=qsv,format=qsv",
				"-c:v", "h264_qsv", "-preset", "veryfast",
				"-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		{
			name: "ddagrab+hwdownload+h264_amf",
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
				"-filter_complex", grabSW,
				"-c:v", "h264_amf", "-usage", "ultralowlatency", "-quality", "speed",
				"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-header_insertion_mode", "gop", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		{
			name: "ddagrab+hwdownload+h264_nvenc",
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
				"-filter_complex", grabSW,
				"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull",
				"-rc", "cbr", "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
				"-g", gopStr, "-bf", "0", "-zerolatency", "1", "-repeat_headers", "1", "-aud", "1",
				"-f", "h264", "pipe:1",
			},
		},
		{
			name: "ddagrab+hwdownload+h264_mf",
			args: []string{
				"-hide_banner", "-loglevel", "warning",
				"-init_hw_device", "d3d11va", "-filter_hw_device", "d3d11va",
				"-filter_complex", grabSW,
				"-c:v", "h264_mf", "-rate_control", "cbr",
				"-b:v", brStr, "-g", gopStr,
				"-f", "h264", "pipe:1",
			},
		},
	}
}

func runWindowsFFmpegHardware(ctx context.Context, track SampleWriter, fps, bitrateKbps int) error {
	ffmpegPath := findWindowsFFmpeg()
	if ffmpegPath == "" {
		return errors.New("ffmpeg.exe not found")
	}

	var lastErr error
	for _, cand := range buildWindowsFFmpegCandidates(fps, bitrateKbps) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := runWindowsFFmpegCandidate(ctx, ffmpegPath, cand, track, fps, bitrateKbps)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = err
		log.Printf("[capture] ffmpeg candidate %s failed: %v", cand.name, err)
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
	ReportCaptureStatus("ok", fmt.Sprintf("FFmpeg(%s) %dfps", cand.name, fps))

	frameDur := time.Second / time.Duration(fps)
	pending := make([]byte, 0, 512*1024)
	pending = append(pending, firstChunk[:initRes.n]...)
	pending = flushCompleteNALUs(pending, track, frameDur)

	chunk := make([]byte, 64*1024)
	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			pending = append(pending, chunk[:n]...)
			pending = flushCompleteNALUs(pending, track, frameDur)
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
