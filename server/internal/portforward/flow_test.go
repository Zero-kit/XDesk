package portforward

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
)

func TestSmallCreditReturnsAndPartialReads(t *testing.T) {
	wire := &testMuxWire{}
	m := newMux(wire, nil)
	defer m.Close()
	s := m.add(1, false)
	var b [1]byte
	const batch = creditBatch / minimumCredit
	for i := 0; i < batch; i++ {
		if !s.receive(muxData, []byte("ab")) {
			t.Fatal("unexpected receive failure")
		}
		for _, want := range []byte("ab") {
			if len(wire.sent) != 0 {
				t.Fatal("credit returned before consuming complete batch")
			}
			if n, err := s.Read(b[:]); err != nil || n != 1 || b[0] != want {
				t.Fatalf("read %d/%q: %v", n, b[0], err)
			}
		}
	}
	if len(wire.sent) != 1 || wire.sent[0][0] != muxCredit ||
		binary.BigEndian.Uint32(wire.sent[0][5:]) != creditBatch || s.recvCredit != creditWindow {
		t.Fatalf("unexpected credit return: %v, window=%d", wire.sent, s.recvCredit)
	}
	if !s.receive(muxData, []byte("x")) {
		t.Fatal("unexpected receive failure")
	}
	if _, err := s.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	s.remove()
	fresh := m.add(2, false)
	if fresh.pendingCredit != 0 || fresh.sentCredit != creditWindow || fresh.recvCredit != creditWindow {
		t.Fatal("fresh stream inherited a partial window")
	}
}

// Both directions pass frames directly through the peer's normal receive path.
// One substream writes tiny packets while the other writes bulk traffic.
type loopMuxWire struct {
	peer *Mux
}

func (w loopMuxWire) Close() error             { return nil }
func (w loopMuxWire) Receive() ([]byte, error) { return nil, io.EOF }
func (w loopMuxWire) Send(frame []byte) error {
	s := w.peer.streams[binary.BigEndian.Uint32(frame[1:5])]
	if !s.receive(frame[0], frame[5:]) {
		return ErrProtocol
	}
	return nil
}

func TestConcurrentCreditWindowsMakeProgressBothWays(t *testing.T) {
	a, b := newMux(nil, nil), newMux(nil, nil)
	a.wire, b.wire = loopMuxWire{b}, loopMuxWire{a}
	defer a.Close()
	defer b.Close()
	for _, m := range []*Mux{a, b} {
		m.add(1, false)
		m.add(2, false)
	}
	done := make(chan error, 8)
	for _, m := range []*Mux{a, b} {
		for id, sub := range m.streams {
			chunk, count := 1, 3*creditWindow/minimumCredit+1
			if id == 2 {
				chunk, count = framePayload-17, 24
			}
			go func() {
				payload := make([]byte, chunk)
				for range count {
					if n, err := sub.Write(payload); err != nil || n != chunk {
						if err == nil {
							err = io.ErrShortWrite
						}
						done <- err
						return
					}
				}
				done <- sub.CloseWrite()
			}()
			go func() {
				n, err := io.Copy(io.Discard, sub)
				if err == nil && n != int64(count*chunk) {
					err = io.ErrUnexpectedEOF
				}
				done <- err
			}()
		}
	}
	deadline := time.After(3 * time.Second)
	for range cap(done) {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-deadline:
			t.Fatal("credit window stalled a concurrent bridge")
		}
	}
}

func TestRelayWritesPrefixAndFullFrameAsOneMessage(t *testing.T) {
	key := endpointkey.Generate()
	payload := bytes.Repeat([]byte{0x37}, framePayload+5)
	done := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrader websocket.Upgrader
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			done <- err
			return
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		secure, err := relaywire.Connect(r.Context(), ws, "forward/hl_pf_flow", true, key)
		if err != nil {
			done <- err
			return
		}
		kind, data, err := secure.ReadMessage()
		if err == nil && (kind != websocket.BinaryMessage || len(data) != 1+len(payload) ||
			data[0] != 3 || !bytes.Equal(data[1:], payload)) {
			err = ErrProtocol
		}
		done <- err
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	secure, err := relaywire.Connect(t.Context(), ws, "forward/hl_pf_flow", false, key)
	if err != nil {
		t.Fatal(err)
	}
	relay := &relayChannel{conn: secure}
	defer relay.Close()
	if err := relay.Send(payload); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
