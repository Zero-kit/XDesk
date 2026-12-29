package hostagent

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
	"golang.org/x/sys/unix"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/capturetest"
	"xdesk/server/internal/stream"
)

func TestLiveWaylandControlHandshakeDeadline(t *testing.T) {
	conn, _ := newWaylandTestSocketPair(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	video := &liveWaylandVideo{ctx: ctx, portal: &waylandPortal{}}
	if used, err := video.control(conn); used || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("unresponsive helper started control: used=%t err=%v", used, err)
	}
}

func TestLiveWaylandControlClearsHandshakeDeadline(t *testing.T) {
	conn, helper := newWaylandTestSocketPair(t)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	video := &liveWaylandVideo{ctx: ctx, portal: &waylandPortal{}}
	result := make(chan error, 1)
	go func() {
		used, err := video.control(conn)
		if !used {
			err = errors.New("control did not start")
		}
		result <- err
	}()
	var ready [1]byte
	if _, err := helper.Write([]byte{'R'}); err != nil {
		t.Fatal(err)
	}
	if _, err := helper.Read(ready[:]); err != nil || ready[0] != 'R' {
		t.Fatalf("expected control handshake acknowledgement, got %q: %v", ready, err)
	}
	if err := <-result; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := helper.Write([]byte{'R'}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(ready[:]); err != nil {
		t.Fatalf("handshake deadline remained installed: %v", err)
	}
}

func TestLiveWaylandReportsAppliedRateOnFrame(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var rates []int
	ctx = capture.WithObserver(ctx, func(s capture.State) {
		if s.FPS != 120 || s.EncodedCodec != codecH264 || !s.CursorIncluded {
			t.Errorf("unexpected profile %+v", s)
		}
		rates = append(rates, s.Bitrate)
	})
	video := &liveWaylandVideo{ctx: ctx, portal: &waylandPortal{cursorMode: portalCursorEmbedded}, track: new(recordingSampleWriter)}
	video.fps.Store(120)
	frame := media.Sample{Data: []byte{0, 0, 1, 0x41, 0x80}}
	for _, rate := range []int32{3600, 3600, 1500, 1500, 4200} {
		video.rate.Store(rate)
		if err := video.WriteSample(frame); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	video.rate.Store(5000)
	if video.WriteSample(frame) == nil || !slices.Equal(rates, []int{3600, 1500, 4200}) {
		t.Fatalf("acknowledged rates: %v", rates)
	}
}

type waylandTestFrames struct {
	data    bytes.Buffer
	frames  int
	keys    []int
	rates   chan int
	refresh chan struct{}
	stop    context.CancelFunc
	last    time.Time
	gap     time.Duration
}

func (s *waylandTestFrames) WriteSample(frame media.Sample) error {
	s.frames++
	s.data.Write(frame.Data)
	now := time.Now()
	if !s.last.IsZero() {
		s.gap = max(s.gap, now.Sub(s.last))
	}
	s.last = now
	if stream.DecoderAccessUnitReady(frame.Data, false) {
		s.keys = append(s.keys, s.frames)
	}
	if s.rates == nil {
		if s.frames == 12 {
			s.stop()
		}
		return nil
	}
	switch s.frames {
	case 10:
		s.rates <- 1000
	case 26:
		s.refresh <- struct{}{}
	case 36:
		s.rates <- 3200
	case 55:
		s.stop()
	}
	return nil
}

// The opt-in fixture supplies a dedicated PipeWire instance with a synthetic
// 60 Hz node. Simulate the portal by granting exactly one fresh remote using
// SCM_RIGHTS. Never look up or connect to the system PipeWire socket.
func TestWaylandLiveGStreamerPipeWire(t *testing.T) {
	socket := os.Getenv("XDESK_TEST_PIPEWIRE_SOCKET")
	if socket == "" {
		t.Skip("set XDESK_TEST_PIPEWIRE_SOCKET and XDESK_TEST_PIPEWIRE_NODE for the synthetic PipeWire fixture")
	}
	for _, mode := range []string{"live", "compatibility"} {
		t.Run(mode, func(t *testing.T) { testWaylandPipeWire(t, socket, mode == "live") })
	}
}

func newWaylandPipeWire(t *testing.T, ctx context.Context, socket string, maxOpens int32) (*waylandPortal, func() int32) {
	t.Helper()
	node, err := strconv.ParseUint(os.Getenv("XDESK_TEST_PIPEWIRE_NODE"), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	end := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "test portal")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c.(*net.UnixConn)
	}
	portal := &waylandPortal{ctx: ctx, node: uint32(node), conn: end(pair[0]), cursorMode: portalCursorEmbedded}
	grant := end(pair[1])
	var requests atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		var msg [1]byte
		for {
			if _, err := grant.Read(msg[:]); err != nil {
				return
			}
			if requests.Add(1) > maxOpens || msg[0] != 'F' {
				grant.Write([]byte("E"))
				continue
			}
			mediaConn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
			if err != nil {
				grant.Write([]byte("E"))
				continue
			}
			file, err := mediaConn.File()
			mediaConn.Close()
			if err != nil {
				grant.Write([]byte("E"))
				continue
			}
			grant.WriteMsgUnix([]byte("F"), unix.UnixRights(int(file.Fd())), nil)
			file.Close()
		}
	}()
	t.Cleanup(func() { grant.Close(); <-done })
	return portal, requests.Load
}

func testWaylandPipeWire(t *testing.T, socket string, live bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	portal, opened := newWaylandPipeWire(t, ctx, socket, 1)
	out := &waylandTestFrames{rates: make(chan int, 1), refresh: make(chan struct{}, 1), stop: cancel}
	gst, err := exec.LookPath("gst-launch-1.0")
	if err != nil {
		t.Fatal(err)
	}
	if !live {
		// No Python helper is available after the grant. The unconsumed
		// descriptor must still suffice for the gst-launch fallback.
		t.Setenv("PATH", t.TempDir())
		out.rates = nil
	}
	var applied []int
	ctx = capture.WithOptions(ctx, capture.Options{Bitrate: out.rates, Refresh: out.refresh})
	ctx = capture.WithObserver(ctx, func(s capture.State) { applied = append(applied, s.Bitrate) })
	err = runWaylandGStreamerPipeWire(ctx, gst, portal, out, 60, 2400)
	t.Logf("remote opens=%d, frames=%d, applied rates=%v, keys=%v, longest interval=%s, result=%v", opened(), out.frames, applied, out.keys, out.gap, err)
	if !live {
		if opened() != 1 || out.frames != 12 || !slices.Equal(applied, []int{2400}) {
			t.Fatal("missing compatibility capture or duplicate portal request")
		}
		return
	}
	if opened() != 1 || out.frames != 55 || !slices.Equal(applied, []int{2400, 1000, 3200}) || len(out.keys) < 2 || out.keys[0] != 1 || out.keys[1] <= 26 || out.keys[1] >= 45 {
		t.Fatal("expected one active portal and an independent keyframe before the natural GOP")
	}
	if os.Getenv("XDESK_TEST_FFMPEG") != "" {
		decoded := capturetest.SyntheticVideo(t, out.data.Bytes(), "-xerror", "-f", "h264", "-i", "pipe:0", "-f", "framemd5", "pipe:1")
		if n := strings.Count(string(decoded), "\n0,"); n != out.frames {
			t.Fatalf("decoded %d/%d frames", n, out.frames)
		}
	}
}
