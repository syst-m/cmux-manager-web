package api

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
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
// A middleware that naively counted every request would count attempts the handler rejected — bad
// bodies, 404s, 409s — under a route name the event never carries. The auditWrite wrapper below
// closes that objection from the other side: it defers the commit until after the handler answers,
// so only a write that actually succeeded is counted — and a handler that forgot recordAction is
// covered by the generic row rather than silently unaudited.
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
	ev = r.stampAudit(req, ev)
	// F-07: when the request went through a write row's auditWrite wrapper, the event is staged
	// for the wrapper to commit — once, after the handler returns — instead of being appended
	// here. One event per successful write row however many handlers staged into it.
	if sink := auditSinkFrom(req.Context()); sink != nil {
		sink.add(ev)
		return
	}
	// No wrapper: a caller invoking the handler directly (a unit test does exactly this).
	r.commitAudit(req.Context(), []logx.AuditEvent{ev})
}

// stampAudit fills the transport fields the §6.2 schema declares but the event's author does not
// know — the request id, user agent, and source IP — from the request.
func (r *Router) stampAudit(req *http.Request, ev logx.AuditEvent) logx.AuditEvent {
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
	return ev
}

// commitAudit is where both sinks are finally fed: store.AuditRepository.Append gets the record,
// cmxweb_actions_total is incremented with the event's own action/actor/session as the label
// values. The nil-Store guard gates BOTH sinks (WP20 finding 3): every counted action is an
// audited one, and every audited action is counted — in a nil-Store deployment the pair is
// consistently empty, the same deployment whose /api/v1/audit answers 501.
func (r *Router) commitAudit(ctx context.Context, events []logx.AuditEvent) {
	if r.deps.Store == nil {
		return
	}
	for _, ev := range events {
		metrics.IncAction(ev.Action, ev.Actor, ev.Session)
		_ = r.deps.Store.Audit().Append(ctx, ev)
	}
}

// ——— the router-enforced audit (the audit's F-07) ———
//
// Auditing used to be per-handler opt-in: recordAction was called from exactly five call sites, and
// the next write endpoint that forgot it was silently unaudited — the control model says "every exec
// is audited" and "every mutation carries an audit event", and nothing structural made that true.
//
// handlers() now wraps every write-method row: auditWrite installs a per-request sink, lets the
// gate and the handler run inside it, and commits afterwards. A handler that staged events (the five
// call sites) has its events committed as-is. A handler that staged none but answered 2xx — every
// write endpoint that does not know the audit vocabulary today — gets one generic row built from the
// request. A write the handler rejected (400/401/404/409/501) staged nothing and answered non-2xx,
// so it produces nothing: the same rule recordAction's comment always argued for ("the mutation has
// actually happened"), now enforced at the row instead of trusted at the call site.

type auditSinkKey struct{}

// requestAuditSink collects the audit events one request's handler stages through recordAction, and
// carries the one fact the wrapper cannot derive from the request: the subject a handler established
// from the request's outcome (WP36).
type requestAuditSink struct {
	mu      sync.Mutex
	events  []logx.AuditEvent
	subject *auth.Subject
}

func (s *requestAuditSink) add(ev logx.AuditEvent) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *requestAuditSink) drain() []logx.AuditEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.events
	s.events = nil
	return out
}

func auditSinkFrom(ctx context.Context) *requestAuditSink {
	sink, _ := ctx.Value(auditSinkKey{}).(*requestAuditSink)
	return sink
}

// resolve records the subject the handler established from the request's outcome — the login case:
// the request arrives anonymously, Local.Authenticate or the OIDC exchange produces the subject, and
// the handler hands that subject to the write here. Nil until a handler resolves one; the wrapper
// reads it when it builds the generic row.
func (s *requestAuditSink) resolve(sub auth.Subject) {
	s.mu.Lock()
	s.subject = &sub
	s.mu.Unlock()
}

// resolved returns the subject a handler resolved, or nil when none was handed over.
func (s *requestAuditSink) resolved() *auth.Subject {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subject
}

// setAuditSubject is the handler-facing half of the seam: a handler whose write row's actor is only
// known from the outcome — login — hands the resolved subject to the audit write, so the wrapper's
// generic row names the person who just authenticated instead of re-deriving an actor from the
// request it was handed. Why the request cannot supply it: auditWrite is wrapped *around* the auth
// gate, so the request object the wrapper holds is the one from before the gate's subject wrap —
// the subject-carrying re-wrap the middleware makes flows downward into the handler and never back
// up. That is the mechanism behind the pre-WP36 `"actor": {}`: routerAuditEvent's actorFrom read the
// pre-gate request, SubjectFrom missed, and the row named nobody. A no-op outside a wrapper (a unit
// test calling the handler directly), which is correct — the direct caller owns the row.
func (r *Router) setAuditSubject(req *http.Request, sub auth.Subject) {
	if sink := auditSinkFrom(req.Context()); sink != nil {
		sink.resolve(sub)
	}
}

// auditWrite wraps one write row's handler (under the auth gate, above it never matters — a 401
// produces no event either way) so the router, not the handler, owns the audit row.
func (r *Router) auditWrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx := req.Context()
		sink := &requestAuditSink{}
		req = req.WithContext(context.WithValue(ctx, auditSinkKey{}, sink))
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, req)
		events := sink.drain()
		if len(events) == 0 && is2xx(rec.statusOr()) {
			events = []logx.AuditEvent{r.routerAuditEvent(req, rec)}
		}
		r.commitAudit(ctx, events)
	})
}

// routerAuditEvent is the generic row the wrapper writes for a successful write handler that staged
// no event of its own: the action derived from the request path ("sessions.restart", "config.env"),
// the actor from the auth subject — or from the subject the handler resolved via setAuditSubject,
// when the request itself cannot carry one (WP36) — the concrete path as the target.
//
// WP41 item 4: the row also carries DryRun, read off the response's X-DryRun header — the marker
// writeGate sets on §1.7's plan arm. Since WP38 the SPA makes two calls per gated action, the
// dry-run probe and the confirmed replay, and a row that cannot tell a price from an execution
// makes the log unable to answer "did this actually happen?". The response header is the source,
// not the request's ?dryRun parameter: the parameter is the client's wish, and a handler that
// ignores it and executes anyway (login/local today — it never went through writeGate) would be
// recorded as priced. The response says what the handler did. This is data logx.AuditEvent already
// carried; the half that needs a schema change is the wire's — dto.AuditEntry has no dryRun field
// and store.AuditDTO drops the flag, so GET /audit cannot yet show it, which is WP40's next-wave
// question.
func (r *Router) routerAuditEvent(req *http.Request, rec *responseRecorder) logx.AuditEvent {
	actor, mode := actorFrom(req)
	if sink := auditSinkFrom(req.Context()); sink != nil {
		if sub := sink.resolved(); sub != nil {
			actor, mode = actorOf(*sub)
		}
	}
	action := auditActionForPath(req.URL.Path)
	ev := logx.AuditEvent{
		Event:     action,
		Action:    action,
		Actor:     actor,
		ActorMode: mode,
		Target:    req.URL.Path,
		Result:    "ok",
		DryRun:    rec.Header().Get("X-DryRun") == "true",
	}
	if id := pathParam(req, "id"); id != "" {
		ev.Session = id
	}
	return r.stampAudit(req, ev)
}

// auditActionForPath derives the fallback action name: the request path minus the /api/v1/
// prefix, with wildcard and parameter segments dropped and the rest joined by dots —
// "/api/v1/sessions/x/restart" reads "sessions.restart".
func auditActionForPath(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/"), "/")
	segs := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "*" || strings.HasPrefix(p, "{") {
			continue
		}
		segs = append(segs, p)
	}
	if len(segs) == 0 {
		return "api.write"
	}
	return strings.Join(segs, ".")
}

// isWriteMethod reports whether a table row's method is a mutation verb — the rows the auditWrite
// wrapper covers. A method-less row (the SPA shell) is not one.
func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func is2xx(status int) bool { return status >= 200 && status < 300 }
