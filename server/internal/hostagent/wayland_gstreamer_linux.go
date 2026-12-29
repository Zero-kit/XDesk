package hostagent

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
	"golang.org/x/sys/unix"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/capturepipe"
	"xdesk/server/internal/stream"
)

//go:embed wayland_gstreamer.py
var waylandGStreamerScript string

var errWaylandVideoWrite = errors.New("Wayland video write failed")

// A single video reader owns sink and applied. The control goroutine never
// writes a frame or acknowledges an encoder change on the viewer's behalf.
type liveWaylandVideo struct {
	ctx                 context.Context
	portal              *waylandPortal
	track, sink         SampleWriter
	appliedFPS, applied int
	fps                 atomic.Int32 // negative until an independently decodable resume frame
	rate                atomic.Int32
	started             time.Time
	lastKey             atomic.Int64
}

func (w *liveWaylandVideo) WriteSample(sample media.Sample) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	key := stream.DecoderAccessUnitReady(sample.Data, false)
	fps := int(w.fps.Load())
	if fps < 0 {
		if !key || !w.fps.CompareAndSwap(int32(fps), int32(-fps)) {
			return nil
		}
		fps = -fps
	}
	if rate := int(w.rate.Load()); rate != w.applied || fps != w.appliedFPS {
		w.sink = w.portal.observeCapture(w.ctx, w.track, fps, rate)
		w.applied, w.appliedFPS = rate, fps
	}
	sample.Duration = time.Second / time.Duration(fps)
	if err := w.sink.WriteSample(sample); err != nil {
		return fmt.Errorf("%w: %w", errWaylandVideoWrite, err)
	}
	if key {
		w.lastKey.Store(time.Since(w.started).Nanoseconds())
	}
	return nil
}

const gstFPSCommand uint32 = 1 << 31

func sendGStreamerCommand(conn *net.UnixConn, command uint32) error {
	var data, ack [4]byte
	binary.LittleEndian.PutUint32(data[:], command)
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	if _, err := conn.Write(data[:]); err != nil {
		return err
	}
	n, err := conn.Read(ack[:])
	if err != nil {
		return err
	}
	if n != len(ack) || ack != data {
		return errors.New("invalid GStreamer acknowledgement")
	}
	return nil
}

// Go drives only sparse property changes and keyframe requests. Raw frames
// stay in the same native pipewiresrc -> x264enc graph for its lifetime.
func (w *liveWaylandVideo) control(conn *net.UnixConn) (used bool, err error) {
	readyBy := time.Now().Add(capture.FirstFrameTimeout)
	if deadline, ok := w.ctx.Deadline(); ok && deadline.Before(readyBy) {
		readyBy = deadline
	}
	if err := conn.SetDeadline(readyBy); err != nil {
		return false, err
	}
	var ready [1]byte
	n, err := conn.Read(ready[:])
	if err != nil {
		return false, fmt.Errorf("GStreamer live control handshake: %w", err)
	}
	if n != len(ready) || ready[0] != 'R' {
		return false, errors.New("GStreamer live control unavailable")
	}
	if _, err := conn.Write(ready[:]); err != nil {
		return false, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return false, err
	}
	ctrl := capture.OptionsFrom(w.ctx)
	rates, keys := ctrl.Bitrate, ctrl.Refresh
	var deadline <-chan time.Time
	var requested int64
	for {
		select {
		case <-w.ctx.Done():
			return true, w.ctx.Err()
		case <-w.portal.visibility.changed:
			next := w.portal.visibility.current(int(w.fps.Load()))
			now := time.Since(w.started).Nanoseconds()
			// A keyframe may arrive before the command acknowledgement;
			// arm the output gate before reopening the producer.
			if next > capture.BackgroundFPS {
				w.fps.Store(-int32(next))
			}
			if err := sendGStreamerCommand(conn, gstFPSCommand|uint32(next)); err != nil {
				return true, err
			}
			if next == capture.BackgroundFPS {
				w.fps.Store(capture.BackgroundFPS)
				deadline = nil
			} else {
				requested = now
				deadline = time.After(1600 * time.Millisecond)
			}
		case rate, ok := <-rates:
			if !ok {
				rates = nil
				continue
			}
			if rate <= 0 || rate == int(w.rate.Load()) {
				continue
			}
			if err := sendGStreamerCommand(conn, uint32(rate)); err != nil {
				return true, err
			}
			w.rate.Store(int32(rate))
		case _, ok := <-keys:
			if !ok {
				keys = nil
				continue
			}
			if w.fps.Load() <= capture.BackgroundFPS {
				continue
			}
			now := time.Since(w.started).Nanoseconds()
			last := w.lastKey.Load()
			if last > 0 && now-last < capture.FFmpegKeyframeGrace.Nanoseconds() || deadline != nil && last < requested {
				continue
			}
			if err := sendGStreamerCommand(conn, 0); err != nil {
				return true, err
			}
			// Event acceptance is not proof of an independent frame. Allow
			// a full idle keepalive before using the restart fallback.
			requested = now
			deadline = time.After(1600 * time.Millisecond)
		case <-deadline:
			if w.lastKey.Load() < requested {
				return true, errors.New("GStreamer keyframe timeout")
			}
			deadline = nil
		}
	}
}

// The existing portal already uses PyGObject. If the optional Gst typelib
// or mutable encoder is absent, no media descriptor is consumed and the
// caller can run the same graph through the compatibility CLI.
func runLiveWaylandGStreamer(ctx context.Context, args []string, fd *os.File, portal *waylandPortal, track SampleWriter, fps, kbps int) (bool, error) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return false, err
	}
	local := os.NewFile(uintptr(pair[0]), "host GStreamer control")
	remote := os.NewFile(uintptr(pair[1]), "GStreamer control")
	defer remote.Close()
	conn, err := net.FileConn(local)
	local.Close()
	if err != nil {
		return false, err
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &liveWaylandVideo{ctx: child, portal: portal, track: track, started: time.Now()}
	w.fps.Store(int32(fps))
	w.rate.Store(int32(kbps))
	done := make(chan struct{})
	var used bool
	var controlErr error
	go func() {
		defer close(done)
		used, controlErr = w.control(conn.(*net.UnixConn))
		cancel()
	}()
	command := append([]string{"-I", "-c", waylandGStreamerScript, strconv.Itoa(fps)}, args...)
	err = capture.StreamVideoProcess(child, "python3", command, capturepipe.ReadMultipart, w, fps, fd, remote)
	cancel()
	conn.Close()
	<-done
	if err != nil && !errors.Is(err, context.Canceled) {
		return used, err
	}
	return used, fmt.Errorf("GStreamer control ended: %w", controlErr)
}
