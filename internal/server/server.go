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
	db           *sql.DB
	staticDir    string
	cookieSecure bool
}

// New builds a Server. cookieSecure should be true in production (behind the
// HAProxy TLS terminator) and false for plain-HTTP local runs.
func New(db *sql.DB, staticDir string, cookieSecure bool) *Server {
	return &Server{db: db, staticDir: staticDir, cookieSecure: cookieSecure}
}

// Handler returns the root http.Handler: /api/* routes plus the static frontend.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/profiles", s.handleProfiles)
	mux.HandleFunc("GET /api/categories", s.handleCategories)
	mux.HandleFunc("GET /api/foods", s.handleFoods)

	// Auth
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)

	// Ratings (write)
	mux.HandleFunc("PUT /api/foods/{id}/rating", s.handlePutRating)

	// Admin
	mux.HandleFunc("POST /api/profiles", s.handleCreateProfile)
	mux.HandleFunc("POST /api/users", s.handleCreateUser)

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

// food keeps the legacy foods.json shape (plus id, needed to target rating
// writes). Rating is an integer 0-5, or the empty string "" when unrated.
type food struct {
	ID       int64  `json:"id"`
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
		SELECT f.id, f.name, c.name, rt.rating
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
		if err := rows.Scan(&f.ID, &f.Name, &f.Category, &rating); err != nil {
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

// decodeJSON decodes the request body into v, writing a 400 and returning false
// on malformed input.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	return true
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("server error: %v", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
