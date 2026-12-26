CREATE INDEX IF NOT EXISTS idx_devices_owner_group ON devices(user_id, group_name, id);
CREATE INDEX IF NOT EXISTS idx_sessions_owner_seen ON sessions(user_id, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_update_tasks_installing ON device_update_tasks(user_id, installing_started_at)
 WHERE status = 'installing';
