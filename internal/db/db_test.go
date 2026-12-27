package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A database created before the status column must open, keep its accounts
// active, and survive a second start.
func TestOpenMigratesOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL, role TEXT NOT NULL DEFAULT 'editor',
			created_at TEXT, last_login_at TEXT);
		CREATE TABLE suggestions (id INTEGER PRIMARY KEY, name TEXT NOT NULL,
			category_id INTEGER, description TEXT, status TEXT NOT NULL DEFAULT 'pending',
			created_at TEXT, reviewed_by INTEGER, reviewed_at TEXT);
		CREATE TABLE profiles (id INTEGER PRIMARY KEY, name TEXT NOT NULL, slug TEXT NOT NULL UNIQUE,
			owner_user_id INTEGER, created_at TEXT);
		CREATE TABLE families (id INTEGER PRIMARY KEY, name TEXT NOT NULL, created_by INTEGER, created_at TEXT);
		CREATE TABLE family_members (family_id INTEGER NOT NULL, profile_id INTEGER NOT NULL,
			PRIMARY KEY (family_id, profile_id));
		CREATE TABLE sessions (id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, created_at TEXT, expires_at TEXT NOT NULL);
		INSERT INTO sessions (id, user_id, expires_at) VALUES ('clear-token', 1, '2999-01-01');
		INSERT INTO users (id, username, password_hash) VALUES (1, 'old', 'x');
		INSERT INTO profiles (id, name, slug, owner_user_id) VALUES (1, 'G', 'guillaume', NULL), (2, 'O', 'old', 1);
		INSERT INTO families (id, name, created_by) VALUES (1, 'A', 1), (2, 'B', NULL);
		INSERT INTO family_members VALUES (1, 1), (1, 2), (2, 1), (2, 2)`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for range 2 {
		conn, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var status string
		if err := conn.QueryRow(`SELECT status FROM users WHERE username = 'old'`).Scan(&status); err != nil || status != "active" {
			t.Fatalf("status = %q, err = %v", status, err)
		}
		var sessions int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 0 {
			t.Fatalf("sessions = %d, err = %v", sessions, err)
		}
		var public, heads string
		if err := conn.QueryRow(`
			SELECT (SELECT group_concat(slug) FROM profiles WHERE is_public),
			       (SELECT group_concat(family_id || ':' || profile_id) FROM
			         (SELECT * FROM family_members WHERE role = 'head' ORDER BY family_id))`).
			Scan(&public, &heads); err != nil || public != "guillaume" || heads != "1:2,2:1" {
			t.Fatalf("public = %q, heads = %q, err = %v", public, heads, err)
		}
		conn.Close()
	}
}

func TestDatabaseFilesArePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil { // as a restored backup may be
		t.Fatal(err)
	}
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", filepath.Base(name), info.Mode().Perm())
		}
	}
}
