package clipboard

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"

	"xdesk/server/internal/fileclipboard"
	"xdesk/server/internal/stream"
)

func TestPreferences(t *testing.T) {
	for _, tt := range []struct {
		mode   string
		images bool
		want   string
	}{
		{"unknown", true, "off"}, {"text_only", true, "text_only"}, {"text_image", true, "text_image"}, {"text_image", false, "text_only"},
	} {
		if got := Preference(Parse(tt.mode), tt.images); got != tt.want {
			t.Errorf("%q images=%t got %q", tt.mode, tt.images, got)
		}
	}
	if ValidText("") || ValidText("abc\x00xyz") || !ValidText("文字") {
		t.Fatal("invalid clipboard text policy")
	}
}

func TestFileLinkLifecycle(t *testing.T) {
	var s State
	allowed := true
	active := func() bool { return allowed }
	starts := 0
	link := stream.NewClipboardLink(context.Background(), nil, nil, nil)
	defer link.Close()
	start := func() *stream.ClipboardLink { starts++; return link }
	ready := func() { s.HandleFile(fileclipboard.ReadyType, nil, active, start) }
	ready()
	s.Set(Rich)
	allowed = false
	ready()
	allowed = true
	s.HandleFile(stream.ClipboardFilesOfferType, nil, active, start)
	if starts != 0 || s.HandleFile("clipboard.text", nil, active, start) {
		t.Fatal("started files without permission and ready")
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); ready() }()
	}
	wg.Wait()
	if starts != 1 || s.FilesBusy() {
		t.Fatal("duplicate ready or busy idle link")
	}
	s.Set(Text)
	ready()
	select {
	case <-link.Done():
	default:
		t.Fatal("downgrade left file link open")
	}
	if starts != 1 {
		t.Fatal("late ready reopened link")
	}
}

func TestImagePermissionBetweenChunks(t *testing.T) {
	var s State
	s.Set(Rich)
	allowed := true
	active := func() bool { return allowed }
	png := bytes.Repeat([]byte{42}, stream.ClipboardImageChunk+1)
	var received []byte
	receive := func(b []byte) { received = b }
	count := 0
	send := func(data []byte) bool {
		var p struct {
			Type, ID, Hash string
			ImageFields
		}
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		count++
		return s.HandleImage(p.Type, p.ID, p.Hash, p.ImageFields, active, receive)
	}
	if !SendImage(png, active, send) || !bytes.Equal(received, png) {
		t.Fatal("image round trip")
	}
	received = nil
	count = 0
	if SendImage(png, active, func(data []byte) bool {
		ok := send(data)
		if count == 2 {
			allowed = false
		}
		return ok
	}) || count != 2 {
		t.Fatal("sent data after permissions changed")
	}
	allowed = true
	count = 0
	SendImage(png, active, func(data []byte) bool {
		ok := send(data)
		if count == 2 {
			s.Set(Text)
			s.Set(Rich)
		}
		return ok
	})
	if received != nil {
		t.Fatal("resumed stale image after downgrade")
	}
}
