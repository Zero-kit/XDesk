package hostcredential

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExchangePinsCredentialToDevice(t *testing.T) {
	fixture := func(id string) string {
		raw, _ := json.Marshal(map[string]string{"sub": "user", "device": id, "grant": "hostgrant_fixture"})
		return "xdh1." + base64.RawURLEncoding.EncodeToString(raw) + ".signature"
	}
	for _, tc := range []struct {
		name, token string
		status      int
		accepted    bool
	}{
		{"same device", fixture("alpha"), 200, true},
		{"wrong device", fixture("beta"), 200, false},
		{"account", "header.payload.signature", 200, false},
		{"empty", "", 200, false},
		{"forbidden", "", 403, false},
		{"expired login", "", 401, false},
		{"network retry", "", 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/path/api/devices/alpha/host-credential" || r.Header.Get("Authorization") != "Bearer login" {
					t.Error("unexpected enrollment request")
				}
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"token": tc.token})
			}))
			defer s.Close()
			token, err := Exchange(context.Background(), s.URL+"/path/", "alpha", "login")
			if tc.accepted != (err == nil) || tc.accepted && token != tc.token || !tc.accepted && token != "" {
				t.Fatalf("accepted=%v error=%v", tc.accepted, err)
			}
			var httpErr *HTTPError
			if tc.status != 200 && (!errors.As(err, &httpErr) || httpErr.Status != tc.status) {
				t.Error("HTTP status lost")
			}
		})
	}
}

func TestExchangeDoesNotFollowRedirect(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			t.Error("credential sent to redirect destination")
		}
		http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	if _, err := Exchange(context.Background(), s.URL, "alpha", "login"); err == nil {
		t.Fatal("enrollment followed redirect")
	}
}
