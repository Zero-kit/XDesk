package auth

import (
	"net/http"
	"strings"
)

// The custom header is not allowed by our CORS policy. Require the expected
// session ID as well so a stale tab cannot silently switch to a different user.
const BrowserHeader = "X-XDesk-Session"
const browserCookie = "__Host-xdesk-session"

func sameSiteBrowser(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	return origin == "" || strings.EqualFold(origin, "https://"+r.Host)
}

// ValidSessionStart rejects invalid browser requests before creating an account
// or consuming a factor. Native bearer clients omit the header.
func ValidSessionStart(r *http.Request) bool {
	marker := r.Header.Get(BrowserHeader)
	return marker == "" || (marker == "start" && sameSiteBrowser(r))
}

func StartBrowserSession(w http.ResponseWriter, r *http.Request, token string) bool {
	if r.Header.Get(BrowserHeader) != "start" || !sameSiteBrowser(r) {
		return false
	}
	http.SetCookie(w, &http.Cookie{Name: browserCookie, Value: token, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600})
	return true
}

func browserCredential(r *http.Request) (string, string) {
	expected := r.Header.Get(BrowserHeader)
	if expected == "" || !sameSiteBrowser(r) {
		return "", ""
	}
	cookie, err := r.Cookie(browserCookie)
	if err != nil {
		return "", ""
	}
	return cookie.Value, expected
}
