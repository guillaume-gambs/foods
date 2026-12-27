package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

func (s *Server) handleCreateSuggestion(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		Name        string `json:"name"`
		Category    string `json:"category"`
		Description string `json:"description"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Description = strings.TrimSpace(body.Description)
	if !validFood(&body.Name, &body.Category) || utf8.RuneCountInString(body.Description) > 500 {
		http.Error(w, "invalid name, category or description", http.StatusBadRequest)
		return
	}
	if !s.allow(w, r, s.createLimit, userKey("suggestion", u)) {
		return
	}
	var id int64
	if !s.transact(w, r, func(tx *sql.Tx) error {
		taken, err := findName(r.Context(), tx, body.Name, `
			SELECT name FROM foods UNION ALL
			SELECT name FROM suggestions WHERE status = 'pending'`)
		if err != nil {
			return err
		}
		if taken != "" {
			return fail(http.StatusConflict, "this food already exists or is already suggested")
		}
		return tx.QueryRowContext(r.Context(), `
			INSERT INTO suggestions (name, category_name, description, created_by)
			VALUES (?, ?, ?, ?) RETURNING id`, body.Name, body.Category, body.Description, u.ID).Scan(&id)
	}) {
		return
	}
	s.logEvent(r, logRequest, "%s a suggéré « %s »", u.Username, body.Name)
	writeJSONStatus(w, http.StatusCreated, map[string]any{"id": id, "status": "pending"})
}

type suggestion struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
	CreatedBy   string `json:"created_by"`
}

// handleSuggestions lists every suggestion for an admin, their own for others.
func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	list, err := queryAll(r.Context(), s.db, func(v *suggestion) []any {
		return []any{&v.ID, &v.Name, &v.Category, &v.Description, &v.Status, &v.CreatedAt, &v.CreatedBy}
	}, `
		SELECT s.id, s.name, COALESCE(s.category_name, ''), COALESCE(s.description, ''),
		       s.status, s.created_at, COALESCE(u.username, '')
		FROM suggestions s LEFT JOIN users u ON u.id = s.created_by
		WHERE ? OR s.created_by = ?
		ORDER BY s.status = 'pending' DESC, s.id DESC LIMIT 200`, u.Role == "admin", u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

// handleAcceptSuggestion adds the suggested food to the catalog.
func (s *Server) handleAcceptSuggestion(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var name string
	if !s.transact(w, r, func(tx *sql.Tx) error {
		var category string
		var createdBy sql.NullInt64
		err := tx.QueryRowContext(ctx, `
			UPDATE suggestions SET status = 'accepted', reviewed_by = ?, reviewed_at = datetime('now')
			WHERE id = ? AND status = 'pending'
			RETURNING name, COALESCE(category_name, ''), created_by`,
			u.ID, id).Scan(&name, &category, &createdBy)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(http.StatusNotFound, "no such pending suggestion")
		}
		if err != nil {
			return err
		}
		return addFood(ctx, tx, name, category, createdBy)
	}) {
		return
	}
	s.logEvent(r, logRequest, "%s a accepté l'aliment « %s »", u.Username, name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRejectSuggestion(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var name string
	err := s.db.QueryRowContext(r.Context(), `
		UPDATE suggestions SET status = 'rejected', reviewed_by = ?, reviewed_at = datetime('now')
		WHERE id = ? AND status = 'pending' RETURNING name`, u.ID, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "no such pending suggestion", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.logEvent(r, logRequest, "%s a refusé l'aliment « %s »", u.Username, name)
	w.WriteHeader(http.StatusNoContent)
}
