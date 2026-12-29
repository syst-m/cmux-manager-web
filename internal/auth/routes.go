package auth

import (
	"fmt"
	"net/http"
	"strings"
)

// Group names one gate in the route-group table (docs/api.md §2.1). The group a request matched is
// also the `route_group` label on cmxweb_http_requests_total (docs/observability.md §1.2), so the
// table is the single source for both "which gate" and "which series".
type Group string

const (
	// GroupOpen is the unconditional set: the four probe paths plus the two login redirects. No
	// credentials, ever — a distroless image has no exec probes, so liveness must be HTTP and kubelet
	// sends no Authorization header (architecture.md §3, api.md §2).
	GroupOpen Group = "open"
	// GroupMetrics is /metrics, scraped by the ServiceMonitor with no token; its gate is
	// --auth-metrics rather than --auth so a hardened install can gate it without gating the probes.
	GroupMetrics Group = "metrics"
	// GroupApp is the SPA, its assets, and every /api/v1 endpoint; its gate is --auth.
	GroupApp Group = "app"
)

// Route is one row of the table: a method+path pattern, the group that gates it, and the role the
// endpoint requires once the caller is authenticated.
//
// Path uses the net/http (Go 1.22+) ServeMux pattern syntax — literal segments, {name} wildcards,
// and a trailing /* subtree — so the same string that decides the gate is the string handed to
// mux.Handle. A table entry and a registered route that disagree would be a second source of truth,
// and Register below refuses to start with one.
//
// Method is an HTTP verb, or "" for a pattern with no method constraint (the SPA subtree, which
// answers GET and HEAD from one handler).
//
// Role is the api.md §3 "Role" column: the minimum role for the endpoint, empty for endpoints with
// no role requirement (probes, /metrics, the login entry points, the SPA shell). api.md §2.6 makes
// it load-bearing — a read-only caller POSTing /sessions/{id}/restart gets 403 with
// details.requiredRole "member", not a generic auth failure — so it is data on the row rather than
// something each handler re-derives from its verb.
type Route struct {
	Method string
	Path   string
	Group  Group
	Role   Role
}

// Table is the route-group table. api.md §2: "a table of route groups, not one global middleware" —
// the open paths are a declared set, not the complement of an exclusion list, which is how a gated
// /healthz happens.
type Table []Route

// Default returns the v1 table: the 55 paths api/openapi.yaml declares, the SPA shell trio
// (`/`, `/assets/*`, `/api/openapi.yaml`) among them — WP40 declared all three after the spec
// covered only the 46 API paths and the table carried three routes the spec did not describe. WP101
// took the table 50 → 52 paths with M8's three tenancy routes (index rows 41–43); WP106 took it
// 52 → 54 with the M9 provisioning pair and M10's four-row terminal family (index rows 44–49);
// wp-users-rbac took it 54 → 55 with the machine-owner pair (index rows 50–51);
// the row count overall (63 after wp-users-rbac, up from 61) is what internal/api's Register check
// and router test assert.
//
// The group assignment follows api.md §2.1's table with one documented addition: /login and
// /login/callback exist in the spec and in the OIDC flow (§2.2) but in none of the table's rows.
// They are declared open here because a gated login page cannot authenticate anyone — the flow it
// starts is what produces the credential — and the spec attaches no security requirement to them.
// The gap is reported in the WP6 FOLLOW-UPS rather than patched in api.md, which this wave reads
// only.
func Default() Table {
	return Table{
		// --- open: probes (api.md §2.1 row 1) + the login entry points (§2.2, §2.3) -------
		{Method: http.MethodGet, Path: "/healthz", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/api/v1/healthz", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/readyz", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/api/v1/readyz", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/login", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/login/callback", Group: GroupOpen},
		// POST /api/v1/login/local is the local-credential login (§2.3). The spec marks it
		// app; it is declared open here because a gated login route answers 401 to the very
		// request whose job is to produce the credential. The deviation is recorded in
		// api.router_test.go's specGroupDeviations, beside the two OIDC rows above. It used to
		// sit in the app block below, which made the endpoint unreachable in every auth mode.
		{Method: http.MethodPost, Path: "/api/v1/login/local", Group: GroupOpen},

		// --- metrics: gated by --auth-metrics, not --auth (api.md §2.1 row 2) -------------
		{Method: http.MethodGet, Path: "/metrics", Group: GroupMetrics},

		// --- app: the SPA and its assets ---------------------------------------------------
		{Method: "", Path: "/", Group: GroupApp},
		{Method: "", Path: "/assets/*", Group: GroupApp},

		// The embedded spec itself (WP6 contract 1: "Serve api.OpenAPIYAML at the path api.md
		// specifies"). api.md names no such path — the gap is recorded in the WP6 FOLLOW-UPS — so the
		// path here is the one the repo's own layout implies, api/openapi.yaml served from its own
		// filename. It sits in the app group rather than the open one: §2.1's open set is a closed
		// list of six routes and adding a seventh would edit the spec in code.
		{Method: http.MethodGet, Path: "/api/openapi.yaml", Group: GroupApp},

		// --- app: auth ---------------------------------------------------------------------
		// GET /api/v1/me is the whoami read (api.md §2.7, index row 39): every authenticated
		// role passes — a credential always resolves to at least read-only.
		{Method: http.MethodGet, Path: "/api/v1/me", Group: GroupApp, Role: RoleReadOnly},

		// POST /api/v1/logout is the logout (api.md §2.8, index row 40): the caller's own
		// session revoked server-side and its cookie expired client-side — SessionStore.Logout,
		// the combined method. App group, not open: an open logout answers 200 to an
		// unauthenticated request while revoking nothing. Any authenticated role ends its own
		// session, so the role floor is read-only.
		{Method: http.MethodPost, Path: "/api/v1/logout", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/version", Group: GroupApp, Role: RoleReadOnly},

		// --- app: sessions -----------------------------------------------------------------
		{Method: http.MethodGet, Path: "/api/v1/sessions", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/events", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/containers", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/stats", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/metrics", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/connect", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/drift", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/config", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/logs", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}/restart", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}/rollout", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}/scale", Group: GroupApp, Role: RoleMember},
		// --- app: machine owner (wp-users-rbac) — the cmux.io/owner stamp as a read/write pair,
		// index rows 50–51. The read is a read (R): whoever may read the machine may read who its
		// stamp names. The write is administrative (A): it belongs to the users surface, next to the
		// role and grant writes, not to the machine's own lifecycle. Both sit behind sessionPod's
		// 404 ruling — a scoped caller outside the machine's namespace never learns it exists.
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/owner", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodPut, Path: "/api/v1/sessions/{id}/owner", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/keys", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodPut, Path: "/api/v1/sessions/{id}/keys/authorized", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}/keys/host:regenerate", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}/secrets/{key}:reveal", Group: GroupApp, Role: RoleAdmin},
		// --- app: M9 provisioning (WP106) — the pair on the bare session path, index rows 44–45 ----
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodDelete, Path: "/api/v1/sessions/{id}", Group: GroupApp, Role: RoleMember},

		// --- app: config -------------------------------------------------------------------
		{Method: http.MethodGet, Path: "/api/v1/config/env", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/config/files", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/config/history", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodGet, Path: "/api/v1/config/history/{revId}/diff", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPut, Path: "/api/v1/config/env/{key}", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPut, Path: "/api/v1/config/files/{name}", Group: GroupApp, Role: RoleAdmin},

		// --- app: leases (v1.1) ------------------------------------------------------------
		{Method: http.MethodPost, Path: "/api/v1/sessions/{id}/leases", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/leases", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPost, Path: "/api/v1/leases/{leaseId}:revoke", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPost, Path: "/api/v1/leases/{leaseId}:rotate", Group: GroupApp, Role: RoleAdmin},

		// --- app: users & audit (v1.1) -----------------------------------------------------
		{Method: http.MethodGet, Path: "/api/v1/users", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPut, Path: "/api/v1/users/{id}/role", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodGet, Path: "/api/v1/users/{id}/tokens", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPost, Path: "/api/v1/users/{id}/tokens", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodDelete, Path: "/api/v1/users/{id}/tokens/{tokenId}", Group: GroupApp, Role: RoleAdmin},
		// --- app: M8 tenancy (WP101) — the namespace-grant family, index rows 41–43 ----------
		{Method: http.MethodGet, Path: "/api/v1/users/{id}/namespaces", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPost, Path: "/api/v1/users/{id}/namespaces", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodDelete, Path: "/api/v1/users/{id}/namespaces/{namespace}", Group: GroupApp, Role: RoleAdmin},

		// --- app: M10 the terminal index (WP106) — D6's /api/v1/terminals/*, index rows 46–49 -----
		{Method: http.MethodPost, Path: "/api/v1/terminals", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodGet, Path: "/api/v1/terminals", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodGet, Path: "/api/v1/terminals/{id}", Group: GroupApp, Role: RoleMember},
		{Method: http.MethodDelete, Path: "/api/v1/terminals/{id}", Group: GroupApp, Role: RoleMember},

		{Method: http.MethodGet, Path: "/api/v1/audit", Group: GroupApp, Role: RoleAdmin},

		// --- app: Prometheus proxy (api.md §11) --------------------------------------------
		{Method: http.MethodGet, Path: "/api/v1/query", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/query_range", Group: GroupApp, Role: RoleReadOnly},

		// --- app: WebSocket streams (api.md §13) -------------------------------------------
		{Method: http.MethodGet, Path: "/api/v1/ws/live", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/ws/logs", Group: GroupApp, Role: RoleReadOnly},
		{Method: http.MethodGet, Path: "/api/v1/ws/exec", Group: GroupApp, Role: RoleMember},
	}
}

// MuxPattern renders the row as a net/http pattern: "GET /api/v1/sessions", or the bare path when
// the row constrains no method. The path goes through muxPath, which is where the two spec-vs-grammar
// translations live; the row itself keeps the spec's spelling so the table stays the spec's mirror
// (which is what internal/api's router test asserts against).
func MuxPattern(r Route) string {
	p := muxPath(r.Path)
	if r.Method == "" {
		return p
	}
	return r.Method + " " + p
}

// muxPath is a row's path in the form ServeMux accepts, and the single place the spec's spelling is
// translated into Go's grammar. Two rewrites are needed and both are documented here rather than
// scattered over the router:
//
//  1. a `{name}:verb` segment is cut back to `{name}`. Go's grammar requires a wildcard to fill its
//     whole segment, so the spec's /api/v1/leases/{leaseId}:revoke and
//     /api/v1/sessions/{id}/secrets/{key}:reveal (api.md §1.1's `:verb` shape) are not patterns at all
//     and ServeMux.Handle panics on them; the URL cannot be registered literally either, because braces
//     are never literal. The verb then arrives inside the captured value — the mux matches
//     /api/v1/leases/abc:revoke with leaseId="abc:revoke" — and api's pathParam/pathValueAction split
//     it back apart.
//  2. a trailing `/*` becomes Go's subtree form `/`. `/*` is the spelling the repo's docs and every
//     pre-1.22 router use, but in Go 1.22's grammar the `*` is only valid as the final segment of a
//     rooted subtree written with a trailing slash: `/assets/*` is a pattern whose last segment is the
//     literal `*`, so it matches the single path "/assets/*" and nothing else (checked against
//     net/http.ServeMux, which served 404 for /assets/index.css while `/assets/` served it).
//
// Every other path is returned unchanged.
func muxPath(path string) string {
	path = stripCustomMethod(path)
	if strings.HasSuffix(path, "/*") {
		path = strings.TrimSuffix(path, "*") // "/assets/*" → "/assets/"
	}
	return path
}

// stripCustomMethod cuts a `{name}:verb` segment back to `{name}` and leaves every other segment
// alone: a well-formed wildcard already ends at its brace, a plain literal has no brace to end at,
// and a segment like `{name}x` is left as it is so the mux reports it as the invalid pattern it is
// instead of silently rewriting a path nobody specified.
func stripCustomMethod(path string) string {
	segs := strings.Split(path, "/")
	changed := false
	for i, seg := range segs {
		if !strings.HasPrefix(seg, "{") || strings.HasSuffix(seg, "}") {
			continue
		}
		end := strings.Index(seg, "}")
		if end < 0 || !strings.Contains(seg[end:], ":") {
			continue
		}
		segs[i], changed = seg[:end+1], true
	}
	if !changed {
		return path
	}
	return strings.Join(segs, "/")
}

// Lookup returns the row a request matched. The bool is false for a path the table does not
// describe, which is a 404 and not an auth decision; the table's completeness is enforced at
// startup by Register, so false here means the mux and the table disagree.
//
// It takes two passes, because the mux does: the first answers the rows as written, and the
// second gives the `/` row the catch-all role ServeMux already gives it (F-02). A deep link the
// client routes on its own — /machines/x, /settings — is served by the pattern `/`'s handler, and
// without the second pass Lookup misses, AuthenticateGroup answers RouteError, and the gate hands
// an unauthenticated request straight to handleSPA: `/` gated, `/machines/x` not. So a miss under
// a top-level segment that no row claims resolves to the root row. A miss under a *claimed*
// segment (/api/v1/typo, /healthz/x, /api/v1/sessions/a/b) stays a miss: that path can only have
// been an endpoint, and RouteError is still the routing answer that turns the mux's hit on `/`
// into handleSPA's JSON 404.
func (t Table) Lookup(method, path string) (Route, bool) {
	// First pass: the rows as written. matchPath's `len > 1` guard keeps the `/` row from
	// answering anything here — that is what stops it from taking /api/v1/version's role with it.
	for _, r := range t {
		if r.Method != "" && !strings.EqualFold(r.Method, method) {
			continue
		}
		if matchPath(r.Path, path) {
			return r, true
		}
	}
	// Second pass: the root row, if the table has one (it does; a table built without it keeps
	// Lookup's old shape). Build the claimed top-level segment set on the way.
	var root Route
	haveRoot := false
	claimed := make(map[string]bool)
	for _, r := range t {
		// No method filter here: a segment is claimed by the table no matter which verb owns its
		// row, and "PROPFIND /healthz" resolving to the shell row would be the same bypass with a
		// different verb. Only the root row itself answers the request's method — which it always
		// does, being the table's one method-less `/` row.
		p := muxPath(r.Path)
		if p == "/" {
			root, haveRoot = r, true
		}
		if seg := firstSegment(p); seg != "" {
			claimed[seg] = true
		}
	}
	if !haveRoot {
		return Route{}, false
	}
	if seg := firstSegment(path); seg != "" && claimed[seg] {
		return Route{}, false
	}
	return root, true
}

// firstSegment is the path's first non-empty segment: "/assets/" → "assets", "/api/v1/x" → "api",
// "/" → "". It is both sides of Lookup's claimed-set test — applied to a row's path to build the
// set, applied to a request path to ask whether any row claims it.
func firstSegment(path string) string {
	seg := strings.TrimPrefix(path, "/")
	if i := strings.IndexByte(seg, '/'); i >= 0 {
		seg = seg[:i]
	}
	return seg
}

// GroupFor returns the group a request matched; it is Lookup's one-word form for callers that only
// need the label (the metrics middleware) or the gate (the auth middleware).
func (t Table) GroupFor(method, path string) (Group, bool) {
	r, ok := t.Lookup(method, path)
	if !ok {
		return "", false
	}
	return r.Group, true
}

// matchPath reports whether an actual request path matches one pattern: exact, a {name} segment
// (any single non-empty segment), or a trailing-slash subtree.
//
// The pattern goes through muxPath first, so Lookup answers the same question the mux does: for the
// spec's /api/v1/leases/{leaseId}:revoke the registered pattern is /api/v1/leases/{leaseId}
// (MuxPattern's documented translation), and matching the spec's spelling segment-for-segment would
// compare `{leaseId}:revoke` against `abc:revoke` and report a route the router does serve as missing.
func matchPath(pattern, path string) bool {
	pattern = muxPath(pattern)
	if pattern == path {
		return true
	}
	if strings.HasSuffix(pattern, "/") {
		// A rooted subtree: Go's `/assets/` matches every path under /assets/. The `len > 1` guard is
		// the one place the table is deliberately narrower than the mux: Go's `/` is the global
		// catch-all, but the table's `/` row is the SPA shell, and letting it match
		// /api/v1/version would make Lookup answer the shell's row (no role) for an endpoint that has
		// its own row and its own role. The mux still routes those paths — to `/`, whose handler
		// answers them — and auth.RouteError is what turns that into a 404 instead of a 500. Lookup
		// restores the catch-all in its second pass, which is what makes deep links (/machines/x)
		// resolve to the shell row while /api/v1/typo under a claimed segment stays a miss.
		return len(pattern) > 1 && strings.HasPrefix(path, pattern)
	}
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	ss := strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(ss) {
		return false
	}
	for i, seg := range ps {
		if len(seg) > 1 && seg[0] == '{' && seg[len(seg)-1] == '}' {
			if ss[i] == "" {
				return false
			}
			continue
		}
		if seg != ss[i] {
			return false
		}
	}
	return true
}

// Register installs every row on mux with the matching handler from handlers, keyed by MuxPattern.
//
// It exists so the table and the mux cannot drift: a row with no handler is a startup error, and so
// is a handler with no row. That is the M3 contract — add an endpoint to the spec, add the row and
// the handler, and the router fails loudly if either is missing. The alternative is a 404 that looks
// like a routing bug.
//
// Two rows may share one pattern — POST …/{leaseId}:revoke and …:rotate both normalise to
// POST /api/v1/leases/{leaseId} (MuxPattern), and ServeMux panics if a pattern is registered twice —
// so a shared pattern is registered once. No handler-identity comparison is needed to justify the
// sharing: handlers[key] is one map value per key, so every row that collides on a pattern has
// already resolved to the same handler before Register ever sees it. (WP19 finding 4: the old
// `cur != prev` check via reflect.Value.Pointer could only ever be false — handlers come from a
// map[string]http.Handler, identical key, identical value — and reflected badly on any handler that
// was a struct value rather than a func, since .Pointer() panics on struct-kind values.)
func (t Table) Register(mux *http.ServeMux, handlers map[string]http.Handler) error {
	if mux == nil {
		return fmt.Errorf("auth: Register called with a nil ServeMux")
	}
	registered := make(map[string]bool, len(t))
	for _, r := range t {
		key := MuxPattern(r)
		h, ok := handlers[key]
		if !ok || h == nil {
			return fmt.Errorf("auth: route %s (group %s) has no handler", key, r.Group)
		}
		if registered[key] {
			continue // a shared pattern, one handler: register it once.
		}
		registered[key] = true
		mux.Handle(key, h)
	}
	return nil
}
