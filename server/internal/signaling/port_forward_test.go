package signaling

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/portforward"
)

func TestForwardRejectionReleasesRelayRoute(t *testing.T) {
	h := NewHub(nil, nil)
	controller := &peer{id: "controller", userID: "owner", sessionID: "controller-auth",
		sendCh: make(chan []byte, 1), done: make(chan struct{})}
	host := &peer{id: "host", userID: "owner", sessionID: "host-auth"}
	id := "hl_pf_" + strings.Repeat("a", 64)
	key := forwardKey{controller.userID, id}
	timer := time.NewTimer(time.Minute)
	t.Cleanup(func() { timer.Stop() })
	h.forward[key] = &forwardRoute{controller: controller, host: host, offer: "relay.request", timer: timer}
	if !h.ValidateForwardRelay("owner", controller.sessionID, id, "controller") ||
		h.ValidateForwardRelay("different-owner", controller.sessionID, id, "controller") {
		t.Fatal("relay authorization did not match the original route")
	}

	reply := forwardMessage("port_forward.error", id)
	reply.To, reply.Error = controller.id, portforward.ErrLimit.Error()
	h.relayForward(host, reply)
	if h.forward[key] != nil || h.ValidateForwardRelay("owner", controller.sessionID, id, "controller") {
		t.Fatal("rejected route still permits relay")
	}
	if timer.Stop() {
		t.Fatal("rejected route left its expiry timer running")
	}
	select {
	case raw := <-controller.sendCh:
		var received Message
		if err := json.Unmarshal(raw, &received); err != nil || received.Error != reply.Error {
			t.Fatalf("wrong rejection response: %q", raw)
		}
	default:
		t.Fatal("controller did not receive the rejection")
	}
}
