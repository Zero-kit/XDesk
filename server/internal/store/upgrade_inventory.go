package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// UpgradeDevice deliberately excludes grant IDs, addresses, preview and credentials.
type UpgradeDevice struct {
	ID       string `json:"id"`
	UserID   string `json:"-"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	Allowed  bool   `json:"allowed"`
	HasGrant bool   `json:"has_grant"`
}

// ReadUpgradeInventory must never call Open, which migrates the database.
// Read the schema and every account's devices in one consistent snapshot.
func ReadUpgradeInventory(ctx context.Context, path string) (int, []UpgradeDevice, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return 0, nil, err
	}
	path = filepath.ToSlash(absolute)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	return (&Store{db: db}).UpgradeInventory(ctx)
}

func (s *Store) UpgradeInventory(ctx context.Context) (int, []UpgradeDevice, error) {
	tx, err := s.readDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	var schema int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		return 0, nil, err
	}
	if schema < 5 || schema > SchemaVersion() {
		return 0, nil, fmt.Errorf("unsupported XDesk database schema %d", schema)
	}
	grant := "0"
	if schema >= 8 {
		grant = "EXISTS(SELECT 1 FROM host_grants WHERE device_id=d.id)"
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.id,d.user_id,u.username,d.name,d.os,d.version,d.allow_remote_control,`+grant+`
		FROM devices d LEFT JOIN users u ON u.id=d.user_id ORDER BY u.username,d.name,d.id`)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var devices []UpgradeDevice
	for rows.Next() {
		var d UpgradeDevice
		if err := rows.Scan(&d.ID, &d.UserID, &d.Owner, &d.Name, &d.OS, &d.Version, &d.Allowed, &d.HasGrant); err != nil {
			return 0, nil, err
		}
		devices = append(devices, d)
	}
	return schema, devices, rows.Err()
}
