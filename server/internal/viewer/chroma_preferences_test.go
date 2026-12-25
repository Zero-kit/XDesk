package viewer

import "testing"

func TestChromaPreferenceSurvivesTransportHandover(t *testing.T) {
	relay := NewSession(Config{ParallelDirect: true, Chroma444: true}, Callbacks{})
	direct := NewSession(Config{Chroma444: true}, Callbacks{})
	relay.handover.active.Store(direct)

	relay.SetChroma444(false)
	if relay.chroma444.Load() || direct.chroma444.Load() {
		t.Fatal("4:2:0 fallback must apply to both the active route and the relay")
	}

	relay.handover.active.Store(nil)
	if relay.routed().chroma444.Load() {
		t.Fatal("returning to the relay restored 4:4:4")
	}
}
