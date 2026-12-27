package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
)

// handlePutRating sets the rating of a food, or clears it when null. Only the
// owner of the profile may do it, or an admin impersonating them, whose own id is
// then recorded as author.
func (s *Server) handlePutRating(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}

	if !s.allow(w, r, s.ratingLimit, userKey("rating", u)) {
		return
	}

	foodID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid food id", http.StatusBadRequest)
		return
	}

	var body struct {
		Profile string `json:"profile"`
		Rating  *int   `json:"rating"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Profile == "" {
		http.Error(w, "profile is required", http.StatusBadRequest)
		return
	}
	if body.Rating != nil && (*body.Rating < 0 || *body.Rating > 5) {
		http.Error(w, "rating must be between 0 and 5", http.StatusBadRequest)
		return
	}

	profileID, ok := s.ownedProfile(w, r, u, body.Profile)
	if !ok {
		return
	}

	var exists int
	if err := s.db.QueryRowContext(r.Context(),
		`SELECT 1 FROM foods WHERE id = ?`, foodID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "food not found", http.StatusNotFound)
		return
	} else if err != nil {
		serverError(w, err)
		return
	}

	if err := s.saveRating(r.Context(), profileID, foodID, u.realID, body.Rating); err != nil {
		serverError(w, err)
		return
	}
	if body.Rating == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, map[string]any{"profile": body.Profile, "food_id": foodID, "rating": *body.Rating})
}

// ownedProfile returns the id of one of the user's profiles. The answer is the
// same 404 for somebody else's profile and for an unknown one.
func (s *Server) ownedProfile(w http.ResponseWriter, r *http.Request, u *User, slug string) (id int64, ok bool) {
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id FROM profiles WHERE slug = ? AND owner_user_id = ?`, slug, u.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "profile not found", http.StatusNotFound)
		return 0, false
	}
	if err != nil {
		serverError(w, err)
		return 0, false
	}
	return id, true
}

// saveRating writes the rating and its history entry atomically. Saving the
// current value again is a no-op, so the history only holds real changes.
func (s *Server) saveRating(ctx context.Context, profileID, foodID, userID int64, rating *int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var old *int
	err = tx.QueryRowContext(ctx,
		`SELECT rating FROM ratings WHERE profile_id = ? AND food_id = ?`,
		profileID, foodID).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if (old == nil && rating == nil) || (old != nil && rating != nil && *old == *rating) {
		return nil
	}

	if rating == nil {
		_, err = tx.ExecContext(ctx,
			`DELETE FROM ratings WHERE profile_id = ? AND food_id = ?`, profileID, foodID)
	} else {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO ratings (profile_id, food_id, rating, updated_by)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(profile_id, food_id) DO UPDATE SET
				rating     = excluded.rating,
				updated_at = datetime('now'),
				updated_by = excluded.updated_by`,
			profileID, foodID, *rating, userID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO rating_history (profile_id, food_id, old_rating, new_rating, changed_by)
		VALUES (?, ?, ?, ?, ?)`, profileID, foodID, old, rating, userID); err != nil {
		return err
	}
	return tx.Commit()
}

type ratingChange struct {
	Food      string `json:"food"`
	Old       *int   `json:"old"`
	New       *int   `json:"new"`
	ChangedAt string `json:"changed_at"`
	ChangedBy string `json:"changed_by"`
}

// handleHistory lists the latest rating changes of a profile, newest first, to
// its owner only.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	profileID, ok := s.ownedProfile(w, r, u, r.PathValue("slug"))
	if !ok {
		return
	}
	changes, err := queryAll(r.Context(), s.db, func(v *ratingChange) []any {
		return []any{&v.Food, &v.Old, &v.New, &v.ChangedAt, &v.ChangedBy}
	}, `
		SELECT f.name, h.old_rating, h.new_rating, h.changed_at, COALESCE(u.username, '')
		FROM rating_history h
		JOIN foods f ON f.id = h.food_id
		LEFT JOIN users u ON u.id = h.changed_by
		WHERE h.profile_id = ?
		ORDER BY h.id DESC LIMIT 200`, profileID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, changes)
}
