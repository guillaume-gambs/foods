// Package server implements the JSON API and serves the static frontend.
package server

import (
	"database/sql"
	"net/http"
	"time"
)

// Server holds the dependencies shared by the HTTP handlers.
type Server struct {
	db           *sql.DB
	staticDir    string
	cookieSecure bool
	trustProxy   bool
	started      time.Time
	events       *eventLog

	apiLimit      *limiter // every API call, per IP
	loginLimit    *limiter // failed logins per IP and per username, failed password confirmations per user
	registerLimit *limiter // account requests, per IP
	ratingLimit   *limiter // per user
	createLimit   *limiter // suggestions, families, invitations and friend requests, counted apart, per user
}

// New builds a Server. cookieSecure should be true in production (behind the
// HAProxy TLS terminator) and false for plain-HTTP local runs. trustProxy makes
// rate limiting use X-Forwarded-For; enable it only behind a proxy that sets it.
func New(db *sql.DB, staticDir string, cookieSecure, trustProxy bool) *Server {
	return &Server{
		db: db, staticDir: staticDir, cookieSecure: cookieSecure, trustProxy: trustProxy,
		started: time.Now(), events: newEventLog(db),
		apiLimit:      newLimiter("appels à l'API", 600, time.Minute),
		loginLimit:    newLimiter("connexions ratées", 5, 15*time.Minute),
		registerLimit: newLimiter("demandes de compte", 5, 24*time.Hour),
		ratingLimit:   newLimiter("notes", 240, time.Minute),
		createLimit:   newLimiter("suggestions et invitations", 30, time.Hour),
	}
}

// Handler returns the root http.Handler: /api/* routes plus the static frontend.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/profiles", s.handleProfiles)
	mux.HandleFunc("GET /api/categories", s.handleCategories)
	mux.HandleFunc("GET /api/foods", s.handleFoods)

	// Auth
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("POST /api/register", s.handleRegister)
	mux.HandleFunc("POST /api/password", s.handleChangePassword)
	mux.HandleFunc("PUT /api/email", s.handleChangeEmail)
	mux.HandleFunc("PUT /api/settings", s.handleSettings)

	// Ratings (write)
	mux.HandleFunc("PUT /api/foods/{id}/rating", s.handlePutRating)
	mux.HandleFunc("GET /api/profiles/{slug}/history", s.handleHistory)
	mux.HandleFunc("GET /api/export", s.handleExport)

	// Comparison and families
	mux.HandleFunc("GET /api/compare", s.handleCompare)
	mux.HandleFunc("GET /api/families", s.handleFamilies)
	mux.HandleFunc("POST /api/families", s.handleCreateFamily)
	mux.HandleFunc("PUT /api/families/{id}", s.handleRenameFamily)
	mux.HandleFunc("DELETE /api/families/{id}", s.handleDeleteFamily)
	mux.HandleFunc("POST /api/families/{id}/accept", s.handleAcceptInvitation)
	mux.HandleFunc("POST /api/families/{id}/members", s.handleInvite)
	mux.HandleFunc("POST /api/families/{id}/head-request", s.handleRequestHead)
	mux.HandleFunc("PUT /api/families/{id}/members/{member}", s.handleSetRole)
	mux.HandleFunc("DELETE /api/families/{id}/members/{member}", s.handleRemoveMember)

	// Friends ({id} is the other person's profile)
	mux.HandleFunc("GET /api/friends", s.handleFriends)
	mux.HandleFunc("POST /api/friends", s.handleAddFriend)
	mux.HandleFunc("POST /api/friends/{id}/accept", s.handleAcceptFriend)
	mux.HandleFunc("DELETE /api/friends/{id}", s.handleRemoveFriend)

	// Game
	mux.HandleFunc("GET /api/records", s.handleRecords)
	mux.HandleFunc("POST /api/records", s.handleSaveRecord)

	// Suggestions
	mux.HandleFunc("GET /api/suggestions", s.handleSuggestions)
	mux.HandleFunc("POST /api/suggestions", s.handleCreateSuggestion)
	mux.HandleFunc("POST /api/suggestions/{id}/accept", s.handleAcceptSuggestion)
	mux.HandleFunc("POST /api/suggestions/{id}/reject", s.handleRejectSuggestion)

	// Admin
	mux.HandleFunc("POST /api/foods", s.handleCreateFood)
	mux.HandleFunc("POST /api/profiles", s.handleCreateProfile)
	mux.HandleFunc("POST /api/users", s.handleCreateUser)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	mux.HandleFunc("DELETE /api/logs", s.handleDeleteLogs)
	mux.HandleFunc("GET /api/admin/guide", s.handleAdminGuide)
	mux.HandleFunc("GET /api/head-requests", s.handleHeadRequests)
	mux.HandleFunc("POST /api/head-requests/{id}/accept", s.handleAcceptHead)
	mux.HandleFunc("POST /api/head-requests/{id}/reject", s.handleRejectHead)
	mux.HandleFunc("GET /api/users", s.handleUsers)
	mux.HandleFunc("POST /api/users/{id}/impersonate", s.handleImpersonate)
	mux.HandleFunc("POST /api/impersonation/stop", s.handleStopImpersonation)
	mux.HandleFunc("POST /api/users/{id}/suspend", s.handleSuspendUser)
	mux.HandleFunc("POST /api/users/{id}/reactivate", s.handleReactivateUser)
	mux.HandleFunc("POST /api/users/{id}/reset-password", s.handleResetPassword)
	mux.HandleFunc("DELETE /api/users/{id}", s.handleDeleteUser)
	mux.HandleFunc("GET /api/registrations", s.handleRegistrations)
	mux.HandleFunc("GET /api/requests/history", s.handleRequestHistory)
	mux.HandleFunc("POST /api/registrations/{id}/approve", s.handleApproveRegistration)
	mux.HandleFunc("POST /api/registrations/{id}/reject", s.handleRejectRegistration)

	mux.Handle("/", http.FileServer(http.Dir(s.staticDir)))
	return protect(s.limitAPI(s.withUser(guardImpersonation(mux))))
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	// Reads a table: a ping succeeds even when the file is damaged.
	var foods int
	if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM foods`).Scan(&foods); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

type profile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}
