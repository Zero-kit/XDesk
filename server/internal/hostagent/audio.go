//go:build !windows && !(darwin && cgo)

package hostagent

import (
	audioenc "xdesk/server/internal/hostagent/audio"

	"context"
	"io"
	"log"
	"os/exec"
	"runtime"
	"strings"
)

func linuxDefaultMonitorSource(ctx context.Context) string {
	if pactl, err := exec.LookPath("pactl"); err == nil {
		if out, err := exec.CommandContext(ctx, pactl, "get-default-sink").Output(); err == nil {
			if sink := strings.TrimSpace(string(out)); sink != "" {
				return sink + ".monitor"
			}
		}
	}
	return "@DEFAULT_MONITOR@"
}

// macOS captures audio with ScreenCaptureKit in the video session.
// On Linux request the output monitor explicitly so we never capture the microphone.
func StartAudioCapture(ctx context.Context, track SampleWriter) {
	if runtime.GOOS != "linux" {
		return
	}
	defer func() {
		if ctx.Err() == nil {
			markAudioError(track, true)
		}
	}()
	encoder, err := audioenc.NewPacketizer()
	if err != nil {
		log.Printf("[audio] Opus unavailable: %v", err)
		return
	}

	source := linuxDefaultMonitorSource(ctx)
	var cmd *exec.Cmd
	if parecord, err := exec.LookPath("parecord"); err == nil {
		cmd = exec.CommandContext(ctx, parecord,
			"--raw", "--format=s16le", "--rate=48000", "--channels=2",
			"--latency-msec=20", "-d", source,
		)
	} else {
		cmd = exec.CommandContext(ctx, "ffmpeg",
			"-nostdin", "-f", "pulse", "-i", source,
			"-ar", "48000", "-ac", "2", "-f", "s16le", "-flush_packets", "1", "pipe:1",
		)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err = cmd.Start(); err != nil {
		log.Printf("[audio] output monitor (%s) unavailable: %v", source, err)
		return
	}
	defer func() { _ = stdout.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	markAudioError(track, false)
	log.Printf("[audio] linux output monitor started (%s): 48 kHz stereo Opus, 20 ms", source)

	var buf [audioenc.PCMBytes]byte
	for ctx.Err() == nil {
		if _, err = io.ReadFull(stdout, buf[:]); err != nil {
			if ctx.Err() == nil {
				log.Printf("[audio] output monitor stopped: %v", err)
			}
			return
		}
		if err = encoder.Push(buf[:], track); err != nil {
			return
		}
	}
}
