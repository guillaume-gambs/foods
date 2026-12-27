package auth_test

import (
	"path/filepath"
	"testing"

	"github.com/guillaume-gambs/aliment/internal/auth"
	"github.com/guillaume-gambs/aliment/internal/db"
)

func TestEnsureProfileOwner(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`
		INSERT INTO users (id, username, password_hash, role) VALUES (1, 'admin', 'x', 'admin'), (2, 'fanny', 'x', 'editor');
		INSERT INTO profiles (id, name, slug, owner_user_id) VALUES (1, 'Guillaume', 'guillaume', NULL), (2, 'Fanny', 'fanny', 2);
		INSERT INTO categories (id, name) VALUES (1, 'Fruit');
		INSERT INTO foods (id, name, category_id) VALUES (1, 'Pomme', 1);
		INSERT INTO ratings (profile_id, food_id, rating, updated_by) VALUES (1, 1, 5, 1), (2, 1, 4, 2);
		INSERT INTO rating_history (profile_id, food_id, new_rating, changed_by) VALUES (1, 1, 5, 1), (2, 1, 3, 1), (2, 1, 4, 2);
		INSERT INTO families (id, name, created_by) VALUES (1, 'A', 1), (2, 'B', 2)`); err != nil {
		t.Fatal(err)
	}

	for i, want := range []string{"guillaume", ""} { // the second start changes nothing
		username, err := auth.EnsureProfileOwner(conn, "guillaume")
		if err != nil || username != want {
			t.Fatalf("run %d: username = %q, err = %v", i, username, err)
		}
	}
	for query, want := range map[string]int{
		`SELECT owner_user_id FROM profiles WHERE id = 1`:                             3,
		`SELECT updated_by FROM ratings WHERE profile_id = 1`:                         3,
		`SELECT changed_by FROM rating_history WHERE profile_id = 1`:                  3,
		`SELECT created_by FROM families WHERE id = 1`:                                3,
		`SELECT created_by FROM families WHERE id = 2`:                                2,
		`SELECT COUNT(*) FROM rating_history WHERE profile_id = 2 AND changed_by = 1`: 1, // someone else's profile: untouched
		`SELECT COUNT(*) FROM users WHERE username = 'guillaume' AND role = 'editor'`: 1,
	} {
		var got int
		if err := conn.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %d (%v), want %d", query, got, err, want)
		}
	}
}

func TestEnsureProfileOwnerWhenTheNameIsTaken(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`
		INSERT INTO users (id, username, password_hash, role) VALUES (1, 'guillaume', 'x', 'admin');
		INSERT INTO profiles (id, name, slug) VALUES (1, 'Guillaume', 'guillaume')`); err != nil {
		t.Fatal(err)
	}
	if username, err := auth.EnsureProfileOwner(conn, "guillaume"); err != nil || username != "guillaume-2" {
		t.Fatalf("username = %q, err = %v", username, err)
	}
}
