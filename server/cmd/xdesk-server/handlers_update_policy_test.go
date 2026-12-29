package main

import (
	"net/http"
	"testing"
)

func TestUpdatePolicyHTTP(t *testing.T) {
	_, server := setupTestServer(t)
	call := func(method, path, token string, payload any, want int) map[string]any {
		t.Helper()
		code, response := doJSON(t, method, server.URL+path, token, payload)
		if code != want {
			t.Fatalf("%s %s: got %d, want %d: %v", method, path, code, want, response)
		}
		return response
	}
	token := call("POST", "/api/auth/register", "", map[string]any{"setup_token": testSetupToken,
		"username": "policy-owner", "password": "password123-fixture",
	}, http.StatusOK)["token"].(string)
	device := map[string]any{"id": "mobile", "name": "Mobile", "os": "Android", "allow_remote_control": false}
	call("POST", "/api/devices/register", token, device, http.StatusOK)
	receipt := map[string]any{"channel": "stable", "revision": 0, "version": "0.6.2", "build_code": 18}
	call("POST", "/api/update-device/receipt", token, receipt, http.StatusForbidden)
	call("POST", "/api/update-device/bind", token, map[string]any{
		"device_id": "mobile", "device_credential": "09751b1d-7809-4a08-b64a-d20f5c533243",
	}, http.StatusOK)
	call("POST", "/api/update-device/receipt", token, receipt, http.StatusNoContent)
	response := call("PATCH", "/api/account/update-channel", token, map[string]any{
		"update_channel": "preview",
	}, http.StatusOK)
	follower := response["devices"].([]any)[0].(map[string]any)
	if follower["effective_update_channel"] != "preview" || follower["update_channel_rev"] != float64(1) ||
		follower["reported_update_channel"] != "stable" || follower["reported_update_channel_rev"] != float64(0) {
		t.Fatalf("unexpected follower state: %v", follower)
	}
	call("POST", "/api/update-device/receipt", token, receipt, http.StatusConflict)
	receipt["revision"], receipt["channel"] = 1, "preview"
	call("POST", "/api/update-device/receipt", token, receipt, http.StatusNoContent)
	call("PATCH", "/api/devices/mobile/update-channel", token, map[string]any{
		"update_channel": "", "update_channel_locked": true,
	}, http.StatusBadRequest)

	other := call("POST", "/api/auth/login", "", map[string]any{
		"username": "policy-owner", "password": "password123-fixture",
	}, http.StatusOK)["token"].(string)
	call("POST", "/api/update-device/bind", other, map[string]any{
		"device_id": "mobile", "device_credential": "04c6155f-08cb-40d2-b187-f664b938be76",
	}, http.StatusForbidden)
	call("POST", "/api/update-device/receipt", other, receipt, http.StatusForbidden)
}
