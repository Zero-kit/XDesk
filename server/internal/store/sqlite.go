package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrConflict  = errors.New("already exists")
	ErrForbidden = errors.New("forbidden")
)

type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	IsAdmin      bool   `json:"is_admin"`
	CreatedAt    int64  `json:"created_at"`
}

type Session struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	TokenHash  string `json:"-"`
	DeviceName string `json:"device_name"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  int64  `json:"created_at"`
	LastSeenAt int64  `json:"last_seen_at"`
}

// AuditDeviceName uses desktop metadata saved by older clients when the login
// session still has a generic client label.
func (sess Session) AuditDeviceName() string {
	name := strings.TrimSpace(sess.DeviceName)
	switch strings.ToLower(name) {
	case "", "xdesk 桌面客户端", "xdesk 桌面端", "xdesk desktop client", "xdesk desktop":
		host, platform, ok := strings.Cut(strings.TrimSpace(sess.UserAgent), " · ")
		os, arch, structured := strings.Cut(platform, " (")
		if ok && structured && strings.HasSuffix(arch, ")") && strings.TrimSpace(host) != "" {
			switch strings.ToLower(os) {
			case "macos", "darwin", "linux", "windows":
				return strings.TrimSpace(host)
			}
		}
	}
	return name
}

type Device struct {
	ID                 string `json:"id"`
	UserID             string `json:"user_id"`
	Name               string `json:"name"`
	OS                 string `json:"os"`
	GPU                string `json:"gpu"`
	Resolution         string `json:"resolution"`
	RefreshRate        int    `json:"refresh_rate"`
	Codecs             string `json:"codecs"`
	AllowRemoteControl bool   `json:"allow_remote_control"`
	MACAddress         string `json:"mac_address"`
	LANIP              string `json:"lan_ip"`
	Version            string `json:"version"`
	GroupName          string `json:"group_name"`
	Notes              string `json:"notes"`
	LastSeenAt         int64  `json:"last_seen_at"`
	Online             bool   `json:"online"`
	ControllerOnline   bool   `json:"controller_online"`
	ActiveClients      int    `json:"active_clients"`
	CPUPercent         *int   `json:"cpu_percent,omitempty"`
	MemPercent         *int   `json:"mem_percent,omitempty"`
}

type AuditLog struct {
	ID           int64  `json:"id"`
	UserID       string `json:"user_id"`
	DeviceID     string `json:"device_id"`
	DeviceName   string `json:"device_name"`
	SourceDevice string `json:"source_device"`
	Action       string `json:"action"`
	RemoteIP     string `json:"remote_ip"`
	Detail       string `json:"detail"`
	CreatedAt    int64  `json:"created_at"`
}

type Store struct {
	db *sql.DB
}

// Open initializes the SQLite database and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	// Single connection + busy_timeout avoids SQLITE_BUSY under concurrent writes or external backups.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON; PRAGMA temp_store=MEMORY; PRAGMA cache_size=-16000;`); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	is_admin INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL,
	device_name TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS devices (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	os TEXT NOT NULL DEFAULT 'windows',
	gpu TEXT NOT NULL DEFAULT '',
	resolution TEXT NOT NULL DEFAULT '',
	refresh_rate INTEGER NOT NULL DEFAULT 0,
	codecs TEXT NOT NULL DEFAULT '',
	allow_remote_control INTEGER NOT NULL DEFAULT 1,
	mac_address TEXT NOT NULL DEFAULT '',
	lan_ip TEXT NOT NULL DEFAULT '',
	version TEXT NOT NULL DEFAULT '',
	group_name TEXT NOT NULL DEFAULT '',
	notes TEXT NOT NULL DEFAULT '',
	last_seen_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	device_id TEXT NOT NULL DEFAULT '',
	device_name TEXT NOT NULL DEFAULT '',
	source_device TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL,
	remote_ip TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_user_time ON audit_logs(user_id, created_at DESC);

INSERT OR IGNORE INTO settings (key, value) VALUES ('registration_open', 'true');
`
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	if version < 1 {
		if _, err := tx.Exec(`PRAGMA user_version = 1`); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.Exec(updatePolicyMigration); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err := tx.Exec(updateTaskMigration); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.Exec(accountSyncMigration); err != nil {
			return err
		}
	}
	if version < 5 {
		if _, err := tx.Exec(accountTemplateMigration); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) CountUsers() (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM users`).Scan(&count)
	return count, err
}

func (s *Store) CreateUser(u User) error {
	adminInt := 0
	if u.IsAdmin {
		adminInt = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.ID, strings.ToLower(strings.TrimSpace(u.Username)), u.PasswordHash, adminInt, u.CreatedAt,
	)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return ErrConflict
	}
	return err
}

// RegisterUser atomically inserts a new user, promoting only the very first user to admin
// and rejecting subsequent registrations when registration_open is false.
func (s *Store) RegisterUser(u User) (User, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return u, err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM users`).Scan(&count); err != nil {
		return u, err
	}
	if count > 0 {
		var regOpen string
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = 'registration_open'`).Scan(&regOpen)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return u, err
		}
		if errors.Is(err, sql.ErrNoRows) {
			regOpen = "true"
		}
		if regOpen != "true" {
			return u, ErrForbidden
		}
	}

	u.IsAdmin = count == 0
	adminInt := 0
	if u.IsAdmin {
		adminInt = 1
	}
	_, err = tx.Exec(
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.ID, strings.ToLower(strings.TrimSpace(u.Username)), u.PasswordHash, adminInt, u.CreatedAt,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return u, ErrConflict
		}
		return u, err
	}
	if err := tx.Commit(); err != nil {
		return u, err
	}
	return u, nil
}

func (s *Store) GetUserByUsername(username string) (User, error) {
	var u User
	var adminInt int
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, is_admin, created_at FROM users WHERE username = ?`,
		strings.ToLower(strings.TrimSpace(username)),
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &adminInt, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.IsAdmin = adminInt == 1
	return u, err
}

func (s *Store) GetUserByID(id string) (User, error) {
	var u User
	var adminInt int
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, is_admin, created_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &adminInt, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.IsAdmin = adminInt == 1
	return u, err
}

func (s *Store) UpdateUserPassword(userID, passwordHash string) error {
	res, err := s.db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, username, is_admin, created_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]User, 0)
	for rows.Next() {
		var u User
		var adminInt int
		if err := rows.Scan(&u.ID, &u.Username, &adminInt, &u.CreatedAt); err != nil {
			return nil, err
		}
		u.IsAdmin = adminInt == 1
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUser(userID string) error {
	res, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateSession(sess Session) error {
	_, err := s.db.Exec(
		`INSERT INTO sessions (id, user_id, token_hash, device_name, user_agent, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.UserID, sess.TokenHash, sess.DeviceName, sess.UserAgent, sess.CreatedAt, sess.LastSeenAt,
	)
	return err
}

func (s *Store) GetSession(sessionID string) (Session, error) {
	var sess Session
	err := s.db.QueryRow(
		`SELECT id, user_id, token_hash, device_name, user_agent, created_at, last_seen_at FROM sessions WHERE id = ?`,
		sessionID,
	).Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &sess.DeviceName, &sess.UserAgent, &sess.CreatedAt, &sess.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrNotFound
	}
	return sess, err
}

func (s *Store) TouchSession(sessionID string) error {
	_, err := s.db.Exec(`UPDATE sessions SET last_seen_at = ? WHERE id = ?`, time.Now().Unix(), sessionID)
	return err
}

func (s *Store) ListSessions(userID string) ([]Session, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, token_hash, device_name, user_agent, created_at, last_seen_at FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Session, 0)
	for rows.Next() {
		var sess Session
		if err := rows.Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &sess.DeviceName, &sess.UserAgent, &sess.CreatedAt, &sess.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSession(userID, sessionID string) error {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE id = ? AND user_id = ?`, sessionID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUserSessions removes all sessions for userID except keepSessionID (if non-empty).
func (s *Store) DeleteUserSessions(userID, keepSessionID string) error {
	if keepSessionID != "" {
		_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND id != ?`, userID, keepSessionID)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (s *Store) UpsertDevice(d Device) (Device, error) {
	if d.LastSeenAt == 0 {
		d.LastSeenAt = time.Now().Unix()
	}
	allowInt := 0
	if d.AllowRemoteControl {
		allowInt = 1
	}

	result, err := s.db.Exec(`
INSERT INTO devices (id, user_id, name, os, gpu, resolution, refresh_rate, codecs, allow_remote_control, mac_address, lan_ip, version, last_seen_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = CASE WHEN excluded.name != '' THEN excluded.name ELSE devices.name END,
	os = CASE WHEN excluded.os != '' THEN excluded.os ELSE devices.os END,
	gpu = CASE WHEN excluded.gpu != '' THEN excluded.gpu WHEN devices.gpu IN ('Native Host Agent','Hardware NVENC/AMF','VideoToolbox') THEN '' ELSE devices.gpu END,
	resolution = CASE WHEN excluded.resolution != '' THEN excluded.resolution ELSE devices.resolution END,
	refresh_rate = CASE WHEN excluded.refresh_rate > 0 THEN excluded.refresh_rate ELSE devices.refresh_rate END,
	codecs = CASE WHEN excluded.codecs != '' THEN excluded.codecs ELSE devices.codecs END,
	allow_remote_control = excluded.allow_remote_control,
	mac_address = CASE WHEN excluded.mac_address != '' THEN excluded.mac_address ELSE devices.mac_address END,
	lan_ip = CASE WHEN excluded.lan_ip != '' THEN excluded.lan_ip ELSE devices.lan_ip END,
	version = CASE WHEN excluded.version != '' THEN excluded.version ELSE devices.version END,
	last_seen_at = excluded.last_seen_at
WHERE devices.user_id = excluded.user_id
`, d.ID, d.UserID, d.Name, d.OS, d.GPU, d.Resolution, d.RefreshRate, d.Codecs, allowInt, d.MACAddress, d.LANIP, d.Version, d.LastSeenAt)
	if err != nil {
		return d, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return d, err
	}
	if changed == 0 {
		return d, ErrForbidden
	}
	return s.GetDevice(d.UserID, d.ID)
}

func (s *Store) GetDevice(userID, deviceID string) (Device, error) {
	var d Device
	var allowInt int
	err := s.db.QueryRow(
		`SELECT id, user_id, name, os, gpu, resolution, refresh_rate, codecs, allow_remote_control, mac_address, lan_ip, version, group_name, notes, last_seen_at FROM devices WHERE id = ? AND user_id = ?`,
		deviceID, userID,
	).Scan(&d.ID, &d.UserID, &d.Name, &d.OS, &d.GPU, &d.Resolution, &d.RefreshRate, &d.Codecs, &allowInt, &d.MACAddress, &d.LANIP, &d.Version, &d.GroupName, &d.Notes, &d.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.AllowRemoteControl = allowInt == 1
	return d, err
}

func (s *Store) ListDevices(userID string) ([]Device, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, name, os, gpu, resolution, refresh_rate, codecs, allow_remote_control, mac_address, lan_ip, version, group_name, notes, last_seen_at FROM devices WHERE user_id = ? ORDER BY group_name ASC, id ASC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Device, 0)
	for rows.Next() {
		var d Device
		var allowInt int
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.OS, &d.GPU, &d.Resolution, &d.RefreshRate, &d.Codecs, &allowInt, &d.MACAddress, &d.LANIP, &d.Version, &d.GroupName, &d.Notes, &d.LastSeenAt); err != nil {
			return nil, err
		}
		d.AllowRemoteControl = allowInt == 1
		out = append(out, d)
	}
	return out, rows.Err()
}

type DevicePatch struct {
	Name               *string
	AllowRemoteControl *bool
	Resolution         *string
	RefreshRate        *int
	GPU                *string
	Codecs             *string
	GroupName          *string
	Notes              *string
}

func (s *Store) UpdateDevice(userID, deviceID string, patch DevicePatch) (Device, error) {
	trim := func(value *string) *string {
		if value == nil {
			return nil
		}
		normalized := strings.TrimSpace(*value)
		return &normalized
	}
	_, err := s.db.Exec(`UPDATE devices SET
		name = COALESCE(NULLIF(?, ''), name),
		allow_remote_control = COALESCE(?, allow_remote_control),
		resolution = COALESCE(NULLIF(?, ''), resolution),
		refresh_rate = CASE WHEN ? > 0 THEN ? ELSE refresh_rate END,
		gpu = COALESCE(?, gpu), codecs = COALESCE(NULLIF(?, ''), codecs),
		group_name = COALESCE(?, group_name), notes = COALESCE(?, notes)
		WHERE id = ? AND user_id = ?`,
		trim(patch.Name), patch.AllowRemoteControl, patch.Resolution, patch.RefreshRate,
		patch.RefreshRate, patch.GPU, patch.Codecs, trim(patch.GroupName), trim(patch.Notes), deviceID, userID)
	if err != nil {
		return Device{}, err
	}
	return s.GetDevice(userID, deviceID)
}

func (s *Store) TouchDevice(userID, deviceID string, resolution string, refreshRate int, codecs string, lanIP string, version string, allowRemote *bool) error {
	result, err := s.db.Exec(`UPDATE devices SET
		resolution = COALESCE(NULLIF(?, ''), resolution),
		refresh_rate = CASE WHEN ? > 0 THEN ? ELSE refresh_rate END,
		codecs = COALESCE(NULLIF(?, ''), codecs),
		lan_ip = COALESCE(NULLIF(?, ''), lan_ip),
		version = COALESCE(NULLIF(?, ''), version),
		allow_remote_control = COALESCE(?, allow_remote_control),
		last_seen_at = ? WHERE id = ? AND user_id = ?`,
		resolution, refreshRate, refreshRate, codecs, lanIP, strings.TrimSpace(version), allowRemote,
		time.Now().Unix(), deviceID, userID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err == nil && changed == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) TouchDeviceLastSeen(userID, deviceID string) error {
	_, err := s.db.Exec(`UPDATE devices SET last_seen_at = ? WHERE id = ? AND user_id = ?`, time.Now().Unix(), deviceID, userID)
	return err
}

func (s *Store) DeleteDevice(userID, deviceID string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM devices WHERE id = ? AND user_id = ?`, deviceID, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, ErrNotFound
	}
	rev, err := accountRevision(tx, userID, true)
	if err != nil {
		return 0, err
	}
	return rev, tx.Commit()
}

func (s *Store) GetSetting(key, fallback string) (string, error) {
	var val string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return val, nil
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

func (s *Store) AddAuditLog(entry AuditLog) error {
	return insertAuditLog(s.db, entry)
}

func insertAuditLog(db interface {
	Exec(string, ...any) (sql.Result, error)
}, entry AuditLog) error {
	if entry.CreatedAt == 0 {
		entry.CreatedAt = time.Now().Unix()
	}
	_, err := db.Exec(
		`INSERT INTO audit_logs (user_id, device_id, device_name, source_device, action, remote_ip, detail, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.UserID, entry.DeviceID, entry.DeviceName, entry.SourceDevice, entry.Action, entry.RemoteIP, entry.Detail, entry.CreatedAt,
	)
	return err
}

func (s *Store) ListAuditLogs(userID string, limit int) ([]AuditLog, error) {
	return s.AuditPage(userID, limit, 0, 0)
}

func (s *Store) AuditPage(userID string, limit int, beforeTime, beforeID int64) ([]AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(
		`SELECT id, user_id, device_id, device_name, source_device, action, remote_ip, detail, created_at FROM audit_logs WHERE user_id = ? AND (?=0 OR (created_at,id)<(?,?)) ORDER BY created_at DESC, id DESC LIMIT ?`,
		userID, beforeID, beforeTime, beforeID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditLog, 0)
	for rows.Next() {
		var item AuditLog
		if err := rows.Scan(&item.ID, &item.UserID, &item.DeviceID, &item.DeviceName, &item.SourceDevice, &item.Action, &item.RemoteIP, &item.Detail, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

type PrunedSession struct{ UserID, ID string }

// PruneExpiredSessions returns the removed sessions so their live connections can be closed.
func (s *Store) PruneExpiredSessions(maxAgeSec int64) ([]PrunedSession, error) {
	if maxAgeSec <= 0 {
		return nil, nil
	}
	cutoff := time.Now().Unix() - maxAgeSec
	rows, err := s.db.Query(`DELETE FROM sessions WHERE last_seen_at < ? RETURNING user_id, id`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []PrunedSession
	for rows.Next() {
		var session PrunedSession
		if err := rows.Scan(&session.UserID, &session.ID); err != nil {
			return sessions, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// PruneAuditLogs removes audit entries older than maxAgeSec and caps total rows to maxRows.
func (s *Store) PruneAuditLogs(maxAgeSec int64, maxRows int) (int64, error) {
	var total int64
	if maxAgeSec > 0 {
		cutoff := time.Now().Unix() - maxAgeSec
		if res, err := s.db.Exec(`DELETE FROM audit_logs WHERE created_at < ?`, cutoff); err == nil {
			n, _ := res.RowsAffected()
			total += n
		} else {
			return total, err
		}
	}
	if maxRows > 0 {
		res, err := s.db.Exec(`DELETE FROM audit_logs WHERE id NOT IN (SELECT id FROM audit_logs ORDER BY id DESC LIMIT ?)`, maxRows)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}
