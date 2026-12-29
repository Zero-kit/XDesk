package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/stream"
)

func TestManagedViewerUsesLauncherAuthorizationOnce(t *testing.T) {
	want := endpointkey.Generate()
	t.Setenv("XDESK_ENDPOINT_KEY", want)
	got, err := viewerAccessKey(t.Context(), "", "fixture", "target", true)
	if err != nil || got != want {
		t.Fatal("launcher authorization was not accepted")
	}
	if _, ok := os.LookupEnv("XDESK_ENDPOINT_KEY"); ok {
		t.Fatal("inherited authorization was not cleared")
	}
	if key, err := viewerAccessKey(t.Context(), "", "fixture", "target", true); err == nil || key != "" {
		t.Fatal("accepted missing launcher authorization")
	}
}

func TestStandaloneViewerRequestsFreshAccountAuthorization(t *testing.T) {
	hostKey := endpointkey.Generate()
	var requests sync.Map
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("invalid account request")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) > 1024 {
			t.Error("invalid request body")
			return
		}
		if _, used := requests.LoadOrStore(string(body), true); used {
			t.Error("repeated recipient key")
		}
		switch r.URL.EscapedPath() {
		case "/desk/api/devices/device%3Fname/account-pairing":
		case "/desk/api/devices/expired/account-pairing":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case "/desk/api/devices/denied/account-pairing":
			w.WriteHeader(http.StatusForbidden)
			return
		case "/desk/api/devices/offline/account-pairing":
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case "/desk/api/devices/legacy/account-pairing":
			w.WriteHeader(http.StatusConflict)
			return
		case "/desk/api/devices/redirect/account-pairing":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
			return
		case "/desk/api/devices/other/account-pairing":
			// The response is valid for a different device.
		case "/desk/api/devices/malformed/account-pairing":
			io.WriteString(w, `{"sealed":"bad"}`)
			return
		case "/desk/api/devices/oversized/account-pairing":
			// Send an otherwise valid response with excessive whitespace.
			io.WriteString(w, strings.Repeat(" ", 1024))
		default:
			t.Errorf("unexpected destination %q", r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		device := "device?name"
		if strings.Contains(r.URL.Path, "/oversized/") {
			device = "oversized"
		}
		response, err := endpointkey.SealAccountPairing(hostKey, device, body)
		if err != nil {
			t.Error(err)
			return
		}
		w.Write(response)
	}))
	defer srv.Close()
	if err := stream.SetPinnedServerTLS(srv.URL, fmt.Sprintf("%x", sha256.Sum256(srv.Certificate().Raw))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.SetPinnedServerTLS("", "") })
	wantErr := map[string]error{
		"expired": stream.ErrAccountSessionExpired,
		"denied":  stream.ErrAccountAccessDenied,
		"offline": stream.ErrAccountHostOffline,
	}
	for _, device := range []string{"device?name", "device?name", "expired", "denied", "offline", "legacy", "redirect", "other", "malformed", "oversized", ".", ".."} {
		t.Setenv("XDESK_ENDPOINT_KEY", endpointkey.Generate())
		got, err := viewerAccessKey(t.Context(), srv.URL+"/desk/", "fixture", device, false)
		if device == "device?name" {
			if err != nil || got != hostKey {
				t.Fatalf("host authorization failed: %v", err)
			}
		} else if err == nil || got != "" {
			t.Fatalf("%s: invalid response accepted or used inherited key", device)
		}
		if want := wantErr[device]; want != nil && err != want {
			t.Fatalf("%s: wrong account access error: %v", device, err)
		}
	}
}
