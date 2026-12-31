//go:build linux

package hostagent

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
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

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/capturepipe"
	hostinput "xdesk/server/internal/hostagent/input"
	"xdesk/server/internal/hostagent/portaldbus"
	"xdesk/server/internal/messages"
)

const (
	portalCursorEmbedded = 2
	portalCursorMetadata = 4
)

// tryWaylandNativeCapture attempts native Wayland capture without X11:
// 1. xdg-desktop-portal ScreenCast + PipeWire via DMA-BUF or GStreamer (GNOME / KDE / wlroots)
// 2. wf-recorder H.264 video pipe (wlroots: Sway / Hyprland)
// A handled portal session must never fall back to an unselected source.
func tryWaylandNativeCapture(ps *peerSession, inputs *heldInputs, ctx context.Context, track SampleWriter, fps, bitrateKbps int) bool {
	if !capture.IsWayland() {
		return false
	}
	ctrl := capture.OptionsFrom(ctx)
	limited := func() {
		if ps != nil && ctx.Err() == nil {
			msg, _ := messages.Marshal(map[string]any{"type": "shortcut.notice", "message": "wayland_input_limited"})
			ps.sendControl(ctx, msg, false, false)
		}
	}
	gstPath, gstErr := exec.LookPath("gst-launch-1.0")
	if gstErr == nil || capture.WaylandMediaEnabled() {
		portal, err := openWaylandPortal(ctx, ctrl.RemoteCursor)
		if err == nil {
			defer portal.close()
			if ps != nil && inputs != nil {
				input := &portalInput{send: portal.send, desktopGranted: portal.granted == 3}
				if portal.cursorMode == portalCursorMetadata && portal.granted&2 != 0 {
					input.cursor = portal.readCursor
				}
				ps.capLock.Lock()
				live := portal.ctx.Err() == nil
				if live {
					portal.bindVisibility(ps, input, fps)
					ps.gamepadMu.Lock()
					ps.portal.Store(input)
					ps.gamepadMu.Unlock()
				}
				ps.capLock.Unlock()
				if !live {
					return true
				}
				defer portal.releaseOnClose(inputs, ps, input)()
				if portal.granted != 3 {
					limited()
				}
			}
			err = runAuthorizedWayland(portal, gstPath, track, fps, bitrateKbps)
			if ctx.Err() == nil {
				log.Printf("[capture] linux portal stream ended: %v", err)
			}
			// Do not silently switch an authorized monitor to another source.
			return true
		}
		log.Printf("[capture] linux wayland portal unavailable: %v", err)
		if ctx.Err() != nil || errors.Is(err, errPortalDenied) || capture.WaylandMediaEnabled() {
			return true
		}
	}
	limited()
	if wfPath, err := exec.LookPath("wf-recorder"); err == nil {
		err := capture.RefreshableFFmpeg(ctx, bitrateKbps, func(child context.Context, bitrateKbps int) error {
			return runWaylandWFRecorder(child, wfPath, track, fps, bitrateKbps)
		})
		if ctx.Err() != nil {
			return true
		}
		log.Printf("[capture] linux wf-recorder exited: %v", err)
	}
	return false
}

// Never change sources after the user selected a portal stream. Each new
// consumer gets a fresh restricted remote from the same portal session.
func runAuthorizedWayland(p *waylandPortal, gstPath string, track SampleWriter, fps, rate int) error {
	if capture.WaylandMediaEnabled() {
		err := p.visibility.runAtVisibleFPS(p.ctx, fps, func(ctx context.Context, currentFPS int) error {
			return capture.RunWaylandMedia(ctx, p, track, currentFPS, rate)
		})
		if err == nil || p.ctx.Err() != nil || gstPath == "" {
			return err
		}
		log.Printf("[capture] DMA-BUF unavailable, using GStreamer on the same portal: %v", err)
		fps = p.visibility.current(fps)
	}
	return runWaylandGStreamerPipeWire(p.ctx, gstPath, p, track, fps, rate)
}

//go:embed wayland_portal.py
var waylandPortalScript string

var errPortalDenied = fmt.Errorf("screen sharing not granted")

type waylandPortal struct {
	ctx                   context.Context
	visibility            waylandVisibility
	done                  chan struct{}
	direct                *portaldbus.Session
	cursorWG              sync.WaitGroup
	conn                  *net.UnixConn
	cmd                   *exec.Cmd
	node                  uint32
	granted               uint32
	cursorMode            uint32
	remoteMu              sync.Mutex
	writeMu               sync.Mutex // pairs each write with its deadline
	cursorMu              sync.Mutex
	cursorStarted, closed bool
	watch                 waylandCursorWatch
	cursorOpenFailed      bool
	cursorFilter          hostinput.WaylandFilter
	motion                hostinput.WaylandMotion
}

// Portal revocation must release ownership even if the encoder is slow to
// stop. A replacement may already be bound when the old capture exits.
func (p *waylandPortal) releaseOnClose(inputs *heldInputs, ps *peerSession, input *portalInput) func() {
	release := sync.OnceFunc(func() { inputs.endPortal(ps, input) })
	stop := context.AfterFunc(p.ctx, release)
	return func() { stop(); release() }
}

type waylandCursorWatch interface {
	read() hostinput.Observation
	close()
}

// Start only after video capture has negotiated the authorized source. The
// observer never blocks the video startup, input reader or sampling tick.
func (p *waylandPortal) readCursor() hostinput.Observation {
	p.cursorMu.Lock()
	defer p.cursorMu.Unlock()
	if p.closed || p.ctx == nil || p.ctx.Err() != nil || p.cursorMode != portalCursorMetadata || p.granted&2 == 0 {
		return hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true}}
	}
	if !p.cursorStarted {
		p.cursorStarted = true
		p.cursorWG.Add(1)
		go p.openCursor()
	}
	sample := hostinput.Observation{CursorSample: hostinput.CursorSample{CursorShowing: true}, Missing: true, Lost: p.cursorOpenFailed}
	if p.watch != nil {
		sample = p.watch.read()
	}
	sample = p.cursorFilter.Observe(sample, time.Now(), p.motion.Sequence())
	if sample.Lost {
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
	fd, err := p.PipewireFD()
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
	if p.direct != nil {
		p.direct.Close()
	} else {
		_ = p.conn.Close()
	}
	p.cursorMu.Lock()
	p.closed = true
	watch := p.watch
	p.watch = nil
	p.cursorMu.Unlock()
	if watch != nil {
		watch.close()
	}
	if p.direct == nil {
		_ = p.cmd.Process.Kill()
		<-p.done
	}
	p.cursorWG.Wait()
}

// Decide before requesting access. Never launch a second Portal client
// after the first has presented a system picker or received a denial.
func directWaylandPortal(nativeMedia bool) bool {
	mode := os.Getenv("XDESK_WAYLAND_GODBUS")
	return mode == "1" || (mode == "" && nativeMedia)
}

func openWaylandPortal(ctx context.Context, drawMouse bool) (*waylandPortal, error) {
	if directWaylandPortal(capture.WaylandMediaEnabled()) {
		metadata := waylandCursorSupported && (!drawMouse || capture.OptionsFrom(ctx).CursorOverlay)
		direct, err := portaldbus.Open(ctx, drawMouse, metadata)
		if err != nil {
			// Do not start another capture path after an attempted portal grant.
			return nil, errors.Join(errPortalDenied, err)
		}
		log.Printf("[capture] Wayland Portal via godbus, devices=%d cursor=%d", direct.Granted, direct.Cursor)
		return &waylandPortal{
			direct: direct, ctx: direct.Context(), node: direct.Node,
			granted: direct.Granted, cursorMode: direct.Cursor,
		}, nil
	}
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
		if waylandCursorSupported && capture.OptionsFrom(ctx).CursorOverlay {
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
	log.Printf("[capture] Wayland Portal via Python/Gio, devices=%d cursor=%d", p.granted, p.cursorMode)
	return p, nil
}

// One message per input sample. The authorized portal is the only input
// target here. Close a stalled session rather than dropping a button-up.
func (p *waylandPortal) send(kind byte, x, y float64) {
	if p.direct != nil {
		if p.direct.Send(kind, x, y) && p.cursorMode == portalCursorMetadata {
			p.motion.Record(kind, x, y)
		}
		return
	}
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
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.ctx != nil && p.ctx.Err() != nil {
		return
	}
	_ = p.conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := p.conn.Write(buf[:]); err != nil {
		_ = p.conn.Close()
	} else if p.cursorMode == portalCursorMetadata {
		p.motion.Record(kind, x, y)
	}
}

// A node ID is scoped to the portal's PipeWire remote. Obtain a fresh
// restricted descriptor for every restart, never the global PipeWire socket.
func (p *waylandPortal) PipewireFD() (*os.File, error) {
	p.remoteMu.Lock()
	defer p.remoteMu.Unlock()
	if p.direct != nil {
		return p.direct.PipewireFD()
	}
	p.writeMu.Lock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err := p.conn.Write([]byte{'F'})
	p.writeMu.Unlock()
	if err != nil {
		return nil, err
	}
	_ = p.conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	defer p.conn.SetReadDeadline(time.Time{})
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
	ctrl := capture.OptionsFrom(ctx)
	ctrl.RemoteCursor = p.cursorMode == portalCursorEmbedded
	ctx = capture.WithOptions(ctx, ctrl)
	return capture.ObserveCLI(ctx, track, "Wayland (PipeWire+GStreamer)", fps, bitrateKbps, 0, codecH264)
}

func waylandGStreamerArgs(portal *waylandPortal, fps, bitrateKbps int) []string {
	nodeID := strconv.FormatUint(uint64(portal.node), 10)
	fpsStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps)
	return []string{
		"pipewiresrc", "fd=3", "path=" + nodeID, "do-timestamp=true", "keepalive-time=1000",
		// Desktop portals often publish variable-rate caps (0/1).
		// Drop excess frames ahead of conversion and never duplicate idle ones.
		"!", "videorate", "name=rate", "drop-only=true", "max-rate=" + fpsStr,
		"!", "valve", "name=gate",
		"!", "videoconvert",
		// GstVideoColorimetry: limited range, BT.709 matrix, sRGB transfer, BT.709 primaries.
		"!", "video/x-raw,format=I420,colorimetry=2:3:7:1",
		"!", "x264enc", "name=encoder", "tune=zerolatency", "speed-preset=ultrafast",
		"bitrate=" + brStr, "key-int-max=" + strconv.Itoa(max(15, fps)), "bframes=0",
		"!", "video/x-h264,stream-format=byte-stream,alignment=au",
		"!", "multipartmux", "boundary=" + capturepipe.MultipartBoundary,
		"!", "fdsink", "fd=1", "sync=false",
	}
}

// gst-launch cannot set a pipeline clock directly. Probe this optional
// property only for the CLI path, never risking a parse error on older hosts.
func waylandCLIClock(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	props, err := exec.CommandContext(ctx, "gst-inspect-1.0", "pipewiresrc").Output()
	return err == nil && bytes.Contains(props, []byte("provide-clock"))
}

func runWaylandGStreamerPipeWire(ctx context.Context, gstPath string, portal *waylandPortal, track SampleWriter, fps, bitrateKbps int) error {
	fd, err := portal.PipewireFD()
	if err != nil {
		return err
	}
	rate := capture.OptionsFrom(ctx).OpenBitrate(bitrateKbps)
	// Keep a foreground timing base even if the session starts hidden.
	// A 1 Hz videorate clock can delay the next visible frame by a second.
	foreground := fps
	if foreground == capture.BackgroundFPS {
		foreground = capture.FPS(portal.visibility.initial, 0)
	}
	used, err := runLiveWaylandGStreamer(ctx, waylandGStreamerArgs(portal, foreground, rate), fd, portal, track, fps, rate)
	if used || ctx.Err() != nil || errors.Is(err, errWaylandVideoWrite) {
		fd.Close()
		fd = nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errWaylandVideoWrite) {
		return err
	}
	log.Printf("[capture] GStreamer fallback within the authorized portal: %v", err)
	// A started pipeline owns its remote. Never share it with the fallback,
	// re-open the portal or silently capture a different desktop.
	defer func() {
		if fd != nil {
			fd.Close()
		}
	}()
	systemClock := waylandCLIClock(ctx)
	return portal.visibility.runAtVisibleFPS(ctx, fps, func(ctx context.Context, fps int) error {
		return capture.RefreshableFFmpeg(ctx, bitrateKbps, func(child context.Context, kbps int) error {
			if err := child.Err(); err != nil {
				return err
			}
			mediaFD := fd
			fd = nil
			if mediaFD == nil {
				var err error
				mediaFD, err = portal.PipewireFD()
				if err != nil {
					return err
				}
			}
			defer mediaFD.Close()
			args := waylandGStreamerArgs(portal, fps, kbps)
			if systemClock {
				args = append([]string{"-q", args[0], "provide-clock=false"}, args[1:]...)
			} else {
				args = append([]string{"-q"}, args...)
			}
			obs := portal.observeCapture(child, track, fps, kbps)
			return capture.StreamVideoProcess(child, gstPath, args, capturepipe.ReadMultipart, obs, fps, mediaFD)
		})
	})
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
	obs := capture.ObserveCLI(ctx, track, "Wayland (wf-recorder)", fps, bitrateKbps, 0, codecH264)
	return capture.StreamVideoProcess(ctx, wfPath, args, capturepipe.ReadAVI, obs, fps)
}

func (p *waylandPortal) NodeID() uint32       { return p.node }
func (p *waylandPortal) CursorIncluded() bool { return p.cursorMode == portalCursorEmbedded }
func withCapturePlatform(ctx context.Context, a *Agent, ps *peerSession) context.Context {
	var inputs *heldInputs
	if a != nil {
		inputs = &a.inputs
	}
	return capture.WithWayland(ctx, func(child context.Context, track SampleWriter, fps, rate int) bool {
		return tryWaylandNativeCapture(ps, inputs, child, track, fps, rate)
	})
}
