package signaling

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"xdesk/server/internal/store"
)

func TestAccountPairingReplyBoundToOriginalLivePeer(t *testing.T) {
	h := NewHub(nil, nil)
	original := &peer{role: "host", userID: "owner", deviceID: "pc"}
	other := &peer{role: "host", userID: "owner", deviceID: "other"}
	replacement := &peer{role: "host", userID: "owner", deviceID: "pc"}
	reply := make(chan json.RawMessage, 1)
	room := &userRoom{
		hosts:    map[string]*peer{"pc": original, "other": other},
		pairings: map[string]pendingPairing{"req": {host: original, reply: reply}},
	}
	h.rooms["owner"] = room
	msg := Message{SessionID: "req", Payload: json.RawMessage(`{}`)}
	h.completeAccountPairing(other, msg)
	room.hosts["pc"] = replacement
	h.completeAccountPairing(original, msg)
	h.completeAccountPairing(replacement, msg)
	if len(reply) != 0 || len(room.pairings) != 1 {
		t.Fatal("accepted a response from another or superseded host")
	}
	room.hosts["pc"] = original
	h.completeAccountPairing(original, msg)
	h.completeAccountPairing(original, msg)
	if len(reply) != 1 || len(room.pairings) != 0 {
		t.Fatal("pairing did not complete exactly once")
	}
}

func TestAccountPairingPendingLimitAndRevocation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateUser(store.User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertDevice(store.Device{ID: "pc", UserID: "owner", AllowRemoteControl: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureHostGrant("owner", "pc", "grant"); err != nil {
		t.Fatal(err)
	}
	h := NewHub(db, nil)
	host := &peer{role: "host", userID: "owner", deviceID: "pc",
		sendCh: make(chan []byte, 1), done: make(chan struct{}), sessionID: "grant"}
	room := &userRoom{hosts: map[string]*peer{"pc": host}, pairings: make(map[string]pendingPairing)}
	h.rooms["owner"] = room
	for i := 0; i < maxAccountPairings; i++ {
		room.pairings[fmt.Sprint(i)] = pendingPairing{host: host}
	}
	request := func(ctx context.Context) error {
		_, err := h.RequestAccountPairing(ctx, "owner", "pc", "test")
		return err
	}
	if err := request(t.Context()); err != ErrPairingBusy || len(host.sendCh) != 0 {
		t.Fatal("pending pairing limit not enforced")
	}
	clear(room.pairings)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := request(ctx); err != context.Canceled || len(host.sendCh) != 0 {
		t.Fatal("queued a cancelled request")
	}
	ctx, cancel = context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- request(ctx) }()
	var m Message
	select {
	case data := <-host.sendCh:
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("no request received")
	}
	if err := db.RetireHostGrant("owner", "pc", "grant"); err != nil {
		t.Fatal(err)
	}
	m.Payload, _ = json.Marshal(map[string][]byte{"sealed": make([]byte, 256)})
	h.completeAccountPairing(host, m)
	if err := <-done; err != ErrPairingForbidden || len(room.pairings) != 0 {
		t.Fatal("in-flight pairing survived revocation")
	}
}
