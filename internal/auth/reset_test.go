package auth_test

import (
	"path/filepath"
	"testing"

	"github.com/guillaume-gambs/aliment/internal/auth"
	"github.com/guillaume-gambs/aliment/internal/db"
)

func TestResetPassword(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`
		INSERT INTO users (id, username, password_hash, role, status) VALUES
			(1, 'admin', 'lost', 'admin', 'active'), (2, 'lea', 'x', 'editor', 'active'), (3, 'new', 'x', 'editor', 'pending');
		INSERT INTO sessions (id, user_id, expires_at) VALUES ('a', 1, '2999-01-01'), ('b', 2, '2999-01-01')`); err != nil {
		t.Fatal(err)
	}

	password, err := auth.ResetPassword(conn, "admin")
	if err != nil {
		t.Fatal(err)
	}
	var hash, sessions string
	if err := conn.QueryRow(`SELECT password_hash, (SELECT group_concat(id) FROM sessions) FROM users WHERE id = 1`).
		Scan(&hash, &sessions); err != nil {
		t.Fatal(err)
	}
	if ok, err := auth.Verify(hash, password); !ok || err != nil {
		t.Errorf("the new password does not work: %v", err)
	}
	if sessions != "b" {
		t.Errorf("sessions left = %q, want only the one of lea", sessions)
	}

	for _, name := range []string{"nobody", "new", ""} {
		if _, err := auth.ResetPassword(conn, name); err == nil {
			t.Errorf("reset accepted for %q", name)
		}
	}
	var untouched int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM users WHERE password_hash = 'x'`).Scan(&untouched); err != nil || untouched != 2 {
		t.Errorf("accounts left untouched = %d, want 2 (%v)", untouched, err)
	}
}
