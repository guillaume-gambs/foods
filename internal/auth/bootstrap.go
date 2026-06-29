package auth

import (
	"database/sql"
	"fmt"
)

// EnsureAdmin creates an initial admin user when the users table is empty.
// It returns created=false if a user already exists (no-op on later startups).
func EnsureAdmin(db *sql.DB, username, password string) (created bool, err error) {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	if n > 0 {
		return false, nil
	}
	hash, err := Hash(password)
	if err != nil {
		return false, fmt.Errorf("hash admin password: %w", err)
	}
	if _, err := db.Exec(
		`INSERT INTO users (username, password_hash, role) VALUES (?, ?, 'admin')`,
		username, hash,
	); err != nil {
		return false, fmt.Errorf("insert admin: %w", err)
	}
	return true, nil
}
