package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/guillaume-gambs/aliment/internal/auth"
)

// requireAdmin writes 401/403 and returns nil unless the caller is an admin.
func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) *User {
	u := s.requireUser(w, r)
	if u == nil {
		return nil
	}
	if u.Role != "admin" {
		http.Error(w, "admin role required", http.StatusForbidden)
		return nil
	}
	return u
}

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	var body struct {
		Name          string `json:"name"`
		Slug          string `json:"slug"`
		OwnerUsername string `json:"owner_username"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Name == "" || body.Slug == "" {
		http.Error(w, "name and slug are required", http.StatusBadRequest)
		return
	}

	var ownerID sql.NullInt64
	if body.OwnerUsername != "" {
		err := s.db.QueryRowContext(r.Context(),
			`SELECT id FROM users WHERE username = ?`, body.OwnerUsername).Scan(&ownerID.Int64)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "owner user not found", http.StatusBadRequest)
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		ownerID.Valid = true
	}

	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO profiles (name, slug, owner_user_id) VALUES (?, ?, ?)`,
		body.Name, body.Slug, ownerID)
	if isUniqueViolation(err) {
		http.Error(w, "a profile with this slug already exists", http.StatusConflict)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, profile{ID: id, Name: body.Name, Slug: body.Slug})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Username == "" || body.Password == "" {
		http.Error(w, "username and password are required", http.StatusBadRequest)
		return
	}
	if body.Role == "" {
		body.Role = "editor"
	}
	if body.Role != "admin" && body.Role != "editor" {
		http.Error(w, "role must be 'admin' or 'editor'", http.StatusBadRequest)
		return
	}

	hash, err := auth.Hash(body.Password)
	if err != nil {
		serverError(w, err)
		return
	}
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)`,
		body.Username, hash, body.Role)
	if isUniqueViolation(err) {
		http.Error(w, "a user with this username already exists", http.StatusConflict)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, User{ID: id, Username: body.Username, Role: body.Role})
}
