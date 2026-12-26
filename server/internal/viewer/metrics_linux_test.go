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
