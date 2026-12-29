package viewer

import (
	"context"
	"testing"
)

// The desktop package verifies failed IPC writes reach this callback. Keep
// session cancellation independent of loopback scheduling and IPC timeouts.
func TestNativePreferenceFailureAfterCancellationDoesNotNotify(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	notices := 0
	s := NewSession(Config{}, Callbacks{OnNotice: func(string) { notices++ }})
	s.ctx = ctx
	s.nativePreferenceFailure()
	if notices != 1 {
		t.Fatalf("active session received %d notifications", notices)
	}
	cancel()
	s.nativePreferenceFailure()
	if notices != 1 {
		t.Fatal("failed preference save notified a canceled session")
	}
}
