package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

// visibleProfile is a profile whose ratings the viewer may see, and why.
type visibleProfile struct {
	profile
	Relation string `json:"relation"` // self, family, friend or public
}

// visibleProfiles is the single place deciding who sees whose ratings: one's own
// list, those of accepted family members and friends, and public ones. userID is
// 0 for an anonymous visitor. Being an admin gives no access.
func (s *Server) visibleProfiles(ctx context.Context, userID int64) ([]visibleProfile, error) {
	return queryAll(ctx, s.db, func(v *visibleProfile) []any { return []any{&v.ID, &v.Name, &v.Slug, &v.Relation} }, `
		SELECT id, name, slug, relation FROM (
			SELECT p.id, p.name, p.slug, CASE
				WHEN p.owner_user_id = ?1 THEN 'self'
				WHEN EXISTS (
					SELECT 1 FROM profiles me
					JOIN family_members a ON a.profile_id = me.id AND a.status = 'accepted'
					JOIN family_members b ON b.family_id = a.family_id AND b.status = 'accepted'
					WHERE me.owner_user_id = ?1 AND b.profile_id = p.id) THEN 'family'
				WHEN EXISTS (
					SELECT 1 FROM profiles me
					JOIN friendships f ON f.status = 'accepted' AND
						((f.requester_id = me.id AND f.addressee_id = p.id) OR
						 (f.addressee_id = me.id AND f.requester_id = p.id))
					WHERE me.owner_user_id = ?1) THEN 'friend'
				WHEN p.is_public THEN 'public'
			END AS relation
			FROM profiles p
		) WHERE relation IS NOT NULL ORDER BY name, id`, userID)
}

func viewerID(r *http.Request) int64 {
	if u := currentUser(r); u != nil {
		return u.ID
	}
	return 0
}

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.visibleProfiles(r.Context(), viewerID(r))
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

// ownProfile returns the caller and the profile they act as in families and
// friendships. It writes the error when there is none, as for an admin.
func (s *Server) ownProfile(w http.ResponseWriter, r *http.Request) (*User, profile, bool) {
	var p profile
	u := s.requireUser(w, r)
	if u == nil {
		return nil, p, false
	}
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id, name, slug FROM profiles WHERE owner_user_id = ? ORDER BY id LIMIT 1`, u.ID).
		Scan(&p.ID, &p.Name, &p.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "this account has no profile", http.StatusForbidden)
		return nil, p, false
	}
	if err != nil {
		serverError(w, err)
		return nil, p, false
	}
	return u, p, true
}

// handleSettings updates the caller's displayed name and list visibility.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	var body struct {
		Name   string `json:"name"`
		Public bool   `json:"public"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || utf8.RuneCountInString(body.Name) > 40 {
		http.Error(w, "invalid name", http.StatusBadRequest)
		return
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE profiles SET name = ?, is_public = ? WHERE id = ?`, body.Name, body.Public, me.ID); err != nil {
		serverError(w, err)
		return
	}
	visibility := "privée"
	if body.Public {
		visibility = "publique"
	}
	s.logEvent(r, logAccount, "Paramètres de %s modifiés : liste %s", u.Username, visibility)
	w.WriteHeader(http.StatusNoContent)
}

// profileOf finds the profile of an approved user from their exact username.
// People cannot be browsed: one must know whom to invite.
func profileOf(ctx context.Context, tx *sql.Tx, username string) (p profile, err error) {
	err = tx.QueryRowContext(ctx, `
		SELECT p.id, p.name, p.slug FROM profiles p JOIN users u ON u.id = p.owner_user_id
		WHERE u.username = ? AND u.status = 'active' ORDER BY p.id LIMIT 1`,
		strings.ToLower(strings.TrimSpace(username))).Scan(&p.ID, &p.Name, &p.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		err = fail(http.StatusNotFound, "user not found")
	}
	return p, err
}
