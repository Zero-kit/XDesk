//go:build linux && !android && cgo

package viewer

import (
	"bytes"
	"testing"
)

func TestLinuxHUDLanguages(t *testing.T) {
	before := english.Load()
	defer english.Store(before)
	for _, r := range "性能码率尺寸丢帧声音开关" {
		if _, ok := hudGlyphs[r]; !ok {
			t.Fatalf("missing glyph %c", r)
		}
	}
	for id, want := range map[string]string{"lan": "LAN", "turn": "TURN", "ws-relay": "RELAY", "p2p": "P2P"} {
		if got := linuxModeTag(id); got != want {
			t.Fatalf("mode %s: %s", id, got)
		}
	}
	m := ViewerMetrics{ModeID: "lan", FPS: 60, Codec: "H264", AudioOn: true}
	SetLanguage("zh-CN")
	zh, w, h := renderLinuxMetricsRGBA(m)
	SetLanguage("en-US")
	en, _, _ := renderLinuxMetricsRGBA(m)
	if len(zh) != 4*w*h || len(zh) != len(en) || bytes.Equal(en, zh) {
		t.Fatal("invalid localized metrics bitmap")
	}
	// Check the card's surface at an inset pixel away from labels and strokes.
	i := (2*w + 2) * 4
	if zh[i] > 40 || zh[i+1] > 40 || zh[i+2] > 45 || zh[i+3] < 200 || zh[i+3] == 255 {
		t.Fatalf("expected translucent dark HUD, got %v", zh[i:i+4])
	}
}

func TestLinuxStageLatencyHUD(t *testing.T) {
	base := ViewerMetrics{ModeID: "lan", FPS: 60, Codec: "H264"}
	if got := formatStageLatencyLine(base); got != "" {
		t.Fatalf("expected empty stage latency line, got %q", got)
	}
	if got := formatStageLatencyLine(ViewerMetrics{FreezeCount: 2}); got != "" {
		t.Fatalf("expected empty line when encode/decode p50 are 0, got %q", got)
	}

	withStages := ViewerMetrics{
		ModeID:             "lan",
		FPS:                60,
		Codec:              "H264",
		HostEncodeP50Ms:    4.2,
		DecodePresentP50Ms: 12.0,
		FreezeCount:        1,
	}
	want := "ENC 4.2MS / DEC 12.0MS / FREEZE 1"
	if got := formatStageLatencyLine(withStages); got != want {
		t.Fatalf("formatStageLatencyLine = %q, want %q", got, want)
	}

	basePix, bw, bh := renderLinuxMetricsRGBA(base)
	stagePix, sw, sh := renderLinuxMetricsRGBA(withStages)
	if bw != sw {
		t.Fatalf("width mismatch: base=%d stage=%d", bw, sw)
	}
	if sh <= bh {
		t.Fatalf("expected taller HUD with stage latency footer: base=%d stage=%d", bh, sh)
	}
	if len(basePix) != 4*bw*bh || len(stagePix) != 4*sw*sh {
		t.Fatalf("unexpected buffer sizes: base=%d stage=%d", len(basePix), len(stagePix))
	}
	// Verify footer area actually rendered non-background pixels.
	bgR, bgG, bgB := byte(24), byte(24), byte(27)
	foundText := false
	for y := bh; y < sh-1; y++ {
		for x := 1; x < sw-1; x++ {
			off := (y*sw + x) * 4
			if stagePix[off] != bgR || stagePix[off+1] != bgG || stagePix[off+2] != bgB {
				foundText = true
				break
			}
		}
		if foundText {
			break
		}
	}
	if !foundText {
		t.Fatal("expected stage latency text pixels in footer area")
	}
}
