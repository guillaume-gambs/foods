package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A family has one or more heads, who invite, remove and promote people, and
// members, who can only look and leave. An invitation must be accepted before
// anybody sees the other's ratings.

type familyMember struct {
	profile
	Role   string `json:"role"`   // head or member
	Status string `json:"status"` // accepted or pending
}

type family struct {
	ID      int64          `json:"id"`
	Name    string         `json:"name"`
	Role    string         `json:"role"`   // the caller's
	Status  string         `json:"status"` // the caller's
	Members []familyMember `json:"members"`

	Headless  bool   `json:"headless"`  // no head available: a member may ask for one
	Requested string `json:"requested"` // the member proposed as head, if any
}

// handleFamilies lists the families of the caller and their invitations. An
// invitation only shows the heads of the family.
func (s *Server) handleFamilies(w http.ResponseWriter, r *http.Request) {
	_, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `
		SELECT f.id, f.name, mine.role, mine.status, `+headless+`,
		       COALESCE((SELECT q.member_name FROM head_requests q WHERE q.family_id = f.id AND q.status = 'pending'), ''),
		       p.id, p.name, p.slug, m.role, m.status
		FROM family_members mine
		JOIN families f ON f.id = mine.family_id
		JOIN family_members m ON m.family_id = f.id
		JOIN profiles p ON p.id = m.profile_id
		WHERE mine.profile_id = ? AND (mine.status = 'accepted' OR m.role = 'head')
		ORDER BY f.name, f.id, m.status, m.role, p.name`, me.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	families := []*family{}
	for rows.Next() {
		var f family
		var m familyMember
		if err := rows.Scan(&f.ID, &f.Name, &f.Role, &f.Status, &f.Headless, &f.Requested, &m.ID, &m.Name, &m.Slug, &m.Role, &m.Status); err != nil {
			serverError(w, err)
			return
		}
		if len(families) == 0 || families[len(families)-1].ID != f.ID {
			families = append(families, &f)
		}
		last := families[len(families)-1]
		last.Members = append(last.Members, m)
	}
	if err := rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, families)
}

// membership returns the role and status of a profile in a family, or a 404.
func membership(ctx context.Context, tx *sql.Tx, familyID, profileID int64) (role, status string, err error) {
	err = tx.QueryRowContext(ctx,
		`SELECT role, status FROM family_members WHERE family_id = ? AND profile_id = ?`,
		familyID, profileID).Scan(&role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		err = fail(http.StatusNotFound, "family or member not found")
	}
	return role, status, err
}

func requireHead(ctx context.Context, tx *sql.Tx, familyID, profileID int64) error {
	role, _, err := membership(ctx, tx, familyID, profileID)
	if err == nil && role != "head" {
		err = fail(http.StatusForbidden, "only a head of the family can do this")
	}
	return err
}

// requireOtherHead refuses to leave a family without any head.
func requireOtherHead(ctx context.Context, tx *sql.Tx, familyID, profileID int64) error {
	var others int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM family_members WHERE family_id = ? AND role = 'head' AND profile_id <> ?`,
		familyID, profileID).Scan(&others)
	if err == nil && others == 0 {
		err = fail(http.StatusConflict, "a family needs at least one head")
	}
	return err
}

func familyName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return "", false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		http.Error(w, "invalid family name", http.StatusBadRequest)
		return "", false
	}
	return name, true
}

// handleCreateFamily creates a family headed by the caller.
func (s *Server) handleCreateFamily(w http.ResponseWriter, r *http.Request) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	name, ok := familyName(w, r)
	if !ok || !s.allow(w, r, s.createLimit, userKey("family", u)) {
		return
	}
	ctx := r.Context()
	var id int64
	if s.transact(w, r, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO families (name, created_by) VALUES (?, ?) RETURNING id`, name, u.ID).Scan(&id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO family_members (family_id, profile_id, role, status)
			VALUES (?, ?, 'head', 'accepted')`, id, me.ID)
		return err
	}) {
		s.logEvent(r, logFamily, "%s a créé la famille « %s »", u.Username, name)
		writeJSONStatus(w, http.StatusCreated, map[string]int64{"id": id})
	}
}

// familyAction runs f in a transaction for the caller's profile and family {id},
// then answers 204 and logs message (skipped when empty).
func (s *Server) familyAction(w http.ResponseWriter, r *http.Request, message string,
	f func(ctx context.Context, tx *sql.Tx, familyID int64, me profile) error) {
	u, me, ok := s.ownProfile(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var name string
	if s.transact(w, r, func(tx *sql.Tx) error {
		// Read first: the action may delete the family.
		err := tx.QueryRowContext(r.Context(), `SELECT name FROM families WHERE id = ?`, id).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(http.StatusNotFound, "family or member not found")
		}
		if err != nil {
			return err
		}
		return f(r.Context(), tx, id, me)
	}) {
		if message != "" {
			s.logEvent(r, logFamily, "%s %s « %s »", u.Username, message, name)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleRenameFamily(w http.ResponseWriter, r *http.Request) {
	name, ok := familyName(w, r)
	if !ok {
		return
	}
	s.familyAction(w, r, "a renommé la famille", func(ctx context.Context, tx *sql.Tx, id int64, me profile) error {
		if err := requireHead(ctx, tx, id, me.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE families SET name = ? WHERE id = ?`, name, id)
		return err
	})
}

func (s *Server) handleDeleteFamily(w http.ResponseWriter, r *http.Request) {
	s.familyAction(w, r, "a supprimé la famille", func(ctx context.Context, tx *sql.Tx, id int64, me profile) error {
		if err := requireHead(ctx, tx, id, me.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM families WHERE id = ?`, id)
		return err
	})
}

// handleInvite invites a person, by username, to family {id}.
func (s *Server) handleInvite(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &body) || !s.allow(w, r, s.createLimit, userKey("invite", u)) {
		return
	}
	s.familyAction(w, r, "a invité quelqu'un dans la famille", func(ctx context.Context, tx *sql.Tx, id int64, me profile) error {
		if err := requireHead(ctx, tx, id, me.ID); err != nil {
			return err
		}
		other, err := profileOf(ctx, tx, body.Username)
		if err != nil {
			return err
		}
		var size int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM family_members WHERE family_id = ?`, id).Scan(&size); err != nil {
			return err
		}
		if size >= maxCompared {
			return fail(http.StatusBadRequest, "the family is full")
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO family_members (family_id, profile_id, role, status)
			VALUES (?, ?, 'member', 'pending')`, id, other.ID)
		if isUniqueViolation(err) {
			return fail(http.StatusConflict, "already in the family or already invited")
		}
		return err
	})
}

func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	s.familyAction(w, r, "a rejoint la famille", func(ctx context.Context, tx *sql.Tx, id int64, me profile) error {
		_, status, err := membership(ctx, tx, id, me.ID)
		if err != nil {
			return err
		}
		if status != "pending" {
			return fail(http.StatusConflict, "already a member")
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE family_members SET status = 'accepted' WHERE family_id = ? AND profile_id = ?`, id, me.ID)
		return err
	})
}

// memberID parses the {member} path segment, a profile id.
func memberID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("member"), 10, 64)
	if err != nil {
		http.Error(w, "invalid member id", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

// handleSetRole makes a member head of the family, or the other way round.
func (s *Server) handleSetRole(w http.ResponseWriter, r *http.Request) {
	member, ok := memberID(w, r)
	if !ok {
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Role != "head" && body.Role != "member" {
		http.Error(w, "role must be 'head' or 'member'", http.StatusBadRequest)
		return
	}
	s.familyAction(w, r, "a changé un rôle dans la famille", func(ctx context.Context, tx *sql.Tx, id int64, me profile) error {
		if err := requireHead(ctx, tx, id, me.ID); err != nil {
			return err
		}
		_, status, err := membership(ctx, tx, id, member)
		if err != nil {
			return err
		}
		if status != "accepted" {
			return fail(http.StatusConflict, "the invitation is still pending")
		}
		if body.Role == "member" {
			if err := requireOtherHead(ctx, tx, id, member); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE family_members SET role = ? WHERE family_id = ? AND profile_id = ?`, body.Role, id, member)
		return err
	})
}

// handleRemoveMember lets a head remove or uninvite someone, and anybody leave
// or decline an invitation.
func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	member, ok := memberID(w, r)
	if !ok {
		return
	}
	message := "a retiré une personne de la famille"
	if u := currentUser(r); u != nil && s.owns(r, u, member) {
		message = "a quitté ou refusé la famille"
	}
	s.familyAction(w, r, message, func(ctx context.Context, tx *sql.Tx, id int64, me profile) error {
		if member != me.ID {
			if err := requireHead(ctx, tx, id, me.ID); err != nil {
				return err
			}
		}
		role, _, err := membership(ctx, tx, id, member)
		if err != nil {
			return err
		}
		if role == "head" {
			if err := requireOtherHead(ctx, tx, id, member); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx,
			`DELETE FROM family_members WHERE family_id = ? AND profile_id = ?`, id, member)
		if err != nil {
			return err
		}
		// Nobody can be made head after leaving: let the others propose someone else.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM head_requests WHERE family_id = ? AND profile_id = ? AND status = 'pending'`, id, member); err != nil {
			return err
		}
		// The last member of a family without head may leave.
		_, err = tx.ExecContext(ctx, `
			DELETE FROM families WHERE id = ?1 AND NOT EXISTS (
				SELECT 1 FROM family_members WHERE family_id = ?1 AND status = 'accepted')`, id)
		return err
	})
}

// owns reports whether the profile belongs to the user.
func (s *Server) owns(r *http.Request, u *User, profileID int64) bool {
	var owned bool
	err := s.db.QueryRowContext(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM profiles WHERE id = ? AND owner_user_id = ?)`, profileID, u.ID).Scan(&owned)
	return err == nil && owned
}
