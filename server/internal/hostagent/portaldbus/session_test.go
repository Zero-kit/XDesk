//go:build linux

package portaldbus

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func TestStreamValidationAndCursorModes(t *testing.T) {
	if err := new(Session).setStream(values{}, 3); err == nil {
		t.Fatal("missing stream was accepted")
	}
	stream := []struct {
		Node uint32
		Info values
	}{{Node: 8, Info: values{}}}
	p := new(Session)
	if err := p.setStream(values{"streams": dbus.MakeVariant([][]any{{stream[0].Node, stream[0].Info}}),
		"devices": dbus.MakeVariant(uint32(3))}, 3); err != nil || p.Granted != 1 {
		t.Fatalf("pointer grant without coordinates: devices=%d err=%v", p.Granted, err)
	}
	for _, tc := range []struct {
		available, requested uint32
		draw, metadata       bool
		want                 uint32
	}{{7, 3, true, true, 4}, {7, 1, true, true, 2}, {7, 3, false, false, 1},
		{2, 0, false, false, 2}, {0, 0, true, false, 1}} {
		if got := selectsCursor(tc.available, tc.requested, tc.draw, tc.metadata); got != tc.want {
			t.Fatalf("cursor case %+v: got %d", tc, got)
		}
	}
}

type mockStream struct {
	Node uint32
	Info values
}

func TestPortalOnPrivateSessionBus(t *testing.T) {
	if os.Getenv("XDESK_TEST_PORTAL_BUS") != "1" {
		t.Skip("run inside an independent dbus-run-session with XDESK_TEST_PORTAL_BUS=1")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, mode := range []string{"authorized", "partial", "screencast", "denied", "cancelled"} {
		t.Run(mode, func(t *testing.T) { checkPortalFixture(t, mode) })
	}
}

func checkPortalFixture(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if reply, err := conn.RequestName(destination, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("test portal could not own the private service: %v, %v", reply, err)
	}
	fixtureSession := dbus.ObjectPath(string(root) + "/session/fixture/screen")
	failure := func(message string) *dbus.Error { return dbus.MakeFailedError(errors.New(message)) }
	respond := func(sender dbus.Sender, opts values, code uint32, result values) (dbus.ObjectPath, *dbus.Error) {
		handle := value[string](opts, "handle_token")
		if handle == "" {
			return "", failure("missing request token")
		}
		id := strings.NewReplacer(":", "", ".", "_").Replace(string(sender))
		object := dbus.ObjectPath(string(root) + "/request/" + id + "/" + handle)
		// Emit before replying to simulate a cached/fast portal response.
		if err := conn.Emit(object, request+".Response", code, result); err != nil {
			return "", dbus.MakeFailedError(err)
		}
		return object, nil
	}
	install := func(iface string, methods map[string]any) {
		t.Helper()
		if err := conn.ExportMethodTable(methods, root, iface); err != nil {
			t.Fatal(err)
		}
	}
	install("org.freedesktop.DBus.Properties", map[string]any{
		"GetAll": func(iface string) (values, *dbus.Error) {
			switch iface {
			case remote:
				if mode == "screencast" {
					return nil, failure("no RemoteDesktop interface")
				}
				return values{"version": dbus.MakeVariant(uint32(2)), "AvailableDeviceTypes": dbus.MakeVariant(uint32(3))}, nil
			case screen:
				return values{"version": dbus.MakeVariant(uint32(4)), "AvailableCursorModes": dbus.MakeVariant(uint32(7))}, nil
			default:
				return nil, failure("unknown interface")
			}
		},
	})
	create := func(sender dbus.Sender, opts values) (dbus.ObjectPath, *dbus.Error) {
		if value[string](opts, "session_handle_token") == "" {
			return "", failure("missing session token")
		}
		return respond(sender, opts, 0, values{"session_handle": dbus.MakeVariant(string(fixtureSession))})
	}
	start := func(sender dbus.Sender, path dbus.ObjectPath, parent string, opts values) (dbus.ObjectPath, *dbus.Error) {
		if path != fixtureSession || parent != "" {
			return "", failure("invalid session or parent")
		}
		if mode == "denied" {
			return respond(sender, opts, 1, values{})
		}
		if mode == "cancelled" {
			id := strings.NewReplacer(":", "", ".", "_").Replace(string(sender))
			return dbus.ObjectPath(string(root) + "/request/" + id + "/" + value[string](opts, "handle_token")), nil
		}
		granted := uint32(3)
		if mode == "partial" {
			granted = 1
		}
		return respond(sender, opts, 0, values{
			"streams": dbus.MakeVariant([]mockStream{{8, values{"size": dbus.MakeVariant(struct{ W, H int32 }{1920, 1080})}}}),
			"devices": dbus.MakeVariant(granted), "restore_token": dbus.MakeVariant("fixture-token"),
		})
	}
	motion := make(chan [2]float64, 5)
	install(remote, map[string]any{
		"CreateSession": create,
		"SelectDevices": func(sender dbus.Sender, path dbus.ObjectPath, opts values) (dbus.ObjectPath, *dbus.Error) {
			if path != fixtureSession || value[uint32](opts, "types") != 3 || value[uint32](opts, "persist_mode") != 2 {
				return "", failure("wrong device selection")
			}
			return respond(sender, opts, 0, values{})
		},
		"Start": start,
		"NotifyPointerMotionAbsolute": func(path dbus.ObjectPath, opts values, node uint32, x, y float64) *dbus.Error {
			if node != 8 || path != fixtureSession {
				return failure("wrong absolute input stream")
			}
			motion <- [2]float64{x, y}
			return nil
		},
	})
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	install(screen, map[string]any{
		"CreateSession": create,
		"SelectSources": func(sender dbus.Sender, path dbus.ObjectPath, opts values) (dbus.ObjectPath, *dbus.Error) {
			wantCursor := uint32(4)
			wantPersist := uint32(0)
			if mode == "screencast" {
				wantCursor, wantPersist = 2, 2
			}
			if path != fixtureSession || value[uint32](opts, "cursor_mode") != wantCursor ||
				value[uint32](opts, "types") != 1 || value[uint32](opts, "persist_mode") != wantPersist {
				return "", failure("wrong source selection")
			}
			return respond(sender, opts, 0, values{})
		},
		"Start": start,
		"OpenPipeWireRemote": func(path dbus.ObjectPath, opts values) (dbus.UnixFD, *dbus.Error) {
			if path != fixtureSession {
				return -1, failure("wrong PipeWire session")
			}
			return dbus.UnixFD(read.Fd()), nil
		},
	})
	if mode == "cancelled" {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 120*time.Millisecond)
		defer stop()
	}
	p, err := Open(ctx, true, true)
	switch mode {
	case "denied":
		if !errors.Is(err, errDenied) {
			t.Fatalf("want denied authorization, got %v", err)
		}
		return
	case "cancelled":
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("want cancelled authorization, got %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	wantGrant := map[string]uint32{"authorized": 3, "partial": 1, "screencast": 0}[mode]
	if p.Node != 8 || p.Granted != wantGrant {
		t.Fatalf("node=%d grant=%d want=%d", p.Node, p.Granted, wantGrant)
	}
	if _, err := write.Write([]byte("PW")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []byte{'P', 'W'} {
		fd, err := p.PipewireFD()
		if err != nil {
			t.Fatal(err)
		}
		flags, flagErr := unix.FcntlInt(fd.Fd(), unix.F_GETFD, 0)
		var b [1]byte
		_, err = io.ReadFull(fd, b[:])
		_ = fd.Close()
		if err != nil || flagErr != nil || flags&unix.FD_CLOEXEC == 0 || b[0] != want {
			t.Fatalf("expected protected descriptor and %q, got %q, %v, %v", want, b, err, flagErr)
		}
	}
	if p.Send('A', 0.5, 0.25) != (wantGrant == 3) {
		t.Fatal("wrong pointer permission")
	}
	if wantGrant == 3 {
		select {
		case got := <-motion:
			if got != [2]float64{959.5, 269.75} {
				t.Fatalf("wrong stream coordinates: %v", got)
			}
		case <-ctx.Done():
			t.Fatal("input did not reach the portal")
		}
	}
	if err := conn.Emit(fixtureSession, session+".Closed", values{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Context().Done():
	case <-ctx.Done():
		t.Fatal("portal session revocation did not stop capture")
	}
}
