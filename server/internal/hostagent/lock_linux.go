package hostagent

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	loginService = "org.freedesktop.login1"
	loginSession = loginService + ".Session"
	properties   = "org.freedesktop.DBus.Properties"
)

func LockWorkstation() error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	session := os.Getenv("XDG_SESSION_ID")
	if session == "" {
		session = "auto"
	}
	bus, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err == nil {
		defer bus.Close()
		var path dbus.ObjectPath
		err = bus.Object(loginService, "/org/freedesktop/login1").CallWithContext(ctx, loginService+".Manager.GetSession", 0, session).Store(&path)
		if err == nil && path.IsValid() {
			return lockSession(ctx, bus, path)
		}
	}
	// A screensaver request can still help on desktops without logind, but
	// activation alone cannot confirm that a password is now required.
	if fallback := lockScreenSaver(ctx); fallback != nil {
		return fmt.Errorf("logind session: %v, screensaver: %w", err, fallback)
	}
	return fmt.Errorf("cannot confirm locked session without logind: %v", err)
}

func lockScreenSaver(ctx context.Context) error {
	bus, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer bus.Close()
	const service = "org.freedesktop.ScreenSaver"
	return bus.Object(service, "/org/freedesktop/ScreenSaver").CallWithContext(ctx, service+".Lock", 0).Err
}

func lockSession(ctx context.Context, bus *dbus.Conn, path dbus.ObjectPath) error {
	obj := bus.Object(loginService, path)
	locked := func() bool {
		var state dbus.Variant
		if obj.CallWithContext(ctx, properties+".Get", 0, loginSession, "LockedHint").Store(&state) != nil {
			return false
		}
		ok, _ := state.Value().(bool)
		return ok
	}
	if locked() {
		return nil
	}
	changes := make(chan *dbus.Signal, 4)
	bus.Signal(changes)
	defer bus.RemoveSignal(changes)
	// This connection is private to the request. Close removes the subscription.
	watchErr := bus.AddMatchSignalContext(ctx, dbus.WithMatchSender(loginService), dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(properties), dbus.WithMatchMember("PropertiesChanged"))
	if err := obj.CallWithContext(ctx, loginSession+".Lock", 0).Err; err != nil {
		if fallback := lockScreenSaver(ctx); fallback != nil {
			return fmt.Errorf("logind lock: %v, screensaver: %w", err, fallback)
		}
	}
	if watchErr != nil {
		return verifySessionLock(ctx, locked)
	}
	// Read back after subscribing to cover changes during the request.
	// Some compositors do not send a PropertiesChanged notification.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for !locked() {
		select {
		case <-ctx.Done():
			return fmt.Errorf("desktop lock unconfirmed: %w", ctx.Err())
		case _, ok := <-changes:
			if !ok {
				return fmt.Errorf("logind closed before lock confirmation")
			}
		case <-ticker.C:
		}
	}
	return nil
}
