package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func TestUpgradeCheckAllAccounts(t *testing.T) {
	app, srv := setupTestServer(t)
	req := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		code, res := doJSON(t, method, srv.URL+"/api/"+path, token, body)
		if code != want {
			t.Fatalf("%s: %d want %d", path, code, want)
		}
		return res
	}
	admin := req("POST", "auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "owner", "password": "password-for-test"}, 200)["token"].(string)
	if err := app.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	other := req("POST", "auth/register", "", map[string]string{"username": "other", "password": "password-for-test"}, 200)["token"].(string)
	for id, v := range map[string]string{"stable": "0.6.3", "preview": "0.6.4-dev.2", "unknown": "", "disabled": "0.6.3", "local": "0.6.4-dev.3", "offline": "0.6.4", "online": "0.6.4-dev.3"} {
		login := other
		if id == "stable" {
			login = admin
		}
		req("POST", "devices/register", login, map[string]any{"id": id, "name": "Desk", "version": v, "allow_remote_control": id != "disabled"}, 200)
	}
	fixtureHostCredential(t, srv.URL, other, "offline")
	token := fixtureHostCredential(t, srv.URL, other, "online")
	dialAccountPeer(t, stream.HostSignalURL(srv.URL, "online"), token)
	const path = "admin/upgrade-check?target=v0.6.4"
	req("GET", path, "", nil, 401)
	req("GET", path, other, nil, 403)
	req("GET", path, token, nil, 403)
	for _, bad := range []string{"", "latest", "v0.6.3", "v0.6.4%20bad", "v0.6.4+meta"} {
		req("GET", "admin/upgrade-check?target="+bad, admin, nil, 400)
	}
	check := req("GET", path, admin, nil, 200)
	if check["at_risk"] != float64(5) || check["disabled"] != float64(1) || check["target"] != "v0.6.4" ||
		check["target_in_window"] != true || check["minimum_host"] != firstAccountHost || check["maximum_target"] != lastAccountTarget {
		t.Fatal(check)
	}
	status := map[string]string{"stable": "legacy", "preview": "legacy", "unknown": "unknown_version", "local": "approval_required", "offline": "offline", "online": "account_access_seen"}
	action := map[string]string{"stable": "local_required", "preview": "local_required", "unknown": "local_required", "local": "local_required", "offline": "review", "online": "candidate"}
	for _, row := range check["hosts"].([]any) {
		d := row.(map[string]any)
		id := d["id"].(string)
		if d["status"] != status[id] || d["action"] != action[id] || d["owner"] == nil || d["lan_ip"] != nil || d["user_id"] != nil || d["grant_id"] != nil || d["online"] != (id == "online") {
			t.Fatal(d)
		}
		delete(status, id)
	}
	if len(status) != 0 {
		t.Fatal(status)
	}
	next := req("GET", "admin/upgrade-check?target=v0.6.5", admin, nil, 200)
	if next["target_in_window"] != false || next["at_risk"] != float64(6) {
		t.Fatal(next)
	}
}

func TestUpgradeWindow(t *testing.T) {
	online := func(string, string) (bool, bool) { return true, true }
	for _, tc := range []struct {
		version, target, status, action string
	}{
		{"0.6.4-dev.2", "v0.6.4", "legacy", "local_required"},
		{"0.6.4-dev.3", "v0.6.4", "account_access_seen", "candidate"},
		{"0.6.4-dev.11", "v0.6.4", "account_access_seen", "candidate"},
		{"v0.6.4", "v0.6.4", "account_access_seen", "current"},
		{"0.6.4-dev.3", "v0.6.4-dev.3", "account_access_seen", "current"},
		{"0.6.4", "v0.6.4-dev.3", "outside_window", "review"},
		{"0.6.5", "v0.6.4", "outside_window", "review"},
		{"0.6.4", "v0.6.5", "outside_window", "review"},
		{"", "v0.6.4", "unknown_version", "review"},
		{"0.6.4+unknown", "v0.6.4", "unknown_version", "review"},
	} {
		d := store.UpgradeDevice{ID: "host", Version: tc.version, Allowed: true, HasGrant: true}
		r := checkHostUpgrade(tc.target, 8, []store.UpgradeDevice{d}, online)
		if len(r.Hosts) != 1 || r.Hosts[0].Action != tc.action || r.Hosts[0].Status != tc.status ||
			(r.AtRisk != 0) != (tc.action == "review" || tc.action == "local_required") {
			t.Errorf("%s to %s: %#v", tc.version, tc.target, r)
		}
	}
}

func TestOfflineUpgradeCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "never create this.db")
	run := func(want int) upgradeReport {
		t.Helper()
		var out, diag bytes.Buffer
		var report upgradeReport
		code := inspectUpgrade([]string{"--check-upgrade", path}, &out, &diag)
		if code != want {
			t.Fatalf("exit %d: %s %s", code, &out, &diag)
		}
		if want != 1 {
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
		}
		return report
	}
	run(1)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("inspection created a database")
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run(0)
	if err := db.CreateUser(store.User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertDevice(store.Device{ID: "host", Name: "Desk", UserID: "owner", Version: "0.6.4-dev.3", AllowRemoteControl: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureHostGrant("owner", "host", "fixture"); err != nil {
		t.Fatal(err)
	}
	r := run(2)
	if len(r.Hosts) != 1 || r.Hosts[0].Status != "unverified" || r.Hosts[0].Online != nil || r.Hosts[0].Action != "review" {
		t.Fatal(r)
	}
}
