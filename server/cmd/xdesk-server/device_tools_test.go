package main

import (
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

func TestDeviceToolsFollowLiveHost(t *testing.T) {
	_, srv := setupTestServer(t)
	request := func(method, path, token string, body any) map[string]any {
		t.Helper()
		code, res := doJSON(t, method, srv.URL+"/api/"+path, token, body)
		if code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		return res
	}
	owner := request("POST", "auth/register", "", map[string]string{
		"username": "owner", "setup_token": testSetupToken, "password": "password-for-testing",
	})["token"].(string)
	request("POST", "devices/register", owner, map[string]string{"id": "desk", "os": "linux"})
	credential := fixtureHostCredential(t, srv.URL, owner, "desk")
	endpoint := stream.HostSignalURL(srv.URL, "desk")
	check := func(online bool, files, terminal any) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			row := request("GET", "devices", owner, nil)["devices"].([]any)[0].(map[string]any)
			if row["online"] == online && row["files_available"] == files && row["terminal_available"] == terminal {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("unexpected tool visibility: %+v", row)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	check(false, nil, nil)
	first := dialAccountPeer(t, endpoint+"&files=true&terminal=false", credential)
	check(true, true, false)
	// A replacement host supersedes the old policy even if the old client is still closing.
	second := dialAccountPeer(t, endpoint+"&files=false&terminal=true", credential)
	_ = first.Close()
	check(true, false, true)
	_ = second.Close()
	check(false, nil, nil)
	legacy := dialAccountPeer(t, endpoint, credential)
	check(true, nil, nil)
	_ = legacy.Close()
	check(false, nil, nil)
	dialAccountPeer(t, endpoint+"&files=unknown&terminal=true&terminal=false", credential)
	check(true, nil, nil)
}
