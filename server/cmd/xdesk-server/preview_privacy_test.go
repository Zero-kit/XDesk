package main

import (
	"bytes"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func TestDevicePrivacyStatusAndPreviewAcrossReconnect(t *testing.T) {
	_, server := setupTestServer(t)
	code, account := doJSON(t, "POST", server.URL+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken,
		"username": "preview-host", "password": "test-password-fixture",
	})
	if code != http.StatusOK {
		t.Fatalf("register: %d", code)
	}
	token := account["token"].(string)
	const id = "desktop"
	code, _ = doJSON(t, "POST", server.URL+"/api/devices/register", token, map[string]any{
		"id": id, "os": "windows", "allow_remote_control": true,
	})
	if code != http.StatusOK {
		t.Fatalf("register device: %d", code)
	}
	read := func(c *websocket.Conn) signaling.Message {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		var msg signaling.Message
		if err := c.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}
	dial := func(endpoint, credential string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": {"Bearer " + credential}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if msg := read(conn); msg.Type != "ws.ready" {
			t.Fatalf("missing greeting: %+v", msg)
		}
		return conn
	}
	controller := dial(stream.ControllerSignalURL(server.URL), token)
	check := func(active bool) {
		t.Helper()
		msg := read(controller)
		if msg.Type != "device.status" || msg.DeviceID != id || msg.Online == nil || !*msg.Online || msg.PrivacyActive == nil || *msg.PrivacyActive != active {
			t.Fatalf("expected status with privacy=%t, got %+v", active, msg)
		}
		code, data := doJSON(t, "GET", server.URL+"/api/devices", token, nil)
		if code != http.StatusOK || data["devices"].([]any)[0].(map[string]any)["privacy_active"] != active {
			t.Fatalf("expected list with privacy=%t, got %d %+v", active, code, data)
		}
	}
	hostToken := fixtureHostCredential(t, server.URL, token, id)
	hostURL := stream.HostSignalURL(server.URL, id)
	host := dial(hostURL, hostToken)
	check(false)
	privacy := func(active bool) {
		t.Helper()
		if err := host.WriteJSON(map[string]any{"type": "device.privacy", "privacy_active": active}); err != nil {
			t.Fatal(err)
		}
		check(active)
	}
	previewURL := server.URL + "/api/devices/" + id + "/preview"
	client := &http.Client{Timeout: 2 * time.Second}
	results := make(chan int, 1)
	request := func() string {
		t.Helper()
		req, _ := http.NewRequest("GET", previewURL, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		go func() {
			resp, err := client.Do(req)
			if err != nil {
				results <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			results <- resp.StatusCode
		}()
		msg := read(host)
		if msg.Type != "device.preview.req" || msg.SessionID == "" {
			t.Fatalf("unexpected capture: %+v", msg)
		}
		return msg.SessionID
	}
	upload := func(requestID string) {
		t.Helper()
		req, _ := http.NewRequest("POST", previewURL, bytes.NewReader([]byte{0xff, 0xd8, 0xff, 0xd9}))
		req.Header.Set("Authorization", "Bearer "+hostToken)
		req.Header.Set("X-XDesk-Preview-Request", requestID)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("upload: %d", resp.StatusCode)
		}
	}
	old := request()
	privacy(true)
	if got := <-results; got != http.StatusNoContent {
		t.Fatalf("pending capture not cancelled: %d", got)
	}
	upload(old)
	if code, _ := doJSON(t, "GET", previewURL+"?refresh=1", token, nil); code != http.StatusNoContent {
		t.Fatalf("private capture: %d", code)
	}
	privacy(false)
	upload(old)
	current := request()
	upload(current)
	if got := <-results; got != http.StatusOK {
		t.Fatalf("new capture: %d", got)
	}
	// Replace a still-connected host, then reconnect once more while private.
	// Neither the old frame nor its privacy setting belongs to the next socket.
	host = dial(hostURL, hostToken)
	check(false)
	next := request()
	upload(current)
	upload(next)
	if got := <-results; got != http.StatusOK {
		t.Fatalf("capture after reconnect: %d", got)
	}
	privacy(true)
	host = dial(hostURL, hostToken)
	check(false)
}
