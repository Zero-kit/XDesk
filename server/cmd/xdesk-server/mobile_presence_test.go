package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func TestMobileControllerPresenceIsSeparateFromScreenSharing(t *testing.T) {
	srv, server := setupTestServer(t)
	call := func(method, path, token string, payload any, want int) map[string]any {
		t.Helper()
		code, response := doJSON(t, method, server.URL+path, token, payload)
		if code != want {
			t.Fatalf("%s %s: got %d, want %d: %v", method, path, code, want, response)
		}
		return response
	}
	registerUser := func(username, setup string) string {
		t.Helper()
		return call("POST", "/api/auth/register", "", map[string]string{"setup_token": setup,
			"username": username, "password": "password123-fixture",
		}, http.StatusOK)["token"].(string)
	}
	token := registerUser("mobile-presence", testSetupToken)
	device := map[string]any{"id": "phone", "os": "Android 15", "allow_remote_control": false}
	call("POST", "/api/devices/register", token, device, http.StatusOK)

	assertPresence := func(host, controller bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			dev := call("GET", "/api/devices", token, nil, http.StatusOK)["devices"].([]any)[0].(map[string]any)
			if dev["online"] == host && dev["controller_online"] == controller {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("want host=%v controller=%v, got %v", host, controller, dev)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	connect := func(endpoint, hostToken string) *websocket.Conn {
		t.Helper()
		header := http.Header{}
		if hostToken == "" {
			ticket := call("POST", "/api/auth/ws-ticket", token, nil, http.StatusOK)["ticket"].(string)
			endpoint += "&ticket=" + ticket
		} else {
			header.Set("Authorization", "Bearer "+hostToken)
		}
		conn, _, err := websocket.DefaultDialer.Dial(endpoint, header)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var ready signaling.Message
		if err := conn.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" || ready.To == "" {
			t.Fatalf("first message must be the versioned greeting: %+v, %v", ready, err)
		}
		return conn
	}
	controllerURL := stream.ControllerSignalURL(server.URL) + "&mobile_device_id=phone"
	if err := srv.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	other := registerUser("other-mobile-presence", "")
	otherTicket := call("POST", "/api/auth/ws-ticket", other, nil, http.StatusOK)["ticket"].(string)
	rejected, response, err := websocket.DefaultDialer.Dial(controllerURL+"&ticket="+otherTicket, nil)
	if rejected != nil {
		_ = rejected.Close()
	}
	if response != nil {
		defer response.Body.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusNotFound {
		t.Fatalf("another account could attach presence: %v, %v", response, err)
	}

	assertPresence(false, false)
	observer := connect(stream.ControllerSignalURL(server.URL), "")
	first := connect(controllerURL, "")
	assertPresence(false, true)
	var message signaling.Message
	if err := observer.ReadJSON(&message); err != nil || message.Type != "device.status" || message.DeviceID != "phone" {
		t.Fatalf("observer did not get the presence change: %+v, %v", message, err)
	}

	device["allow_remote_control"] = true
	call("POST", "/api/devices/register", token, device, http.StatusOK)
	assertPresence(false, true)
	host := connect(stream.HostSignalURL(server.URL, "phone"), fixtureHostCredential(t, server.URL, token, "phone"))
	assertPresence(true, true)
	_ = host.Close()
	assertPresence(false, true)

	second := connect(controllerURL, "")
	_ = first.Close()
	assertPresence(false, true)
	_ = second.Close()
	assertPresence(false, false)
}
