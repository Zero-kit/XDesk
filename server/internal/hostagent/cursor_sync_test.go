package hostagent

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	hostinput "xdesk/server/internal/hostagent/input"
)

func TestCursorQueueAndThrottleKeepCacheAligned(t *testing.T) {
	var sync cursorSync
	ctx := context.Background()
	ps := &peerSession{relayCtrlCh: make(chan []byte, 1)}
	at := time.Unix(100, 0)
	sample := hostinput.Observation{Shape: "default", Image: hostinput.CursorImage{Hash: "first", PNG: "png", W: 16, H: 16}}
	sync.send(ctx, ps, sample, at)
	if len(ps.relayCtrlCh) != 1 || !bytes.Contains(<-ps.relayCtrlCh, []byte("cursor.shape")) || len(sync.order) != 0 || sync.hash != "" {
		t.Fatal("image treated as delivered despite full queue")
	}
	next := func(want string) {
		t.Helper()
		at = at.Add(60 * time.Millisecond)
		sync.send(ctx, ps, sample, at)
		if len(ps.relayCtrlCh) != 1 || !bytes.Contains(<-ps.relayCtrlCh, []byte(want)) {
			t.Fatalf("expected %s for %s", want, sample.Image.Hash)
		}
	}
	next(`"png":"png"`)
	for i := 1; i < maxHostCursorCache; i++ {
		sample.Image.Hash = fmt.Sprint(i)
		next(`"png":"png"`)
	}
	sample.Image.Hash = "throttled"
	sync.send(ctx, ps, sample, at.Add(time.Millisecond))
	if len(ps.relayCtrlCh) != 0 || len(sync.order) != maxHostCursorCache || sync.order[0] != "first" {
		t.Fatal("throttled image evicted live entry")
	}
	sample.Image.Hash = "first"
	next(`"cached":true`)
	if sync.order[0] != "1" || sync.order[len(sync.order)-1] != "first" {
		t.Fatal("cache hit did not refresh LRU")
	}
}

func BenchmarkCursorIdle(b *testing.B) {
	s := cursorSync{shape: "default", hash: "first"}
	sample := hostinput.Observation{Shape: s.shape, Image: hostinput.CursorImage{Hash: s.hash}}
	at := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		s.send(context.Background(), nil, sample, at)
	}
}
