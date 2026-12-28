// Package api is the HTTP surface: the mux, the route-group table it registers, and one file per
// resource group (docs/architecture.md §3: "internal/api/  HTTP handlers; one file per resource
// group").
//
// M2's bar for this package is the contract's: "Handlers may return `not implemented` bodies, but the
// routes must all exist and match api/openapi.yaml's paths." (The quote carried the count "45" —
// WP6's number, still true when WP6 wrote it; it was stale from WP8's /me onward and read as a live
// claim by WP40. The count itself now lives in openapi.yaml's header: 55 paths carrying 63
// operations, over 61 unique mux patterns — :revoke and :rotate collapse into one pattern each, and
// the M9/M10 routes WP106 added (index rows 44–49) are six of each.)
// So every route is registered and
// reachable today, the ones whose data already exists (probes, version, the OpenAPI bytes, the SPA,
// /metrics, the Prometheus proxy, the session list and detail, leases, config history, audit, users)
// answer for real, and the rest answer 501 through the same envelope — which is what lets M3 fill
// bodies without redesigning a single signature.
//
// The file layout mirrors the spec's resource groups, not the HTTP verbs:
//
//	router.go      the Router, Deps, and the route→handler table
//	middleware.go  request id, access log, per-route metrics
//	response.go    the JSON write, the §1.3 error envelope, ETag/304, pagination
//	probes.go      /healthz, /readyz (and their /api/v1 aliases)
//	version.go     /api/v1/version
//	openapi.go     the embedded spec bytes
//	spa.go         / and /assets/* — the embedded bundle
//	metrics.go     /metrics — the Prometheus exposition
//	login.go       /login, /login/callback, /api/v1/login/local
//	sessions.go    the 17 session paths (api.md §4)
//	provision.go   POST/DELETE /sessions/{id} — the M9 provisioning pair (WP106)
//	terminals.go   the /api/v1/terminals/* index — M10's reader of the ts_ rows (WP106)
//	config.go      the namespace config surface (api.md §4.9-4.11)
//	leases.go      the v1.1 lease endpoints (api.md §8.2)
//	users.go       users and API tokens (api.md §9), and §2.7's whoami
//	owners.go      the machine-owner pair (wp-users-rbac, index rows 50–51)
//	audit.go       the audit log (api.md §10)
//	query.go       the Prometheus proxy (api.md §11)
//	ws.go          the three WebSocket streams (api.md §13)
package api

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"

	"github.com/syst-m/cmux-manager-web/api"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
	"github.com/syst-m/cmux-manager-web/web"
)

// Deps is everything the router wires: one of each upstream package, plus the two embedded-asset
// seams the contract names.
//
// The asset fields are function-typed rather than the packages themselves so a test can hand the
// router a fake bundle; their defaults are the real imports — contract 1's api.OpenAPIYAML and
// contract 2's web.Assets() / web.Index() — so main.go's wiring is api.NewRouter(api.Deps{…}) with no
// asset arguments at all.
type Deps struct {
	// Table is the route table; empty means auth.Default(), the v1 table. It is a field rather than a
	// fixed call so the table stays the single source of routes: NewRouter registers exactly what the
	// table describes, and Register refuses to start if a row has no handler.
	Table auth.Table

	// Auth is the gate (auth.Config.OnAuthError is set to WriteError so there is one error shape).
	// Required: a router with no authenticator would answer every app route as an anonymous 200.
	Auth *auth.Authenticator
	// Kube is the informer-backed cache — the read path for every session route. Required.
	Kube *kube.Client

	// Collector is the Prometheus proxy behind /api/v1/query, /api/v1/query_range and the session
	// metrics endpoints. Nil makes those routes answer 503 metrics_unavailable, which api.md §11.3
	// reserves for a broken proxy — an unwired proxy is exactly that.
	Collector *collector.Client
	// Issuer is the v1.1 lease service; nil makes the four lease routes answer 501.
	Issuer *lease.Issuer
	// Store is the persistence surface (audit, config history, leases); nil makes the routes that need
	// it answer 501.
	Store store.Store

	// Logger is the api logger; nil means logx.Named(nil, logx.LoggerAPI).
	Logger *slog.Logger

	// Assets defaults to web.Assets (contract 2) and Index to web.Index.
	Assets func() (fs.FS, error)
	Index  func() (string, error)
	// OpenAPI defaults to api.OpenAPIYAML (contract 1).
	OpenAPI []byte
	// TrustedProxies is the proxy CIDR set that may assert a client through X-Forwarded-For
	// (the audit's F-03). Empty falls back to the set auth.Config carried into Deps.Auth, so
	// the two cannot disagree; both empty means no proxy is trusted and the header is ignored.
	TrustedProxies []string
}

// Router is the assembled HTTP surface: the mux, the table it was built from, and the dependencies
// every handler shares.
//
// It is a type rather than a bare *http.ServeMux because handlers need the deps and the mux cannot
// carry them: every handler in this package is a method on *Router, so M3 adds a body to a method
// that already has its dependencies instead of inventing a per-file way to reach the kube client.
type Router struct {
	deps  Deps
	mux   *http.ServeMux
	table auth.Table
	// trustedProxies is the parsed Deps.TrustedProxies: the only peer ranges whose
	// X-Forwarded-For clientIP honours.
	trustedProxies []*net.IPNet
}

// NewRouter builds the router for deps: it registers every path in the route table (auth.Default()
// unless Deps.Table overrides it) and wraps each handler with its group's auth gate and its metrics.
//
// This is the exported signature M3 builds against, and it is deliberately the only way to assemble
// the surface: auth.Table.Register runs at construction and returns an error for a table row with no
// handler, so a route added to the spec without a handler is a startup failure rather than a 404 that
// looks like a routing bug.
func NewRouter(deps Deps) (*Router, error) {
	if deps.Auth == nil {
		return nil, fmt.Errorf("api: NewRouter requires an Authenticator (Deps.Auth)")
	}
	if deps.Kube == nil {
		return nil, fmt.Errorf("api: NewRouter requires a kube Client (Deps.Kube)")
	}
	if deps.Logger == nil {
		deps.Logger = logx.Named(nil, logx.LoggerAPI)
	}
	if deps.Assets == nil {
		deps.Assets = web.Assets
	}
	if deps.Index == nil {
		deps.Index = web.Index
	}
	if len(deps.OpenAPI) == 0 {
		deps.OpenAPI = api.OpenAPIYAML
	}
	table := deps.Table
	if len(table) == 0 {
		table = auth.Default()
	}
	// F-03: one trusted-proxy set, resolved once. Deps.TrustedProxies wins when given; otherwise
	// the set auth.New parsed from auth.Config carries over, so a caller that configured only one
	// of the two still gets it. Both empty = never trust X-Forwarded-For.
	proxies := deps.TrustedProxies
	if len(proxies) == 0 && deps.Auth != nil {
		proxies = make([]string, 0, len(deps.Auth.TrustedProxies))
		for _, block := range deps.Auth.TrustedProxies {
			proxies = append(proxies, block.String())
		}
	}
	parsed := make([]*net.IPNet, 0, len(proxies))
	for _, cidr := range proxies {
		_, block, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("api: trusted proxy %q is not a CIDR: %w", cidr, err)
		}
		parsed = append(parsed, block)
	}
	deps.TrustedProxies = proxies
	r := &Router{deps: deps, mux: http.NewServeMux(), table: table, trustedProxies: parsed}
	if err := table.Register(r.mux, r.handlers()); err != nil {
		return nil, fmt.Errorf("api: register routes: %w", err)
	}
	return r, nil
}

// Deps returns the dependencies the router was built with, in normalised form — so a caller sees the
// defaults it did not pass.
func (r *Router) Deps() Deps { return r.deps }

// Routes returns the table the router registered: every method+path the binary answers. It is the
// introspection surface — the router test asserts against it, and a support endpoint can render it
// without re-parsing the spec.
func (r *Router) Routes() auth.Table { return r.table }

// Handler returns the root http.Handler — the mux with the global middleware chain on it — which is
// what http.Server.Serve is handed in cmd/cmxweb. The nesting order is the one middleware.go names:
// request id first, then the access log. It is load-bearing for F-09: withRequestID puts the id on
// the request context, and withAccessLog reads RequestID(r) off the request it is handed — reverse
// the two and the log line falls back to the raw header (empty when the client sent none).
func (r *Router) Handler() http.Handler {
	return withRequestID(withAccessLog(r.deps.Logger, http.Handler(r.mux)))
}

// ServeHTTP makes *Router itself usable as an http.Handler, so a test can hit the router without
// naming the middleware chain twice.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) { r.Handler().ServeHTTP(w, req) }

// handlers is the route→handler table: one entry per auth.Route, keyed by auth.MuxPattern, each
// already wrapped with its group's auth gate and its metrics.
//
// Register validates this map against the table at startup, so the two cannot drift in either
// direction — which is the property that makes "all 55 rows exist" checkable rather than
// aspirational. (The comment carried "all 46 routes" — the count as of WP8, quoted here as if live;
// see the package comment. WP101's three tenancy routes took it 52 → 55.)
func (r *Router) handlers() map[string]http.Handler {
	raw := r.rawHandlers()
	out := make(map[string]http.Handler, len(r.table))
	for _, row := range r.table {
		pattern := auth.MuxPattern(row)
		fn, ok := raw[pattern]
		if !ok {
			continue // Register reports it: a row with no handler must not be silently dropped.
		}
		var h http.Handler = fn
		h = r.refreshOnUse(h)
		if isShellRow(row) {
			// The two SPA rows get the content-negotiating variant of the gate (spa.go): an anonymous
			// HTML navigation reaches the shell so the login form can, while every API row keeps
			// auth.Middleware verbatim and its 401 envelope.
			h = r.spaGate(row, h)
		} else {
			h = r.deps.Auth.Middleware(row.Group, h)
		}
		// F-07: every write row is audited structurally. The wrapper sits between the gate and the
		// handler: it installs the per-request audit sink, and after the handler returns commits
		// what the handler staged — or, for a successful write that staged nothing, one generic row
		// built from the request. A rejected write (400/401/404/409/501) produces no event.
		if isWriteMethod(row.Method) {
			h = r.auditWrite(h)
		}
		out[pattern] = instrumentRoute(row, h)
	}
	return out
}

// refreshOnUse applies §2.5's refresh-on-use between the auth gate and the handler: it runs after the
// gate has resolved a subject and before the handler writes anything, so SessionStore.Refresh can
// slide the idle window and re-set the cookie into a response whose headers are still open.
//
// Its position matters in both directions. Above the gate — in the global middleware chain — it would
// see anonymous requests and re-set cookies for logged-out visitors; below the handler — anywhere in
// the fn chain — it would race WriteHeader and the Set-Cookie would be lost. Between the two it only
// ever runs for authenticated requests, which is exactly when a use is a use. A failed authentication
// never reaches it at all, so a rejected request slides nothing.
func (r *Router) refreshOnUse(next http.Handler) http.Handler {
	if r.deps.Auth.Sessions == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, ok := auth.SubjectFrom(req); ok {
			r.deps.Auth.Sessions.Refresh(req, w)
		}
		next.ServeHTTP(w, req)
	})
}

// rawHandlers is the table's other half: the unwrapped handler for every pattern, one per row, with
// the body in the file named after the row's resource group.
//
// Adding an endpoint to the spec means adding a row to auth.Default() and a line here — and
// NewRouter fails at startup if either is missing, which is what makes "all 55 rows exist" a
// checkable property rather than an aspiration.
func (r *Router) rawHandlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		// probes.go — api.md §2.1's open probes and their /api/v1 aliases
		"GET /healthz":        r.handleHealthz,
		"GET /api/v1/healthz": r.handleHealthz,
		"GET /readyz":         r.handleReadyz,
		"GET /api/v1/readyz":  r.handleReadyz,

		// metrics.go — the Prometheus exposition (--auth-metrics gate, not --auth)
		"GET /metrics": r.handleMetrics,

		// spa.go — the embedded bundle (contract 2). Both rows are method-less in the table (the
		// shell answers GET and HEAD from one handler), so their keys are the bare paths —
		// auth.MuxPattern's form for a row with no method constraint — and the asset row's key is
		// Go's subtree form, "/assets/", which is what auth.muxPath makes of the table's "/assets/*"
		// (the grammar accepts `*` only as the last segment of a `/`-terminated subtree). A
		// "GET /assets/*" or "/assets/*" key here would leave the row with no handler and NewRouter
		// would refuse to build, which is the drift Register exists to catch and router_test.go
		// asserts on.
		"/":        r.handleSPA,
		"/assets/": r.handleAssets,

		// openapi.go — the embedded spec (contract 1)
		"GET /api/openapi.yaml": r.handleOpenAPI,

		// login.go — the three credential entry points (api.md §2.2, §9.3) and §2.8's logout
		// (WP61, index row 40)
		"GET /login":               r.handleLogin,
		"GET /login/callback":      r.handleLoginCallback,
		"POST /api/v1/login/local": r.handleLoginLocal,
		"POST /api/v1/logout":      r.handleLogout,

		// version.go
		"GET /api/v1/version": r.handleVersion,

		// sessions.go — api.md §4's 17 session paths
		"GET /api/v1/sessions":                 r.handleSessions,
		"GET /api/v1/sessions/{id}":            r.handleSession,
		"GET /api/v1/sessions/{id}/events":     r.handleSessionEvents,
		"GET /api/v1/sessions/{id}/containers": r.handleSessionContainers,
		"GET /api/v1/sessions/{id}/stats":      r.handleSessionStats,
		"GET /api/v1/sessions/{id}/metrics":    r.handleSessionMetrics,
		"GET /api/v1/sessions/{id}/connect":    r.handleSessionConnect,
		"GET /api/v1/sessions/{id}/drift":      r.handleSessionDrift,
		"GET /api/v1/sessions/{id}/config":     r.handleSessionConfig,
		"GET /api/v1/sessions/{id}/logs":       r.handleSessionLogs,
		"POST /api/v1/sessions/{id}/restart":   r.handleSessionRestart,
		"POST /api/v1/sessions/{id}/rollout":   r.handleSessionRollout,
		"POST /api/v1/sessions/{id}/scale":     r.handleSessionScale,
		// owners.go — wp-users-rbac's machine-owner pair (index rows 50–51): the
		// cmux.io/owner stamp, read and reassigned.
		"GET /api/v1/sessions/{id}/owner":                 r.handleSessionOwner,
		"PUT /api/v1/sessions/{id}/owner":                 r.handleSessionOwnerSet,
		"GET /api/v1/sessions/{id}/keys":                  r.handleSessionKeys,
		"PUT /api/v1/sessions/{id}/keys/authorized":       r.handleSessionKeysAuthorized,
		"POST /api/v1/sessions/{id}/keys/host:regenerate": r.handleSessionHostKeyRegenerate,
		// The spec's …/secrets/{key}:reveal registers as …/secrets/{key}: Go's pattern grammar cannot
		// attach a suffix to a wildcard, so the verb lives in the captured value (auth.MuxPattern).
		"POST /api/v1/sessions/{id}/secrets/{key}": r.handleSessionSecretReveal,
		// provision.go — M9's pair on the bare session path (index rows 44–45).
		"POST /api/v1/sessions/{id}":   r.handleSessionCreate,
		"DELETE /api/v1/sessions/{id}": r.handleSessionDelete,

		// config.go — api.md §4.9-§4.11's namespace config surface
		"GET /api/v1/config/env":                  r.handleConfigEnv,
		"GET /api/v1/config/files":                r.handleConfigFiles,
		"GET /api/v1/config/history":              r.handleConfigHistory,
		"GET /api/v1/config/history/{revId}/diff": r.handleConfigDiff,
		"PUT /api/v1/config/env/{key}":            r.handleConfigEnvKey,
		"PUT /api/v1/config/files/{name}":         r.handleConfigFile,

		// leases.go — api.md §8.2 (v1.1 endpoints, v1 surface)
		"POST /api/v1/sessions/{id}/leases": r.handleLeaseIssue,
		"GET /api/v1/sessions/{id}/leases":  r.handleLeaseList,
		// :revoke and :rotate are two rows in the table and one pattern on the mux: Go's grammar
		// cannot attach a suffix to a wildcard, so both spec paths collapse to
		// POST /api/v1/leases/{leaseId} (auth.MuxPattern) and handleLeaseAction dispatches on the
		// verb the mux captured with the id.
		"POST /api/v1/leases/{leaseId}": r.handleLeaseAction,

		// users.go — api.md §9 (v1.1), plus §2.7's whoami (index row 39)
		"GET /api/v1/me":                             r.handleMe,
		"GET /api/v1/users":                          r.handleUsers,
		"PUT /api/v1/users/{id}/role":                r.handleUserRole,
		"GET /api/v1/users/{id}/tokens":              r.handleUserTokensList,
		"POST /api/v1/users/{id}/tokens":             r.handleUserTokensCreate,
		"DELETE /api/v1/users/{id}/tokens/{tokenId}": r.handleUserTokenDelete,
		// users.go — M8's tenancy routes (WP101, index rows 41–43): the namespace-grant family.
		"GET /api/v1/users/{id}/namespaces":                r.handleUserNamespaces,
		"POST /api/v1/users/{id}/namespaces":               r.handleUserNamespacePut,
		"DELETE /api/v1/users/{id}/namespaces/{namespace}": r.handleUserNamespaceDelete,

		// terminals.go — D6's terminal index (M10, index rows 46–49): the ts_ rows the exec hub
		// mints, read back through the family C5 places in this milestone.
		"POST /api/v1/terminals":        r.handleTerminalsCreate,
		"GET /api/v1/terminals":         r.handleTerminalsList,
		"GET /api/v1/terminals/{id}":    r.handleTerminalGet,
		"DELETE /api/v1/terminals/{id}": r.handleTerminalDelete,

		// audit.go — api.md §10 (v1.1)
		"GET /api/v1/audit": r.handleAudit,

		// query.go — api.md §11's Prometheus proxy
		"GET /api/v1/query":       r.handleQuery,
		"GET /api/v1/query_range": r.handleQueryRange,

		// ws.go — api.md §13's three streams
		"GET /api/v1/ws/live": r.handleWSLive,
		"GET /api/v1/ws/logs": r.handleWSLogs,
		"GET /api/v1/ws/exec": r.handleWSExec,
	}
}
