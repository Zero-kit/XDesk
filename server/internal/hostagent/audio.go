//go:build !windows

package hostagent

import (
	"context"
	"io"
	"log"
	"os/exec"
	"runtime"
)

// macOS captures audio with ScreenCaptureKit in the video session.
// On Linux request the output monitor explicitly. The default recording
// source can be the user's microphone.
func StartAudioCapture(ctx context.Context, track SampleWriter) {
	if runtime.GOOS != "linux" {
		return
	}
	defer func() {
		if ctx.Err() == nil {
			markAudioError(track, true)
		}
	}()
	encoder, err := newOpusPacketizer()
	if err != nil {
		log.Printf("[audio] Opus unavailable: %v", err)
		return
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-f", "pulse", "-i", "@DEFAULT_MONITOR@", "-ar", "48000", "-ac", "2", "-f", "s16le", "-flush_packets", "1", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err = cmd.Start(); err != nil {
		log.Printf("[audio] output monitor unavailable: %v", err)
		return
	}
	defer func() { _ = stdout.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var buf [opusPCMBytes]byte
	for ctx.Err() == nil {
		if _, err = io.ReadFull(stdout, buf[:]); err != nil {
			if ctx.Err() == nil {
				log.Printf("[audio] output monitor stopped: %v", err)
			}
			return
		}
		if err = encoder.push(buf[:], track); err != nil {
			return
		}
	}
}
