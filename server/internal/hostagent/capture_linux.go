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
	"time"

	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/hostagent/sysmetrics"

	"xdesk/server/internal/product"
)

var (
	linuxEncMu   sync.Mutex
	linuxLastEnc string
)

func linuxWarmPolicy(name string, fps int) *cliWarmPolicy {
	if fps <= 1 || !strings.HasPrefix(name, "x11grab+") {
		return nil
	}
	encoder := strings.TrimSuffix(name, "_444")
	switch {
	case strings.HasSuffix(encoder, "+libx264"):
		return &cliWarmPolicy{admit: sysmetrics.SoftwareHeadroom}
	case strings.HasSuffix(encoder, "_nvenc"), strings.HasSuffix(encoder, "_vaapi"):
		return &cliWarmPolicy{}
	}
	return nil
}

func StartScreenCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = product.CaptureBitrateKbps
	}
	ctrl := controls(ctx)
	if tryMediaX11(ctx, track, fps, bitrateKbps) || ctx.Err() != nil {
		return
	}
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

	cands := encode.LinuxCandidates(fps, bitrateKbps, isLinuxWayland(), ctrl.remoteCursor, ctrl.chroma444, ctrl.av1)
	linuxEncMu.Lock()
	last := linuxLastEnc
	linuxEncMu.Unlock()
	if last != "" {
		for i, c := range cands {
			if c.Name == last && i > 0 && cands[0].AV1 == c.AV1 && strings.HasSuffix(cands[0].Name, "_444") == strings.HasSuffix(c.Name, "_444") {
				cands[0], cands[i] = cands[i], cands[0]
				break
			}
		}
	}

	// Skip known-unavailable NVENC probes without assuming that the
	// first device is nvidia0 (containers can expose a different index).
	_, nvErr := os.Stat("/dev/nvidiactl")
	for _, cand := range cands {
		if os.IsNotExist(nvErr) && strings.Contains(cand.Name, "_nvenc") && (!cand.AV1 || ctrl.autoAV1) {
			continue
		}
		if locked && ctrl.av1 && !cand.AV1 {
			return
		}
		if ctx.Err() != nil {
			return
		}
		var failureKey string
		if cand.AV1 {
			failureKey = ffmpegPath + "|" + os.Getenv("DISPLAY") + "|" + cand.Name + "|" + strconv.Itoa(fps) + "|" + strconv.FormatBool(ctrl.autoAV1)
			if encode.FailedAV1.Skip(failureKey, time.Now()) {
				continue
			}
		}
		warm := linuxWarmPolicy(cand.Name, fps)
		err := refreshableCLI(ctx, bitrateKbps, warm, func(child context.Context, bitrateKbps int) error {
			active := cand
			active.Args = encode.RateArgs(cand.Args, bitrateKbps)
			err := runLinuxFFmpegCandidate(child, ffmpegPath, active, track, fps, bitrateKbps)
			if cand.AV1 && err != nil && child.Err() == nil {
				if frames, ok := child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver); ok && frames.ready == nil && frames.snapshot().first.IsZero() {
					encode.FailedAV1.Remember(failureKey, time.Now())
				}
			}
			return err
		})
		if ctx.Err() != nil {
			return
		}
		log.Printf("[capture] linux candidate %s exited: %v", cand.Name, err)
	}
}

func runLinuxFFmpegCandidate(ctx context.Context, ffmpegPath string, cand encode.Candidate, track SampleWriter, fps, bitrateKbps int) error {
	codec := codecH264
	if cand.AV1 {
		codec = codecAV1
	}
	if cw, ok := track.(interface{ SetActiveCodecName(string) }); ok {
		cw.SetActiveCodecName(codec)
	}
	// A speculative process can discard packets until it has an
	// independent keyframe. Cache only the encoder that reached the wire.
	confirmed := context.WithValue(ctx, captureCallbackKey{}, func(state captureState) {
		linuxEncMu.Lock()
		linuxLastEnc = cand.Name
		linuxEncMu.Unlock()
		log.Printf("[capture] started linux %s at %d fps, %d kbps", cand.Name, fps, bitrateKbps)
		notifyCapture(ctx, state)
	})
	writer := observeCLICapture(confirmed, track, "FFmpeg ("+cand.Name+")", fps, bitrateKbps, 0, codec)
	if cand.AV1 {
		ivf := newAV1IVFReader(ctx)
		options := append(cand.Args[:len(cand.Args):len(cand.Args)], "-fps_mode", "vfr", "-flush_packets", "1", "-f", "ivf", "pipe:1")
		return streamVideoProcess(ctx, ffmpegPath, options, func(r *bufio.Reader) ([]byte, error) { return ivf.read(r) }, writer, fps)
	}
	return streamFFmpegH264(ctx, ffmpegPath, cand.Args, writer, fps)
}

func StartScreenCaptureOnDisplay(ctx context.Context, track SampleWriter, _ SampleWriter, _ uint32, fps int, bitrateKbps int) {
	StartScreenCapture(ctx, track, fps, bitrateKbps)
}
