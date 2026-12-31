package store

import "database/sql"

// The database holds only the non-secret grant identity. Device removal or
// disabling remote control invalidates it in the same transaction.
func (s *Store) EnsureHostGrant(user, device, id string) (string, error) {
	var grant string
	err := s.db.QueryRow(`INSERT INTO host_grants(id,device_id)
		SELECT ?, id FROM devices WHERE id=? AND user_id=? AND allow_remote_control=1
		ON CONFLICT(device_id) DO UPDATE SET device_id=excluded.device_id
		RETURNING id`, id, device, user).Scan(&grant)
	if err == sql.ErrNoRows {
		err = ErrForbidden
	}
	return grant, err
}

func (s *Store) HostGrantActive(user, device, id string) bool {
	var active bool
	err := s.readDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM host_grants g
		JOIN devices d ON d.id=g.device_id WHERE g.id=? AND g.device_id=? AND d.user_id=?
		AND d.allow_remote_control=1)`, id, device, user).Scan(&active)
	return err == nil && active
}

// A TURN username carries a signed session ID, not the device credential.
func (s *Store) HostGrantSessionActive(id string) bool {
	var active bool
	err := s.readDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM host_grants g
		JOIN devices d ON d.id=g.device_id WHERE g.id=? AND d.allow_remote_control=1)`, id).Scan(&active)
	return err == nil && active
}

// A host may refresh its own metadata. Never create a deleted device or
// overwrite account-controlled permissions, including on a concurrent revoke.
func (s *Store) ReportHostDevice(d Device, grant string) (Device, error) {
	result, err := s.db.Exec(`UPDATE devices SET
		name=COALESCE(NULLIF(?,''),name), os=COALESCE(NULLIF(?,''),os),
		gpu=COALESCE(NULLIF(?,''),gpu), resolution=COALESCE(NULLIF(?,''),resolution),
		refresh_rate=CASE WHEN ?>0 THEN ? ELSE refresh_rate END,
		codecs=CASE WHEN ? THEN ? ELSE codecs END, mac_address=COALESCE(NULLIF(?,''),mac_address),
		lan_ip=COALESCE(NULLIF(?,''),lan_ip), version=COALESCE(NULLIF(?,''),version), last_seen_at=unixepoch()
		WHERE id=? AND user_id=? AND allow_remote_control=1
		AND EXISTS(SELECT 1 FROM host_grants WHERE device_id=devices.id AND id=?)`,
		d.Name, d.OS, d.GPU, d.Resolution, d.RefreshRate, d.RefreshRate, d.CodecsReported, d.Codecs,
		d.MACAddress, d.LANIP, d.Version, d.ID, d.UserID, grant)
	if err != nil {
		return Device{}, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return Device{}, ErrForbidden
	}
	return s.GetDevice(d.UserID, d.ID)
}

// Retiring a sharing session must not disable a newer grant for the same row.
func (s *Store) RetireHostGrant(user, device, id string) error {
	result, err := s.db.Exec(`UPDATE devices SET allow_remote_control=0 WHERE user_id=? AND id=?
    AND EXISTS(SELECT 1 FROM host_grants WHERE device_id=devices.id AND id=?)`, user, device, id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrForbidden
	}
	return nil
}
