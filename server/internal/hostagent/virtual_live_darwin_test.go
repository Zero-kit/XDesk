//go:build darwin && cgo

package hostagent

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/qstream"
)

// The live test creates an actual desktop output. It never stores or transmits
// video. Keep it opt-in even on machines that allow ScreenCaptureKit access.
type liveSink struct{}

func init() {
	if os.Getenv("XDESK_TEST_VIRTUAL_DISPLAY") == "1" {
		runtime.LockOSThread()
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("XDESK_TEST_VIRTUAL_DISPLAY") != "1" {
		os.Exit(m.Run())
	}
	var code int
	RunWithDisplayEvents(func() { code = m.Run() })
	os.Exit(code)
}

func (liveSink) WriteSample(media.Sample) error { return nil }
func (liveSink) WriteTracked(s media.Sample, first *atomic.Bool) error {
	if qstream.ContainsIDR(s.Data, false) {
		first.Store(true)
	}
	return nil
}
func waitLive(t *testing.T, what string, check func() bool) {
	t.Helper()
	start := time.Now()
	for time.Since(start) < 8*time.Second {
		if check() {
			t.Logf("%s after %s", what, time.Since(start).Round(time.Millisecond))
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("timeout: %s, displays=%+v", what, ListDisplays())
}

func livePeer(ctx context.Context) *peerSession {
	root, cancel := context.WithCancel(ctx)
	return &peerSession{rootCtx: root, cancel: cancel, videoTrack: liveSink{}, targetFPS: 30, targetBitrateKbps: 5000}
}
func liveFrame(p *peerSession, id uint32) bool {
	p.capLock.Lock()
	defer p.capLock.Unlock()
	select {
	case <-p.capDone:
		return false
	default:
	}
	return p.activeDisplayID == id && p.firstFrame != nil && p.firstFrame.Load()
}
func TestMacVirtualDisplayLive(t *testing.T) {
	if os.Getenv("XDESK_TEST_VIRTUAL_DISPLAY") != "1" {
		t.Skip("requires opt-in, a physical screen and screen recording permission")
	}
	base, ok := displaySnapshot()
	if !ok || len(base) != 1 || !base[0].IsMain {
		t.Fatalf("requires exactly one primary display: %+v", base)
	}
	main := base[0].ID
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &Agent{cfg: Config{AutoVirtualDisplay: true}, peers: map[string]*peerSlot{}}
	p := livePeer(ctx)
	a.peers["first"] = &peerSlot{peer: p}
	if os.Getenv("XDESK_LIVE_CHILD") == "" {
		// The observer must never own a ScreenCaptureKit session. Run the
		// normal host and crash checks as separate, non-overlapping processes.
		crashLive(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestMacVirtualDisplayLive$", "-test.v", "-test.timeout=60s")
		cmd.Env = append(os.Environ(), "XDESK_LIVE_CHILD=normal")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		crashLive(t)
		waitLive(t, "original desktop restored", func() bool {
			ds, ok := displaySnapshot()
			return ok && len(ds) == 1 && reflect.DeepEqual(ds[0], base[0])
		})
		return
	}
	if os.Getenv("XDESK_LIVE_CHILD") == "1" {
		defer SetVirtualDisplay(false, 0, 0, 0)
		a.extendDisplay(p, 1920, 1080)
		id := a.extension.owned
		if id == 0 {
			t.Fatal("child extension failed")
		}
		waitLive(t, "child virtual keyframe", func() bool { return liveFrame(p, id) })
		fmt.Printf("READY %d\n", id)
		time.Sleep(15 * time.Second)
		t.Fatal("parent missed crash test")
	}
	t.Logf("baseline %+v", base)
	stopEvents := displayEvents()
	defer SetVirtualDisplay(false, 0, 0, 0)
	for _, mode := range [][3]int{{3840, 2160, 60}, {2560, 1440, 120}} {
		before := displayEpoch()
		id := SetVirtualDisplay(true, mode[0], mode[1], mode[2])
		if id == 0 {
			t.Fatal("create failed")
		}
		waitLive(t, "attached", func() bool { return hasDisplay(ListDisplays(), id) })
		time.Sleep(1200 * time.Millisecond)
		t.Logf("requested %v got %+v epoch=%d", mode, ListDisplays(), displayEpoch())
		waitLive(t, "active mode and callback", func() bool {
			for _, d := range ListDisplays() {
				if d.ID == id && d.IsVirtual && !d.IsMain && d.Width == mode[0] && d.Height == mode[1] && d.RefreshRate == mode[2] && displayEpoch() > before {
					return true
				}
			}
			return false
		})
		SetVirtualDisplay(false, 0, 0, 0)
		waitLive(t, "normal release", func() bool { return len(ListDisplays()) == 1 && !hasDisplay(ListDisplays(), id) })
	}
	stopEvents()
	q := livePeer(ctx)
	a.peers["second"] = &peerSlot{peer: q}
	stop := a.watchDisplays(ctx)
	defer stop()
	defer p.cancel()
	defer q.cancel()
	a.startCapture(p, true)
	waitLive(t, "primary keyframe", func() bool { return liveFrame(p, main) })
	a.extendDisplay(p, 1920, 1080)
	a.extension.mu.Lock()
	id := a.extension.owned
	a.extension.mu.Unlock()
	if id == 0 {
		t.Fatal("extend failed")
	}
	a.extendDisplay(q, 1920, 1080)
	waitLive(t, "two virtual keyframes", func() bool { return liveFrame(p, id) && liveFrame(q, id) })
	a.selectDisplay(p, main)
	waitLive(t, "first peer back", func() bool { return liveFrame(p, main) && liveFrame(q, id) })
	time.Sleep(2 * time.Second)
	if !hasDisplay(ListDisplays(), id) {
		t.Fatal("second peer lost display")
	}
	a.selectDisplay(q, main)
	waitLive(t, "both back", func() bool { return liveFrame(p, main) && liveFrame(q, main) })
	waitLive(t, "last reference released", func() bool { return len(ListDisplays()) == 1 })
	// Seed the recovery path with a real virtual screen while the built-in
	// display stays online. Let the normal watcher perform both migrations.
	func() {
		a.extension.mu.Lock()
		defer a.extension.mu.Unlock()
		id = SetVirtualDisplay(true, 1920, 1080, 60)
		if id == 0 {
			t.Fatal("recovery screen missing")
		}
		a.extension.automatic = id
		displays := ListDisplays()
		a.selectOutput(p, id, displays)
		a.selectOutput(q, id, displays)
		waitLive(t, "both ready for automatic recovery", func() bool { return liveFrame(p, id) && liveFrame(q, id) })
	}()
	waitLive(t, "automatic return", func() bool { return liveFrame(p, main) && liveFrame(q, main) && len(ListDisplays()) == 1 })
	p.cancel()
	q.cancel()
	for _, peer := range []*peerSession{p, q} {
		peer.capLock.Lock()
		done := peer.capDone
		peer.capLock.Unlock()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Fatal("capture shutdown stalled")
		}
	}
}
func crashLive(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestMacVirtualDisplayLive$", "-test.timeout=25s")
	cmd.Env = append(os.Environ(), "XDESK_LIVE_CHILD=1")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	scan := bufio.NewScanner(stdout)
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "READY ") {
			t.Log(line)
			continue
		}
		id, err := strconv.ParseUint(strings.TrimPrefix(line, "READY "), 10, 32)
		if err != nil || !hasDisplay(ListDisplays(), uint32(id)) {
			t.Fatal("child output missing")
		}
		t.Logf("SIGKILL child %d with active screen %d", cmd.Process.Pid, id)
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		if cmd.Wait() == nil {
			t.Fatal("expected abnormal exit")
		}
		waitLive(t, "crash release", func() bool { return len(ListDisplays()) == 1 && !hasDisplay(ListDisplays(), uint32(id)) })
		return
	}
	t.Fatal("child never ready")
}

// Exercise concurrent native encoders with no external controller and no files.
type liveCounter struct{ keys atomic.Uint64 }

func (s *liveCounter) WriteSample(sample media.Sample) error {
	if qstream.ContainsIDR(sample.Data, false) {
		s.keys.Add(1)
	}
	return nil
}

func TestMacConcurrentCaptureLive(t *testing.T) {
	if os.Getenv("XDESK_TEST_VIRTUAL_DISPLAY") != "1" {
		t.Skip("requires opt-in and screen recording permission")
	}
	ds, ok := displaySnapshot()
	if !ok || len(ds) == 0 {
		t.Fatal("no display")
	}
	main := physicalTarget(ds, 0)
	if main == 0 {
		t.Fatal("physical display required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := NewAgent(Config{})
	stop := a.watchDisplays(ctx)
	defer stop()
	var sessions [3]*peerSession
	var counters [3]liveCounter
	for i := range sessions {
		p := livePeer(ctx)
		p.videoTrack = &counters[i]
		sessions[i] = p
		a.peersMu.Lock()
		a.peers[strconv.Itoa(i)] = &peerSlot{peer: p}
		a.peersMu.Unlock()
		go a.startCapture(p, true)
	}
	waitLive(t, "three simultaneous keyframes", func() bool {
		for i, p := range sessions {
			if !liveFrame(p, main) || counters[i].keys.Load() == 0 {
				return false
			}
		}
		return true
	})
	sessions[0].cancel()
	a.startCapture(sessions[1], false)
	baseline := counters[2].keys.Load()
	sessions[2].requestKeyframe()
	waitLive(t, "remaining peers after disconnect and sibling restart", func() bool {
		return liveFrame(sessions[1], main) && liveFrame(sessions[2], main) && counters[1].keys.Load() >= 2 && counters[2].keys.Load() > baseline
	})
	// Cancel during another stream startup, while its sibling is still active.
	a.startCapture(sessions[1], false)
	start := time.Now()
	cancel()
	stop()
	for _, p := range sessions {
		p.capLock.Lock()
		done := p.capDone
		p.capLock.Unlock()
		select {
		case <-done:
		default:
			t.Fatal("capture outlived shutdown")
		}
	}
	if n := capture.ActiveMacCaptures(); n != 0 {
		t.Errorf("%d active capture callbacks after shutdown", n)
	}
	t.Logf("shutdown with active captures in %s", time.Since(start).Round(time.Millisecond))
}
