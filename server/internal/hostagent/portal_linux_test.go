package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"
	hostinput "xdesk/server/internal/hostagent/input"

	"github.com/pion/webrtc/v4/pkg/media"
	"golang.org/x/sys/unix"
)

func newWaylandTestSocketPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "mock portal")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(time.Second))
		return c.(*net.UnixConn)
	}
	return endpoint(pair[0]), endpoint(pair[1])
}

func TestPortalPipeWireDescriptor(t *testing.T) {
	client, server := newWaylandTestSocketPair(t)
	p := &waylandPortal{conn: client, granted: 1}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if _, err := writer.Write([]byte("X")); err != nil {
		t.Fatal(err)
	}
	// Pointer permission is absent, so the first packet received must be F.
	p.send('R', 1, 2)
	done := make(chan error, 1)
	go func() {
		var buf [17]byte
		n, err := server.Read(buf[:])
		if err == nil {
			_, _, err = server.WriteMsgUnix(buf[:n], unix.UnixRights(int(reader.Fd())), nil)
		}
		done <- err
	}()
	file, err := p.PipewireFD()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if n, err := file.Read(b[:]); err != nil || n != 1 || b[0] != 'X' {
		t.Fatalf("missing portal FD %q: %v", b, err)
	}
}

func TestPortalInputContinuesWhileDescriptorReplyIsPending(t *testing.T) {
	client, server := newWaylandTestSocketPair(t)
	p := &waylandPortal{conn: client, granted: 3}
	result := make(chan error, 1)
	go func() {
		file, err := p.PipewireFD()
		if file != nil {
			_ = file.Close()
		}
		result <- err
	}()
	var buf [17]byte
	if n, err := server.Read(buf[:]); err != nil || n != 1 || buf[0] != 'F' {
		t.Fatalf("expected descriptor request, got %q: %v", buf[:n], err)
	}
	go p.send('K', 65, 0)
	if n, err := server.Read(buf[:]); err != nil || n != len(buf) || buf[0] != 'K' {
		t.Fatalf("input stalled while waiting for descriptor: %q, %v", buf[:n], err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if _, _, err := server.WriteMsgUnix([]byte{'F'}, unix.UnixRights(int(reader.Fd())), nil); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestPortalSerializesInputAndDescriptorWrites(t *testing.T) {
	client, server := newWaylandTestSocketPair(t)
	p := &waylandPortal{conn: client, granted: 3}
	inputDone, requestDone := make(chan struct{}), make(chan struct{})
	p.writeMu.Lock()
	go func() {
		defer close(inputDone)
		p.send('K', 65, 1)
	}()
	go func() {
		defer close(requestDone)
		file, _ := p.PipewireFD()
		if file != nil {
			_ = file.Close()
		}
	}()
	var buf [17]byte
	_ = server.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
	_, err := server.Read(buf[:])
	p.writeMu.Unlock()
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("write escaped the shared lock: %v", err)
	}
	_ = server.SetDeadline(time.Now().Add(time.Second))
	for range 2 {
		n, err := server.Read(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 && buf[0] == 'F' {
			// A compositor rejection ends this test request without a file.
			if _, err := server.Write([]byte{'E'}); err != nil {
				t.Fatal(err)
			}
		} else if n != len(buf) || buf[0] != 'K' {
			t.Fatalf("unexpected packet %q", buf[:n])
		}
	}
	<-inputDone
	<-requestDone
}

func TestWaylandCursorLockAndRestore(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	ps := &peerSession{rootCtx: ctx, relayCtrlCh: make(chan []byte, 16), applied: capture.State{Pipeline: "Wayland (PipeWire+GStreamer)"}}
	ps.portal.Store(blockedPortalInput)
	done := make(chan struct{})
	go func() { defer close(done); new(Agent).runSmartMouseLoop(ctx, ps) }()
	defer func() { cancel(); <-done }()
	next := func(locked bool, x, y int) {
		t.Helper()
		select {
		case frame := <-ps.relayCtrlCh:
			var packet struct {
				Type   string
				Locked bool
				X, Y   *int
			}
			if len(frame) < 2 || json.Unmarshal(frame[1:], &packet) != nil || packet.Type != "cursor.state" || packet.Locked != locked {
				t.Fatalf("unexpected cursor %q", frame)
			}
			if x < 0 {
				if packet.X != nil || packet.Y != nil {
					t.Fatalf("unavailable position must not warp: %q", frame)
				}
			} else if packet.X == nil || packet.Y == nil || *packet.X != x || *packet.Y != y {
				t.Fatalf("incorrect normalized coordinates %q", frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing cursor state")
		}
	}
	next(false, -1, -1)
	bounds := image.Rect(0, 0, 1920, 1080)
	hidden := &portalInput{cursor: func() hostinput.Observation {
		return hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: false, X: 1919, Y: 0}, Bounds: bounds, WarpTarget: bounds}
	}}
	ps.portal.Store(hidden)
	next(true, 65535, 0)
	start := time.Now()
	ps.portal.Store(&portalInput{cursor: func() hostinput.Observation {
		return hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true, X: 0, Y: 1079}, Bounds: bounds, WarpTarget: bounds}
	}})
	next(false, 0, 65535)
	if time.Since(start) < hostinput.UnlockDelay-time.Millisecond {
		t.Fatal("unlock skipped debounce")
	}
	ps.portal.Store(hidden)
	next(true, 65535, 0)
	ps.portal.Store(blockedPortalInput)
	next(false, -1, -1)
}

type fakePortalCursor struct{ point image.Point }

func (c *fakePortalCursor) read() hostinput.Observation {
	bounds := image.Rect(0, 0, 1920, 1080)
	return hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true, X: c.point.X, Y: c.point.Y}, Bounds: bounds, WarpTarget: bounds}
}
func (*fakePortalCursor) close() {}

func TestWaylandCursorAuthorizationAndMotion(t *testing.T) {
	ctx, revoke := context.WithCancel(t.Context())
	defer revoke()
	cursor := &fakePortalCursor{}
	p := &waylandPortal{ctx: ctx, cursorStarted: true, watch: cursor}
	for _, grant := range []struct{ mode, devices uint32 }{{4, 1}, {2, 3}, {1, 3}, {4, 0}} {
		p.cursorMode, p.granted = grant.mode, grant.devices
		if o := p.readCursor(); !o.Bounds.Empty() || !o.CursorShowing {
			t.Fatalf("unauthorized cursor: %+v", o)
		}
	}
	p.cursorMode, p.granted = 4, 2
	var d hostinput.SmartMouseDetector
	for i := range 240 {
		cursor.point = image.Pt(i*8, 540)
		o := p.readCursor()
		if o.X != cursor.point.X || o.Bounds.Empty() {
			t.Fatal("missing portal coordinates")
		}
		if st, _ := d.Observe(o, int64(i*8)); st.Locked {
			t.Fatalf("ordinary desktop motion triggered a lock at %d", i)
		}
	}
	ps := &peerSession{rootCtx: t.Context()}
	old := &portalInput{cursor: p.readCursor}
	ps.portal.Store(old)
	released := make(chan struct{}, 1)
	inputs := heldInputs{send: func(c heldControl, down bool) {
		if !down {
			released <- struct{}{}
		}
	}}
	inputs.set(ps, heldControl{button: 0}, true)
	end := p.releaseOnClose(&inputs, ps, old)
	revoke()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("revocation did not release input")
	}
	if ps.portal.Load() != blockedPortalInput || !p.readCursor().Bounds.Empty() {
		t.Fatal("cursor or input survived revocation")
	}
	end()
	if len(inputs.owners) != 0 || len(released) != 0 {
		t.Fatal("late teardown repeated a release")
	}
}

func TestWaylandCursorConfirmationUsesNegotiatedMode(t *testing.T) {
	for _, requested := range []bool{false, true} {
		for _, mode := range []uint32{0, 1, 2, 4} {
			portal := &waylandPortal{cursorMode: mode}
			var state capture.State
			var first atomic.Bool
			ctx := capture.WithOptions(t.Context(), capture.Options{RemoteCursor: requested})
			ctx = capture.WithFirstFrame(ctx, &first)
			ctx = capture.WithObserver(ctx, func(s capture.State) { state = s })
			output := portal.observeCapture(ctx, &recordingSampleWriter{}, 60, 6000)
			if state.Pipeline != "" || first.Load() {
				t.Fatal("portal confirmed before video output")
			}
			if err := output.WriteSample(media.Sample{Data: []byte{1}}); err != nil {
				t.Fatal(err)
			}
			if !first.Load() || state.Pipeline == "" || state.CursorIncluded != (mode == 2) || capture.OptionsFrom(ctx).RemoteCursor != requested {
				t.Fatalf("requested=%t mode=%d state=%+v", requested, mode, state)
			}
		}
	}
}
