package portforward

import (
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

type testMuxWire struct {
	incoming [][]byte
	sent     [][]byte
}

func (w *testMuxWire) Receive() ([]byte, error) {
	if len(w.incoming) == 0 {
		return nil, io.EOF
	}
	frame := w.incoming[0]
	w.incoming = w.incoming[1:]
	return frame, nil
}
func (w *testMuxWire) Send(frame []byte) error {
	w.sent = append(w.sent, frame)
	return nil
}
func (*testMuxWire) Close() error { return nil }

func TestMuxAtCapacityKeepsExistingStreams(t *testing.T) {
	frame := func(kind byte, id uint32, payload []byte) []byte {
		result := []byte{kind, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(result[1:], id)
		return append(result, payload...)
	}
	excess := uint32(maxDeviceConnections + 1)
	wire := &testMuxWire{incoming: [][]byte{
		frame(muxOpen, excess, nil),
		frame(muxData, 1, []byte("existing stream")),
		frame(muxFIN, 1, nil),
	}}
	mux := newMux(wire, &Session{})
	for id := uint32(1); id < excess; id++ {
		mux.add(id, false)
	}
	mux.next = excess - 1
	if err := mux.read(); !errors.Is(err, io.EOF) {
		t.Fatalf("multiplexer closed before reading all frames: %v", err)
	}
	if len(wire.sent) != 1 {
		t.Fatalf("sent %d responses, want one", len(wire.sent))
	}
	response := wire.sent[0]
	if response[0] != muxResult || binary.BigEndian.Uint32(response[1:5]) != excess ||
		!errors.Is(decodeResult(response[5:]), ErrLimit) {
		t.Fatalf("excess stream response = %q", response)
	}
	stream := mux.streams[1]
	select {
	case packet := <-stream.packets:
		if string(packet) != "existing stream" {
			t.Fatalf("unexpected packet: %q", packet)
		}
	default:
		t.Fatal("existing stream did not receive its packet")
	}
	select {
	case <-stream.fin:
	default:
		t.Fatal("existing stream did not receive its half-close")
	}
}

func TestForwardResultRequiresExplicitOutcome(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"ok":false}`, `{"ok":true,"error":"timeout"}`, `{"error":"unknown"}`} {
		if err := decodeResult([]byte(raw)); !errors.Is(err, ErrProtocol) {
			t.Fatalf("accepted invalid protocol response %s: %v", raw, err)
		}
	}
	if err := decodeResult(encodeResult(nil)); err != nil {
		t.Fatal(err)
	}
}
