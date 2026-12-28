package viewer

import "testing"

func TestNative444DecoderFallback(t *testing.T) {
	var notices int
	root := NewSession(Config{Codec: "av1", Chroma444: true}, Callbacks{})
	active := NewSession(root.cfg, Callbacks{OnNotice: func(string) { notices++ }})
	active.activeCodec = "H.264"
	root.handover = &nativeHandover{}
	original := root.VideoOwner()
	root.handover.active.Store(active)
	root.rejectNative444(original)
	if !root.chroma444.Load() || !active.chroma444.Load() {
		t.Fatal("stale callback modified the new route")
	}
	root.rejectNative444(root.VideoOwner())
	root.rejectNative444(root.VideoOwner())
	if root.chroma444.Load() || active.chroma444.Load() || notices != 1 {
		t.Fatal("expected one recovery on the active route")
	}
	if active.attempt.Load().codecRetry.Load() || active.codecRejected.Load() || active.preferH264.Load() || !active.cfg.Chroma444 {
		t.Fatal("AVC chroma fallback changed the codec, RTC track or saved preference")
	}
}
