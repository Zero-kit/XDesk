package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"xdesk/server/internal/store"
)

const testSetupToken = "test-only-private-initialization-token"

func testSetupDigest() *[32]byte {
	sum := sha256.Sum256([]byte(testSetupToken))
	return &sum
}

func TestFirstAdminInitialization(t *testing.T) {
	s, ts := setupTestServer(t)
	checkHealth := func() {
		code, res := doJSON(t, "GET", ts.URL+"/api/health", "", nil)
		if _, ok := res["initialized"]; ok || code != 200 || res["registration_open"] != false || strings.Contains(fmt.Sprint(res), testSetupToken) {
			t.Fatalf("public health: %v", res)
		}
	}
	checkHealth()
	register := func(username, token string) (int, map[string]any) {
		payload := map[string]string{"username": username, "password": "fixture-password-long"}
		if token != "" {
			payload["setup_token"] = token
		}
		return doJSON(t, "POST", ts.URL+"/api/auth/register", "", payload)
	}
	for _, token := range []string{"", "incorrect"} {
		if code, res := register("owner", token); code != 403 || res["error"] != "registration_closed" {
			t.Fatalf("unapproved: %d", code)
		}
	}
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, name := range []string{"alice", "bob"} {
		wg.Add(1)
		go func() { defer wg.Done(); code, _ := register(name, testSetupToken); results <- code }()
	}
	wg.Wait()
	a, b := <-results, <-results
	if (a != 200 || b != 403) && (a != 403 || b != 200) {
		t.Fatalf("concurrent setup %d %d", a, b)
	}
	if n, err := s.store.CountUsers(); err != nil || n != 1 || s.setupDigest.Load() != nil {
		t.Fatal("setup not consumed")
	}
	checkHealth()
	if code, _ := register("another", ""); code != 403 {
		t.Fatalf("default signup open: %d", code)
	}
	if err := s.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	if code, _ := register("replay", testSetupToken); code != 403 {
		t.Fatalf("setup replay: %d", code)
	}
	code, res := register("member", "")
	if code != 200 || res["user"].(map[string]any)["is_admin"] != false {
		t.Fatal("ordinary signup")
	}
	if key, err := prepareSetupToken(s.store, "weak", func(string, ...any) { t.Fatal("populated database logged setup") }); key != nil || err != nil {
		t.Fatal("existing deployment reinitialized")
	}
	if open, _ := s.store.GetSetting("registration_open", ""); open != "true" {
		t.Fatal("existing policy changed")
	}
}

func TestSetupTokenStartup(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var lines []string
	write := func(f string, args ...any) { lines = append(lines, fmt.Sprintf(f, args...)) }
	if _, err := prepareSetupToken(st, "short", write); err == nil {
		t.Fatal("weak configured token accepted")
	}
	key, err := prepareSetupToken(st, testSetupToken, write)
	if err != nil || len(lines) != 0 || *key != *testSetupDigest() {
		t.Fatal("configured setup token failed or was logged")
	}
	first, err := prepareSetupToken(st, "", write)
	if err != nil || len(lines) != 1 {
		t.Fatal("missing setup output")
	}
	parts := strings.Fields(lines[0])
	raw := parts[len(parts)-1]
	if len(raw) < 24 || sha256.Sum256([]byte(raw)) != *first {
		t.Fatal("generated token unavailable")
	}
	second, err := prepareSetupToken(st, "", write)
	if err != nil || *first == *second {
		t.Fatal("generated setup token reused on empty-database restart")
	}
}

func TestLoginRateLimitNormalizedAcrossIPs(t *testing.T) {
	s := newTestServer(t)
	login := func(index int, username string) int {
		body := fmt.Sprintf(`{"username":%q,"password":"%s"}`, username, strings.Repeat("a", 73))
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:8080", index+1)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < accountLoginLimit; i++ {
		if login(i, " Alice ") != 401 {
			t.Fatalf("early rejection at %d", i)
		}
	}
	if login(30, "aLiCe") != 429 || login(30, "other") != 401 {
		t.Fatal("account limit failed or leaked to another account")
	}
}
