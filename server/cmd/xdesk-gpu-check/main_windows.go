// Command xdesk-gpu-check captures a local desktop without saving or sending
// video. Delay printing statistics so the terminal itself won't refresh DXGI.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent"
)

type counter struct {
	prefer, hevc  bool
	first         time.Time
	frames, bytes []int
}

func (c *counter) PreferHEVC() bool      { return c.prefer }
func (c *counter) SetActiveCodec(v bool) { c.hevc = v }
func (c *counter) WriteSample(s media.Sample) error {
	if c.first.IsZero() {
		c.first = time.Now()
	}
	i := int(time.Since(c.first) / time.Second)
	if i < len(c.frames) {
		c.frames[i]++
		c.bytes[i] += len(s.Data)
	}
	return nil
}

func main() {
	seconds := flag.Int("seconds", 15, "test duration in seconds (5-120)")
	audio := flag.Bool("audio", false, "test only WASAPI loopback and Opus")
	hevc := flag.Bool("hevc", false, "try HEVC first, report actual codec")
	fps := flag.Int("fps", 60, "capture limit (1-144)")
	bitrate := flag.Int("bitrate", 5000, "video target in kbps")
	flag.Parse()
	if *seconds < 5 || *seconds > 120 || *fps < 1 || *fps > 144 || *bitrate < 1 || *bitrate > 200000 {
		log.Fatal("invalid duration, FPS or bitrate")
	}
	if err := os.Setenv("XDESK_NATIVE_ONLY", "1"); err != nil {
		log.Fatal(err)
	}
	if *audio {
		checkAudio(*seconds)
		return
	}
	c := counter{prefer: *hevc, frames: make([]int, *seconds), bytes: make([]int, *seconds)}
	fmt.Printf("Native GPU only. No video saved or transmitted. Keep desktop still, then move a window. Duration: %ds\n", *seconds)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*seconds)*time.Second)
	defer cancel()
	hostagent.StartScreenCapture(ctx, &c, *fps, *bitrate)
	if c.first.IsZero() {
		log.Fatal("No native video frames")
	}
	codec := "H.264"
	if c.hevc {
		codec = "HEVC"
	}
	fmt.Printf("Last active codec %s, first frame after %v\n", codec, c.first.Sub(start))
	for i := 0; i < int(time.Since(c.first)/time.Second) && i < len(c.frames); i++ {
		fmt.Printf("%3ds %3d FPS %9.1f kbps\n", i+1, c.frames[i], float64(c.bytes[i])*8/1000)
	}
	if ctx.Err() == nil {
		log.Fatal("Native capture stopped early")
	}
}

type audioCheck struct {
	decoder       opus.Decoder
	packets, peak int
	err           error
}

const audioCheckChannels = 2

func (c *audioCheck) WriteSample(s media.Sample) error {
	// An Opus packet can contain more than one frame, up to 120 ms.
	var pcm [5760 * audioCheckChannels]int16
	frames, err := c.decoder.DecodeToInt16(s.Data, pcm[:])
	if err != nil {
		c.err = err
		return err
	}
	for _, sample := range pcm[:frames*audioCheckChannels] {
		v := int(sample)
		c.peak = max(c.peak, v, -v)
	}
	c.packets++
	return nil
}

func checkAudio(seconds int) {
	d, err := opus.NewDecoderWithOutput(48000, audioCheckChannels)
	if err != nil {
		log.Fatal(err)
	}
	c := audioCheck{decoder: d}
	fmt.Printf("Play audio through the default output for %ds. No recording saved or sent.\n", seconds)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	hostagent.StartAudioCapture(ctx, &c)
	fmt.Printf("Decoded Opus packets: %d, PCM peak: %d / 32768\n", c.packets, c.peak)
	if c.err != nil {
		log.Fatal(c.err)
	}
	if c.peak == 0 {
		log.Fatal("No audible signal detected. Check playback device and WASAPI logs.")
	}
}
