package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestDevicePowerAcknowledgmentsBelongToTargetHost(t *testing.T) {
	h := NewHub(nil, nil)
	target := &peer{sendCh: make(chan []byte, 1), done: make(chan struct{})}
	h.rooms["owner"] = &userRoom{hosts: map[string]*peer{"host": target}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- h.SendDevicePower(ctx, "owner", "host", "restart") }()
	var msg Message
	select {
	case raw := <-target.sendCh:
		if err := json.Unmarshal(raw, &msg); err != nil || msg.Type != "device.command" || msg.SessionID == "" {
			t.Fatalf("bad command: %s %v", raw, err)
		}
	case <-ctx.Done():
		t.Fatal("host did not receive the command")
	}
	h.completeDevicePower(&peer{}, Message{SessionID: msg.SessionID})
	h.completeDevicePower(target, Message{SessionID: msg.SessionID, Error: "OS rejected operation"})
	if err := <-result; !errors.Is(err, ErrPowerFailed) {
		t.Fatalf("wrong command result: %v", err)
	}
}
