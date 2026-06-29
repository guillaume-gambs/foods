package server

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/guillaume-gambs/aliment/internal/auth"
)

const (
	sessionCookie = "session"
	sessionTTL    = 30 * 24 * time.Hour
	sqlTimeLayout = "2006-01-02 15:04:05" // matches SQLite datetime('now') (UTC)
)

// User is the authenticated principal.
type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// currentUser resolves the session cookie to a user, or nil if unauthenticated
// or the session is missing/expired.
func (s *Server) currentUser(r *http.Request) *User {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	var u User
	err = s.db.QueryRowContext(r.Context(), `
		SELECT u.id, u.username, u.role
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.id = ? AND s.expires_at > datetime('now')`,
		c.Value).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return nil
	}
	return &u
}

// requireUser writes 401 and returns nil when unauthenticated.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) *User {
	u := s.currentUser(r)
	if u == nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
	}
	return u
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	var (
		id   int64
		hash string
		role string
	)
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id, password_hash, role FROM users WHERE username = ?`,
		body.Username).Scan(&id, &hash, &role)
	if errors.Is(err, sql.ErrNoRows) {
		// Generic message: do not reveal whether the username exists.
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if ok, _ := auth.Verify(hash, body.Password); !ok {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}

	token, err := auth.NewToken()
	if err != nil {
		serverError(w, err)
		return
	}
	expires := time.Now().Add(sessionTTL).UTC()
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO sessions (id, user_id, expires_at) VALUES (?, ?, ?)`,
		token, id, expires.Format(sqlTimeLayout)); err != nil {
		serverError(w, err)
		return
	}
	_, _ = s.db.ExecContext(r.Context(),
		`UPDATE users SET last_login_at = datetime('now') WHERE id = ?`, id)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, User{ID: id, Username: body.Username, Role: role})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE id = ?`, c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

// handleMe returns the current user along with the profiles they may edit:
// every profile for an admin, only owned profiles for an editor. The frontend
// uses this to populate the profile selector in the notation view.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}

	var (
		rows *sql.Rows
		err  error
	)
	if u.Role == "admin" {
		rows, err = s.db.QueryContext(r.Context(),
			`SELECT id, name, slug FROM profiles ORDER BY name`)
	} else {
		rows, err = s.db.QueryContext(r.Context(),
			`SELECT id, name, slug FROM profiles WHERE owner_user_id = ? ORDER BY name`, u.ID)
	}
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

	writeJSON(w, struct {
		User
		Profiles []profile `json:"profiles"`
	}{User: *u, Profiles: profiles})
}
