package hostagent

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestHotplugDebounce(t *testing.T) {
	var state topology
	start := time.Unix(1, 0)
	if state.stable(start, 1, nil, true) || state.stable(start.Add(700*time.Millisecond), 2, nil, true) || state.stable(start.Add(time.Second), 2, nil, true) {
		t.Fatal("unstable topology")
	}
	if !state.stable(start.Add(1450*time.Millisecond), 2, nil, true) {
		t.Fatal("expected stable empty list")
	}
	if state.stable(start.Add(2*time.Second), 2, nil, false) || state.stable(start.Add(3*time.Second), 2, nil, true) {
		t.Fatal("enumeration error must reset debounce")
	}
	if state.stable(start.Add(4*time.Second), 2, []DisplayInfo{{ID: 1}}, true) {
		t.Fatal("polling change must restart debounce")
	}
}

func TestPhysicalRecovery(t *testing.T) {
	ds := []DisplayInfo{{ID: 7, IsMain: true}, {ID: 9, IsVirtual: true}}
	if physicalTarget(ds, 7) != 0 {
		t.Fatal("virtual output selected")
	}
	ds = append(ds, DisplayInfo{ID: 2}, DisplayInfo{ID: 3, IsMain: true})
	if physicalTarget(ds, 7) != 3 {
		t.Fatal("expected main physical output")
	}
	if (Config{}).virtualHz() != 60 || (Config{VirtualDisplayHz: 90}).virtualHz() != 60 || (Config{VirtualDisplayHz: 120}).virtualHz() != 120 {
		t.Fatal("refresh rate")
	}
}

func TestMigrationWaitsForEveryCapture(t *testing.T) {
	peer := func() *peerSession {
		return &peerSession{rootCtx: context.Background(), capDone: make(chan struct{}), activeDisplayID: 2, migratingFrom: 7, firstFrame: new(atomic.Bool)}
	}
	p, q := peer(), peer()
	a := Agent{peers: map[string]*peerSlot{"p": {peer: p}, "q": {peer: q}, "files": {peer: &peerSession{headless: true}}}}
	ready := func() bool { return newDisplayWatch(&a).routeCaptures([]DisplayInfo{{ID: 2}}, 2, 7, false) }
	p.firstFrame.Store(true)
	writer := capture.Observe(capture.WithFirstFrame(q.rootCtx, q.firstFrame), &recordingSampleWriter{}, "test", 60, 5000, 0, codecH264)
	_ = writer.WriteSample(media.Sample{})
	if ready() {
		t.Fatal("empty frame")
	}
	_ = writer.WriteSample(media.Sample{Data: []byte{1}})
	if !ready() {
		t.Fatal("both peers active")
	}
	q.firstFrame = new(atomic.Bool)
	if ready() {
		t.Fatal("stale generation")
	}
	q.firstFrame.Store(true)
	close(q.capDone)
	if ready() {
		t.Fatal("stopped capture")
	}
}

type simulatedDisplays struct {
	*displayWatch
	outputs          []DisplayInfo
	epoch            uint64
	creates, removes int
	now              time.Time
}

func simulation() *simulatedDisplays {
	a := &Agent{cfg: Config{AutoVirtualDisplay: true}, peers: map[string]*peerSlot{}}
	s := &simulatedDisplays{displayWatch: newDisplayWatch(a), now: time.Unix(1, 0)}
	s.epochNow = func() uint64 { return s.epoch }
	s.snapshot = func() ([]DisplayInfo, bool) { return s.outputs, true }
	s.set = func(on bool, w, h, hz int) uint32 {
		if !on {
			s.removes++
			return 0
		}
		s.creates++
		return 7
	}
	s.switchTo = func(ps *peerSession, id uint32) {
		ps.activeDisplayID = id
		ps.firstFrame = new(atomic.Bool)
		ps.capDone = make(chan struct{})
	}
	return s
}

func (s *simulatedDisplays) peer(name string, id uint32) *peerSession {
	ctx, cancel := context.WithCancel(context.Background())
	p := &peerSession{rootCtx: ctx, cancel: cancel}
	s.switchTo(p, id)
	s.agent.peers[name] = &peerSlot{peer: p}
	return p
}

func (s *simulatedDisplays) advance(d time.Duration) {
	s.now = s.now.Add(d)
	s.poll(s.now)
}

func (s *simulatedDisplays) change(ds ...DisplayInfo) {
	s.outputs = ds
	s.epoch++
	s.advance(time.Millisecond)
	s.advance(750 * time.Millisecond)
}

func TestUnplugWhileRecovering(t *testing.T) {
	s := simulation()
	v, d := DisplayInfo{ID: 7, IsVirtual: true}, DisplayInfo{ID: 2, IsMain: true}
	a, b := s.peer("a", 2), s.peer("b", 2)
	s.change(d)
	s.change()
	s.change(v)
	if s.creates != 1 || a.activeDisplayID != 7 || b.activeDisplayID != 7 {
		t.Fatal("both should use one virtual output")
	}
	s.change(v, d)
	a.firstFrame.Store(true)
	stale := b.firstFrame
	s.advance(6 * time.Second)
	if a.activeDisplayID != 2 || b.activeDisplayID != 7 || s.removes != 0 {
		t.Fatal("rollback should only affect the failed peer")
	}
	s.change(v)
	if a.activeDisplayID != 7 {
		t.Fatal("backoff masked a second unplug")
	}
	s.change(d, v)
	a.firstFrame.Store(true)
	stale.Store(true)
	s.advance(time.Second)
	if s.removes != 0 {
		t.Fatal("late frame released a new generation")
	}
	b.cancel()
	s.advance(time.Second)
	if s.removes != 1 {
		t.Fatal("disconnected peer blocked retirement")
	}
	s.close()
	if s.removes != 1 {
		t.Fatal("double removal")
	}
}

func TestManualOutputOwnership(t *testing.T) {
	s := simulation()
	m := &s.agent.extension
	m.owned = 7
	a, b := s.peer("a", 7), s.peer("b", 7)
	m.retain(a, 7)
	m.retain(b, 7)
	v, d := DisplayInfo{ID: 7, IsVirtual: true}, DisplayInfo{ID: 2, IsMain: true}
	s.change(v, d)
	a.cancel()
	s.advance(time.Second)
	if s.removes != 0 || b.activeDisplayID != 7 {
		t.Fatal("shared extension lost")
	}
	m.retain(b, 2)
	b.activeDisplayID = 2
	b.migratingFrom = 7
	s.advance(time.Second)
	if s.removes != 0 {
		t.Fatal("manual move not yet confirmed")
	}
	b.firstFrame.Store(true)
	s.advance(time.Second)
	if s.removes != 1 {
		t.Fatal("switching away should release the last reference")
	}
}

func TestManualBecomesOnlyOutput(t *testing.T) {
	s := simulation()
	s.agent.extension.owned = 7
	s.change(DisplayInfo{ID: 7, IsVirtual: true})
	if s.creates != 0 || s.removes != 0 || s.agent.extension.automatic != 7 {
		t.Fatal("only remaining screen should stay active")
	}
	s.close()
	if s.removes != 1 {
		t.Fatal("shutdown leaked output")
	}
}

func TestHotplugRevalidatesBeforeCreateAndRemove(t *testing.T) {
	s := simulation()
	d := DisplayInfo{ID: 2, IsMain: true}
	v := DisplayInfo{ID: 7, IsVirtual: true}
	reads := 0
	s.snapshot = func() ([]DisplayInfo, bool) {
		reads++
		if reads == 3 {
			return []DisplayInfo{d}, true
		}
		return s.outputs, true
	}
	s.change()
	if s.creates != 0 {
		t.Fatal("created after reconnect")
	}
	s.agent.extension.automatic = 7
	reads = 0
	s.change(d, v)
	if s.removes != 0 {
		t.Fatal("removed after topology changed")
	}
	s.close()
	if s.removes != 1 {
		t.Fatal("close must release owned screen")
	}
}

func TestUnrelatedSessionAndExternalOutput(t *testing.T) {
	s := simulation()
	s.change(DisplayInfo{ID: 9, IsVirtual: true})
	if s.creates != 0 {
		t.Fatal("external screen ignored")
	}
	s.agent.extension.automatic = 7
	p := s.peer("independent", 2)
	s.change(DisplayInfo{ID: 2}, DisplayInfo{ID: 7, IsVirtual: true})
	if s.removes != 1 || p.activeDisplayID != 2 {
		t.Fatal("unrelated stalled session blocked cleanup")
	}
}

func TestRelayConfirmationAfterWrite(t *testing.T) {
	w := &wsSampleWriter{ctx: context.Background(), ch: make(chan relayFrame, 1), frameType: 1, startTime: time.Now()}
	first := new(atomic.Bool)
	p := &peerSession{}
	send := func(n byte) {
		t.Helper()
		if err := capture.WriteCapture(w, media.Sample{Data: []byte{0, 0, 0, 1, n, 1, 2}}, first); err != nil {
			t.Fatal(err)
		}
	}
	send(0x67)
	(<-w.ch).sent(p)
	send(0x41)
	send(0x65)
	if first.Load() {
		t.Fatal("headers, delta or enqueue confirmed capture")
	}
	(<-w.ch).sent(p)
	if !first.Load() {
		t.Fatal("sent keyframe missed")
	}
}

func TestParallelDisplaySwitch(t *testing.T) {
	s := simulation()
	s.peer("left", 7)
	s.peer("right", 7)
	entered := make(chan struct{}, 2)
	resume := make(chan struct{})
	done := make(chan struct{})
	s.switchTo = func(p *peerSession, id uint32) { entered <- struct{}{}; <-resume }
	go func() { defer close(done); s.routeCaptures([]DisplayInfo{{ID: 2}}, 2, 7, false) }()
	defer func() { close(resume); <-done }()
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("peer migration serialized")
		}
	}
}

func TestSameIDRecoveryAndAutoDisabled(t *testing.T) {
	s := simulation()
	s.agent.cfg.AutoVirtualDisplay = false
	p := s.peer("desktop", 2)
	close(p.capDone)
	s.change()
	s.change(DisplayInfo{ID: 2})
	if s.creates != 0 || s.removes != 0 {
		t.Fatal("auto display disabled")
	}
	select {
	case <-p.capDone:
		t.Fatal("capture remained stopped after reconnect")
	default:
	}
}

func TestCloseManualWhileActive(t *testing.T) {
	s := simulation()
	s.agent.extension.owned = 7
	s.agent.extension.retain(s.peer("a", 7), 7)
	s.close()
	s.close()
	s.change()
	if s.creates != 0 || s.removes != 1 || len(s.agent.extension.users) > 0 {
		t.Fatal("leak or recreation after shutdown")
	}
}

func TestExtensionTabSurvivesSwitchUntilDisconnect(t *testing.T) {
	s := simulation()
	m := &s.agent.extension
	m.owned = 7
	p := s.peer("creator", 7)
	m.pin(p)
	m.retain(p, 7)
	s.change(DisplayInfo{ID: 2, IsMain: true}, DisplayInfo{ID: 7, IsVirtual: true})
	m.retain(p, 2)
	p.activeDisplayID = 2
	p.firstFrame.Store(true)
	s.advance(5 * time.Second)
	if s.removes != 0 || m.users[p] || p.activeDisplayID != 2 {
		t.Fatal("returning to primary should preserve the extension without redirecting capture")
	}
	p.cancel()
	s.advance(2 * time.Second)
	if s.removes != 1 || m.inUse() {
		t.Fatal("temporary screen leaked after disconnect")
	}
}

func TestRemovingVirtualDisplayKeepsAnotherOutput(t *testing.T) {
	first := DisplayInfo{ID: 7, IsMain: true, IsVirtual: true}
	second := DisplayInfo{ID: 9, IsVirtual: true}
	physical := DisplayInfo{ID: 2}
	if got := remainingDisplay([]DisplayInfo{first}, first.ID); got != 0 {
		t.Fatalf("last virtual display is removable via %d", got)
	}
	if got := remainingDisplay([]DisplayInfo{first, second}, first.ID); got != second.ID {
		t.Fatalf("headless machine should fall back to second virtual display, got %d", got)
	}
	if got := remainingDisplay([]DisplayInfo{first, second, physical}, first.ID); got != physical.ID {
		t.Fatalf("expected the physical display when available, got %d", got)
	}
}

func TestDisplaySnapshotUsesAnArrayAndScopesRemoval(t *testing.T) {
	ps := &peerSession{rootCtx: context.Background(), relayCtrlCh: make(chan []byte, 1)}
	a := &Agent{}
	a.sendDisplaySnapshot(ps, nil)
	var packet struct {
		Displays json.RawMessage `json:"displays"`
		ActiveID uint32          `json:"active_id"`
	}
	if err := json.Unmarshal((<-ps.relayCtrlCh)[1:], &packet); err != nil || string(packet.Displays) != "[]" || packet.ActiveID != 0 {
		t.Fatalf("empty inventory: %+v (%v)", packet, err)
	}
	ps.manualDisplays.Store(uint32(2), true)
	a.sendDisplaySnapshot(ps, []DisplayInfo{{ID: 1, IsMain: true}, {ID: 2, Managed: true}, {ID: 3, Managed: true}})
	if err := json.Unmarshal((<-ps.relayCtrlCh)[1:], &packet); err != nil || packet.ActiveID != 1 {
		t.Fatalf("inventory: %+v (%v)", packet, err)
	}
	var displays []struct {
		Removable bool `json:"removable"`
	}
	if err := json.Unmarshal(packet.Displays, &displays); err != nil || len(displays) != 3 ||
		displays[0].Removable || !displays[1].Removable || displays[2].Removable {
		t.Fatalf("display capabilities: %+v (%v)", displays, err)
	}
}
