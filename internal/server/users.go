package server

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/guillaume-gambs/aliment/internal/auth"
)

type account struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	Suspended bool   `json:"suspended"`
	CreatedAt string `json:"created_at"`
	LastLogin string `json:"last_login_at"`
	Profiles  string `json:"profiles"`
	Ratings   int    `json:"ratings"`
}

// handleUsers lists the approved accounts with what an admin needs to manage them.
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	list, err := queryAll(r.Context(), s.db, func(v *account) []any {
		return []any{&v.ID, &v.Username, &v.Email, &v.Role, &v.Suspended, &v.CreatedAt,
			&v.LastLogin, &v.Profiles, &v.Ratings}
	}, `
		SELECT u.id, u.username, COALESCE(u.email, ''), u.role, u.suspended_at IS NOT NULL, u.created_at,
		       COALESCE(u.last_login_at, ''),
		       COALESCE((SELECT group_concat(p.name, ', ') FROM profiles p WHERE p.owner_user_id = u.id), ''),
		       (SELECT COUNT(*) FROM ratings rt JOIN profiles p ON p.id = rt.profile_id
		        WHERE p.owner_user_id = u.id)
		FROM users u WHERE u.status = 'active' ORDER BY u.username`)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}

type statement struct {
	query string
	args  []any
}

func stmt(query string, args ...any) statement { return statement{query, args} }

// changeUser runs the statements atomically. The first one must match the user:
// otherwise nothing is applied, it answers 404 and returns false.
func (s *Server) changeUser(w http.ResponseWriter, r *http.Request, statements ...statement) bool {
	return s.transact(w, r, func(tx *sql.Tx) error {
		for i, st := range statements {
			res, err := tx.ExecContext(r.Context(), st.query, st.args...)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); i == 0 && n == 0 {
				return fail(http.StatusNotFound, "user not found")
			}
		}
		return nil
	})
}

// managed is an account an admin acts on.
type managed struct {
	id, adminID int64
	log         func(action string) // worded for a name on each side
}

// managedUser checks that the caller is an admin acting on someone else.
func (s *Server) managedUser(w http.ResponseWriter, r *http.Request) (target managed, ok bool) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return target, false
	}
	id, ok := pathID(w, r)
	if !ok {
		return target, false
	}
	if id == u.ID {
		http.Error(w, "you cannot manage your own account here", http.StatusConflict)
		return target, false
	}
	username := s.username(r, id) // read now: the action may delete the user
	return managed{id, u.ID, func(action string) {
		s.logEvent(r, logAdmin, "%s a %s %s", u.Username, action, username)
	}}, true
}

// adminStillActive is checked in the transaction that removes an account: as
// nobody manages their own, one working admin always remains, even when two of
// them try to remove each other.
const adminStillActive = ` AND EXISTS (SELECT 1 FROM users WHERE id = ? AND status = 'active' AND suspended_at IS NULL)`

// handleSuspendUser blocks the account and ends its sessions; its data stays.
func (s *Server) handleSuspendUser(w http.ResponseWriter, r *http.Request) {
	target, ok := s.managedUser(w, r)
	if ok && s.changeUser(w, r,
		stmt(`UPDATE users SET suspended_at = datetime('now') WHERE id = ? AND status = 'active'`+adminStillActive,
			target.id, target.adminID),
		stmt(`DELETE FROM sessions WHERE user_id = ?`, target.id),
		// Otherwise an impersonation would resume when the user is reactivated.
		stmt(`UPDATE sessions SET acting_as = NULL, acting_until = NULL WHERE acting_as = ?`, target.id)) {
		target.log("suspendu")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleReactivateUser(w http.ResponseWriter, r *http.Request) {
	target, ok := s.managedUser(w, r)
	if ok && s.changeUser(w, r,
		stmt(`UPDATE users SET suspended_at = NULL WHERE id = ? AND status = 'active'`, target.id)) {
		target.log("réactivé")
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleDeleteUser deletes the account with the profiles it owns, their ratings
// and history (cascade). Families left without members go too. In those left
// without a head, a member can ask an admin for one.
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	target, ok := s.managedUser(w, r)
	if ok && s.confirmed(w, r) && s.changeUser(w, r,
		// Locks the row in: the profiles must go before the user, whose deletion
		// would clear their owner.
		stmt(`UPDATE users SET status = status WHERE id = ? AND status = 'active'`+adminStillActive,
			target.id, target.adminID),
		stmt(`DELETE FROM head_requests WHERE status = 'pending' AND profile_id IN
			(SELECT id FROM profiles WHERE owner_user_id = ?)`, target.id),
		stmt(`DELETE FROM profiles WHERE owner_user_id = ?`, target.id),
		stmt(`DELETE FROM users WHERE id = ?`, target.id),
		stmt(`DELETE FROM families WHERE id NOT IN (SELECT family_id FROM family_members WHERE status = 'accepted')`)) {
		target.log("supprimé")
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleResetPassword gives the account a random temporary password, returned
// once and never stored in clear, and ends its sessions.
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	target, ok := s.managedUser(w, r)
	if !ok || !s.confirmed(w, r) {
		return
	}
	token, err := auth.NewToken()
	if err != nil {
		serverError(w, err)
		return
	}
	password := token[:16] // 96 random bits
	hash, err := auth.Hash(password)
	if err != nil {
		serverError(w, err)
		return
	}
	if s.changeUser(w, r,
		stmt(`UPDATE users SET password_hash = ? WHERE id = ? AND status = 'active'`, hash, target.id),
		stmt(`DELETE FROM sessions WHERE user_id = ?`, target.id)) {
		target.log("réinitialisé le mot de passe de")
		// Whoever forgot their password has probably used up their attempts.
		s.loginLimit.clear("name:" + strings.ToLower(s.username(r, target.id)))
		writeJSON(w, map[string]string{"password": password})
	}
}

// confirmed asks the caller for their password again, in the body, before a
// sensitive action: a stolen session must not be enough.
func (s *Server) confirmed(w http.ResponseWriter, r *http.Request) bool {
	var body struct {
		Password string `json:"password"`
	}
	return decodeJSON(w, r, &body) && s.confirmPassword(w, r, currentUser(r), body.Password)
}

// confirmPassword checks the caller's password before a sensitive change, and
// writes the error when it is wrong. Failures are limited like failed logins.
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request, u *User, password string) bool {
	key := userKey("password", u)
	if !s.allow(w, r, s.loginLimit, key) {
		return false
	}
	var hash string
	if err := s.db.QueryRowContext(r.Context(),
		`SELECT password_hash FROM users WHERE id = ?`, u.ID).Scan(&hash); err != nil {
		serverError(w, err)
		return false
	}
	if ok, _ := auth.Verify(hash, password); !ok {
		s.logEvent(r, logWarning, "Mot de passe de confirmation incorrect pour %s", u.Username)
		http.Error(w, "wrong current password", http.StatusForbidden)
		return false
	}
	s.loginLimit.refund(key)
	return true
}

// handleChangePassword replaces the caller's password and ends their other sessions.
func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !validPassword(body.New) {
		http.Error(w, "the new password must have 8 to 200 characters", http.StatusBadRequest)
		return
	}
	if !s.confirmPassword(w, r, u, body.Current) {
		return
	}
	hash, err := auth.Hash(body.New)
	if err != nil {
		serverError(w, err)
		return
	}
	if s.changeUser(w, r,
		stmt(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, u.ID),
		stmt(`DELETE FROM sessions WHERE user_id = ? AND id <> ?`, u.ID, sessionID(r))) {
		s.logEvent(r, logAccount, "%s a changé son mot de passe", u.Username)
		w.WriteHeader(http.StatusNoContent)
	}
}
