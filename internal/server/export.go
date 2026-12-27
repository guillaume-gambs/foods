package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type exportedRating struct {
	Food      string `json:"food"`
	Category  string `json:"category"`
	Rating    int    `json:"rating"`
	UpdatedAt string `json:"updated_at"`
}

type exportedChange struct {
	Food      string `json:"food"`
	Old       *int   `json:"old"`
	New       *int   `json:"new"`
	ChangedAt string `json:"changed_at"`
}

type exportedSuggestion struct {
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
}

type exportedRecord struct {
	Guessed    string `json:"guessed"`
	BestStreak int    `json:"best_streak"`
}

type export struct {
	Profile struct {
		Name      string `json:"name"`
		Slug      string `json:"slug"`
		CreatedAt string `json:"created_at"`
		Username  string `json:"username"`
		Email     string `json:"email"`
	} `json:"profile"`
	Ratings     []exportedRating     `json:"ratings"`
	History     []exportedChange     `json:"history"`
	Suggestions []exportedSuggestion `json:"suggestions"`
	Families    []string             `json:"families"`
	Friends     []string             `json:"friends"`
	Records     []exportedRecord     `json:"records"`
}

// handleExport downloads a ZIP with, for each profile the caller owns, its
// ratings as CSV and everything as JSON. One export per user and per day; the
// date is stored so that a restart does not reset it.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if r.Method == http.MethodHead {
		// GET routes also match HEAD, which must not use up the export of the day.
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	var ready bool
	if err := s.db.QueryRowContext(ctx, `
		SELECT last_export_at IS NULL OR last_export_at <= datetime('now', '-1 day')
		FROM users WHERE id = ?`, u.ID).Scan(&ready); err != nil {
		serverError(w, err)
		return
	}
	if !ready {
		http.Error(w, "one export per day, retry later", http.StatusTooManyRequests)
		return
	}
	ids, err := queryAll(ctx, s.db, func(v *int64) []any { return []any{v} }, `SELECT id FROM profiles WHERE owner_user_id = ? ORDER BY id`, u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	if len(ids) == 0 {
		http.Error(w, "no profile to export", http.StatusNotFound)
		return
	}

	// Built in memory first: a failure must not use up the export of the day.
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for _, id := range ids {
		data, err := s.loadExport(ctx, id)
		if err == nil {
			err = addToArchive(zw, data)
		}
		if err != nil {
			serverError(w, err)
			return
		}
	}
	if err := zw.Close(); err != nil {
		serverError(w, err)
		return
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET last_export_at = datetime('now')
		WHERE id = ? AND (last_export_at IS NULL OR last_export_at <= datetime('now', '-1 day'))`, u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "one export per day, retry later", http.StatusTooManyRequests)
		return
	}
	s.logEvent(r, logAccount, "%s a exporté ses données", u.Username)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="gouts-`+safeFilename(u.Username)+`.zip"`)
	w.Write(archive.Bytes())
}

func addToArchive(zw *zip.Writer, data *export) error {
	name := safeFilename(data.Profile.Slug)
	f, err := zw.Create(name + ".json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		return err
	}

	if f, err = zw.Create(name + ".csv"); err != nil {
		return err
	}
	// BOM and semicolons: what a French Excel expects.
	var b strings.Builder
	b.WriteString("\ufeffAliment;Catégorie;Note;Modifié le (UTC)\r\n")
	for _, v := range data.Ratings {
		fmt.Fprintf(&b, "%s;%s;%d;%s\r\n", csvCell(v.Food), csvCell(v.Category), v.Rating, v.UpdatedAt)
	}
	_, err = f.Write([]byte(b.String()))
	return err
}

func (s *Server) loadExport(ctx context.Context, profileID int64) (*export, error) {
	var e export
	err := s.db.QueryRowContext(ctx, `
		SELECT p.name, p.slug, p.created_at, COALESCE(u.username, ''), COALESCE(u.email, '')
		FROM profiles p LEFT JOIN users u ON u.id = p.owner_user_id WHERE p.id = ?`, profileID).
		Scan(&e.Profile.Name, &e.Profile.Slug, &e.Profile.CreatedAt, &e.Profile.Username, &e.Profile.Email)
	if err != nil {
		return nil, err
	}
	e.Ratings, err = queryAll(ctx, s.db, func(v *exportedRating) []any { return []any{&v.Food, &v.Category, &v.Rating, &v.UpdatedAt} }, `
		SELECT f.name, c.name, rt.rating, rt.updated_at
		FROM ratings rt JOIN foods f ON f.id = rt.food_id JOIN categories c ON c.id = f.category_id
		WHERE rt.profile_id = ? ORDER BY c.name, f.name`, profileID)
	if err != nil {
		return nil, err
	}
	e.History, err = queryAll(ctx, s.db, func(v *exportedChange) []any { return []any{&v.Food, &v.Old, &v.New, &v.ChangedAt} }, `
		SELECT f.name, h.old_rating, h.new_rating, h.changed_at
		FROM rating_history h JOIN foods f ON f.id = h.food_id
		WHERE h.profile_id = ? ORDER BY h.id`, profileID)
	if err != nil {
		return nil, err
	}
	e.Suggestions, err = queryAll(ctx, s.db, func(v *exportedSuggestion) []any {
		return []any{&v.Name, &v.Category, &v.Description, &v.Status, &v.CreatedAt}
	}, `
		SELECT s.name, COALESCE(s.category_name, ''), COALESCE(s.description, ''), s.status, s.created_at
		FROM suggestions s JOIN profiles p ON p.owner_user_id = s.created_by
		WHERE p.id = ? ORDER BY s.id`, profileID)
	if err != nil {
		return nil, err
	}
	e.Families, err = queryAll(ctx, s.db, func(v *string) []any { return []any{v} }, `
		SELECT f.name FROM families f JOIN family_members m ON m.family_id = f.id
		WHERE m.profile_id = ? AND m.status = 'accepted' ORDER BY f.name`, profileID)
	if err != nil {
		return nil, err
	}
	e.Friends, err = queryAll(ctx, s.db, func(v *string) []any { return []any{v} }, `
		SELECT p.name FROM friendships f
		JOIN profiles p ON p.id = iif(f.requester_id = ?1, f.addressee_id, f.requester_id)
		WHERE ?1 IN (f.requester_id, f.addressee_id) AND f.status = 'accepted' ORDER BY p.name`, profileID)
	if err != nil {
		return nil, err
	}
	e.Records, err = queryAll(ctx, s.db, func(v *exportedRecord) []any { return []any{&v.Guessed, &v.BestStreak} }, `
		SELECT p.name, g.best_streak FROM game_records g JOIN profiles p ON p.id = g.profile_id
		WHERE g.player_id = ? ORDER BY p.name`, profileID)
	return &e, err
}

// csvCell quotes a cell. Names come from users: the added apostrophe keeps a
// spreadsheet from running one as a formula.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		v = "'" + v
	}
	return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
}

func safeFilename(v string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			return c
		}
		return '_'
	}, v)
}
