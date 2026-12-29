package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func schemaAtV5(t *testing.T) string {
	t.Helper()
	v6, _, _ := strings.Cut(schema, "CREATE TABLE user_totp")
	legacy := strings.Replace(v6, " protocol TEXT NOT NULL DEFAULT 'tcp' CHECK(protocol IN ('tcp', 'udp')),\n", "", 1)
	if legacy == v6 {
		t.Fatal("could not construct schema 5 fixture")
	}
	return legacy + "\nPRAGMA user_version = 5;"
}

func TestReopenCurrentDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xdesk.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != schemaVersion {
		t.Fatalf("new database version = %d, want %d: %v", version, schemaVersion, err)
	}
	if err := s.SetSetting("registration_open", "false"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DROP INDEX idx_devices_owner_group"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.GetSetting("registration_open", ""); err != nil || got != "false" {
		t.Fatalf("setting changed after reopen: %q, %v", got, err)
	}
	var indexExists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema
		WHERE type = 'index' AND name = 'idx_devices_owner_group')`).Scan(&indexExists); err != nil || !indexExists {
		t.Fatalf("query index not restored on reopen: %v", err)
	}
}

func TestIncompatibleDatabaseRemainsIntact(t *testing.T) {
	for _, version := range []int{0, 4, 5, schemaVersion + 1} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "other.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(fmt.Sprintf("CREATE TABLE existing(id INTEGER); INSERT INTO existing VALUES (42); PRAGMA user_version=%d", version)); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(path); err == nil {
				s.Close()
				t.Fatal("incompatible database was accepted")
			}
			var id, got, n int
			if err := db.QueryRow("SELECT id,user_version,(SELECT count(*) FROM sqlite_schema WHERE type='table') FROM existing, pragma_user_version").Scan(&id, &got, &n); err != nil || id != 42 || got != version || n != 1 {
				t.Fatalf("unexpected database changes: id=%d version=%d tables=%d err=%v", id, got, n, err)
			}
		})
	}
}

func TestCurrentDatabaseRequiresSchemaObjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xdesk.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, changeErr := s.db.Exec(`
		DROP TABLE audit_logs;
		CREATE VIEW audit_logs AS SELECT 1 AS id;
		ALTER TABLE devices DROP COLUMN notes;
		ALTER TABLE user_preferences DROP COLUMN stream_hint_seen;
		DROP INDEX idx_update_tasks_installing;
		DROP INDEX idx_device_update_tasks_active;
		DROP TRIGGER detach_device_touch_layouts;
	`)
	closeErr := s.Close()
	if changeErr != nil || closeErr != nil {
		t.Fatalf("make incomplete database: %v (close: %v)", changeErr, closeErr)
	}
	s, err = Open(path)
	if err == nil {
		s.Close()
		t.Fatal("incomplete current database was accepted")
	}
	for _, message := range []string{
		"missing table audit_logs",
		"missing column devices.notes",
		"missing column user_preferences.stream_hint_seen",
		"missing index device_update_tasks.idx_device_update_tasks_active",
		"missing trigger devices.detach_device_touch_layouts",
	} {
		if !strings.Contains(err.Error(), message) {
			t.Errorf("want %q in startup error: %v", message, err)
		}
	}
	if strings.Contains(err.Error(), "idx_update_tasks_installing") {
		t.Errorf("query-only index should not be required: %v", err)
	}
}

func TestFailedSchemaValidationRollsBackMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xdesk.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(schemaAtV5(t) + `
		INSERT INTO users(id, username, password_hash, created_at, sync_rev) VALUES ('owner', 'owner', '', 1, 7);
		INSERT INTO devices(id, user_id, name, last_seen_at) VALUES ('desktop', 'owner', 'Desktop', 1);
		INSERT INTO user_port_forward_rules(id, user_id, device_id, local_port, target_port, created_at, updated_at)
			VALUES ('existing', 'owner', 'desktop', 5353, 53, 1, 1);
		DROP TABLE audit_logs;
	`); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err == nil {
		s.Close()
		t.Fatal("incomplete version 5 database was accepted")
	}
	if !strings.Contains(err.Error(), "missing table audit_logs") {
		t.Fatalf("expected missing table error, got %v", err)
	}

	var version, protocolColumns, revision, port int
	if err := db.QueryRow(`
		SELECT user_version,
			(SELECT count(*) FROM pragma_table_xinfo('user_port_forward_rules') WHERE name = 'protocol'),
			(SELECT sync_rev FROM users WHERE id = 'owner'),
			(SELECT local_port FROM user_port_forward_rules WHERE id = 'existing')
		FROM pragma_user_version
	`).Scan(&version, &protocolColumns, &revision, &port); err != nil {
		t.Fatal(err)
	}
	if version != 5 || protocolColumns != 0 || revision != 7 || port != 5353 {
		t.Fatalf("migration was not rolled back: version=%d protocol columns=%d revision=%d port=%d", version, protocolColumns, revision, port)
	}
}

func TestConnectionPragmasSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema #50%.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Each statement below runs on a new connection.
	s.db.SetMaxIdleConns(0)
	for pragma, expected := range map[string]int{
		"foreign_keys": 1, "busy_timeout": 5000, "synchronous": 1, "temp_store": 2, "cache_size": -16000,
	} {
		var got int
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != expected {
			t.Fatalf("%s got %d want %d: %v", pragma, got, expected, err)
		}
	}
	if _, err := s.db.Exec("INSERT INTO sessions (id, user_id, token_hash, created_at, last_seen_at) VALUES ('test', 'missing', 'token', 0, 0)"); err == nil {
		t.Fatal("orphan session accepted on a replacement connection")
	}
}
