package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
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

	// Set while an admin acts for this user; realID is always who is logged in.
	ImpersonatedBy    string `json:"impersonated_by,omitempty"`
	ImpersonatedUntil string `json:"impersonated_until,omitempty"`
	// Time left, for browsers whose clock is wrong.
	ImpersonatedSeconds int64 `json:"impersonated_seconds,omitempty"`
	realID              int64
}

// sessionUser resolves the session cookie, to nil when there is no valid session.
func (s *Server) sessionUser(r *http.Request) (*User, error) {
	id := sessionID(r)
	if id == "" {
		return nil, nil
	}
	var u User
	var target struct {
		id              sql.NullInt64
		username, until sql.NullString
		seconds         sql.NullInt64
	}
	err := s.db.QueryRowContext(r.Context(), `
		SELECT u.id, u.username, u.role, t.id, t.username, s.acting_until,
		       unixepoch(s.acting_until) - unixepoch('now')
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		LEFT JOIN users t ON t.id = s.acting_as AND s.acting_until > datetime('now') AND u.role = 'admin'
			AND t.role = 'editor' AND t.status = 'active' AND t.suspended_at IS NULL
		WHERE s.id = ? AND s.expires_at > datetime('now') AND u.status = 'active' AND u.suspended_at IS NULL`,
		id).Scan(&u.ID, &u.Username, &u.Role, &target.id, &target.username, &target.until, &target.seconds)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.realID = u.ID
	if target.id.Valid {
		u = User{ID: target.id.Int64, Username: target.username.String, Role: "editor",
			realID: u.ID, ImpersonatedBy: u.Username,
			ImpersonatedUntil: target.until.String, ImpersonatedSeconds: target.seconds.Int64}
	}
	return &u, nil
}

// sessionID returns the database id of the request's session, "" without cookie.
// Only a hash of the token is stored, so reading the database gives no session.
func sessionID(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return ""
	}
	return auth.HashToken(c.Value)
}

// requireUser writes 401 and returns nil when unauthenticated.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) *User {
	u := currentUser(r)
	if u == nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
	}
	return u
}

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

// unknownUserHash is verified when no account matches, so that the response time
// does not tell which usernames and email addresses exist.
var unknownUserHash = sync.OnceValue(func() string {
	hash, err := auth.Hash("")
	if err != nil {
		panic(err)
	}
	return hash
})

// handleLogin accepts the username or the email address in the username field.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	var (
		id        int64
		hash      string
		role      string
		status    string
		suspended bool
	)
	// Every attempt is counted, then refunded on success, so parallel guesses
	// cannot slip through.
	ipKey := "ip:" + s.clientNetwork(r)
	if !s.allow(w, r, s.loginLimit, ipKey) {
		return
	}
	if len(body.Username) > 100 {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	typed := strings.TrimSpace(body.Username)
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id, username, password_hash, role, status, suspended_at IS NOT NULL FROM users
		 WHERE username = ?1 OR username = ?2 OR email = ?2
		 ORDER BY username = ?1 DESC, username = ?2 DESC LIMIT 1`,
		typed, strings.ToLower(typed)).Scan(&id, &body.Username, &hash, &role, &status, &suspended)
	unknown := errors.Is(err, sql.ErrNoRows)
	if err != nil && !unknown {
		serverError(w, err)
		return
	}
	// The username and the email of an account share one counter. Unknown names
	// count too, so the answer does not reveal which exist.
	nameKey := "name:" + strings.ToLower(strings.TrimSpace(body.Username))
	if !s.allow(w, r, s.loginLimit, nameKey) {
		return
	}
	if unknown {
		_, _ = auth.Verify(unknownUserHash(), body.Password)
		// What was typed is not logged: it may be a password in the wrong field.
		s.logEvent(r, logWarning, "Échec de connexion : identifiant inconnu")
		// Generic message: do not reveal whether the username exists.
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	if ok, _ := auth.Verify(hash, body.Password); !ok {
		s.logEvent(r, logWarning, "Échec de connexion pour %s", body.Username)
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}

	s.loginLimit.refund(ipKey)
	s.loginLimit.refund(nameKey)
	if status != "active" {
		// Only reachable with the right password, so this leaks nothing.
		http.Error(w, "account pending approval", http.StatusForbidden)
		return
	}
	if suspended {
		s.logEvent(r, logWarning, "Connexion refusée : compte %s suspendu", body.Username)
		http.Error(w, "account suspended", http.StatusLocked)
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
		auth.HashToken(token), id, expires.Format(sqlTimeLayout)); err != nil {
		serverError(w, err)
		return
	}
	_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE expires_at <= datetime('now')`)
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
	s.logEvent(r, logAuth, "Connexion de %s", body.Username)
	writeJSON(w, User{ID: id, Username: body.Username, Role: role})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if u := currentUser(r); u != nil {
		s.logEvent(r, logAuth, "Déconnexion de %s", u.Username)
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE id = ?`, sessionID(r)); err != nil {
		serverError(w, err) // do not let someone believe they are logged out
		return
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

// handleMe returns the current user along with the profiles they own, which the
// frontend offers for rating. Admins usually own none: they manage accounts.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}

	var email string
	if err := s.db.QueryRowContext(r.Context(),
		`SELECT COALESCE(email, '') FROM users WHERE id = ?`, u.ID).Scan(&email); err != nil {
		serverError(w, err)
		return
	}
	type ownedProfile struct {
		profile
		Public bool `json:"public"`
	}
	profiles, err := queryAll(r.Context(), s.db, func(v *ownedProfile) []any { return []any{&v.ID, &v.Name, &v.Slug, &v.Public} },
		`SELECT id, name, slug, is_public FROM profiles WHERE owner_user_id = ? ORDER BY id`, u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, struct {
		User
		Email    string         `json:"email"`
		Profiles []ownedProfile `json:"profiles"`
	}{User: *u, Email: email, Profiles: profiles})
}
