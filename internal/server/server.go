// Package server wires the HTTP handlers: the read API plus the static frontend.
package server

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
)

// Server holds the dependencies shared by the HTTP handlers.
type Server struct {
	db        *sql.DB
	staticDir string
}

// New builds a Server.
func New(db *sql.DB, staticDir string) *Server {
	return &Server{db: db, staticDir: staticDir}
}

// Handler returns the root http.Handler: /api/* routes plus the static frontend.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/profiles", s.handleProfiles)
	mux.HandleFunc("GET /api/categories", s.handleCategories)
	mux.HandleFunc("GET /api/foods", s.handleFoods)
	mux.Handle("/", http.FileServer(http.Dir(s.staticDir)))
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

type profile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, name, slug FROM profiles ORDER BY name`)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	profiles := []profile{}
	for rows.Next() {
		var p profile
		if err := rows.Scan(&p.ID, &p.Name, &p.Slug); err != nil {
			serverError(w, err)
			return
		}
		profiles = append(profiles, p)
	}
	writeJSON(w, profiles)
}

func (s *Server) handleCategories(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT name FROM categories ORDER BY name`)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	categories := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			serverError(w, err)
			return
		}
		categories = append(categories, name)
	}
	writeJSON(w, categories)
}

// food keeps the legacy foods.json shape so the frontend swap is a one-liner.
// Rating is an integer 0-5, or the empty string "" when unrated.
type food struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Rating   any    `json:"rating"`
}

func (s *Server) handleFoods(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("profile")
	if slug == "" {
		slug = "guillaume"
	}

	rows, err := s.db.QueryContext(r.Context(), `
		SELECT f.name, c.name, rt.rating
		FROM foods f
		JOIN categories c ON c.id = f.category_id
		LEFT JOIN ratings rt
		    ON rt.food_id = f.id
		   AND rt.profile_id = (SELECT id FROM profiles WHERE slug = ?)
		ORDER BY c.name, f.name`, slug)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	foods := []food{}
	for rows.Next() {
		var f food
		var rating sql.NullInt64
		if err := rows.Scan(&f.Name, &f.Category, &rating); err != nil {
			serverError(w, err)
			return
		}
		if rating.Valid {
			f.Rating = rating.Int64
		} else {
			f.Rating = ""
		}
		foods = append(foods, f)
	}
	writeJSON(w, foods)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("encode json: %v", err)
	}
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("server error: %v", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
