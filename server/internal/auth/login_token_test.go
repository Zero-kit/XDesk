package auth

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"xdesk/server/internal/store"
)

func TestLegacyLoginTokenSurvivesJWTMigration(t *testing.T) {
	// Emitted by the previous signer with a test-only key and a fixed expiry.
	const legacyToken = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJmaXh0dXJlLXVzZXIiLCJzaWQiOiJmaXh0dXJlLWxlZ2FjeS1zZXNzaW9uIiwidXNlcm5hbWUiOiJsZWdhY3ktZml4dHVyZSIsImFkbSI6dHJ1ZSwiZXhwIjo0MTAyNDQ0ODAwfQ.GzgVf_cVL_KRglWEGx_Zt7jGdzWfAi0qj5PVQKnaHZU"
	st, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	want := Claims{UserID: "fixture-user", SessionID: "fixture-legacy-session", Username: "legacy-fixture", IsAdmin: true, ExpiresAt: 4102444800}
	if err := st.CreateUser(store.User{ID: want.UserID, Username: want.Username}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(store.Session{ID: want.SessionID, UserID: want.UserID, TokenHash: HashToken(legacyToken)}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager("xdesk-legacy-test-fixture", st)
	if got, err := manager.VerifyToken(legacyToken); err != nil || got != want {
		t.Fatalf("verify legacy login: %+v, %v", got, err)
	}
	updated := want
	updated.Username = "different-claims"
	token, err := manager.SignToken(updated)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.VerifyToken(token); err == nil {
		t.Fatal("accepted a new token whose hash is not bound to the legacy session")
	}
	if err := st.DeleteSession(want.UserID, want.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.VerifyToken(legacyToken); err == nil {
		t.Fatal("accepted the revoked legacy session")
	}
	if err := st.CreateSession(store.Session{ID: updated.SessionID, UserID: updated.UserID, TokenHash: HashToken(token)}); err != nil {
		t.Fatal(err)
	}
	if got, err := manager.VerifyToken(token); err != nil || got != updated {
		t.Fatalf("verify new login: %+v, %v", got, err)
	}
}

func TestLoginTokenRequiresAnUnexpiredExpiration(t *testing.T) {
	manager := NewManager("test-only-key", nil)
	token, err := manager.SignToken(Claims{ExpiresAt: time.Now().Add(-time.Second).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.VerifyToken(token); !errors.Is(err, jwt.ErrTokenExpired) {
		t.Fatalf("expected an expired token error, got %v", err)
	}
	withoutExpiration, err := jwt.NewWithClaims(jwt.SigningMethodHS256, loginClaims{}).SignedString(manager.secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.VerifyToken(withoutExpiration); !errors.Is(err, jwt.ErrTokenRequiredClaimMissing) {
		t.Fatalf("expected a missing expiration error, got %v", err)
	}
}
