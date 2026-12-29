package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"sync"
)

//go:embed schema.sql
var schema string

//go:embed query_indexes.sql
var queryIndexes string

const schemaVersion = 8

// SchemaVersion is the SQLite user_version required after a successful Open.
func SchemaVersion() int { return schemaVersion }

// Each entry upgrades one version. The caller commits the whole upgrade only
// after checking that the resulting database matches the current schema.
var schemaMigrations = map[int]string{
	7: `CREATE TABLE host_grants (
 id TEXT PRIMARY KEY,
 device_id TEXT NOT NULL UNIQUE REFERENCES devices(id) ON DELETE CASCADE
);
CREATE TRIGGER revoke_disabled_host AFTER UPDATE OF allow_remote_control ON devices
 WHEN NEW.allow_remote_control = 0
BEGIN
 DELETE FROM host_grants WHERE device_id = NEW.id;
END;`,
	6: `CREATE TABLE user_totp (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 sealed TEXT NOT NULL,
 last_step INTEGER NOT NULL,
 recovery TEXT NOT NULL
);`,
	5: `ALTER TABLE user_port_forward_rules
		ADD COLUMN protocol TEXT NOT NULL DEFAULT 'tcp' CHECK(protocol IN ('tcp', 'udp'));
		UPDATE users SET sync_rev = sync_rev + 1
		WHERE id IN (SELECT user_id FROM user_port_forward_rules);`,
}

func (s *Store) initialize() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch {
	case version == 0:
		var hasObjects bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM main.sqlite_schema
			WHERE name NOT GLOB 'sqlite_*')`).Scan(&hasObjects); err != nil {
			return err
		}
		if hasObjects {
			return errors.New("cannot initialize XDesk in an unversioned nonempty database")
		}
		if _, err := tx.Exec(schema); err != nil {
			return fmt.Errorf("initialize XDesk database: %w", err)
		}
	case version < schemaVersion:
		for from := version; from < schemaVersion; from++ {
			migration, ok := schemaMigrations[from]
			if !ok {
				return fmt.Errorf("unsupported XDesk database schema %d: no migration from %d to %d", version, from, from+1)
			}
			if _, err := tx.Exec(migration); err != nil {
				return fmt.Errorf("upgrade XDesk database schema %d to %d: %w", from, from+1, err)
			}
		}
	case version > schemaVersion:
		return fmt.Errorf("unsupported XDesk database schema %d (expected %d)", version, schemaVersion)
	}

	if err := validateSchema(tx); err != nil {
		return err
	}
	// Query-only indexes are additive and may be recreated on every startup.
	if _, err := tx.Exec(queryIndexes); err != nil {
		return fmt.Errorf("initialize XDesk query indexes: %w", err)
	}
	if version != schemaVersion {
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type schemaObject struct {
	kind, table, name string
}

// Read the reference from the same SQL used for a fresh install so future
// tables and columns are checked without a separately maintained list.
var referenceSchema = sync.OnceValues(func() ([]schemaObject, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	return schemaObjects(db)
})

func schemaObjects(db interface {
	Query(string, ...any) (*sql.Rows, error)
}) ([]schemaObject, error) {
	rows, err := db.Query(`
		WITH objects AS (
			SELECT type, lower(tbl_name) AS table_name, lower(name) AS object_name
			FROM main.sqlite_schema
			WHERE type IN ('table', 'index', 'trigger') AND name NOT GLOB 'sqlite_*'
		)
		SELECT type, table_name, object_name FROM objects
		UNION ALL
		SELECT 'column', t.table_name, lower(c.name)
		FROM objects AS t JOIN pragma_table_xinfo(t.table_name, 'main') AS c
		WHERE t.type = 'table'
		ORDER BY 2, 1, 3`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var objects []schemaObject
	for rows.Next() {
		var object schemaObject
		if err := rows.Scan(&object.kind, &object.table, &object.name); err != nil {
			return nil, err
		}
		objects = append(objects, object)
	}
	return objects, rows.Err()
}

func validateSchema(tx *sql.Tx) error {
	expected, err := referenceSchema()
	if err != nil {
		return fmt.Errorf("load XDesk reference schema: %w", err)
	}
	objects, err := schemaObjects(tx)
	if err != nil {
		return fmt.Errorf("inspect XDesk database schema: %w", err)
	}
	present := make(map[schemaObject]bool, len(objects))
	for _, object := range objects {
		present[object] = true
	}
	var missing []string
	for _, object := range expected {
		if present[object] {
			continue
		}
		if object.kind == "table" {
			missing = append(missing, "missing table "+object.table)
		} else if present[schemaObject{kind: "table", table: object.table, name: object.table}] {
			missing = append(missing, fmt.Sprintf("missing %s %s.%s", object.kind, object.table, object.name))
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("invalid XDesk database schema %d: %s", schemaVersion, strings.Join(missing, ", "))
	}
	return nil
}
