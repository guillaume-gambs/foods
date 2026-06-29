package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
)

// handlePutRating sets (or clears) the rating of a food for a profile.
//
// Authorization:
//   - editor: may only edit the profile they own.
//   - admin: may edit any profile (impersonation).
//
// In all cases updated_by records the *real* acting user, so an admin acting on
// behalf of a profile is traceable. A null rating clears the rating (unrated).
func (s *Server) handlePutRating(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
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

	var profileID int64
	var ownerID sql.NullInt64
	err = s.db.QueryRowContext(r.Context(),
		`SELECT id, owner_user_id FROM profiles WHERE slug = ?`,
		body.Profile).Scan(&profileID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}

	if u.Role != "admin" && (!ownerID.Valid || ownerID.Int64 != u.ID) {
		http.Error(w, "you can only edit your own profile", http.StatusForbidden)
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

	if body.Rating == nil {
		if _, err := s.db.ExecContext(r.Context(),
			`DELETE FROM ratings WHERE profile_id = ? AND food_id = ?`,
			profileID, foodID); err != nil {
			serverError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if _, err := s.db.ExecContext(r.Context(), `
		INSERT INTO ratings (profile_id, food_id, rating, updated_by)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(profile_id, food_id) DO UPDATE SET
			rating     = excluded.rating,
			updated_at = datetime('now'),
			updated_by = excluded.updated_by`,
		profileID, foodID, *body.Rating, u.ID); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"profile": body.Profile, "food_id": foodID, "rating": *body.Rating})
}
