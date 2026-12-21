package auth

// session_test.go — api.md §2.5's cookie and session table: the Set-Cookie shape the SPA and the
// browser both depend on, the two lookups that share one cookie name, and refresh-on-use.
//
// The property this file is really about is attribution. OIDC and local logins share the single
// cookie name `cmxweb_session`, so the store is the only thing that knows which credential path
// issued a given session — and `--auth=oidc` must not accept a session that was minted by
// POST /api/v1/login/local. Every lookup test below therefore asserts the kind as well as the
// subject, and the expiry test asserts the session is *removed* (lazy revoke), not just reported
// invalid.

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDefaultSessionConfig(t *testing.T) {
	// api.md §2.5 verbatim: 12h idle, 7d absolute, Secure, SameSite=Lax. Lax rather than Strict is a
	// deliberate decision (the OIDC callback is a top-level navigation from the IdP), so it is pinned
	// here rather than left to a comment.
	cfg := DefaultSessionConfig()
	if cfg.Idle != 12*time.Hour {
		t.Errorf("Idle = %v, want 12h", cfg.Idle)
	}
	if cfg.Absolute != 7*24*time.Hour {
		t.Errorf("Absolute = %v, want 7d", cfg.Absolute)
	}
	if !cfg.Secure {
		t.Error("Secure = false, want true (api.md §2.5: the cookie is only sent over TLS)")
	}
	if cfg.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax (Strict would drop the OIDC callback navigation)", cfg.SameSite)
	}
}

func TestSessionConfigCookie(t *testing.T) {
	// The Set-Cookie value the browser stores. MaxAge is derived from Idle, so a wrong unit here
	// (minutes for seconds, say) logs users out an hour after login or keeps them for a year.
	cfg := DefaultSessionConfig()
	c := cfg.Cookie("sess-abc")
	if c.Name != CookieName {
		t.Errorf("Name = %q, want %q (api.md §2.5 names it cmxweb_session)", c.Name, CookieName)
	}
	if c.Value != "sess-abc" {
		t.Errorf("Value = %q, want the session id", c.Value)
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, want / (the SPA and the API share one cookie)", c.Path)
	}
	if c.MaxAge != int((12*time.Hour).Seconds()) || c.MaxAge != 43200 {
		t.Errorf("MaxAge = %d, want 43200 (Idle in seconds)", c.MaxAge)
	}
	// HttpOnly is unconditional — api.md §2.2's "a leaked SPA bundle is not a credential" depends on
	// JS being unable to read the value, which a config toggle must not be able to turn off.
	if !c.HttpOnly {
		t.Error("HttpOnly = false, want it set unconditionally")
	}
	if !c.Secure {
		t.Error("Secure = false, want it taken from the config")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax", c.SameSite)
	}
	if want := time.Now().Add(cfg.Idle); c.Expires.Sub(want) > time.Minute || c.Expires.Sub(want) < -time.Minute {
		t.Errorf("Expires = %v, want ~now+Idle (%v)", c.Expires, want)
	}

	// A non-default config must be honoured field by field (the "test can build a non-TLS variant"
	// clause in the doc comment), and must still produce an HttpOnly cookie.
	alt := SessionConfig{Idle: 90 * time.Second, Absolute: time.Hour, Secure: false, SameSite: http.SameSiteStrictMode}
	altCookie := alt.Cookie("x")
	if altCookie.MaxAge != 90 {
		t.Errorf("MaxAge = %d, want 90 (Idle 90s)", altCookie.MaxAge)
	}
	if altCookie.Secure {
		t.Error("Secure = true, want the config's false")
	}
	if altCookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("SameSite = %v, want the config's Strict", altCookie.SameSite)
	}
	if !altCookie.HttpOnly {
		t.Error("HttpOnly = false on a non-default config, want it set unconditionally")
	}
}

func TestNewSessionStoreConfig(t *testing.T) {
	// NewSessionStore is the form New() uses; NewSessionStoreConfig is the injectable one.
	if got := NewSessionStore().Config(); got != DefaultSessionConfig() {
		t.Errorf("NewSessionStore().Config() = %+v, want DefaultSessionConfig()", got)
	}
	cfg := SessionConfig{Idle: time.Minute, Absolute: time.Hour, Secure: true, SameSite: http.SameSiteStrictMode}
	if got := NewSessionStoreConfig(cfg).Config(); got != cfg {
		t.Errorf("NewSessionStoreConfig(%+v).Config() = %+v, want it stored verbatim", cfg, got)
	}
	// Idle <= 0 replaces the *whole* config with the defaults, so Absolute cannot be set on its own:
	// SessionConfig{Absolute: time.Hour} yields a 7d session, not a 1h one. Pinned because the field
	// doc calls this constructor the way to "shorten the idle window", and shortening only Idle is
	// exactly the case that silently resets the absolute cap too.
	halfHour := SessionConfig{Idle: 0, Absolute: time.Hour, Secure: false, SameSite: http.SameSiteNoneMode}
	if got := NewSessionStoreConfig(halfHour).Config(); got != DefaultSessionConfig() {
		t.Errorf("NewSessionStoreConfig(Idle:0, Absolute:1h).Config() = %+v, want the defaults (Idle <= 0 discards the whole config)", got)
	}
	if s := NewSessionStore(); s.Len() != 0 {
		t.Errorf("a new store has %d sessions, want 0", s.Len())
	}
}

func TestNewSessionID(t *testing.T) {
	// 32 random bytes, hex-encoded (64 chars) — the same entropy rule api.md §2.4 sets for tokens, so
	// a session id is not guessable and cannot collide with a neighbour's.
	seen := make(map[string]bool, 100)
	for i := 0; i < 100; i++ {
		id, err := NewSessionID()
		if err != nil {
			t.Fatalf("NewSessionID: %v", err)
		}
		if len(id) != 64 {
			t.Fatalf("NewSessionID() = %q, want 64 hex chars", id)
		}
		if b, err := hex.DecodeString(id); err != nil || len(b) != 32 {
			t.Fatalf("NewSessionID() = %q, want 32 bytes of hex (decoded %d bytes, err %v)", id, len(b), err)
		}
		if strings.ToLower(id) != id {
			t.Errorf("NewSessionID() = %q, want lowercase hex", id)
		}
		if seen[id] {
			t.Fatalf("NewSessionID() returned %q twice, want 32 bytes of entropy per call", id)
		}
		seen[id] = true
	}
}

func TestSessionStoreIssue(t *testing.T) {
	// Issue must register the session *and* hand the cookie to the response: a login that returns 200
	// without Set-Cookie is the bug class where the next request is anonymous again.
	store := NewSessionStore()
	sub := Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC}
	rec := httptest.NewRecorder()
	id, err := store.Issue(sub, rec)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if id == "" {
		t.Fatal("Issue returned an empty session id")
	}
	if store.Len() != 1 {
		t.Fatalf("Len() = %d after Issue, want 1", store.Len())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
	}
	if cookies[0].Name != CookieName || cookies[0].Value != id {
		t.Errorf("Set-Cookie = %s=%s, want %s=%s", cookies[0].Name, cookies[0].Value, CookieName, id)
	}
	// The stored subject carries the id it was issued under (the field the dto echoes as sessionId),
	// and nothing else about it changed.
	got, ok := store.Lookup(bearerlessCookieRequest(t, id))
	if !ok {
		t.Fatal("Lookup could not resolve the session that was just issued")
	}
	if got.SessionID != id {
		t.Errorf("subject.SessionID = %q, want the issued id %q", got.SessionID, id)
	}
	if got.ID != sub.ID || got.Username != sub.Username || got.Role != sub.Role || got.Credential != sub.Credential {
		t.Errorf("subject = %+v, want the one passed to Issue", got)
	}
	// A nil ResponseWriter is the documented "issue without responding" case (the OIDC callback issues
	// before redirecting); it must not panic.
	if _, err := store.Issue(sub, nil); err != nil {
		t.Errorf("Issue(sub, nil) = %v, want no error", err)
	}
	if store.Len() != 2 {
		t.Errorf("Len() = %d after a second Issue, want 2", store.Len())
	}
}

// bearerlessCookieRequest is a GET carrying only the session cookie — the shape of a cookie-authenticated
// read (no CSRF header is required on a read, api.md §2.5).
func bearerlessCookieRequest(t *testing.T, sessionID string) *http.Request {
	t.Helper()
	r := newRequest(t, http.MethodGet, "/api/v1/me")
	r.AddCookie(&http.Cookie{Name: CookieName, Value: sessionID})
	return r
}

// subjectEqual compares two subjects field by field. Subject holds a Groups slice, so the struct is not
// comparable with == and a field-by-field check is the only way to assert "the subject I issued is the
// subject that came back".
func subjectEqual(got, want Subject) bool {
	return got.ID == want.ID && got.Username == want.Username && got.DisplayName == want.DisplayName &&
		got.Email == want.Email && got.Role == want.Role && got.Credential == want.Credential &&
		got.SessionID == want.SessionID && strings.Join(got.Groups, ",") == strings.Join(want.Groups, ",")
}

func TestSessionStoreLookupKindSeparation(t *testing.T) {
	// One cookie name, two credential paths. Lookup is the OIDC path and LookupLocal the local one, and
	// each must accept only the kind that issued the session — otherwise --auth=oidc would honour a
	// session minted by the local password endpoint, which is the whole reason `session` is stored with
	// the subject.
	store := NewSessionStore()
	type lookup struct {
		name string
		fn   func(*http.Request) (Subject, bool)
	}
	lookups := []lookup{
		{"Lookup", store.Lookup},
		{"LookupLocal", store.LookupLocal},
	}
	for _, kind := range []CredentialKind{KindOIDC, KindLocal, KindToken, KindNone, CredentialKind("made-up")} {
		id, err := store.Issue(Subject{ID: "u-" + string(kind), Username: string(kind), Role: RoleMember, Credential: kind}, nil)
		if err != nil {
			t.Fatalf("Issue(%s): %v", kind, err)
		}
		r := bearerlessCookieRequest(t, id)
		for _, l := range lookups {
			got, ok := l.fn(r)
			// The two documented lookups cover the two cookie paths; a token-issued or kindless session
			// is resolvable by neither, which is what stops a bearer-only subject from being treated as a
			// session subject.
			want := (l.name == "Lookup" && kind == KindOIDC) || (l.name == "LookupLocal" && kind == KindLocal)
			if ok != want {
				t.Errorf("%s for a %s session = %v, want %v", l.name, kind, ok, want)
			}
			if ok && got.Credential != kind {
				t.Errorf("%s returned credential %q for a %s session", l.name, got.Credential, kind)
			}
			if !ok && !subjectEqual(got, Subject{}) {
				t.Errorf("%s returned %+v with ok=false, want the zero Subject", l.name, got)
			}
		}
	}
}

func TestSessionStoreLookupFailures(t *testing.T) {
	store := NewSessionStore()
	// An OIDC-kind session: the table below exercises Lookup (the OIDC path) for every case except the
	// one that names LookupLocal explicitly, and a session of the wrong kind would fail those for the
	// wrong reason.
	id, err := store.Issue(Subject{ID: "u1", Username: "alice", Role: RoleAdmin, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	for _, tc := range []struct {
		name string
		req  *http.Request
		fn   func(*http.Request) (Subject, bool)
	}{
		{"nil request", nil, store.Lookup},
		{"nil request (local)", nil, store.LookupLocal},
		{"no cookie at all", httptest.NewRequest(http.MethodGet, "https://cmx.example/api/v1/me", nil), store.Lookup},
		{"empty cookie value", cookieWithValue(t, ""), store.Lookup},
		{"a differently named cookie", reqWithOtherCookie(t, "session", id), store.Lookup},
		{"an unknown session id", bearerlessCookieRequest(t, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"), store.Lookup},
		{"an unknown session id (local)", bearerlessCookieRequest(t, "deadbeef"), store.LookupLocal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.fn(tc.req)
			if ok {
				t.Errorf("Lookup = (%+v, true), want not-found", got)
			}
			if !subjectEqual(got, Subject{}) {
				t.Errorf("Lookup returned %+v with ok=false, want the zero Subject", got)
			}
		})
	}
	// The control: the id that *was* issued resolves, so the failures above are about the cookie and
	// not about a store that resolves nothing at all.
	if _, ok := store.Lookup(bearerlessCookieRequest(t, id)); !ok {
		t.Error("the issued session did not resolve; the failure cases above prove nothing")
	}
}

func cookieWithValue(t *testing.T, value string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "https://cmx.example/api/v1/me", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: value})
	return r
}

func reqWithOtherCookie(t *testing.T, name, value string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "https://cmx.example/api/v1/me", nil)
	r.AddCookie(&http.Cookie{Name: name, Value: value})
	return r
}

func TestSessionStoreLookupRevokesExpiredSessions(t *testing.T) {
	// An expired cookie is not merely reported invalid — the store deletes it (api.md §2.6's "a session
	// that fails to resolve is gone"). A store that kept expired rows would grow forever and would keep
	// answering for a session the client still sends.
	store := NewSessionStoreConfig(SessionConfig{Idle: time.Hour, Absolute: 10 * time.Millisecond, Secure: true, SameSite: http.SameSiteLaxMode})
	id, err := store.Issue(Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if _, ok := store.Lookup(bearerlessCookieRequest(t, id)); !ok {
		t.Fatal("the session did not resolve before it expired")
	}
	time.Sleep(20 * time.Millisecond)
	if _, ok := store.Lookup(bearerlessCookieRequest(t, id)); ok {
		t.Error("Lookup accepted a session past its absolute expiry")
	}
	if n := store.Len(); n != 0 {
		t.Errorf("Len() = %d after the session expired, want 0 (Lookup must revoke the row it finds expired)", n)
	}
	// LookupLocal shares the same expiry path, and the session is already gone by the time it asks.
	store2 := NewSessionStoreConfig(SessionConfig{Idle: time.Hour, Absolute: 10 * time.Millisecond, Secure: true, SameSite: http.SameSiteLaxMode})
	id2, err := store2.Issue(Subject{ID: "u2", Username: "bob", Role: RoleMember, Credential: KindLocal}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, ok := store2.LookupLocal(bearerlessCookieRequest(t, id2)); ok {
		t.Error("LookupLocal accepted a session past its absolute expiry")
	}
	if n := store2.Len(); n != 0 {
		t.Errorf("Len() = %d after the local session expired, want 0", n)
	}
}

func TestSessionStoreRefresh(t *testing.T) {
	// Refresh is api.md §2.5's refresh-on-use. Three properties are pinned: the cookie is re-sent on the
	// response (a browser that never sees Set-Cookie again keeps the original MaxAge); one use *slides*
	// the idle window forward — newExpiry = min(now+Idle, issued+Absolute); and no sequence of uses can
	// push the session past issued+Absolute.
	//
	// For the slide to be observable at all, Issue must seed expiresAt at min(Idle, Absolute) rather than
	// at the absolute cap: a seed at the cap would make the cap comparison below inert forever, and the
	// idle window would never move — the exact bug WP9's FOLLOW-UPS recorded at session.go:178.
	store := NewSessionStoreConfig(SessionConfig{Idle: time.Hour, Absolute: 7 * 24 * time.Hour, Secure: true, SameSite: http.SameSiteLaxMode})
	sub := Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC}
	issueRec := httptest.NewRecorder()
	id, err := store.Issue(sub, issueRec)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	issuedAt := store.byID[id].issued
	idle := store.cfg.Idle
	if store.cfg.Absolute < idle {
		idle = store.cfg.Absolute
	}
	seed := issuedAt.Add(idle)
	absolute := issuedAt.Add(store.cfg.Absolute)
	if got := store.byID[id].expiresAt; !got.Equal(seed) {
		t.Fatalf("expiresAt = %v at issue time, want min(Idle, Absolute) → %v — Issue must seed the window so Refresh has somewhere to slide it to", got, seed)
	}

	time.Sleep(time.Millisecond)
	rec := httptest.NewRecorder()
	store.Refresh(bearerlessCookieRequest(t, id), rec)

	sess := store.byID[id]
	if sess == nil {
		t.Fatal("Refresh dropped the session")
	}
	if !sess.lastUsed.After(issuedAt) {
		t.Errorf("lastUsed = %v, want it moved forward from the issue time %v", sess.lastUsed, issuedAt)
	}
	if !sess.expiresAt.After(seed) {
		t.Errorf("expiresAt = %v did not move past the seed %v after a use — the idle window never slid (finding 3 / WP9 FOLLOW-UP)", sess.expiresAt, seed)
	}
	if sess.expiresAt.After(absolute) {
		t.Errorf("expiresAt = %v moved past the absolute cap %v — min(now+Idle, issued+Absolute) must hold", sess.expiresAt, absolute)
	}
	// The cookie is re-sent with the same value and the same policy.
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != CookieName || cookies[0].Value != id {
		t.Fatalf("Set-Cookie after Refresh = %+v, want %s=%s", cookies, CookieName, id)
	}
	if cookies[0].MaxAge != int(store.cfg.Idle.Seconds()) || !cookies[0].HttpOnly {
		t.Errorf("refreshed cookie = %+v, want the store's cookie policy", cookies[0])
	}

	// Extend, never shorten: a second call may only move expiresAt forward, and still not past the cap.
	before := store.byID[id].expiresAt
	store.Refresh(bearerlessCookieRequest(t, id), httptest.NewRecorder())
	after := store.byID[id].expiresAt
	if after.Before(before) {
		t.Errorf("a second Refresh shortened expiresAt from %v to %v — Refresh extends, never shortens", before, after)
	}
	if after.After(absolute) {
		t.Errorf("a second Refresh pushed expiresAt to %v, past the absolute cap %v", after, absolute)
	}

	// A request with no cookie, or an unknown one, refreshes nothing and writes no cookie.
	emptyRec := httptest.NewRecorder()
	store.Refresh(httptest.NewRequest(http.MethodGet, "https://cmx.example/api/v1/me", nil), emptyRec)
	if len(emptyRec.Result().Cookies()) != 0 {
		t.Errorf("Refresh on a cookie-less request set %d cookies, want 0", len(emptyRec.Result().Cookies()))
	}
	unknownRec := httptest.NewRecorder()
	store.Refresh(bearerlessCookieRequest(t, "not-a-session"), unknownRec)
	if len(unknownRec.Result().Cookies()) != 0 {
		t.Error("Refresh on an unknown session id set a cookie, want it to be a no-op")
	}
	// The nil-request and nil-w guards.
	store.Refresh(nil, httptest.NewRecorder())
	store.Refresh(bearerlessCookieRequest(t, id), nil)
}

func TestSessionStoreRefreshCapsAtAbsolute(t *testing.T) {
	// The cap is the other half of §2.5: with an Idle window longer than the remaining absolute
	// budget, a use must clamp the new expiry at issued+Absolute — and once there, the
	// extend-never-shorten rule makes it a fixed point. The policy here (Idle 40ms > remaining budget)
	// is the interesting case the hour-scale policy above cannot reach.
	store := NewSessionStoreConfig(SessionConfig{Idle: 40 * time.Millisecond, Absolute: 100 * time.Millisecond})
	id, err := store.Issue(Subject{ID: "u1", Username: "alice", Role: RoleAdmin, Credential: KindLocal}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	issuedAt := store.byID[id].issued
	absolute := issuedAt.Add(store.cfg.Absolute)

	time.Sleep(60 * time.Millisecond)
	store.Refresh(bearerlessCookieRequest(t, id), httptest.NewRecorder())
	if got := store.byID[id].expiresAt; !got.Equal(absolute) {
		t.Errorf("expiresAt = %v, want exactly issued+Absolute (%v) — now+Idle overshoots the cap by 65ms−40ms", got, absolute)
	}

	// A second use past the cap: min(now+Idle, issued+Absolute) is still the cap, and the cap is not
	// later than the current expiry, so the window stops sliding for good.
	time.Sleep(5 * time.Millisecond)
	store.Refresh(bearerlessCookieRequest(t, id), httptest.NewRecorder())
	if got := store.byID[id].expiresAt; !got.Equal(absolute) {
		t.Errorf("expiresAt = %v after the second Refresh, want it fixed at issued+Absolute (%v)", got, absolute)
	}
	if _, ok := store.LookupLocal(bearerlessCookieRequest(t, id)); !ok {
		t.Error("the session expired early: 65ms after issue is within the 100ms absolute budget")
	}
}

func TestSessionStoreRevoke(t *testing.T) {
	// Revoke is logout and "the role changed under this session". It removes exactly one row.
	store := NewSessionStore()
	aliceID, err := store.Issue(Subject{ID: "u1", Username: "alice", Role: RoleAdmin, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	bobID, err := store.Issue(Subject{ID: "u2", Username: "bob", Role: RoleMember, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	store.Revoke(aliceID)
	if _, ok := store.Lookup(bearerlessCookieRequest(t, aliceID)); ok {
		t.Error("Lookup still resolves a revoked session")
	}
	if _, ok := store.Lookup(bearerlessCookieRequest(t, bobID)); !ok {
		t.Error("Revoking alice's session also removed bob's")
	}
	if n := store.Len(); n != 1 {
		t.Errorf("Len() = %d, want 1", n)
	}
	// Revoking twice, or revoking an id that never existed, is a no-op rather than an error or a panic.
	store.Revoke(aliceID)
	store.Revoke("never-issued")
	store.Revoke("")
	if n := store.Len(); n != 1 {
		t.Errorf("Len() = %d after revoking unknown ids, want 1", n)
	}
}

func TestSessionStoreClear(t *testing.T) {
	// Clear is the *client-side* half of a logout response: MaxAge -1 + epoch expiry tells the browser to
	// drop the cookie. It deliberately leaves the server-side table alone. The store had no "logout"
	// method that combines both — the WP9 FOLLOW-UPS (F10) named that absence as the reason a captured
	// cookie stays valid server-side after a Clear-only logout; WP61 added Logout below, and this test
	// keeps Clear's half honest on its own.
	store := NewSessionStore()
	sub := Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC}
	id, err := store.Issue(sub, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	rec := httptest.NewRecorder()
	store.Clear(rec)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != CookieName {
		t.Errorf("Name = %q, want %q", c.Name, CookieName)
	}
	if c.Value != "" {
		t.Errorf("Value = %q, want the empty string (the cookie is being deleted, not set)", c.Value)
	}
	if c.MaxAge != -1 {
		t.Errorf("MaxAge = %d, want -1", c.MaxAge)
	}
	if !c.Expires.Equal(time.Unix(0, 0)) {
		t.Errorf("Expires = %v, want the epoch", c.Expires)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("cleared cookie policy = %+v, want the store's policy preserved so the browser matches it", c)
	}
	if _, ok := store.Lookup(bearerlessCookieRequest(t, id)); !ok {
		t.Error("Clear removed the session from the store, want it to leave the server-side row in place")
	}
	store.Clear(nil) // the nil-w guard
}

func TestSessionStoreLogout(t *testing.T) {
	// Logout is the combined method WP61's F10 names as missing: the server half (Revoke) and the
	// client half (Clear) in one call. Each assertion names the half a mutation would remove — drop
	// the Revoke line from Logout and the still-valid-session check below fails; drop the Clear line
	// and the cookie checks fail.
	store := NewSessionStore()
	aliceID, err := store.Issue(Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	bobID, err := store.Issue(Subject{ID: "u2", Username: "bob", Role: RoleMember, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	rec := httptest.NewRecorder()
	store.Logout(aliceID, rec)

	// Server half: alice's session no longer resolves — a captured cookie stops being a credential.
	if _, ok := store.Lookup(bearerlessCookieRequest(t, aliceID)); ok {
		t.Errorf("Logout left alice's session %q resolvable: the server half did not run and the session stays valid until its idle timeout", aliceID)
	}
	// Logout ends the caller's session, not the store: bob's row survives.
	if _, ok := store.Lookup(bearerlessCookieRequest(t, bobID)); !ok {
		t.Error("Logging out alice also removed bob's session")
	}
	if n := store.Len(); n != 1 {
		t.Errorf("Len() = %d, want 1", n)
	}

	// Client half: the response expires the cmxweb_session cookie.
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != CookieName {
		t.Errorf("Name = %q, want %q", c.Name, CookieName)
	}
	if c.Value != "" {
		t.Errorf("Value = %q, want the empty string — the browser still holds the logged-out cookie", c.Value)
	}
	if c.MaxAge != -1 {
		t.Errorf("MaxAge = %d, want -1 — the cookie would survive a reload", c.MaxAge)
	}
	if !c.Expires.Equal(time.Unix(0, 0)) {
		t.Errorf("Expires = %v, want the epoch", c.Expires)
	}

	// The nil-w guard still holds through Logout (Clear's), and the second call lands the second half.
	store.Logout(bobID, nil)
	if n := store.Len(); n != 0 {
		t.Errorf("Len() = %d after both logouts, want 0", n)
	}
}

func TestSessionStoreConcurrentAccess(t *testing.T) {
	// The store guards byID with an RWMutex and every request path touches it (Lookup on read, Issue on
	// login, Refresh on every authenticated request). Exercised under -race by the CI test job.
	store := NewSessionStore()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				id, err := store.Issue(Subject{ID: "u", Username: "alice", Role: RoleMember, Credential: KindOIDC}, nil)
				if err != nil {
					t.Errorf("Issue: %v", err)
					return
				}
				if _, ok := store.Lookup(bearerlessCookieRequest(t, id)); !ok {
					t.Errorf("worker %d could not resolve the session it issued", n)
					return
				}
				store.Refresh(bearerlessCookieRequest(t, id), nil)
				store.Revoke(id)
			}
		}(i)
	}
	wg.Wait()
}

func TestSessionStoreBacksTheAuthenticator(t *testing.T) {
	// The seam the router depends on: Middleware resolves a cookie through Authenticator.Sessions, so a
	// session issued for one subject must make an app-group request *that* subject's. The store is not
	// injectable through Config (New always builds NewSessionStore()), so this is the assignment main.go
	// and every test of the wired authenticator has to make.
	store := NewSessionStore()
	id, err := store.Issue(Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	a := newTestAuth(t, Config{Auth: "oidc", AuthMetrics: "none"})
	a.Sessions = store

	want := Subject{ID: "u1", Username: "alice", Role: RoleMember, Credential: KindOIDC, SessionID: id}
	rec, sub, ran := serve(a, GroupApp, cookieRequest(t, http.MethodGet, "/api/v1/me", id, false))
	if !ran {
		t.Fatalf("the handler did not run: %d %s", rec.Code, rec.Body.String())
	}
	if !subjectEqual(sub, want) {
		t.Errorf("SubjectFrom = %+v, want %+v", sub, want)
	}

	// The same request with a local-kind session is rejected under --auth=oidc, which is the same
	// property as the kind-separation test but observed through the gate rather than the store.
	localStore := NewSessionStore()
	localID, err := localStore.Issue(Subject{ID: "u2", Username: "bob", Role: RoleMember, Credential: KindLocal}, nil)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	a2 := newTestAuth(t, Config{Auth: "oidc", AuthMetrics: "none"})
	a2.Sessions = localStore
	rec2, _, ran2 := serve(a2, GroupApp, cookieRequest(t, http.MethodGet, "/api/v1/me", localID, false))
	if ran2 || rec2.Code != http.StatusUnauthorized {
		t.Errorf("a local session under --auth=oidc: code %d ran=%v, want 401 and no handler", rec2.Code, ran2)
	}
}
