package portforward

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type controllerTestTransport struct {
	done      chan struct{}
	targets   chan string
	closeOnce sync.Once
}

func (t *controllerTestTransport) Done() <-chan struct{} { return t.done }

func (t *controllerTestTransport) Close() error {
	t.closeOnce.Do(func() { close(t.done) })
	return nil
}

func (t *controllerTestTransport) Bridge(ctx context.Context, local *net.TCPConn, _, host string, _ uint16, ready func()) error {
	ready()
	t.targets <- host
	<-ctx.Done()
	return local.Close()
}

func TestControllerEditPreservesConnections(t *testing.T) {
	wire := &controllerTestTransport{done: make(chan struct{}), targets: make(chan string, 4)}
	conflict := listenTestTCP(t)
	conflictPort := uint16(conflict.Addr().(*net.TCPAddr).Port)
	available, err := RandomPort()
	if err != nil {
		t.Fatal(err)
	}
	rule := Rule{ID: "test", Device: "host", LocalPort: available, TargetHost: "old.example", TargetPort: 3000}
	var persistError error
	controller := NewController([]Rule{rule}, func(context.Context, Rule) (Transport, error) { return wire, nil },
		func([]Rule) error { return persistError })
	defer controller.Close("test")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := controller.Enable(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}

	dial := func(address, target string) net.Conn {
		t.Helper()
		socket, err := net.DialTimeout("tcp4", address, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = socket.Close() })
		select {
		case got := <-wire.targets:
			if got != target {
				t.Fatalf("got target %q, want %q", got, target)
			}
		case <-ctx.Done():
			t.Fatal("the listener did not hand off the connection")
		}
		return socket
	}
	first := dial(rule.LocalAddress(), "old.example")

	edit := rule
	edit.LocalPort = conflictPort
	edit.TargetHost = "new.example"
	if err := controller.Save(edit); !errors.Is(err, ErrPortOccupied) {
		t.Fatalf("expected bind failure, got %v", err)
	}
	_ = dial(rule.LocalAddress(), "old.example")
	available, err = RandomPort()
	if err != nil {
		t.Fatal(err)
	}
	edit.LocalPort = available
	persistError = errors.New("disk error")
	if err := controller.Save(edit); !errors.Is(err, persistError) {
		t.Fatalf("expected persistence failure, got %v", err)
	}
	_ = dial(rule.LocalAddress(), "old.example")
	persistError = nil
	if err := controller.Save(edit); err != nil {
		t.Fatal(err)
	}
	_ = dial(edit.LocalAddress(), "new.example")
	if socket, err := net.DialTimeout("tcp4", rule.LocalAddress(), time.Second); err == nil {
		_ = socket.Close()
		t.Fatal("old listener remained available after the edit")
	}
	_ = first.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	var data [1]byte
	_, err = first.Read(data[:])
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("old connection was interrupted by the edit: %v", err)
	}
	if err := controller.Disable(rule.ID); err != nil {
		t.Fatal(err)
	}
	_ = first.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := first.Read(data[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("disabled rule left old connection open: %v", err)
	}
}

func TestDisabledTargetDoesNotBind(t *testing.T) {
	port, err := RandomPort()
	if err != nil {
		t.Fatal(err)
	}
	rule := Rule{ID: "test", Device: "host", LocalPort: port, TargetHost: "127.0.0.1", TargetPort: 80}
	c := NewController([]Rule{rule}, func(context.Context, Rule) (Transport, error) { return nil, ErrDisabled },
		func([]Rule) error { return nil })
	if err := c.Enable(context.Background(), rule.ID); !errors.Is(err, ErrDisabled) {
		t.Fatalf("unexpected enable result: %v", err)
	}
	listener, err := rule.bind()
	if err != nil {
		t.Fatalf("failed handshake occupied port: %v", err)
	}
	_ = listener.Close()
}

func TestListenerScopeRequiresOptIn(t *testing.T) {
	var legacy Rule
	if err := json.Unmarshal([]byte(`{"id":"loopback","device_id":"host","target_host":"127.0.0.1","target_port":8080}`), &legacy); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		allIPv4 bool
		wantIP  string
	}{
		{false, "127.0.0.1"},
		{true, "0.0.0.0"},
	} {
		rule := legacy
		if tc.allIPv4 {
			rule.ListenAllIPv4 = true
		}
		listener, err := rule.bind()
		if err != nil {
			t.Fatal(err)
		}
		addr := listener.Addr().(*net.TCPAddr)
		if got := addr.IP.String(); got != tc.wantIP {
			t.Errorf("listener address = %s, want %s", got, tc.wantIP)
		}
		_ = listener.Close()
	}
	if legacy.ListenAllIPv4 {
		t.Fatal("legacy rule opted in to external access")
	}
}

func TestAllIPv4RuleAcceptsNonLoopbackConnection(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var ip net.IP
	for _, addr := range addrs {
		if prefix, ok := addr.(*net.IPNet); ok && prefix.IP.To4() != nil && prefix.IP.IsGlobalUnicast() {
			ip = prefix.IP.To4()
			break
		}
	}
	if ip == nil {
		t.Skip("test host has no non-loopback IPv4 address")
	}
	rule := Rule{ID: "external", Device: "host", TargetHost: "127.0.0.1", TargetPort: 8080, ListenAllIPv4: true}
	port, err := rule.randomPort()
	if err != nil {
		t.Fatal(err)
	}
	rule.LocalPort = port
	transport := &controllerTestTransport{done: make(chan struct{}), targets: make(chan string, 1)}
	controller := NewController([]Rule{rule}, func(context.Context, Rule) (Transport, error) { return transport, nil },
		func([]Rule) error { return nil })
	defer controller.Close("test")
	if err := controller.Enable(context.Background(), rule.ID); err != nil {
		t.Fatal(err)
	}
	socket, err := net.DialTimeout("tcp4", (&net.TCPAddr{IP: ip, Port: int(port)}).String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	select {
	case target := <-transport.targets:
		if target != rule.TargetHost {
			t.Fatalf("forward target = %s, want %s", target, rule.TargetHost)
		}
	case <-time.After(time.Second):
		t.Fatal("non-loopback connection did not reach the forwarding transport")
	}
	localOnly := rule
	localOnly.ListenAllIPv4 = false
	if err := controller.Save(localOnly); !errors.Is(err, ErrStopBeforeChangingScope) {
		t.Fatalf("scope changed while rule was running: %v", err)
	}
	localOnly.ID = "loopback"
	if err := controller.Save(localOnly); err != nil {
		t.Fatal(err)
	}
	if err := controller.Enable(context.Background(), localOnly.ID); !errors.Is(err, ErrPortInUse) {
		t.Fatalf("loopback reused an active wildcard port: %v", err)
	}
	if err := controller.Disable(rule.ID); err != nil {
		t.Fatal(err)
	}
	if connection, err := net.DialTimeout("tcp4", (&net.TCPAddr{IP: ip, Port: int(port)}).String(), time.Second); err == nil {
		_ = connection.Close()
		t.Fatal("external listener was left open after disabling the rule")
	}
}
