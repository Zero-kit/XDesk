package main

import (
	"github.com/pquerna/otp/totp"
	"testing"
	"time"
)

func TestFactorLifecycle(t *testing.T) {
	_, ts := setupTestServer(t)
	const password = "a long passphrase"
	post := func(path, token string, params map[string]string, want int) map[string]any {
		t.Helper()
		params["password"] = password
		params["username"] = "mfa"
		status, out := doJSON(t, "POST", ts.URL+"/api/auth/"+path, token, params)
		if status != want {
			t.Fatalf("%s: got %d want %d, error %v", path, status, want, out["error"])
		}
		return out
	}
	token := post("register", "", map[string]string{"setup_token": testSetupToken}, 200)["token"].(string)
	old := post("login", "", map[string]string{}, 200)["token"].(string)
	enrollment := post("totp", token, map[string]string{"action": "begin"}, 200)
	secret := enrollment["secret"].(string)
	code, err := totp.GenerateCode(secret, time.Now().Add(-30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	enable := map[string]string{"action": "enable", "code": code, "ticket": enrollment["ticket"].(string)}
	post("totp", old, enable, 400)
	codes := post("totp", token, enable, 200)["codes"].([]any)
	if len(codes) != 8 {
		t.Fatal("missing recovery codes")
	}
	post("totp", old, enable, 401)
	post("login", "", map[string]string{}, 403)
	post("login", "", map[string]string{"code": code}, 403)
	now, _ := totp.GenerateCode(secret, time.Now())
	post("login", "", map[string]string{"code": now}, 200)
	post("login", "", map[string]string{"code": now}, 403)
	recovery := map[string]string{"code": codes[0].(string)}
	post("login", "", recovery, 200)
	post("login", "", recovery, 403)
	post("totp", token, map[string]string{"action": "disable", "code": codes[1].(string)}, 200)
	post("login", "", map[string]string{}, 200)
}
