// Command server runs the Guillaume Gastronomic Gauge backend: it opens the
// SQLite database, seeds it from the legacy foods.json on first run, and serves
// the read API plus the static frontend.
package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/guillaume-gambs/aliment/internal/db"
	"github.com/guillaume-gambs/aliment/internal/seed"
	"github.com/guillaume-gambs/aliment/internal/server"
)

func main() {
	addr := env("ADDR", ":8080")
	dbPath := env("DB_PATH", "data/aliment.db")
	staticDir := env("STATIC_DIR", "html")
	foodsJSON := env("FOODS_JSON", filepath.Join(staticDir, "foods.json"))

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

	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(conn, staticDir).Handler(),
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
