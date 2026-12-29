package desktop

import (
	"context"
	"maps"
	"os"
	"sync"
	"time"
)

// A native menu action must never wait for the desktop IPC server. Use one
// writer only while changes are queued, merging rapid edits in input order.
type Preferences struct {
	mu      sync.Mutex
	pending map[string]any
	done    chan struct{}
}

func (w *Preferences) Save(device string, patch map[string]any, onFailure func()) {
	if len(patch) == 0 || !Available() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == nil {
		w.pending = maps.Clone(patch)
	} else {
		maps.Copy(w.pending, patch)
	}
	if w.done == nil {
		w.done = make(chan struct{})
		go w.write(device, onFailure)
	}
}

func (w *Preferences) write(device string, onFailure func()) {
	for {
		w.mu.Lock()
		patch := w.pending
		if patch == nil {
			close(w.done)
			w.done = nil
			w.mu.Unlock()
			return
		}
		w.pending = nil
		w.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		response, err := request(ctx, "/viewer-preferences", map[string]any{
			"id": device, "scope": os.Getenv("XDESK_VIEWER_ACCOUNT_SCOPE"), "stream": patch,
		})
		if err == nil {
			_ = response.Body.Close()
		}
		cancel()
		if (err != nil || response.StatusCode != 200) && onFailure != nil {
			onFailure()
		}
	}
}

func (w *Preferences) Drain() {
	w.mu.Lock()
	done := w.done
	w.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(600 * time.Millisecond):
		}
	}
}
