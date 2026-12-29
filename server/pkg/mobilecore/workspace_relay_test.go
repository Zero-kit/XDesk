package mobilecore

import (
	"bytes"
	"testing"

	"xdesk/server/internal/relaywire"
)

const mobilePairingKey = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
const otherPairingKey = "xdp1_AQECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

func workspacePeers(t *testing.T, hostID, key string) (*WorkspaceRelay, *relaywire.Session, []byte) {
	t.Helper()
	client, err := NewWorkspaceRelay("hl_workspace", mobilePairingKey)
	if err != nil {
		t.Fatal(err)
	}
	host, err := relaywire.New(true)
	if err != nil {
		t.Fatal(err)
	}
	hello, err := client.Hello()
	if err != nil || len(hello) != 66 {
		t.Fatalf("bad hello: %v len=%d", err, len(hello))
	}
	hostHello := host.Hello()
	if err = host.Accept(hello, hostID, key); err != nil {
		t.Fatal(err)
	}
	return client, host, hostHello
}

func TestAndroidWorkspaceRelay(t *testing.T) {
	client, host, hello := workspacePeers(t, "workspace/hl_workspace", mobilePairingKey)
	request := []byte("\x03{\"type\":\"workspace.list\"}")
	if _, err := client.Seal(request); err == nil {
		t.Fatal("accepted request before handshake")
	}
	proof, err := client.Handshake(hello)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Hello(); err == nil {
		t.Fatal("repeated hello")
	}
	if err = host.Verify(proof); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Seal(request); err == nil {
		t.Fatal("accepted request before verifying peer")
	}
	if _, err = client.Open(request); err == nil {
		t.Fatal("accepted plaintext before verifying peer")
	}
	proof, err = host.Proof()
	if err != nil {
		t.Fatal(err)
	}
	ack, err := client.Handshake(proof)
	if len(ack) != 0 || err != nil {
		t.Fatalf("unexpected proof reply: %v %v", ack, err)
	}
	if _, err := client.Handshake(proof); err == nil {
		t.Fatal("accepted repeated proof")
	}
	wire, err := client.Seal(request)
	if err != nil || bytes.Contains(wire, []byte("workspace.list")) {
		t.Fatalf("request encryption failed: %v", err)
	}
	got, err := host.Open(wire)
	if err != nil || !bytes.Equal(got, request) {
		t.Fatalf("host got %q: %v", got, err)
	}
	reply := []byte("\x03{\"type\":\"workspace.list.result\"}")
	if _, err := client.Open(reply); err == nil {
		t.Fatal("accepted plaintext after handshake")
	}
	wire, err = host.Seal(reply)
	if err != nil {
		t.Fatal(err)
	}
	got, err = client.Open(wire)
	if err != nil || !bytes.Equal(got, reply) {
		t.Fatalf("client got %q: %v", got, err)
	}
	if _, err = client.Open(wire); err == nil {
		t.Fatal("accepted repeated ciphertext")
	}
}

func TestAndroidWorkspaceRejectMismatch(t *testing.T) {
	client, host, hello := workspacePeers(t, "workspace/hl_other", mobilePairingKey)
	if _, err := client.Handshake(hello); err != nil {
		t.Fatal(err)
	}
	proof, err := host.Proof()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Handshake(proof); err == nil {
		t.Fatal("accepted mismatching session ID")
	}
}

func TestAndroidWorkspaceRequiresPairing(t *testing.T) {
	for _, bad := range []string{"", "account.jwt.token", mobilePairingKey + "="} {
		if _, err := NewWorkspaceRelay("hl_workspace", bad); err == nil {
			t.Fatal("workspace accepted an invalid key")
		}
	}
	for _, tc := range []struct{ mode, key string }{{"workspace", otherPairingKey}, {"desktop", mobilePairingKey}} {
		client, host, hello := workspacePeers(t, tc.mode+"/hl_workspace", tc.key)
		if _, err := client.Handshake(hello); err != nil {
			t.Fatal(err)
		}
		proof, err := host.Proof()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = client.Handshake(proof); err == nil {
			t.Fatal("workspace accepted a different device key or mode")
		}
	}
}
