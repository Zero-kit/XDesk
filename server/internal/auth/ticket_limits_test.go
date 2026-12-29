package auth

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestTicketLimitsAndExpiry(t *testing.T) {
	manager := NewManager("fixture", nil)
	claims := Claims{UserID: "owner"}
	var first string
	for i := 0; i < maxWSTicketsPerUser; i++ {
		ticket, err := manager.IssueWSTicket(claims)
		if ticket == "" || err != nil {
			t.Fatalf("issue ticket %d: %q, %v", i, ticket, err)
		}
		if i == 0 {
			first = ticket
		}
	}
	if _, err := manager.IssueWSTicket(claims); !errors.Is(err, ErrWSTicketLimit) {
		t.Fatalf("per-user limit: %v", err)
	}
	expired := manager.wsTickets[first]
	expired.expiresAt = time.Now().Add(-time.Second)
	manager.wsTickets[first] = expired
	if _, err := manager.ConsumeWSTicket(first); err == nil {
		t.Fatal("consumed expired ticket")
	}
	if _, err := manager.IssueWSTicket(claims); err != nil {
		t.Fatalf("expired ticket did not free its slot: %v", err)
	}
	for i := len(manager.wsTickets); i < maxWSTickets; i++ {
		if _, err := manager.IssueWSTicket(Claims{UserID: fmt.Sprintf("user-%d", i)}); err != nil {
			t.Fatalf("fill global pool: %v", err)
		}
	}
	if _, err := manager.IssueWSTicket(Claims{UserID: "new"}); !errors.Is(err, ErrWSTicketLimit) {
		t.Fatalf("global limit: %v", err)
	}
	for key, entry := range manager.wsTickets {
		entry.expiresAt = time.Now().Add(-time.Second)
		manager.wsTickets[key] = entry
		break
	}
	manager.nextTicketSweep = time.Time{}
	if _, err := manager.IssueWSTicket(Claims{UserID: "new"}); err != nil {
		t.Fatalf("sweep did not reclaim global capacity: %v", err)
	}
}
