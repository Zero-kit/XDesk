package portforward

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"xdesk/server/internal/qstream"
)

func listenTestTCP(t *testing.T) *net.TCPListener {
	t.Helper()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_ = listener.SetDeadline(time.Now().Add(8 * time.Second))
	return listener
}

func TestQUICForwardingAndHalfClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	policy, err := Compile(Settings{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(policy)
	cert, hash, err := qstream.GeneratePinnedCert()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", qstream.ServerTLSConfig(cert), hostQUICConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() { _ = ServeQUIC(ctx, ctx, listener, "test-session-token", host) }()
	client, err := ConnectQUIC(ctx, []string{listener.Addr().String()}, hash, "test-session-token")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	target := listenTestTCP(t)
	targetPort := uint16(target.Addr().(*net.TCPAddr).Port)
	targetDone := make(chan error, 1)
	go func() {
		conn, err := target.AcceptTCP()
		if err != nil {
			targetDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		request, err := io.ReadAll(conn)
		if err == nil {
			_, err = conn.Write(append([]byte("response: "), request...))
		}
		targetDone <- err
	}()

	local := listenTestTCP(t)
	serviceDone := make(chan error, 1)
	go func() {
		socket, err := local.AcceptTCP()
		if err == nil {
			defer socket.Close()
			err = client.Bridge(ctx, socket, "rule", "127.0.0.1", targetPort, func() {})
		}
		serviceDone <- err
	}()
	socket, err := net.DialTCP("tcp4", nil, local.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	_ = socket.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := socket.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	if err := socket.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(socket)
	if err != nil || string(response) != "response: request" {
		t.Fatalf("response=%q, err=%v", response, err)
	}
	if err := <-targetDone; err != nil {
		t.Fatal(err)
	}
	if err := <-serviceDone; err != nil {
		t.Fatal(err)
	}

	if err := client.Bridge(ctx, socket, "rule", "192.168.1.2", targetPort, func() {}); !errors.Is(err, ErrDenied) {
		t.Fatalf("denied connection: %v", err)
	}
	host.Apply(policy, false)
	select {
	case <-client.Done():
	case <-ctx.Done():
		t.Fatal("control connection survived permission revocation")
	}
}
