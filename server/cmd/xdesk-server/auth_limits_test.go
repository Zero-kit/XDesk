package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func TestPasswordByteLimitAndNormalizedLogin(t *testing.T) {
	_, ts := setupTestServer(t)
	password := strings.Repeat("界", 24)
	tooLong := password + "a"
	expectTooLong := func(path, token string, body map[string]any) {
		t.Helper()
		code, out := doJSON(t, http.MethodPost, ts.URL+path, token, body)
		if code != http.StatusBadRequest || out["error"] != "password_max_72_bytes" {
			t.Fatalf("%s: got %d %v", path, code, out)
		}
	}
	expectTooLong("/api/auth/register", "", map[string]any{"setup_token": testSetupToken, "username": "admin", "password": tooLong})
	code, reg := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]any{"setup_token": testSetupToken, "username": "admin", "password": password})
	if code != http.StatusOK {
		t.Fatalf("72-byte password was rejected: %d %v", code, reg)
	}
	token := reg["token"].(string)
	code, out := doJSON(t, "POST", ts.URL+"/api/auth/login", "", map[string]any{"username": "  AdMiN\t", "password": password})
	if code != http.StatusOK {
		t.Fatalf("normalized login failed: %d %v", code, out)
	}
	expectTooLong("/api/auth/password", token, map[string]any{"current_password": password, "new_password": tooLong})
	expectTooLong("/api/admin/users", token, map[string]any{"username": "newuser", "password": tooLong})
	expectTooLong("/api/admin/users/"+reg["user"].(map[string]any)["id"].(string)+"/password", token, map[string]any{"new_password": tooLong})
}

func TestAuthLimiterCapacityAndExpiration(t *testing.T) {
	limiter := newAuthRateLimiter()
	now := time.Now()
	allow := func(key string) bool { return limiter.allowAt(key, 2, now) }
	if !allow("repeat") || !allow("repeat") || allow("repeat") {
		t.Fatal("window limit")
	}
	for i := 0; i < maxAuthWindows*2; i++ {
		if !allow(fmt.Sprint(i)) {
			t.Fatalf("unrelated key blocked at %d", i)
		}
	}
	if !allow("new") || allow("repeat") || len(limiter.windows) != maxAuthWindows || limiter.once.Len()+limiter.repeat.Len() != maxAuthWindows {
		t.Fatal("overflow broke capacity or cleared a repeated limit")
	}
	now = now.Add(authWindow)
	if !allow("repeat") || !allow("repeat") || allow("repeat") {
		t.Fatal("expired window was not renewed")
	}
}

func TestNewPasswordPolicy(t *testing.T) {
	for _, tc := range []struct{ pw, err string }{
		{"密码", "password_min_15"},
		{strings.Repeat("a", 14), "password_min_15"},
		{strings.Repeat("😀", 14), "password_min_15"},
		{strings.Repeat("a", 15), ""},
		{strings.Repeat("界", 15), ""},
		{strings.Repeat("😀", 15), ""},
		{strings.Repeat("界", 24), ""},
		{strings.Repeat("👨‍👩‍👧‍👦", 3), "password_max_72_bytes"},
	} {
		w := httptest.NewRecorder()
		if validNewPassword(w, tc.pw) != (tc.err == "") || !strings.Contains(w.Body.String(), tc.err) {
			t.Errorf("expected %q for %d bytes, got %s", tc.err, len(tc.pw), w.Body.String())
		}
	}
}

func TestNewPasswordEntryPointsAndLegacyLogin(t *testing.T) {
	srv, ts := setupTestServer(t)
	hash, err := auth.HashPassword("密码")
	if err != nil {
		t.Fatal(err)
	}
	_, err = srv.store.RegisterUser(store.User{ID: "legacy", Username: "legacy", PasswordHash: hash, CreatedAt: time.Now().Unix()}, true)
	if err != nil {
		t.Fatal(err)
	}
	code, out := doJSON(t, "POST", ts.URL+"/api/auth/login", "", map[string]string{"username": "legacy", "password": "密码"})
	if code != 200 {
		t.Fatalf("legacy login: %d", code)
	}
	for _, path := range []string{"/api/auth/register", "/api/auth/password", "/api/admin/users", "/api/admin/users/legacy/password"} {
		code, body := doJSON(t, "POST", ts.URL+path, out["token"].(string), map[string]string{"username": "another", "password": "密码", "new_password": "密码", "current_password": "密码"})
		if code != 400 || body["error"] != "password_min_15" {
			t.Errorf("%s: %d %v", path, code, body)
		}
	}
}
