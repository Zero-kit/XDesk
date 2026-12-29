//go:build linux && !android && cgo

package hostagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/capturetest"
	"xdesk/server/internal/hostagent/encode"

	"golang.org/x/sys/unix"
)

func TestMediaWaylandPortal(t *testing.T) {
	lib := filepath.Join(t.TempDir(), "portal.so")
	cc := exec.Command("cc", "-shared", "-fPIC", "-I../../media/xdesk_media", "testdata/wayland_media.c", "-o", lib)
	if out, err := cc.CombinedOutput(); err != nil {
		t.Fatalf("build portal ABI fixture: %v %s", err, out)
	}
	t.Setenv("XDESK_MEDIA_LIBRARY", lib)
	t.Setenv("XDESK_MEDIA_WAYLAND", "1")
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failedOpen=%v", fail), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			client, server := newWaylandTestSocketPair(t)
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			if _, err := writer.Write([]byte("P")); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				var cmd [1]byte
				if _, err := server.Read(cmd[:]); err != nil || cmd[0] != 'F' {
					done <- fmt.Errorf("expected portal fd request: %q %v", cmd, err)
					return
				}
				_, _, err := server.WriteMsgUnix(cmd[:], unix.UnixRights(int(reader.Fd())), nil)
				if err == nil && fail {
					// The software route must ask the same portal for a
					// fresh fd. Decline it before launching any process.
					if _, err = server.Read(cmd[:]); err == nil && cmd[0] == 'F' {
						_, err = server.Write([]byte{'!'})
					} else {
						err = fmt.Errorf("expected fresh remote: %q %v", cmd, err)
					}
				}
				done <- err
			}()
			rates := make(chan int, 1)
			ctx = capture.WithOptions(ctx, capture.Options{Bitrate: rates})
			var applied []int
			ctx = capture.WithObserver(ctx, func(state capture.State) {
				if !state.CursorIncluded || state.EncodedCodec != codecH264 || !supportsAdaptiveBitrate(state.Pipeline) ||
					encode.SupportsCLIBitrate(state.Pipeline) || !strings.Contains(state.Pipeline, "DMA-BUF") {
					t.Errorf("wrong capture state: %+v", state)
				}
				applied = append(applied, state.Bitrate)
				if len(applied) == 1 {
					new(Agent).pushHotBitrate(&peerSession{applied: state, bitrateCh: rates}, 1800)
				}
			})
			p := &waylandPortal{ctx: ctx, node: 17, conn: client, cursorMode: portalCursorEmbedded}
			if fail {
				p.node++
			}
			sink := &capturetest.MediaSink{T: t, Cancel: cancel}
			err = runAuthorizedWayland(p, "/nonexistent/gst-launch-1.0", sink, 30, 2400)
			if e := <-done; e != nil {
				t.Fatal(e)
			}
			if fail {
				if err == nil || !strings.Contains(err.Error(), "missing PipeWire descriptor") || sink.Frames != 0 || len(applied) != 0 {
					t.Fatalf("failed route published frames or switched source: %v", err)
				}
			} else if err != nil && !errors.Is(err, context.Canceled) || sink.Frames != 4 || !slices.Equal(applied, []int{2400, 1800}) {
				t.Fatalf("frames=%d rates=%v err=%v", sink.Frames, applied, err)
			}
		})
	}
}

func TestMediaWaylandDisabledAndMissing(t *testing.T) {
	t.Setenv("XDESK_MEDIA_WAYLAND", "")
	if capture.WaylandMediaEnabled() {
		t.Fatal("DMA-BUF capture must be opt-in")
	}
	t.Setenv("XDESK_MEDIA_LIBRARY", "relative.so")
	if capture.RunWaylandMedia(t.Context(), &waylandPortal{}, new(recordingSampleWriter), 60, 2400) == nil {
		t.Fatal("accepted a relative library")
	}
}
