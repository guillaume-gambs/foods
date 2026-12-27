package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/guillaume-gambs/aliment/internal/auth"
)

// handleCreateProfile creates a profile, possibly without owner. API only.
func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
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
	s.logEvent(r, logAdmin, "%s a créé le profil %s", u.Username, body.Slug)
	writeJSONStatus(w, http.StatusCreated, profile{ID: id, Name: body.Name, Slug: body.Slug})
}

// handleCreateUser creates an active account, admin or not. API only: it is the
// way to add a second admin.
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	var body struct {
		Username      string `json:"username"`
		Password      string `json:"password"`
		Role          string `json:"role"`
		AdminPassword string `json:"admin_password"` // the caller's
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Username = strings.ToLower(strings.TrimSpace(body.Username))
	if !usernamePattern.MatchString(body.Username) || !validPassword(body.Password) {
		http.Error(w, "invalid username or password", http.StatusBadRequest)
		return
	}
	if body.Role == "" {
		body.Role = "editor"
	}
	if body.Role != "admin" && body.Role != "editor" {
		http.Error(w, "role must be 'admin' or 'editor'", http.StatusBadRequest)
		return
	}

	if !s.confirmPassword(w, r, u, body.AdminPassword) {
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
	s.logEvent(r, logAdmin, "%s a créé le compte %s (%s)", u.Username, body.Username, body.Role)
	writeJSONStatus(w, http.StatusCreated, User{ID: id, Username: body.Username, Role: body.Role})
}
