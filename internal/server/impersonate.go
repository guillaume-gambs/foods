package server

import "net/http"

// Impersonation: an admin sees the site as one of its users, to help them.
//
// The admin keeps their own session, marked server-side as acting for the user:
// no second session exists that could be stolen or forgotten, and logging out,
// or suspending the admin, ends everything. While acting, the admin has the
// rights of the user, never their own, so it cannot be chained nor used to
// reach another admin. It ends by itself after half an hour.
//
// Starting asks for the admin's password: a stolen session is not enough.

// impersonationWrites are the only changes allowed while acting for a user.
// Anything else is refused by default: password, email, visibility of the list,
// invitations, which only their owner may decide.
var impersonationWrites = map[string]bool{
	"PUT /api/foods/{id}/rating":   true,
	"POST /api/suggestions":        true,
	"POST /api/impersonation/stop": true,
	"POST /api/logout":             true,
}

func (s *Server) handleImpersonate(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !s.confirmed(w, r) {
		return
	}
	target := s.username(r, id)
	res, err := s.db.ExecContext(r.Context(), `
		UPDATE sessions SET acting_as = ?1, acting_until = datetime('now', '+30 minutes')
		WHERE id = ?2 AND user_id = ?3 AND EXISTS (
			SELECT 1 FROM users WHERE id = ?1 AND role <> 'admin' AND status = 'active' AND suspended_at IS NULL)`,
		id, sessionID(r), admin.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "this account cannot be impersonated", http.StatusConflict)
		return
	}
	s.events.add(logAdmin, admin.Username+" a pris la place de "+target, s.clientIP(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStopImpersonation(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE sessions SET acting_as = NULL, acting_until = NULL WHERE id = ?`, sessionID(r)); err != nil {
		serverError(w, err)
		return
	}
	if u.ImpersonatedBy != "" {
		s.events.add(logAdmin, u.ImpersonatedBy+" a rendu la place de "+u.Username, s.clientIP(r))
	}
	w.WriteHeader(http.StatusNoContent)
}
