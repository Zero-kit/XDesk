package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"xdesk/server/internal/store"
)

type ctxKey string

const claimsCtxKey ctxKey = "xdesk_claims"

const (
	wsTicketTTL         = 30 * time.Second
	maxWSTickets        = 4096
	maxWSTicketsPerUser = 32
	MaxPasswordBytes    = 72
)

var ErrWSTicketLimit = errors.New("websocket ticket limit reached")

// Warm the dummy hash when the manager is created. A missing account still
// incurs the same default bcrypt cost as a failed password comparison.
var dummyPasswordHash = sync.OnceValue(func() string {
	hash, err := HashPassword("xdesk-dummy-login")
	if err != nil {
		panic(err)
	}
	return hash
})

type Claims struct {
	HostDeviceID string `json:"-"`
	UserID       string `json:"sub"`
	SessionID    string `json:"sid"`
	Username     string `json:"username"`
	IsAdmin      bool   `json:"adm"`
	ExpiresAt    int64  `json:"exp"`
}

type loginClaims struct {
	jwt.RegisteredClaims
	SessionID string `json:"sid"`
	Username  string `json:"username"`
	IsAdmin   bool   `json:"adm"`
}

type wsTicketEntry struct {
	claims    Claims
	expiresAt time.Time
}

type Manager struct {
	secret          []byte
	store           *store.Store
	ticketMu        sync.Mutex
	wsTickets       map[string]wsTicketEntry
	wsTicketCounts  map[string]int
	nextTicketSweep time.Time
}

func NewManager(secret string, st *store.Store) *Manager {
	dummyPasswordHash()
	if strings.TrimSpace(secret) == "" {
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		secret = hex.EncodeToString(buf)
	}
	return &Manager{
		secret:         []byte(secret),
		store:          st,
		wsTickets:      make(map[string]wsTicketEntry),
		wsTicketCounts: make(map[string]int),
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
	return len(pw) <= MaxPasswordBytes && bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func VerifyLoginPassword(hash, pw string) bool {
	if hash == "" {
		_ = VerifyPassword(dummyPasswordHash(), pw)
		return false
	}
	return VerifyPassword(hash, pw)
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IssueWSTicket generates a 30-second single-use ticket for WebSocket upgrades
// so long-lived JWTs do not need to appear in reverse-proxy URL query logs.
func (m *Manager) IssueWSTicket(c Claims) (string, error) {
	m.ticketMu.Lock()
	defer m.ticketMu.Unlock()
	now := time.Now()
	if !now.Before(m.nextTicketSweep) {
		for k, v := range m.wsTickets {
			if !now.Before(v.expiresAt) {
				m.removeTicket(k, v)
			}
		}
		m.nextTicketSweep = now.Add(time.Second)
	}
	if len(m.wsTickets) >= maxWSTickets || m.wsTicketCounts[c.UserID] >= maxWSTicketsPerUser {
		return "", ErrWSTicketLimit
	}
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(buf[:])
	m.wsTickets[ticket] = wsTicketEntry{
		claims:    c,
		expiresAt: now.Add(wsTicketTTL),
	}
	m.wsTicketCounts[c.UserID]++
	return ticket, nil
}

func (m *Manager) removeTicket(ticket string, entry wsTicketEntry) {
	delete(m.wsTickets, ticket)
	user := entry.claims.UserID
	if m.wsTicketCounts[user] <= 1 {
		delete(m.wsTicketCounts, user)
	} else {
		m.wsTicketCounts[user]--
	}
}

// ConsumeWSTicket validates and atomically consumes a single-use WebSocket ticket.
func (m *Manager) ConsumeWSTicket(ticket string) (Claims, error) {
	ticket = strings.TrimSpace(ticket)
	if ticket == "" {
		return Claims{}, errors.New("empty ticket")
	}
	m.ticketMu.Lock()
	entry, ok := m.wsTickets[ticket]
	if ok {
		m.removeTicket(ticket, entry)
	}
	m.ticketMu.Unlock()
	if !ok || !time.Now().Before(entry.expiresAt) {
		return Claims{}, errors.New("invalid or expired ticket")
	}
	if time.Now().Unix() >= entry.claims.ExpiresAt {
		return Claims{}, errors.New("token expired")
	}
	if _, err := m.store.GetSession(entry.claims.SessionID); err != nil {
		return Claims{}, errors.New("session revoked")
	}
	return entry.claims, nil
}

// VerifyRequestToken binds each WebSocket role to its own credential type.
// Only controllers can use a login JWT or a single-use browser ticket.
func (m *Manager) VerifyRequestToken(r *http.Request, role string) (Claims, error) {
	query := r.URL.Query()
	token := ExtractBearer(r)
	switch role {
	case "host":
		if query.Has("ticket") {
			return Claims{}, errors.New("host credential required")
		}
		return m.VerifyHostCredential(token)
	case "controller":
		if ticket := query.Get("ticket"); ticket != "" {
			return m.ConsumeWSTicket(ticket)
		}
		if token != "" && !IsHostCredential(token) {
			return m.VerifyToken(token)
		}
	}
	return Claims{}, errors.New("unauthorized")
}

func (m *Manager) SignToken(c Claims) (string, error) {
	if c.ExpiresAt == 0 {
		c.ExpiresAt = time.Now().Add(30 * 24 * time.Hour).Unix()
	}
	payload := loginClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   c.UserID,
			ExpiresAt: jwt.NewNumericDate(time.Unix(c.ExpiresAt, 0)),
		},
		SessionID: c.SessionID,
		Username:  c.Username,
		IsAdmin:   c.IsAdmin,
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, payload).SignedString(m.secret)
}

func (m *Manager) VerifyToken(token string) (Claims, error) {
	c, _, err := m.verifyTokenWithSession(token)
	return c, err
}

func (m *Manager) verifyTokenWithSession(token string) (Claims, store.Session, error) {
	var payload loginClaims
	_, err := jwt.ParseWithClaims(token, &payload, func(*jwt.Token) (any, error) {
		return m.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(), jwt.WithStrictDecoding())
	if err != nil {
		return Claims{}, store.Session{}, err
	}
	c := Claims{
		UserID:    payload.Subject,
		SessionID: payload.SessionID,
		Username:  payload.Username,
		IsAdmin:   payload.IsAdmin,
		ExpiresAt: payload.ExpiresAt.Unix(),
	}
	sess, err := m.store.GetSession(c.SessionID)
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
		var expected string
		if token == "" {
			token, expected = browserCredential(r)
		}
		if token == "" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		claims, sess, err := m.verifyTokenWithSession(token)
		if err != nil || (expected != "" && expected != claims.SessionID) {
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
	return ""
}
