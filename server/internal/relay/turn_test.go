package relay

import (
	"net"
	"testing"
)

func TestRelayUpdateHostAndLoopbackGuard(t *testing.T) {
	srv, err := Start("127.0.0.1:0", "", "xdesk.local", 49152, 49252, func() (string, string) {
		return "xdesk", "secret"
	}, func(string) bool { return false })
	if err != nil {
		t.Fatalf("Start relay failed: %v", err)
	}
	defer srv.Close()

	minP, maxP := srv.PortRange()
	if minP != 49152 || maxP != 49252 {
		t.Fatalf("expected port range 49152-49252, got %d-%d", minP, maxP)
	}

	srv.UpdateHost("47.100.1.2")
	if got := srv.CurrentRelayIP(); got != "47.100.1.2" {
		t.Fatalf("expected relay IP 47.100.1.2, got %s", got)
	}

	for _, host := range []string{"localhost", "198.18.0.1", "[::ffff:198.19.255.254]"} {
		srv.UpdateHost(host)
		if got := srv.CurrentRelayIP(); got != "47.100.1.2" {
			t.Fatalf("host %s overwrote working relay address with %s", host, got)
		}
	}
}

func TestRelayRejectsFixedFakeIP(t *testing.T) {
	srv, err := Start("127.0.0.1:0", "198.19.0.1", "xdesk.local", 0, 0, func() (string, string) {
		return "xdesk", "secret"
	}, func(string) bool { return false })
	if err == nil {
		srv.Close()
		t.Fatal("proxy Fake-IP accepted as a fixed relay address")
	}
}

func TestRelayFixedIPModeIgnoresUpdateHost(t *testing.T) {
	srv, err := Start("127.0.0.1:0", "203.0.113.5", "xdesk.local", 0, 0, func() (string, string) {
		return "xdesk", "secret"
	}, func(string) bool { return false })
	if err != nil {
		t.Fatalf("Start relay failed: %v", err)
	}
	defer srv.Close()

	if got := srv.CurrentRelayIP(); got != "203.0.113.5" {
		t.Fatalf("expected fixed relay IP 203.0.113.5, got %s", got)
	}

	srv.UpdateHost("47.100.1.2")
	if got := srv.CurrentRelayIP(); got != "203.0.113.5" {
		t.Fatalf("expected fixed relay IP to remain 203.0.113.5, got %s", got)
	}
}

func TestDynamicRelayGeneratorAllocatePacketConn(t *testing.T) {
	gen := &dynamicRelayGenerator{
		relayIP: net.IPv4(127, 0, 0, 1),
		minPort: 49200,
		maxPort: 49210,
		address: "127.0.0.1",
	}
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	gen.SetIP(net.IPv4(47, 100, 1, 2))
	conn, addr, err := gen.AllocatePacketConn("udp4", 0)
	if err != nil {
		t.Fatalf("AllocatePacketConn failed: %v", err)
	}
	defer conn.Close()

	udpAddr, ok := addr.(*net.UDPAddr)
	if !ok {
		t.Fatalf("expected *net.UDPAddr, got %T", addr)
	}
	if udpAddr.IP.String() != "47.100.1.2" {
		t.Fatalf("expected relay IP 47.100.1.2, got %s", udpAddr.IP.String())
	}
	if udpAddr.Port < 49200 || udpAddr.Port > 49210 {
		t.Fatalf("expected allocated port in 49200-49210, got %d", udpAddr.Port)
	}
}

func TestTURNPrivatePolicy(t *testing.T) {
	for _, setting := range []string{"true", "false"} {
		t.Setenv("XDESK_TURN_DENY_PRIVATE", setting)
		for _, ip := range []string{"10.0.0.1", "172.16.5.1", "192.168.1.1", "fd00::1", "100.64.0.1", "100.127.255.254"} {
			if allowTURNPeerIP(nil, net.ParseIP(ip)) != (setting == "false") {
				t.Errorf("policy %s for %s", setting, ip)
			}
		}
		if !allowTURNPeerIP(nil, net.ParseIP("203.0.113.10")) || allowTURNPeerIP(nil, net.ParseIP("::1")) || allowTURNPeerIP(nil, net.ParseIP("169.254.1.2")) {
			t.Errorf("unexpected baseline for %s", setting)
		}
	}
}

func TestAllowTURNPeerIP(t *testing.T) {
	t.Setenv("XDESK_TURN_DENY_PRIVATE", "")
	blocked := []string{"0.0.0.0", "0.10.20.30", "127.0.0.1", "169.254.169.254", "198.18.0.1", "198.19.255.254", "::ffff:198.19.0.1", "::1", "fe80::1", "224.0.0.1"}
	for _, s := range blocked {
		if allowTURNPeerIP(nil, net.ParseIP(s)) {
			t.Fatalf("expected peer IP %s to be blocked", s)
		}
	}
	allowed := []string{"192.168.1.10", "10.0.0.5", "203.0.113.10"}
	for _, s := range allowed {
		if !allowTURNPeerIP(nil, net.ParseIP(s)) {
			t.Fatalf("expected peer IP %s to be allowed", s)
		}
	}
}
