package portforward

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

type fixedResolver []netip.Addr

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}

func TestPolicyPresets(t *testing.T) {
	for _, tc := range []struct {
		mode, address string
		allowed       bool
	}{
		{"", "127.0.0.1:80", true},
		{"", "[::1]:80", true},
		{"", "127.0.0.2:80", false},
		{"", "127.0.0.1:81", false},
		{"lan", "192.168.1.2:80", true},
		{"lan", "172.16.0.1:8080", true},
		{"lan", "100.64.0.1:80", false},
		{"lan", "169.254.1.2:80", false},
		{"custom", "10.25.0.1:80", true},
		{"custom", "10.26.0.1:80", false},
	} {
		policy, err := Compile(Settings{Enabled: true, Addresses: tc.mode, CIDRs: "10.25.0.0/24", Ports: "80, 8080-8081"})
		if err != nil {
			t.Fatal(err)
		}
		if got := policy.allows(netip.MustParseAddrPort(tc.address)); got != tc.allowed {
			t.Errorf("%q %s: got %v, want %v", tc.mode, tc.address, got, tc.allowed)
		}
	}
	for _, s := range []Settings{
		{Enabled: true, Addresses: "custom"},
		{Addresses: "custom", CIDRs: "10.0.0.1 garbage"},
		{Ports: "100-80"},
		{Ports: "80,"},
		{Ports: "65536"},
	} {
		if _, err := Compile(s); err == nil {
			t.Errorf("accepted invalid settings %+v", s)
		}
	}
}

func TestCustomPolicyAlwaysDeniesLinkLocalAndMetadata(t *testing.T) {
	policy, err := Compile(Settings{Enabled: true, Addresses: "custom", CIDRs: "0.0.0.0/0 ::/0"})
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"169.254.169.254:80", "[::ffff:169.254.169.254]:80", "[fe80::1]:80", "[fd00:ec2::254]:80", "100.100.100.200:80"} {
		if policy.allows(netip.MustParseAddrPort(address)) {
			t.Errorf("allowed reserved destination %s", address)
		}
	}
	for _, address := range []string{"100.100.100.201:80", "[fd00:ec2::255]:80", "127.0.0.1:80"} {
		if !policy.allows(netip.MustParseAddrPort(address)) {
			t.Errorf("denied ordinary custom destination %s", address)
		}
	}
}

func TestPolicyEventsAreSerializedThroughRevocation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	events := make(chan policyEvent, 4)
	session := &Session{notify: func(event policyEvent) {
		if event.reason == "first" {
			close(started)
			<-release
		}
		events <- event
	}}
	session.report(policyEvent{reason: "first"})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first event was not delivered")
	}
	session.report(policyEvent{reason: "second"})
	session.report(policyEvent{reason: "revoked", revoked: true})
	session.report(policyEvent{reason: "after revocation"})
	if len(events) != 0 {
		t.Fatal("notification overlapped the first delivery")
	}
	close(release)
	for _, want := range []string{"first", "second", "revoked"} {
		select {
		case event := <-events:
			if event.reason != want {
				t.Fatalf("got %q before %q", event.reason, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %q", want)
		}
	}
}

func TestResolveOnceAndRevoke(t *testing.T) {
	policy, err := Compile(Settings{Enabled: true, Addresses: "lan"})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(policy)
	host.resolver = fixedResolver{netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("192.168.1.5")}
	var sockets []net.Conn
	host.dial = func(_ context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "192.168.1.5:8080" && address != "127.0.0.1:8080" {
			t.Fatalf("dialed unvalidated target: %s %s", network, address)
		}
		first, second := net.Pipe()
		sockets = append(sockets, second)
		t.Cleanup(func() { _ = second.Close() })
		return first, nil
	}
	session, err := host.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	remote, err := session.Open(context.Background(), "rule", "device.example", 8080)
	if err != nil {
		t.Fatal(err)
	}
	if remote.Address().String() != "192.168.1.5:8080" {
		t.Fatalf("connected to %s", remote.Address())
	}
	if _, err := session.Open(context.Background(), "rule", "203.0.113.10", 8080); !errors.Is(err, ErrDenied) {
		t.Fatalf("invalid target: %v", err)
	}
	local, err := session.Open(context.Background(), "rule", "127.0.0.1", 8080)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	policy, _ = Compile(Settings{Enabled: true})
	host.Apply(policy, true)
	if _, err := sockets[0].Read(make([]byte, 1)); err == nil {
		t.Fatal("policy change left a noncompliant socket open")
	}
	select {
	case <-session.Done():
		t.Fatal("allowlist change terminated the whole session")
	default:
	}
	host.Apply(policy, false)
	<-session.Done()
	if _, err := sockets[1].Read(make([]byte, 1)); err == nil {
		t.Fatal("disabling remote control left a socket open")
	}
	if _, err := session.Open(context.Background(), "rule", "127.0.0.1", 8080); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked session: %v", err)
	}
	if _, err := host.Begin(context.Background()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled host: %v", err)
	}
}

func TestPolicyChangeDuringDial(t *testing.T) {
	policy, err := Compile(Settings{Enabled: true, Addresses: "lan"})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(policy)
	started := make(chan struct{})
	host.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	session, err := host.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	result := make(chan error, 1)
	go func() {
		_, err := session.Open(context.Background(), "rule", "192.168.1.5", 8080)
		result <- err
	}()
	<-started
	policy, _ = Compile(Settings{Enabled: true})
	host.Apply(policy, true)
	if err := <-result; !errors.Is(err, ErrDenied) {
		t.Fatalf("dial survived target policy change: %v", err)
	}
}

func TestSessionEnforcesItsBoundRule(t *testing.T) {
	policy, err := Compile(Settings{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(policy)
	host.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("incorrect rule reached the dialer")
		return nil, ErrProtocol
	}
	ctx := context.WithValue(context.Background(), sessionRuleKey{}, sessionRule{id: "bound-rule", protocol: ProtocolTCP})
	session, err := host.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	target, err := session.Open(context.Background(), "other-rule", "127.0.0.1", 80)
	if target != nil || !errors.Is(err, ErrProtocol) {
		t.Fatalf("rule mismatch: target=%v, error=%v", target, err)
	}
}
