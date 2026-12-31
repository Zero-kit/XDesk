package store

import (
	"database/sql"
	"errors"
	"net/url"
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

type Device struct {
	ID                 string `json:"id"`
	UserID             string `json:"user_id"`
	Name               string `json:"name"`
	OS                 string `json:"os"`
	GPU                string `json:"gpu"`
	Resolution         string `json:"resolution"`
	RefreshRate        int    `json:"refresh_rate"`
	Codecs             string `json:"codecs"`
	CodecsReported     bool   `json:"-"` // Registration can explicitly clear prior encoder observations.
	AllowRemoteControl bool   `json:"allow_remote_control"`
	MACAddress         string `json:"mac_address"`
	LANIP              string `json:"lan_ip"`
	Version            string `json:"version"`
	GroupName          string `json:"group_name"`
	Notes              string `json:"notes"`
	LastSeenAt         int64  `json:"last_seen_at"`
	Online             bool   `json:"online"`
	PrivacyActive      bool   `json:"privacy_active"`
	FilesAvailable     *bool  `json:"files_available,omitempty"`
	TerminalAvailable  *bool  `json:"terminal_available,omitempty"`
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
	db      *sql.DB
	readers *sql.DB
}

// Open initializes, upgrades, or opens the SQLite database.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, err
		}
	}
	dsn := dbPath
	if dbPath != ":memory:" {
		absolute, err := filepath.Abs(dbPath)
		if err != nil {
			return nil, err
		}
		path := filepath.ToSlash(absolute)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		dsn = (&url.URL{Scheme: "file", Path: path}).String()
	}
	params := url.Values{"_pragma": {
		"busy_timeout(5000)", "foreign_keys(1)", "synchronous(NORMAL)", "temp_store(MEMORY)", "cache_size(-16000)",
	}}
	db, err := sql.Open("sqlite", dsn+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	// Single connection + busy_timeout avoids SQLITE_BUSY under concurrent writes or external backups.
	db.SetMaxOpenConns(1)
	var journal string
	if err := db.QueryRow(`PRAGMA journal_mode=WAL`).Scan(&journal); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.initialize(); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Keep mutations serialized. WAL permits independent read-only
	// statements to see committed data while a write transaction is open.
	if dbPath != ":memory:" && strings.EqualFold(journal, "wal") {
		readParams := url.Values{
			"mode":    {"ro"},
			"_pragma": {"query_only(1)", "busy_timeout(5000)", "cache_size(-4000)"},
		}
		readers, err := sql.Open("sqlite", dsn+"?"+readParams.Encode())
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		readers.SetMaxOpenConns(4)
		readers.SetMaxIdleConns(2)
		if err := readers.Ping(); err != nil {
			// Keep the working writer path on filesystems that cannot
			// support a separate read-only WAL connection.
			_ = readers.Close()
		} else {
			s.readers = readers
		}
	}
	return s, nil
}

func (s *Store) Close() error {
	if s.readers != nil {
		return errors.Join(s.readers.Close(), s.db.Close())
	}
	return s.db.Close()
}

func (s *Store) readDB() *sql.DB {
	if s.readers != nil {
		return s.readers
	}
	return s.db
}

func (s *Store) CountUsers() (int, error) {
	var count int
	err := s.readDB().QueryRow(`SELECT COUNT(1) FROM users`).Scan(&count)
	return count, err
}

func (s *Store) CreateUser(u User) error {
	return createUser(s.db, u)
}

func createUser(db mutationExecutor, u User) error {
	adminInt := 0
	if u.IsAdmin {
		adminInt = 1
	}
	_, err := db.Exec(
		`INSERT INTO users (id, username, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.ID, strings.ToLower(strings.TrimSpace(u.Username)), u.PasswordHash, adminInt, u.CreatedAt,
	)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return ErrConflict
	}
	return err
}

// Registration and first-admin initialization are disjoint operations.
// Recheck inside the transaction after the HTTP handler's password hashing.
func (s *Store) RegisterUser(u User, initialize bool) (User, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return u, err
	}
	defer tx.Rollback()
	var empty, open bool
	if err = tx.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM users),
      EXISTS(SELECT 1 FROM settings WHERE key='registration_open' AND value='true')`).Scan(&empty, &open); err != nil {
		return u, err
	}
	if initialize != empty || (!initialize && !open) {
		return u, ErrForbidden
	}
	u.IsAdmin = initialize
	if err = createUser(tx, u); err != nil {
		return u, err
	}
	if err = tx.Commit(); err != nil {
		return u, err
	}
	return u, nil
}

func (s *Store) GetUserByUsername(username string) (User, error) {
	var u User
	var adminInt int
	err := s.readDB().QueryRow(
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
	err := s.readDB().QueryRow(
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
	return updateUserPassword(s.db, userID, passwordHash)
}

func updateUserPassword(db mutationExecutor, userID, passwordHash string) error {
	res, err := db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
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
	rows, err := s.readDB().Query(`SELECT id, username, is_admin, created_at FROM users ORDER BY created_at ASC`)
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
	return deleteUser(s.db, userID)
}

func deleteUser(db mutationExecutor, userID string) error {
	res, err := db.Exec(`DELETE FROM users WHERE id = ?`, userID)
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
	err := s.readDB().QueryRow(
		`SELECT id, user_id, token_hash, device_name, user_agent, created_at, last_seen_at FROM sessions WHERE id = ?`,
		sessionID,
	).Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &sess.DeviceName, &sess.UserAgent, &sess.CreatedAt, &sess.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrNotFound
	}
	return sess, err
}

func (s *Store) SessionExists(sessionID string) bool {
	var active bool
	err := s.readDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE id = ?)`, sessionID).Scan(&active)
	return err == nil && active
}

func (s *Store) TouchSession(sessionID string) error {
	_, err := s.db.Exec(`UPDATE sessions SET last_seen_at = ? WHERE id = ?`, time.Now().Unix(), sessionID)
	return err
}

const listSessionsSQL = `SELECT id, user_id, token_hash, device_name, user_agent, created_at, last_seen_at FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC`

func (s *Store) ListSessions(userID string) ([]Session, error) {
	rows, err := s.readDB().Query(listSessionsSQL, userID)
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
	gpu = CASE WHEN excluded.gpu != '' THEN excluded.gpu ELSE devices.gpu END,
	resolution = CASE WHEN excluded.resolution != '' THEN excluded.resolution ELSE devices.resolution END,
	refresh_rate = CASE WHEN excluded.refresh_rate > 0 THEN excluded.refresh_rate ELSE devices.refresh_rate END,
	codecs = CASE WHEN ? OR excluded.codecs != '' THEN excluded.codecs ELSE devices.codecs END,
	allow_remote_control = excluded.allow_remote_control,
	mac_address = CASE WHEN excluded.mac_address != '' THEN excluded.mac_address ELSE devices.mac_address END,
	lan_ip = CASE WHEN excluded.lan_ip != '' THEN excluded.lan_ip ELSE devices.lan_ip END,
	version = CASE WHEN excluded.version != '' THEN excluded.version ELSE devices.version END,
	last_seen_at = excluded.last_seen_at
WHERE devices.user_id = excluded.user_id
`, d.ID, d.UserID, d.Name, d.OS, d.GPU, d.Resolution, d.RefreshRate, d.Codecs, allowInt, d.MACAddress, d.LANIP, d.Version, d.LastSeenAt, d.CodecsReported)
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
	err := s.readDB().QueryRow(
		`SELECT id, user_id, name, os, gpu, resolution, refresh_rate, codecs, allow_remote_control, mac_address, lan_ip, version, group_name, notes, last_seen_at FROM devices WHERE id = ? AND user_id = ?`,
		deviceID, userID,
	).Scan(&d.ID, &d.UserID, &d.Name, &d.OS, &d.GPU, &d.Resolution, &d.RefreshRate, &d.Codecs, &allowInt, &d.MACAddress, &d.LANIP, &d.Version, &d.GroupName, &d.Notes, &d.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.AllowRemoteControl = allowInt == 1
	return d, err
}

const listDevicesSQL = `SELECT id, user_id, name, os, gpu, resolution, refresh_rate, codecs, allow_remote_control, mac_address, lan_ip, version, group_name, notes, last_seen_at FROM devices WHERE user_id = ? ORDER BY group_name ASC, id ASC`

func (s *Store) ListDevices(userID string) ([]Device, error) {
	rows, err := s.readDB().Query(listDevicesSQL, userID)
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

const touchDeviceSQL = `UPDATE devices SET
		resolution = COALESCE(NULLIF(?1, ''), resolution),
		refresh_rate = CASE WHEN ?2 > 0 THEN ?2 ELSE refresh_rate END,
		codecs = COALESCE(?3, codecs),
		lan_ip = COALESCE(NULLIF(?4, ''), lan_ip),
		version = COALESCE(NULLIF(?5, ''), version),
		allow_remote_control = COALESCE(?6, allow_remote_control),
		last_seen_at = ?7 WHERE id = ?8 AND user_id = ?9`

func (s *Store) TouchDevice(userID, deviceID string, resolution string, refreshRate int, codecs *string, lanIP string, version string, allowRemote *bool) error {
	result, err := s.db.Exec(touchDeviceSQL,
		resolution, refreshRate, codecs, lanIP, strings.TrimSpace(version), allowRemote,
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

const deviceHeartbeatSQL = touchDeviceSQL + ` AND (
		last_seen_at <= ?10 OR last_seen_at > ?7 OR
		(NULLIF(?1, '') IS NOT NULL AND resolution IS NOT ?1) OR
		(?2 > 0 AND refresh_rate IS NOT ?2) OR
		(?3 IS NOT NULL AND codecs IS NOT ?3) OR
		(NULLIF(?4, '') IS NOT NULL AND lan_ip IS NOT ?4) OR
		(NULLIF(?5, '') IS NOT NULL AND version IS NOT ?5)
	)`

// TouchDeviceHeartbeat periodically persists last-seen, and immediately persists
// changes to reported capabilities. Online presence is tracked by signaling.
func (s *Store) TouchDeviceHeartbeat(userID, deviceID string, resolution string, refreshRate int, codecs *string, lanIP string, version string) error {
	return s.touchDeviceHeartbeat(userID, deviceID, resolution, refreshRate, codecs, lanIP, version, time.Now())
}

func (s *Store) touchDeviceHeartbeat(userID, deviceID string, resolution string, refreshRate int, codecs *string, lanIP string, version string, now time.Time) error {
	// Compare stored values in the UPDATE so concurrent device edits and
	// omitted capabilities cannot be hidden by a per-connection cache.
	_, err := s.db.Exec(deviceHeartbeatSQL,
		resolution, refreshRate, codecs, lanIP, strings.TrimSpace(version), nil,
		now.Unix(), deviceID, userID, now.Add(-time.Minute).Unix())
	return err
}

// RecordLastHeartbeat flushes a coalesced sample without rewinding a newer connection.
func (s *Store) RecordLastHeartbeat(userID, deviceID string, received time.Time) error {
	_, err := s.db.Exec(`UPDATE devices SET last_seen_at = ?1 WHERE id = ?2 AND user_id = ?3 AND last_seen_at < ?1`,
		received.Unix(), deviceID, userID)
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
	err := s.readDB().QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return val, nil
}

// EnsureSetting makes the first nonempty value win across concurrent callers.
func (s *Store) EnsureSetting(key, candidate string) (string, error) {
	var value string
	err := s.db.QueryRow(`INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = COALESCE(NULLIF(settings.value, ''), excluded.value)
		RETURNING value`, key, candidate).Scan(&value)
	return value, err
}

// NetworkSettings reads one consistent snapshot of the admin network form.
// Only these keys may flow into the ICE endpoint.
func (s *Store) NetworkSettings() (map[string]string, error) {
	rows, err := s.readDB().Query(`SELECT key, value FROM settings WHERE key IN (
		'public_host', 'turn_public_port', 'stun_url', 'turn_url', 'turn_user', 'turn_pass'
	)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make(map[string]string, 6)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Store) SetSetting(key, value string) error {
	return s.SetSettings(map[string]string{key: value})
}

// SetSettings commits one validated settings form in a single SQLite statement.
func (s *Store) SetSettings(changes map[string]string) error {
	return setSettings(s.db, changes)
}

func setSettings(db mutationExecutor, changes map[string]string) error {
	if len(changes) == 0 {
		return nil
	}
	args := make([]any, 0, 2*len(changes))
	for key, value := range changes {
		args = append(args, key, value)
	}
	values := strings.Repeat("(?, ?),", len(changes)-1) + "(?, ?)"
	_, err := db.Exec("INSERT INTO settings (key, value) VALUES "+values+
		" ON CONFLICT(key) DO UPDATE SET value = excluded.value", args...)
	return err
}

func (s *Store) AddAuditLog(entry AuditLog) error {
	return insertAuditLog(s.db, entry)
}

type mutationExecutor interface {
	Exec(string, ...any) (sql.Result, error)
}

func insertAuditLog(db mutationExecutor, entry AuditLog) error {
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
	// A nullable cursor expressed as an OR prevents an index seek on
	// created_at and would rescan all prior pages for each "load more".
	const fields = `SELECT id, user_id, device_id, device_name, source_device, action, remote_ip, detail, created_at FROM audit_logs WHERE user_id = ?`
	const order = ` ORDER BY created_at DESC, id DESC LIMIT ?`
	var rows *sql.Rows
	var err error
	if beforeID == 0 {
		rows, err = s.readDB().Query(fields+order, userID, limit)
	} else {
		rows, err = s.readDB().Query(fields+` AND (created_at,id)<(?,?)`+order, userID, beforeTime, beforeID, limit)
	}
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
		res, err := s.db.Exec(`DELETE FROM audit_logs WHERE id <= (SELECT id FROM audit_logs ORDER BY id DESC LIMIT 1 OFFSET ?)`, maxRows)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}
