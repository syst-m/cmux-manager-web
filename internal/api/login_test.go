package api

// login_test.go — WP61's coverage of POST /api/v1/logout (api.md §2.8, index row 40).
//
// The logout is the handler half of F10's missing combined method: handleLogout delegates both
// halves to auth.SessionStore.Logout, so the tests here assert the two things the response owes a
// caller and name the test each mutation of Logout would fail. Drop the Revoke line and the
// still-valid-session check below fails; drop the Clear line and the cookie check fails.
// session_test.go proves the same two halves one layer down; this file proves the route exists, the
// gate lets a logged-in caller through it (cookie with §2.5's CSRF header, or Bearer), and the body
// is the ended credential's summary — §2.3's LoginResult, not a logout-only type.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// logoutFixture is newAuthRouter over a both-mode authenticator, plus the session store handle the
// logout assertions read through. auth.New always builds the store, so no fixture parameter is
// needed for it. The mode is "both" because the cookie half needs it: under token-only auth a
// cookie is never consulted (§2.4's mode table), and the logged-in caller the cookie test
// authenticates only exists in an OIDC-capable mode.
func logoutFixture(t *testing.T) (*Router, *auth.SessionStore) {
	t.Helper()
	a, err := auth.New(auth.Config{
		Auth: "both", AuthMetrics: "none", Tokens: auth.NewMemoryTokenStore(),
		OnAuthError: WriteAuthError,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	router, _ := newAuthRouter(t, a)
	return router, a.Sessions
}

// TestLogout is the cookie-authenticated half: a session issued through the store is ended by POST
// /api/v1/logout, and both halves are then observable — the cookie stops resolving behind the gate,
// and the response expires the cmxweb_session cookie.
func TestLogout(t *testing.T) {
	router, sessions := logoutFixture(t)
	before := sessions.Len()
	// The kind matters: lookupKind matches the subject's credential against the cookie path the
	// group's mode consults, so a sessionless kind here would never resolve.
	id, err := sessions.Issue(auth.Subject{ID: "tester", Username: "tester", Role: auth.RoleMember,
		Credential: auth.KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: id})
	req.Header.Set(auth.HeaderCSRF, "1") // §2.5: cookie-authenticated writes carry X-Cmxweb: 1
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST logout = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var got dto.LoginResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode logout body: %v (body %s)", err, truncate(rec.Body.String()))
	}
	if got.Username != "tester" || got.Role != dto.Role(auth.RoleMember) {
		t.Errorf("logout body = %s/%s, want tester/member — the ended credential's summary", got.Username, got.Role)
	}

	// Server half: the logged-out cookie no longer resolves behind the gate, and the store lost
	// exactly the caller's session. A mutation without the Revoke half fails here.
	probe := httptest.NewRecorder()
	probeReq := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
	probeReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: id})
	router.ServeHTTP(probe, probeReq)
	if probe.Code != http.StatusUnauthorized {
		t.Errorf("GET version with the logged-out cookie = %d, want 401: the session is still valid server-side", probe.Code)
	}
	if n := sessions.Len(); n != before {
		t.Errorf("sessions.Len() = %d, want %d — the logout removed neither session nor left the store alone", n, before)
	}

	// Client half: the response's last Set-Cookie expires the session cookie. refreshOnUse runs
	// before the handler and may have re-set the live cookie in the same response, so the cleared
	// one is the last. A mutation without the Clear half fails here.
	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			cleared = c // last one wins: the browser applies Set-Cookie headers in order
		}
	}
	if cleared == nil {
		t.Fatalf("no Set-Cookie for %q in the logout response: the browser keeps its cookie", auth.CookieName)
	}
	if cleared.Value != "" {
		t.Errorf("cleared cookie value = %q, want the empty string", cleared.Value)
	}
	if cleared.MaxAge != -1 {
		t.Errorf("cleared cookie MaxAge = %d, want -1", cleared.MaxAge)
	}
	if !cleared.Expires.Equal(time.Unix(0, 0)) {
		t.Errorf("cleared cookie Expires = %v, want the epoch", cleared.Expires)
	}
}

// TestLogoutBearerCaller is the other credential the app group admits (§2.1): a Bearer subject has
// no session behind it, so its logout runs the revoke as a no-op on the empty session id — the
// spec's §2.8 promise that "either can meaningfully end it" holds for both.
func TestLogoutBearerCaller(t *testing.T) {
	router, token, _ := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*", DisplayName: "Test Account"},
	})
	rec := doRequest(router, http.MethodPost, "/api/v1/logout", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST logout (Bearer) = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var got dto.LoginResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode logout body: %v (body %s)", err, truncate(rec.Body.String()))
	}
	if got.Username != "tester" || got.Role != dto.Role(auth.RoleAdmin) {
		t.Errorf("logout body = %s/%s, want tester/admin", got.Username, got.Role)
	}
}
