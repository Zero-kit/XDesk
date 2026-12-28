package viewer

import "testing"

func TestChromaWaitsForActiveMatchingEncoder(t *testing.T) {
	var reports [][2]bool
	s := NewSession(Config{ParallelDirect: true, Chroma444: true}, Callbacks{
		OnChroma444: func(requested, active bool) { reports = append(reports, [2]bool{requested, active}) },
	})
	send := func(payload string) { s.handleControlText([]byte(payload)) }
	send(`{"type":"stream.state","pipeline":"initial","requested_chroma_444":false}`)
	send(`{"type":"stream.state","requested_chroma_444":true}`)
	if len(reports) != 0 || !s.chroma444.Load() {
		t.Fatal("initial pipeline cleared the pending preference")
	}
	send(`{"type":"stream.state","pipeline":"encoder","requested_chroma_444":true,"chroma_444":true}`)
	send(`{"type":"stream.state","pipeline":"fallback","requested_chroma_444":true}`)
	send(`{"type":"stream.state","pipeline":"stale","requested_chroma_444":true,"chroma_444":true}`)
	s.handover.active.Store(NewSession(Config{}, Callbacks{}))
	send(`{"type":"stream.state","pipeline":"standby","requested_chroma_444":false}`)
	if len(reports) != 2 || reports[0] != [2]bool{true, true} || reports[1] != [2]bool{true, false} || s.chroma444.Load() {
		t.Fatalf("unexpected confirmed formats: %v", reports)
	}
}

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

func TestRemoteCursorFallbackRestoresLocalPointerOnce(t *testing.T) {
	reports := 0
	s := NewSession(Config{}, Callbacks{OnRemoteCursorUnavailable: func() { reports++ }})
	s.remoteCursor.Store(true)
	s.handleControlText([]byte("{\"type\":\"stream.state\",\"remote_cursor_unavailable\":true}"))
	if !s.remoteCursor.Load() || reports != 0 {
		t.Fatal("empty pipeline cleared cursor")
	}
	for range 2 {
		s.handleControlText([]byte("{\"type\":\"stream.state\",\"pipeline\":\"MFT\",\"remote_cursor_unavailable\":true}"))
	}
	if s.remoteCursor.Load() || reports != 1 {
		t.Fatalf("expected one fallback, got %d", reports)
	}
}
