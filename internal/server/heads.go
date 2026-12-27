package server

import (
	"database/sql"
	"errors"
	"net/http"
)

// A family can lose its heads: account deleted, suspended, or not used for as
// long as a session lasts. Its members may then ask an admin to promote one.

// headless is true for a family f without any available head.
const headless = `NOT EXISTS (
	SELECT 1 FROM family_members hm
	JOIN profiles hp ON hp.id = hm.profile_id
	JOIN users hu ON hu.id = hp.owner_user_id
	WHERE hm.family_id = f.id AND hm.role = 'head' AND hu.suspended_at IS NULL
	  AND COALESCE(hu.last_login_at, hu.created_at) > datetime('now', '-30 days'))`

// handleRequestHead asks an admin to make a member head of family {id}.
func (s *Server) handleRequestHead(w http.ResponseWriter, r *http.Request) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Member int64 `json:"member"`
	}
	if !decodeJSON(w, r, &body) || !s.allow(w, r, s.createLimit, userKey("head", u)) {
		return
	}
	ctx := r.Context()
	var name string
	if s.transact(w, r, func(tx *sql.Tx) error {
		for _, profileID := range []int64{me.ID, body.Member} {
			_, status, err := membership(ctx, tx, id, profileID)
			if err != nil {
				return err
			}
			if status != "accepted" {
				return fail(http.StatusConflict, "the invitation is still pending")
			}
		}
		var orphan bool
		if err := tx.QueryRowContext(ctx,
			`SELECT f.name, `+headless+` FROM families f WHERE f.id = ?`, id).Scan(&name, &orphan); err != nil {
			return err
		}
		if !orphan {
			return fail(http.StatusConflict, "this family has a head")
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO head_requests (family_id, profile_id, family_name, member_name, requested_by)
			SELECT ?, id, ?, name, ? FROM profiles WHERE id = ?`, id, name, u.ID, body.Member)
		if isUniqueViolation(err) {
			return fail(http.StatusConflict, "a request is already pending")
		}
		return err
	}) {
		s.logEvent(r, logRequest, "%s demande un nouveau chef pour la famille « %s »", u.Username, name)
		w.WriteHeader(http.StatusNoContent)
	}
}

type headRequest struct {
	ID          int64  `json:"id"`
	Family      string `json:"family"`
	Member      string `json:"member"`
	RequestedBy string `json:"requested_by"`
	CreatedAt   string `json:"created_at"`
}

// handleHeadRequests lists the pending requests. Those of a family or a person
// deleted since are left out.
func (s *Server) handleHeadRequests(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	list, err := queryAll(r.Context(), s.db, func(v *headRequest) []any { return []any{&v.ID, &v.Family, &v.Member, &v.RequestedBy, &v.CreatedAt} }, `
		SELECT q.id, f.name, p.name, COALESCE(u.username, ''), q.created_at
		FROM head_requests q
		JOIN families f ON f.id = q.family_id
		JOIN profiles p ON p.id = q.profile_id
		LEFT JOIN users u ON u.id = q.requested_by
		WHERE q.status = 'pending' ORDER BY q.id`)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleAcceptHead(w http.ResponseWriter, r *http.Request) {
	s.reviewHead(w, r, "accepted")
}

func (s *Server) handleRejectHead(w http.ResponseWriter, r *http.Request) {
	s.reviewHead(w, r, "rejected")
}

func (s *Server) reviewHead(w http.ResponseWriter, r *http.Request, status string) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var family, member string
	if !s.transact(w, r, func(tx *sql.Tx) error {
		var familyID, profileID sql.NullInt64
		err := tx.QueryRowContext(ctx, `
			UPDATE head_requests SET status = ?, reviewed_by = ?, reviewed_at = datetime('now')
			WHERE id = ? AND status = 'pending'
			RETURNING family_id, profile_id, family_name, member_name`, status, u.ID, id).
			Scan(&familyID, &profileID, &family, &member)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(http.StatusNotFound, "no such pending request")
		}
		if err != nil || status != "accepted" {
			return err
		}
		var orphan bool
		if err := tx.QueryRowContext(ctx,
			`SELECT `+headless+` FROM families f WHERE f.id = ?`, familyID).Scan(&orphan); err != nil {
			return err
		}
		if !orphan {
			return fail(http.StatusConflict, "this family has a head")
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE family_members SET role = 'head'
			WHERE family_id = ? AND profile_id = ? AND status = 'accepted'`, familyID, profileID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fail(http.StatusConflict, "this person has left the family")
		}
		return nil
	}) {
		return
	}
	verb := "refusé de nommer"
	if status == "accepted" {
		verb = "nommé"
	}
	s.logEvent(r, logAdmin, "%s a %s %s chef de la famille « %s »", u.Username, verb, member, family)
	w.WriteHeader(http.StatusNoContent)
}
