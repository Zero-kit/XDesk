package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebContentSecurityPolicy(t *testing.T) {
	h := Handler()
	for _, path := range []string{"/", "/devices/stream", "/theme-init.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		directives := strings.Split(w.Header().Get("Content-Security-Policy"), "; ")
		for _, want := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
			found := false
			for _, d := range directives {
				if d == want {
					found = true
				}
			}
			if !found {
				t.Errorf("%s missing %s", path, want)
			}
		}
	}
}
