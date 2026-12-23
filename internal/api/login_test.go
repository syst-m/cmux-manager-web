package api

// login_test.go — WP61's coverage of POST /api/v1/logout (api.md §2.8, index row 40), plus M8's
// coverage of seedUser (WP101): the users-table row both login mints establish.
//
// The logout is the handler half of F10's missing combined method: handleLogout delegates both
// halves to auth.SessionStore.Logout, so the tests here assert the two things the response owes a
// caller and name the test each mutation of Logout would fail. Drop the Revoke line and the
// still-valid-session check below fails; drop the Clear line and the cookie check fails.
// session_test.go proves the same two halves one layer down; this file proves the route exists, the
// gate lets a logged-in caller through it (cookie with §2.5's CSRF header, or Bearer), and the body
// is the ended credential's summary — §2.3's LoginResult, not a logout-only type.
//
// The seedUser half (the tests after the "seedUser" banner below) closes WP101's verification gap:
// the coordinator's `if true { return }` mutation right after the Store nil-check survived the
// whole suite — the seam between auth and the M8 users table had no assertion on it. The four
// tests below pin the behaviour login.go's comment claims: the local mint, the OIDC mint, the
// merge onto an existing row (the `existing` branch's "both" source), and the grant clock's
// preservation across a repeat login.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/store"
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

// ——— M8 (WP101): seedUser ———

// seedFixture is a both-mode authenticator with one local account and a fake IdP. The IdP is an
// httptest server answering two paths: /jwks publishes the public half of a test-minted RSA key
// (the modulus and exponent, base64url big-endian per RFC 7517 §6.3.1), and /token answers the code
// exchange with whatever id_token idToken holds — the exchange itself is unmodelled, so any code
// works. The OIDC config names the same server for issuer, token endpoint and JWKS endpoint, so
// Verify's `iss` check passes against a claim the fixture writes itself. The auth package's own
// test harness (mustRP, testKeys) lives in _test.go files of package auth and cannot be imported
// from here, so the fixture signs its own JWS: the module has no JWT dependency by design (jwks.go's
// header note), and RS256 over SHA-256 is a few lines of crypto/rsa.
//
// The local account carries a real bcrypt hash: seedUser copies the credential source's hash onto
// the row, so the assertion compares against the exact string auth.HashPassword minted. The "*"
// the other fixtures use would accept nothing and would not tell the copy from a placeholder.
type seedFixture struct {
	t         *testing.T
	router    *Router
	store     *store.Memory
	idpURL    string
	key       *rsa.PrivateKey
	frankHash string

	// idToken is the token /token answers with; each test sets it before driving the callback.
	// The mutex keeps the handler goroutine's read of it honest under -race.
	idToken string
	mu      sync.Mutex
}

const seedFixtureKid = "seed-test-key"

func newSeedFixture(t *testing.T) *seedFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	f := &seedFixture{t: t, key: key}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/jwks":
			n := base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes())
			e := base64.RawURLEncoding.EncodeToString(new(big.Int).SetInt64(int64(key.PublicKey.E)).Bytes())
			w.Header().Set("Content-Type", "application/json")
			// The recorder's writes cannot fail; the explicit discard satisfies errcheck, which
			// lint-go runs over the test files too.
			_, _ = fmt.Fprintf(w, `{"keys":[{"kty":"RSA","kid":%q,"use":"sig","alg":"RS256","n":%q,"e":%q}]}`,
				seedFixtureKid, n, e)
		case "/token":
			f.mu.Lock()
			tok := f.idToken
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"access_token":"seed-test-access","token_type":"Bearer","expires_in":3600,"id_token":%q}`, tok)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	f.idpURL = srv.URL

	frankHash, err := auth.HashPassword("s3cret-frank")
	if err != nil {
		t.Fatalf("auth.HashPassword: %v", err)
	}
	f.frankHash = frankHash

	a, err := auth.New(auth.Config{
		Auth: "both", AuthMetrics: "none", Tokens: auth.NewMemoryTokenStore(),
		OnAuthError: WriteAuthError,
		OIDC: auth.OIDCConfig{
			Issuer: srv.URL, AuthorizationURL: srv.URL + "/authorize",
			TokenURL: srv.URL + "/token", JWKSURL: srv.URL + "/jwks",
			ClientID: "cmxweb",
		},
		Local: auth.LocalConfig{Users: []auth.LocalUser{
			{Username: "frank", DisplayName: "Frank Frandsen", Email: "frank@example.test",
				Role: auth.RoleMember, PasswordHash: frankHash},
		}},
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	f.router, f.store = newAuthRouter(t, a)
	return f
}

// signIDToken hand-builds the id_token: an RS256 JWS over the fixture's key, carrying iss (the
// fake issuer), aud (the client id Verify checks), a future exp, and any extra claims the test
// names. Only the claims the Claims struct reads are set; the rest of the token is whatever a
// minimal JWS needs.
func (f *seedFixture) signIDToken(extra map[string]any) string {
	b64 := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	claims := map[string]any{
		"iss": f.idpURL,
		"aud": "cmxweb",
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	for k, v := range extra {
		claims[k] = v
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		f.t.Fatalf("marshal id_token claims: %v", err)
	}
	signingInput := b64([]byte(`{"alg":"RS256","typ":"JWT","kid":"`+seedFixtureKid+`"}`)) +
		"." + b64(payload)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		f.t.Fatalf("rsa.SignPKCS1v15: %v", err)
	}
	return signingInput + "." + b64(sig)
}

// oidcLogin drives the §2.2 flow the callback needs: GET /login mints the state and 302s to the
// authorize URL whose query carries it, and the callback replays that state with a code the fake
// token endpoint accepts. Returns the callback's recorder.
func (f *seedFixture) oidcLogin(idToken string) *httptest.ResponseRecorder {
	f.t.Helper()
	f.mu.Lock()
	f.idToken = idToken
	f.mu.Unlock()
	rec := doRequest(f.router, http.MethodGet, "/login", "")
	if rec.Code != http.StatusFound {
		f.t.Fatalf("GET /login = %d, want 302: %s", rec.Code, truncate(rec.Body.String()))
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		f.t.Fatalf("parse /login Location %q: %v", rec.Header().Get("Location"), err)
	}
	state := loc.Query().Get("state")
	if state == "" {
		f.t.Fatalf("no state parameter in the /login redirect: %q", rec.Header().Get("Location"))
	}
	return doRequest(f.router, http.MethodGet, "/login/callback?code=seed-code&state="+url.QueryEscape(state), "")
}

// localLogin posts frank's credentials to /api/v1/login/local and demands the 200.
func (f *seedFixture) localLogin() {
	f.t.Helper()
	body, err := json.Marshal(dto.LoginLocalRequest{Username: "frank", Password: "s3cret-frank"})
	if err != nil {
		f.t.Fatalf("marshal login body: %v", err)
	}
	if rec := doBody(f.router, http.MethodPost, "/api/v1/login/local", "", string(body)); rec.Code != http.StatusOK {
		f.t.Fatalf("POST /api/v1/login/local = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// seedGrantFor is the grant assertion in one shape: the subject holds exactly one namespace grant,
// and the caller checks what it is. One entry is the point — the idempotence test leans on it.
func (f *seedFixture) seedGrantFor(sub string) store.NamespaceGrant {
	f.t.Helper()
	grants, err := f.store.Namespaces().ListForSub(context.Background(), sub)
	if err != nil {
		f.t.Fatalf("ListForSub(%q): %v", sub, err)
	}
	if len(grants) != 1 {
		f.t.Fatalf("sub %q holds %d namespace grants, want exactly 1: %+v", sub, len(grants), grants)
	}
	return grants[0]
}

// TestSeedUserLocalMint is the local credential's call on seedUser: a POST /api/v1/login/local
// for an account the store has never seen establishes the row — resolved by username, so the row's
// ID is the credential's own — with the source "local", the display name and mail the Secret
// carries, and the PasswordHash copied verbatim from the credential source. The `existing` branch
// is inert here (the store starts empty), so the row is seedUser's row literal and nothing else.
func TestSeedUserLocalMint(t *testing.T) {
	f := newSeedFixture(t)
	if got := snapshotUsers(t, f.store); len(got) != 0 {
		t.Fatalf("the fixture must start with an empty users table, found %v", got)
	}
	f.localLogin()

	row, err := f.store.Users().Get(context.Background(), "frank")
	if err != nil {
		t.Fatalf("Users().Get after the local mint: %v", err)
	}
	if row.Source != "local" {
		t.Errorf("seeded row Source = %q, want local", row.Source)
	}
	if row.ID != "frank" || row.Username != "frank" || row.Sub != "frank" {
		t.Errorf("seeded row identity = %q/%q (sub %q), want frank throughout", row.ID, row.Username, row.Sub)
	}
	if row.PasswordHash != f.frankHash {
		t.Errorf("seeded PasswordHash = %q, want the credential source's hash %q", row.PasswordHash, f.frankHash)
	}
	if row.DisplayName != "Frank Frandsen" || row.Email != "frank@example.test" {
		t.Errorf("seeded row names %q <%s>, want the Secret's display name and mail",
			row.DisplayName, row.Email)
	}

	g := f.seedGrantFor("frank")
	if g.Namespace != "cmux-u-frank" {
		t.Errorf("default grant = %q, want cmux-u-frank", g.Namespace)
	}
	if g.GrantedAt.IsZero() {
		t.Error("the default grant's GrantedAt is zero — Put stamped nothing")
	}
}

// TestSeedUserOIDCMint is the OIDC credential's call on seedUser: the callback's subject — ID is
// the sub claim, the username the preferred_username claim — establishes the row with the source
// "oidc" and the display name and mail the claims carry. No local credential stands behind this
// subject, and the store starts empty, so the row's PasswordHash stays empty: an OIDC-only account
// enters the table through the callback and nothing else.
func TestSeedUserOIDCMint(t *testing.T) {
	f := newSeedFixture(t)
	rec := f.oidcLogin(f.signIDToken(map[string]any{
		"sub": "u-dana", "preferred_username": "dana",
		"name": "Dana Delacroix", "email": "dana@example.test",
	}))
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /login/callback = %d, want 302: %s", rec.Code, truncate(rec.Body.String()))
	}

	row, err := f.store.Users().Get(context.Background(), "u-dana")
	if err != nil {
		t.Fatalf("Users().Get after the OIDC mint: %v", err)
	}
	if row.Source != "oidc" {
		t.Errorf("seeded row Source = %q, want oidc", row.Source)
	}
	if row.ID != "u-dana" || row.Sub != "u-dana" || row.Username != "dana" {
		t.Errorf("seeded row identity = %q/%q (sub %q), want u-dana/dana (sub u-dana)",
			row.ID, row.Username, row.Sub)
	}
	if row.DisplayName != "Dana Delacroix" || row.Email != "dana@example.test" {
		t.Errorf("seeded row names %q <%s>, want the claims' name and email",
			row.DisplayName, row.Email)
	}
	if row.PasswordHash != "" {
		t.Errorf("seeded PasswordHash = %q, want empty — the OIDC leg carries no hash to copy",
			row.PasswordHash)
	}

	g := f.seedGrantFor("u-dana")
	if g.Namespace != "cmux-u-dana" {
		t.Errorf("default grant = %q, want cmux-u-dana", g.Namespace)
	}
}

// TestSeedUserMergesOntoExistingRow exercises the branch the two mint tests leave inert: the row
// already exists (the shape buildDeps' local-config loop leaves behind), and the OIDC leg knows
// none of the fields it carries — no `name` or `email` claim, no hash — so the `existing` branch
// preserves all three, and the source merges: the row said "local", the login says "oidc", and
// §9.1's enum reports the union, "both". Without the branch the OIDC login would blank the name,
// the mail and the hash an admin had written through the table.
func TestSeedUserMergesOntoExistingRow(t *testing.T) {
	f := newSeedFixture(t)
	const legacyHash = "$2a$10$existingrowhashmustsurvivethemerge0000000000000000000000"
	if err := f.store.Users().Upsert(context.Background(), store.User{
		ID: "dana", Username: "dana", Source: "local", Sub: "dana",
		DisplayName: "Dana Local", Email: "dana@secret.test", PasswordHash: legacyHash,
	}); err != nil {
		t.Fatalf("pre-seed the existing row: %v", err)
	}

	// No name or email claim: the subject arrives blank in all three preserved fields.
	rec := f.oidcLogin(f.signIDToken(map[string]any{
		"sub": "dana", "preferred_username": "dana",
	}))
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /login/callback = %d, want 302: %s", rec.Code, truncate(rec.Body.String()))
	}

	row, err := f.store.Users().Get(context.Background(), "dana")
	if err != nil {
		t.Fatalf("Users().Get after the merge: %v", err)
	}
	if row.Source != "both" {
		t.Errorf("merged row Source = %q, want both — the existing row said local and the login says oidc",
			row.Source)
	}
	if row.DisplayName != "Dana Local" {
		t.Errorf("merged DisplayName = %q, want the existing row's to survive", row.DisplayName)
	}
	if row.Email != "dana@secret.test" {
		t.Errorf("merged Email = %q, want the existing row's to survive", row.Email)
	}
	if row.PasswordHash != legacyHash {
		t.Errorf("merged PasswordHash = %q, want the existing row's to survive", row.PasswordHash)
	}

	g := f.seedGrantFor("dana")
	if g.Namespace != "cmux-u-dana" {
		t.Errorf("default grant = %q, want cmux-u-dana", g.Namespace)
	}
}

// TestSeedUserOIDCLoginKeepsTheLocalAccountsCredential is WP101's review finding C: the preserve
// block resolved the row by sub.ID alone, so an OIDC login over a local-minted or Secret-seeded
// account — one whose sub claim differs from the id the row carries — found no row, skipped the
// block, and the first Upsert hit the UNIQUE-username branch; the retry re-upserted with an empty
// PasswordHash (no local branch runs on an OIDC leg), wiping the stored bcrypt hash and leaving
// the row claiming "oidc" where §9.1's enum says "both".
//
// The account arrives the way a deployment's does — a local login first — then logs in through the
// OIDC leg under a sub claim the row never carried. The fix resolves by both keys before building
// the row, so the write lands on the row the lookup found: the hash survives, the source merges,
// and the table still holds one account.
func TestSeedUserOIDCLoginKeepsTheLocalAccountsCredential(t *testing.T) {
	f := newSeedFixture(t)
	f.localLogin()

	// The OIDC leg under a foreign subject id for the same account.
	rec := f.oidcLogin(f.signIDToken(map[string]any{
		"sub": "u-frank-oidc", "preferred_username": "frank",
	}))
	if rec.Code != http.StatusFound {
		f.t.Fatalf("GET /login/callback = %d, want 302: %s", rec.Code, truncate(rec.Body.String()))
	}

	row, err := f.store.Users().Get(context.Background(), "frank")
	if err != nil {
		f.t.Fatalf("Users().Get after the OIDC login: %v", err)
	}
	if row.PasswordHash != f.frankHash {
		t.Errorf("PasswordHash = %q after the OIDC login, want the stored hash %q — the retry's "+
			"empty-hash upsert wiped it", truncate(row.PasswordHash), truncate(f.frankHash))
	}
	if row.Source != "both" {
		t.Errorf("row Source = %q after the OIDC login over a local row, want both", row.Source)
	}
	if row.ID != "frank" || row.Username != "frank" {
		t.Errorf("row identity = %q/%q, want frank throughout — the OIDC subject's id must not "+
			"fork the account", row.ID, row.Username)
	}
	if row.DisplayName != "Frank Frandsen" || row.Email != "frank@example.test" {
		t.Errorf("row names %q <%s>, want the values the local leg left behind to survive",
			row.DisplayName, row.Email)
	}
	if got := snapshotUsers(t, f.store); len(got) != 1 {
		t.Errorf("after the two logins the table holds %d row(s), want 1 — the OIDC login duplicated it",
			len(got))
	}

	// The grant: still exactly one, and its clock did not move — the OIDC login re-asserted the
	// account under the identity its grants already live under.
	g := f.seedGrantFor("frank")
	if g.Namespace != "cmux-u-frank" {
		t.Errorf("default grant = %q, want cmux-u-frank", g.Namespace)
	}
	if g.GrantedAt.IsZero() {
		t.Error("the grant's GrantedAt is zero — the OIDC login re-stamped it")
	}
}

// TestSeedUserKeepsTheStoredRoleAcrossLogin is WP101's review finding B: the preserve block copied
// DisplayName, Email, PasswordHash and the "both" promotion — but not Role — so an admin demotion
// written through PUT /users/{id}/role was silently undone the next time the demoted account
// logged in, contradicting api.md §9.2's "group claims propose a default; the stored role
// overrides". The claim is a default for a first-ever login only.
//
// frank's Secret role is member, so the demotion targets read-only — a role no credential source
// proposes for him, which makes any reversion back to member measurably wrong. The demotion runs
// through the real route on a real admin bearer token; the re-login is a second local POST, the
// same mint the first login used.
func TestSeedUserKeepsTheStoredRoleAcrossLogin(t *testing.T) {
	f := newSeedFixture(t)
	f.localLogin()

	// An admin token for the demotion: the fixture's token store is empty, so mint one through the
	// store the same way handleUserTokensCreate does.
	ts, ok := f.router.deps.Auth.Tokens.(*auth.MemoryTokenStore)
	if !ok {
		f.t.Fatal("the fixture's token store is not the concrete MemoryTokenStore")
	}
	const adminTok = "tok_review_b_admin"
	if err := ts.Add(adminTok, auth.TokenRecord{
		ID: tokenID(adminTok), Owner: "frank", Role: auth.RoleAdmin,
		CreatedAt: time.Now(), Description: "WP101 review B",
	}); err != nil {
		f.t.Fatalf("seed the admin token: %v", err)
	}

	// The demotion, through the route: member → read-only.
	demote := doBody(f.router, http.MethodPut, "/api/v1/users/frank/role", adminTok, `{"role":"read-only"}`)
	if demote.Code != http.StatusOK {
		f.t.Fatalf("PUT /users/frank/role = %d, want 200: %s", demote.Code, truncate(demote.Body.String()))
	}
	if row, err := f.store.Users().Get(context.Background(), "frank"); err != nil {
		f.t.Fatalf("Users().Get after the demotion: %v", err)
	} else if row.Role != store.RoleReadOnly {
		f.t.Fatalf("the demoted row reads %q, want read-only — the route's own write failed", row.Role)
	}

	// The target's next login. Pre-fix, the row's role reverts to the Secret's member here.
	f.localLogin()

	row, err := f.store.Users().Get(context.Background(), "frank")
	if err != nil {
		f.t.Fatalf("Users().Get after the re-login: %v", err)
	}
	if row.Role != store.RoleReadOnly {
		t.Errorf("row Role = %q after the demoted account logged in again, want read-only — "+
			"seedUser's preserve block reverted the admin's write", row.Role)
	}
}

// TestFiftyOneLoginWritesNothing is WP101's review finding G: both mints called seedUser *above*
// the `Auth.Sessions == nil` 501 guard, so a deployment with Store set and Sessions unset answered
// 501 on every login and still wrote the user row and the default grant. The 501 says the session
// mint is unimplemented; a mint the guard rejects establishes no account, so nothing may enter the
// table for it. The seed now sits below the guard at both sites.
//
// The fixture is newSeedFixture with the field the guard reads nulled — auth.New always sets
// Sessions, so the nil has to be hand-made to match the deployment shape the finding names. The
// same logins the other seed tests demand 200 from now demand 501, and after either leg the table
// is still empty: no row under the local leg's subject and none under the OIDC leg's foreign sub.
func TestFiftyOneLoginWritesNothing(t *testing.T) {
	f := newSeedFixture(t)
	f.router.deps.Auth.Sessions = nil

	// The local mint: authenticated against the real bcrypt hash, cleared, and then the guard.
	body, err := json.Marshal(dto.LoginLocalRequest{Username: "frank", Password: "s3cret-frank"})
	if err != nil {
		f.t.Fatalf("marshal login body: %v", err)
	}
	rec := doBody(f.router, http.MethodPost, "/api/v1/login/local", "", string(body))
	if rec.Code != http.StatusNotImplemented {
		f.t.Fatalf("POST /api/v1/login/local with Sessions unset = %d, want 501: %s",
			rec.Code, truncate(rec.Body.String()))
	}
	if rows := snapshotUsers(t, f.store); len(rows) != 0 {
		t.Errorf("after the 501 local mint the table holds %d row(s) (%v), want none — "+
			"seedUser ran above the guard", len(rows), rows)
	}

	// The OIDC mint: the other door, same guard. Its sub claim is foreign to the table, so the
	// grant check below runs under both the foreign sub and the username the row would have
	// carried.
	rec = f.oidcLogin(f.signIDToken(map[string]any{
		"sub": "u-frank-oidc", "preferred_username": "frank",
	}))
	if rec.Code != http.StatusNotImplemented {
		f.t.Fatalf("GET /login/callback with Sessions unset = %d, want 501: %s",
			rec.Code, truncate(rec.Body.String()))
	}
	if rows := snapshotUsers(t, f.store); len(rows) != 0 {
		t.Errorf("after the 501 callback the table holds %d row(s) (%v), want none", len(rows), rows)
	}
	for _, key := range []string{"u-frank-oidc", "frank", "cmux-u-frank"} {
		grants, err := f.store.Namespaces().ListForSub(context.Background(), key)
		if err != nil {
			f.t.Fatalf("ListForSub(%q): %v", key, err)
		}
		if len(grants) != 0 {
			t.Errorf("sub %q holds %d grant(s) after the two 501 logins, want none — "+
				"seedUser's grant Put ran above the guard: %+v", key, len(grants), grants)
		}
	}
}

// TestSeedUserRepeatLoginKeepsGrantClock is the "every login is a re-assert" half of seedUser's
// contract: a second local login replaces the row in place — the table still holds exactly one
// account — and the default grant's clock does not move. seedUser reads the held GrantedAt and
// hands it back to Put; without that preservation the grant would be re-stamped and the account's
// age in its own namespace would reset on every login.
func TestSeedUserRepeatLoginKeepsGrantClock(t *testing.T) {
	f := newSeedFixture(t)
	f.localLogin()
	first := f.seedGrantFor("frank").GrantedAt
	if first.IsZero() {
		t.Fatal("the first login's grant has a zero GrantedAt")
	}

	// A real gap, so a re-stamped clock is measurably later than the held one.
	time.Sleep(60 * time.Millisecond)
	f.localLogin()

	if got := snapshotUsers(t, f.store); len(got) != 1 {
		t.Errorf("after two logins the table holds %d row(s), want 1 — the repeat login duplicated it",
			len(got))
	}
	second := f.seedGrantFor("frank").GrantedAt
	if !second.Equal(first) {
		t.Errorf("grant GrantedAt moved %s → %s across the repeat login; the clock must hold",
			first.Format(time.RFC3339Nano), second.Format(time.RFC3339Nano))
	}
}
