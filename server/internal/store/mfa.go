package store

import (
	"database/sql"
	"errors"
)

// The secret is sealed by auth.Manager. Recovery entries contain only hashes.
type SecondFactor struct {
	Sealed   string
	LastStep int64
	Recovery string
}

func (s *Store) SecondFactor(uid string) (SecondFactor, error) {
	var f SecondFactor
	err := s.readDB().QueryRow("SELECT sealed,last_step,recovery FROM user_totp WHERE user_id=?", uid).Scan(&f.Sealed, &f.LastStep, &f.Recovery)
	if errors.Is(err, sql.ErrNoRows) {
		return f, nil
	}
	return f, err
}

// Compare the complete previous state so concurrent requests cannot reuse a code.
// Revocation and enrollment changes commit together.
func (s *Store) ChangeFactor(uid, sid, passwordHash string, old, next SecondFactor) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var valid bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM users JOIN sessions ON users.id=sessions.user_id WHERE users.id=? AND sessions.id=? AND users.password_hash=?)", uid, sid, passwordHash).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return ErrForbidden
	}
	if old.Sealed != "" {
		result, err := tx.Exec("DELETE FROM user_totp WHERE user_id=? AND sealed=? AND last_step=? AND recovery=?", uid, old.Sealed, old.LastStep, old.Recovery)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return ErrConflict
		}
	}
	if next.Sealed != "" {
		if _, err = tx.Exec("INSERT INTO user_totp(user_id,sealed,last_step,recovery) VALUES(?,?,?,?)", uid, next.Sealed, next.LastStep, next.Recovery); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("DELETE FROM sessions WHERE user_id=? AND id<>?", uid, sid); err != nil {
		return err
	}
	return tx.Commit()
}

// Commit the login and consume its factor in the same transaction.
func (s *Store) CreateLogin(sess Session, passwordHash string, old, next SecondFactor) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if old.Sealed != "" {
		result, err := tx.Exec("UPDATE user_totp SET last_step=?, recovery=? WHERE user_id=? AND sealed=? AND last_step=? AND recovery=?", next.LastStep, next.Recovery, sess.UserID, old.Sealed, old.LastStep, old.Recovery)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return ErrConflict
		}
	}
	result, err := tx.Exec(`INSERT INTO sessions(id,user_id,token_hash,device_name,user_agent,created_at,last_seen_at)
 SELECT ?,id,?,?,?,?,? FROM users WHERE id=? AND password_hash=? AND COALESCE((SELECT sealed FROM user_totp WHERE user_id=users.id),'')=?`,
		sess.ID, sess.TokenHash, sess.DeviceName, sess.UserAgent, sess.CreatedAt, sess.LastSeenAt, sess.UserID, passwordHash, old.Sealed)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrConflict
	}
	return tx.Commit()
}
