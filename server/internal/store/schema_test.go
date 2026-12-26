package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

func TestReopenCurrentDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xdesk.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("registration_open", "false"); err != nil {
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
}

func TestIncompatibleDatabaseRemainsIntact(t *testing.T) {
	for _, version := range []int{0, schemaVersion - 1, schemaVersion + 1} {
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
