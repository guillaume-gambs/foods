package server

import (
	"database/sql"
	"errors"
	"net/http"
)

type friend struct {
	profile
	Status string `json:"status"` // friend, sent or received
}

func (s *Server) handleFriends(w http.ResponseWriter, r *http.Request) {
	_, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	list, err := queryAll(r.Context(), s.db, func(v *friend) []any { return []any{&v.ID, &v.Name, &v.Slug, &v.Status} }, `
		SELECT p.id, p.name, p.slug, CASE
			WHEN f.status = 'accepted' THEN 'friend'
			WHEN f.requester_id = ?1 THEN 'sent' ELSE 'received' END
		FROM friendships f
		JOIN profiles p ON p.id = iif(f.requester_id = ?1, f.addressee_id, f.requester_id)
		WHERE ?1 IN (f.requester_id, f.addressee_id)
		ORDER BY p.name, p.id`, me.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

// handleAddFriend sends a friend request, or accepts the one already received
// from that person.
func (s *Server) handleAddFriend(w http.ResponseWriter, r *http.Request) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &body) || !s.allow(w, r, s.createLimit, userKey("friend", u)) {
		return
	}
	ctx := r.Context()
	if s.transact(w, r, func(tx *sql.Tx) error {
		other, err := profileOf(ctx, tx, body.Username)
		if err != nil {
			return err
		}
		if other.ID == me.ID {
			return fail(http.StatusBadRequest, "you cannot befriend yourself")
		}
		var requester int64
		var status string
		err = tx.QueryRowContext(ctx, `
			SELECT requester_id, status FROM friendships
			WHERE (requester_id = ?1 AND addressee_id = ?2) OR (requester_id = ?2 AND addressee_id = ?1)`,
			me.ID, other.ID).Scan(&requester, &status)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx,
				`INSERT INTO friendships (requester_id, addressee_id) VALUES (?, ?)`, me.ID, other.ID)
			return err
		case err != nil:
			return err
		case status == "accepted" || requester == me.ID:
			return fail(http.StatusConflict, "already a friend or already asked")
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE friendships SET status = 'accepted' WHERE requester_id = ? AND addressee_id = ?`,
			other.ID, me.ID)
		return err
	}) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleAcceptFriend accepts the request received from profile {id}.
func (s *Server) handleAcceptFriend(w http.ResponseWriter, r *http.Request) {
	s.changeFriendship(w, r, `
		UPDATE friendships SET status = 'accepted'
		WHERE requester_id = ?2 AND addressee_id = ?1 AND status = 'pending'`)
}

// handleRemoveFriend ends a friendship, or declines or cancels a request.
func (s *Server) handleRemoveFriend(w http.ResponseWriter, r *http.Request) {
	s.changeFriendship(w, r, `
		DELETE FROM friendships
		WHERE (requester_id = ?1 AND addressee_id = ?2) OR (requester_id = ?2 AND addressee_id = ?1)`)
}

// changeFriendship runs a query on the caller's profile (?1) and profile {id} (?2).
func (s *Server) changeFriendship(w http.ResponseWriter, r *http.Request, query string) {
	_, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	res, err := s.db.ExecContext(r.Context(), query, me.ID, id)
	if err != nil {
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "no such friend or request", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
