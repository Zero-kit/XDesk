package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestWakeRequiresMatchingBroadcast(t *testing.T) {
	for _, test := range []struct {
		name string
		want error
	}{
		{"success after one failure", nil},
		{"all rejected", ErrWakeFailed},
		{"cancelled", context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := NewHub(nil, nil)
			host := func() *peer { return &peer{sendCh: make(chan []byte, 1)} }
			first, second, phone, target := host(), host(), host(), host()
			phone.mobileHost = true
			h.rooms["owner"] = &userRoom{hosts: map[string]*peer{
				"first": first, "second": second, "target": target, "mobile": phone,
			}}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				count, err := h.SendWakeToOnlineHosts(ctx, "owner", "target", "00:01:02:03:04:05")
				if count != 2 {
					t.Errorf("queued on %d peers", count)
				}
				done <- err
			}()
			var msg Message
			select {
			case raw := <-first.sendCh:
				if err := json.Unmarshal(raw, &msg); err != nil || msg.Type != "device.wake" || msg.DeviceID != "target" || msg.SessionID == "" {
					t.Fatalf("bad request: %s", raw)
				}
			case <-ctx.Done():
				t.Fatal("missing request")
			}
			h.completeWake(target, msg)
			h.completeWake(second, Message{DeviceID: "other", SessionID: msg.SessionID})
			h.completeWake(second, Message{DeviceID: msg.DeviceID, SessionID: "wrong"})
			h.completeWake(first, Message{DeviceID: msg.DeviceID, SessionID: msg.SessionID, Error: "rejected"})
			h.completeWake(first, msg)
			if test.want == context.Canceled {
				cancel()
			} else {
				if test.want != nil {
					msg.Error = "rejected"
				}
				h.completeWake(second, msg)
			}
			if got := <-done; !errors.Is(got, test.want) || len(h.wake) != 0 || len(target.sendCh)+len(phone.sendCh) != 0 {
				t.Fatalf("result %v, remaining requests %d", got, len(h.wake))
			}
		})
	}
}

func TestWakeBackpressureIsNotSuccess(t *testing.T) {
	h := NewHub(nil, nil)
	h.rooms["owner"] = &userRoom{hosts: map[string]*peer{"busy": {sendCh: make(chan []byte)}}}
	if n, err := h.SendWakeToOnlineHosts(context.Background(), "owner", "target", "00:01:02:03:04:05"); n != 0 || !errors.Is(err, ErrWakeOffline) {
		t.Fatalf("full queue: %d, %v", n, err)
	}
}
