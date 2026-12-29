package store

import "database/sql"

func (s *Store) auditedAdminMutation(audit AuditLog, mutate func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := mutate(tx); err != nil {
		return err
	}
	if err := insertAuditLog(tx, audit); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AdminCreateUser(user User, audit AuditLog) error {
	return s.auditedAdminMutation(audit, func(tx *sql.Tx) error {
		return createUser(tx, user)
	})
}

func (s *Store) AdminResetPassword(userID, passwordHash string, audit AuditLog) error {
	return s.auditedAdminMutation(audit, func(tx *sql.Tx) error {
		if err := updateUserPassword(tx, userID, passwordHash); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	})
}

func (s *Store) AdminDeleteUser(userID string, audit AuditLog) error {
	return s.auditedAdminMutation(audit, func(tx *sql.Tx) error {
		return deleteUser(tx, userID)
	})
}

func (s *Store) AdminSetSettings(changes map[string]string, audit AuditLog) error {
	if len(changes) == 0 {
		return nil
	}
	return s.auditedAdminMutation(audit, func(tx *sql.Tx) error {
		return setSettings(tx, changes)
	})
}
