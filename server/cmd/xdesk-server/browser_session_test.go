package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"xdesk/server/internal/auth"
)

func TestHTTPSBrowserSession(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest("POST", "https://desk.example/api/auth/register", strings.NewReader(`{"setup_token":"`+testSetupToken+`","username":"webtest","password":"valid-long-password"}`))
	r.Header.Set(auth.BrowserHeader, "start")
	r.Header.Set("Origin", "https://desk.example")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var data struct {
		ID     string `json:"session_id"`
		Token  string
		Cookie bool
	}
	if json.Unmarshal(w.Body.Bytes(), &data) != nil || data.ID == "" || data.Token != "" || !data.Cookie {
		t.Fatal("invalid browser response", w.Code)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie attributes")
	}
	for _, tc := range []struct {
		marker, origin string
		status         int
	}{
		{data.ID, "https://desk.example", 200}, {"", "https://desk.example", 401}, {"other", "https://desk.example", 401}, {data.ID, "https://elsewhere.example", 401},
	} {
		r = httptest.NewRequest("POST", "https://desk.example/api/auth/ws-ticket", nil)
		r.AddCookie(cookies[0])
		r.Header.Set(auth.BrowserHeader, tc.marker)
		r.Header.Set("Origin", tc.origin)
		w = httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("origin %s: want %d got %d", tc.origin, tc.status, w.Code)
		}
	}
}

func TestBrowserStartRejectsMismatchedOrigin(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{"login", "register"} {
		r := httptest.NewRequest("POST", "https://desk.example/api/auth/"+path, strings.NewReader(`{"setup_token":"`+testSetupToken+`","username":"webtest","password":"valid-long-password"}`))
		r.Header.Set(auth.BrowserHeader, "start")
		r.Header.Set("Origin", "https://elsewhere.example")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 || strings.Contains(w.Body.String(), "\"token\"") {
			t.Errorf("%s: status %d", path, w.Code)
		}
	}
}
