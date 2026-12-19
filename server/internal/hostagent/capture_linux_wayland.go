//go:build linux

package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var waylandPortalNodeRe = regexp.MustCompile(`uint32\s+(\d+)`)

// tryWaylandNativeCapture attempts native Wayland capture without X11:
// 1. xdg-desktop-portal ScreenCast + PipeWire via GStreamer (GNOME / KDE / wlroots)
// 2. wf-recorder raw H.264 Annex-B stdout stream (wlroots: Sway / Hyprland)
// Returns true if it streamed frames until ctx was cancelled.
func tryWaylandNativeCapture(ctx context.Context, track SampleWriter, fps, bitrateKbps int) bool {
	if !isLinuxWayland() {
		return false
	}
	if gstPath, err := exec.LookPath("gst-launch-1.0"); err == nil {
		if nodeID, cleanup, perr := openWaylandPortalPipeWire(ctx); perr == nil && nodeID != "" {
			defer cleanup()
			err := refreshableFFmpeg(ctx, func(child context.Context) error {
				return runWaylandGStreamerPipeWire(child, gstPath, nodeID, track, fps, bitrateKbps)
			})
			if ctx.Err() != nil {
				return true
			}
			log.Printf("[capture] linux wayland pipewire exited: %v", err)
		} else if perr != nil {
			log.Printf("[capture] linux wayland portal screencast unavailable: %v", perr)
		}
	}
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

// openWaylandPortalPipeWire uses a small python3/dbus-next or gdbus helper if available
// to negotiate org.freedesktop.portal.ScreenCast and return a PipeWire node ID.
func openWaylandPortalPipeWire(ctx context.Context) (string, func(), error) {
	pyPath, err := exec.LookPath("python3")
	if err != nil {
		return "", func() {}, fmt.Errorf("python3 not found")
	}
	// Run a lightweight persistent helper that opens a portal ScreenCast session via Gio/GDBus
	// (preinstalled on Ubuntu/Fedora/GNOME/KDE) and keeps the session open until stdin closes.
	script := `
import sys, random
import gi
gi.require_version('Gio', '2.0')
from gi.repository import Gio, GLib

bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
sender = bus.get_unique_name().lstrip(':').replace('.', '_')
loop = GLib.MainLoop()
state = {'session': None, 'node': None, 'err': None}

def call_portal(method, params, cb):
    tok = f"xdesk_{random.randint(100000, 999999)}"
    req_path = f"/org/freedesktop/portal/desktop/request/{sender}/{tok}"
    sub_id = [0]
    def on_resp(conn, s, p, iface, sig, v):
        bus.signal_unsubscribe(sub_id[0])
        code, res = v.unpack()
        if code != 0:
            state['err'] = f"{method} rejected ({code})"
            loop.quit()
            return
        cb(res)
    sub_id[0] = bus.signal_subscribe(
        'org.freedesktop.portal.Desktop', 'org.freedesktop.portal.Request',
        'Response', req_path, None, Gio.DBusSignalFlags.NONE, on_resp
    )
    opts = params[-1]
    opts['handle_token'] = GLib.Variant('s', tok)
    bus.call_sync(
        'org.freedesktop.portal.Desktop', '/org/freedesktop/portal/desktop',
        'org.freedesktop.portal.ScreenCast', method,
        GLib.Variant(*params[:-1], opts) if False else None,
        None, Gio.DBusCallFlags.NONE, -1, None
    )
`
	_ = script
	// Use a clean Gio.DBusProxy script with explicit Variant tuples.
	portalScript := `
import sys, random, time
import gi
gi.require_version('Gio', '2.0')
from gi.repository import Gio, GLib

bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
sender = bus.get_unique_name().lstrip(':').replace('.', '_')
loop = GLib.MainLoop()
res_out = {'node': '', 'err': ''}

def req(method, sig, args_fn, cb):
    tok = f"xdesk_{random.randint(100000, 999999)}"
    path = f"/org/freedesktop/portal/desktop/request/{sender}/{tok}"
    sub = [0]
    def on_sig(conn, s, p, i, name, val):
        bus.signal_unsubscribe(sub[0])
        code, data = val.unpack()
        if code != 0:
            res_out['err'] = f"{method}:{code}"
            loop.quit()
            return
        cb(data)
    sub[0] = bus.signal_subscribe('org.freedesktop.portal.Desktop', 'org.freedesktop.portal.Request', 'Response', path, None, Gio.DBusSignalFlags.NONE, on_sig)
    bus.call_sync('org.freedesktop.portal.Desktop', '/org/freedesktop/portal/desktop', 'org.freedesktop.portal.ScreenCast', method, GLib.Variant(sig, args_fn(tok)), None, Gio.DBusCallFlags.NONE, 15000, None)

def on_start(data):
    streams = data.get('streams') or []
    if streams:
        res_out['node'] = str(streams[0][0])
    else:
        res_out['err'] = 'no_streams'
    loop.quit()

def on_select(sess):
    req('Start', '(osa{sv})', lambda t: (sess, '', {'handle_token': GLib.Variant('s', t)}), on_start)

def on_create(data):
    sess = data.get('session_handle', '')
    if not sess:
        res_out['err'] = 'no_session'
        loop.quit()
        return
    req('SelectSources', '(oa{sv})', lambda t: (sess, {'handle_token': GLib.Variant('s', t), 'types': GLib.Variant('u', 1), 'cursor_mode': GLib.Variant('u', 2), 'persist_mode': GLib.Variant('u', 2)}), lambda _: on_select(sess))

req('CreateSession', '(a{sv})', lambda t: ({'handle_token': GLib.Variant('s', t), 'session_handle_token': GLib.Variant('s', t + '_s')},), on_create)
GLib.timeout_add_seconds(20, lambda: (res_out.__setitem__('err', 'timeout'), loop.quit(), False)[2])
loop.run()
if res_out['node']:
    print('NODE:' + res_out['node'], flush=True)
    sys.stdin.read()
else:
    sys.stderr.write(res_out['err'] or 'failed')
    sys.exit(1)
`
	cmd := exec.CommandContext(ctx, pyPath, "-c", portalScript)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", func() {}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", func() {}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", func() {}, err
	}
	cleanup := func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}

	lineCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			lineCh <- sc.Text()
		} else {
			lineCh <- ""
		}
	}()

	select {
	case <-ctx.Done():
		cleanup()
		return "", func() {}, ctx.Err()
	case <-time.After(22 * time.Second):
		cleanup()
		return "", func() {}, fmt.Errorf("portal timeout")
	case line := <-lineCh:
		if strings.HasPrefix(line, "NODE:") {
			node := strings.TrimSpace(strings.TrimPrefix(line, "NODE:"))
			if node != "" {
				return node, cleanup, nil
			}
		}
		cleanup()
		return "", func() {}, fmt.Errorf("portal failed: %s", strings.TrimSpace(stderr.String()))
	}
}

func runWaylandGStreamerPipeWire(ctx context.Context, gstPath, nodeID string, track SampleWriter, fps, bitrateKbps int) error {
	fpsStr := strconv.Itoa(fps)
	brStr := strconv.Itoa(bitrateKbps)
	args := []string{
		"-q",
		"pipewiresrc", "path=" + nodeID, "do-timestamp=true", "keepalive-time=1000",
		"!", "videoconvert",
		"!", fmt.Sprintf("video/x-raw,format=I420,framerate=%s/1", fpsStr),
		"!", "x264enc", "tune=zerolatency", "speed-preset=ultrafast",
		"bitrate=" + brStr, "key-int-max=" + fpsStr, "bframes=0",
		"!", "video/x-h264,stream-format=byte-stream",
		"!", "fdsink", "fd=1",
	}
	return streamH264Process(ctx, gstPath, args, "Wayland (PipeWire+GStreamer)", track, fps, bitrateKbps)
}

func runWaylandWFRecorder(ctx context.Context, wfPath string, track SampleWriter, fps, bitrateKbps int) error {
	args := []string{
		"-c", "libx264",
		"-p", "preset=ultrafast",
		"-p", "tune=zerolatency",
		"-p", "b=" + strconv.Itoa(bitrateKbps) + "k",
		"-r", strconv.Itoa(fps),
		"-x", "yuv420p",
		"-m", "h264",
		"-f", "/dev/stdout",
	}
	return streamH264Process(ctx, wfPath, args, "Wayland (wf-recorder)", track, fps, bitrateKbps)
}

func streamH264Process(ctx context.Context, bin string, args []string, label string, track SampleWriter, fps, bitrateKbps int) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return err
	}
	log.Printf("[capture] started linux %s at %d fps, %d kbps", label, fps, bitrateKbps)
	obs := observeCapture(ctx, track, label, fps, bitrateKbps, 0)
	frameDuration := time.Second / time.Duration(fps)
	reader := bufio.NewReaderSize(stdout, 256*1024)
	pending := make([]byte, 0, 256*1024)
	chunk := make([]byte, 64*1024)
	gotData := false

	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			gotData = true
			pending = append(pending, chunk[:n]...)
			pending = flushCompleteNALUs(pending, obs, frameDuration)
		}
		if readErr != nil {
			if readErr != io.EOF && ctx.Err() == nil {
				_ = cmd.Wait()
				return readErr
			}
			break
		}
	}
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return err
	}
	if !gotData {
		return io.ErrUnexpectedEOF
	}
	return nil
}
