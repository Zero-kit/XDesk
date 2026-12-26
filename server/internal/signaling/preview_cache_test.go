package signaling

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestPreviewIgnoresOfflineAndMobileHostUploads(t *testing.T) {
	hub := NewHub(nil, nil)
	hub.StorePreview("owner", "desktop", "req", []byte("late"))
	hub.rooms["owner"] = &userRoom{hosts: map[string]*peer{"phone": {mobileHost: true}}}
	hub.StorePreview("owner", "phone", "req", []byte("unsupported"))
	if len(hub.previews) != 0 {
		t.Fatal("saved a preview without a connected desktop")
	}
}

func TestCancelledPreviewRequestRemovesWaiter(t *testing.T) {
	host := &peer{done: make(chan struct{}), sendCh: make(chan []byte, 1)}
	hub := &Hub{
		rooms:    map[string]*userRoom{"user": {hosts: map[string]*peer{"host": host}}},
		previews: make(map[string]*devicePreview),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := hub.GetOrRequestPreview(ctx, "user", "host", true); ok {
		t.Fatal("cancelled preview unexpectedly succeeded")
	}
	if hub.previews["user:host"] != nil || len(host.sendCh) != 0 {
		t.Fatal("cancelled request queued a new capture")
	}
}

func TestPreviewDoesNotReturnStaleImageOnFailure(t *testing.T) {
	for _, force := range []bool{true, false} {
		host := &peer{done: make(chan struct{}), sendCh: make(chan []byte, 1)}
		hub := NewHub(nil, nil)
		hub.rooms["owner"] = &userRoom{hosts: map[string]*peer{"desktop": host}}
		hub.previews["owner:desktop"] = &devicePreview{updatedAt: time.Now(), data: []byte("old")}
		if !force {
			hub.previews["owner:desktop"].updatedAt = time.Now().Add(-previewCacheTTL)
		}
		close(host.done)
		if data, ok := hub.GetOrRequestPreview(context.Background(), "owner", "desktop", force); ok || data != nil {
			t.Fatalf("returned stale data on force=%v", force)
		}
		if cached := hub.previews["owner:desktop"]; cached.waiters > 0 || len(cached.data) > 0 {
			t.Fatalf("stale state after failed refresh: %+v", cached)
		}
	}
}

func TestPreviewCoalescesCapturesAndCleansUpCancelledWaiters(t *testing.T) {
	host := &peer{done: make(chan struct{}), sendCh: make(chan []byte, 2)}
	hub := NewHub(nil, nil)
	hub.rooms["owner"] = &userRoom{hosts: map[string]*peer{"desktop": host}}
	outer, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ctx, stop := context.WithCancel(outer)
	defer stop()
	answer := make(chan string, 2)
	get := func(ctx context.Context) {
		b, _ := hub.GetOrRequestPreview(ctx, "owner", "desktop", true)
		answer <- string(b)
	}
	go get(ctx)
	go get(outer)
	for {
		hub.mu.RLock()
		entry := hub.previews["owner:desktop"]
		both := entry != nil && entry.waiters == 2
		hub.mu.RUnlock()
		if both {
			break
		}
		if outer.Err() != nil {
			t.Fatal("missing second waiter")
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	if got := <-answer; got != "" {
		t.Fatalf("canceled waiter got %q", got)
	}
	req := readPreviewRequest(t, host)
	hub.StorePreview("owner", "desktop", req.SessionID, []byte("new"))
	if got := <-answer; got != "new" || len(host.sendCh) != 0 {
		t.Fatalf("got %q, requests %d", got, len(host.sendCh))
	}
	if got, ok := hub.GetOrRequestPreview(outer, "owner", "desktop", false); !ok || string(got) != "new" || len(host.sendCh) != 0 {
		t.Fatal("fresh preview was not reused")
	}
}

func TestExpiredCaptureCanBeRetriedImmediately(t *testing.T) {
	host := &peer{done: make(chan struct{}), sendCh: make(chan []byte, 1)}
	hub := NewHub(nil, nil)
	hub.rooms["owner"] = &userRoom{hosts: map[string]*peer{"desktop": host}}
	hub.previews["owner:desktop"] = &devicePreview{
		lastReqAt: time.Now().Add(-previewWaitTimeout), requestID: "expired", ready: make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		_, ok := hub.GetOrRequestPreview(ctx, "owner", "desktop", false)
		done <- ok
	}()
	req := readPreviewRequest(t, host)
	hub.StorePreview("owner", "desktop", req.SessionID, []byte("new"))
	if !<-done {
		t.Fatal("joined an expired request instead of capturing a new frame")
	}
}

func readPreviewRequest(t *testing.T, host *peer) Message {
	t.Helper()
	select {
	case data := <-host.sendCh:
		var req Message
		if err := json.Unmarshal(data, &req); err != nil || req.Type != "device.preview.req" || req.SessionID == "" {
			t.Fatalf("expected a correlated preview request, got %s", data)
		}
		return req
	case <-time.After(time.Second):
		t.Fatal("missing preview request")
		return Message{}
	}
}

func TestPrivacyInvalidatesPreviewAndRejectsStaleMessages(t *testing.T) {
	hub := NewHub(nil, nil)
	host := &peer{role: "host", userID: "owner", deviceID: "desktop", done: make(chan struct{}), sendCh: make(chan []byte, 2)}
	hub.registerPeer(host)
	on, off := true, false
	begin := Message{PrivacyActive: &on}
	end := Message{PrivacyActive: &off}
	for _, sender := range []*peer{
		{role: "controller", userID: host.userID, deviceID: host.deviceID},
		{role: "host", userID: host.userID, deviceID: host.deviceID},
	} {
		if hub.updatePrivacy(sender, begin) {
			t.Fatal("privacy changed by controller or replaced host")
		}
	}
	if hub.updatePrivacy(host, Message{PrivacyActive: &on, DeviceID: "different"}) {
		t.Fatal("unexpected device ID accepted")
	}
	result := make(chan string, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	get := func() {
		data, _ := hub.GetOrRequestPreview(ctx, host.userID, host.deviceID, true)
		result <- string(data)
	}
	go get()
	old := readPreviewRequest(t, host)
	if !hub.ExpectsPreview(host.userID, host.deviceID, old.SessionID) {
		t.Fatal("expected current capture")
	}
	if !hub.updatePrivacy(host, begin) || hub.updatePrivacy(host, begin) || hub.updatePrivacy(host, Message{}) {
		t.Fatal("privacy transition was missed or repeated")
	}
	select {
	case data := <-result:
		if data != "" {
			t.Fatal("pending preview leaked on privacy transition")
		}
	case <-time.After(time.Second):
		t.Fatal("pending preview did not wake on privacy transition")
	}
	hub.StorePreview(host.userID, host.deviceID, old.SessionID, []byte("stale"))
	if _, ok := hub.GetOrRequestPreview(ctx, host.userID, host.deviceID, true); ok || len(host.sendCh) != 0 || len(hub.previews) != 0 {
		t.Fatal("cached or requested an image during privacy mode")
	}
	if !hub.updatePrivacy(host, end) {
		t.Fatal("privacy exit ignored")
	}
	go get()
	next := readPreviewRequest(t, host)
	hub.StorePreview(host.userID, host.deviceID, old.SessionID, []byte("late"))
	if next.SessionID == old.SessionID || !hub.ExpectsPreview(host.userID, host.deviceID, next.SessionID) {
		t.Fatal("late upload satisfied a newer capture")
	}
	hub.StorePreview(host.userID, host.deviceID, next.SessionID, []byte("fresh"))
	if data := <-result; data != "fresh" || hub.ExpectsPreview(host.userID, host.deviceID, next.SessionID) {
		t.Fatalf("unexpected result %q or request ID accepted twice", data)
	}
	if !hub.updatePrivacy(host, begin) || len(hub.previews) != 0 {
		t.Fatal("existing cache survived privacy mode")
	}
}
