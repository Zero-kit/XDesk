package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const updatePolicyMigration = `
ALTER TABLE users ADD COLUMN update_channel TEXT NOT NULL DEFAULT 'stable' CHECK(update_channel IN ('stable','preview'));
ALTER TABLE sessions ADD COLUMN update_device_id TEXT REFERENCES devices(id) ON DELETE SET NULL;
ALTER TABLE devices ADD COLUMN update_credential_hash TEXT;
ALTER TABLE devices ADD COLUMN update_policy_epoch TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN update_channel TEXT NOT NULL DEFAULT '' CHECK(update_channel IN ('','stable','preview'));
ALTER TABLE devices ADD COLUMN update_channel_locked INTEGER NOT NULL DEFAULT 0 CHECK(update_channel_locked IN (0,1) AND (update_channel != '' OR update_channel_locked = 0));
ALTER TABLE devices ADD COLUMN update_channel_rev INTEGER NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN reported_update_channel TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN reported_update_channel_rev INTEGER;
ALTER TABLE devices ADD COLUMN reported_update_version TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN reported_build_code INTEGER NOT NULL DEFAULT 0;
PRAGMA user_version = 2;
`

var ErrInvalidUpdatePolicy = errors.New("invalid update policy")

func ValidUpdateChannel(channel string) bool {
	return channel == "stable" || channel == "preview"
}

type DeviceUpdatePolicy struct {
	Epoch       string `json:"update_policy_epoch"`
	DeviceID    string `json:"device_id"`
	Channel     string `json:"update_channel"`
	Locked      bool   `json:"update_channel_locked"`
	Revision    int64  `json:"update_channel_rev"`
	Effective   string `json:"effective_update_channel"`
	Reported    string `json:"reported_update_channel"`
	ReportedRev *int64 `json:"reported_update_channel_rev"`
	Version     string `json:"reported_update_version"`
	BuildCode   int    `json:"reported_build_code"`
	Installer   string `json:"reported_update_installer"`
	TaskStatus  string `json:"latest_update_task_status"`
	TaskVersion string `json:"latest_update_task_version"`
}

type UpdatePolicies struct {
	AccountID      string               `json:"account_id"`
	DefaultChannel string               `json:"account_update_channel"`
	LocalDeviceID  string               `json:"local_device_id"`
	Devices        []DeviceUpdatePolicy `json:"devices"`
}

type UpdateReceipt struct {
	Channel   string `json:"channel"`
	Revision  int64  `json:"revision"`
	Version   string `json:"version"`
	BuildCode int    `json:"build_code"`
	Installer string `json:"installer"`
}

func (s *Store) GetUpdatePolicies(userID, sessionID string) (UpdatePolicies, error) {
	result := UpdatePolicies{AccountID: userID, Devices: []DeviceUpdatePolicy{}}
	tx, err := s.db.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`SELECT users.update_channel, COALESCE(sessions.update_device_id, '')
		FROM users JOIN sessions ON sessions.user_id = users.id WHERE users.id = ? AND sessions.id = ?`,
		userID, sessionID).Scan(&result.DefaultChannel, &result.LocalDeviceID)
	if err != nil {
		return result, err
	}
	if err := expireInstallingTasks(tx, userID, "", time.Now()); err != nil {
		return result, err
	}
	rows, err := tx.Query(`SELECT id, update_policy_epoch, update_channel, update_channel_locked, update_channel_rev,
		COALESCE(NULLIF(update_channel, ''), ?), reported_update_channel, reported_update_channel_rev,
		reported_update_version, reported_build_code, reported_update_installer,
		COALESCE((SELECT status FROM device_update_tasks t WHERE t.user_id=devices.user_id AND t.device_id=devices.id ORDER BY created_at DESC, rowid DESC LIMIT 1), ''),
		COALESCE((SELECT target_version FROM device_update_tasks t WHERE t.user_id=devices.user_id AND t.device_id=devices.id ORDER BY created_at DESC, rowid DESC LIMIT 1), '')
		FROM devices WHERE user_id = ? ORDER BY id`, result.DefaultChannel, userID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var device DeviceUpdatePolicy
		if err := rows.Scan(&device.DeviceID, &device.Epoch, &device.Channel, &device.Locked, &device.Revision, &device.Effective,
			&device.Reported, &device.ReportedRev, &device.Version, &device.BuildCode, &device.Installer,
			&device.TaskStatus, &device.TaskVersion); err != nil {
			return result, err
		}
		result.Devices = append(result.Devices, device)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if err := rows.Close(); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func (s *Store) SetDefaultUpdateChannel(channel string, audit AuditLog) (bool, error) {
	if !ValidUpdateChannel(channel) {
		return false, ErrInvalidUpdatePolicy
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var old string
	if err := tx.QueryRow(`SELECT update_channel FROM users WHERE id = ?`, audit.UserID).Scan(&old); err != nil {
		return false, err
	}
	if old == channel {
		return false, nil
	}
	if _, err := tx.Exec(`UPDATE users SET update_channel = ? WHERE id = ?`, channel, audit.UserID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE devices SET update_channel_rev = update_channel_rev + 1
		WHERE user_id = ? AND update_channel = ''`, audit.UserID); err != nil {
		return false, err
	}
	audit.Action = "account.update_channel"
	audit.Detail = fmt.Sprintf("%s → %s", old, channel)
	if err := insertAuditLog(tx, audit); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) SetDeviceUpdatePolicy(channel string, locked bool, audit AuditLog) error {
	if (channel == "" && locked) || (channel != "" && !ValidUpdateChannel(channel)) {
		return ErrInvalidUpdatePolicy
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	var wasLocked bool
	err = tx.QueryRow(`SELECT name, update_channel, update_channel_locked FROM devices WHERE id = ? AND user_id = ?`,
		audit.DeviceID, audit.UserID).Scan(&audit.DeviceName, &old, &wasLocked)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE devices SET update_channel = ?, update_channel_locked = ?, update_channel_rev = update_channel_rev + 1
		WHERE id = ? AND user_id = ?`, channel, locked, audit.DeviceID, audit.UserID); err != nil {
		return err
	}
	audit.Action = "device.update_channel"
	audit.Detail = fmt.Sprintf("%q (locked=%t) → %q (locked=%t)", old, wasLocked, channel, locked)
	if err := insertAuditLog(tx, audit); err != nil {
		return err
	}
	return tx.Commit()
}

// BindUpdateDevice records the device credential at enrollment and requires it
// for every subsequent session binding. A session can bind only one device.
func (s *Store) BindUpdateDevice(userID, sessionID, deviceID, credentialHash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	claimed, err := tx.Exec(`UPDATE devices SET update_credential_hash = ?,
		update_policy_epoch = CASE WHEN update_credential_hash IS NULL THEN lower(hex(randomblob(16))) ELSE update_policy_epoch END
		WHERE id = ? AND user_id = ? AND (update_credential_hash IS NULL OR update_credential_hash = ?)`,
		credentialHash, deviceID, userID, credentialHash)
	if err != nil {
		return err
	}
	if count, err := claimed.RowsAffected(); err != nil || count != 1 {
		if err != nil {
			return err
		}
		return ErrForbidden
	}
	bound, err := tx.Exec(`UPDATE sessions SET update_device_id = ? WHERE id = ? AND user_id = ?
		AND (update_device_id IS NULL OR update_device_id = ?)`, deviceID, sessionID, userID, deviceID)
	if err != nil {
		return err
	}
	if count, err := bound.RowsAffected(); err != nil || count != 1 {
		if err != nil {
			return err
		}
		return ErrForbidden
	}
	return tx.Commit()
}

func (s *Store) ReportUpdatePolicy(userID, sessionID string, receipt UpdateReceipt) (string, bool, error) {
	if !ValidUpdateChannel(receipt.Channel) || receipt.Revision < 0 || receipt.BuildCode < 0 ||
		receipt.Version == "" || len(receipt.Version) > 128 {
		return "", false, ErrInvalidUpdatePolicy
	}
	switch receipt.Installer {
	case "", ".AppImage", ".deb", ".rpm":
	default:
		return "", false, ErrInvalidUpdatePolicy
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	var deviceID string
	var revision int64
	var locked bool
	var channel string
	err = tx.QueryRow(`SELECT devices.id, devices.update_channel_rev, devices.update_channel_locked, devices.update_channel
		FROM sessions JOIN devices ON sessions.update_device_id = devices.id AND sessions.user_id = devices.user_id
		WHERE sessions.id = ? AND sessions.user_id = ?`, sessionID, userID).Scan(&deviceID, &revision, &locked, &channel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrForbidden
	}
	if err != nil {
		return "", false, err
	}
	if revision != receipt.Revision || (locked && channel != receipt.Channel) {
		return "", false, ErrConflict
	}
	result, err := tx.Exec(`UPDATE devices SET reported_update_channel = ?, reported_update_channel_rev = ?,
		reported_update_version = ?, reported_build_code = ?, reported_update_installer = ? WHERE id = ?
		AND (reported_update_channel_rev IS NOT ? OR reported_update_channel != ? OR reported_update_version != ?
		OR reported_build_code != ? OR reported_update_installer != ?)`,
		receipt.Channel, revision, receipt.Version, receipt.BuildCode, receipt.Installer, deviceID,
		revision, receipt.Channel, receipt.Version, receipt.BuildCode, receipt.Installer)
	if err != nil {
		return "", false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", false, err
	}
	return deviceID, count == 1, tx.Commit()
}
