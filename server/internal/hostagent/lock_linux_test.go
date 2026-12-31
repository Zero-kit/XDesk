package hostagent

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeLoginSession struct {
	locked atomic.Bool
	calls  atomic.Int32
}

func (s *fakeLoginSession) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(iface == loginSession && name == "LockedHint" && s.locked.Load()), nil
}

func (s *fakeLoginSession) Lock() *dbus.Error { s.calls.Add(1); return nil }

func TestLockPrivateBus(t *testing.T) {
	if os.Getenv("XDESK_TEST_PRIVATE_BUS") != "1" {
		t.Skip("requires isolated dbus-run-session")
	}
	service, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	const path dbus.ObjectPath = "/org/freedesktop/login1/session/test"
	s := &fakeLoginSession{}
	for _, iface := range []string{properties, loginSession} {
		if err := service.Export(s, path, iface); err != nil {
			t.Fatal(err)
		}
	}
	if status, err := service.RequestName(loginService, dbus.NameFlagDoNotQueue); err != nil || status != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(status, err)
	}
	run := func(limit time.Duration) error {
		bus, err := dbus.ConnectSessionBus()
		if err != nil {
			t.Fatal(err)
		}
		defer bus.Close()
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		return lockSession(ctx, bus, path)
	}
	if run(150*time.Millisecond) == nil {
		t.Fatal("unconfirmed lock accepted")
	}
	go func() {
		for s.calls.Load() < 2 {
			select {
			case <-t.Context().Done():
				return
			case <-time.After(time.Millisecond):
			}
		}
		time.Sleep(20 * time.Millisecond)
		s.locked.Store(true)
		_ = service.Emit(path, properties+".PropertiesChanged", loginSession, map[string]dbus.Variant{"LockedHint": dbus.MakeVariant(true)}, []string{})
	}()
	if err := run(800 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := run(200 * time.Millisecond); err != nil || s.calls.Load() != 2 {
		t.Fatal("relocked", err)
	}
}
