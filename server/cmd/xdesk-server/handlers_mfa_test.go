package main

import (
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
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
	// Both requests verify a password before validating the code. Starting
	// one step in the past made enrollment expire at the next clock tick.
	// Use two consecutive steps from one instant so crossing that boundary
	// keeps the enrollment valid and the login distinct.
	start := time.Now()
	codeAt := func(at time.Time) string {
		t.Helper()
		code, err := totp.GenerateCode(secret, at)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	code := codeAt(start)
	enable := map[string]string{"action": "enable", "code": code, "ticket": enrollment["ticket"].(string)}
	post("totp", old, enable, 400)
	codes := post("totp", token, enable, 200)["codes"].([]any)
	if len(codes) != 8 {
		t.Fatal("missing recovery codes")
	}
	post("totp", old, enable, 401)
	post("login", "", map[string]string{}, 403)
	post("login", "", map[string]string{"code": code}, 403)
	next := codeAt(start.Add(30 * time.Second))
	post("login", "", map[string]string{"code": next}, 200)
	post("login", "", map[string]string{"code": next}, 403)
	recovery := map[string]string{"code": codes[0].(string)}
	post("login", "", recovery, 200)
	post("login", "", recovery, 403)
	post("totp", token, map[string]string{"action": "disable", "code": codes[1].(string)}, 200)
	post("login", "", map[string]string{}, 200)
}
