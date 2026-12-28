package auth

import (
	"database/sql"
	"fmt"
)

// NewPassword returns a random temporary password of 96 bits.
func NewPassword() (string, error) {
	token, err := NewToken()
	if err != nil {
		return "", err
	}
	return token[:16], nil
}

// ResetPassword gives a random password to an active account, admins included,
// closes its sessions and returns the password. It is the way back in for an admin
// who lost theirs, for whoever has access to the server.
func ResetPassword(db *sql.DB, username string) (string, error) {
	password, err := NewPassword()
	if err != nil {
		return "", err
	}
	hash, err := Hash(password)
	if err != nil {
		return "", err
	}
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`UPDATE users SET password_hash = ? WHERE username = ? AND status = 'active'`, hash, username)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", err
	} else if n == 0 {
		return "", fmt.Errorf("no active account named %q", username)
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE username = ?)`, username); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO event_log (at, category, message) VALUES (datetime('now'), 'admin', ?)`,
		"Mot de passe de "+username+" réinitialisé depuis le serveur"); err != nil {
		return "", err
	}
	return password, tx.Commit()
}
