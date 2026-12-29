package portforward

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestControllerPipeRemainsResponsiveDuringEnable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first := listenTestTCP(t)
	second := listenTestTCP(t)
	firstPort := uint16(first.Addr().(*net.TCPAddr).Port)
	secondPort := uint16(second.Addr().(*net.TCPAddr).Port)
	_ = first.Close()
	_ = second.Close()
	steady := Rule{Protocol: ProtocolTCP, ID: "steady", Device: "device", LocalPort: firstPort, TargetHost: "127.0.0.1", TargetPort: 80}
	slow := Rule{Protocol: ProtocolTCP, ID: "slow", Device: "device", LocalPort: secondPort, TargetHost: "127.0.0.1", TargetPort: 80}
	wire := &controllerTestTransport{done: make(chan struct{})}
	started := make(chan struct{})
	controller := NewController([]Rule{steady, slow}, func(ctx context.Context, rule Rule) (Transport, error) {
		if rule.ID == steady.ID {
			return wire, nil
		}
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}, func([]Rule) error { return nil })
	if err := controller.Enable(ctx, steady.ID); err != nil {
		t.Fatal(err)
	}
	readCommands, writeCommands := io.Pipe()
	readReplies, writeReplies := io.Pipe()
	defer readReplies.Close()
	defer writeCommands.Close()
	go func() {
		err := serveController(ctx, controller, nil, readCommands, writeReplies)
		_ = writeReplies.CloseWithError(err)
	}()
	replies := make(chan response)
	go func() {
		defer close(replies)
		decoder := json.NewDecoder(readReplies)
		for {
			var reply response
			if decoder.Decode(&reply) != nil {
				return
			}
			select {
			case replies <- reply:
			case <-ctx.Done():
				return
			}
		}
	}()
	encoder := json.NewEncoder(writeCommands)
	send := func(id uint64, action, rule string) {
		t.Helper()
		if err := encoder.Encode(command{RequestID: id, Action: action, ID: rule}); err != nil {
			t.Fatal(err)
		}
	}
	next := func() response {
		t.Helper()
		select {
		case reply, ok := <-replies:
			if !ok {
				t.Fatal("controller pipe closed")
			}
			return reply
		case <-ctx.Done():
			t.Fatal("a blocked enable prevented unrelated commands")
			return response{}
		}
	}
	send(1, "enable", slow.ID)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("enable didn't start")
	}
	send(2, "status", "")
	if reply := next(); reply.RequestID != 2 || reply.Error != "" {
		t.Fatalf("status response: %+v", reply)
	}
	send(3, "disable", steady.ID)
	if reply := next(); reply.RequestID != 3 || reply.Error != "" {
		t.Fatalf("disable response: %+v", reply)
	}
	select {
	case <-wire.done:
	default:
		t.Fatal("stop did not close the other rule")
	}
	send(4, "disable", slow.ID)
	received := map[uint64]bool{}
	for range 2 {
		reply := next()
		if reply.Error != "" {
			t.Fatalf("cancel response: %+v", reply)
		}
		received[reply.RequestID] = true
	}
	if !received[1] || !received[4] {
		t.Fatalf("unexpected response ids: %v", received)
	}
	send(5, "status", "")
	if reply := next(); reply.RequestID != 5 || reply.Error != "" {
		t.Fatalf("status after cancellation: %+v", reply)
	}
	for _, status := range controller.Status() {
		if status.Listening || status.Enabling {
			t.Fatalf("cancelled rule still active: %+v", status)
		}
	}
}

func TestForwardCannotConnectWithoutCurrentAccountApproval(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrSessionExpired},
		{http.StatusForbidden, ErrDisabled},
		{http.StatusServiceUnavailable, ErrOffline},
		{http.StatusUpgradeRequired, ErrProtocol},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/devices/pc/account-pairing" ||
				r.Header.Get("Authorization") != "Bearer fixture" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			w.WriteHeader(tc.status)
		}))
		_, err := NewDialer(srv.URL, "fixture")(context.Background(), Rule{Device: "pc"})
		srv.Close()
		if err != tc.want {
			t.Fatalf("HTTP %d: got %v, want %v", tc.status, err, tc.want)
		}
	}
}
