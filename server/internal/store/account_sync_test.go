package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestUpgradeV5ForwardTemplates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xdesk.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(schemaAtV5(t) + `
		INSERT INTO users(id, username, password_hash, created_at, sync_rev) VALUES ('owner', 'owner', '', 1, 7);
		INSERT INTO devices(id, user_id, name, last_seen_at) VALUES ('desktop', 'owner', 'Desktop', 1);
		INSERT INTO user_port_forward_rules(id, user_id, device_id, name, local_port, target_port, rev, created_at, updated_at)
			VALUES ('existing', 'owner', 'desktop', 'Existing rule', 5353, 53, 4, 1, 1);
	`)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("create legacy database: %v (close: %v)", err, closeErr)
	}
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var version int
		versionErr := s.db.QueryRow("PRAGMA user_version").Scan(&version)
		snapshot, err := s.GetAccountSnapshot(context.Background(), "owner")
		if closeErr := s.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if versionErr != nil || version != schemaVersion || err != nil || snapshot.SyncRev != 8 || len(snapshot.PortForwardRules) != 1 {
			t.Fatalf("open %d: schema=%d (%v), snapshot=%+v (%v)", i+1, version, versionErr, snapshot, err)
		}
		rule := snapshot.PortForwardRules[0]
		if rule["id"] != "existing" || rule["protocol"] != "tcp" || rule["rev"] != int64(4) ||
			rule["local_port"] != int64(5353) || rule["target_port"] != int64(53) {
			t.Fatalf("legacy rule changed: %+v", rule)
		}
	}
}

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

func TestForwardTemplateProtocolSync(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateUser(User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	device := "desktop"
	if _, err := s.UpsertDevice(Device{ID: device, UserID: "owner", Name: "Desktop"}); err != nil {
		t.Fatal(err)
	}
	audit := AuditLog{UserID: "owner"}
	port := 5353
	created, err := s.SaveForwardTemplate(ctx, "", ForwardTemplatePatch{Device: &device, LocalPort: &port, TargetPort: &port}, audit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(protocol string, rev int64) {
		t.Helper()
		snapshot, err := s.GetAccountSnapshot(ctx, "owner")
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.PortForwardRules) != 1 || snapshot.PortForwardRules[0]["protocol"] != protocol || snapshot.SyncRev != rev {
			t.Fatalf("protocol %s at revision %d: %+v", protocol, rev, snapshot)
		}
	}
	check("tcp", created.SyncRev)
	udp := "udp"
	updated, err := s.SaveForwardTemplate(ctx, created.ID, ForwardTemplatePatch{Protocol: &udp}, audit)
	if err != nil || !updated.Changed || updated.SyncRev <= created.SyncRev {
		t.Fatalf("switch protocol: %+v, %v", updated, err)
	}
	for _, invalid := range []string{"both", "", "UDP"} {
		if _, err := s.SaveForwardTemplate(ctx, created.ID, ForwardTemplatePatch{Protocol: &invalid}, audit); !errors.Is(err, ErrInvalidPreference) {
			t.Fatalf("accepted protocol %q: %v", invalid, err)
		}
	}
	check("udp", updated.SyncRev)
}
