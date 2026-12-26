//go:build linux

package hostagent

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"xdesk/server/internal/messages"
)

const (
	portalCursorEmbedded = 2
	portalCursorMetadata = 4
)

// tryWaylandNativeCapture attempts native Wayland capture without X11:
// 1. xdg-desktop-portal ScreenCast + PipeWire via GStreamer (GNOME / KDE / wlroots)
// 2. wf-recorder H.264 video pipe (wlroots: Sway / Hyprland)
// A handled portal session must never fall back to an unselected source.
func tryWaylandNativeCapture(ctx context.Context, track SampleWriter, fps, bitrateKbps int) bool {
	if !isLinuxWayland() {
		return false
	}
	ctrl := controls(ctx)
	limited := func() {
		if ps := ctrl.peer; ps != nil && ctx.Err() == nil {
			msg, _ := messages.Marshal(map[string]any{"type": "shortcut.notice", "message": "wayland_input_limited"})
			ps.sendControl(ctx, msg, false, false)
		}
	}
	if gstPath, err := exec.LookPath("gst-launch-1.0"); err == nil {
		portal, err := openWaylandPortal(ctx, ctrl.remoteCursor)
		if err == nil {
			defer portal.close()
			if ps := ctrl.peer; ps != nil && ctrl.inputs != nil {
				input := &portalInput{send: portal.send, desktopGranted: portal.granted == 3}
				if portal.cursorMode == portalCursorMetadata && portal.granted&2 != 0 {
					input.cursor = portal.readCursor
				}
				ps.capLock.Lock()
				live := portal.ctx.Err() == nil
				if live {
					ps.gamepadMu.Lock()
					ps.portal.Store(input)
					ps.gamepadMu.Unlock()
				}
				ps.capLock.Unlock()
				if !live {
					return true
				}
				defer portal.releaseOnClose(ctrl.inputs, ps, input)()
				if portal.granted != 3 {
					limited()
				}
			}
			err = refreshableFFmpeg(portal.ctx, func(child context.Context) error {
				return runWaylandGStreamerPipeWire(child, gstPath, portal, track, fps, bitrateKbps)
			})
			if ctx.Err() == nil {
				log.Printf("[capture] linux portal stream ended: %v", err)
			}
			// Do not silently switch an authorized monitor to another source.
			return true
		}
		log.Printf("[capture] linux wayland portal unavailable: %v", err)
		if ctx.Err() != nil || err == errPortalDenied {
			return true
		}
	}
	limited()
	if wfPath, err := exec.LookPath("wf-recorder"); err == nil {
		err := refreshableFFmpeg(ctx, func(child context.Context) error {
			return runWaylandWFRecorder(child, wfPath, track, fps, bitrateKbps)
		})
		if ctx.Err() != nil {
			return true
		}
		log.Printf("[capture] linux wf-recorder exited: %v", err)
	}
	return false
}

//go:embed wayland_portal.py
var waylandPortalScript string

var errPortalDenied = fmt.Errorf("screen sharing not granted")

type waylandPortal struct {
	ctx                   context.Context
	done                  chan struct{}
	cursorWG              sync.WaitGroup
	conn                  *net.UnixConn
	cmd                   *exec.Cmd
	node                  uint32
	granted               uint32
	cursorMode            uint32
	remoteMu              sync.Mutex
	cursorMu              sync.Mutex
	cursorStarted, closed bool
	watch                 waylandCursorWatch
	cursorOpenFailed      bool
	cursorFilter          waylandCursorFilter
	motion                waylandPointerMotion
}

// Portal revocation must release ownership even if the encoder is slow to
// stop. A replacement may already be bound when the old capture exits.
func (p *waylandPortal) releaseOnClose(inputs *heldInputs, ps *peerSession, input *portalInput) func() {
	release := sync.OnceFunc(func() { inputs.endPortal(ps, input) })
	stop := context.AfterFunc(p.ctx, release)
	return func() { stop(); release() }
}

type waylandCursorWatch interface {
	read() cursorObservation
	close()
}

// Start only after GStreamer has negotiated the authorized source. The
// observer never blocks the video startup, input reader or sampling tick.
func (p *waylandPortal) readCursor() cursorObservation {
	p.cursorMu.Lock()
	defer p.cursorMu.Unlock()
	if p.closed || p.ctx == nil || p.ctx.Err() != nil || p.cursorMode != portalCursorMetadata || p.granted&2 == 0 {
		return cursorObservation{CursorSample: CursorSample{CursorShowing: true}}
	}
	if !p.cursorStarted {
		p.cursorStarted = true
		p.cursorWG.Add(1)
		go p.openCursor()
	}
	sample := cursorObservation{CursorSample: CursorSample{CursorShowing: true}, cursorMissing: true, cursorLost: p.cursorOpenFailed}
	if p.watch != nil {
		sample = p.watch.read()
	}
	sample = p.cursorFilter.observe(sample, time.Now(), p.motion.sequence.Load())
	if sample.cursorLost {
		p.cursorOpenFailed = true
		if watch := p.watch; watch != nil {
			p.watch = nil
			p.cursorWG.Add(1)
			go func() { defer p.cursorWG.Done(); watch.close() }()
		}
	}
	return sample
}

func (p *waylandPortal) openCursor() {
	defer p.cursorWG.Done()
	defer func() {
		p.cursorMu.Lock()
		p.cursorOpenFailed = p.watch == nil
		p.cursorMu.Unlock()
	}()
	// Each PipeWire client requires its own restricted connection. Do not
	// duplicate the media socket or fall back to a default PipeWire server.
	fd, err := p.pipewireFD()
	if err != nil {
		log.Printf("[cursor] portal metadata remote unavailable: %v", err)
		return
	}
	defer fd.Close()
	if p.ctx.Err() != nil {
		return
	}
	watch := openWaylandCursor(fd, p.node)
	if watch == nil {
		log.Print("[cursor] portal metadata unavailable, use manual mouse mode")
		return
	}
	p.cursorMu.Lock()
	defer p.cursorMu.Unlock()
	if p.closed || p.cursorOpenFailed || p.ctx.Err() != nil {
		watch.close()
		return
	}
	p.watch = watch
}

func (p *waylandPortal) close() {
	_ = p.conn.Close()
	p.cursorMu.Lock()
	p.closed = true
	watch := p.watch
	p.watch = nil
	p.cursorMu.Unlock()
	if watch != nil {
		watch.close()
	}
	_ = p.cmd.Process.Kill()
	<-p.done
	p.cursorWG.Wait()
}

func openWaylandPortal(ctx context.Context, drawMouse bool) (*waylandPortal, error) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	local := os.NewFile(uintptr(pair[0]), "host portal")
	remote := os.NewFile(uintptr(pair[1]), "desktop portal")
	conn, err := net.FileConn(local)
	_ = local.Close()
	if err != nil {
		_ = remote.Close()
		return nil, err
	}
	cursor := "0"
	if drawMouse {
		cursor = "1"
		if waylandCursorSupported && controls(ctx).cursorOverlay {
			cursor = "overlay"
		}
	} else if waylandCursorSupported {
		cursor = "metadata"
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", waylandPortalScript, cursor)
	cmd.ExtraFiles = []*os.File{remote}
	cmd.Stderr = os.Stderr
	err = cmd.Start()
	_ = remote.Close()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	portalCtx, revoke := context.WithCancel(ctx)
	p := &waylandPortal{conn: conn.(*net.UnixConn), cmd: cmd, ctx: portalCtx, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		revoke()
		close(p.done)
	}()
	_ = p.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	var buf [64]byte
	n, err := p.conn.Read(buf[:])
	if err != nil {
		p.close()
		if e, ok := err.(net.Error); ok && e.Timeout() {
			return nil, errPortalDenied
		}
		return nil, err
	}
	header := string(buf[:n])
	if header == "DENIED" {
		p.close()
		return nil, errPortalDenied
	}
	if _, err := fmt.Sscan(header, &p.node, &p.granted, &p.cursorMode); err != nil || p.node == 0 || p.node == math.MaxUint32 || p.granted > 3 {
		p.close()
		return nil, fmt.Errorf("invalid portal response")
	}
	return p, nil
}

// One message per input sample. The authorized portal is the only input
// target here. Close a stalled session rather than dropping a button-up.
func (p *waylandPortal) send(kind byte, x, y float64) {
	if p.ctx != nil && p.ctx.Err() != nil {
		return
	}
	if kind == 'K' && p.granted&1 == 0 || kind != 'K' && p.granted&2 == 0 {
		return
	}
	var buf [17]byte
	buf[0] = kind
	binary.LittleEndian.PutUint64(buf[1:], math.Float64bits(x))
	binary.LittleEndian.PutUint64(buf[9:], math.Float64bits(y))
	_ = p.conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := p.conn.Write(buf[:]); err != nil {
		_ = p.conn.Close()
	} else if p.cursorMode == portalCursorMetadata {
		p.motion.record(kind, x, y)
	}
}

// A node ID is scoped to the portal's PipeWire remote. Obtain a fresh
// restricted descriptor for every restart, never the global PipeWire socket.
func (p *waylandPortal) pipewireFD() (*os.File, error) {
	p.remoteMu.Lock()
	defer p.remoteMu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := p.conn.Write([]byte{'F'}); err != nil {
		return nil, err
	}
	_ = p.conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	var data [1]byte
	oob := make([]byte, unix.CmsgSpace(4))
	n, m, _, _, err := p.conn.ReadMsgUnix(data[:], oob)
	if err != nil {
		return nil, err
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:m])
	if err != nil || len(msgs) != 1 {
		return nil, fmt.Errorf("missing PipeWire descriptor")
	}
	fds, err := unix.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) != 1 || n != 1 || data[0] != 'F' {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return nil, fmt.Errorf("invalid PipeWire descriptor")
	}
	unix.CloseOnExec(fds[0])
	return os.NewFile(uintptr(fds[0]), "PipeWire"), nil
}

// Only the embedded mode paints a pointer into video. Keep the original
// request on the capture generation so its callback can report a fallback
// when the portal only offers hidden or separate metadata cursors.
func (p *waylandPortal) observeCapture(ctx context.Context, track SampleWriter, fps, bitrateKbps int) SampleWriter {
	ctrl := controls(ctx)
	ctrl.remoteCursor = p.cursorMode == portalCursorEmbedded
	ctx = context.WithValue(ctx, captureControlKey{}, ctrl)
	return observeCLICapture(ctx, track, "Wayland (PipeWire+GStreamer)", fps, bitrateKbps, 0, codecH264)
}

func runWaylandGStreamerPipeWire(ctx context.Context, gstPath string, portal *waylandPortal, track SampleWriter, fps, bitrateKbps int) error {
	fd, err := portal.pipewireFD()
	if err != nil {
		return err
	}
	defer fd.Close()
	nodeID := strconv.FormatUint(uint64(portal.node), 10)
	fpsStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps)
	args := []string{
		"-q",
		"pipewiresrc", "fd=3", "path=" + nodeID, "do-timestamp=true", "keepalive-time=1000",
		// Desktop portals often publish variable-rate caps (0/1).
		// Drop excess frames ahead of conversion and never duplicate idle ones.
		"!", "videorate", "drop-only=true", "max-rate=" + fpsStr,
		"!", "videoconvert",
		"!", "video/x-raw,format=I420",
		"!", "x264enc", "tune=zerolatency", "speed-preset=ultrafast",
		"bitrate=" + brStr, "key-int-max=" + strconv.Itoa(max(15, fps)), "bframes=0",
		"!", "video/x-h264,stream-format=byte-stream,alignment=au",
		"!", "multipartmux",
		"!", "fdsink", "fd=1", "sync=false",
	}
	obs := portal.observeCapture(ctx, track, fps, bitrateKbps)
	return streamVideoProcess(ctx, gstPath, args, readMultipartPacket, obs, fps, fd)
}

func runWaylandWFRecorder(ctx context.Context, wfPath string, track SampleWriter, fps, bitrateKbps int) error {
	args := []string{
		"-c", "libx264",
		"-p", "preset=ultrafast",
		"-p", "tune=zerolatency",
		"-p", "b=" + strconv.Itoa(bitrateKbps) + "k",
		"-r", strconv.Itoa(fps),
		"-x", "yuv420p",
		"-m", "avi",
		"-f", "/dev/stdout",
	}
	obs := observeCLICapture(ctx, track, "Wayland (wf-recorder)", fps, bitrateKbps, 0, codecH264)
	return streamVideoProcess(ctx, wfPath, args, readAVIPacket, obs, fps)
}
