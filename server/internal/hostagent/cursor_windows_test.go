package hostagent

import (
	"testing"
	"time"
)

func TestWinCursorSnapshotRefresh(t *testing.T) {
	now := time.Now()
	snapshot := winCursorSnapshot{handle: 42, at: now}
	if !snapshot.fresh(42, now.Add(winCursorRefreshInterval-time.Millisecond)) {
		t.Fatal("snapshot expired early")
	}
	if snapshot.fresh(43, now) || snapshot.fresh(42, now.Add(winCursorRefreshInterval)) {
		t.Fatal("snapshot reused for a different handle or after refresh interval")
	}
}
