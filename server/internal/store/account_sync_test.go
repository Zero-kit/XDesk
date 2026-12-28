package store

import (
	"context"
	"errors"
	"testing"
)

func TestAccountAndDevice30FPS(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateUser(User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertDevice(Device{ID: "desktop", UserID: "owner", Name: "Desktop"}); err != nil {
		t.Fatal(err)
	}
	var revision int64
	for _, scope := range []struct{ device, field string }{{"", "fps_cap"}, {"desktop", "stream_fps_cap"}} {
		patch := map[string]any{scope.field: int64(30)}
		rev, changed, err := s.PatchAccountPreferences(ctx, "owner", scope.device, patch)
		if err != nil || !changed || rev <= revision {
			t.Fatalf("set %s to 30: rev=%d changed=%v err=%v", scope.field, rev, changed, err)
		}
		revision = rev
		if rev, changed, err = s.PatchAccountPreferences(ctx, "owner", scope.device, patch); err != nil || changed || rev != revision {
			t.Fatalf("duplicate %s patch changed revision", scope.field)
		}
		for _, bad := range []any{int64(29), int64(31), "30", 30.5} {
			if _, _, err := s.PatchAccountPreferences(ctx, "owner", scope.device, map[string]any{scope.field: bad}); !errors.Is(err, ErrInvalidPreference) {
				t.Fatalf("%s accepted invalid value %v: %v", scope.field, bad, err)
			}
		}
	}
	check := func(account int64, device any) {
		t.Helper()
		snap, err := s.GetAccountSnapshot(ctx, "owner")
		if err != nil {
			t.Fatal(err)
		}
		if snap.SyncRev != revision || snap.Preferences["fps_cap"] != account || len(snap.DevicePreferences) != 1 ||
			snap.DevicePreferences[0]["stream_fps_cap"] != device {
			t.Fatalf("want global %d and device %v at rev %d, got %+v", account, device, revision, snap)
		}
	}
	check(30, int64(30))
	revision, _, err = s.PatchAccountPreferences(ctx, "owner", "", map[string]any{"fps_cap": int64(120)})
	if err != nil {
		t.Fatal(err)
	}
	check(120, int64(30))
	revision, _, err = s.PatchAccountPreferences(ctx, "owner", "desktop", map[string]any{"stream_fps_cap": nil})
	if err != nil {
		t.Fatal(err)
	}
	check(120, nil)
}
