package hostagent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/privacy"
)

func TestMuteRestoresOnlyOwnChange(t *testing.T) {
	for _, initial := range []bool{true, false} {
		state := initial
		changes := 0
		var m localMute
		apply := func() (privacy.RestoreMute, error) {
			current := "no"
			if state {
				current = "yes"
			}
			return privacy.ApplyMute(current, "yes", "no", func(on bool) error { changes++; state = on; return nil })
		}
		m.begin(apply)
		m.begin(apply)
		if !state {
			t.Fatal("not muted")
		}
		m.end()
		m.end()
		if state != initial || initial && changes != 0 || !initial && changes != 2 {
			t.Fatalf("initial=%v state=%v changes=%d", initial, state, changes)
		}
	}
	if _, err := privacy.ApplyMute("unknown", "yes", "no", nil); err == nil {
		t.Fatal("unknown mute state accepted")
	}
}

func TestMuteRestoreRetriesAfterLastSession(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	restored := make(chan struct{})
	attempts := 0
	a.mute = localMute{active: true, restore: func() error {
		attempts++
		if attempts == 1 {
			return errors.New("audio output temporarily unavailable")
		}
		close(restored)
		return nil
	}}
	a.restoreOutput()
	select {
	case <-restored:
	case <-time.After(5 * time.Second):
		t.Fatal("audio output was not restored by a retry")
	}
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	if a.mute.active || a.mute.retry != nil || attempts != 2 {
		t.Fatal("mute state was retained after output recovered")
	}
}

func TestNewPrivacySessionCancelsPendingUnmute(t *testing.T) {
	a := NewAgent(Config{DeviceID: "host"})
	restores := 0
	a.mute = localMute{active: true, restore: func() error { restores++; return nil }}
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	a.scheduleMuteRestoreLocked(time.Hour)
	a.mute.begin(func() (privacy.RestoreMute, error) {
		t.Fatal("new session should keep the existing mute and restore action")
		return nil, nil
	})
	if a.mute.retry != nil || restores != 0 {
		t.Fatal("new privacy session left a pending unmute")
	}
	if !a.mute.end() || restores != 1 {
		t.Fatal("ending the new session did not restore its inherited mute")
	}
}

func TestBlockedAPICancel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body); <-r.Context().Done() }))
	defer ts.Close()
	a := NewAgent(Config{ServerURL: ts.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := a.login(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
func TestPrivacyPreventsPreviewCapture(t *testing.T) {
	a := NewAgent(Config{PrivacyScreen: true})
	a.privacyActive.Store(true)
	a.capturePreviewRequest(context.Background(), "req-active", func(int) ([]byte, error) {
		t.Fatal("preview capture ran during privacy mode")
		return nil, nil
	})
}
