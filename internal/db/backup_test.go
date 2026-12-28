package db

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupOfOpenDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live é.db")
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	var out bytes.Buffer
	if err := Backup(path, &out); err == nil || out.Len() > 0 {
		t.Fatalf("a database without accounts was backed up (%d bytes, err=%v)", out.Len(), err)
	}
	// Still in the WAL file: a plain copy of the main file would miss it.
	if _, err := conn.Exec(`INSERT INTO users (username, password_hash) VALUES ('lea', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := Backup(path, &out); err != nil {
		t.Fatal(err)
	}

	restored := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(restored, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	other, err := Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var name string
	if err := other.QueryRow(`SELECT username FROM users`).Scan(&name); err != nil || name != "lea" {
		t.Fatalf("restored user = %q, %v", name, err)
	}
}

func TestMissingDatabaseIsRefused(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.db")
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{missing, empty, dir} {
		if CheckExists(path) == nil {
			t.Errorf("CheckExists(%s) accepted it", path)
		}
		if Backup(path, &bytes.Buffer{}) == nil {
			t.Errorf("Backup(%s) accepted it", path)
		}
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the missing database was created")
	}
}
