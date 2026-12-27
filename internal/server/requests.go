package server

import "net/http"

type processedRequest struct {
	Kind        string `json:"kind"` // "account", "suggestion" or "head"
	Name        string `json:"name"`
	Detail      string `json:"detail"`
	Status      string `json:"status"`
	RequestedAt string `json:"requested_at"`
	RequestedBy string `json:"requested_by"`
	ReviewedAt  string `json:"reviewed_at"`
	ReviewedBy  string `json:"reviewed_by"`
}

// handleRequestHistory lists the requests (accounts, foods, family heads) that
// were accepted or rejected, latest decision first.
func (s *Server) handleRequestHistory(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	list, err := queryAll(r.Context(), s.db, func(v *processedRequest) []any {
		return []any{&v.Kind, &v.Name, &v.Detail, &v.Status, &v.RequestedAt,
			&v.RequestedBy, &v.ReviewedAt, &v.ReviewedBy}
	}, `
		SELECT * FROM (
			SELECT 'account', q.display_name, q.username, q.status, q.requested_at, '',
			       COALESCE(q.reviewed_at, '') AS reviewed_at, COALESCE(a.username, '')
			FROM account_requests q LEFT JOIN users a ON a.id = q.reviewed_by
			WHERE q.status <> 'pending'
			UNION ALL
			SELECT 'suggestion', g.name, COALESCE(g.category_name, ''), g.status, g.created_at,
			       COALESCE(u.username, ''), COALESCE(g.reviewed_at, ''), COALESCE(a.username, '')
			FROM suggestions g
			LEFT JOIN users u ON u.id = g.created_by
			LEFT JOIN users a ON a.id = g.reviewed_by
			WHERE g.status <> 'pending'
			UNION ALL
			SELECT 'head', h.member_name, h.family_name, h.status, h.created_at,
			       COALESCE(u.username, ''), COALESCE(h.reviewed_at, ''), COALESCE(a.username, '')
			FROM head_requests h
			LEFT JOIN users u ON u.id = h.requested_by
			LEFT JOIN users a ON a.id = h.reviewed_by
			WHERE h.status <> 'pending'
		) ORDER BY reviewed_at DESC LIMIT 200`)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, list)
}
