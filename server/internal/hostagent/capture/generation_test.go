package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/pion/webrtc/v4/pkg/media"
)

type queuedVideo struct{ latched *atomic.Bool }

func (*queuedVideo) WriteSample(media.Sample) error                      { panic("skipped first-frame tracking") }
func (q *queuedVideo) WriteTracked(_ media.Sample, b *atomic.Bool) error { q.latched = b; return nil }

func TestGenerationDoesNotPublishAfterCancellation(t *testing.T) {
	var first atomic.Bool
	var states []State
	target := &queuedVideo{}
	ctx, cancel := context.WithCancel(t.Context())
	ctx = WithFirstFrame(ctx, &first)
	ctx = WithOptions(ctx, Options{RemoteCursor: true})
	ctx = WithObserver(ctx, func(s State) { states = append(states, s) })
	sample := media.Sample{Data: []byte{1}}
	if err := Observe(ctx, target, "test", 60, 3000, 0, H264).WriteSample(sample); err != nil {
		t.Fatal(err)
	}
	if target.latched != &first || first.Load() || len(states) != 1 || !states[0].CursorIncluded || states[0].EncodedCodec != H264 {
		t.Fatal("generation lost metadata or confirmed a queued frame early")
	}
	raw, err := json.Marshal(states[0])
	if err != nil || bytes.Contains(raw, []byte("CursorIncluded")) || bytes.Contains(raw, []byte("EncodedCodec")) {
		t.Fatalf("internal metadata leaked to wire: %q %v", raw, err)
	}
	cancel()
	Notify(ctx, State{Pipeline: "expired"})
	if len(states) != 1 {
		t.Fatal("cancelled generation still published")
	}
}
