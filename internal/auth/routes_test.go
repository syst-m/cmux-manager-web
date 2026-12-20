package auth

// routes_test.go — the table's matching semantics: MuxPattern's two documented grammar translations,
// matchPath's exact/wildcard/subtree rules, and what Table.Register refuses to install.
//
// internal/api/router_test.go owns the spec-parity inventory (every path in api/openapi.yaml has a
// row with the spec's group and role). This file tests the question that test cannot ask: given a
// request path, does the table answer the same way net/http's ServeMux will? A table that describes a
// route the mux cannot register, or matches a path the mux routes elsewhere, gives the app two sources
// of truth about which gate applies — which is the drift Register exists to prevent.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMuxPathGrammarTranslations(t *testing.T) {
	// muxPath is the single place the spec's spelling is translated into Go's grammar. Both rewrites
	// are documented on the function; each case below names which one it pins.
	for _, tc := range []struct {
		in, want string
		why      string
	}{
		// 1. a `{name}:verb` segment is cut back to `{name}` — ServeMux panics on `{leaseId}:revoke`
		//    because a wildcard must fill its whole segment.
		{"/api/v1/leases/{leaseId}:revoke", "/api/v1/leases/{leaseId}", "the spec's :verb shape"},
		{"/api/v1/leases/{leaseId}:rotate", "/api/v1/leases/{leaseId}", "the sibling verb, same pattern"},
		{"/api/v1/sessions/{id}/secrets/{key}:reveal", "/api/v1/sessions/{id}/secrets/{key}", "a :verb on a second wildcard"},
		{"/a/{b}:c/{d}:e", "/a/{b}/{d}", "two custom-method segments in one path"},
		// A verb on a *literal* segment is not a wildcard and is left alone: the mux accepts it as a
		// literal path, and cutting it would rewrite a path nobody specified.
		{"/api/v1/sessions/{id}/keys/host:regenerate", "/api/v1/sessions/{id}/keys/host:regenerate", "a literal segment with a colon"},
		// `{name}x` is left as it is so the mux reports it as the invalid pattern it is.
		{"/a/{b}x", "/a/{b}x", "a brace that does not end its segment"},
		{"/api/v1/sessions/{id}", "/api/v1/sessions/{id}", "a well-formed wildcard needs no rewrite"},

		// 2. a trailing `/*` becomes Go's subtree form `/`. `/assets/*` in Go 1.22's grammar is a
		//    pattern whose last segment is the literal `*`, so it matches only the path "/assets/*".
		{"/assets/*", "/assets/", "the SPA-assets subtree"},
		{"/foo/*", "/foo/", "any trailing subtree"},
		{"/*", "/", "a root subtree"},
		{"/assets/", "/assets/", "already in Go's form (idempotent)"},
		{"/a/*/b", "/a/*/b", "a `*` that is not the trailing segment is left alone"},

		// Everything else is returned unchanged.
		{"/healthz", "/healthz", "a literal path"},
		{"/api/v1/sessions", "/api/v1/sessions", "a collection path"},
		{"/", "/", "the SPA shell row"},
		{"", "", "the empty path"},
	} {
		if got := muxPath(tc.in); got != tc.want {
			t.Errorf("muxPath(%q) = %q, want %q (%s)", tc.in, got, tc.want, tc.why)
		}
		// muxPath must be idempotent: MuxPattern is applied to rows and the result is what Register
		// keys on twice (once per row sharing a pattern), so a second pass may not rewrite further.
		if twice := muxPath(muxPath(tc.in)); twice != tc.want {
			t.Errorf("muxPath is not idempotent: muxPath(%q) = %q, muxPath of that = %q", tc.in, tc.want, twice)
		}
	}
}

func TestMuxPattern(t *testing.T) {
	for _, tc := range []struct {
		route Route
		want  string
	}{
		{Route{Method: http.MethodGet, Path: "/api/v1/sessions", Group: GroupApp, Role: RoleReadOnly}, "GET /api/v1/sessions"},
		{Route{Method: http.MethodPost, Path: "/api/v1/login/local", Group: GroupOpen}, "POST /api/v1/login/local"},
		{Route{Method: http.MethodGet, Path: "/metrics", Group: GroupMetrics}, "GET /metrics"},
		// A row with no method constraint is the bare path — "GET /" would restrict it to one verb.
		{Route{Method: "", Path: "/", Group: GroupApp}, "/"},
		{Route{Method: "", Path: "/assets/*", Group: GroupApp}, "/assets/"},
		// Both translations at once: the verb is cut and the subtree rewritten.
		{Route{Method: http.MethodPost, Path: "/api/v1/leases/{leaseId}:revoke", Group: GroupApp, Role: RoleAdmin}, "POST /api/v1/leases/{leaseId}"},
		{Route{Method: http.MethodGet, Path: "/api/v1/sessions/{id}/events", Group: GroupApp}, "GET /api/v1/sessions/{id}/events"},
	} {
		if got := MuxPattern(tc.route); got != tc.want {
			t.Errorf("MuxPattern(%+v) = %q, want %q", tc.route, got, tc.want)
		}
	}
}

func TestDefaultTablePatternsAreAllRegisterable(t *testing.T) {
	// Every row of the shipped table must produce a pattern ServeMux accepts. This is the cheapest
	// guard on the two grammar translations: if muxPath stops cutting `{leaseId}:revoke`, the very
	// next line panics inside mux.Handle — and the panic names the pattern, which is the failure the
	// WP6 router test would only see as a build-time pass and a runtime crash.
	seen := map[string]bool{}
	var patterns []string
	for _, r := range Default() {
		p := MuxPattern(r)
		if seen[p] {
			continue // two spec rows normalise to one pattern (the lease pair); Register handles that.
		}
		seen[p] = true
		patterns = append(patterns, p)
	}
	handlers := make(map[string]http.Handler, len(patterns))
	for _, p := range patterns {
		handlers[p] = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	}
	mux := http.NewServeMux()
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic from mux.Handle: %v", r)
			}
		}()
		return Default().Register(mux, handlers)
	}()
	if err != nil {
		t.Fatalf("Register(Default(), one handler per pattern): %v", err)
	}
	if len(patterns) < 40 {
		t.Errorf("Default() produced only %d distinct patterns, want the spec's 46 plus the SPA rows", len(patterns))
	}
	// Every pattern must actually answer: a row registered under a pattern the mux then routes
	// elsewhere is the drift Register is supposed to make impossible.
	for _, r := range Default() {
		method := r.Method
		if method == "" {
			method = http.MethodGet
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "https://x"+r.Path, nil))
		if rec.Code == http.StatusNotFound {
			t.Errorf("%s %s is a table row but the mux answered 404 (pattern %q)", method, r.Path, MuxPattern(r))
		}
	}
}

func TestMatchPath(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		want          bool
		why           string
	}{
		// exact
		{"/healthz", "/healthz", true, "an exact literal match"},
		{"/healthz", "/readyz", false, "a different literal"},
		{"/healthz", "/healthz/", true, "a trailing slash normalises to the same path"},
		{"/api/v1/version", "/api/v1/version", true, "an exact nested path"},
		{"/api/v1/version", "/api/v1/versions", false, "a prefix is not a match"},

		// {name} wildcard: any single non-empty segment
		{"/api/v1/sessions/{id}", "/api/v1/sessions/abc", true, "a wildcard takes any single segment"},
		{"/api/v1/sessions/{id}", "/api/v1/sessions/", false, "an empty segment is not a match"},
		{"/api/v1/sessions/{id}", "/api/v1/sessions", false, "a missing segment is not a match"},
		{"/api/v1/sessions/{id}", "/api/v1/sessions/a/b", false, "a wildcard does not span two segments"},
		{"/api/v1/sessions/{id}/events", "/api/v1/sessions/a/events", true, "a wildcard mid-path"},
		{"/api/v1/sessions/{id}/events", "/api/v1/sessions/a/logs", false, "the literal after the wildcard must match"},
		{"/a/{b}", "/a/{b}", true, "a path that spells the pattern literally still matches"},

		// trailing-slash subtree
		{"/assets/*", "/assets/index.css", true, "the subtree takes everything under it"},
		{"/assets/*", "/assets/js/app.js", true, "nested under the subtree"},
		{"/assets/*", "/assets/", true, "the subtree root itself"},
		{"/assets/*", "/assets", false, "the subtree does not match its prefix without the slash"},
		{"/assets/*", "/other/x", false, "an unrelated path"},

		// The `len(pattern) > 1` guard — the one place the table is deliberately narrower than the mux.
		{"/", "/", true, "the SPA shell row matches the root exactly"},
		{"/", "/api/v1/version", false, "Go's `/` is the global catch-all; the table's `/` row must not swallow a path with its own row"},
		{"/", "/healthz", false, "the root row must not answer for a probe"},
		{"//", "/x", false, "a two-slash pattern is not a subtree of /x"},

		// Through muxPath: matching the spec's spelling must agree with what the mux registered.
		{"/api/v1/leases/{leaseId}:revoke", "/api/v1/leases/abc:revoke", true, "the verb lands inside the captured value, as MuxPattern documents"},
		{"/api/v1/leases/{leaseId}:revoke", "/api/v1/leases/abc:rotate", true, "the mux matches the same pattern for both verbs"},
		{"/api/v1/sessions/{id}/secrets/{key}:reveal", "/api/v1/sessions/a/secrets/b:reveal", true, "two wildcards, one with a verb"},
		{"", "", true, "the empty pattern matches the empty path"},
		{"", "/x", false, "the empty pattern matches nothing else"},
	} {
		if got := matchPath(tc.pattern, tc.path); got != tc.want {
			t.Errorf("matchPath(%q, %q) = %v, want %v (%s)", tc.pattern, tc.path, got, tc.want, tc.why)
		}
	}
}

func TestTableLookup(t *testing.T) {
	// Which row wins, and the role it requires. The role column is load-bearing (api.md §2.6: a
	// read-only caller on a member endpoint gets 403 with details.requiredRole), so a row that
	// matches with the wrong role authenticates the caller and then answers the wrong question.
	table := Default()
	for _, tc := range []struct {
		method, path string
		wantGroup    Group
		wantRole     Role
		why          string
	}{
		{http.MethodGet, "/healthz", GroupOpen, "", "a probe"},
		{http.MethodGet, "/api/v1/healthz", GroupOpen, "", "the api-prefixed probe"},
		{http.MethodGet, "/readyz", GroupOpen, "", "the readiness probe"},
		{http.MethodGet, "/login", GroupOpen, "", "the OIDC login redirect"},
		{http.MethodGet, "/login/callback", GroupOpen, "", "the OIDC callback"},
		// The row that was the 3ef5c9b bug: POST /api/v1/login/local sat in the app block, so the
		// router gated it with --auth and the endpoint answered 401 to the request whose job is to
		// produce the credential — in every auth mode. Its group is asserted by name below too.
		{http.MethodPost, "/api/v1/login/local", GroupOpen, "", "the local login, open in every mode"},
		{http.MethodGet, "/metrics", GroupMetrics, "", "the Prometheus scrape"},
		{http.MethodGet, "/api/v1/me", GroupApp, RoleReadOnly, "the whoami read"},
		{http.MethodGet, "/api/v1/version", GroupApp, RoleReadOnly, "the version read"},
		{http.MethodGet, "/api/openapi.yaml", GroupApp, "", "the embedded spec"},
		{http.MethodGet, "/api/v1/sessions", GroupApp, RoleReadOnly, "the collection list"},
		{http.MethodGet, "/api/v1/sessions/abc", GroupApp, RoleReadOnly, "one session via the wildcard"},
		{http.MethodPost, "/api/v1/sessions/abc/restart", GroupApp, RoleMember, "a member mutation"},
		{http.MethodPost, "/api/v1/sessions/abc/rollout", GroupApp, RoleMember, "another member mutation"},
		{http.MethodPut, "/api/v1/sessions/abc/keys/authorized", GroupApp, RoleMember, "an authorized-key write"},
		{http.MethodPost, "/api/v1/sessions/abc/keys/host:regenerate", GroupApp, RoleAdmin, "an admin route spelled with :verb"},
		{http.MethodPost, "/api/v1/sessions/abc/secrets/tls:reveal", GroupApp, RoleAdmin, "a secret reveal, two wildcards"},
		{http.MethodGet, "/api/v1/config/env", GroupApp, RoleReadOnly, "config read"},
		{http.MethodGet, "/api/v1/config/history", GroupApp, RoleAdmin, "config history is admin-only"},
		{http.MethodPut, "/api/v1/config/env/CMX_LOG_LEVEL", GroupApp, RoleAdmin, "a config write"},
		{http.MethodPost, "/api/v1/leases/l1:revoke", GroupApp, RoleAdmin, "a lease action, normalised pattern"},
		{http.MethodPost, "/api/v1/leases/l1:rotate", GroupApp, RoleAdmin, "the sibling lease action"},
		{http.MethodGet, "/api/v1/users", GroupApp, RoleAdmin, "the user list"},
		{http.MethodDelete, "/api/v1/users/u1/tokens/t1", GroupApp, RoleAdmin, "revoking a token"},
		{http.MethodGet, "/api/v1/audit", GroupApp, RoleAdmin, "the audit log"},
		{http.MethodGet, "/api/v1/query", GroupApp, RoleReadOnly, "the Prometheus proxy"},
		{http.MethodGet, "/api/v1/ws/live", GroupApp, RoleReadOnly, "the live stream"},
		{http.MethodGet, "/api/v1/ws/exec", GroupApp, RoleMember, "the exec stream needs member"},
		{http.MethodGet, "/", GroupApp, "", "the SPA shell"},
		{http.MethodGet, "/assets/app.js", GroupApp, "", "an SPA asset via the subtree"},
	} {
		r, ok := table.Lookup(tc.method, tc.path)
		if !ok {
			t.Errorf("Lookup(%s, %s) = not found, want the %s row (%s)", tc.method, tc.path, tc.wantGroup, tc.why)
			continue
		}
		if r.Group != tc.wantGroup {
			t.Errorf("Lookup(%s, %s).Group = %q, want %q (%s)", tc.method, tc.path, r.Group, tc.wantGroup, tc.why)
		}
		if r.Role != tc.wantRole {
			t.Errorf("Lookup(%s, %s).Role = %q, want %q (%s)", tc.method, tc.path, r.Role, tc.wantRole, tc.why)
		}
	}
}

func TestTableLookupMethodRules(t *testing.T) {
	table := Default()
	// A row with a method constraint answers only that method, case-insensitively.
	if _, ok := table.Lookup("get", "/healthz"); !ok {
		t.Error(`Lookup("get", "/healthz") = not found, want the row (the method compare is case-insensitive)`)
	}
	if _, ok := table.Lookup("POST", "/healthz"); ok {
		t.Error(`Lookup("POST", "/healthz") = found, want not found (the row is GET-only)`)
	}
	// HEAD is the documented wrinkle: ServeMux treats HEAD as GET for a "GET /x" pattern, but the
	// table has no HEAD row, so auth reports RouteError and the gate passes the request to the mux's
	// handler. Pinning it keeps the behaviour visible if the table ever grows a HEAD column.
	if _, ok := table.Lookup(http.MethodHead, "/api/v1/version"); ok {
		t.Error(`Lookup("HEAD", "/api/v1/version") = found, want not found (no HEAD row exists)`)
	}
	// A row with no method constraint answers any verb.
	if _, ok := table.Lookup(http.MethodHead, "/"); !ok {
		t.Error(`Lookup("HEAD", "/") = not found, want the method-less SPA shell row`)
	}
	if _, ok := table.Lookup(http.MethodPost, "/assets/app.js"); !ok {
		t.Error(`Lookup("POST", "/assets/app.js") = not found, want the method-less subtree row`)
	}
	// An unknown path is not found — which is a 404 and not an auth decision. Trailing-slash variants
	// of a known path are not in this list: matchPath trims the request path's trailing slash, so
	// "/metrics/" resolves to the /metrics row (pinned in TestMatchPath).
	for _, p := range []string{"/api/v1/nope", "/api/v1", "/api", "/assets", "/healthz/x", "/metrics/x", "/api/v1/sessions/a/b"} {
		if r, ok := table.Lookup(http.MethodGet, p); ok {
			t.Errorf("Lookup(GET, %q) = %+v, want not found", p, r)
		}
	}
}

func TestTableLookupRootRowDoesNotSwallowTheAPI(t *testing.T) {
	// The single most consequential line in matchPath is `len(pattern) > 1`. Go's `/` pattern is the
	// global catch-all; the table's `/` row is the SPA shell. Without the guard, Lookup would answer
	// the shell's row (no role, group app) for /api/v1/version, and every role check on an endpoint
	// reached through a table lookup would be performed against the wrong row.
	r, ok := Default().Lookup(http.MethodGet, "/api/v1/version")
	if !ok {
		t.Fatal("Lookup(GET, /api/v1/version) = not found")
	}
	if r.Path != "/api/v1/version" {
		t.Errorf("Lookup(GET, /api/v1/version) matched %q, want the version row itself", r.Path)
	}
	if r.Role != RoleReadOnly {
		t.Errorf("the version row's role = %q, want read-only (the shell row has no role)", r.Role)
	}
	// And the shell itself is still reachable.
	if r, ok := Default().Lookup(http.MethodGet, "/"); !ok || r.Path != "/" {
		t.Errorf("Lookup(GET, /) = %+v, ok=%v, want the SPA shell row", r, ok)
	}
}

func TestTableLookupDeepLinksResolveToTheRootRow(t *testing.T) {
	// F-02, the auth half. Lookup answers the mux: a path the mux routes to `/` — a client-side
	// route the SPA resolves itself — resolves to the `/` row, gated as GroupApp like the shell it
	// comes from. Without it, Lookup missed, AuthenticateGroup answered RouteError, and the gate
	// handed an anonymous deep link straight to handleSPA.
	table := Default()
	for _, p := range []string{"/machines", "/machines/sess-1", "/settings", "/deep/nested/link"} {
		r, ok := table.Lookup(http.MethodGet, p)
		if !ok || r.Path != "/" {
			t.Errorf("Lookup(GET, %q) = %+v, ok=%v, want the SPA shell row", p, r, ok)
			continue
		}
		if r.Group != GroupApp {
			t.Errorf("Lookup(GET, %q).Group = %q, want app (the shell row's group)", p, r.Group)
		}
		if r.Role != "" {
			t.Errorf("Lookup(GET, %q).Role = %q, want none (the shell row carries no role)", p, r.Role)
		}
	}
	// Any verb: the root row is method-less, so a deep link is gated whatever it arrives as.
	if _, ok := table.Lookup(http.MethodHead, "/machines/sess-1"); !ok {
		t.Error(`Lookup(HEAD, "/machines/sess-1") = not found, want the method-less shell row`)
	}
	// The claimed-segment half: a miss under a top-level segment some row claims can only have been
	// an endpoint, and stays RouteError — the same paths TestTableLookupMethodRules pins, re-asked
	// as the deep-link test's contrast, plus the PROPFIND case where no row claims anything.
	for _, p := range []string{"/api/v1/definitely-not-a-route", "/api/v1/sessions/a/b", "/healthz/x", "/metrics/x"} {
		if r, ok := table.Lookup(http.MethodGet, p); ok {
			t.Errorf("Lookup(GET, %q) = %+v, want not found (a claimed segment's typo is a routing answer)", p, r)
		}
	}
	if _, ok := table.Lookup("PROPFIND", "/healthz"); ok {
		t.Error(`Lookup("PROPFIND", "/healthz") = found, want not found (healthz is claimed by the table even under a verb no row answers)`)
	}
}

func TestTableGroupFor(t *testing.T) {
	table := Default()
	for _, tc := range []struct {
		method, path string
		want         Group
		ok           bool
	}{
		{http.MethodGet, "/healthz", GroupOpen, true},
		{http.MethodGet, "/metrics", GroupMetrics, true},
		{http.MethodGet, "/api/v1/me", GroupApp, true},
		{http.MethodGet, "/api/v1/missing", "", false},
		{"PROPFIND", "/healthz", "", false},
	} {
		got, ok := table.GroupFor(tc.method, tc.path)
		if ok != tc.ok || got != tc.want {
			t.Errorf("GroupFor(%s, %s) = (%q, %v), want (%q, %v)", tc.method, tc.path, got, ok, tc.want, tc.ok)
		}
	}
}

// testHandlerA/testHandlerB are the plain named handlers the Register tests install: two of them so
// a shared-pattern table can show the two patterns answering different handlers.
func testHandlerA(http.ResponseWriter, *http.Request) {}
func testHandlerB(http.ResponseWriter, *http.Request) {}

func TestTableRegisterNilMux(t *testing.T) {
	table := Table{{Method: http.MethodGet, Path: "/healthz", Group: GroupOpen}}
	handlers := map[string]http.Handler{"GET /healthz": http.HandlerFunc(testHandlerA)}
	err := table.Register(nil, handlers)
	if err == nil {
		t.Fatal("Register(nil mux, …) = nil, want an error")
	}
	if !strings.Contains(err.Error(), "nil ServeMux") {
		t.Errorf("Register(nil mux) error = %q, want it to name the nil ServeMux", err)
	}
}

func TestTableRegisterRejectsRowWithNoHandler(t *testing.T) {
	// The M3 contract: add an endpoint to the spec, add the row and the handler, and the router fails
	// loudly if either is missing. The alternative is a 404 that looks like a routing bug.
	table := Table{
		{Method: http.MethodGet, Path: "/healthz", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/api/v1/me", Group: GroupApp, Role: RoleReadOnly},
	}
	handlers := map[string]http.Handler{"GET /healthz": http.HandlerFunc(testHandlerA)}
	err := table.Register(http.NewServeMux(), handlers)
	if err == nil {
		t.Fatal("Register with a row that has no handler = nil, want an error")
	}
	// The message has to name both the pattern and the group, or the operator has to bisect the table.
	msg := err.Error()
	if !strings.Contains(msg, "GET /api/v1/me") || !strings.Contains(msg, "app") {
		t.Errorf("Register error = %q, want it to name the pattern and its group", msg)
	}

	// A nil handler value is the same failure: the map entry exists but holds nothing.
	nilHandlers := map[string]http.Handler{
		"GET /healthz":   http.HandlerFunc(testHandlerA),
		"GET /api/v1/me": nil,
	}
	if err := table.Register(http.NewServeMux(), nilHandlers); err == nil {
		t.Error("Register with a nil handler value = nil, want an error")
	} else if !strings.Contains(err.Error(), "GET /api/v1/me") {
		t.Errorf("Register error = %q, want it to name the pattern whose handler is nil", err)
	}
}

func TestTableRegisterSharedPatternOneHandler(t *testing.T) {
	// POST …/{leaseId}:revoke and …:rotate both normalise to POST /api/v1/leases/{leaseId}, and
	// ServeMux panics if a pattern is registered twice. Register must install it once — that is what
	// separates api's documented dispatcher (handleLeaseAction, which serves both spec paths) from a
	// route that quietly lost its handler.
	table := Table{
		{Method: http.MethodPost, Path: "/api/v1/leases/{leaseId}:revoke", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodPost, Path: "/api/v1/leases/{leaseId}:rotate", Group: GroupApp, Role: RoleAdmin},
		{Method: http.MethodGet, Path: "/api/v1/leases/{leaseId}", Group: GroupApp, Role: RoleAdmin},
	}
	handlers := map[string]http.Handler{
		"POST /api/v1/leases/{leaseId}": http.HandlerFunc(testHandlerA),
		"GET /api/v1/leases/{leaseId}":  http.HandlerFunc(testHandlerB),
	}
	mux := http.NewServeMux()
	if err := table.Register(mux, handlers); err != nil {
		t.Fatalf("Register with two rows sharing one pattern: %v", err)
	}
	// Registered once, and it answers: a mux that swallowed the second registration would 404 here.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://x/api/v1/leases/l1:rotate", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("POST /api/v1/leases/l1:rotate → %d, want the shared handler to answer", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://x/api/v1/leases/l1", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET /api/v1/leases/l1 → %d, want the other pattern's handler to answer", rec.Code)
	}
}

// structHandler is a struct-value handler with a value-receiver ServeHTTP — the shape of a handler
// that is a type rather than a func (an instrumented wrapper, a mux adapter).
type structHandler struct{ hits *int }

func (h structHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	*h.hits++
	w.WriteHeader(http.StatusOK)
}

func TestTableRegisterStructValueHandler(t *testing.T) {
	// WP19 finding 4. Register used to compare handlers by reflect.Value.Pointer() to decide whether a
	// repeated pattern shared one handler. That check could never fire — handlers[key] is one map
	// value per key, so a colliding row always arrives with the identical handler — and it was not
	// free: .Pointer() panics on struct-kind values, so any struct-value handler crashed Register
	// before a single route was installed. The fix removed the pointer comparison; this is the handler
	// the old code would have died on.
	table := Table{
		{Method: http.MethodGet, Path: "/healthz", Group: GroupOpen},
		{Method: http.MethodGet, Path: "/readyz", Group: GroupOpen},
	}
	hits := 0
	handlers := map[string]http.Handler{
		"GET /healthz": structHandler{hits: &hits},
		"GET /readyz":  structHandler{hits: &hits},
	}
	mux := http.NewServeMux()
	if err := table.Register(mux, handlers); err != nil {
		t.Fatalf("Register with struct-value handlers: %v (the pre-fix code panicked here)", err)
	}
	for _, p := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://x"+p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s → %d, want 200", p, rec.Code)
		}
	}
	if hits != 2 {
		t.Errorf("struct handler served %d requests, want 2", hits)
	}
}

func TestTableLookupOnEmptyTable(t *testing.T) {
	if _, ok := Table(nil).Lookup(http.MethodGet, "/healthz"); ok {
		t.Error("Lookup on an empty table = found, want not found")
	}
	// An empty table registers nothing and does not error: the emptiness is caught by New (which
	// substitutes Default()), so Register's contract is only "every row I was given has a handler".
	if err := Table(nil).Register(http.NewServeMux(), map[string]http.Handler{}); err != nil {
		t.Errorf("Register(nil table, empty handlers) = %v, want nil", err)
	}
}
