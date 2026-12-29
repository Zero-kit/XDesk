CREATE TABLE users (
	id TEXT PRIMARY KEY,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	is_admin INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	update_channel TEXT NOT NULL DEFAULT 'stable' CHECK(update_channel IN ('stable','preview')),
	sync_rev INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sessions (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL,
	device_name TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	update_device_id TEXT REFERENCES devices(id) ON DELETE SET NULL
);

CREATE TABLE devices (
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
	last_seen_at INTEGER NOT NULL,
	update_credential_hash TEXT,
	update_policy_epoch TEXT NOT NULL DEFAULT '',
	update_channel TEXT NOT NULL DEFAULT '' CHECK(update_channel IN ('','stable','preview')),
	update_channel_locked INTEGER NOT NULL DEFAULT 0 CHECK(update_channel_locked IN (0,1) AND (update_channel != '' OR update_channel_locked = 0)),
	update_channel_rev INTEGER NOT NULL DEFAULT 0,
	reported_update_channel TEXT NOT NULL DEFAULT '',
	reported_update_channel_rev INTEGER,
	reported_update_version TEXT NOT NULL DEFAULT '',
	reported_build_code INTEGER NOT NULL DEFAULT 0,
	reported_update_installer TEXT NOT NULL DEFAULT ''
);

CREATE TABLE settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE audit_logs (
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
CREATE INDEX idx_audit_logs_user_time ON audit_logs(user_id, created_at DESC);

INSERT OR IGNORE INTO settings (key, value) VALUES ('registration_open', 'false');

CREATE TABLE device_update_tasks (
	id TEXT PRIMARY KEY DEFAULT (lower(hex(randomblob(16)))),
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
	policy_rev INTEGER NOT NULL,
	channel TEXT NOT NULL,
	target_version TEXT NOT NULL,
	target_build_code INTEGER NOT NULL DEFAULT 0,
	asset_name TEXT NOT NULL,
	asset_url TEXT NOT NULL,
	asset_sha256 TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	error_message TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	installing_started_at INTEGER
);
CREATE INDEX idx_device_update_tasks_history ON device_update_tasks(user_id, device_id, created_at DESC);
CREATE UNIQUE INDEX idx_device_update_tasks_active ON device_update_tasks(device_id)
	WHERE status IN ('pending','downloading','verifying','awaiting_confirmation','installing');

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
 protocol TEXT NOT NULL DEFAULT 'tcp' CHECK(protocol IN ('tcp', 'udp')),
 rev INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE INDEX user_port_forward_rules_owner ON user_port_forward_rules(user_id, device_id);
CREATE INDEX user_port_forward_rules_device ON user_port_forward_rules(device_id);
CREATE TABLE user_touch_layouts (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 device_id TEXT REFERENCES devices(id) ON DELETE SET NULL, profile INTEGER NOT NULL DEFAULT 0 CHECK(profile BETWEEN 0 AND 2),
 name TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 0, layout_json TEXT NOT NULL,
 rev INTEGER NOT NULL DEFAULT 1, updated_at INTEGER NOT NULL,
	selected INTEGER NOT NULL DEFAULT 0 CHECK(selected IN (0,1))
);
CREATE INDEX user_touch_layouts_owner ON user_touch_layouts(user_id);
CREATE INDEX user_touch_layouts_device ON user_touch_layouts(device_id);

CREATE UNIQUE INDEX user_touch_layouts_selected
ON user_touch_layouts(user_id, COALESCE(device_id, '')) WHERE selected = 1;
CREATE TRIGGER detach_device_touch_layouts BEFORE DELETE ON devices
BEGIN
 UPDATE user_touch_layouts SET selected = 0, rev = rev + 1, updated_at = unixepoch()
 WHERE device_id = OLD.id;
END;

CREATE TABLE user_totp (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 sealed TEXT NOT NULL,
 last_step INTEGER NOT NULL,
 recovery TEXT NOT NULL
);

CREATE TABLE host_grants (
 id TEXT PRIMARY KEY,
 device_id TEXT NOT NULL UNIQUE REFERENCES devices(id) ON DELETE CASCADE
);
CREATE TRIGGER revoke_disabled_host AFTER UPDATE OF allow_remote_control ON devices
 WHEN NEW.allow_remote_control = 0
BEGIN
 DELETE FROM host_grants WHERE device_id = NEW.id;
END;
