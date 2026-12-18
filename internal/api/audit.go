package api

import (
	"net/http"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// audit.go — api.md §10 (v1.1): the audit log, filtered and paginated.
//
// v1's sink is the log line (logx.AuditEvent, which store.AuditRepository takes as its record type so
// v1 and v1.1 pass the same value to either sink); the route exists now so the read surface is fixed
// before the Postgres table gives it real history. The projection to dto.AuditEntry is store.AuditDTO
// rather than a local one — the same reason the config-history handler uses store.ConfigRevisionDTO:
// one projection shared by the list and any future single-record endpoint.

// handleAudit is GET /api/v1/audit (api.md §10, admin): entries newest-first, filterable by actor,
// session, action and time window.
func (r *Router) handleAudit(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	q := req.URL.Query()
	from, err := parseTimestamp(q.Get("from"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "from: %v", err)
		return
	}
	to, err := parseTimestamp(q.Get("to"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "to: %v", err)
		return
	}
	events, total, err := r.deps.Store.Audit().List(req.Context(), store.AuditQuery{
		Actor:  q.Get("actor"),
		Action: q.Get("action"),
		// The spec's filter is `session` (components/parameters/SessionIDQuery), not `sessionId`,
		// which is the path form — the two spellings are deliberate and the query one is this.
		Session: q.Get("session"),
		From:    from,
		To:      to,
		Limit:   limit(req),
		Cursor:  q.Get("cursor"),
	})
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	body := dto.AuditListResponse{TotalCount: int64(total)}
	for _, ev := range events {
		body.Items = append(body.Items, store.AuditDTO(ev))
	}
	body.NextCursor = cursor(total, len(events))
	_ = writeDTO(w, req, http.StatusOK, body)
}
