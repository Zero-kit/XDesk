package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"xdesk/server/internal/store"
)

type ctxKey string

const claimsCtxKey ctxKey = "xdesk_claims"

type Claims struct {
	UserID    string `json:"sub"`
	SessionID string `json:"sid"`
	Username  string `json:"username"`
	IsAdmin   bool   `json:"adm"`
	ExpiresAt int64  `json:"exp"`
}

type Manager struct {
	secret []byte
	store  *store.Store
}

func NewManager(secret string, st *store.Store) *Manager {
	if strings.TrimSpace(secret) == "" {
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		secret = hex.EncodeToString(buf)
	}
	return &Manager{
		secret: []byte(secret),
		store:  st,
	}
}

func RandomID(prefix string) string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	if prefix == "" {
		return hex.EncodeToString(buf)
	}
	return prefix + "_" + hex.EncodeToString(buf)
}

func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

func VerifyPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (m *Manager) SignToken(c Claims) (string, error) {
	if c.ExpiresAt == 0 {
		c.ExpiresAt = time.Now().Add(30 * 24 * time.Hour).Unix()
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadBytes, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := header + "." + payload
	sig := m.signMAC(signingInput)
	return signingInput + "." + sig, nil
}

func (m *Manager) VerifyToken(token string) (Claims, error) {
	c, _, err := m.verifyTokenWithSession(token)
	return c, err
}

func (m *Manager) verifyTokenWithSession(token string) (Claims, store.Session, error) {
	var c Claims
	var sess store.Session
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return c, sess, errors.New("malformed token")
	}
	signingInput := parts[0] + "." + parts[1]
	expected := m.signMAC(signingInput)
	if !hmac.Equal([]byte(parts[2]), []byte(expected)) {
		return c, sess, errors.New("invalid signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return c, sess, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, sess, err
	}
	if time.Now().Unix() > c.ExpiresAt {
		return c, sess, errors.New("token expired")
	}
	sess, err = m.store.GetSession(c.SessionID)
	if err != nil {
		return c, sess, errors.New("session revoked")
	}
	if sess.UserID != c.UserID {
		return c, sess, errors.New("session user mismatch")
	}
	if sess.TokenHash != "" && !hmac.Equal([]byte(sess.TokenHash), []byte(HashToken(token))) {
		return c, sess, errors.New("token hash mismatch")
	}
	return c, sess, nil
}

func (m *Manager) signMAC(input string) string {
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(input))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

const sessionTouchIntervalSec int64 = 60

func (m *Manager) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ExtractBearer(r)
		if token == "" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		claims, sess, err := m.verifyTokenWithSession(token)
		if err != nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		// Throttle last_seen_at writes to avoid serializing all requests on SQLite's single connection.
		if time.Now().Unix()-sess.LastSeenAt >= sessionTouchIntervalSec {
			_ = m.store.TouchSession(claims.SessionID)
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func FromContext(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(claimsCtxKey).(Claims)
	return c, ok
}

func ExtractBearer(r *http.Request) string {
	authz := r.Header.Get("Authorization")
	if strings.HasPrefix(authz, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	}
	if q := r.URL.Query().Get("token"); q != "" {
		return q
	}
	return ""
}
