package main

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/pion/turn/v4"
)

func TestRelayProbeVerifiesCredentials(t *testing.T) {
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := socket.LocalAddr().String()
	server, err := turn.NewServer(turn.ServerConfig{
		Realm: "localhost",
		AuthHandler: func(name, realm string, _ net.Addr) ([]byte, bool) {
			return turn.GenerateAuthKey(name, realm, "valid"), name == "fixture"
		},
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn: socket,
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
				RelayAddress: net.ParseIP("127.0.0.1"), Address: "127.0.0.1",
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	for _, test := range []struct{ kind, password, expected string }{
		{"stun", "", ""},
		{"turn", "valid", ""},
		{"turn", "wrong", "turn_failed"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		result := probeRelay(ctx, test.kind, test.kind+":"+address, "fixture", test.password)
		cancel()
		if result.failure != test.expected || result.ip != "127.0.0.1" || (result.failure == "" && result.rtt < 1) {
			t.Fatalf("%s result %+v, expected %q", test.kind, result, test.expected)
		}
	}
}

func TestRelayProbeDeadlineAndAddress(t *testing.T) {
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	result := probeRelay(ctx, "turn", "turn:"+socket.LocalAddr().String(), "", "")
	if result.failure != "turn_timeout" || time.Since(start) > time.Second {
		t.Fatalf("silent TURN result %+v after %v", result, time.Since(start))
	}
	for _, raw := range []string{"stun:example.com", "turn:localhost:0", "turn:localhost:65536", "https://example.com"} {
		if relayURI(raw, "turn") != nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if uri := relayURI("turns:example.com?transport=tcp", "turn"); uri == nil || !uri.IsSecure() || uri.Port != 5349 {
		t.Fatalf("invalid TLS URI %+v", uri)
	}
}

func TestInvalidRelaySettingsCannotPartiallyApply(t *testing.T) {
	_, api := setupTestServer(t)
	_, login := doJSON(t, "POST", api.URL+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "settings-fixture", "password": "test-password-fixture"})
	token := login["token"].(string)
	for field, bad := range map[string]string{"turn_public_port": "70000", "turn_url": "stun:wrong.example", "stun_url": "turn:wrong.example"} {
		code, _ := doJSON(t, "PATCH", api.URL+"/api/admin/settings", token, map[string]any{
			"public_host": "changed.example.com", field: bad, "registration_open": true,
		})
		if code != 400 {
			t.Fatalf("expected invalid %s to fail, got %d", field, code)
		}
		code, cfg := doJSON(t, "GET", api.URL+"/api/admin/settings", token, nil)
		if code != 200 || cfg["public_host"] == "changed.example.com" || cfg["registration_open"] != false {
			t.Fatalf("partial write after invalid %s", field)
		}
	}
}
