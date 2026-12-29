//go:build !cgo

package main

import (
	"testing"
	"time"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/stream"
	"xdesk/server/pkg/mobilecore"
)

type mobilePairingListener struct{ attached chan struct{} }

func (mobilePairingListener) OnStatus(string)    {}
func (mobilePairingListener) OnKeyframeRequest() {}
func (mobilePairingListener) OnError(string)     {}
func (l mobilePairingListener) OnViewerCount(count int) {
	if count == 1 {
		select {
		case l.attached <- struct{}{}:
		default:
		}
	}
}

// Use the headless build so server tests do not require native viewer libraries.
// Only the account, signaling and encrypted relay run. No frames are captured.
func TestMobileAccountPairing(t *testing.T) {
	app, srv := setupTestServer(t)
	post := func(status int, path, token string, body any) map[string]any {
		t.Helper()
		code, res := doJSON(t, "POST", srv.URL+"/api/"+path, token, body)
		if code != status {
			t.Fatalf("%s: got %d want %d", path, code, status)
		}
		return res
	}
	login := map[string]string{"username": "owner", "password": "test-password-fixture", "setup_token": testSetupToken}
	account := post(200, "auth/register", "", login)
	user := account["user"].(map[string]any)["id"].(string)
	delete(login, "setup_token")
	controller := post(200, "auth/login", "", login)["token"].(string)
	if err := app.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	other := post(200, "auth/register", "", map[string]string{"username": "unrelated", "password": "test-password-fixture"})["token"].(string)

	hostCfg := &mobilecore.ScreenHostConfig{
		ServerURL: srv.URL, Token: account["token"].(string), DeviceID: "phone", AccountAccess: true,
	}
	hostCfg.SetEndpointKey(endpointkey.Generate())
	listener := mobilePairingListener{attached: make(chan struct{}, 1)}
	host := mobilecore.NewScreenHost(hostCfg, listener)
	host.Start()
	defer host.Stop()
	waitForSharing := func(enabled bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			device, err := app.store.GetDevice(user, "phone")
			online, _ := app.hub.HostPresence(user, "phone")
			if err == nil && online == enabled && device.AllowRemoteControl == enabled {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("screen share did not reach enabled=%v", enabled)
	}
	waitForSharing(true)

	_, pub := accountPairingRequest(t)
	const path = "devices/phone/account-pairing"
	post(403, path, other, pub)
	key, err := stream.RequestAccountKey(t.Context(), srv.URL, controller, "phone")
	if err != nil {
		t.Fatal(err)
	}
	// There is no direct transfer of the endpoint key between the test peers.
	cfg := &mobilecore.Config{
		ServerURL: srv.URL, Token: controller, DeviceID: "phone", DeviceOS: "Android",
		ViewOnly: true, TransportMode: "ws-relay",
	}
	cfg.SetEndpointKey(key)
	viewer := mobilecore.NewSession(cfg, nil)
	viewer.Start()
	defer viewer.Close()
	select {
	case <-listener.attached:
	case <-time.After(5 * time.Second):
		t.Fatal("account pairing did not authorize the view-only relay")
	}

	host.Stop()
	waitForSharing(false)
	post(403, path, controller, pub)
}
