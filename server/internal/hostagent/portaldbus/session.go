//go:build linux

// Package portaldbus connects an authorized XDG RemoteDesktop or ScreenCast
// session to the Linux Host without a Python/SEQPACKET intermediary.
package portaldbus

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const (
	destination = "org.freedesktop.portal.Desktop"
	root        = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	remote      = "org.freedesktop.portal.RemoteDesktop"
	screen      = "org.freedesktop.portal.ScreenCast"
	request     = "org.freedesktop.portal.Request"
	session     = "org.freedesktop.portal.Session"
)

type values = map[string]dbus.Variant

type Session struct {
	conn                  *dbus.Conn
	socket                *net.UnixConn
	owner                 string
	path                  dbus.ObjectPath
	ctx                   context.Context
	cancel                context.CancelFunc
	input                 chan event
	Node, Granted, Cursor uint32
	width, height         int32
}

type event struct {
	kind byte
	x, y float64
}

func Open(parent context.Context, drawMouse, metadata bool) (*Session, error) {
	ctx, cancel := context.WithCancel(parent)
	conn, socket, err := connect(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	p := &Session{conn: conn, socket: socket, ctx: ctx, cancel: cancel, input: make(chan event, 128)}
	approval, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err := p.authorize(approval, drawMouse, metadata); err != nil {
		p.Close()
		return nil, err
	}
	go p.writeInput()
	return p, nil
}

func connect(ctx context.Context) (*dbus.Conn, *net.UnixConn, error) {
	addresses := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if addresses == "" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, nil, errors.New("no local D-Bus session address")
		}
		addresses = "unix:path=" + url.PathEscape(filepath.Join(dir, "bus"))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var lastErr error = errors.New("no local Unix D-Bus session address")
	for _, address := range strings.Split(addresses, ";") {
		options, ok := strings.CutPrefix(address, "unix:")
		if !ok {
			continue
		}
		for _, option := range strings.Split(options, ",") {
			key, raw, _ := strings.Cut(option, "=")
			if key != "path" && key != "abstract" {
				continue
			}
			socket, err := url.PathUnescape(raw)
			if err != nil || socket == "" {
				continue
			}
			if key == "abstract" {
				socket = "@" + socket
			} else if !filepath.IsAbs(socket) {
				continue
			}
			dialer := net.Dialer{}
			nc, err := dialer.DialContext(ctx, "unix", socket)
			if err != nil {
				lastErr = err
				continue
			}
			transport := nc.(*net.UnixConn)
			deadline, _ := ctx.Deadline()
			_ = transport.SetDeadline(deadline)
			conn, err := dbus.ConnectUnix(transport, dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
			if err != nil {
				_ = transport.Close()
				lastErr = err
				continue
			}
			_ = transport.SetDeadline(time.Time{})
			return conn, transport, nil
		}
	}
	return nil, nil, lastErr
}

func (p *Session) Context() context.Context { return p.ctx }
func (p *Session) Close() {
	p.cancel()
	// Unblock a stalled Unix write before godbus waits for its writer.
	_ = p.socket.Close()
	_ = p.conn.Close()
}

func (p *Session) object() dbus.BusObject { return p.conn.Object(p.owner, root) }

func (p *Session) authorize(ctx context.Context, drawMouse, metadata bool) error {
	// Activate the portal through its standard D-Bus service and bind this
	// session to that exact service generation.
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	activation := p.conn.Object(destination, root).CallWithContext(callCtx, "org.freedesktop.DBus.Properties.GetAll", 0, screen)
	cancel()
	if activation.Err != nil {
		return activation.Err
	}
	if err := p.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, destination).Store(&p.owner); err != nil {
		return err
	}
	if !p.conn.SupportsUnixFDs() {
		return errors.New("session bus does not support PipeWire file descriptors")
	}
	remoteProps, screenProps := p.properties(ctx, remote), p.properties(ctx, screen)
	requested := value[uint32](remoteProps, "AvailableDeviceTypes") & 3
	if requested == 0 && value[uint32](screenProps, "version") == 0 {
		return errors.New("no screen capture portal")
	}
	owner := screen
	version := value[uint32](screenProps, "version")
	persist := version >= 4
	tokenFile := "wayland_restore_token"
	if requested != 0 {
		owner = remote
		persist = value[uint32](remoteProps, "version") >= 2
		tokenFile = "wayland_remote_token"
	}
	store := tokenPath(tokenFile)
	restore := values{}
	if persist {
		restore["persist_mode"] = dbus.MakeVariant(uint32(2))
		if token := loadToken(store); token != "" {
			restore["restore_token"] = dbus.MakeVariant(token)
		}
	}
	return p.start(ctx, owner, requested, screenProps, restore, store, drawMouse, metadata)
}

func (p *Session) start(ctx context.Context, owner string, requested uint32, screenProps, restore values, store string, drawMouse, metadata bool) error {
	result, err := p.request(ctx, owner+".CreateSession", values{"session_handle_token": dbus.MakeVariant(newToken())})
	if err != nil {
		return err
	}
	// Older portals expose the session path as a string rather than type o.
	p.path = value[dbus.ObjectPath](result, "session_handle")
	if p.path == "" {
		p.path = dbus.ObjectPath(value[string](result, "session_handle"))
	}
	if !p.path.IsValid() || !strings.HasPrefix(string(p.path), string(root)+"/session/") {
		return errors.New("portal returned an invalid session handle")
	}
	if err := p.watchSession(ctx); err != nil {
		return err
	}
	if requested != 0 {
		restore["types"] = dbus.MakeVariant(requested)
		if _, err := p.request(ctx, remote+".SelectDevices", restore, p.path); err != nil {
			return clearDeniedToken(err, restore, store)
		}
	}

	sources := values{"types": dbus.MakeVariant(uint32(1))}
	if requested == 0 {
		for key, entry := range restore {
			sources[key] = entry
		}
	}
	available := value[uint32](screenProps, "AvailableCursorModes")
	p.Cursor = selectsCursor(available, requested, drawMouse, metadata)
	if available&p.Cursor != 0 {
		sources["cursor_mode"] = dbus.MakeVariant(p.Cursor)
	}
	if _, err := p.request(ctx, screen+".SelectSources", sources, p.path); err != nil {
		return clearDeniedToken(err, restore, store)
	}
	result, err = p.request(ctx, owner+".Start", values{}, p.path, "")
	if err != nil {
		return clearDeniedToken(err, restore, store)
	}
	if err := p.setStream(result, requested); err != nil {
		return err
	}
	if token := value[string](result, "restore_token"); restore["persist_mode"].Value() != nil && token != "" {
		saveToken(store, token)
	}
	return nil
}

func selectsCursor(available, requested uint32, drawMouse, metadata bool) uint32 {
	if metadata && requested&2 != 0 && available&4 != 0 {
		return 4
	}
	if available&2 != 0 && (drawMouse || available&1 == 0) {
		return 2
	}
	return 1
}

func (p *Session) setStream(result values, requested uint32) error {
	type portalStream struct {
		Node uint32
		Info values
	}
	var streams []portalStream
	raw := result["streams"].Value()
	if raw == nil || dbus.Store([]any{raw}, &streams) != nil || len(streams) == 0 {
		return errors.New("portal returned no screen streams")
	}
	p.Node = streams[0].Node
	if p.Node == 0 || p.Node == math.MaxUint32 {
		return errors.New("portal returned an invalid PipeWire node")
	}
	p.Granted = value[uint32](result, "devices") & requested
	properties := streams[0].Info
	var dimensions struct{ Width, Height int32 }
	if raw := properties["size"].Value(); raw != nil && dbus.Store([]any{raw}, &dimensions) == nil {
		p.width, p.height = dimensions.Width, dimensions.Height
	}
	if p.width < 1 || p.height < 1 {
		p.Granted &^= 2
	}
	return nil
}

func (p *Session) properties(ctx context.Context, iface string) values {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var result values
	_ = p.object().CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, iface).Store(&result)
	return result
}

var errDenied = errors.New("portal denied screen sharing")

func (p *Session) request(ctx context.Context, method string, opts values, args ...any) (values, error) {
	token := newToken()
	opts["handle_token"] = dbus.MakeVariant(token)
	sender := strings.NewReplacer(":", "", ".", "_").Replace(p.conn.Names()[0])
	path := dbus.ObjectPath(string(root) + "/request/" + sender + "/" + token)
	signals := make(chan *dbus.Signal, 8)
	p.conn.Signal(signals)
	defer p.conn.RemoveSignal(signals)
	rule := []dbus.MatchOption{dbus.WithMatchSender(p.owner), dbus.WithMatchInterface(request),
		dbus.WithMatchMember("Response"), dbus.WithMatchObjectPath(path)}
	if err := p.conn.AddMatchSignalContext(ctx, rule...); err != nil {
		return nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(p.ctx, time.Second)
		defer cancel()
		_ = p.conn.RemoveMatchSignalContext(cleanup, rule...)
	}()
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	var handle dbus.ObjectPath
	err := p.object().CallWithContext(call, method, 0, append(args, opts)...).Store(&handle)
	cancel()
	if err != nil {
		return nil, err
	}
	if handle != path {
		return nil, errors.New("portal returned an unexpected request handle")
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case signal, ok := <-signals:
			if !ok {
				return nil, dbus.ErrClosed
			}
			if signal.Sender != p.owner || signal.Name != request+".Response" || signal.Path != path {
				continue
			}
			var code uint32
			var data values
			if err := dbus.Store(signal.Body, &code, &data); err != nil {
				return nil, err
			}
			if code != 0 {
				return nil, fmt.Errorf("%w (response %d)", errDenied, code)
			}
			return data, nil
		}
	}
}

func (p *Session) watchSession(ctx context.Context) error {
	signals := make(chan *dbus.Signal, 8)
	p.conn.Signal(signals)
	if err := p.conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(p.owner), dbus.WithMatchInterface(session),
		dbus.WithMatchMember("Closed"), dbus.WithMatchObjectPath(p.path)); err != nil {
		return err
	}
	if err := p.conn.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, destination)); err != nil {
		return err
	}
	// The owner might have changed before the match became active.
	var current string
	if err := p.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, destination).Store(&current); err != nil {
		return err
	}
	if p.owner != current {
		return errors.New("portal was restarted while opening the session")
	}
	go func() {
		defer p.conn.RemoveSignal(signals)
		defer p.Close()
		for {
			select {
			case <-p.ctx.Done():
				return
			case signal, ok := <-signals:
				if !ok || signal.Sender == p.owner && signal.Name == session+".Closed" && signal.Path == p.path ||
					signal.Sender == "org.freedesktop.DBus" && signal.Name == "org.freedesktop.DBus.NameOwnerChanged" &&
						len(signal.Body) == 3 && signal.Body[0] == destination && signal.Body[1] == p.owner {
					return
				}
			}
		}
	}()
	return nil
}

func (p *Session) PipewireFD() (*os.File, error) {
	ctx, cancel := context.WithTimeout(p.ctx, 3*time.Second)
	defer cancel()
	var fd dbus.UnixFD
	if err := p.object().CallWithContext(ctx, screen+".OpenPipeWireRemote", 0, p.path, values{}).Store(&fd); err != nil {
		return nil, err
	}
	if fd < 0 {
		return nil, errors.New("portal returned an invalid PipeWire descriptor")
	}
	if err := p.ctx.Err(); err != nil {
		_ = unix.Close(int(fd))
		return nil, err
	}
	unix.CloseOnExec(int(fd))
	return os.NewFile(uintptr(fd), "PipeWire"), nil
}

func (p *Session) Send(kind byte, x, y float64) bool {
	if p.ctx.Err() != nil || math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) ||
		kind == 'K' && p.Granted&1 == 0 || kind != 'K' && p.Granted&2 == 0 {
		return false
	}
	select {
	case p.input <- event{kind, x, y}:
		return true
	default:
	}
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case p.input <- event{kind, x, y}:
		return true
	case <-timer.C:
		p.Close()
	case <-p.ctx.Done():
	}
	return false
}

func (p *Session) writeInput() {
	for p.ctx.Err() == nil {
		select {
		case <-p.ctx.Done():
			return
		case input := <-p.input:
			p.notify(input)
		}
	}
}

func (p *Session) notify(input event) {
	call := func(method string, args ...any) {
		if p.ctx.Err() != nil {
			return
		}
		p.object().Go(remote+"."+method, dbus.FlagNoReplyExpected, nil, append([]any{p.path, values{}}, args...)...)
	}
	switch input.kind {
	case 'K':
		call("NotifyKeyboardKeysym", int32(input.x), uint32(input.y))
	case 'B':
		call("NotifyPointerButton", int32(input.x), uint32(input.y))
	case 'A':
		call("NotifyPointerMotionAbsolute", p.Node, input.x*float64(p.width-1), input.y*float64(p.height-1))
	case 'R':
		call("NotifyPointerMotion", input.x, input.y)
	case 'W':
		if input.y != 0 {
			call("NotifyPointerAxisDiscrete", uint32(0), -int32(input.y/120))
		}
		if input.x != 0 {
			call("NotifyPointerAxisDiscrete", uint32(1), int32(input.x/120))
		}
	}
}

func value[T any](props values, key string) T {
	v, _ := props[key].Value().(T)
	return v
}

func newToken() string { return "xdesk_" + strings.ReplaceAll(uuid.NewString(), "-", "") }

func tokenPath(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "xdesk", name)
}

func loadToken(path string) string {
	if path != "" {
		f, err := os.Open(path)
		if err == nil {
			defer f.Close()
			var buf [4096]byte
			n, _ := f.Read(buf[:])
			return strings.TrimSpace(string(buf[:n]))
		}
	}
	return ""
}

func saveToken(path, token string) {
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".wayland-token-*")
	if err != nil {
		return
	}
	name := f.Name()
	defer os.Remove(name)
	_, writeErr := f.WriteString(token)
	closeErr := f.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(name, path)
	}
}

func clearDeniedToken(err error, restore values, path string) error {
	if errors.Is(err, errDenied) && restore["restore_token"].Value() != nil && path != "" {
		_ = os.Remove(path)
	}
	return err
}
