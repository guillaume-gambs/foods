package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
)

// protect refuses requests sent by other sites, subdomains included, and tells
// the browser to run only our own scripts, never to show the site in a frame, and
// what it may keep.
func protect(next http.Handler) http.Handler {
	sameOrigin := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		// Files are checked again at each visit, so that an update never mixes old and
		// new scripts. API answers, private for some, are never kept.
		cache := "no-cache"
		if strings.HasPrefix(r.URL.Path, "/api/") {
			cache = "no-store"
		}
		h.Set("Cache-Control", cache)
		sameOrigin.ServeHTTP(w, r)
	})
}

// limitAPI caps the API calls of each IP. Static files and the health check,
// which must keep answering, are left out.
func (s *Server) limitAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/healthz" &&
			!s.allow(w, r, s.apiLimit, s.clientNetwork(r)) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

const accountHeader = "X-Account-Id"

type userKeyType struct{}

// withUser resolves the session once, for the whole request. Whatever happens to
// the session meanwhile, the checks and the action concern the same user.
//
// The page tells in accountHeader who it was opened for. If the browser has since
// logged out or changed account in another tab, it gets 401 rather than data, or
// changes, of somebody else.
func (s *Server) withUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			u, err := s.sessionUser(r)
			if err != nil {
				serverError(w, err)
				return
			}
			if id := r.Header.Get(accountHeader); id != "" && (u == nil || id != strconv.FormatInt(u.ID, 10)) {
				http.Error(w, "the session has changed", http.StatusUnauthorized)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), userKeyType{}, u))
		}
		next.ServeHTTP(w, r)
	})
}

// currentUser returns the logged-in user, or nil.
func currentUser(r *http.Request) *User {
	u, _ := r.Context().Value(userKeyType{}).(*User)
	return u
}

// guardImpersonation refuses what an admin may not do while acting for a user:
// every change missing from impersonationWrites, and the export.
func guardImpersonation(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		personal := pattern == "GET /api/export"
		read := strings.HasPrefix(pattern, "GET ") || !strings.HasPrefix(r.URL.Path, "/api/")
		if personal || !read && !impersonationWrites[pattern] {
			if u := currentUser(r); u != nil && u.ImpersonatedBy != "" {
				http.Error(w, "not allowed on behalf of a user", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
