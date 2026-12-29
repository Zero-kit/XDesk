package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClipboardRequestTransfersActualContentsOnlyAfterPaste(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	empty := filepath.Join(dir, "empty.txt")
	want := bytes.Repeat([]byte("test payload"), FileChunkBytes)
	if err := os.WriteFile(file, want, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	packets := make(chan []byte, 128)
	events := make(chan ClipboardFileOffer, 1)
	a := NewClipboardLink(ctx, func(ctx context.Context, raw []byte) bool {
		select {
		case packets <- raw:
			return true
		case <-ctx.Done():
			return false
		}
	}, nil, nil)
	b := NewClipboardLink(ctx, func(_ context.Context, raw []byte) bool {
		var h struct{ Type string }
		_ = json.Unmarshal(raw, &h)
		return a.Handle(h.Type, raw)
	}, func(offer ClipboardFileOffer) { events <- offer }, nil)
	defer a.Close()
	defer b.Close()
	receive := func(raw []byte) {
		var h struct{ Type string }
		_ = json.Unmarshal(raw, &h)
		b.Handle(h.Type, raw)
	}
	if !a.Publish([]string{file, empty}) {
		t.Fatal("failed to publish")
	}
	raw := <-packets
	if bytes.Contains(raw, []byte(dir)) || bytes.Contains(raw, []byte("test payload")) {
		t.Fatal("offer exposed path or content")
	}
	receive(raw)
	offer := <-events
	select {
	case <-packets:
		t.Fatal("file bytes sent before paste")
	default:
	}
	go func() {
		for {
			select {
			case raw := <-packets:
				receive(raw)
			case <-ctx.Done():
				return
			}
		}
	}()
	paths, err := b.Pull(ctx, offer.ID)
	if err != nil || len(paths) != 2 {
		t.Fatalf("paste produced %v: %v", paths, err)
	}
	defer os.RemoveAll(filepath.Dir(filepath.Dir(paths[0])))
	got, err := os.ReadFile(paths[0])
	if err != nil || !bytes.Equal(got, want) || filepath.Base(paths[0]) != "notes.txt" {
		t.Fatalf("received invalid file (%d bytes): %v", len(got), err)
	}
	if info, err := os.Stat(paths[1]); err != nil || info.Size() != 0 {
		t.Fatalf("failed to copy empty file: %v, %v", info, err)
	}
	again, err := b.Pull(ctx, offer.ID)
	if err != nil || len(again) != 2 || again[0] != paths[0] || again[1] != paths[1] {
		t.Fatalf("repeat paste failed: %v %v", again, err)
	}
}

func TestClipboardCacheExpiryKeepsNewerTransferWithSameOfferID(t *testing.T) {
	offer := ClipboardFileOffer{ID: "same-offer", Files: []ClipboardFile{{Name: "notes.txt"}}}
	old := &clipboardIncoming{offer: offer, dir: t.TempDir()}
	current := &clipboardIncoming{offer: offer, dir: t.TempDir()}
	current.paths = []string{filepath.Join(current.dir, "notes.txt")}
	if err := os.WriteFile(current.paths[0], nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := NewClipboardLink(context.Background(), func(context.Context, []byte) bool { return false }, nil, nil)
	defer link.Close()
	link.remote, link.expires, link.cache = offer, time.Now().Add(time.Minute), current

	link.expireCache(old)
	paths, err := link.Pull(context.Background(), offer.ID)
	if err != nil || len(paths) != 1 || paths[0] != current.paths[0] {
		t.Fatalf("old timer invalidated the current cache: %v, %v", paths, err)
	}
	// Simulate expiry after the copy lease ends.
	link.mu.Lock()
	current.keepUntil = time.Time{}
	link.mu.Unlock()
	link.expireCache(current)
	if paths, err := link.Pull(context.Background(), offer.ID); err == nil || len(paths) != 0 {
		t.Fatalf("paste reused expired paths: %v, %v", paths, err)
	}
	if _, err := os.Stat(current.dir); !os.IsNotExist(err) {
		t.Fatalf("expired staging directory remains: %v", err)
	}
}

func TestClipboardClearRejectsEmptyPullAndDropsUnservedStaging(t *testing.T) {
	link := NewClipboardLink(context.Background(), func(context.Context, []byte) bool {
		t.Error("invalid clipboard request was sent")
		return false
	}, nil, nil)
	defer link.Close()
	staged := t.TempDir()
	link.cache = &clipboardIncoming{dir: staged}
	link.cacheTimer = time.AfterFunc(time.Hour, func() {})
	link.Handle(ClipboardFilesClearType, nil)
	if _, err := link.Pull(context.Background(), ""); err == nil {
		t.Fatal("clear was treated as a valid offer")
	}
	if link.cacheTimer != nil || link.cache != nil || !link.expires.IsZero() {
		t.Fatal("clear retained cached clipboard state")
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("unserved staging directory remains: %v", err)
	}
}

func TestClipboardRejectsOutOfRangeReceive(t *testing.T) {
	link := NewClipboardLink(context.Background(), func(context.Context, []byte) bool { return false }, nil, nil)
	defer link.Close()
	in := &clipboardIncoming{offer: ClipboardFileOffer{ID: "bad"}, dir: t.TempDir(), done: make(chan struct{})}
	link.in = in
	link.receive(clipboardPiece{Type: clipboardFilesChunk, Offer: in.offer.ID})
	select {
	case <-in.done:
		if in.err == nil {
			t.Fatal("invalid receive succeeded")
		}
	default:
		t.Fatal("invalid receive did not terminate")
	}
}
