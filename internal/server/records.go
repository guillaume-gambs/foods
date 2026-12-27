package server

import (
	"net/http"
	"slices"
)

// Best streaks of the guessing game, one per player and guessed person. The
// browser reports them, so a player can cheat: they are only for fun.

type record struct {
	Name    string `json:"name"`
	Guessed string `json:"guessed"` // "" when the caller may not see that person
	Streak  int    `json:"streak"`
	Me      bool   `json:"me"`
}

type recordBoard struct {
	Mine    int      `json:"mine"` // the caller's best at guessing ?profile=
	Records []record `json:"records"`
	Waiting []string `json:"waiting"` // family and friends who have not played
}

// handleRecords lists the best streaks of the caller, their family and their
// friends, whoever they guessed: nobody guesses their own tastes, so in a family
// of two, both players never guess the same person.
func (s *Server) handleRecords(w http.ResponseWriter, r *http.Request) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	visible, err := s.visibleProfiles(r.Context(), u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	slug := r.URL.Query().Get("profile")
	if !slices.ContainsFunc(visible, func(p visibleProfile) bool { return p.Slug == slug }) {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}
	type best struct {
		player, guessed int64
		streak          int
	}
	all, err := queryAll(r.Context(), s.db, func(v *best) []any { return []any{&v.player, &v.guessed, &v.streak} }, `
		SELECT player_id, profile_id, best_streak FROM game_records
		ORDER BY best_streak DESC, updated_at`)
	if err != nil {
		serverError(w, err)
		return
	}
	byID := map[int64]visibleProfile{}
	for _, p := range visible {
		byID[p.ID] = p
	}
	board := recordBoard{Records: []record{}, Waiting: []string{}}
	played := map[int64]bool{}
	for _, b := range all {
		player, ok := byID[b.player]
		// A public list does not make its owner's games public.
		if !ok || player.Relation == "public" {
			continue
		}
		played[b.player] = true
		guessed := byID[b.guessed]
		if b.player == me.ID && guessed.Slug == slug {
			board.Mine = b.streak
		}
		if len(board.Records) < 20 {
			board.Records = append(board.Records, record{player.Name, guessed.Name, b.streak, b.player == me.ID})
		}
	}
	for _, p := range visible {
		if p.Relation != "public" && p.ID != me.ID && !played[p.ID] {
			board.Waiting = append(board.Waiting, p.Name)
		}
	}
	writeJSON(w, board)
}

// handleSaveRecord keeps the streak if it beats the caller's previous one.
func (s *Server) handleSaveRecord(w http.ResponseWriter, r *http.Request) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	var body struct {
		Profile string `json:"profile"`
		Streak  int    `json:"streak"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Streak < 1 || body.Streak > 10000 {
		http.Error(w, "invalid streak", http.StatusBadRequest)
		return
	}
	if !s.allow(w, r, s.ratingLimit, userKey("record", u)) {
		return
	}
	visible, err := s.visibleProfiles(r.Context(), u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	i := slices.IndexFunc(visible, func(p visibleProfile) bool {
		return p.Slug == body.Profile && p.Relation != "self"
	})
	if i < 0 {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}
	if _, err := s.db.ExecContext(r.Context(), `
		INSERT INTO game_records (player_id, profile_id, best_streak) VALUES (?, ?, ?)
		ON CONFLICT(player_id, profile_id) DO UPDATE
		SET best_streak = excluded.best_streak, updated_at = datetime('now')
		WHERE excluded.best_streak > best_streak`, me.ID, visible[i].ID, body.Streak); err != nil {
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
