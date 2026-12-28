package db

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
)

// CheckExists returns an error unless path is a file with some content.
func CheckExists(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no database at %s", path)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("%s is not a database", path)
	}
	return nil
}

// Backup writes a consistent copy of the database at path to w, once checked. The
// database is only read, and may be in use.
func Backup(path string, w io.Writer) error {
	if err := CheckExists(path); err != nil {
		return err
	}
	// MkdirTemp keeps other users out: the copy holds emails and password hashes.
	dir, err := os.MkdirTemp("", "aliment-backup")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	copyPath := filepath.Join(dir, "copy.db")

	if err := withReadOnly(path, func(conn *sql.DB) error {
		_, err := conn.Exec(`VACUUM INTO ?`, copyPath)
		return err
	}); err != nil {
		return fmt.Errorf("copy database: %w", err)
	}
	if err := withReadOnly(copyPath, checkCopy); err != nil {
		return fmt.Errorf("check copy: %w", err)
	}

	file, err := os.Open(copyPath)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(w, file)
	return err
}

func checkCopy(conn *sql.DB) error {
	var result string
	if err := conn.QueryRow(`PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	var users int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		return err
	}
	if users == 0 {
		return errors.New("no account in the database")
	}
	return nil
}

// withReadOnly runs action on the database at path, without applying the schema.
func withReadOnly(path string, action func(*sql.DB) error) error {
	dsn := url.URL{Scheme: "file", Opaque: url.PathEscape(path), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	conn, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return err
	}
	defer conn.Close()
	return action(conn)
}
