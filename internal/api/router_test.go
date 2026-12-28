package api

// router_test.go — the machine-checkable form of WP6's internal/api deliverable: "the mux, the
// route-group table, and one file per resource group … the routes must all exist and match
// api/openapi.yaml's paths." (WP6's quote carried the count "45"; the count lived in comments here
// and in router.go, quoted back as if live. WP40 fixed the staleness and re-derived it in the
// spec's own header; WP61 re-derived it again after adding POST /api/v1/logout: 50 paths, 52
// operations. WP101 re-derived it once more after M8's three tenancy routes: 52 paths, 55
// operations.)
//
// Two properties are checked, and both are the kind that regress silently:
//
//	coverage   — every path+method in the embedded spec has a row in auth.Default() with the spec's
//	             group and role, and the only rows the table has that the spec does not are the three
//	             documented ones (/, /assets/*, /api/openapi.yaml). Every row has a non-nil handler.
//	behaviour  — the routes that answer today answer correctly: the open probes with no credential,
//	             the app group's 401/200 pair through the real auth gate, api.md §1.5's ETag/304
//	             round-trip, the embedded SPA shell plus one asset, and the /metrics exposition.
//
// The spec side is parsed from api.OpenAPIYAML (contract 1's embedded bytes), not from the file on
// disk, so the test proves what the binary ships rather than what the checkout happens to contain.
// M3's job is to replace stub bodies with real ones; this file is what tells them the surface is
// still intact afterwards.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/api"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/version"
)

// specOperation is one operation as the spec declares it: the method, the path, and the two
// extensions the route table reproduces (x-auth-group → Route.Group, x-role → Route.Role).
type specOperation struct {
	Method string
	Path   string
	Group  string
	Role   string
}

// specMethods are the HTTP methods an OpenAPI path item may carry, in a fixed order so the failure
// output is deterministic (map iteration alone would reshuffle the list on every run).
var specMethods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// openAPIOperations parses the embedded spec into the operations it declares plus the set of paths
// they sit under.
func openAPIOperations(t *testing.T) (ops []specOperation, paths map[string]bool) {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]struct {
			XAuthGroup string `yaml:"x-auth-group"`
			XRole      string `yaml:"x-role"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(api.OpenAPIYAML, &doc); err != nil {
		t.Fatalf("api: parse embedded openapi.yaml: %v", err)
	}
	paths = make(map[string]bool, len(doc.Paths))
	for path, item := range doc.Paths {
		paths[path] = true
		for _, method := range specMethods {
			op, ok := item[method]
			if !ok {
				continue
			}
			// §3 spells "no role requirement" as the absence of x-role or as "none"; the table's
			// empty Role is the code-side form of both.
			role := op.XRole
			if role == "none" {
				role = ""
			}
			ops = append(ops, specOperation{
				Method: strings.ToUpper(method),
				Path:   path,
				Group:  op.XAuthGroup,
				Role:   role,
			})
		}
	}
	if len(ops) == 0 {
		t.Fatal("api: embedded spec parsed to zero operations — the embed is empty")
	}
	return ops, paths
}

// tableIndex keys auth.Default() by its mux pattern, the same string auth.Table.Register hands to
// ServeMux — so the test compares the table against the spec in the units the router actually uses.
//
// The value is a slice because two rows can share one pattern: the spec's …/{leaseId}:revoke and
// …:rotate both normalise to POST /api/v1/leases/{leaseId} (auth.muxPath). A map keyed by pattern with
// a single Route would keep whichever row the loop reached last and report the other spec operation as
// missing, which is a test bug masquerading as a routing one.
func tableIndex() map[string][]auth.Route {
	out := make(map[string][]auth.Route)
	for _, row := range auth.Default() {
		out[auth.MuxPattern(row)] = append(out[auth.MuxPattern(row)], row)
	}
	return out
}

// exactRow picks the row that spells an operation exactly — Method and Path — from the rows sharing its
// pattern, so a table that satisfied the pattern while renaming the endpoint still fails the test.
//
// A row with no Method answers for every method, which is how auth.Default() spells the SPA shell
// (/ and /assets/*): the spec's `get` on those paths matches such a row on Path alone. Method-less
// acceptance stopped mattering once WP40 declared the three shell routes and the table rows for
// "/" and "/assets/*" are the only rows still spelled that way.
func exactRow(rows []auth.Route, op specOperation) (auth.Route, bool) {
	for _, r := range rows {
		if r.Path == op.Path && (r.Method == op.Method || r.Method == "") {
			return r, true
		}
	}
	return auth.Route{}, false
}

// rowLabels renders rows as "METHOD path" for a failure message.
func rowLabels(rows []auth.Route) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, strings.TrimSpace(r.Method+" "+r.Path))
	}
	return out
}

// tableOnlyRoutes are the rows auth.Default() declares that openapi.yaml does not, with the reason
// each is allowed. A new row that is not in the spec and not in this map fails the test, which is the
// point: an endpoint appearing in code with no spec entry is the drift the contract exists to prevent.
//
// Empty since WP40. The three entries it carried — the SPA shell "/", the bundle "/assets/*", and
// GET /api/openapi.yaml — were rows the spec did not describe; WP40 declared all three, so none is
// table-only any more. The map stays as the mechanism: the next route that lands in the table
// without a spec entry belongs here with its reason, not exempted quietly.
var tableOnlyRoutes = map[string]string{}

// specGroupDeviations are the routes whose group in code differs from their x-auth-group, with the
// reason. The spec marks all three login routes app-group; the table declares them open because a
// gated login route cannot authenticate anyone — the flow it starts is what produces the credential
// (api.md §2.2, and the gap is recorded in the WP6 FOLLOW-UPS). Naming them here means fixing
// api.md makes this test fail loudly and the entry get deleted, rather than the disagreement
// quietly persisting in a comment.
//
// The third entry is the one that mattered. Wave 2 gave /login and /login/callback this entry and
// left POST /api/v1/login/local as app, which made the local-credential login endpoint answer 401
// to the anonymous POST that is the only way to obtain a credential in local mode — and --auth off
// cannot rescue it, because auth.ValidateFor rejects app=off. The row's own adjacent comment said
// it "establishes the credential, so it cannot require one" while the code did the opposite.
var specGroupDeviations = map[string]string{
	"GET /login":               "declared open: it starts the flow that produces the credential",
	"GET /login/callback":      "declared open: it is that flow's redirect target",
	"POST /api/v1/login/local": "declared open: it is the credential for the local-auth mode",
}

func TestRoutesMatchOpenAPISpec(t *testing.T) {
	ops, paths := openAPIOperations(t)
	// 54: WP106's six routes (the M9 provisioning pair + M10's terminal family, index rows
	// 44–49) took the count 52 → 54. The number is pinned here and in openapi.yaml's header
	// because both are the contract's; WP101 re-derived it from 50, and WP106 from 52.
	if len(paths) != 54 {
		t.Errorf("embedded spec declares %d paths, the contract says 54 (openapi.yaml's header count)",
			len(paths))
	}
	table := tableIndex()
	declared := make(map[string]bool, len(ops))

	for _, op := range ops {
		// Both sides are compared as mux patterns, the units the router registers: the spec's three
		// `:verb` paths normalise to the pattern Go accepts (auth.MuxPattern documents why), and the
		// row's own Method/Path are then checked against the spec's spelling so the table cannot
		// satisfy the pattern while renaming the endpoint.
		pattern := auth.MuxPattern(auth.Route{Method: op.Method, Path: op.Path})
		rows := table[pattern]
		if len(rows) == 0 {
			// The three shell routes: the spec declares them with `get`, but auth.Default() spells
			// "/" and "/assets/*" as method-less rows (they answer every method), so the table's
			// keys for them are the bare path. Retry on the bare-path pattern before calling the
			// operation undeclared — the row exists, it just carries no method.
			if bare := auth.MuxPattern(auth.Route{Path: op.Path}); bare != pattern {
				if bareRows := table[bare]; len(bareRows) > 0 {
					pattern, rows = bare, bareRows
				}
			}
		}
		declared[pattern] = true
		if len(rows) == 0 {
			t.Errorf("spec declares %s %s but auth.Default() has no row for it", op.Method, op.Path)
			continue
		}
		row, ok := exactRow(rows, op)
		if !ok {
			t.Errorf("spec declares %s %s but the rows for pattern %s are %s",
				op.Method, op.Path, pattern, strings.Join(rowLabels(rows), ", "))
			continue
		}
		if reason, documented := specGroupDeviations[pattern]; documented {
			if row.Group != auth.GroupOpen {
				t.Errorf("%s: the documented deviation is group %s, table says %s (%s)",
					pattern, auth.GroupOpen, row.Group, reason)
			}
			continue
		}
		if string(row.Group) != op.Group {
			t.Errorf("%s: spec x-auth-group %q, table group %q", pattern, op.Group, row.Group)
		}
		if string(row.Role) != op.Role {
			t.Errorf("%s: spec x-role %q, table role %q", pattern, op.Role, row.Role)
		}
	}

	for pattern, rows := range table {
		if declared[pattern] {
			continue
		}
		if _, ok := tableOnlyRoutes[pattern]; !ok {
			t.Errorf("auth.Default() row %s (group %s) matches no spec operation and is not in tableOnlyRoutes",
				pattern, rows[0].Group)
		}
	}
}

func TestNewRouterValidatesDeps(t *testing.T) {
	authenticator, err := auth.New(auth.Config{Auth: "token", AuthMetrics: "none",
		Tokens: auth.NewMemoryTokenStore(), OnAuthError: WriteAuthError})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	kubeClient := newTestKube(t)

	tests := []struct {
		name string
		deps Deps
		want string
	}{
		{"no authenticator", Deps{Kube: kubeClient}, "Authenticator"},
		{"no kube client", Deps{Auth: authenticator}, "kube Client"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, err := NewRouter(tt.deps)
			if err == nil {
				t.Fatalf("NewRouter(%s) succeeded, want an error", tt.name)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("NewRouter error %q does not name the %s", err, tt.want)
			}
			if router != nil {
				t.Errorf("NewRouter returned a non-nil router alongside the error")
			}
		})
	}
}

// TestRouterRegistersEveryRow is the half of the contract that stops a route existing in the table
// but not on the mux: auth.Table.Register already refuses to build such a router, so this asserts the
// two halves agree and that no handler slipped in as nil behind a non-nil error path.
//
// The comparison is per pattern, not per row: two spec operations can share one pattern
// (…/{leaseId}:revoke and …:rotate both normalise to POST /api/v1/leases/{leaseId}, which
// handleLeaseAction dispatches between), so the row count and the handler count are only equal once
// the rows are collapsed the way the mux collapses them.
func TestRouterRegistersEveryRow(t *testing.T) {
	router, _ := newTestRouter(t)
	rows := router.Routes()
	if len(rows) != len(auth.Default()) {
		t.Fatalf("Router.Routes() has %d rows, auth.Default() has %d", len(rows), len(auth.Default()))
	}
	patterns := make(map[string]bool, len(rows))
	for _, row := range rows {
		patterns[auth.MuxPattern(row)] = true
	}
	raw := router.rawHandlers()
	if len(raw) != len(patterns) {
		t.Errorf("rawHandlers() has %d entries, the table's %d rows collapse to %d patterns",
			len(raw), len(rows), len(patterns))
	}
	for _, row := range rows {
		pattern := auth.MuxPattern(row)
		if fn, ok := raw[pattern]; !ok || fn == nil {
			t.Errorf("row %s %s has no handler for pattern %s", row.Method, row.Path, pattern)
		}
	}
	if got := len(router.handlers()); got != len(patterns) {
		t.Errorf("handlers() (wrapped) has %d entries for %d patterns", got, len(patterns))
	}
}

func TestOpenRoutesAnswerWithoutCredentials(t *testing.T) {
	router, _ := newTestRouter(t)
	for _, path := range []string{"/healthz", "/api/v1/healthz", "/readyz", "/api/v1/readyz"} {
		rec := doRequest(router, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s (open group, no credential) = %d, want 200: %s", path, rec.Code, rec.Body.String())
			continue
		}
		var body struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("GET %s: decode body %q: %v", path, rec.Body.String(), err)
			continue
		}
		if body.Status != "ok" {
			t.Errorf("GET %s: status %q, want \"ok\"", path, body.Status)
		}
	}
}

func TestAppRoutesRequireACredential(t *testing.T) {
	router, token := newTestRouter(t)

	t.Run("anonymous", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/api/v1/version", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/version with no credential = %d, want 401: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Error struct {
				Code      string `json:"code"`
				RequestID string `json:"requestId"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode error envelope %q: %v", rec.Body.String(), err)
		}
		if body.Error.Code != "unauthenticated" {
			t.Errorf("error.code = %q, want unauthenticated", body.Error.Code)
		}
		// api.md §1.3 puts the request id in every error body, and middleware.go mints it — a 401
		// without one cannot be correlated with the access log.
		if body.Error.RequestID == "" {
			t.Errorf("error.requestId is empty; the middleware must mint one on every response")
		}
	})

	t.Run("bearer token", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/api/v1/version", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/version with a token = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Version string `json:"version"`
			Commit  string `json:"commit"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode dto.Version %q: %v", rec.Body.String(), err)
		}
		// The handler must serve internal/version's accessors, not a literal: contract 3's runtime
		// proof is the same two values on the CLI and on the wire.
		wantVersion, wantCommit := version.Get()
		if body.Version != wantVersion || body.Commit != wantCommit {
			t.Errorf("served version (%q,%q), want (%q,%q) from version.Get()",
				body.Version, body.Commit, wantVersion, wantCommit)
		}
	})

	t.Run("unknown api path", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/api/v1/not-a-route", token)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/not-a-route = %d, want 404: %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("unknown api path served Content-Type %q; the SPA shell would be the bug here", ct)
		}
	})
}

// TestETagRoundTrip is api.md §1.5 on the wire: a cacheable GET answers a weak ETag, and the same
// request with that tag in If-None-Match answers 304 with no body.
func TestETagRoundTrip(t *testing.T) {
	router, token := newTestRouter(t)

	first := doRequest(router, http.MethodGet, "/api/v1/version", token)
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("200 response carried no ETag header")
	}
	if !strings.HasPrefix(tag, "W/") {
		t.Errorf("ETag %q is not weak; §1.5 requires the weak form", tag)
	}
	if cc := first.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q, want no-store (§1.5: the value is live, only the ETag caches)", cc)
	}

	second := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("If-None-Match", tag)
	router.ServeHTTP(second, req)

	if second.Code != http.StatusNotModified {
		t.Fatalf("re-request with If-None-Match = %d, want 304 (body %q)", second.Code, second.Body.String())
	}
	if second.Body.Len() != 0 {
		t.Errorf("304 carried a %d-byte body; RFC 9110 forbids one", second.Body.Len())
	}
	if second.Header().Get("ETag") != tag {
		t.Errorf("304 ETag %q differs from the 200's %q", second.Header().Get("ETag"), tag)
	}
}

func TestEmbeddedSPAAndAssets(t *testing.T) {
	router, token := newTestRouter(t)

	t.Run("shell", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET / = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET / Content-Type %q, want text/html", ct)
		}
		if !strings.Contains(strings.ToLower(rec.Body.String()), "<html") {
			t.Errorf("GET / body is not the embedded index.html (first 40 bytes: %s)",
				truncate(rec.Body.String()))
		}
	})

	t.Run("asset", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/assets/index.css", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /assets/index.css = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "css") {
			t.Errorf("asset Content-Type %q, want a css type", ct)
		}
	})

	t.Run("missing asset", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/assets/nope.css", token)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET /assets/nope.css = %d, want 404", rec.Code)
		}
	})

	// F-02: a deep link to a client-side route must serve the SPA and be gated like the shell it
	// comes from. Before Table.Lookup's second pass it resolved to no row, the gate passed the
	// request through on a RouteError, and an anonymous deep link got the shell the way `/assets/*`
	// would have if assets were in the open group — a gated path opened through an unauthenticated
	// route. An anonymous deep link now answers what an anonymous `/` answers: the 401 envelope.
	t.Run("deep link", func(t *testing.T) {
		rec := doRequest(router, http.MethodGet, "/machines/sess-1", "")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous GET /machines/sess-1 = %d, want 401 (the shell's own answer)", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"unauthenticated"`) {
			t.Errorf("anonymous deep-link body %q, want the unauthenticated envelope", truncate(rec.Body.String()))
		}
		rec = doRequest(router, http.MethodGet, "/machines/sess-1", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /machines/sess-1 with a token = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("deep-link Content-Type %q, want text/html (the client routes from here)", ct)
		}
	})

	// The other half of the second pass: a miss under a claimed top-level segment is still a
	// routing answer, not an auth one — a typo'd /api/v1 path answers the 404 envelope it did
	// before the deep-link fix, not a 401 that tells the caller to authenticate for an endpoint
	// that does not exist.
	t.Run("typo'd API path stays a 404", func(t *testing.T) {
		for _, tc := range []struct{ name, tok string }{{"anon", ""}, {"auth", token}} {
			rec := doRequest(router, http.MethodGet, "/api/v1/definitely-not-a-route", tc.tok)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s GET /api/v1/definitely-not-a-route = %d, want 404: %s",
					tc.name, rec.Code, truncate(rec.Body.String()))
			}
		}
	})
}

// TestAnonymousShellNavigation is the gate's content negotiation, pinned on both sides: an anonymous
// HTML navigation to the shell (or a deep link Lookup resolves to it, or a bundle fetch) gets the
// bytes without a credential — the browser path that renders <Login /> for an anonymous session —
// while every non-navigation form of the same paths keeps the 401 envelope. This is the pair the
// deployment defect split: the shell used to 401 for everyone and the local login form was
// unreachable in a browser whenever OIDC was configured.
func TestAnonymousShellNavigation(t *testing.T) {
	router, token := newTestRouter(t)

	// doAccept is doRequest with an Accept header — the one thing a real browser's navigation sends
	// and the one thing the negotiation branches on.
	doAccept := func(method, path, token, accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Accept", accept)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		router.ServeHTTP(rec, req)
		return rec
	}
	const nav = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

	t.Run("anonymous HTML navigation to / gets the shell", func(t *testing.T) {
		rec := doAccept(http.MethodGet, "/", "", nav)
		if rec.Code != http.StatusOK {
			t.Fatalf("anonymous GET / (Accept: text/html) = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("Content-Type %q, want text/html", ct)
		}
		if !strings.Contains(strings.ToLower(rec.Body.String()), "<html") {
			t.Errorf("body is not the embedded index.html (first 40 bytes: %s)", truncate(rec.Body.String()))
		}
	})

	t.Run("anonymous deep link with HTML navigation gets the shell", func(t *testing.T) {
		rec := doAccept(http.MethodGet, "/machines/sess-1", "", nav)
		if rec.Code != http.StatusOK {
			t.Fatalf("anonymous GET /machines/sess-1 (Accept: text/html) = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("Content-Type %q, want text/html", ct)
		}
	})

	t.Run("anonymous bundle fetch gets the asset — any Accept", func(t *testing.T) {
		// A script/stylesheet tag sends */*, and a shell whose bundle 401s renders nothing.
		rec := doRequest(router, http.MethodGet, "/assets/index.css", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("anonymous GET /assets/index.css = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
		}
	})

	t.Run("anonymous XHR to / keeps the 401 envelope", func(t *testing.T) {
		for _, accept := range []string{"application/json", "*/*", ""} {
			rec := doAccept(http.MethodGet, "/", "", accept)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("anonymous GET / (Accept: %q) = %d, want 401: %s", accept, rec.Code, truncate(rec.Body.String()))
				continue
			}
			if !strings.Contains(rec.Body.String(), `"unauthenticated"`) {
				t.Errorf("anonymous GET / (Accept: %q) body %q, want the unauthenticated envelope",
					accept, truncate(rec.Body.String()))
			}
		}
	})

	t.Run("anonymous non-GET never reaches the shell", func(t *testing.T) {
		rec := doAccept(http.MethodPost, "/", "", nav)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST / (Accept: text/html) = %d, want 401", rec.Code)
		}
	})

	t.Run("anonymous API rows keep the gate verbatim", func(t *testing.T) {
		rec := doAccept(http.MethodGet, "/api/v1/version", "", nav)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous GET /api/v1/version (Accept: text/html) = %d, want 401 — the shell rows must not open the API", rec.Code)
		}
	})

	t.Run("a stale session cookie on an HTML navigation still gets the shell", func(t *testing.T) {
		// The returning user: cookie present but no longer resolvable. AuthenticateGroup fails on it,
		// and the negotiation branch treats that like anonymous — the form is what they need.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept", nav)
		req.AddCookie(&http.Cookie{Name: "cmxweb_session", Value: strings.Repeat("0", 64)})
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET / with a stale cookie (Accept: text/html) = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
		}
	})

	t.Run("a valid credential is unchanged", func(t *testing.T) {
		rec := doAccept(http.MethodGet, "/", token, nav)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET / with a token = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("Content-Type %q, want text/html", ct)
		}
	})
}

func TestMetricsExposition(t *testing.T) {
	router, _ := newTestRouter(t)
	// --auth-metrics=none is the Deployment's setting (contract 4), so a scrape needs no token.
	rec := doRequest(router, http.MethodGet, "/metrics", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics with no credential = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "cmxweb_") {
		t.Errorf("/metrics serves a body with no cmxweb_ family; it must expose internal/metrics' registry")
	}
}

// ——— fixtures ———

// newTestRouter builds the router with the minimum real dependencies: a token-mode authenticator
// holding one admin token, and a kube.Client on an empty fake clientset whose informers are synced —
// so /readyz answers 200 instead of the not-synced 503 and every cached read is a real (empty) read.
// It returns the raw bearer token so a test can authenticate as its owner.
func newTestRouter(t *testing.T) (*Router, string) {
	t.Helper()

	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{
		ID:        "tok_test",
		Owner:     "tester",
		Role:      auth.RoleAdmin,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	// OnAuthError is the wiring main.go uses (Deps.Auth documents it): the gate renders its failures
	// through api's envelope, so a 401 carries the request id the middleware minted. Left nil, auth
	// writes its own body and §1.3's requestId is missing on exactly the responses that need it.
	authenticator, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	router, err := NewRouter(Deps{Auth: authenticator, Kube: newTestKube(t)})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, raw
}

// newTestKube returns a synced kube.Client over an empty fake clientset — kube.NewWithClientset is
// the documented seam for building a Client without a cluster.
func newTestKube(t *testing.T) *kube.Client {
	t.Helper()
	client, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace},
		fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	return client
}

// doRequest runs one request through the full handler chain (request id + access log + mux) the way
// http.Server would, with an optional bearer token.
func doRequest(router *Router, method, path, token string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	router.ServeHTTP(rec, req)
	return rec
}

// truncate shortens a body for an error message, so a stray HTML page does not flood the test output.
func truncate(s string) string {
	if len(s) <= 40 {
		return s
	}
	return s[:40] + "…"
}
