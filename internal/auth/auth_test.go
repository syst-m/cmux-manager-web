package auth

// auth_test.go — the gate itself: the 401/403 split of api.md §2.6, the CSRF rule of §2.5, and the
// promise every handler depends on — that the subject the credential names is the subject the request
// carries once it passes through Middleware (SubjectFrom is the only way a handler learns who is
// calling, so a gap there is invisible until a secret is revealed to the wrong party).
//
// The route table's spec parity lives in internal/api/router_test.go; this file tests the semantics
// behind it — which credential a mode accepts, what an error maps to, and what the middleware does
// with the answer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newRequest is the single request constructor for these tests. httptest.NewRequest gives a non-nil
// Header and Context (a bare &http.Request{} has neither, and SubjectFrom on one panics for the wrong
// reason) and keeps the URL's path exactly as the table sees it.
func newRequest(t *testing.T, method, path string) *http.Request {
	t.Helper()
	return httptest.NewRequest(method, "https://cmx.example"+path, nil)
}

// cookieRequest builds a request carrying the session cookie for sessionID — the shape a browser
// sends after a login. The X-Cmxweb header is added only when the caller asks, because the CSRF rule
// is the thing under test, not an incidental requirement.
func cookieRequest(t *testing.T, method, path, sessionID string, withCSRFHeader bool) *http.Request {
	t.Helper()
	r := newRequest(t, method, path)
	r.Header.Set("Cookie", CookieName+"="+sessionID)
	if withCSRFHeader {
		r.Header.Set(HeaderCSRF, "1")
	}
	return r
}

// newTestAuth builds an Authenticator, failing the caller's test rather than returning an error every
// call site would have to thread. The logger is discarded so the test output stays the test's own.
func newTestAuth(t *testing.T, cfg Config) *Authenticator {
	t.Helper()
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("New(%s=%q, metrics=%q): %v", "auth", cfg.Auth, cfg.AuthMetrics, err)
	}
	return a
}

// tokenAuth returns an Authenticator on --auth=token holding one admin token, plus the raw value.
// Every cookie-free request in these tests authenticates with it, which keeps the subject under test
// unambiguous: the role and username come from the token record and nowhere else.
func tokenAuth(t *testing.T, owner string, role Role) (*Authenticator, string) {
	t.Helper()
	raw := "cmxweb_" + strings.Repeat("m", 43)
	store := NewMemoryTokenStore()
	if err := store.Add(raw, TokenRecord{ID: "t1", Owner: owner, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("token store Add: %v", err)
	}
	return newTestAuth(t, Config{Auth: "token", AuthMetrics: "none", Tokens: store}), raw
}

// bearerRequest builds a GET with an Authorization header — the api.md §2.4 script shape.
func bearerRequest(t *testing.T, method, path, token string) *http.Request {
	t.Helper()
	r := newRequest(t, method, path)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

// serve runs one request through a group's middleware and returns the response plus what the handler
// saw. The third value reports whether the handler ran at all — which is the middleware's real
// decision, and not the same question as "is there a subject on the context": a RouteError
// pass-through runs the handler with no subject, and a rejected request writes a status without
// calling it.
func serve(a *Authenticator, group Group, r *http.Request) (*httptest.ResponseRecorder, Subject, bool) {
	rec := httptest.NewRecorder()
	var (
		got Subject
		ran bool
	)
	a.Middleware(group, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		got, _ = SubjectFrom(req)
		ran = true
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec, r)
	return rec, got, ran
}

func TestRoleRankOrdering(t *testing.T) {
	// api.md §2.6 makes the ordering the contract: "a read-only caller on a member endpoint gets 403
	// with details.requiredRole" only means something if roles are comparable.
	for _, tc := range []struct {
		role Role
		want int
	}{
		{Role(""), 0},
		{RoleReadOnly, 1},
		{RoleMember, 2},
		{RoleAdmin, 3},
		{Role("nonsense"), 0},
	} {
		if got := tc.role.Rank(); got != tc.want {
			t.Errorf("Role(%q).Rank() = %d, want %d", tc.role, got, tc.want)
		}
	}
	// An empty role ranks below every named one, so a subject with no role satisfies only endpoints
	// whose Route.Role is empty — it does not satisfy read-only.
	if Role("").AtLeast(RoleReadOnly) {
		t.Error(`Role("").AtLeast(RoleReadOnly) = true, want false`)
	}
	for _, tc := range []struct {
		have, want Role
		ok         bool
	}{
		{RoleAdmin, RoleMember, true},
		{RoleAdmin, RoleReadOnly, true},
		{RoleMember, RoleAdmin, false},
		{RoleMember, RoleReadOnly, true},
		{RoleReadOnly, RoleMember, false},
		{RoleReadOnly, RoleReadOnly, true},
		{Role(""), Role(""), true},
		{RoleAdmin, Role(""), true}, // an empty want is satisfied by any subject
	} {
		if got := tc.have.AtLeast(tc.want); got != tc.ok {
			t.Errorf("Role(%q).AtLeast(%q) = %v, want %v", tc.have, tc.want, got, tc.ok)
		}
	}
}

func TestParseRole(t *testing.T) {
	// Unknown values are an error so a typo in the credentials Secret cannot silently become the most
	// permissive role.
	for _, tc := range []struct {
		in   string
		want Role
	}{
		{"read-only", RoleReadOnly},
		{"member", RoleMember},
		{"admin", RoleAdmin},
		{"ADMIN", RoleAdmin},
		{"  Member \n", RoleMember},
	} {
		got, err := ParseRole(tc.in)
		if err != nil {
			t.Errorf("ParseRole(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseRole(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{"", " ", "administrator", "superuser", "ro", "write-only", "members", "Administrator", "administrrator"} {
		if got, err := ParseRole(in); err == nil {
			t.Errorf("ParseRole(%q) = %q, want an error", in, got)
		}
	}
	// The error names the value it rejected and the set it expected: "role" alone is not actionable.
	_, err := ParseRole("superuser")
	if err == nil || !strings.Contains(err.Error(), "superuser") || !strings.Contains(err.Error(), "read-only|member|admin") {
		t.Errorf("ParseRole(\"superuser\") error = %v, want it to name the value and the valid set", err)
	}
}

func TestSubjectRequireRole(t *testing.T) {
	// api.md §2.6: the 403 body names the required role, which needs the error to carry both roles.
	admin := Subject{ID: "a", Username: "a", Role: RoleAdmin, Credential: KindToken}
	if err := admin.RequireRole(RoleReadOnly); err != nil {
		t.Errorf("admin.RequireRole(read-only) = %v, want nil", err)
	}
	if err := admin.RequireRole(""); err != nil {
		t.Errorf("admin.RequireRole(\"\") = %v, want nil (a route with no role)", err)
	}
	readOnly := Subject{ID: "r", Username: "r", Role: RoleReadOnly, Credential: KindToken}
	err := readOnly.RequireRole(RoleMember)
	if err == nil {
		t.Fatal("read-only.RequireRole(member) = nil, want a PermissionError")
	}
	var pe *PermissionError
	if !errors.As(err, &pe) {
		t.Fatalf("error %v is not a *PermissionError", err)
	}
	if pe.Subject != RoleReadOnly || pe.Required != RoleMember {
		t.Errorf("PermissionError{Subject:%q Required:%q}, want read-only/member", pe.Subject, pe.Required)
	}
	if !strings.Contains(err.Error(), "read-only") || !strings.Contains(err.Error(), "member") {
		t.Errorf("PermissionError message %q does not name both roles", err)
	}
	// An empty-role subject satisfies nothing named, including read-only.
	anon := Anonymous()
	if err := anon.RequireRole(RoleReadOnly); err == nil {
		t.Error("anonymous.RequireRole(read-only) = nil, want a PermissionError")
	}
}

func TestSubjectAuthenticated(t *testing.T) {
	// api.md §2.6's 401/403 split hangs on this: no credential is a 401, a credential without the
	// role is a 403.
	for _, tc := range []struct {
		kind CredentialKind
		want bool
	}{
		{KindNone, false},
		{CredentialKind(""), false},
		{KindOIDC, true},
		{KindLocal, true},
		{KindToken, true},
		{CredentialKind("made-up"), true},
	} {
		if got := (Subject{Credential: tc.kind}).Authenticated(); got != tc.want {
			t.Errorf("Subject{Credential:%q}.Authenticated() = %v, want %v", tc.kind, got, tc.want)
		}
	}
	a := Anonymous()
	if a.Authenticated() {
		t.Error("Anonymous() reports Authenticated() true")
	}
	if a.Credential != KindNone {
		t.Errorf("Anonymous().Credential = %q, want %q", a.Credential, KindNone)
	}
}

func TestStatusAndCodeMapping(t *testing.T) {
	// The table api.md §1.3 assigns: 404 for a path with no route, 403 for role/CSRF, 401 for the rest
	// of auth's rejections, 500 for a non-auth error that arrived here by mistake.
	for _, tc := range []struct {
		err      error
		wantCode int
		wantStr  string
	}{
		{ErrUnauthenticated, http.StatusUnauthorized, "unauthenticated"},
		{&AuthError{Cause: "unauthenticated"}, http.StatusUnauthorized, "unauthenticated"},
		{ErrCSRF, http.StatusForbidden, "forbidden"},
		{&PermissionError{Subject: RoleReadOnly, Required: RoleAdmin}, http.StatusForbidden, "forbidden"},
		{&RouteError{Method: "GET", Path: "/api/v1/nope"}, http.StatusNotFound, "not_found"},
		{fmt.Errorf("wrapped: %w", ErrUnauthenticated), http.StatusUnauthorized, "unauthenticated"},
		{fmt.Errorf("wrapped: %w", &RouteError{Method: "GET", Path: "/x"}), http.StatusNotFound, "not_found"},
		{errors.New("not an auth error"), http.StatusInternalServerError, "internal"},
	} {
		if got := Status(tc.err); got != tc.wantCode {
			t.Errorf("Status(%v) = %d, want %d", tc.err, got, tc.wantCode)
		}
		if got := Code(tc.err); got != tc.wantStr {
			t.Errorf("Code(%v) = %q, want %q", tc.err, got, tc.wantStr)
		}
	}
}

func TestAuthErrorIs(t *testing.T) {
	// errors.Is must match by cause so a caller can branch on "401 or 403" without enumerating strings.
	if !errors.Is(ErrUnauthenticated, &AuthError{Cause: "unauthenticated"}) {
		t.Error("errors.Is(ErrUnauthenticated, &AuthError{Cause:\"unauthenticated\"}) = false, want true")
	}
	if errors.Is(ErrUnauthenticated, &AuthError{Cause: "something else"}) {
		t.Error("errors.Is matched an AuthError with a different cause")
	}
	if errors.Is(ErrUnauthenticated, ErrCSRF) {
		t.Error("errors.Is matched ErrCSRF against ErrUnauthenticated")
	}
	base := errors.New("plain")
	if errors.Is(base, ErrUnauthenticated) {
		t.Error("errors.Is(plain error, ErrUnauthenticated) = true, want false")
	}
	if ErrUnauthenticated.Error() != "auth: unauthenticated" {
		t.Errorf("ErrUnauthenticated.Error() = %q, want %q", ErrUnauthenticated.Error(), "auth: unauthenticated")
	}
	if ErrCSRF.Error() != "auth: missing X-Cmxweb header on a cookie-authenticated write" {
		t.Errorf("ErrCSRF.Error() = %q", ErrCSRF.Error())
	}
	// The two sentinels must stay distinct values: collapsing them makes a CSRF failure a 401.
	if ErrCSRF == ErrUnauthenticated {
		t.Error("ErrCSRF and ErrUnauthenticated are the same value")
	}
}

func TestIsWrite(t *testing.T) {
	for _, tc := range []struct {
		method string
		want   bool
	}{
		{http.MethodGet, false},
		{"get", false},
		{http.MethodHead, false},
		{http.MethodOptions, false},
		{http.MethodPost, true},
		{"post", true},
		{http.MethodPut, true},
		{http.MethodPatch, true},
		{http.MethodDelete, true},
		{"TRACE", false},
		{"", false},
	} {
		if got := isWrite(tc.method); got != tc.want {
			t.Errorf("isWrite(%q) = %v, want %v", tc.method, got, tc.want)
		}
	}
}

func TestNewValidatesEveryModeAtStartup(t *testing.T) {
	// "unset or invalid is a startup error — the default must be a real mode, never silently open"
	// (api.md §2.1). New is where that is enforced for both flags and all three groups at once.
	for _, tc := range []struct {
		name, app, metrics string
		wantErr            bool
	}{
		{"empty app flag", "", "none", true},
		{"empty metrics flag", "oidc", "", true},
		{"both empty", "", "", true},
		// The two WP50 flips: the app group takes off as of WP50 — the e2e harness's
		// auth.mode: off profile — so off and its normalised alias both start clean.
		{"app off is the WP50 profile", "off", "none", false},
		{"app none normalises to off, so it is the profile too", "none", "none", false},
		{"bogus app mode", "oidcv2", "none", true},
		{"bogus metrics mode", "oidc", "bogus", true},
		{"the shipped pair", "oidc", "none", false},
		{"token app, off metrics", "token", "off", false},
		{"both app, token metrics (observability.md §1.2 hardened)", "both", "token", false},
		{"local app, oidc metrics", "local", "oidc", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(Config{Auth: tc.app, AuthMetrics: tc.metrics})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("New(auth=%q, metrics=%q) = nil error, want a startup error", tc.app, tc.metrics)
				}
				return
			}
			if err != nil {
				t.Fatalf("New(auth=%q, metrics=%q): %v", tc.app, tc.metrics, err)
			}
			// The open group has no flag: it is always off, and New must say so.
			if a.Modes[GroupOpen] != ModeOff {
				t.Errorf("Modes[open] = %q, want %q", a.Modes[GroupOpen], ModeOff)
			}
			wantApp, _ := ParseMode(tc.app)
			if a.Modes[GroupApp] != wantApp {
				t.Errorf("Modes[app] = %q, want %q", a.Modes[GroupApp], wantApp)
			}
			wantMetrics, _ := ParseMode(tc.metrics)
			if a.Modes[GroupMetrics] != wantMetrics {
				t.Errorf("Modes[metrics] = %q, want %q", a.Modes[GroupMetrics], wantMetrics)
			}
		})
	}
}

func TestNewValidatesOIDCConfigWhenOIDCIsNeeded(t *testing.T) {
	// WP19 finding 2. New never called cfg.OIDC.Validate(), so a deployment whose --auth=oidc pointed
	// at a typo'd issuer — or an empty client id — started cleanly and discovered the fault at first
	// login. The fix validates the OIDC block in New, gated: only when a supplied config meets a
	// group that actually consults OIDC. The gate matters in both directions: an empty config under
	// --auth=local (no --oidc-* flag ever set) must not break every non-OIDC deployment, and
	// cmd/cmxweb always supplies the default endpoint set, so the only zero-config callers are direct
	// auth.Config constructions like internal/api's wiring tests.
	broken := OIDCConfig{Issuer: "freeidp"} // not absolute, and no client id
	good := DefaultOIDCConfig()
	good.ClientID = "cmux-manager-web"
	for _, tc := range []struct {
		name           string
		app, metrics   string
		oidc           OIDCConfig
		wantErr        bool
		wantErrMessage string
	}{
		{"a supplied-but-broken config under --auth=oidc fails at startup", "oidc", "none", broken, true, "client_id is required"},
		{"the same under --auth=both", "both", "none", broken, true, "client_id is required"},
		{"an issuer-only config under --auth=oidc", "oidc", "none", OIDCConfig{Issuer: "https://freeidp.internal"}, true, "client_id is required"},
		{"a supplied-but-broken config when only the metrics group needs OIDC", "local", "oidc", broken, true, "client_id is required"},
		{"the same under --auth-metrics=both", "token", "both", broken, true, "client_id is required"},
		{"a supplied-but-broken config under --auth=local with metrics off", "local", "none", broken, false, ""},
		{"a supplied-but-broken config under --auth=token with metrics off", "token", "none", broken, false, ""},
		{"a zero config under --auth=oidc is absent, not invalid (direct auth.Config construction)", "oidc", "none", OIDCConfig{}, false, ""},
		{"a zero config under the shipped pair", "oidc", "none", OIDCConfig{}, false, ""},
		{"a complete valid config", "oidc", "none", good, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Config{Auth: tc.app, AuthMetrics: tc.metrics, OIDC: tc.oidc})
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("New(auth=%q, metrics=%q): %v, want no error", tc.app, tc.metrics, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("New(auth=%q, metrics=%q) with a broken OIDC config = nil, want a startup error", tc.app, tc.metrics)
			}
			if !strings.Contains(err.Error(), tc.wantErrMessage) {
				t.Errorf("New error = %q, want it to contain %q", err, tc.wantErrMessage)
			}
		})
	}
}

func TestNewDefaultsToTheDefaultTable(t *testing.T) {
	a := newTestAuth(t, Config{Auth: "oidc", AuthMetrics: "none"})
	if len(a.Table) == 0 {
		t.Fatal("New with no Table produced an empty table instead of Default()")
	}
	if len(a.Table) != len(Default()) {
		t.Errorf("New produced %d rows, want the %d of Default()", len(a.Table), len(Default()))
	}
	// An explicit table must be kept, not merged: a test or a v1.1 install that passes its own table
	// would otherwise silently run the shipped one.
	custom := Table{{Method: http.MethodGet, Path: "/healthz", Group: GroupOpen}}
	withCustom := newTestAuth(t, Config{Table: custom, Auth: "oidc", AuthMetrics: "none"})
	if len(withCustom.Table) != 1 || withCustom.Table[0].Path != "/healthz" {
		t.Errorf("New with an explicit table produced %v", withCustom.Table)
	}
}

func TestModeFor(t *testing.T) {
	a := newTestAuth(t, Config{Auth: "both", AuthMetrics: "token"})
	for _, g := range []Group{GroupOpen, GroupApp, GroupMetrics} {
		if _, err := a.ModeFor(g); err != nil {
			t.Errorf("ModeFor(%q): %v", g, err)
		}
	}
	if m, _ := a.ModeFor(GroupApp); m != ModeBoth {
		t.Errorf("ModeFor(app) = %q, want %q", m, ModeBoth)
	}
	if m, _ := a.ModeFor(GroupOpen); m != ModeOff {
		t.Errorf("ModeFor(open) = %q, want %q", m, ModeOff)
	}
	// A group with no mode configured is a wiring bug and must be an error, not "" (which ValidateFor
	// would then reject as an unknown group anyway — the point is that the caller learns which).
	hand := &Authenticator{Table: Default(), Modes: map[Group]Mode{GroupApp: ModeOIDC}}
	if _, err := hand.ModeFor(GroupMetrics); err == nil {
		t.Error("ModeFor(metrics) with no metrics mode configured = nil, want an error")
	}
	if _, err := hand.ModeFor(Group("orbit")); err == nil {
		t.Error("ModeFor(\"orbit\") = nil, want an error")
	}
	// A hand-built Authenticator still re-validates through ModeFor — what that check can catch
	// changed in WP50: app+off used to be the ValidateFor contradiction it refused, and now the
	// refusals it keeps are the open group's and the unknown group's.
	handOff := &Authenticator{Table: Default(), Modes: map[Group]Mode{GroupApp: ModeOff, GroupOpen: ModeOff, GroupMetrics: ModeOff}}
	if _, err := handOff.ModeFor(GroupApp); err != nil {
		t.Errorf("ModeFor(app) with mode off = %v, want nil since WP50 (the e2e off profile)", err)
	}
	if _, err := handOff.ModeFor(Group("orbit")); err == nil {
		t.Error("ModeFor(orbit) on the off hand-built Authenticator = nil, want an error")
	}
}

func TestMiddlewareOpenGroupNeedsNoCredential(t *testing.T) {
	// The open group answers with no credential at all — a distroless image has no exec probes, so
	// kubelet calls /healthz with no Authorization header and no cookie jar.
	a, _ := tokenAuth(t, "frank", RoleAdmin)
	for _, path := range []string{"/healthz", "/api/v1/healthz", "/readyz", "/api/v1/readyz", "/login", "/login/callback"} {
		rec, sub, ok := serve(a, GroupOpen, newRequest(t, http.MethodGet, path))
		if !ok {
			t.Errorf("%s: handler saw no subject in the context", path)
			continue
		}
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s → %d, want 200: %s", path, rec.Code, rec.Body.String())
		}
		if sub.Credential != KindNone {
			t.Errorf("GET %s authenticated as %q, want the anonymous subject", path, sub.Credential)
		}
	}
	// The metrics group with --auth-metrics=off behaves the same way.
	rec, sub, ok := serve(a, GroupMetrics, newRequest(t, http.MethodGet, "/metrics"))
	if !ok || rec.Code != http.StatusOK {
		t.Errorf("GET /metrics → %d, ok=%v", rec.Code, ok)
	}
	if sub.Credential != KindNone {
		t.Errorf("/metrics subject = %+v, want anonymous", sub)
	}
}

func TestMiddlewareCarriesTheCredentialSubject(t *testing.T) {
	// The property every handler depends on: the subject the credential names is the subject the
	// request carries afterwards. A handler that reads a different subject logs the wrong actor and
	// reveals the wrong user's data.
	a, raw := tokenAuth(t, "ci-bot", RoleMember)
	rec, sub, ok := serve(a, GroupApp, bearerRequest(t, http.MethodGet, "/api/v1/version", raw))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/version → %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !ok {
		t.Fatal("the handler found no subject in the request context")
	}
	if sub.Username != "ci-bot" || sub.ID != "ci-bot" {
		t.Errorf("subject = %+v, want the token's owner ci-bot", sub)
	}
	if sub.Role != RoleMember {
		t.Errorf("subject role = %q, want member (from the token record)", sub.Role)
	}
	if sub.Credential != KindToken {
		t.Errorf("subject credential = %q, want token", sub.Credential)
	}
}

func TestMiddlewareAppGroupRejectsNoCredential(t *testing.T) {
	a, _ := tokenAuth(t, "frank", RoleAdmin)
	rec, _, ok := serve(a, GroupApp, newRequest(t, http.MethodGet, "/api/v1/version"))
	if ok {
		t.Error("a rejected request still reached the handler")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/version with no credential → %d, want 401", rec.Code)
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the fallback error body %q: %v", rec.Body.String(), err)
	}
	if body.Error.Code != "unauthenticated" {
		t.Errorf("error.code = %q, want unauthenticated", body.Error.Code)
	}
	if body.Error.Message != "auth: unauthenticated" {
		t.Errorf("error.message = %q, want %q", body.Error.Message, "auth: unauthenticated")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want the JSON media type", ct)
	}
}

func TestMiddlewareRoleGateAnswers403Not401(t *testing.T) {
	// api.md §2.6: a read-only caller on a member endpoint gets 403 with details.requiredRole — the
	// 401/403 split is the contract, and collapsing it hides "you may log in but not do this".
	a, raw := tokenAuth(t, "viewer", RoleReadOnly)
	rec, _, ok := serve(a, GroupApp, bearerRequest(t, http.MethodPost, "/api/v1/sessions/abc/restart", raw))
	if ok {
		t.Error("a role-denied request reached its handler")
	}
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST /sessions/abc/restart as read-only → %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "member") || !strings.Contains(body, "read-only") {
		t.Errorf("403 body %q does not name the required role and the subject's own", body)
	}
	// The same caller may read: the 403 is about the endpoint, not the credential.
	if rec, _, ok := serve(a, GroupApp, bearerRequest(t, http.MethodGet, "/api/v1/version", raw)); !ok || rec.Code != http.StatusOK {
		t.Errorf("GET /api/v1/version as read-only → %d ok=%v, want 200", rec.Code, ok)
	}
	// An admin token passes the same member route.
	admin, adminTok := tokenAuth(t, "frank", RoleAdmin)
	if rec, _, ok := serve(admin, GroupApp, bearerRequest(t, http.MethodPost, "/api/v1/sessions/abc/restart", adminTok)); !ok || rec.Code != http.StatusOK {
		t.Errorf("POST /sessions/abc/restart as admin → %d ok=%v, want 200", rec.Code, ok)
	}
}

func TestMiddlewarePassesUnroutedPathsToTheHandler(t *testing.T) {
	// auth.RouteError is a routing answer, not an auth one: Go's `/` pattern is the global catch-all,
	// so a typo'd /api/v1 path still reaches a handler. The gate must hand it over (handleSPA answers
	// the JSON 404) instead of inventing an auth body — a 401 for a path that does not exist tells the
	// caller to authenticate when the real answer is that the endpoint is gone.
	a, raw := tokenAuth(t, "frank", RoleAdmin)
	unrouted := newRequest(t, http.MethodGet, "/api/v1/definitely-not-a-route")
	rec, _, ok := serve(a, GroupApp, unrouted)
	if !ok {
		t.Fatal("the handler for an unrouted path never ran")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("unrouted path → %d, want the handler's own answer (200 here): %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "auth:") {
		t.Errorf("the gate wrote an auth body for an unrouted path: %s", body)
	}
	// The unrouted request is passed through unauthenticated — the gate resolved no subject because
	// there is no row to authenticate against — so the handler must not be handed an empty actor it
	// would record as the audit actor.
	if _, hasSub := SubjectFrom(unrouted); hasSub {
		t.Error("an unrouted request reached the handler with a subject attached, want none")
	}
	// The SPA shell row is a real row, so it authenticates normally instead of passing through: with
	// --auth=token it needs the token (200 with one, 401 without).
	rec, sub, ok := serve(a, GroupApp, bearerRequest(t, http.MethodGet, "/", raw))
	if !ok || rec.Code != http.StatusOK {
		t.Errorf("GET / with a token → %d ok=%v, want 200", rec.Code, ok)
	}
	if sub.Credential != KindToken {
		t.Errorf("GET / authenticated as %q, want the token subject", sub.Credential)
	}
	if rec, _, ok := serve(a, GroupApp, newRequest(t, http.MethodGet, "/")); ok || rec.Code != http.StatusUnauthorized {
		t.Errorf("GET / with no credential → %d ok=%v, want 401", rec.Code, ok)
	}
}

func TestMiddlewareUsesTheInjectedOnAuthError(t *testing.T) {
	// internal/api owns the error envelope; the middleware must not write a second one.
	var calledWith error
	custom := newTestAuth(t, Config{
		Auth:        "token",
		AuthMetrics: "none",
		OnAuthError: func(w http.ResponseWriter, r *http.Request, err error) {
			calledWith = err
			w.WriteHeader(http.StatusTeapot)
		},
	})
	rec, _, ok := serve(custom, GroupApp, newRequest(t, http.MethodGet, "/api/v1/version"))
	if ok {
		t.Error("a failed authentication still reached the handler")
	}
	if rec.Code != http.StatusTeapot {
		t.Errorf("status = %d, want the OnAuthError writer's 418", rec.Code)
	}
	if !errors.Is(calledWith, ErrUnauthenticated) {
		t.Errorf("OnAuthError received %v, want ErrUnauthenticated", calledWith)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("OnAuthError wrote a body on top of the injected one: %q", rec.Body.String())
	}
}

func TestCSRFMatrix(t *testing.T) {
	// api.md §2.5: "CSRF is covered by X-Cmxweb: 1, rejected server-side on cookie-authenticated
	// writes". Token callers are exempt — a script is not a browser and cannot be CSRF'd.
	//
	// The gate here runs --auth=both so both credential paths are live on one Authenticator: in
	// token-only mode a cookie request never reaches the CSRF check at all (it is a 401 before the
	// session is read), and in oidc-only mode a local session is not found. Both cases below use the
	// credential the mode actually consults.
	raw := "cmxweb_" + strings.Repeat("v", 43)
	store := NewMemoryTokenStore()
	if err := store.Add(raw, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	a := newTestAuth(t, Config{Auth: "both", AuthMetrics: "none", Tokens: store})
	sid, err := a.Sessions.Issue(Subject{ID: "sub-1", Username: "frank", Role: RoleAdmin, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Sessions.Issue: %v", err)
	}

	// A cookie-authenticated write without the header is a 403 (not a 401: the caller is authenticated).
	noHeader := cookieRequest(t, http.MethodPost, "/api/v1/sessions/abc/restart", sid, false)
	rec, _, ok := serve(a, GroupApp, noHeader)
	if ok {
		t.Error("a cookie write without X-Cmxweb reached its handler")
	}
	if rec.Code != http.StatusForbidden {
		t.Errorf("cookie write without X-Cmxweb → %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "X-Cmxweb") {
		t.Errorf("403 body %q does not name the missing header", rec.Body.String())
	}

	// The same write with the header passes.
	withHeader := cookieRequest(t, http.MethodPost, "/api/v1/sessions/abc/restart", sid, true)
	if rec, _, ok := serve(a, GroupApp, withHeader); !ok || rec.Code != http.StatusOK {
		t.Errorf("cookie write with X-Cmxweb → %d ok=%v, want 200", rec.Code, ok)
	}
	// A read needs no header: the rule covers methods that mutate.
	if rec, _, ok := serve(a, GroupApp, cookieRequest(t, http.MethodGet, "/api/v1/version", sid, false)); !ok || rec.Code != http.StatusOK {
		t.Errorf("cookie read without X-Cmxweb → %d ok=%v, want 200", rec.Code, ok)
	}
	// A token-authenticated write needs no header even though it is a write.
	if rec, _, ok := serve(a, GroupApp, bearerRequest(t, http.MethodPost, "/api/v1/sessions/abc/restart", raw)); !ok || rec.Code != http.StatusOK {
		t.Errorf("token write without X-Cmxweb → %d ok=%v, want 200 (tokens are CSRF-exempt)", rec.Code, ok)
	}
	// The header value must be exactly "1": "true"/"0" are not the documented token.
	bogus := cookieRequest(t, http.MethodPost, "/api/v1/sessions/abc/restart", sid, false)
	bogus.Header.Set(HeaderCSRF, "true")
	if rec, _, ok := serve(a, GroupApp, bogus); ok || rec.Code != http.StatusForbidden {
		t.Errorf("cookie write with X-Cmxweb: true → %d ok=%v, want 403", rec.Code, ok)
	}
}

func TestAuthenticateModeCredentialMatrix(t *testing.T) {
	// Which credential each mode accepts (mode.go Accepts) and which store it reads
	// (auth.go authenticate). The two cookie paths share one cookie name, so a local session must not
	// satisfy --auth=oidc and vice versa: that is the difference between "logged in via freeidp" and
	// "logged in via the bootstrap password", and the audit trail records it.
	raw := "cmxweb_" + strings.Repeat("n", 43)
	store := NewMemoryTokenStore()
	if err := store.Add(raw, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	sessions := NewSessionStore()
	oidcSID, err := sessions.Issue(Subject{ID: "sub-1", Username: "frank@x", Role: RoleAdmin, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue(oidc): %v", err)
	}
	localSID, err := sessions.Issue(Subject{ID: "admin", Username: "admin", Role: RoleAdmin, Credential: KindLocal}, nil)
	if err != nil {
		t.Fatalf("Issue(local): %v", err)
	}

	for _, tc := range []struct {
		name     string
		app      string
		req      *http.Request
		wantCred CredentialKind
		wantErr  bool
	}{
		{"token mode, bearer", "token", bearerRequest(t, http.MethodGet, "/api/v1/version", raw), KindToken, false},
		{"token mode, no credential", "token", newRequest(t, http.MethodGet, "/api/v1/version"), "", true},
		{"token mode, oidc cookie only", "token", cookieRequest(t, http.MethodGet, "/api/v1/version", oidcSID, false), "", true},
		{"oidc mode, oidc cookie", "oidc", cookieRequest(t, http.MethodGet, "/api/v1/version", oidcSID, false), KindOIDC, false},
		{"oidc mode, local cookie", "oidc", cookieRequest(t, http.MethodGet, "/api/v1/version", localSID, false), "", true},
		{"oidc mode, bearer", "oidc", bearerRequest(t, http.MethodGet, "/api/v1/version", raw), KindToken, false},
		{"local mode, local cookie", "local", cookieRequest(t, http.MethodGet, "/api/v1/version", localSID, false), KindLocal, false},
		{"local mode, oidc cookie", "local", cookieRequest(t, http.MethodGet, "/api/v1/version", oidcSID, false), "", true},
		{"local mode, bearer", "local", bearerRequest(t, http.MethodGet, "/api/v1/version", raw), KindToken, false},
		{"both mode, oidc cookie", "both", cookieRequest(t, http.MethodGet, "/api/v1/version", oidcSID, false), KindOIDC, false},
		{"both mode, local cookie (the fallthrough)", "both", cookieRequest(t, http.MethodGet, "/api/v1/version", localSID, false), KindLocal, false},
		{"both mode, no credential", "both", newRequest(t, http.MethodGet, "/api/v1/version"), "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAuth(t, Config{Auth: tc.app, AuthMetrics: "none", Tokens: store})
			a.Sessions = sessions
			sub, err := a.Authenticate(GroupApp, tc.req)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Authenticate = %+v, want an error", sub)
				}
				if !errors.Is(err, ErrUnauthenticated) {
					t.Errorf("Authenticate error = %v, want ErrUnauthenticated", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Authenticate: %v", err)
			}
			if sub.Credential != tc.wantCred {
				t.Errorf("Authenticate credential = %q, want %q", sub.Credential, tc.wantCred)
			}
		})
	}
}

func TestAuthenticatePrefersBearerOverCookie(t *testing.T) {
	// api.md §2.4 gives tokens their own path and their own rate-limit bucket, and "a request carrying
	// both a cookie and a token is a script, not a browser" — so the token must win, or a stale cookie
	// silently overrides the credential the caller is testing with.
	a, raw := tokenAuth(t, "ci-bot", RoleMember)
	sid, err := a.Sessions.Issue(Subject{ID: "someone-else", Username: "cookie-user", Role: RoleReadOnly, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	r := cookieRequest(t, http.MethodGet, "/api/v1/version", sid, false)
	r.Header.Set("Authorization", "Bearer "+raw)
	sub, err := a.Authenticate(GroupApp, r)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if sub.Credential != KindToken || sub.Username != "ci-bot" {
		t.Errorf("Authenticate = %+v, want the bearer subject ci-bot/token, not the cookie's", sub)
	}
}

func TestOffModeAnonymousOnAGatedRoute(t *testing.T) {
	// WP50: off became a legal mode for the app group — the e2e harness's auth.mode: off profile,
	// the one in which the login form is fillable in a browser (docs/testing/matrix.md's G4) — and
	// the role check has to answer it correctly. Under off, authenticate() admits the unauthenticated
	// subject by design, so a role failure on a gated row is "no credential at all", which api.md
	// §2.6 answers with 401 — not the 403 a bare RequireRole would produce. The SPA depends on the
	// 401 half exactly: loadSession renders the login form on a 401 from /api/v1/me and shows the
	// error panel for anything else (web/src/state/app.ts), so a 403 there would serve the SPA and
	// still hide the form behind an ErrorPanel.
	a := newTestAuth(t, Config{Auth: "off", AuthMetrics: "none"})

	// The profile's serving half: a row the table declares with no role — the SPA shell — passes
	// through as the anonymous subject. The form is served to anyone; that is the whole point.
	if sub, err := a.AuthenticateGroup(GroupApp, newRequest(t, http.MethodGet, "/")); err != nil {
		t.Errorf("off app group, GET / = %v, want the anonymous subject", err)
	} else if sub.Credential != KindNone {
		t.Errorf("GET / subject = %+v, want the anonymous subject", sub)
	}

	// The gated half: /api/v1/me requires read-only. The anonymous off-mode subject must fail as
	// 401 — the error's identity and the status and code Status()/Code() map it to.
	_, err := a.AuthenticateGroup(GroupApp, newRequest(t, http.MethodGet, "/api/v1/me"))
	if !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("off app group, GET /api/v1/me = %v (%T), want ErrUnauthenticated", err, err)
	}
	if got := Status(err); got != http.StatusUnauthorized {
		t.Errorf("Status(off anonymous on /api/v1/me) = %d, want 401", got)
	}
	if got := Code(err); got != "unauthenticated" {
		t.Errorf("Code(off anonymous on /api/v1/me) = %q, want %q", got, "unauthenticated")
	}

	// The control the rewrite must not eat: under off, authenticate() ignores credentials entirely —
	// WP19's bearer rule and the ModeOff switch agree — so even a valid token resolves to the
	// anonymous subject. A read-only bearer on /api/v1/config/history (an admin row) therefore
	// answers 401 like everything else: §2.6's 403 half has no off-mode case to live in at all.
	// That is what makes the rewrite total — it fires on the subjectless and only the subjectless,
	// never on a credential the gate let through and judged.
	store := NewMemoryTokenStore()
	if err := store.Add("cmxweb_"+strings.Repeat("k", 43), TokenRecord{
		ID: "t1", Owner: "frank", Role: RoleReadOnly, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	a.Tokens = store
	_, err = a.AuthenticateGroup(GroupApp, bearerRequest(t, http.MethodGet, "/api/v1/config/history", "cmxweb_"+strings.Repeat("k", 43)))
	if !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("off app group, read-only bearer on /api/v1/config/history = %v (%T), want ErrUnauthenticated", err, err)
	}
}

func TestBearerTokenOnAnOffGroupIsIgnored(t *testing.T) {
	// WP19 finding 3. authenticate checked bearer before the mode switch, so a stray Authorization
	// header on an open route 401'd: ModeOff.Accepts(KindToken) is false, and the request died before
	// the switch could answer it anonymously. The chosen reading — ignore the header under ModeOff —
	// keeps ModeOff's contract ("the only value that lets an unauthenticated request through") true
	// of every request: a stale proxy header or a client that always sends its token must not 401
	// /healthz, /readyz or the login redirects. The control below is what the ignore must not eat:
	// the same token on the app group still authenticates.
	raw := "cmxweb_" + strings.Repeat("k", 43)
	store := NewMemoryTokenStore()
	if err := store.Add(raw, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	a := newTestAuth(t, Config{Auth: "oidc", AuthMetrics: "none", Tokens: store})

	for _, tc := range []struct{ name, path, token string }{
		{"a valid token on an open route", "/healthz", raw},
		{"a bogus token on an open route", "/readyz", "cmxweb_bogus"},
		{"a valid token on the login entry point", "/login", raw},
		{"a valid token on the login callback", "/login/callback", raw},
	} {
		rec, sub, ok := serve(a, GroupOpen, bearerRequest(t, http.MethodGet, tc.path, tc.token))
		if !ok || rec.Code != http.StatusOK {
			t.Errorf("%s: %s → %d, ok=%v, want 200: %s", tc.name, tc.path, rec.Code, ok, rec.Body.String())
			continue
		}
		if sub.Credential != KindNone {
			t.Errorf("%s: subject = %+v, want the anonymous subject", tc.name, sub)
		}
	}

	// The control: the ignore must not leak into a gated group. The same token on the app group is
	// still a script with a token.
	rec, sub, ok := serve(a, GroupApp, bearerRequest(t, http.MethodGet, "/api/v1/version", raw))
	if !ok || rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/version with bearer → %d, ok=%v: %s", rec.Code, ok, rec.Body.String())
	}
	if sub.Credential != KindToken || sub.Username != "frank" {
		t.Errorf("app-group bearer subject = %+v, want frank/token", sub)
	}
}

func TestOffModeHonoursAValidSession(t *testing.T) {
	// WP58. The bearer test above is the guard for the ignore rule; this is the other half of the
	// same branch. Under ModeOff, authenticate() consulted the session stores for neither credential,
	// so on the off profile the cookie POST /api/v1/login/local mints never authenticated a second
	// request: /api/v1/me 401'd with a valid jar, loadSession() could not restore across a reload,
	// and the shell survived only on the client-side authed status. Off means "no credential
	// required", not "credentials discarded" — the session lookup now runs before the Anonymous()
	// fallback. The assertion is on the subject's *identity*, not merely err == nil: the old branch
	// passes an error-free assertion for the anonymous subject too. GroupOpen is ModeOff in every
	// profile, so this tests the /login branch of local, oidc and both as well as the e2e one.
	a := newTestAuth(t, Config{Auth: "off", AuthMetrics: "none"})
	oidcSID, err := a.Sessions.Issue(Subject{ID: "sub-1", Username: "frank@x", Role: RoleAdmin, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue(oidc): %v", err)
	}
	localSID, err := a.Sessions.Issue(Subject{ID: "admin", Username: "admin", Role: RoleMember, Credential: KindLocal}, nil)
	if err != nil {
		t.Fatalf("Issue(local): %v", err)
	}

	for _, tc := range []struct {
		name     string
		sid      string
		wantUser string
		wantRole Role
	}{
		{"a valid local session authenticates as itself", localSID, "admin", RoleMember},
		{"a valid oidc session authenticates as itself", oidcSID, "frank@x", RoleAdmin},
	} {
		sub, err := a.Authenticate(GroupApp, cookieRequest(t, http.MethodGet, "/api/v1/me", tc.sid, false))
		if err != nil {
			t.Fatalf("%s: Authenticate: %v", tc.name, err)
		}
		if sub.Username != tc.wantUser || sub.Role != tc.wantRole {
			t.Errorf("%s: subject = %+v, want %s/%s — not the anonymous subject", tc.name, sub, tc.wantUser, tc.wantRole)
		}
	}

	// The control the fix must not eat: a cookie that names no session still resolves anonymously.
	// An expired or revoked cookie is the same two-value miss — ok == false, fall through — so the
	// off profile keeps its contract of "the only value that lets an unauthenticated request through".
	sub, err := a.Authenticate(GroupApp, cookieRequest(t, http.MethodGet, "/api/v1/me", "sid-nobody-issued", false))
	if err != nil {
		t.Fatalf("unknown session cookie: Authenticate: %v", err)
	}
	if sub.Credential != KindNone || sub.Authenticated() {
		t.Errorf("unknown session cookie: subject = %+v, want the anonymous subject", sub)
	}
}

func TestAuthenticateNilAuthenticator(t *testing.T) {
	// A nil *Authenticator is the shape of "auth was never configured". It must answer 401 rather than
	// nil-dereference in the middleware, and it must not answer as the anonymous subject (which would
	// make an unconfigured app group serve the SPA to everyone).
	var a *Authenticator
	if _, err := a.Authenticate(GroupApp, newRequest(t, http.MethodGet, "/api/v1/version")); err == nil {
		t.Error("Authenticate on a nil Authenticator = nil error, want an error")
	}
	if _, err := a.AuthenticateGroup(GroupApp, newRequest(t, http.MethodGet, "/api/v1/version")); err == nil {
		t.Error("AuthenticateGroup on a nil Authenticator = nil error, want an error")
	}
	if _, err := a.Authenticate(Group("orbit"), newRequest(t, http.MethodGet, "/x")); err == nil {
		t.Error("Authenticate with a nil Authenticator and an unknown group = nil, want an error")
	}
}

func TestAuthenticateGroupUnknownGroup(t *testing.T) {
	a, _ := tokenAuth(t, "frank", RoleAdmin)
	if _, err := a.AuthenticateGroup(Group("orbit"), newRequest(t, http.MethodGet, "/x")); err == nil {
		t.Error("AuthenticateGroup with an unknown group = nil, want an error")
	}
	// A nil request is not a request: ErrUnauthenticated, not a panic inside bearerToken.
	if _, err := a.Authenticate(GroupApp, nil); err == nil {
		t.Error("Authenticate with a nil request = nil, want an error")
	}
}

func TestAuthenticateTokenStoreNil(t *testing.T) {
	// --auth=oidc on an install with no token source yet: a bearer header must be a 401, not a nil
	// method call on a nil TokenStore.
	a := newTestAuth(t, Config{Auth: "oidc", AuthMetrics: "none"})
	if a.Tokens != nil {
		t.Fatal("an unconfigured TokenStore should be nil here")
	}
	if _, err := a.Authenticate(GroupApp, bearerRequest(t, http.MethodGet, "/api/v1/version", "cmxweb_x")); err == nil {
		t.Error("a bearer token against a nil TokenStore = nil error, want ErrUnauthenticated")
	}
}

func TestContextWithSubjectRoundTrip(t *testing.T) {
	want := Subject{ID: "frank", Username: "frank", Role: RoleAdmin, Credential: KindToken}
	r := newRequest(t, http.MethodGet, "/api/v1/version")
	got, ok := SubjectFrom(ContextWithSubject(r, want))
	if !ok {
		t.Fatal("SubjectFrom on a request the middleware stored = false")
	}
	// Subject holds a slice (Groups), so it is not comparable with ==; the fields the middleware is
	// asked to carry are compared one by one.
	if got.ID != want.ID || got.Username != want.Username || got.Role != want.Role || got.Credential != want.Credential {
		t.Errorf("SubjectFrom = %+v, want %+v", got, want)
	}
	// A request that never passed through the middleware: ok=false, which a handler treats as a 500
	// rather than logging an empty actor.
	if _, ok := SubjectFrom(r); ok {
		t.Error("SubjectFrom on a plain request = true, want false")
	}
	if _, ok := SubjectFrom(nil); ok {
		t.Error("SubjectFrom(nil) = true, want false")
	}
	// A context carrying something else under an unrelated key must not satisfy the lookup.
	other := r.WithContext(context.Background())
	if _, ok := SubjectFrom(other); ok {
		t.Error("SubjectFrom found a subject in a context that holds none")
	}
}

func TestWriteErrorFallbackBody(t *testing.T) {
	// The fallback body is the dto shape internal/api writes too; a middleware-written 401 that is not
	// the envelope shape breaks every client that parses `error.code`.
	a, _ := tokenAuth(t, "frank", RoleAdmin)
	for _, err := range []error{ErrUnauthenticated, ErrCSRF, &PermissionError{Subject: RoleReadOnly, Required: RoleAdmin}} {
		rec := httptest.NewRecorder()
		a.WriteError(rec, newRequest(t, http.MethodGet, "/api/v1/version"), err)
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if decErr := json.Unmarshal(rec.Body.Bytes(), &body); decErr != nil {
			t.Fatalf("WriteError(%v) body %q: %v", err, rec.Body.String(), decErr)
		}
		if body.Error.Code != Code(err) {
			t.Errorf("WriteError(%v) code = %q, want %q", err, body.Error.Code, Code(err))
		}
		if body.Error.Message != err.Error() {
			t.Errorf("WriteError(%v) message = %q, want %q", err, body.Error.Message, err.Error())
		}
		if rec.Code != Status(err) {
			t.Errorf("WriteError(%v) status = %d, want %d", err, rec.Code, Status(err))
		}
	}
}

func TestCookieNameAndHeaderConstants(t *testing.T) {
	// The SPA, the login handler, the manifest and the middleware all have to agree on these strings;
	// a rename in one place is a login that silently never sets a readable cookie.
	if CookieName != "cmxweb_session" {
		t.Errorf("CookieName = %q, want %q", CookieName, "cmxweb_session")
	}
	if HeaderCSRF != "X-Cmxweb" {
		t.Errorf("HeaderCSRF = %q, want %q", HeaderCSRF, "X-Cmxweb")
	}
	if HeaderRequestID != "X-Cmxweb-Request-Id" {
		// The single declaration since WP27's F-09 collapse; internal/api aliases this constant.
		t.Errorf("HeaderRequestID = %q, want %q", HeaderRequestID, "X-Cmxweb-Request-Id")
	}
}

func TestAuthenticatorEventWithNilLogger(t *testing.T) {
	// event() logs through a *slog.Logger that Config may leave nil (logx.Default() is the documented
	// fallback). A nil dereference here would 500 every authenticated request built without a logger.
	hand := &Authenticator{Table: Default(), Modes: map[Group]Mode{GroupApp: ModeToken, GroupOpen: ModeOff, GroupMetrics: ModeOff}}
	hand.event(KindToken, "success") // must not panic
	hand.event(KindNone, "denied")
}

// ——— M8/WP99: grants ride on the subject ———

// TestAuthenticateAttachesGrants is C3's test: authenticate resolves the credential and then reads
// the grant set from Config.Grants once per request. Three subjects exercise the three shapes the
// source can answer with — one grant, a wired-empty slice (an admin with no namespace grants), and
// a nil slice — and the asked list is what makes the "no cache" half falsifiable: the source must
// be consulted once per request, never reused across them. Delete the sub.Namespaces assignment in
// authenticate and the first assertion below is the one that fails.
func TestAuthenticateAttachesGrants(t *testing.T) {
	store := NewMemoryTokenStore()
	mustAdd := func(ch byte, owner string, role Role) string {
		raw := "cmxweb_" + strings.Repeat(string(ch), 43)
		if err := store.Add(raw, TokenRecord{ID: "t-" + owner, Owner: owner, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatalf("token store Add(%s): %v", owner, err)
		}
		return raw
	}
	aliceTok := mustAdd('a', "sub-alice", RoleMember)
	adminTok := mustAdd('d', "sub-admin", RoleAdmin)
	carolTok := mustAdd('c', "sub-carol", RoleReadOnly)

	var asked []string
	a := newTestAuth(t, Config{
		Auth: "token", AuthMetrics: "none", Tokens: store,
		Grants: func(_ context.Context, sub string) ([]string, error) {
			asked = append(asked, sub)
			switch sub {
			case "sub-alice":
				return []string{"ade-sandbox"}, nil
			case "sub-admin":
				return []string{}, nil // the source answered with a slice it knows is empty
			default:
				return nil, nil
			}
		},
	})

	alice, err := a.Authenticate(GroupApp, bearerRequest(t, "GET", "/api/v1/me", aliceTok))
	if err != nil {
		t.Fatalf("Authenticate(alice): %v", err)
	}
	if len(alice.Namespaces) != 1 || alice.Namespaces[0] != "ade-sandbox" {
		t.Errorf("alice.Namespaces = %#v, want [ade-sandbox]", alice.Namespaces)
	}

	admin, err := a.Authenticate(GroupApp, bearerRequest(t, "GET", "/api/v1/me", adminTok))
	if err != nil {
		t.Fatalf("Authenticate(admin): %v", err)
	}
	if admin.Namespaces != nil {
		t.Errorf("admin.Namespaces = %#v, want nil — an empty grant set must normalize to nil, not []string{}", admin.Namespaces)
	}
	// The admin and the one-grant member must stay distinguishable: role separates them, and the
	// field itself must not be the only thing lying about it.
	if admin.Role != RoleAdmin || alice.Role != RoleMember {
		t.Errorf("roles = %q/%q, want admin/member", admin.Role, alice.Role)
	}

	carol, err := a.Authenticate(GroupApp, bearerRequest(t, "GET", "/api/v1/me", carolTok))
	if err != nil {
		t.Fatalf("Authenticate(carol): %v", err)
	}
	if carol.Namespaces != nil {
		t.Errorf("carol.Namespaces = %#v, want nil", carol.Namespaces)
	}

	if got := strings.Join(asked, " "); got != "sub-alice sub-admin sub-carol" {
		t.Errorf("grant source asked for %q — want exactly one lookup per authenticated request, in order", got)
	}
}

// TestAuthenticateGrantSourceErrorPropagates is the failed-read half: a source that errors makes
// authenticate error. The alternative — swallowing it into an empty set — would hand every member
// of a failed store an empty fleet and a silent privilege downgrade.
func TestAuthenticateGrantSourceErrorPropagates(t *testing.T) {
	store := NewMemoryTokenStore()
	raw := "cmxweb_" + strings.Repeat("m", 43)
	if err := store.Add(raw, TokenRecord{ID: "t1", Owner: "sub-alice", Role: RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("token store Add: %v", err)
	}
	boom := errors.New("namespace_grants: connection reset")
	called := 0
	a := newTestAuth(t, Config{
		Auth: "token", AuthMetrics: "none", Tokens: store,
		Grants: func(_ context.Context, _ string) ([]string, error) {
			called++
			return nil, boom
		},
	})
	sub, err := a.Authenticate(GroupApp, bearerRequest(t, "GET", "/api/v1/me", raw))
	if !errors.Is(err, boom) {
		t.Errorf("Authenticate err = %v, want it to wrap %q (subject %+v)", err, boom, sub)
	}
	if called != 1 {
		t.Errorf("grant source called %d times, want 1 — the read happened, it failed", called)
	}
}

// TestAuthenticateAnonymousCarriesNoGrants is the skipped-read half: an off-mode request with no
// credential resolves anonymously, and there is no key to look up. The source here reports loudly
// if it is ever consulted — a grant read on the anonymous path would be a lookup of "".
func TestAuthenticateAnonymousCarriesNoGrants(t *testing.T) {
	a := newTestAuth(t, Config{
		Auth: "off", AuthMetrics: "none",
		Grants: func(_ context.Context, sub string) ([]string, error) {
			t.Errorf("grant source consulted for %q — anonymous subjects must skip the read", sub)
			return nil, nil
		},
	})
	sub, err := a.Authenticate(GroupOpen, newRequest(t, "GET", "/api/v1/me"))
	if err != nil {
		t.Fatalf("Authenticate(open): %v", err)
	}
	if sub.Credential != KindNone {
		t.Errorf("credential = %q, want KindNone", sub.Credential)
	}
	if sub.Namespaces != nil {
		t.Errorf("anonymous Namespaces = %#v, want nil", sub.Namespaces)
	}
}

// TestGrantSubIsTheSubClaim pins D2's seam: the grant key is the sub claim, and the seam is the
// one function that says so. F64 names the column after the claim; if the column is ever keyed on
// something else, grantSub is the place that changes and usernameFromClaims (the display name)
// stays exactly as it was.
func TestGrantSubIsTheSubClaim(t *testing.T) {
	c := &Claims{Subject: "sub-abc", PreferredUsername: "alice", Email: "alice@example.test"}
	if got := grantSub(c); got != "sub-abc" {
		t.Errorf("grantSub = %q, want sub-abc — the grant key is the sub claim", got)
	}
	if got := usernameFromClaims(c); got != "alice" {
		t.Errorf("usernameFromClaims = %q, want alice — the display name must not move with the key", got)
	}
}
