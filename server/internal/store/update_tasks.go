package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const taskFields = `id, device_id, policy_rev, channel, target_version, target_build_code, asset_name, asset_url,
	asset_sha256, status, error_message, created_at, updated_at, installing_started_at`

type UpdateTask struct {
	ID                string `json:"id"`
	DeviceID          string `json:"device_id"`
	PolicyRevision    int64  `json:"policy_rev"`
	Channel           string `json:"channel"`
	Version           string `json:"target_version"`
	BuildCode         int    `json:"target_build_code"`
	AssetName         string `json:"asset_name"`
	AssetURL          string `json:"asset_url"`
	SHA256            string `json:"asset_sha256"`
	Status            string `json:"status"`
	ErrorMessage      string `json:"error_message"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
	InstallingStarted *int64 `json:"installing_started_at"`
}

func readUpdateTask(row *sql.Row) (*UpdateTask, error) {
	var t UpdateTask
	if err := row.Scan(&t.ID, &t.DeviceID, &t.PolicyRevision, &t.Channel, &t.Version, &t.BuildCode, &t.AssetName,
		&t.AssetURL, &t.SHA256, &t.Status, &t.ErrorMessage, &t.CreatedAt, &t.UpdatedAt, &t.InstallingStarted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &t, nil
}

// expireInstallingTasks records the terminal state and its audit entry in one transaction.
func expireInstallingTasks(tx *sql.Tx, userID, deviceID string, now time.Time) error {
	rows, err := tx.Query(`UPDATE device_update_tasks SET status='timed_out', updated_at=?
		WHERE user_id=? AND (?='' OR device_id=?) AND status='installing' AND installing_started_at <= ?
		RETURNING id, device_id, target_version`, now.Unix(), userID, deviceID, deviceID, now.Add(-10*time.Minute).Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	var expired []UpdateTask
	for rows.Next() {
		var task UpdateTask
		if err := rows.Scan(&task.ID, &task.DeviceID, &task.Version); err != nil {
			return err
		}
		expired = append(expired, task)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, task := range expired {
		if err := insertAuditLog(tx, AuditLog{
			UserID: userID, DeviceID: task.DeviceID, Action: "device.update_task",
			Detail: taskAuditDetail(&task, "timed_out"),
		}); err != nil {
			return err
		}
	}
	return nil
}

// UpdateTarget reads only the target platform and policy. The final insert
// rechecks ownership and revision after the network request completes.
func (s *Store) UpdateTarget(userID, sessionID, deviceID string) (string, DeviceUpdatePolicy, error) {
	var platform string
	var policy DeviceUpdatePolicy
	err := s.readDB().QueryRow(
		"SELECT d.os, d.reported_update_installer, d.update_channel_rev, COALESCE(NULLIF(d.update_channel,''), u.update_channel) "+
			"FROM devices d JOIN users u ON u.id=d.user_id JOIN sessions s ON s.user_id=u.id "+
			"WHERE d.user_id=? AND s.id=? AND d.id=?",
		userID, sessionID, deviceID,
	).Scan(&platform, &policy.Installer, &policy.Revision, &policy.Effective)
	if errors.Is(err, sql.ErrNoRows) {
		return "", policy, ErrNotFound
	}
	return platform, policy, err
}

func (s *Store) CreateUpdateTask(target UpdateTask, audit AuditLog) (*UpdateTask, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var channel, reported string
	var reportedRevision *int64
	var revision int64
	err = tx.QueryRow(`SELECT d.name, d.update_channel_rev, COALESCE(NULLIF(d.update_channel,''), u.update_channel),
		d.reported_update_channel, d.reported_update_channel_rev
		FROM devices d JOIN users u ON d.user_id=u.id WHERE d.id=? AND d.user_id=?`,
		target.DeviceID, audit.UserID).Scan(&audit.DeviceName, &revision, &channel, &reported, &reportedRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if target.Channel != channel || target.PolicyRevision != revision {
		return nil, ErrConflict
	}
	// A confirmed local override prevents this task from ever being claimed.
	// A missing or older receipt can still catch up on the next connection.
	if reportedRevision != nil && *reportedRevision == revision && reported != channel {
		return nil, ErrUpdateChannelMismatch
	}
	checkedAt := time.Now()
	if err := expireInstallingTasks(tx, audit.UserID, target.DeviceID, checkedAt); err != nil {
		return nil, err
	}
	var status string
	err = tx.QueryRow(`SELECT status FROM device_update_tasks WHERE device_id=?
		AND status IN ('pending','downloading','verifying','awaiting_confirmation','installing')`, target.DeviceID).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if status != "" && status != "pending" {
		return nil, ErrConflict
	}
	now := checkedAt.Unix()
	if _, err := tx.Exec(`UPDATE device_update_tasks SET status='canceled', updated_at=?
		WHERE device_id=? AND status='pending'`, now, target.DeviceID); err != nil {
		return nil, err
	}
	task, err := readUpdateTask(tx.QueryRow(`INSERT INTO device_update_tasks
		(user_id,device_id,policy_rev,channel,target_version,target_build_code,asset_name,asset_url,asset_sha256,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?) RETURNING `+taskFields, audit.UserID, target.DeviceID, target.PolicyRevision,
		target.Channel, target.Version, target.BuildCode, target.AssetName, target.AssetURL, target.SHA256, now, now))
	if err != nil {
		return nil, err
	}
	audit.DeviceID = target.DeviceID
	audit.Action, audit.Detail = "device.update_task", taskAuditDetail(task, task.Status)
	if err := insertAuditLog(tx, audit); err != nil {
		return nil, err
	}
	return task, tx.Commit()
}

func (s *Store) LatestUpdateTask(userID, deviceID string) (*UpdateTask, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := expireInstallingTasks(tx, userID, deviceID, time.Now()); err != nil {
		return nil, err
	}
	task, err := readUpdateTask(tx.QueryRow(`SELECT `+taskFields+` FROM device_update_tasks
		WHERE user_id=? AND device_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, userID, deviceID))
	if err != nil {
		return nil, err
	}
	return task, tx.Commit()
}

func (s *Store) CancelUpdateTask(audit AuditLog, id string, endWaiting bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	task, err := readUpdateTask(tx.QueryRow(`UPDATE device_update_tasks SET status='canceled',updated_at=?
		WHERE id=? AND user_id=? AND device_id=? AND (
			(? AND status='awaiting_confirmation') OR
			(NOT ? AND status IN ('pending','downloading','verifying'))
		) RETURNING `+taskFields, time.Now().Unix(), id, audit.UserID, audit.DeviceID, endWaiting, endWaiting))
	if err != nil {
		return err
	}
	if task == nil {
		return ErrConflict
	}
	action := "canceled"
	if endWaiting {
		action = "ended_waiting"
	}
	audit.Action, audit.Detail = "device.update_task", taskAuditDetail(task, action)
	if err := insertAuditLog(tx, audit); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) LocalUpdateTask(userID, sessionID string) (*UpdateTask, error) {
	var device string
	if err := s.readDB().QueryRow(`SELECT COALESCE(update_device_id,'') FROM sessions WHERE user_id=? AND id=?`,
		userID, sessionID).Scan(&device); err != nil || device == "" {
		return nil, ErrForbidden
	}
	return s.LatestUpdateTask(userID, device)
}

type TaskReport struct {
	Status    string `json:"status"`
	Version   string `json:"version"`
	BuildCode int    `json:"build_code"`
	Error     string `json:"error"`
}

func (s *Store) ReportUpdateTask(sessionID, id string, report TaskReport, audit AuditLog) (bool, error) {
	userID := audit.UserID
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var device string
	if err := tx.QueryRow(`SELECT COALESCE(update_device_id,'') FROM sessions WHERE id=? AND user_id=?`,
		sessionID, userID).Scan(&device); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if device == "" {
		return false, ErrForbidden
	}
	task, err := readUpdateTask(tx.QueryRow(`SELECT `+taskFields+` FROM device_update_tasks
		WHERE user_id=? AND id=? AND device_id=?`, userID, id, device))
	if err != nil {
		return false, err
	}
	if task == nil {
		return false, ErrNotFound
	}
	var name, channel, reported string
	var revision int64
	var reportedRevision *int64
	err = tx.QueryRow(`SELECT d.name,d.update_channel_rev,COALESCE(NULLIF(d.update_channel,''), u.update_channel),
		d.reported_update_channel,d.reported_update_channel_rev FROM devices d JOIN users u ON u.id=d.user_id WHERE d.id=?`,
		task.DeviceID).Scan(&name, &revision, &channel, &reported, &reportedRevision)
	if err != nil {
		return false, err
	}
	checkedAt := time.Now()
	expired := false
	now := checkedAt.Unix()
	if task.InstallingStarted != nil && task.Status == "installing" && now-*task.InstallingStarted >= 600 {
		if err := expireInstallingTasks(tx, userID, task.DeviceID, checkedAt); err != nil {
			return false, err
		}
		task.Status = "timed_out"
		expired = true
	}
	if task.Status == "timed_out" || task.Status == "canceled" && report.Status == "succeeded" {
		const action = "device.update_task"
		detail := taskAuditDetail(task, "late_receipt_ignored")
		if report.Status == "succeeded" && task.Version == report.Version && task.BuildCode == report.BuildCode {
			if _, err := tx.Exec(`INSERT INTO audit_logs (user_id,device_id,device_name,source_device,action,remote_ip,detail,created_at)
				SELECT ?,?,?,?,?,?,?,? WHERE NOT EXISTS (
					SELECT 1 FROM audit_logs WHERE user_id=? AND device_id=? AND action=? AND detail=?
				)`, userID, task.DeviceID, name, audit.SourceDevice, action, audit.RemoteIP, detail, now,
				userID, task.DeviceID, action, detail); err != nil {
				return false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return expired, ErrConflict
	}
	if report.Status == "pending" {
		return false, ErrConflict
	}
	switch report.Status {
	case "downloading", "verifying", "awaiting_confirmation", "installing", "satisfied":
		if task.PolicyRevision != revision || task.Channel != channel || reported != channel ||
			reportedRevision == nil || *reportedRevision != revision {
			return false, ErrConflict
		}
	}
	if task.Status == report.Status {
		if report.Status == "downloading" ||
			report.Status == "succeeded" && (task.Version != report.Version || task.BuildCode != report.BuildCode) ||
			report.Status == "satisfied" && !satisfiesUpdateTarget(task, report) {
			return false, ErrConflict
		}
		return false, nil
	}
	if !validTaskReport(task, report) {
		return false, ErrConflict
	}
	if _, err := tx.Exec(`UPDATE device_update_tasks SET status=?, error_message=?, updated_at=?,
		installing_started_at=CASE WHEN ?='installing' THEN ? ELSE installing_started_at END WHERE id=?`,
		report.Status, report.Error, now, report.Status, now, task.ID); err != nil {
		return false, err
	}
	audit.DeviceID, audit.DeviceName = task.DeviceID, name
	audit.Action, audit.Detail = "device.update_task", taskAuditDetail(task, report.Status)
	if err := insertAuditLog(tx, audit); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func taskAuditDetail(task *UpdateTask, status string) string {
	return fmt.Sprintf("%s · %s · %s", task.ID, task.Version, status)
}

// ValidUpdateTag requires a v-prefixed version with all three core fields.
// x/mod also accepts abbreviated versions such as v1 and v1.2.
func ValidUpdateTag(v string) bool {
	core, _, _ := strings.Cut(v, "-")
	core, _, _ = strings.Cut(core, "+")
	return strings.Count(core, ".") == 2 && semver.IsValid(v)
}

func satisfiesUpdateTarget(task *UpdateTask, report TaskReport) bool {
	local, desired := "v"+report.Version, "v"+task.Version
	return ValidUpdateTag(local) && ValidUpdateTag(desired) &&
		semver.Compare(local, desired) >= 0 && report.BuildCode >= task.BuildCode
}

func validTaskReport(task *UpdateTask, report TaskReport) bool {
	switch report.Status {
	case "downloading":
		return task.Status == "pending"
	case "verifying":
		return task.Status == "downloading"
	case "awaiting_confirmation":
		return task.BuildCode > 0 && task.Status == "verifying"
	case "installing":
		return task.Status == "verifying" && task.BuildCode == 0 || task.Status == "awaiting_confirmation" && task.BuildCode > 0
	case "succeeded":
		return (task.Status == "installing" || task.Status == "awaiting_confirmation" && task.BuildCode > 0) &&
			task.Version == report.Version && task.BuildCode == report.BuildCode
	case "satisfied":
		return task.Status == "pending" && satisfiesUpdateTarget(task, report)
	case "timed_out":
		return task.Status == "installing" && task.InstallingStarted != nil && time.Now().Unix()-*task.InstallingStarted >= 600
	case "failed":
		return task.Status == "pending" || task.Status == "downloading" || task.Status == "verifying" ||
			task.Status == "awaiting_confirmation" || task.Status == "installing"
	case "canceled":
		return task.Status == "pending" || task.Status == "downloading" || task.Status == "verifying" || task.Status == "awaiting_confirmation"
	}
	return false
}
