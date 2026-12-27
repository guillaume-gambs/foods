package server

import (
	"net/http"
	"strings"
)

// maxCompared caps a comparison, and therefore the size of a family.
const maxCompared = 20

// handleCompare returns the ratings of several profiles side by side, for every
// food at least one of them rated. ratings follows the order of profiles.
func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	visible, err := s.visibleProfiles(r.Context(), viewerID(r))
	if err != nil {
		serverError(w, err)
		return
	}
	bySlug := map[string]profile{}
	for _, v := range visible {
		bySlug[v.Slug] = v.profile
	}

	profiles := []profile{}
	position := map[int64]int{}
	args := []any{}
	for _, slug := range strings.Split(r.URL.Query().Get("profiles"), ",") {
		p, ok := bySlug[slug]
		if !ok {
			// Same answer for a private list and an unknown one.
			http.Error(w, "profile not found", http.StatusNotFound)
			return
		}
		if _, repeated := position[p.ID]; repeated {
			continue
		}
		position[p.ID] = len(profiles)
		profiles = append(profiles, p)
		args = append(args, p.ID)
	}
	if len(profiles) < 2 || len(profiles) > maxCompared {
		http.Error(w, "between 2 and 20 distinct profiles are required", http.StatusBadRequest)
		return
	}

	rows, err := s.db.QueryContext(r.Context(), `
		SELECT f.id, f.name, c.name, rt.profile_id, rt.rating
		FROM ratings rt
		JOIN foods f ON f.id = rt.food_id
		JOIN categories c ON c.id = f.category_id
		WHERE rt.profile_id IN (?`+strings.Repeat(",?", len(args)-1)+`)
		ORDER BY f.name, f.id`, args...)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	type comparedFood struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Category string `json:"category"`
		Ratings  []*int `json:"ratings"`
	}
	foods := []*comparedFood{}
	for rows.Next() {
		var f comparedFood
		var profileID int64
		var rating int
		if err := rows.Scan(&f.ID, &f.Name, &f.Category, &profileID, &rating); err != nil {
			serverError(w, err)
			return
		}
		if len(foods) == 0 || foods[len(foods)-1].ID != f.ID {
			f.Ratings = make([]*int, len(profiles))
			foods = append(foods, &f)
		}
		foods[len(foods)-1].Ratings[position[profileID]] = &rating
	}
	if err := rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"profiles": profiles, "foods": foods})
}
