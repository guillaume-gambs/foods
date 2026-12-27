package seed

import (
	"path/filepath"
	"testing"

	"github.com/guillaume-gambs/aliment/internal/db"
)

func TestFromFoodsJSON(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	count := func(query string) (n int) {
		t.Helper()
		if err := conn.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := FromFoodsJSON(conn); err != nil {
		t.Fatal(err)
	}
	foods, ratings := count(`SELECT COUNT(*) FROM foods`), count(`SELECT COUNT(*) FROM ratings`)
	if foods < 300 || ratings == 0 || ratings > foods {
		t.Fatalf("%d foods, %d ratings", foods, ratings)
	}
	// A second start must not bring back what was changed or deleted since.
	if _, err := conn.Exec(`DELETE FROM foods WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := FromFoodsJSON(conn); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT COUNT(*) FROM foods`); n != foods-1 {
		t.Fatalf("%d foods after a second start, want %d", n, foods-1)
	}
}
