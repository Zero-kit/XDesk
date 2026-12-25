package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const accountSyncMigration = `
ALTER TABLE users ADD COLUMN sync_rev INTEGER NOT NULL DEFAULT 0;
CREATE TABLE user_preferences (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 quality TEXT, abr_enabled INTEGER, fps_cap INTEGER, chroma TEXT,
 default_audio_on INTEGER, desktop_clipboard_mode TEXT, smart_mouse_mode TEXT,
 touch_mode TEXT, cmd_ctrl_swap TEXT, theme TEXT, language TEXT,
 onboarding_completed INTEGER, stream_hint_seen INTEGER,
 rev INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE user_device_preferences (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 favorite INTEGER NOT NULL DEFAULT 0, last_connected_at INTEGER NOT NULL DEFAULT 0,
 stream_quality TEXT, stream_fps_cap INTEGER, stream_chroma TEXT,
 stream_smart_mouse TEXT, stream_touch_mode TEXT,
 rev INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY (user_id, device_id)
);
CREATE INDEX user_device_preferences_device ON user_device_preferences(device_id);
CREATE TABLE user_port_forward_rules (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE, name TEXT NOT NULL DEFAULT '',
 local_port INTEGER NOT NULL CHECK(local_port BETWEEN 1 AND 65535), target_host TEXT NOT NULL DEFAULT '',
 target_port INTEGER NOT NULL CHECK(target_port BETWEEN 1 AND 65535),
 rev INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE INDEX user_port_forward_rules_owner ON user_port_forward_rules(user_id, device_id);
CREATE INDEX user_port_forward_rules_device ON user_port_forward_rules(device_id);
CREATE TABLE user_touch_layouts (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 device_id TEXT REFERENCES devices(id) ON DELETE SET NULL, profile INTEGER NOT NULL DEFAULT 0 CHECK(profile BETWEEN 0 AND 2),
 name TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 0, layout_json TEXT NOT NULL,
 rev INTEGER NOT NULL DEFAULT 1, updated_at INTEGER NOT NULL
);
CREATE INDEX user_touch_layouts_owner ON user_touch_layouts(user_id);
CREATE INDEX user_touch_layouts_device ON user_touch_layouts(device_id);
PRAGMA user_version = 4;
`

type preferenceField struct{ name, kind, choices string }

var accountFields = []preferenceField{
	{"quality", "enum", "eco balanced original"}, {"abr_enabled", "bool", ""}, {"fps_cap", "fps", ""},
	{"chroma", "enum", "420 444"}, {"default_audio_on", "bool", ""}, {"desktop_clipboard_mode", "enum", "text_only text_image off"},
	{"smart_mouse_mode", "enum", "auto relative absolute"}, {"touch_mode", "enum", "trackpad direct"},
	{"cmd_ctrl_swap", "enum", "auto on off"}, {"theme", "enum", "system light dark"}, {"language", "enum", "auto zh en"},
	{"onboarding_completed", "bool", ""}, {"stream_hint_seen", "bool", ""},
}
var devicePreferenceFields = []preferenceField{
	{"favorite", "bool", ""}, {"last_connected_at", "timestamp", ""}, {"stream_quality", "enum", "eco balanced original"},
	{"stream_fps_cap", "fps", ""}, {"stream_chroma", "enum", "420 444"}, {"stream_smart_mouse", "enum", "auto relative absolute"},
	{"stream_touch_mode", "enum", "trackpad direct"},
}

var portForwardFields = []preferenceField{
	{name: "id"}, {name: "name"}, {name: "local_port"}, {name: "target_host"}, {name: "target_port"}, {name: "created_at"},
}
var touchLayoutFields = []preferenceField{
	{name: "id"}, {name: "profile"}, {name: "name"}, {name: "enabled", kind: "bool"},
	{name: "selected", kind: "bool"}, {name: "layout_json", kind: "json"},
}

var ErrInvalidPreference = errors.New("invalid preference")

type AccountSnapshot struct {
	SyncRev           int64            `json:"sync_rev"`
	Preferences       map[string]any   `json:"preferences"`
	DevicePreferences []map[string]any `json:"device_preferences"`
	PortForwardRules  []map[string]any `json:"port_forward_rules"`
	TouchLayouts      []map[string]any `json:"touch_layouts"`
}

func accountRevision(tx *sql.Tx, user string, changed bool) (int64, error) {
	var revision int64
	statement := "SELECT sync_rev FROM users WHERE id = ?"
	if changed {
		statement = "UPDATE users SET sync_rev = sync_rev + 1 WHERE id = ? RETURNING sync_rev"
	}
	err := tx.QueryRow(statement, user).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return revision, err
}

func preferenceRows(tx *sql.Tx, user, table string, fields []preferenceField, device bool) ([]map[string]any, error) {
	names := make([]string, 0, len(fields)+3)
	if device {
		names = append(names, "device_id")
	}
	for _, field := range fields {
		names = append(names, field.name)
	}
	names = append(names, "rev", "updated_at")
	rows, err := tx.Query("SELECT "+strings.Join(names, ",")+" FROM "+table+" WHERE user_id = ?", user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(names))
		args := make([]any, len(names))
		for i := range args {
			args[i] = &values[i]
		}
		if err := rows.Scan(args...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(names))
		for i, name := range names {
			row[name] = values[i]
		}
		for _, field := range fields {
			if field.kind == "bool" && row[field.name] != nil {
				row[field.name] = row[field.name] == int64(1)
			}
			if field.kind == "json" {
				encoded, ok := row[field.name].(string)
				if !ok || !json.Valid([]byte(encoded)) {
					return nil, fmt.Errorf("invalid stored JSON in %s.%s", table, field.name)
				}
				row[field.name] = json.RawMessage(encoded)
			}
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (s *Store) GetAccountSnapshot(ctx context.Context, user string) (AccountSnapshot, error) {
	var result AccountSnapshot
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if result.SyncRev, err = accountRevision(tx, user, false); err != nil {
		return result, err
	}
	rows, err := preferenceRows(tx, user, "user_preferences", accountFields, false)
	if err != nil {
		return result, err
	}
	result.Preferences = map[string]any{"rev": int64(0), "updated_at": int64(0)}
	for _, f := range accountFields {
		result.Preferences[f.name] = nil
	}
	if len(rows) != 0 {
		result.Preferences = rows[0]
	}
	if result.DevicePreferences, err = preferenceRows(tx, user, "user_device_preferences", devicePreferenceFields, true); err != nil {
		return result, err
	}
	if result.PortForwardRules, err = preferenceRows(tx, user, "user_port_forward_rules", portForwardFields, true); err != nil {
		return result, err
	}
	if result.TouchLayouts, err = preferenceRows(tx, user, "user_touch_layouts", touchLayoutFields, true); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func validatedPreference(field preferenceField, value any) (any, bool) {
	if value == nil {
		return nil, field.name != "favorite" && field.name != "last_connected_at"
	}
	switch field.kind {
	case "bool":
		b, ok := value.(bool)
		return b, ok
	case "enum":
		word, ok := value.(string)
		if ok {
			for _, option := range strings.Fields(field.choices) {
				if option == word {
					return word, true
				}
			}
		}
	case "fps":
		n, ok := value.(int64)
		return n, ok && (n == 60 || n == 120 || n == 144)
	case "timestamp":
		n, ok := value.(int64)
		return n, ok && n >= 0 && n <= time.Now().Add(5*time.Minute).UnixMilli()
	}
	return nil, false
}

// PatchAccountPreferences applies only supplied fields and merges connection
// timestamps monotonically.
func (s *Store) PatchAccountPreferences(ctx context.Context, user, device string, patch map[string]any) (int64, bool, error) {
	fields, table := accountFields, "user_preferences"
	keys, keyArgs := "user_id = ?", []any{user}
	if device != "" {
		fields, table = devicePreferenceFields, "user_device_preferences"
		keys, keyArgs = keys+" AND device_id = ?", append(keyArgs, device)
	}
	values := make(map[string]any, len(patch))
	for _, field := range fields {
		if value, exists := patch[field.name]; exists {
			checked, ok := validatedPreference(field, value)
			if !ok {
				return 0, false, fmt.Errorf("%w: %s", ErrInvalidPreference, field.name)
			}
			values[field.name] = checked
		}
	}
	if len(values) != len(patch) || len(patch) == 0 {
		return 0, false, ErrInvalidPreference
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	revision, err := accountRevision(tx, user, false)
	if err != nil {
		return 0, false, err
	}
	var inserted int64
	if device != "" {
		var owned int
		err = tx.QueryRow("SELECT 1 FROM devices WHERE user_id = ? AND id = ?", user, device).Scan(&owned)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if err != nil {
			return 0, false, err
		}
		res, err := tx.Exec("INSERT INTO user_device_preferences(user_id,device_id) VALUES (?,?) ON CONFLICT DO NOTHING", user, device)
		if err != nil {
			return 0, false, err
		}
		inserted, _ = res.RowsAffected()
	} else if _, err = tx.Exec("INSERT INTO user_preferences(user_id) VALUES (?) ON CONFLICT DO NOTHING", user); err != nil {
		return 0, false, err
	}
	sets, predicates := []string{}, []string{}
	args, check := []any{}, []any{}
	for _, field := range fields {
		value, exists := values[field.name]
		if !exists {
			continue
		}
		name := field.name
		switch {
		case name == "last_connected_at":
			sets = append(sets, name+" = MAX("+name+", ?)")
			predicates = append(predicates, name+" < ?")
		default:
			sets = append(sets, name+" = ?")
			predicates = append(predicates, name+" IS NOT ?")
		}
		args, check = append(args, value), append(check, value)
	}
	changed := inserted != 0
	if len(sets) > 0 {
		sets = append(sets, "rev = rev + 1", "updated_at = ?")
		args = append(args, time.Now().Unix())
		args = append(args, keyArgs...)
		args = append(args, check...)
		res, err := tx.Exec("UPDATE "+table+" SET "+strings.Join(sets, ",")+" WHERE "+keys+" AND ("+strings.Join(predicates, " OR ")+")", args...)
		if err != nil {
			return 0, false, err
		}
		n, _ := res.RowsAffected()
		changed = changed || n != 0
	}
	if changed {
		revision, err = accountRevision(tx, user, true)
		if err != nil {
			return 0, false, err
		}
	}
	return revision, changed, tx.Commit()
}
