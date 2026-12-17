package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"os/exec"
	"runtime"
	"strconv"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

// SampleWriter abstracts WebRTC track writes and WebSocket relay frame writes.
type SampleWriter interface {
	WriteSample(s media.Sample) error
}

// DisplayInfo describes an active host monitor or virtual display.
type DisplayInfo struct {
	ID          uint32 `json:"id"`
	Name        string `json:"name"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	RefreshRate int    `json:"refresh_rate"`
	IsMain      bool   `json:"is_main"`
	IsVirtual   bool   `json:"is_virtual"`
}

// SplitAnnexB splits an Annex-B H.264 byte buffer into individual NALUs (without start codes).
func SplitAnnexB(buf []byte) [][]byte {
	var nalus [][]byte
	start := -1
	i := 0
	for i < len(buf) {
		scLen := 0
		if i+3 < len(buf) && buf[i] == 0x00 && buf[i+1] == 0x00 && buf[i+2] == 0x00 && buf[i+3] == 0x01 {
			scLen = 4
		} else if i+2 < len(buf) && buf[i] == 0x00 && buf[i+1] == 0x00 && buf[i+2] == 0x01 {
			scLen = 3
		}
		if scLen > 0 {
			if start >= 0 && i > start {
				nalu := make([]byte, i-start)
				copy(nalu, buf[start:i])
				nalus = append(nalus, nalu)
			}
			i += scLen
			start = i
			continue
		}
		i++
	}
	if start >= 0 && start < len(buf) {
		nalu := make([]byte, len(buf)-start)
		copy(nalu, buf[start:])
		nalus = append(nalus, nalu)
	}
	return nalus
}

// startFFmpegCapture serves as fallback when native OS capture/encoder is unavailable (e.g. Linux X11 or headless VMs).
func startFFmpegCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = 8000
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("[capture] ffmpeg fallback unavailable; streaming DataChannel-only")
		return
	}

	args := buildFFmpegArgs(fps, bitrateKbps)
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return
	}
	log.Printf("[capture] started ffmpeg fallback (%s) at %d fps, %d kbps", runtime.GOOS, fps, bitrateKbps)

	frameDuration := time.Second / time.Duration(fps)
	reader := bufio.NewReaderSize(stdout, 256*1024)
	pending := make([]byte, 0, 256*1024)
	chunk := make([]byte, 64*1024)

	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			pending = append(pending, chunk[:n]...)
			pending = flushCompleteNALUs(pending, track, frameDuration)
		}
		if readErr != nil {
			if readErr != io.EOF && ctx.Err() == nil {
				log.Printf("[capture] ffmpeg read ended: %v (%s)", readErr, stderrBuf.String())
			}
			break
		}
	}
	_ = cmd.Wait()
}

func flushCompleteNALUs(buf []byte, track SampleWriter, dur time.Duration) []byte {
	lastSC := lastStartCodeIndex(buf)
	if lastSC <= 0 {
		return buf
	}
	complete := buf[:lastSC]
	for _, nalu := range SplitAnnexB(complete) {
		if len(nalu) == 0 {
			continue
		}
		pkt := make([]byte, 4+len(nalu))
		pkt[3] = 0x01
		copy(pkt[4:], nalu)
		_ = track.WriteSample(media.Sample{Data: pkt, Duration: dur})
	}
	rem := make([]byte, len(buf)-lastSC)
	copy(rem, buf[lastSC:])
	return rem
}

func lastStartCodeIndex(buf []byte) int {
	for i := len(buf) - 4; i >= 0; i-- {
		if buf[i] == 0x00 && buf[i+1] == 0x00 && buf[i+2] == 0x00 && buf[i+3] == 0x01 {
			return i
		}
		if buf[i] == 0x00 && buf[i+1] == 0x00 && buf[i+2] == 0x01 {
			return i
		}
	}
	return -1
}

func buildFFmpegArgs(fps, bitrateKbps int) []string {
	fpsStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps) + "k"
	bufStr := strconv.Itoa(bitrateKbps*2) + "k"

	switch runtime.GOOS {
	case "windows":
		return []string{
			"-f", "gdigrab", "-framerate", fpsStr, "-draw_cursor", "1", "-i", "desktop",
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
			"-bf", "0", "-g", fpsStr, "-b:v", brStr, "-maxrate", brStr, "-bufsize", bufStr,
			"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
		}
	case "darwin":
		return []string{
			"-f", "avfoundation", "-framerate", fpsStr, "-capture_cursor", "1", "-i", "1:none",
			"-c:v", "h264_videotoolbox", "-realtime", "1", "-allow_sw", "1",
			"-bf", "0", "-g", fpsStr, "-b:v", brStr,
			"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
		}
	default:
		return []string{
			"-f", "x11grab", "-framerate", fpsStr, "-i", ":0.0",
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
			"-bf", "0", "-g", fpsStr, "-b:v", brStr,
			"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
		}
	}
}
