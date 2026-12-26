package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/displayprotocol"
	"xdesk/server/internal/product"

	"github.com/pion/webrtc/v4/pkg/media"
)

// A preference changes probe order, never the name shown to a viewer.
func encoderRank(name, preference, last string) int {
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

type captureCallbackKey struct{}

func notifyCapture(ctx context.Context, state captureState) {
	if fn, ok := ctx.Value(captureCallbackKey{}).(func(captureState)); ok && ctx.Err() == nil {
		fn(state)
	}
}

// A successful enqueue is not a successful write. Carry the generation's
// latch with the encoded sample up to the actual transport write.
type trackedVideoWriter interface {
	writeTracked(media.Sample, *atomic.Bool) error
}

func writeCapture(w SampleWriter, s media.Sample, first *atomic.Bool) error {
	if first != nil && !first.Load() {
		if track, ok := w.(trackedVideoWriter); ok {
			return track.writeTracked(s, first)
		}
		err := w.WriteSample(s)
		if err == nil && len(s.Data) > 0 {
			first.Store(true)
		}
		return err
	}
	return w.WriteSample(s)
}

type confirmedWriter struct {
	latch *atomic.Bool
	SampleWriter
	first   sync.Once
	confirm func()
	observe func([]byte)
}

func (w *confirmedWriter) WriteSample(sample media.Sample) error {
	err := writeCapture(w.SampleWriter, sample, w.latch)
	if err == nil && len(sample.Data) > 0 {
		w.first.Do(w.confirm)
		if w.observe != nil {
			w.observe(sample.Data)
		}
	}
	return err
}

func observeCapture(ctx context.Context, track SampleWriter, pipeline string, fps, bitrate, rotation int) *confirmedWriter {
	return &confirmedWriter{SampleWriter: track, latch: frameLatch(ctx), confirm: func() {
		notifyCapture(ctx, captureState{Pipeline: pipeline, FPS: fps, Bitrate: bitrate, Rotation: rotation})
	}}
}

func observeCLICapture(ctx context.Context, track SampleWriter, pipeline string, fps, bitrate, rotation int, codec string) SampleWriter {
	w := observeCapture(ctx, track, pipeline, fps, bitrate, rotation)
	if frames, ok := ctx.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver); ok {
		w.observe = func(data []byte) {
			if ctx.Err() == nil {
				keyframe := false
				if codec == codecAV1 {
					keyframe = av1DecoderReady(data)
				} else {
					keyframe = decoderReady(data, codec == codecHEVC)
				}
				frames.observe(keyframe)
			}
		}
	}
	return w
}

// SampleWriter abstracts WebRTC track writes and WebSocket relay frame writes.
type SampleWriter interface {
	WriteSample(s media.Sample) error
}

// CodecAwareSampleWriter is implemented by transports (e.g. QUIC) that can switch between H.264 and H.265 dynamically.
type CodecAwareSampleWriter interface {
	SampleWriter
	PreferHEVC() bool
	SetActiveCodec(isHEVC bool)
}

type DisplayMode = displayprotocol.Mode

// DisplayInfo is the host's topology entry. Removal capability is calculated
// for the receiving session before publishing an inventory.
type DisplayInfo struct {
	Modes       []DisplayMode
	NameEN      string
	ID          uint32
	Name        string
	Width       int
	Height      int
	RefreshRate int
	IsMain      bool
	IsVirtual   bool
	Managed     bool
	automatic   bool
}

func wireDisplays(inventory []DisplayInfo) []displayprotocol.Display {
	displays := make([]displayprotocol.Display, 0, len(inventory))
	for _, d := range inventory {
		displays = append(displays, displayprotocol.Display{
			ID: d.ID, Name: d.Name, NameEN: d.NameEN, Width: d.Width, Height: d.Height,
			RefreshRate: d.RefreshRate, IsMain: d.IsMain, IsVirtual: d.IsVirtual,
			Managed: d.Managed, Modes: d.Modes,
		})
	}
	return displays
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
		bitrateKbps = product.CaptureBitrateKbps
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("[capture] ffmpeg fallback unavailable; streaming DataChannel-only")
		return
	}

	args := buildFFmpegArgs(fps, bitrateKbps, controls(ctx).remoteCursor)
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

	track = observeCLICapture(ctx, track, "FFmpeg", fps, bitrateKbps, 0, codecH264)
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
				log.Printf("[capture] ffmpeg read ended: %v", readErr)
			}
			break
		}
	}
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		log.Printf("[capture] ffmpeg: %v (%s)", err, stderrBuf.String())
	}
}

func flushCompleteNALUs(buf []byte, track SampleWriter, dur time.Duration) []byte {
	return flushCompleteNALUsCodec(buf, track, dur, false)
}

func flushCompleteNALUsCodec(buf []byte, track SampleWriter, dur time.Duration, isHEVC bool) []byte {
	lastSC := lastStartCodeIndex(buf)
	if lastSC <= 0 {
		return buf
	}
	complete := buf[:lastSC]
	var au []byte
	hasVCL := false
	flushAU := func() {
		if len(au) > 0 {
			out := make([]byte, len(au))
			copy(out, au)
			_ = track.WriteSample(media.Sample{Data: out, Duration: dur})
			au = au[:0]
		}
		hasVCL = false
	}

	for _, nalu := range SplitAnnexB(complete) {
		if len(nalu) == 0 {
			continue
		}
		var isAUD, isNonVCL, isVCL, isFirstSlice bool
		if isHEVC {
			nt := (nalu[0] >> 1) & 0x3F
			isAUD = nt == 35
			isNonVCL = nt == 32 || nt == 33 || nt == 34 || nt == 39
			isVCL = nt <= 21
			isFirstSlice = len(nalu) > 2 && (nalu[2]&0x80) != 0
		} else {
			nt := nalu[0] & 0x1F
			isAUD = nt == 9
			isNonVCL = nt == 6 || nt == 7 || nt == 8
			isVCL = nt >= 1 && nt <= 5
			isFirstSlice = len(nalu) > 1 && (nalu[1]&0x80) != 0
		}
		if isAUD && len(au) > 0 {
			flushAU()
		} else if isNonVCL && hasVCL {
			flushAU()
		} else if isVCL && hasVCL && isFirstSlice {
			flushAU()
		}
		au = append(au, 0x00, 0x00, 0x00, 0x01)
		au = append(au, nalu...)
		if isVCL {
			hasVCL = true
		}
	}

	if hasVCL {
		flushAU()
	}

	tail := buf[lastSC:]
	rem := make([]byte, len(au)+len(tail))
	copy(rem, au)
	copy(rem[len(au):], tail)
	return rem
}

func lastStartCodeIndex(buf []byte) int {
	for i := len(buf) - 3; i >= 0; i-- {
		if i+3 < len(buf) && buf[i] == 0x00 && buf[i+1] == 0x00 && buf[i+2] == 0x00 && buf[i+3] == 0x01 {
			return i
		}
		if buf[i] == 0x00 && buf[i+1] == 0x00 && buf[i+2] == 0x01 {
			if i > 0 && buf[i-1] == 0x00 {
				return i - 1
			}
			return i
		}
	}
	return -1
}

// Keep one of every fps consecutive identical input frames. VFR output is
// required or the muxer can duplicate frames removed by this filter.
func idleFilter(fps int) string {
	return "format=yuv420p,mpdecimate=hi=0:lo=0:frac=0:max=" + strconv.Itoa(max(1, fps-1))
}

// The encoder GOP still bounds recovery during motion. During idle, a forced
// full image every two seconds can account for nearly all of the video traffic.
const idleKeyframes = "expr:if(isnan(prev_forced_t),1,gte(t,prev_forced_t+15))"

func buildFFmpegArgs(fps, bitrateKbps int, drawMouse bool) []string {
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
			"-bf", "0", "-g", fpsStr, "-b:v", brStr,
			"-vf", idleFilter(fps), "-vsync", "vfr", "-force_key_frames", idleKeyframes,
			"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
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
			"-x264-params", "repeat-headers=1",
			"-bf", "0", "-g", fpsStr, "-b:v", brStr,
			"-vf", idleFilter(fps), "-vsync", "vfr", "-force_key_frames", idleKeyframes,
			"-pix_fmt", "yuv420p", "-f", "h264", "pipe:1",
		}
	}
}
