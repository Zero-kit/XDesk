package auth

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// Long-lived credentials are MACed in a distinct domain from login JWTs.
// Neither a host credential nor its grant ID can be used as a login session.
// Keep sub in the middle component for the Windows service identity selector.
const HostGrantPrefix = "hostgrant_"
const hostPrefix = "xdh1."

type hostGrant struct {
	UserID   string `json:"sub"`
	DeviceID string `json:"device"`
	ID       string `json:"grant"`
}

func IsHostCredential(token string) bool { return strings.HasPrefix(token, hostPrefix) }

func (m *Manager) HostCredential(user, device string) (string, error) {
	id, err := m.store.EnsureHostGrant(user, device, RandomID("hostgrant"))
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(hostGrant{user, device, id})
	if err != nil {
		return "", err
	}
	p := hostPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return p + "." + m.signMAC("xdesk/host/v1:"+p), nil
}

func (m *Manager) VerifyHostCredential(token string) (Claims, error) {
	invalid := errors.New("invalid host credential")
	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 || !IsHostCredential(token) || !hmac.Equal([]byte(parts[2]), []byte(m.signMAC("xdesk/host/v1:"+hostPrefix+parts[1]))) {
		return Claims{}, invalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var g hostGrant
	if err != nil || json.Unmarshal(raw, &g) != nil || g.UserID == "" || g.DeviceID == "" ||
		!strings.HasPrefix(g.ID, HostGrantPrefix) || !m.store.HostGrantActive(g.UserID, g.DeviceID, g.ID) {
		return Claims{}, invalid
	}
	// Socket timers require an absolute deadline. Validity is instead bound
	// to the grant in SQLite and immediate disconnection on revocation.
	return Claims{UserID: g.UserID, SessionID: g.ID, HostDeviceID: g.DeviceID, ExpiresAt: 253402300799}, nil
}

// HostGateway dispatches into a separate, minimal mux. New account endpoints
// are inaccessible to device credentials unless explicitly opted in here.
func (m *Manager) HostGateway(host, account http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ExtractBearer(r)
		if !IsHostCredential(token) {
			account.ServeHTTP(w, r)
			return
		}
		claims, err := m.VerifyHostCredential(token)
		if err != nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		host.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), claimsCtxKey, claims)))
	})
}
