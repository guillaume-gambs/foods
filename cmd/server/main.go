// Command server runs the Guillaume Gastronomic Gauge backend: it opens the
// SQLite database, seeds it from the legacy foods.json on first run, and serves
// the API plus the static frontend. "server backup" writes a copy of the database
// to the standard output, and "server reset-password <username>" gives an account a
// new password. Both work while the server runs.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/guillaume-gambs/aliment/internal/auth"
	"github.com/guillaume-gambs/aliment/internal/db"
	"github.com/guillaume-gambs/aliment/internal/seed"
	"github.com/guillaume-gambs/aliment/internal/server"
)

func main() {
	switch {
	case len(os.Args) == 1:
		serve()
	case len(os.Args) == 2 && os.Args[1] == "backup":
		if err := db.Backup(databasePath(), os.Stdout); err != nil {
			log.Fatalf("backup: %v", err)
		}
	case len(os.Args) == 3 && os.Args[1] == "reset-password":
		resetPassword(os.Args[2])
	default:
		log.Fatal("usage: server [backup | reset-password <username>]")
	}
}

// resetPassword prints a new password for the account.
func resetPassword(username string) {
	if err := db.CheckExists(databasePath()); err != nil {
		log.Fatal(err)
	}
	conn, err := db.Open(databasePath())
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	password, err := auth.ResetPassword(conn, username)
	if err != nil {
		log.Fatalf("reset password: %v", err)
	}
	fmt.Println(password)
}

func databasePath() string { return env("DB_PATH", "data/aliment.db") }

func serve() {
	addr := env("ADDR", ":8080")
	dbPath := databasePath()
	staticDir := env("STATIC_DIR", "html")
	cookieSecure := os.Getenv("COOKIE_SECURE") == "true"
	trustProxy := os.Getenv("TRUST_PROXY") == "true"

	// A wrong path or an unmounted volume must not pass for a new, empty site.
	if os.Getenv("INIT_DB") != "true" {
		if err := db.CheckExists(dbPath); err != nil {
			log.Fatalf("%v: check DB_PATH and the volume, or set INIT_DB=true to create a new database", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		log.Fatalf("create data dir: %v", err)
	}

	conn, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	if err := seed.FromFoodsJSON(conn); err != nil {
		log.Fatalf("seed db: %v", err)
	}
	bootstrapAdmin(conn)
	if username, err := auth.EnsureProfileOwner(conn, seed.GuillaumeSlug); err != nil {
		log.Fatalf("bootstrap profile owner: %v", err)
	} else if username != "" {
		log.Printf("created user %q: set its password from the admin panel", username)
	}

	app := server.New(conn, staticDir, cookieSecure, trustProxy)
	// After the bootstrap, whose messages may hold the generated admin password.
	log.SetOutput(io.MultiWriter(os.Stderr, app.LogWriter()))

	srv := &http.Server{
		Addr:              addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-stop.Done()
		// Less than the 10 seconds Docker waits before killing the process.
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	log.Printf("listening on %s (db=%s, static=%s)", addr, dbPath, staticDir)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server: %v", err)
	}
	<-stopped
	app.Close()
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// bootstrapAdmin creates the first admin user on an empty database. The password
// comes from ADMIN_PASSWORD; if unset, a random one is generated and logged once
// so there is no insecure default.
func bootstrapAdmin(conn *sql.DB) {
	username := env("ADMIN_USERNAME", "admin")
	password := os.Getenv("ADMIN_PASSWORD")
	generated := false
	if password == "" {
		b := make([]byte, 12)
		if _, err := rand.Read(b); err != nil {
			log.Fatalf("generate admin password: %v", err)
		}
		password = base64.RawURLEncoding.EncodeToString(b)
		generated = true
	}
	created, err := auth.EnsureAdmin(conn, username, password)
	if err != nil {
		log.Fatalf("bootstrap admin: %v", err)
	}
	if created && generated {
		log.Printf("bootstrapped admin user %q with generated password: %s", username, password)
		log.Printf("set ADMIN_PASSWORD to control this; change it after first login")
	} else if created {
		log.Printf("bootstrapped admin user %q from ADMIN_PASSWORD", username)
	}
}
