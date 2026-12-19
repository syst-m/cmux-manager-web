package api

import (
	"net"
	"net/http"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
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

// recordAction is the audit write path: the five implemented mutation handlers call it after their
// mutation succeeds, and it feeds one event to both sinks — store.AuditRepository.Append gets the
// record, and cmxweb_actions_total is incremented with the event's own action/actor/session as the
// label values. That identity is the contract observability.md §6.2 states twice over ("matches
// cmxweb_actions_total{action=...} exactly", and the action "matches the audit event's action
// field exactly"): the counter is keyed by the same string the audit line carries, so it cannot
// drift from the log it summarises.
//
// This is why the call site is here and not in the HTTP middleware: this is the point where the
// action, the actor and the session target are all in scope and the mutation has actually happened.
// A middleware incrementing the counter would count attempts the handler rejected — bad bodies,
// 404s, 409s — under a route name the event never carries.
//
// The transport fields the §6.2 schema declares but the handler does not know are stamped here from
// the request; the sink mints ID and At when they are empty.
//
// The nil-Store guard gates BOTH sinks (WP20 finding 3). It used to sit after the increment, so a
// nil-Store configuration counted actions the audit log never carried — the counter was the only
// sink left running and the two drifted, the exact failure the contract above exists to prevent.
// The §6.1 precedent that cmxweb_http_requests_total may overlap the request log "by design" does
// not rescue the ungated order: that overlap is total in both directions, because the log pipeline
// is not a nil-able dependency and nothing gates the counter on it. Here both sinks are fed from
// this one function and only one of them was gated. So the invariant is configuration-independent:
// every counted action is an audited one, and every audited action is counted — in a nil-Store
// deployment the pair is consistently empty, the same deployment whose /api/v1/audit answers 501.
func (r *Router) recordAction(req *http.Request, ev logx.AuditEvent) {
	if r.deps.Store == nil {
		return
	}
	metrics.IncAction(ev.Action, ev.Actor, ev.Session)
	if ev.RequestID == "" {
		ev.RequestID = RequestID(req)
	}
	if ev.UserAgent == "" {
		ev.UserAgent = req.UserAgent()
	}
	if ev.SourceIP == "" {
		if host, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
			ev.SourceIP = host
		}
	}
	_ = r.deps.Store.Audit().Append(req.Context(), ev)
}
