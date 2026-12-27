package auth

import (
	"database/sql"
	"errors"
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

// EnsureProfileOwner gives the profile named slug its own account when nobody owns
// it, and returns its username: slug, or a numbered variant if it is taken. Admins only manage accounts, so what they did
// for that profile (ratings, history) and the families and suggestions they
// created move to the new account.
//
// The password is random and not returned: an admin sets a usable one with the
// password reset. It does nothing and returns "" when the profile is missing or
// already owned.
func EnsureProfileOwner(db *sql.DB, slug string) (username string, err error) {
	password, err := NewToken()
	if err != nil {
		return "", err
	}
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var profileID int64
	err = tx.QueryRow(`SELECT id FROM profiles WHERE slug = ? AND owner_user_id IS NULL`, slug).Scan(&profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find profile %q: %w", slug, err)
	}
	username = slug
	for n := 2; ; n++ {
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM users WHERE username = ?)`, username).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			break
		}
		username = fmt.Sprintf("%s-%d", slug, n)
	}
	hash, err := Hash(password)
	if err != nil {
		return "", err
	}
	var userID int64
	if err := tx.QueryRow(
		`INSERT INTO users (username, password_hash, role) VALUES (?, ?, 'editor') RETURNING id`,
		username, hash).Scan(&userID); err != nil {
		return "", fmt.Errorf("insert owner of %q: %w", slug, err)
	}

	const admins = `(SELECT id FROM users WHERE role = 'admin')`
	for _, query := range []string{
		`UPDATE profiles SET owner_user_id = ?1 WHERE id = ?2`,
		`UPDATE ratings SET updated_by = ?1 WHERE profile_id = ?2 AND updated_by IN ` + admins,
		`UPDATE rating_history SET changed_by = ?1 WHERE profile_id = ?2 AND changed_by IN ` + admins,
		`UPDATE families SET created_by = ?1 WHERE ?2 = ?2 AND created_by IN ` + admins,
		`UPDATE suggestions SET created_by = ?1 WHERE ?2 = ?2 AND created_by IN ` + admins,
	} {
		if _, err := tx.Exec(query, userID, profileID); err != nil {
			return "", fmt.Errorf("transfer to %q: %w", slug, err)
		}
	}
	return username, tx.Commit()
}
