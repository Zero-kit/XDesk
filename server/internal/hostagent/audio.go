package hostagent

import (
	"context"
	"encoding/binary"
	"io"
	"log"
	"os/exec"
	"runtime"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// StartAudioCapture streams 48kHz stereo Opus system loopback audio when available.
// Uses Ogg/Opus pipe from ffmpeg if present; degrades cleanly without interrupting video/input.
func StartAudioCapture(ctx context.Context, track *webrtc.TrackLocalStaticSample) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("[audio] ffmpeg not found; continuing video + input without system audio")
		return
	}

	args := buildAudioArgs()
	if len(args) == 0 {
		return
	}

	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("[audio] failed to start audio capture: %v", err)
		return
	}
	log.Printf("[audio] started Opus system audio capture (%s)", runtime.GOOS)

	// Read Ogg pages and forward Opus packets with 20ms duration.
	hdr := make([]byte, 27)
	for {
		if _, err := io.ReadFull(stdout, hdr); err != nil {
			break
		}
		if string(hdr[0:4]) != "OggS" {
			break
		}
		numSegs := int(hdr[26])
		segTable := make([]byte, numSegs)
		if _, err := io.ReadFull(stdout, segTable); err != nil {
			break
		}
		totalBody := 0
		for _, s := range segTable {
			totalBody += int(s)
		}
		body := make([]byte, totalBody)
		if _, err := io.ReadFull(stdout, body); err != nil {
			break
		}
		// Skip OpusHead / OpusTags header packets; forward audio packets.
		if len(body) >= 8 && (string(body[:8]) == "OpusHead" || string(body[:8]) == "OpusTags") {
			continue
		}
		offset := 0
		pktStart := 0
		for i, segLen := range segTable {
			offset += int(segLen)
			if segLen < 255 || i == numSegs-1 {
				if offset > pktStart {
					pkt := body[pktStart:offset]
					_ = track.WriteSample(media.Sample{
						Data:     pkt,
						Duration: 20 * time.Millisecond,
					})
				}
				pktStart = offset
			}
		}
		_ = binary.LittleEndian
	}
	_ = cmd.Wait()
}

func buildAudioArgs() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{
			"-f", "dshow", "-i", "audio=virtual-audio-capturer",
			"-c:a", "libopus", "-ar", "48000", "-ac", "2", "-frame_duration", "20",
			"-b:a", "96k", "-f", "ogg", "pipe:1",
		}
	case "darwin":
		return []string{
			"-f", "avfoundation", "-i", ":0",
			"-c:a", "libopus", "-ar", "48000", "-ac", "2", "-frame_duration", "20",
			"-b:a", "96k", "-f", "ogg", "pipe:1",
		}
	default:
		return []string{
			"-f", "pulse", "-i", "default",
			"-c:a", "libopus", "-ar", "48000", "-ac", "2", "-frame_duration", "20",
			"-b:a", "96k", "-f", "ogg", "pipe:1",
		}
	}
}
