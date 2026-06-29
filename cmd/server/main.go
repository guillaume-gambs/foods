// Command server runs the Guillaume Gastronomic Gauge backend: it opens the
// SQLite database, seeds it from the legacy foods.json on first run, and serves
// the read API plus the static frontend.
package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/guillaume-gambs/aliment/internal/auth"
	"github.com/guillaume-gambs/aliment/internal/db"
	"github.com/guillaume-gambs/aliment/internal/seed"
	"github.com/guillaume-gambs/aliment/internal/server"
)

func main() {
	addr := env("ADDR", ":8080")
	dbPath := env("DB_PATH", "data/aliment.db")
	staticDir := env("STATIC_DIR", "html")
	foodsJSON := env("FOODS_JSON", filepath.Join(staticDir, "foods.json"))
	cookieSecure := os.Getenv("COOKIE_SECURE") == "true"

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		log.Fatalf("create data dir: %v", err)
	}

	conn, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	if err := seed.FromFoodsJSON(conn, foodsJSON); err != nil {
		log.Fatalf("seed db: %v", err)
	}
	bootstrapAdmin(conn)

	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(conn, staticDir, cookieSecure).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("listening on %s (db=%s, static=%s)", addr, dbPath, staticDir)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server: %v", err)
	}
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
