package relay

import (
	"bytes"
	"testing"
	"time"
	"xdesk/server/internal/relaywire"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
)

// Classify test access units at the sender boundary.
func (p *relayPeer) enqueue(kind int, data []byte, sender *relayPeer) bool {
	lane, flags := relaywire.Class(data)
	return p.enqueueClass(kind, data, sender, lane, flags) == ""
}

func testVideoPeer() *relayPeer {
	return &relayPeer{
		hiCh:    make(chan relayMsg, 4),
		videoCh: make(chan relayMsg, wsRelayVideoQueueCap),
		doneCh:  make(chan struct{}),
	}
}

func TestRelayVideoQueueDiscardsOnlyUnconsumedMessages(t *testing.T) {
	p := testVideoPeer()
	var discarded []*bytes.Buffer
	p.video.OnDiscard = func(msg relayMsg) { discarded = append(discarded, msg.buffer) }
	first := bytes.NewBufferString("delta")
	second := bytes.NewBufferString("recovery")
	p.enqueueClassMessage(relayMsg{data: first.Bytes(), buffer: first}, nil, relaywire.Video, 0)
	p.enqueueClassMessage(relayMsg{data: second.Bytes(), buffer: second}, nil, relaywire.Video, relaywire.Key|relaywire.Independent)
	msg := <-p.videoCh
	if send, _ := p.video.Take(p.videoCh, &p.queued, msg, msg.at); !send || msg.buffer != second {
		t.Fatal("the consumer must own the replacement frame")
	}
	if len(discarded) != 1 || discarded[0] != first || p.queued.Load() != 0 {
		t.Fatalf("discard count=%d queued=%d", len(discarded), p.queued.Load())
	}
}

func TestRelayNewKeySupersedesFullQueue(t *testing.T) {
	p, sender := testVideoPeer(), testVideoPeer()
	if !p.enqueue(websocket.BinaryMessage, []byte{4, 1}, sender) {
		t.Fatal("control enqueue failed")
	}
	frame := []byte{1, 0, 0, 0, 0, 0, 0, 0, 1, 0x41, 0x80}
	for i := 0; i < cap(p.videoCh); i++ {
		if !p.enqueue(websocket.BinaryMessage, frame, sender) {
			t.Fatal("video disconnected")
		}
	}
	key := []byte{1, 1, 0, 0, 0, 1, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x80}
	p.enqueue(websocket.BinaryMessage, key, sender)
	p.enqueue(websocket.BinaryMessage, frame, sender)
	if len(p.videoCh) != 2 || len(sender.hiCh) != 0 {
		t.Fatalf("queued=%d requests=%d", len(p.videoCh), len(sender.hiCh))
	}
	for _, want := range [][]byte{key, frame} {
		msg := <-p.videoCh
		if !bytes.Equal(msg.data, want) {
			t.Fatal("stale frame ahead of recovery")
		}
		if send, req := p.video.Take(p.videoCh, &p.queued, msg, msg.at); !send || req != stream.RelayOK {
			t.Fatal("invalid recovery chain")
		}
	}
	if p.queued.Load() != 2 || len(p.hiCh) != 1 {
		t.Fatal("video eviction disturbed control or queue accounting")
	}
}

func TestRelayVideoBudgetRejectsBrokenChain(t *testing.T) {
	p, sender := testVideoPeer(), testVideoPeer()
	key := []byte{1, 1, 0, 0, 0, 1, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x80}
	p.queued.Store(wsRelayMaxQueued)
	if !p.enqueue(websocket.BinaryMessage, key, sender) || p.queued.Load() != wsRelayMaxQueued {
		t.Fatal("rejected IDR broke byte accounting")
	}
	p.queued.Store(0)
	// A standalone SPS cannot repair the reference chain.
	for _, pkt := range [][]byte{{1, 1, 0, 0, 0, 1, 0, 0, 1, 0x67, 0x80}, {1, 0, 0, 0, 0, 2, 0, 0, 1, 0x41, 0x80}} {
		p.enqueue(websocket.BinaryMessage, pkt, sender)
	}
	if len(p.videoCh) != 0 || p.queued.Load() != 0 || len(sender.hiCh) != 1 {
		t.Fatal("broken references forwarded or excessive key requests")
	}
	p.enqueue(websocket.BinaryMessage, key, sender)
	if len(p.videoCh) != 1 || p.queued.Load() != int64(len(key)) {
		t.Fatal("valid recovery frame suppressed")
	}
}

func TestRelayAV1NeedsRandomAccessAfterLoss(t *testing.T) {
	p, sender := testVideoPeer(), testVideoPeer()
	frame := []byte{1, 5, 0, 0, 0, 1, 10, 1, 0, 0x32, 1, 0x10}
	p.queued.Store(wsRelayMaxQueued)
	p.enqueue(websocket.BinaryMessage, frame, sender)
	p.queued.Store(0)
	p.enqueue(websocket.BinaryMessage, frame[:9], sender)
	p.enqueue(websocket.BinaryMessage, []byte{1, 5, 0, 0, 0, 2, 0x32, 1, 0x30}, sender)
	if len(p.videoCh) != 0 || p.queued.Load() != 0 || len(sender.hiCh) != 1 {
		t.Fatal("AV1 sequence header or delta considered a recovery frame")
	}
	p.enqueue(websocket.BinaryMessage, frame, sender)
	if len(p.videoCh) != 1 || p.queued.Load() != int64(len(frame)) {
		t.Fatal("AV1 key with sequence header did not restore the stream")
	}
}

func TestRelayVideoExpiryRequestsRecovery(t *testing.T) {
	p, sender := testVideoPeer(), testVideoPeer()
	frame := []byte{1, 0, 0, 0, 0, 0, 0, 0, 1, 0x41, 0x80}
	for i := 0; i < 2; i++ {
		p.enqueue(websocket.BinaryMessage, frame, sender)
	}
	expired := <-p.videoCh
	expired.at = expired.at.Add(-time.Second)
	if !p.writeMsg(expired) || len(p.videoCh) != 0 || p.queued.Load() != 0 || len(sender.hiCh) != 1 {
		t.Fatal("expired chain was not discarded and refreshed")
	}
	if msg := <-sender.hiCh; !bytes.Equal(msg.data, []byte{relaywire.Feedback, byte(stream.RelayCongested)}) {
		t.Fatal("missing downstream queue congestion feedback")
	}
}

func TestRelayKeepsParametersAheadOfBareIDR(t *testing.T) {
	p, sender := testVideoPeer(), testVideoPeer()
	headers := []byte{1, 1, 0, 0, 0, 0, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1}
	key := []byte{1, 1, 0, 0, 0, 1, 0, 0, 1, 0x65, 0x80}
	p.enqueue(websocket.BinaryMessage, headers, sender)
	p.enqueue(websocket.BinaryMessage, key, sender)
	if len(p.videoCh) != 2 {
		t.Fatal("missing decoder parameters")
	}
	for _, want := range [][]byte{headers, key} {
		msg := <-p.videoCh
		if send, request := p.video.Take(p.videoCh, &p.queued, msg, msg.at); !send || request != stream.RelayOK || !bytes.Equal(msg.data, want) {
			t.Fatal("parameter and IDR order lost")
		}
	}
}
