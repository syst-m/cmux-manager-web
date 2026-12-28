package api

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/web"
)

// spa.go — the two routes api.md's parameter table does not describe, because they are not API calls:
// `/` serves the SPA shell and `/assets/*` serves the bundle (contract 2: `web.Assets()` /
// `web.Index()`, imported and not restyled).
//
// Both go through Deps.Assets / Deps.Index, which default to the web package's functions, so the
// embedded tree is reached through the contract's declared surface rather than a re-derivation of it.
// The mux registers `/` as a rooted subtree, so it is also the SPA fallback — which is correct for a
// client-side route like /sessions/foo and wrong for an unknown /api/v1 path, and handleSPA
// distinguishes the two.

// handleSPA serves the built index.html for `/` and, through the mux's catch-all, for any
// non-API path the SPA wants to route client-side.
func (r *Router) handleSPA(w http.ResponseWriter, req *http.Request) {
	// `/` is the catch-all, so an unregistered /api/... path lands here too. Answering it with the
	// SPA shell would be a 200 full of HTML for a caller that asked for JSON — a 404 in the normal
	// envelope is the honest answer, and it is what makes a typo'd endpoint visible in the metrics.
	if strings.HasPrefix(req.URL.Path, "/api/") {
		notFound(w, req, "route", req.Method+" "+req.URL.Path)
		return
	}
	index, err := r.deps.Index()
	if err != nil {
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "read embedded index: %v", err)
		return
	}
	_ = writeBody(w, req, http.StatusOK, "text/html; charset=utf-8", []byte(index))
}

// handleAssets serves one file out of the embedded bundle for `/assets/*`.
//
// It reads the whole file rather than streaming it: the vite bundle is a handful of files in the
// megabyte range, and fs.ReadFile works for any fs.FS while http.ServeContent needs a ReadSeeker the
// interface does not promise. The ETag comes from the bytes, so an asset that has not changed costs a
// 304 — and because web/vite.config.ts pins filenames without content hashes (deployment.md §5.2),
// `no-store` from writeBody is the right cache posture rather than an immutable year.
func (r *Router) handleAssets(w http.ResponseWriter, req *http.Request) {
	assets, err := r.deps.Assets()
	if err != nil {
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "open embedded assets: %v", err)
		return
	}
	// The URL mirrors the embed root, so the file name is the path minus its leading slash:
	// /assets/index.css is dist/assets/index.css, and /fonts/x.woff2 would be dist/fonts/x.woff2.
	// Stripping the "/assets/" prefix instead treats the embed as rooted *inside* assets/, where no
	// file lives, and every real asset 404s — which is exactly what the router test now catches.
	name := strings.TrimPrefix(path.Clean(req.URL.Path), "/")
	if name == "" || name == "assets" {
		// /assets/ with no file: the shell is the only sensible answer.
		r.handleSPA(w, req)
		return
	}
	data, err := fs.ReadFile(assets, name)
	if err != nil {
		notFound(w, req, "asset", name)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	_ = writeBody(w, req, http.StatusOK, contentType, data)
}

var _ = web.Assets // documented in the package comment; Deps defaults to these two functions.

// ——— the shell rows' gate: auth.Authenticator.Middleware with content negotiation ————————
//
// The two SPA rows (`/` and `/assets/*`) are the only GroupApp rows whose handler serves bytes that
// carry no tenant data: the shell is the static index.html and the assets are the embedded bundle —
// the same files every visitor receives once authenticated. Gating them unconditionally was the
// defect that locked every user out of a live deployment: an anonymous browser navigating to `/` got
// the 401 JSON envelope instead of index.html, so the SPA — which renders <Login /> for an
// anonymous session (web/src/App.tsx's `session.status === 'anon'`) — never loaded, and the
// bootstrap floor (local_enabled, "works when freeidp is down") was unreachable in the browser
// whenever OIDC was configured. GET /login made it worse by 302-ing to the issuer unconditionally,
// so no server path ever handed a browser the local form.
//
// The fix is the standard SPA pattern, applied at the gate rather than by moving rows: on these two
// rows only, an *anonymous* request that is a GET/HEAD HTML navigation (the `/` row additionally
// requires an Accept naming text/html — XHR and curl default to */* and application/json and keep
// the 401 envelope) receives the shell/bundle without a credential. Everything else is untouched:
//
//   - API rows keep auth.Authenticator.Middleware verbatim, so every /api/v1/** path still answers
//     the 401 envelope to an anonymous caller — the gate is not weakened, only the two rows whose
//     payload is public read it with content negotiation.
//   - an authenticated request resolves exactly as before — same AuthenticateGroup call, same
//     subject on the context — so refreshOnUse and every handler see the same wiring.
//   - a stale or invalid credential on an HTML navigation is treated like anonymous: the shell
//     arrives, the SPA's own /api/v1/me read 401s, and the form is what the user sees. (The
//     credential-lookup failure is what decides this — a *valid* cookie never reaches the
//     negotiation branch.)
//   - RouteError keeps Middleware's pass-through shape: the mux's chosen handler answers (handleSPA's
//     JSON 404 for a typo'd /api/v1 path), so the 404-vs-403 rulings are undisturbed.
//
// What is served is decided by the row: `/` (and the deep links Lookup resolves to it — /machines/x,
// /settings, any client-side route) serves handleSPA; /assets/* serves the named bundle file. The
// assets row accepts any Accept on GET/HEAD because a browser fetches scripts and stylesheets with
// */* — the shell is inert without them, and they are static bytes either way.

// isShellRow reports whether a table row is one of the two SPA rows this file's gate serves
// anonymously. Keyed on the table's own spelling ("/*" and the bare "/"), not the mux pattern.
func isShellRow(row auth.Route) bool {
	return row.Group == auth.GroupApp && (row.Path == "/" || row.Path == "/assets/*")
}

// spaGate is auth.Authenticator.Middleware for one shell row: the same authenticate → role-check →
// subject-on-context pipeline, with one added answer. When authentication fails for an anonymous
// caller, the failure writes the usual error envelope — unless the request is a GET/HEAD the row
// can serve anonymously (see the block comment above), in which case the shell row's handler runs
// without a subject. The shell handlers need none: handleSPA reads the embedded index and handleAssets
// the embedded bundle, neither of which consults the subject.
func (r *Router) spaGate(row auth.Route, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		a := r.deps.Auth
		sub, err := a.AuthenticateGroup(row.Group, req)
		switch {
		case err == nil:
			next.ServeHTTP(w, auth.ContextWithSubject(req, sub))
		case isRouteError(err):
			// The same routing answer Middleware gives: the table has no row for this path, the mux
			// already picked the handler, and it answers — not the gate.
			next.ServeHTTP(w, req)
		case shellServesAnonymous(row, req):
			if row.Path == "/assets/*" {
				r.handleAssets(w, req)
				return
			}
			r.handleSPA(w, req)
		default:
			a.WriteError(w, req, err)
		}
	})
}

// isRouteError reports whether err is the auth package's "no table row" sentinel — the 404-shaped
// form Middleware passes through instead of writing an auth body.
func isRouteError(err error) bool {
	var unrouted *auth.RouteError
	return errors.As(err, &unrouted)
}

// shellServesAnonymous reports whether req is the kind of request the shell rows answer without a
// credential: a GET or a HEAD — and on the `/` row, an Accept that names text/html, so a browser
// navigation lands on the form while an XHR (application/json) or a bare fetch (*/*) still gets the
// gate's 401 envelope. The assets row takes any Accept: script and stylesheet tags send */*, and a
// shell whose bundle 401s renders nothing.
func shellServesAnonymous(row auth.Route, req *http.Request) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}
	if row.Path == "/" && !acceptsHTML(req) {
		return false
	}
	return true
}

// acceptsHTML reports whether the request's Accept lists text/html anywhere. Deliberately a substring
// scan of the comma-separated list rather than a full content-negotiation parse: the question is only
// "does this look like a document navigation", and the browsers' navigation Accepts all name it
// explicitly ("text/html,application/xhtml+xml,…").
func acceptsHTML(req *http.Request) bool {
	for _, part := range strings.Split(req.Header.Get("Accept"), ",") {
		if strings.Contains(part, "text/html") {
			return true
		}
	}
	return false
}
