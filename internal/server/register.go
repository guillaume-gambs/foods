package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/guillaume-gambs/aliment/internal/auth"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,29}$`)

func validPassword(v string) bool { return utf8.RuneCountInString(v) >= 8 && len(v) <= 200 }

// handleRegister creates a pending account. It cannot log in, and has no
// profile, until an admin approves it.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Username = strings.ToLower(strings.TrimSpace(body.Username))
	body.DisplayName = strings.TrimSpace(body.DisplayName)
	email, validEmail := normalizeEmail(body.Email)
	if !usernamePattern.MatchString(body.Username) || !validEmail ||
		!validPassword(body.Password) ||
		body.DisplayName == "" || utf8.RuneCountInString(body.DisplayName) > 40 {
		http.Error(w, "invalid username, email, password or display name", http.StatusBadRequest)
		return
	}
	if !s.allow(w, r, s.registerLimit, s.clientNetwork(r)) {
		return
	}

	hash, err := auth.Hash(body.Password)
	if err != nil {
		serverError(w, err)
		return
	}
	if !s.transact(w, r, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(r.Context(), `
			INSERT INTO users (username, email, password_hash, role, status, display_name)
			VALUES (?, ?, ?, 'editor', 'pending', ?)`, body.Username, email, hash, body.DisplayName)
		if isUniqueViolation(err) {
			return fail(http.StatusConflict, "this username or email address is already used")
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(r.Context(),
			`INSERT INTO account_requests (username, display_name) VALUES (?, ?)`,
			body.Username, body.DisplayName)
		return err
	}) {
		return
	}
	s.logEvent(r, logRequest, "Demande de compte : %s (%s)", body.Username, body.DisplayName)
	writeJSONStatus(w, http.StatusCreated, map[string]string{"username": body.Username, "status": "pending"})
}

type registration struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	CreatedAt   string `json:"created_at"`
}

func (s *Server) handleRegistrations(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	list, err := queryAll(r.Context(), s.db, func(v *registration) []any {
		return []any{&v.ID, &v.Username, &v.Email, &v.DisplayName, &v.CreatedAt}
	}, `
		SELECT id, username, COALESCE(email, ''), COALESCE(display_name, username), created_at
		FROM users WHERE status = 'pending' ORDER BY id`)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

// closeRequest logs the decision taken on the pending request of a username.
const closeRequest = `
	UPDATE account_requests SET status = ?, reviewed_by = ?, reviewed_at = datetime('now')
	WHERE username = ? AND status = 'pending'`

// handleApproveRegistration activates the account and creates its profile.
func (s *Server) handleApproveRegistration(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var username string
	var created profile
	if !s.transact(w, r, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			UPDATE users SET status = 'active' WHERE id = ? AND status = 'pending'
			RETURNING username, COALESCE(display_name, username)`, id).Scan(&username, &created.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(http.StatusNotFound, "no such pending registration")
		}
		if err != nil {
			return err
		}
		if created.Slug, err = freeSlug(ctx, tx, username); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO profiles (name, slug, owner_user_id) VALUES (?, ?, ?) RETURNING id`,
			created.Name, created.Slug, id).Scan(&created.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, closeRequest, "accepted", u.ID, username)
		return err
	}) {
		return
	}
	s.logEvent(r, logRequest, "%s a accepté le compte %s", u.Username, username)
	writeJSON(w, created)
}

// freeSlug returns the username, or a numbered variant when a profile without a
// matching account already uses it.
func freeSlug(ctx context.Context, tx *sql.Tx, username string) (string, error) {
	slug := username
	for n := 2; ; n++ {
		var taken bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM profiles WHERE slug = ?)`, slug).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return slug, nil
		}
		slug = fmt.Sprintf("%s-%d", username, n)
	}
}

// handleRejectRegistration deletes the pending account, freeing the username.
func (s *Server) handleRejectRegistration(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var username string
	if !s.transact(w, r, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(r.Context(),
			`DELETE FROM users WHERE id = ? AND status = 'pending' RETURNING username`, id).Scan(&username)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(http.StatusNotFound, "no such pending registration")
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(r.Context(), closeRequest, "rejected", u.ID, username)
		return err
	}) {
		return
	}
	s.logEvent(r, logRequest, "%s a refusé le compte %s", u.Username, username)
	w.WriteHeader(http.StatusNoContent)
}
