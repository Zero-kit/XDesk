package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func TestAccountPreferencesIsolationAndRevisions(t *testing.T) {
	srv, ts := setupTestServer(t)
	request := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		code, out := doJSON(t, method, ts.URL+path, token, body)
		if code != want {
			t.Fatalf("%s %s: got %d %v, want %d", method, path, code, out, want)
		}
		return out
	}
	register := func(name, setup string) string {
		return request("POST", "/api/auth/register", "", map[string]any{"setup_token": setup, "username": name, "password": "password123-fixture"}, 200)["token"].(string)
	}
	a := register("alice", testSetupToken)
	if err := srv.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	b := register("bob", "")
	const snapshot = "/api/account/sync"
	const account = "/api/account/preferences"
	const device = "/api/account/device-preferences/host-a"
	request("GET", snapshot, "", nil, http.StatusUnauthorized)
	request("POST", "/api/devices/register", a, map[string]any{"id": "host-a", "name": "Host A"}, 200)
	request("POST", "/api/devices/host-a/host-credential", b, nil, http.StatusForbidden)
	hostToken := fixtureHostCredential(t, ts.URL, a, "host-a")
	hostURL := stream.HostSignalURL(ts.URL, "host-a")
	if conn, response, err := websocket.DefaultDialer.Dial(hostURL, http.Header{"Authorization": {"Bearer " + b}}); err == nil {
		_ = conn.Close()
		t.Fatal("another account opened the device's host socket")
	} else if response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unexpected response for an account credential: %v %v", response, err)
	}
	hostSocket, _, err := websocket.DefaultDialer.Dial(hostURL, http.Header{"Authorization": {"Bearer " + hostToken}})
	if err != nil {
		t.Fatal(err)
	}
	defer hostSocket.Close()
	_ = hostSocket.SetReadDeadline(time.Now().Add(2 * time.Second))
	var ready signaling.Message
	if err := hostSocket.ReadJSON(&ready); err != nil || ready.Type != "ws.ready" || ready.To == "" {
		t.Fatalf("host registration failed: %v %v", ready, err)
	}
	request("PATCH", device, b, map[string]any{"favorite": true}, 404)
	request("PATCH", account, a, map[string]any{"port_forward": true}, 400)
	request("PATCH", account, a, map[string]any{"fps_cap": 61}, 400)
	wsURL := stream.ControllerSignalURL(ts.URL)
	// The HTTP upgrade completes before the controller is registered.
	// Wait for ws.ready so the first PATCH cannot outrun the subscription.
	ws := dialAccountPeer(t, wsURL, a)
	waitForSync := func(revision int64, scope string) {
		t.Helper()
		if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		for {
			var msg signaling.Message
			if err := ws.ReadJSON(&msg); err != nil {
				t.Fatalf("waiting for account.sync revision %d (%s): %v", revision, scope, err)
			}
			if msg.Type == "account.sync" && msg.SyncRev == revision {
				if msg.Scope != scope {
					t.Fatalf("revision %d announced scope %q, want %q", revision, msg.Scope, scope)
				}
				return
			}
		}
	}
	first := request("PATCH", account, a, map[string]any{"theme": "dark"}, 200)
	waitForSync(1, "preferences")
	second := request("PATCH", account, a, map[string]any{"fps_cap": 120}, 200)
	if first["sync_rev"] != float64(1) || second["sync_rev"] != float64(2) {
		t.Fatalf("bad revisions: %v %v", first, second)
	}
	now := time.Now().UnixMilli()
	request("PATCH", device, a, map[string]any{"favorite": true, "last_connected_at": now, "stream_quality": "original"}, 200)
	replay := request("PATCH", device, a, map[string]any{"last_connected_at": now - 1}, 200)
	if replay["sync_rev"] != float64(3) {
		t.Fatalf("older connection time advanced revision: %v", replay)
	}
	request("PATCH", device, a, map[string]any{"stream_quality": nil}, 200)
	result := request("GET", snapshot, a, nil, 200)
	prefs := result["preferences"].(map[string]any)
	row := result["device_preferences"].([]any)[0].(map[string]any)
	if prefs["theme"] != "dark" || prefs["fps_cap"] != float64(120) || prefs["touch_mode"] != nil ||
		row["favorite"] != true || row["stream_quality"] != nil || row["last_connected_at"] != float64(now) {
		t.Fatalf("unexpected snapshot: %v", result)
	}
	other := request("GET", snapshot, b, nil, 200)
	if other["sync_rev"] != float64(0) || other["preferences"].(map[string]any)["theme"] != nil || len(other["device_preferences"].([]any)) != 0 {
		t.Fatalf("cross-account preference leak: %v", other)
	}
	android := request("POST", "/api/auth/login", "", map[string]any{"username": "alice", "password": "password123-fixture"}, 200)["token"].(string)
	androidSocket, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": {"Bearer " + android}})
	if err != nil {
		t.Fatal(err)
	}
	defer androidSocket.Close()
	_ = androidSocket.SetReadDeadline(time.Now().Add(2 * time.Second))
	var androidReady signaling.Message
	if err := androidSocket.ReadJSON(&androidReady); err != nil || androidReady.Type != "ws.ready" || androidReady.To == "" {
		t.Fatalf("second session did not connect: %v %v", androidReady, err)
	}
	t.Run("concurrent_account_and_device_edits", func(t *testing.T) {
		edit := func(t *testing.T, path, token string, fields map[string]any) {
			t.Helper()
			t.Parallel()
			status, body := doJSON(t, "PATCH", ts.URL+path, token, fields)
			if status != http.StatusOK {
				t.Fatalf("patch %s: %d %v", path, status, body)
			}
		}
		t.Run("desktop", func(t *testing.T) { edit(t, account, a, map[string]any{"quality": "eco"}) })
		t.Run("android", func(t *testing.T) { edit(t, device, android, map[string]any{"stream_touch_mode": "direct"}) })
	})
	for {
		var update signaling.Message
		if err := androidSocket.ReadJSON(&update); err != nil {
			t.Fatal(err)
		}
		if update.Type == "account.sync" && update.SyncRev == 6 {
			break
		}
	}
	for _, token := range []string{a, android} {
		current := request("GET", snapshot, token, nil, 200)
		if current["sync_rev"] != float64(6) || current["preferences"].(map[string]any)["quality"] != "eco" ||
			current["device_preferences"].([]any)[0].(map[string]any)["stream_touch_mode"] != "direct" {
			t.Fatalf("concurrent edits did not converge: %v", current)
		}
	}
	request("DELETE", "/api/devices/host-a", a, nil, 200)
	_ = hostSocket.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, _, err := hostSocket.ReadMessage(); err != nil {
			if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
				t.Fatal("deleted device's host socket stayed connected")
			}
			break
		}
	}
	waitForSync(7, "all")
	done := request("GET", snapshot, a, nil, 200)
	if done["sync_rev"] != float64(7) || len(done["device_preferences"].([]any)) != 0 {
		t.Fatalf("device deletion was not reflected in snapshot: %v", done)
	}
}

func TestAccountTemplatesOwnershipAndCascade(t *testing.T) {
	srv, ts := setupTestServer(t)
	send := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		code, data := doJSON(t, method, ts.URL+path, token, body)
		if code != want {
			t.Fatalf("%s %s = %d %v; want %d", method, path, code, data, want)
		}
		return data
	}
	signup := func(user, setup string) string {
		return send("POST", "/api/auth/register", "", map[string]any{"setup_token": setup, "username": user, "password": "password123-fixture"}, 200)["token"].(string)
	}
	owner := signup("alice", testSetupToken)
	if err := srv.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	other := signup("bob", "")
	send("POST", "/api/devices/register", owner, map[string]any{"id": "target", "name": "Target"}, 200)
	const forward = "/api/account/port-forward-rules"
	const touch = "/api/account/touch-layouts"
	const sync = "/api/account/sync"

	original := map[string]any{"device_id": "target", "name": "DB", "local_port": 5432, "target_port": 5432, "target_host": "127.0.0.1"}
	send("POST", forward, other, original, 404)
	original["listen_all_ipv4"] = true
	send("POST", forward, owner, original, 400)
	delete(original, "listen_all_ipv4")
	created := send("POST", forward, owner, original, 200)
	id := created["id"].(string)
	send("PATCH", forward+"/"+id, other, map[string]any{"name": "wrong owner"}, 404)
	send("PATCH", forward+"/"+id, owner, map[string]any{"device_id": "target"}, 400)
	send("PATCH", forward+"/"+id, owner, map[string]any{"target_port": 5433, "expected_rev": 1}, 200)
	send("PATCH", forward+"/"+id, owner, map[string]any{"name": "stale", "expected_rev": 1}, 409)

	empty := map[string]any{"opacity": 75, "keys": []any{}}
	layout := map[string]any{"wide": map[string]any{"opacity": 75, "keys": []any{
		map[string]any{"combo": "WASD", "x": .09, "y": .78, "size": 126},
	}}, "tall": empty}
	general := send("POST", touch, owner, map[string]any{"name": "General", "profile": 0, "selected": true, "layout_json": map[string]any{}}, 200)
	first := send("POST", touch, owner, map[string]any{"name": "Original", "device_id": "target", "selected": true, "layout_json": layout}, 200)
	firstID := first["id"].(string)
	send("PATCH", touch+"/"+firstID, owner, map[string]any{"name": "Stale", "expected_rev": 0}, 409)
	second := send("POST", touch, owner, map[string]any{"name": "Office", "device_id": "target", "profile": 1, "selected": true, "layout_json": layout}, 200)
	send("PATCH", touch+"/"+firstID, owner, map[string]any{"layout_json": map[string]any{"wide": map[string]any{"opacity": 75, "keys": nil}}}, 400)
	send("DELETE", touch+"/"+firstID, other, nil, 404)
	send("DELETE", touch+"/"+firstID+"?expected_rev=1", owner, nil, 409)
	snapshot := send("GET", sync, owner, nil, 200)
	selected := map[string]bool{}
	for _, data := range snapshot["touch_layouts"].([]any) {
		row := data.(map[string]any)
		selected[row["id"].(string)] = row["selected"].(bool)
		if row["id"] == firstID && len(row["layout_json"].(map[string]any)["tall"].(map[string]any)["keys"].([]any)) != 0 {
			t.Fatal("explicitly empty layout was not preserved")
		}
	}
	if selected[firstID] || !selected[second["id"].(string)] || !selected[general["id"].(string)] {
		t.Fatalf("selected slots should be independent by device binding: %v", selected)
	}
	send("DELETE", "/api/devices/target", owner, nil, 200)
	snapshot = send("GET", sync, owner, nil, 200)
	if len(snapshot["port_forward_rules"].([]any)) != 0 || snapshot["sync_rev"] != second["sync_rev"].(float64)+1 {
		t.Fatalf("device delete failed to publish a single cascading revision: %v", snapshot)
	}
	for _, data := range snapshot["touch_layouts"].([]any) {
		row := data.(map[string]any)
		if row["device_id"] != nil || (row["selected"] == true) != (row["id"] == general["id"]) {
			t.Fatalf("detached layout displaced an existing general selection: %v", row)
		}
	}
	send("DELETE", touch+"/"+firstID, owner, nil, 200)
}

func TestTouchLayoutFreshLoginAndIndependentDirections(t *testing.T) {
	_, ts := setupTestServer(t)
	call := func(method, path, token string, body any) map[string]any {
		t.Helper()
		status, result := doJSON(t, method, ts.URL+path, token, body)
		if status != 200 {
			t.Fatalf("%s %s: %d %v", method, path, status, result)
		}
		return result
	}
	credentials := map[string]any{"username": "touch-owner", "password": "password123-fixture"}
	credentials["setup_token"] = testSetupToken
	desktop := call("POST", "/api/auth/register", "", credentials)["token"].(string)
	delete(credentials, "setup_token")
	call("POST", "/api/devices/register", desktop, map[string]any{"id": "desktop", "name": "Desktop"})
	call("PATCH", "/api/account/preferences", desktop, map[string]any{"theme": "dark"})
	oldMobile := call("POST", "/api/auth/login", "", credentials)["token"].(string)
	wide := map[string]any{"opacity": 90, "keys": []any{map[string]any{"combo": "WASD", "x": .09, "y": .78, "size": 126}}}
	tall := map[string]any{"opacity": 40, "keys": []any{}}
	recipe := map[string]any{"device_id": "desktop", "profile": 2, "name": "Custom layout", "enabled": true, "selected": true,
		"layout_json": map[string]any{"wide": wide, "tall": tall}}
	const layouts = "/api/account/touch-layouts"
	created := call("POST", layouts, oldMobile, recipe)
	id := created["id"].(string)
	newMobile := call("POST", "/api/auth/login", "", credentials)["token"].(string)
	assertSnapshot := func(token string, wideOpacity, tallOpacity float64) {
		t.Helper()
		reply := call("GET", "/api/account/sync", token, nil)
		all := reply["touch_layouts"].([]any)
		if len(all) != 1 {
			t.Fatalf("expected one saved layout: %v", all)
		}
		row := all[0].(map[string]any)
		if row["id"] != id || row["enabled"] != true || row["selected"] != true || row["profile"] != float64(2) {
			t.Fatalf("layout metadata was lost: %v", row)
		}
		data := row["layout_json"].(map[string]any)
		w := data["wide"].(map[string]any)
		v := data["tall"].(map[string]any)
		keys := w["keys"].([]any)
		if len(keys) != 1 || keys[0].(map[string]any)["combo"] != "WASD" || w["opacity"] != wideOpacity ||
			v["opacity"] != tallOpacity || len(v["keys"].([]any)) != 0 {
			t.Fatalf("layout directions were lost: %v", data)
		}
	}
	assertSnapshot(newMobile, 90, 40)
	wide["opacity"], tall["opacity"] = 75, 60
	call("PATCH", layouts+"/"+id, oldMobile, map[string]any{"layout_directions": map[string]any{"wide": wide}})
	call("PATCH", layouts+"/"+id, newMobile, map[string]any{"layout_directions": map[string]any{"tall": tall}})
	assertSnapshot(newMobile, 75, 60)
	call("PATCH", layouts+"/"+id, newMobile, map[string]any{"layout_directions": map[string]any{"wide": nil}})
	snapshot := call("GET", "/api/account/sync", newMobile, nil)
	row := snapshot["touch_layouts"].([]any)[0].(map[string]any)
	directions := row["layout_json"].(map[string]any)
	if _, present := directions["wide"]; present || len(directions["tall"].(map[string]any)["keys"].([]any)) != 0 {
		t.Fatalf("reset and cleared layout were not distinct: %v", directions)
	}
}
