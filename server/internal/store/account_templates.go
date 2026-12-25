package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"xdesk/server/internal/portforward"
)

const accountTemplateMigration = `
ALTER TABLE user_touch_layouts ADD COLUMN selected INTEGER NOT NULL DEFAULT 0 CHECK(selected IN (0,1));
CREATE UNIQUE INDEX user_touch_layouts_selected
ON user_touch_layouts(user_id, COALESCE(device_id, '')) WHERE selected = 1;
CREATE TRIGGER detach_device_touch_layouts BEFORE DELETE ON devices
BEGIN
 UPDATE user_touch_layouts SET selected = 0, rev = rev + 1, updated_at = unixepoch()
 WHERE device_id = OLD.id;
END;
PRAGMA user_version = 5;
`

var ErrAccountTemplateLimit = errors.New("account template limit reached")

type TemplateMutation struct {
	ID      string `json:"id"`
	SyncRev int64  `json:"sync_rev"`
	Changed bool   `json:"-"`
}

type ForwardTemplatePatch struct {
	ID          string  `json:"id"`
	ExpectedRev *int64  `json:"expected_rev"`
	Device      *string `json:"device_id"`
	Name        *string `json:"name"`
	LocalPort   *int    `json:"local_port"`
	TargetHost  *string `json:"target_host"`
	TargetPort  *int    `json:"target_port"`
}

type forwardTemplate struct {
	device, name, host string
	local, port        int
	rev                int64
}

func templateID(raw string) (string, error) {
	if raw == "" {
		id, err := uuid.NewRandom()
		return id.String(), err
	}
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 || id == uuid.Nil {
		return "", ErrInvalidPreference
	}
	return id.String(), nil
}

func validTemplateName(name string) bool {
	return utf8.RuneCountInString(name) <= 64 && strings.IndexFunc(name, unicode.IsControl) < 0
}

func ownedTemplateDevice(tx *sql.Tx, user, device string) (string, error) {
	var name string
	err := tx.QueryRow("SELECT name FROM devices WHERE user_id = ? AND id = ?", user, device).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return name, err
}

func saveTemplateMutation(tx *sql.Tx, id string, audit AuditLog, changed bool) (TemplateMutation, error) {
	result := TemplateMutation{ID: id, Changed: changed}
	if changed {
		if err := insertAuditLog(tx, audit); err != nil {
			return result, err
		}
	}
	rev, err := accountRevision(tx, audit.UserID, changed)
	if err != nil {
		return result, err
	}
	result.SyncRev = rev
	return result, tx.Commit()
}

func (s *Store) SaveForwardTemplate(ctx context.Context, id string, patch ForwardTemplatePatch, audit AuditLog) (TemplateMutation, error) {
	var result TemplateMutation
	create := id == ""
	if create {
		id = patch.ID
		if patch.Device == nil || patch.LocalPort == nil || patch.TargetPort == nil || patch.ExpectedRev != nil {
			return result, ErrInvalidPreference
		}
	} else if patch.ID != "" || patch.Device != nil {
		return result, ErrInvalidPreference
	}
	id, err := templateID(id)
	if err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var before forwardTemplate
	var owner string
	err = tx.QueryRow(`SELECT user_id,device_id,name,target_host,local_port,target_port,rev
		FROM user_port_forward_rules WHERE id=?`, id).Scan(&owner, &before.device, &before.name, &before.host, &before.local, &before.port, &before.rev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	exists := err == nil
	if !create && (!exists || owner != audit.UserID) {
		return result, ErrNotFound
	}
	if create && exists {
		if owner != audit.UserID {
			return result, ErrConflict
		}
		return saveTemplateMutation(tx, id, audit, false)
	}
	if patch.ExpectedRev != nil && *patch.ExpectedRev != before.rev {
		return result, ErrConflict
	}
	next := before
	if patch.Device != nil {
		next.device = *patch.Device
	}
	if patch.Name != nil {
		next.name = strings.TrimSpace(*patch.Name)
	}
	if patch.LocalPort != nil {
		next.local = *patch.LocalPort
	}
	if patch.TargetPort != nil {
		next.port = *patch.TargetPort
	}
	if patch.TargetHost != nil {
		next.host, err = portforward.CanonicalTargetHost(*patch.TargetHost)
		if err != nil {
			return result, ErrInvalidPreference
		}
	}
	if next.device == "" || next.local < 1 || next.local > 65535 || next.port < 1 || next.port > 65535 || !validTemplateName(next.name) {
		return result, ErrInvalidPreference
	}
	audit.DeviceID = next.device
	audit.DeviceName, err = ownedTemplateDevice(tx, audit.UserID, next.device)
	if err != nil {
		return result, err
	}
	now := time.Now().Unix()
	if create {
		var count int
		if err = tx.QueryRow("SELECT count(*) FROM user_port_forward_rules WHERE user_id=?", audit.UserID).Scan(&count); err != nil {
			return result, err
		}
		if count >= 200 {
			return result, ErrAccountTemplateLimit
		}
		_, err = tx.Exec(`INSERT INTO user_port_forward_rules(id,user_id,device_id,name,local_port,target_host,target_port,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, id, audit.UserID, next.device, next.name, next.local, next.host, next.port, now, now)
		audit.Action = "port_forward.template_create"
	} else if before != next {
		_, err = tx.Exec(`UPDATE user_port_forward_rules SET name=?,local_port=?,target_host=?,target_port=?,rev=rev+1,updated_at=?
			WHERE id=? AND user_id=?`, next.name, next.local, next.host, next.port, now, id, audit.UserID)
		audit.Action = "port_forward.template_update"
	}
	if err != nil {
		return result, err
	}
	audit.Detail = id
	return saveTemplateMutation(tx, id, audit, create || before != next)
}

type TouchLayoutPatch struct {
	ID          string          `json:"id"`
	ExpectedRev *int64          `json:"expected_rev"`
	Device      json.RawMessage `json:"device_id"`
	Profile     *int            `json:"profile"`
	Name        *string         `json:"name"`
	Enabled     *bool           `json:"enabled"`
	Selected    *bool           `json:"selected"`
	Layout      json.RawMessage `json:"layout_json"`
	Directions  json.RawMessage `json:"layout_directions"`
}

type touchTemplate struct {
	device            sql.NullString
	profile           int
	name, layout      string
	enabled, selected bool
	rev               int64
}

type touchKey struct {
	Combo string   `json:"combo"`
	X     *float64 `json:"x"`
	Y     *float64 `json:"y"`
	Size  int      `json:"size"`
}
type touchDirection struct {
	Opacity int         `json:"opacity"`
	Keys    *[]touchKey `json:"keys"`
}

func validTouchCombo(combo string) bool {
	if combo == "WASD" {
		return true
	}
	parts := strings.Split(combo, "+")
	if len(parts) > 5 || len(combo) > 32 {
		return false
	}
	for _, part := range parts {
		switch part {
		case "CTRL", "SHIFT", "ALT", "TAB", "ESC", "SPACE", "ENTER", "LEFT", "UP", "RIGHT", "DOWN", "BACKSPACE", "LMB", "RMB", "MMB":
			continue
		}
		if len(part) == 1 && (part[0] >= 'A' && part[0] <= 'Z' || part[0] >= '0' && part[0] <= '9') {
			continue
		}
		if len(part) >= 2 && part[0] == 'F' {
			n, err := strconv.Atoi(part[1:])
			if err == nil && n >= 1 && n <= 12 && part == "F"+strconv.Itoa(n) {
				continue
			}
		}
		return false
	}
	return true
}

func validatedTouchLayout(raw json.RawMessage) (string, error) {
	if len(raw) > 64<<10 {
		return "", ErrInvalidPreference
	}
	var layout map[string]touchDirection
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&layout) != nil || layout == nil || d.Decode(new(any)) != io.EOF {
		return "", ErrInvalidPreference
	}
	for name, dir := range layout {
		if (name != "wide" && name != "tall") || dir.Opacity < 10 || dir.Opacity > 100 || dir.Keys == nil || len(*dir.Keys) > 64 {
			return "", ErrInvalidPreference
		}
		for _, key := range *dir.Keys {
			if key.X == nil || key.Y == nil || *key.X < 0 || *key.X > 1 || *key.Y < 0 || *key.Y > 1 ||
				key.Size < 24 || key.Size > 240 || !validTouchCombo(key.Combo) {
				return "", ErrInvalidPreference
			}
		}
	}
	canonical, err := json.Marshal(layout)
	return string(canonical), err
}

func mergeTouchDirections(current string, raw json.RawMessage) (string, error) {
	if len(raw) > 64<<10 {
		return "", ErrInvalidPreference
	}
	var patch, layout map[string]json.RawMessage
	if json.Unmarshal(raw, &patch) != nil || len(patch) == 0 {
		return "", ErrInvalidPreference
	}
	if err := json.Unmarshal([]byte(current), &layout); err != nil {
		return "", err
	}
	for name, direction := range patch {
		if name != "wide" && name != "tall" {
			return "", ErrInvalidPreference
		}
		if bytes.Equal(direction, []byte("null")) {
			delete(layout, name)
		} else {
			layout[name] = direction
		}
	}
	merged, err := json.Marshal(layout)
	if err != nil {
		return "", err
	}
	return validatedTouchLayout(merged)
}

func (s *Store) SaveTouchLayout(ctx context.Context, id string, patch TouchLayoutPatch, audit AuditLog) (TemplateMutation, error) {
	var result TemplateMutation
	create := id == ""
	if patch.Directions != nil && (create || patch.Layout != nil) {
		return result, ErrInvalidPreference
	}
	if create {
		id = patch.ID
		if patch.Name == nil || patch.Layout == nil || patch.ExpectedRev != nil {
			return result, ErrInvalidPreference
		}
	} else if patch.ID != "" {
		return result, ErrInvalidPreference
	}
	id, err := templateID(id)
	if err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var before touchTemplate
	var owner string
	err = tx.QueryRow(`SELECT user_id,device_id,profile,name,enabled,selected,layout_json,rev
		FROM user_touch_layouts WHERE id=?`, id).Scan(&owner, &before.device, &before.profile, &before.name,
		&before.enabled, &before.selected, &before.layout, &before.rev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	exists := err == nil
	if !create && (!exists || owner != audit.UserID) {
		return result, ErrNotFound
	}
	if create && exists {
		if owner != audit.UserID {
			return result, ErrConflict
		}
		return saveTemplateMutation(tx, id, audit, false)
	}
	if patch.ExpectedRev != nil && *patch.ExpectedRev != before.rev {
		return result, ErrConflict
	}
	next := before
	if patch.Device != nil {
		var device *string
		if json.Unmarshal(patch.Device, &device) != nil || device != nil && *device == "" {
			return result, ErrInvalidPreference
		}
		next.device = sql.NullString{}
		if device != nil {
			next.device = sql.NullString{String: *device, Valid: true}
		}
	}
	if next.device.Valid {
		audit.DeviceID = next.device.String
		audit.DeviceName, err = ownedTemplateDevice(tx, audit.UserID, next.device.String)
		if err != nil {
			return result, err
		}
	}
	if patch.Profile != nil {
		next.profile = *patch.Profile
	}
	if patch.Name != nil {
		next.name = strings.TrimSpace(*patch.Name)
	}
	if patch.Enabled != nil {
		next.enabled = *patch.Enabled
	}
	if patch.Selected != nil {
		next.selected = *patch.Selected
	}
	if next.profile < 0 || next.profile > 2 || next.name == "" || !validTemplateName(next.name) {
		return result, ErrInvalidPreference
	}
	if patch.Layout != nil {
		next.layout, err = validatedTouchLayout(patch.Layout)
		if err != nil {
			return result, err
		}
	}
	if patch.Directions != nil {
		next.layout, err = mergeTouchDirections(before.layout, patch.Directions)
		if err != nil {
			return result, err
		}
	}
	if create {
		var count int
		if err = tx.QueryRow("SELECT count(*) FROM user_touch_layouts WHERE user_id=?", audit.UserID).Scan(&count); err != nil {
			return result, err
		}
		if count >= 50 {
			return result, ErrAccountTemplateLimit
		}
	}
	if !create && before == next {
		return saveTemplateMutation(tx, id, audit, false)
	}
	now := time.Now().Unix()
	if next.selected {
		_, err = tx.Exec(`UPDATE user_touch_layouts SET selected=0,rev=rev+1,updated_at=?
			WHERE user_id=? AND device_id IS ? AND selected=1 AND id<>?`, now, audit.UserID, next.device, id)
		if err != nil {
			return result, err
		}
	}
	if create {
		_, err = tx.Exec(`INSERT INTO user_touch_layouts(id,user_id,device_id,profile,name,enabled,selected,layout_json,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, id, audit.UserID, next.device, next.profile, next.name, next.enabled, next.selected, next.layout, now)
		audit.Action = "touch_layout.create"
	} else {
		_, err = tx.Exec(`UPDATE user_touch_layouts SET device_id=?,profile=?,name=?,enabled=?,selected=?,layout_json=?,rev=rev+1,updated_at=?
			WHERE id=? AND user_id=?`, next.device, next.profile, next.name, next.enabled, next.selected, next.layout, now, id, audit.UserID)
		audit.Action = "touch_layout.update"
	}
	if err != nil {
		return result, err
	}
	audit.Detail = id
	return saveTemplateMutation(tx, id, audit, true)
}

func (s *Store) DeleteAccountTemplate(ctx context.Context, id string, touch bool, expectedRev *int64, audit AuditLog) (TemplateMutation, error) {
	var result TemplateMutation
	id, err := templateID(id)
	if err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	table := "user_port_forward_rules"
	audit.Action = "port_forward.template_delete"
	if touch {
		table, audit.Action = "user_touch_layouts", "touch_layout.delete"
	}
	var device sql.NullString
	var name string
	var revision int64
	err = tx.QueryRow("SELECT device_id,name,rev FROM "+table+" WHERE id=? AND user_id=?", id, audit.UserID).Scan(&device, &name, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if expectedRev != nil && revision != *expectedRev {
		return result, ErrConflict
	}
	if _, err := tx.Exec("DELETE FROM "+table+" WHERE id=? AND user_id=?", id, audit.UserID); err != nil {
		return result, err
	}
	audit.DeviceID, audit.Detail = device.String, name
	if device.Valid {
		audit.DeviceName, err = ownedTemplateDevice(tx, audit.UserID, device.String)
		if err != nil {
			return result, err
		}
	}
	return saveTemplateMutation(tx, id, audit, true)
}
