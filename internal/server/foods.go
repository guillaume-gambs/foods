package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/guillaume-gambs/aliment/internal/seed"
)

func (s *Server) handleCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := queryAll(r.Context(), s.db, func(v *string) []any { return []any{v} },
		`SELECT name FROM categories ORDER BY name`)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, categories)
}

// rating is 0 to 5, or nil when unrated.
type rating struct{ value *int }

// MarshalJSON writes "" when unrated, as the legacy foods.json did.
func (v rating) MarshalJSON() ([]byte, error) {
	if v.value == nil {
		return []byte(`""`), nil
	}
	return json.Marshal(*v.value)
}

type food struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Rating   rating `json:"rating"`
}

// handleFoods returns the catalog with the ratings of ?profile=. Without it, the
// ratings are Guillaume's if the viewer may see them, and missing otherwise.
func (s *Server) handleFoods(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("profile")
	optional := slug == ""
	if optional {
		slug = seed.GuillaumeSlug
	}
	visible, err := s.visibleProfiles(r.Context(), viewerID(r))
	if err != nil {
		serverError(w, err)
		return
	}
	var profileID int64
	for _, p := range visible {
		if p.Slug == slug {
			profileID = p.ID
		}
	}
	if profileID == 0 && !optional {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}

	foods, err := queryAll(r.Context(), s.db,
		func(v *food) []any { return []any{&v.ID, &v.Name, &v.Category, &v.Rating.value} }, `
		SELECT f.id, f.name, c.name, rt.rating
		FROM foods f
		JOIN categories c ON c.id = f.category_id
		LEFT JOIN ratings rt ON rt.food_id = f.id AND rt.profile_id = ?
		ORDER BY c.name, f.name`, profileID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, foods)
}

// validFood trims a food name and its category, and checks their length.
func validFood(name, category *string) bool {
	*name, *category = strings.TrimSpace(*name), strings.TrimSpace(*category)
	return *name != "" && utf8.RuneCountInString(*name) <= 80 &&
		*category != "" && utf8.RuneCountInString(*category) <= 40
}

// addFood adds a food to the catalog. It reuses the category whatever its case,
// and creates it when needed.
func addFood(ctx context.Context, tx *sql.Tx, name, category string, createdBy any) error {
	taken, err := findName(ctx, tx, name, `SELECT name FROM foods`)
	if err != nil {
		return err
	}
	if taken != "" {
		return fail(http.StatusConflict, "this food already exists")
	}
	known, err := findName(ctx, tx, category, `SELECT name FROM categories`)
	if err != nil {
		return err
	}
	if known != "" {
		category = known
	} else if _, err := tx.ExecContext(ctx, `INSERT INTO categories (name) VALUES (?)`, category); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO foods (name, category_id, created_by)
		VALUES (?, (SELECT id FROM categories WHERE name = ?), ?)`, name, category, createdBy)
	return err
}

// handleCreateFood lets an admin add a food without going through a suggestion.
func (s *Server) handleCreateFood(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	var body struct {
		Name     string `json:"name"`
		Category string `json:"category"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !validFood(&body.Name, &body.Category) {
		http.Error(w, "invalid name or category", http.StatusBadRequest)
		return
	}
	if s.transact(w, r, func(tx *sql.Tx) error {
		return addFood(r.Context(), tx, body.Name, body.Category, u.ID)
	}) {
		s.logEvent(r, logAdmin, "%s a ajouté l'aliment « %s »", u.Username, body.Name)
		writeJSONStatus(w, http.StatusCreated, map[string]string{"name": body.Name})
	}
}
