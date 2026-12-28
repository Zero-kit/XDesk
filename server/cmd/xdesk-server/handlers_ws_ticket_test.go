package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func TestWSTicketReturnsSingleUseToken(t *testing.T) {
	server := newTestServer(t)
	now := time.Now().Unix()
	user := store.User{ID: "ticket-user", Username: "ticket-fixture", PasswordHash: "unused", CreatedAt: now}
	if err := server.store.CreateUser(user); err != nil {
		t.Fatal(err)
	}
	token, err := server.auth.SignToken(auth.Claims{UserID: user.ID, SessionID: "ticket-session"})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.store.CreateSession(store.Session{ID: "ticket-session", UserID: user.ID, TokenHash: auth.HashToken(token), CreatedAt: now, LastSeenAt: now}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/ws-ticket", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	var response struct {
		Ticket string `json:"ticket"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.Ticket == "" {
		t.Fatalf("unexpected ticket response: status=%d", rec.Code)
	}
	claims, err := server.auth.ConsumeWSTicket(response.Ticket)
	if err != nil || claims.UserID != user.ID {
		t.Fatalf("ticket failed verification: %v", err)
	}
}
