package server

import (
	"net/http"
	"net/mail"
	"strings"
)

// normalizeEmail returns the address in the form it is stored and compared, or
// false if it is not a plain address such as lea@example.org.
//
// Nothing proves that the address belongs to its user: the server sends no mail.
// Do not use it to grant access or to identify somebody to others.
func normalizeEmail(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	addr, err := mail.ParseAddress(v)
	if err != nil || addr.Address != v || len(v) > 254 {
		return "", false
	}
	return v, strings.Contains(v[strings.LastIndex(v, "@"):], ".")
}

// handleChangeEmail sets the caller's address. It asks for the password because
// the address is a way to log in.
func (s *Server) handleChangeEmail(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	email, ok := normalizeEmail(body.Email)
	if !ok {
		http.Error(w, "invalid email address", http.StatusBadRequest)
		return
	}
	if !s.confirmPassword(w, r, u, body.Password) {
		return
	}
	_, err := s.db.ExecContext(r.Context(), `UPDATE users SET email = ? WHERE id = ?`, email, u.ID)
	if isUniqueViolation(err) {
		http.Error(w, "this email address is already used", http.StatusConflict)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.logEvent(r, logAccount, "%s a changé son adresse email", u.Username)
	w.WriteHeader(http.StatusNoContent)
}
