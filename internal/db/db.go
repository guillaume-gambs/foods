// Package db opens the SQLite database and applies the schema.
package db

import (
	"database/sql"
	"database/sql/driver"
	_ "embed"
	"fmt"
	"os"
	"strings"

	"modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

func init() {
	// SQLite's lower() only knows ASCII letters.
	sqlite.MustRegisterDeterministicScalarFunction("unicode_lower", 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if s, ok := args[0].(string); ok {
				return strings.ToLower(s), nil
			}
			return args[0], nil
		})
}

// Open opens (creating if needed) the SQLite database at path and applies the
// schema. Pragmas are set via the DSN so they apply to every pooled connection.
func Open(path string) (*sql.DB, error) {
	// The file holds emails and password hashes. Done before SQLite opens it, which
	// gives its companion files the same permissions.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open database file: %w", err)
	}
	file.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("protect database file: %w", err)
	}
	dsn := path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if _, err := conn.Exec(schemaSQL); err != nil {
		conn.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	return conn, nil
}

// promoteHeads gives a head to the families that have none: their first member.
const promoteHeads = `
	UPDATE family_members SET role = 'head'
	WHERE status = 'accepted'
	  AND family_id NOT IN (SELECT family_id FROM family_members WHERE role = 'head')
	  AND profile_id = (SELECT MIN(m.profile_id) FROM family_members m
	                    WHERE m.family_id = family_members.family_id AND m.status = 'accepted')`

// migrate adds the columns introduced after a table was first released:
// CREATE TABLE IF NOT EXISTS leaves existing tables untouched. The optional
// statements in then run once, along with the addition of the column.
func migrate(conn *sql.DB) error {
	for _, c := range []struct {
		table, column, definition string
		then                      []string
	}{
		{"users", "status", "TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('pending','active'))", nil},
		{"users", "display_name", "TEXT", nil},
		{"users", "email", "TEXT", nil},
		{"users", "suspended_at", "TEXT", nil},
		{"users", "last_export_at", "TEXT", nil},
		{"suggestions", "category_name", "TEXT", nil},
		{"suggestions", "created_by", "INTEGER REFERENCES users(id) ON DELETE SET NULL", nil},
		// Lists become private, except the one the site was built to show.
		{"profiles", "is_public", "INTEGER NOT NULL DEFAULT 0",
			[]string{`UPDATE profiles SET is_public = 1 WHERE slug = 'guillaume'`}},
		{"family_members", "status", "TEXT NOT NULL DEFAULT 'accepted' CHECK (status IN ('pending','accepted'))", nil},
		{"family_members", "role", "TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('head','member'))",
			[]string{`
				UPDATE family_members SET role = 'head' WHERE EXISTS (
					SELECT 1 FROM families f JOIN profiles p ON p.owner_user_id = f.created_by
					WHERE f.id = family_members.family_id AND p.id = family_members.profile_id)`,
				promoteHeads}},
		{"sessions", "acting_until", "TEXT", nil},
		// Added along with the hashing of tokens: the former ones, stored in clear
		// and present in backups, must not work any more.
		{"sessions", "acting_as", "INTEGER REFERENCES users(id) ON DELETE SET NULL",
			[]string{`DELETE FROM sessions`}},
	} {
		var n int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`,
			c.table, c.column).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		tx, err := conn.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		add := "ALTER TABLE " + c.table + " ADD COLUMN " + c.column + " " + c.definition
		for _, query := range append([]string{add}, c.then...) {
			if _, err := tx.Exec(query); err != nil {
				return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	// Here rather than in schema.sql, which runs before the column is added.
	if _, err := conn.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS users_email ON users(email)`); err != nil {
		return err
	}
	// A request about a deleted family, or a person who is gone, would block new ones.
	if _, err := conn.Exec(`
		DELETE FROM head_requests WHERE status = 'pending' AND NOT EXISTS (
			SELECT 1 FROM family_members m WHERE m.family_id = head_requests.family_id
			AND m.profile_id = head_requests.profile_id AND m.status = 'accepted')`); err != nil {
		return err
	}
	// Log the requests made before account_requests existed; only registered
	// users have a display_name.
	_, err := conn.Exec(`
		INSERT INTO account_requests (username, display_name, status, requested_at)
		SELECT username, display_name, iif(status = 'pending', 'pending', 'accepted'), created_at
		FROM users u WHERE display_name IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM account_requests q WHERE q.username = u.username)`)
	return err
}
