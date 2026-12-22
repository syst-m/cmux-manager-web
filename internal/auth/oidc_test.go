package auth

// oidc_test.go — api.md §2.2's authorization-code-with-PKCE flow: the endpoint set, the PKCE pair,
// the state store, the token exchange, and the ID-token claims the Subject is built from.
//
// The failure class this file guards is "a login that can never complete". Every one of the freeidp
// bugs in that section is a string that is almost right — an issuer that is the DNS name instead of
// the IP freeidp signs with, a redirect_uri that differs between /authorize and /token, a state that
// is accepted twice. Each is invisible until a real browser tries to log in, and each is one table row
// here.
//
// Scope note, and the one that used to be here: the interim shipped in WP27 quoted the audit's F-01
// residual as "The signature is not yet verified against the JWKS — M3 adds the key fetch", and the
// Verify tests below asserted the claim checks, the allowlist and the decoding, but not a signature.
// WP30 closed that residual (jwks.go), so the note is gone and the fixtures changed with it: jwtFor now
// signs every payload with the RSA key from jwks_test.go and mustRP points every RP here at the JWKS
// document built there. A test that asserted "the claims parse" now also asserts "the issuer signed
// them" — and a fixture that used to pass on shape alone has to be signed to keep passing.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDefaultOIDCConfig(t *testing.T) {
	// The endpoint set api.md §2.2 verified against freeidp. The issuer is the IP form and not the
	// in-cluster DNS name — freeidp signs with the IP issuer, so validating `iss` against a name it
	// never signs with fails every login. That makes this string worth pinning as a constant.
	cfg := DefaultOIDCConfig()
	for _, tc := range []struct{ field, got, want string }{
		{"Issuer", cfg.Issuer, "https://10.10.111.140"},
		{"AuthorizationURL", cfg.AuthorizationURL, "https://10.10.111.140/authorize"},
		{"TokenURL", cfg.TokenURL, "https://10.10.111.140/token"},
		{"UserInfoURL", cfg.UserInfoURL, "https://10.10.111.140/userinfo"},
		{"JWKSURL", cfg.JWKSURL, "https://10.10.111.140/.well-known/jwks.json"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.field, tc.got, tc.want)
		}
	}
	// The scopes freeidp advertises. offline_access is the one that matters operationally: without it
	// the server cannot refresh a token once the access token expires.
	want := []string{"openid", "profile", "email", "offline_access", "freeidp.admin", "freeidp.register"}
	if strings.Join(cfg.Scopes, " ") != strings.Join(want, " ") {
		t.Errorf("Scopes = %v, want %v", cfg.Scopes, want)
	}
	// The default has no client id on purpose (api.md §2.2: "The client_id is config, not code"), so
	// the default config alone is not valid — it needs --oidc-client-id.
	if err := cfg.Validate(); err == nil {
		t.Error("DefaultOIDCConfig().Validate() = nil, want the missing-client_id error")
	}
	cfg.ClientID = "cmxweb"
	if err := cfg.Validate(); err != nil {
		t.Errorf("DefaultOIDCConfig with a client id: Validate() = %v, want nil", err)
	}
}

func TestOIDCConfigValidate(t *testing.T) {
	base := func() OIDCConfig {
		return OIDCConfig{
			Issuer:           "https://10.10.111.140",
			AuthorizationURL: "https://10.10.111.140/authorize",
			TokenURL:         "https://10.10.111.140/token",
			ClientID:         "cmxweb",
		}
	}
	for _, tc := range []struct {
		name    string
		mutate  func(*OIDCConfig)
		wantErr string
	}{
		{"valid", func(*OIDCConfig) {}, ""},
		{
			"no client id",
			func(c *OIDCConfig) { c.ClientID = "" },
			"auth: oidc: client_id is required (--oidc-client-id, api.md §2.2)",
		},
		{
			// The flag-parsed form of "unset": a whitespace value must not satisfy a required flag.
			"whitespace client id",
			func(c *OIDCConfig) { c.ClientID = "  \t" },
			"auth: oidc: client_id is required (--oidc-client-id, api.md §2.2)",
		},
		{
			// The DNS-vs-IP bug class in its purest form: a relative issuer has no host to validate
			// against and every ID token fails the iss check.
			"relative issuer",
			func(c *OIDCConfig) { c.Issuer = "10.10.111.140" },
			`auth: oidc: issuer "10.10.111.140" is not an absolute URL`,
		},
		{
			"empty issuer",
			func(c *OIDCConfig) { c.Issuer = "" },
			`auth: oidc: issuer "" is not an absolute URL`,
		},
		{
			"issuer with no scheme",
			func(c *OIDCConfig) { c.Issuer = "//10.10.111.140" },
			`auth: oidc: issuer "//10.10.111.140" is not an absolute URL`,
		},
		{
			"missing authorization URL",
			func(c *OIDCConfig) { c.AuthorizationURL = "" },
			"auth: oidc: authorization and token URLs are required",
		},
		{
			"missing token URL",
			func(c *OIDCConfig) { c.TokenURL = "" },
			"auth: oidc: authorization and token URLs are required",
		},
		// The userinfo and JWKS URLs are not required by Validate: M2 exchanges tokens without them,
		// and requiring them would break a deploy that has not published jwks.json yet.
		{"no userinfo or jwks", func(c *OIDCConfig) { c.UserInfoURL = ""; c.JWKSURL = "" }, ""},
		{"no CA bundle", func(c *OIDCConfig) { c.CABundle = "" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("Validate() = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// selfSignedCertPEM writes a throwaway CA into the test's temp dir and returns its path — the shape
// of the file --oidc-ca points at (a mounted self-signed bundle, api.md §2.2's trust anchor).
func selfSignedCertPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(7),
		Subject:               pkix.Name{CommonName: "cmxweb-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	return path
}

func TestCAPool(t *testing.T) {
	// The CA bundle is the entire trust anchor, which is why the client builds a pool from the file
	// instead of setting InsecureSkipVerify. An empty path is "no bundle" (nil, nil), not an error.
	pool, err := caPool("")
	if err != nil || pool != nil {
		t.Errorf("caPool(\"\") = (%v, %v), want (nil, nil)", pool, err)
	}
	path := selfSignedCertPEM(t)
	pool, err = caPool(path)
	if err != nil {
		t.Fatalf("caPool(%s): %v", path, err)
	}
	if pool == nil {
		t.Fatal("caPool returned a nil pool for a valid bundle")
	}
	// A missing file and a file with no certificates are both errors that name the path, so a
	// mis-mounted Secret is a readable startup failure.
	if _, err := caPool(filepath.Join(t.TempDir(), "absent.pem")); err == nil ||
		!strings.Contains(err.Error(), "read CA bundle") {
		t.Errorf("caPool(missing file) error = %v, want it to name the read failure", err)
	}
	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	if err := os.WriteFile(garbage, []byte("not a pem file\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := caPool(garbage); err == nil || !strings.Contains(err.Error(), "contains no certificates") {
		t.Errorf("caPool(garbage) error = %v, want it to say the bundle has no certificates", err)
	}
}

// mustRP builds an RP for the fixtures in this file. NewOIDCRP's error return (F-05) fires only on
// a configured-but-unreadable CA bundle, and every fixture here uses either a valid one or none —
// except the one place that deliberately points at an absent file, which asserts the error itself.
//
// It also repoints JWKSURL at the local key set from jwks_test.go, whatever the caller passed. The
// reason is F-01's M3 half: since Verify checks signatures, an RP whose jwks_uri is the real issuer
// makes every Verify in this file a network call to 10.10.111.140 — a test suite that fails on a
// laptop with no route to the pod. Tests that need a *specific* JWKS endpoint (a counting server, a
// broken one) build the RP with NewOIDCRP directly; see rpAgainst in jwks_test.go.
func mustRP(t *testing.T, cfg OIDCConfig) *OIDCRP {
	t.Helper()
	cfg.JWKSURL = testKeys(t).url
	rp, err := NewOIDCRP(cfg)
	if err != nil {
		t.Fatalf("NewOIDCRP: %v", err)
	}
	return rp
}

func TestNewOIDCRP(t *testing.T) {
	// Config() and Client() are the two accessors the router and M3's exchange reuse; both must hand
	// back what the RP was built with rather than a default client that ignores the CA pin.
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	if rp.Config().ClientID != "cmxweb" || rp.Config().Issuer != cfg.Issuer {
		t.Errorf("Config() = %+v, want the config passed to NewOIDCRP", rp.Config())
	}
	if rp.Client() == nil {
		t.Fatal("Client() = nil, want the configured HTTP client")
	}
	if rp.Client().Timeout != 15*time.Second {
		t.Errorf("Client().Timeout = %v, want 15s", rp.Client().Timeout)
	}
	// No CA bundle → the default transport (nil Transport), not a TLS config with no roots.
	if rp.Client().Transport != nil {
		t.Errorf("Client().Transport = %+v with no CA bundle, want nil (the system pool)", rp.Client().Transport)
	}
	// A valid bundle → a transport that pins the pool and refuses TLS < 1.2.
	cfg.CABundle = selfSignedCertPEM(t)
	withCA := mustRP(t, cfg)
	tr, ok := withCA.Client().Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("Client().Transport = %T, want an *http.Transport built from the CA bundle", withCA.Client().Transport)
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil {
		t.Fatal("the transport has no RootCAs, want the bundle's pool")
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Error("InsecureSkipVerify = true, want verification against the bundle (api.md §2.2)")
	}
	if tr.TLSClientConfig.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %v, want TLS 1.2", tr.TLSClientConfig.MinVersion)
	}
	if !tr.ForceAttemptHTTP2 {
		t.Error("ForceAttemptHTTP2 = false, want it set alongside the custom TLS config")
	}
	// The wired authenticator carries the configured RP (the OIDC analogue of the token-store wiring).
	a := newTestAuth(t, Config{Auth: "oidc", AuthMetrics: "none", OIDC: cfg})
	if a.OIDC == nil || a.OIDC.Config().ClientID != cfg.ClientID {
		t.Errorf("Authenticator.OIDC = %+v, want an RP built from Config.OIDC", a.OIDC)
	}
	// An unreadable bundle is the construction error the doc comment always promised (the audit's
	// F-05): before the fix the caPool error was discarded, the client silently fell back to the
	// system pool, and NewOIDCRP had no error return to tell anyone.
	cfg.CABundle = filepath.Join(t.TempDir(), "absent.pem")
	bogus, err := NewOIDCRP(cfg)
	if err == nil || bogus != nil {
		t.Errorf("NewOIDCRP(unreadable bundle) = (%v, %v), want (nil, the read error)", bogus, err)
	}
	if err != nil && !strings.Contains(err.Error(), "read CA bundle") {
		t.Errorf("NewOIDCRP error = %v, want it to name the bundle read failure", err)
	}
}

// TestNewOIDCRPRejectsAnInvalidConfig pins F11 at the constructor. Validate has always required the
// client id; Verify's audience check is gated on `rp.cfg.ClientID != ""`; and before the fix nothing
// ever called Validate — so `--auth=oidc` with an empty `--oidc-client-id` started cleanly and then
// accepted a token minted for any audience. An invalid config is now a construction error rather than
// a permissive runtime.
//
// The constructor's gate is oidcEndpointsComplete, and the rows cover both sides of it. The
// deploy-shaped config — DefaultOIDCConfig's full endpoint set, the shape cmd/cmxweb assembles and
// the deploy only ever clears fields from — is validated in full, which is the F11 case. The
// hand-assembled fragments jwks_test.go and auth_test.go build for their own unrelated purposes
// still construct: a fragment is a harness, not a deploy, and auth.New's own gate (a supplied
// config under a group that consults OIDC) is what covers the fragment a deploy *could* produce.
func TestNewOIDCRPRejectsAnInvalidConfig(t *testing.T) {
	const wantClientID = "auth: oidc: client_id is required (--oidc-client-id, api.md §2.2)"
	with := func(f func(*OIDCConfig)) OIDCConfig {
		c := DefaultOIDCConfig()
		c.ClientID = "cmxweb"
		f(&c)
		return c
	}
	for _, tc := range []struct {
		name    string
		cfg     OIDCConfig
		wantErr string
	}{
		{
			"the F11 deploy: the full endpoint set and no client id",
			DefaultOIDCConfig(),
			wantClientID,
		},
		{
			"the same with a whitespace client id: an unset flag, not a supplied one",
			with(func(c *OIDCConfig) { c.ClientID = "  \t" }),
			wantClientID,
		},
		{
			"a full endpoint set with a relative issuer",
			with(func(c *OIDCConfig) { c.Issuer = "10.10.111.140" }),
			`auth: oidc: issuer "10.10.111.140" is not an absolute URL`,
		},
		{
			"a full endpoint set with no token URL",
			with(func(c *OIDCConfig) { c.TokenURL = "" }),
			"", // the gate sees an incomplete set: no validation, and the fragment still constructs
		},
		{
			"the valid full endpoint set",
			with(func(*OIDCConfig) {}),
			"",
		},
		{
			// jwks_test.go:569's shape. Validate's auth/token-URL rule rejects it; the constructor
			// does not, because a config this partial is a JWKS fixture and not a relying party.
			"an issuer-and-client-id fragment",
			OIDCConfig{Issuer: "https://10.10.111.140", ClientID: "cmxweb"},
			"",
		},
		{
			// jwks_test.go:582's shape: a client id and nothing else.
			"a client-id-only fragment",
			OIDCConfig{ClientID: "cmxweb"},
			"",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp, err := NewOIDCRP(tc.cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("NewOIDCRP = (%v, %v), want the RP: the config is valid or a fragment", rp, err)
				}
				if rp == nil {
					t.Fatal("NewOIDCRP returned a nil RP with no error")
				}
				return
			}
			if err == nil {
				// The row name and the client id rather than the config itself: OIDCConfig carries
				// ClientSecret, and a %v dump of it would put the one credential in this file into a
				// test failure message (rule 6).
				t.Fatalf("NewOIDCRP(%q) with ClientID %q returned (%v, nil), want the construction error %q — "+
					"the config is a full endpoint set and invalid, so it must not build",
					tc.name, tc.cfg.ClientID, rp, tc.wantErr)
			}
			if rp != nil {
				t.Errorf("NewOIDCRP returned %v alongside the error, want nil: the caller must not hold "+
					"a half-built RP whose audience check is skipped", rp)
			}
			if err.Error() != tc.wantErr {
				t.Errorf("NewOIDCRP error = %q, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestNewPKCE(t *testing.T) {
	// RFC 7636 §4.1/§4.2: a 32-byte verifier, base64url without padding, and the S256 challenge being
	// the base64url SHA-256 of the verifier *string*. Recomputing the hash in the test is the point: a
	// challenge built from the raw bytes instead of the encoded string is a PKCE bug an IdP rejects.
	verifier, challenge, err := NewPKCE()
	if err != nil {
		t.Fatalf("NewPKCE: %v", err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(verifier)
	if err != nil {
		t.Fatalf("verifier %q is not base64url without padding: %v", verifier, err)
	}
	if len(raw) != 32 {
		t.Errorf("verifier decodes to %d bytes, want 32", len(raw))
	}
	if len(verifier) != 43 {
		t.Errorf("verifier is %d chars, want 43 (32 bytes of base64url, unpadded)", len(verifier))
	}
	sum := sha256.Sum256([]byte(verifier))
	if want := base64.RawURLEncoding.EncodeToString(sum[:]); challenge != want {
		t.Errorf("challenge = %q, want base64url(sha256(verifier)) = %q", challenge, want)
	}
	// A second call must not reuse the verifier: a fixed verifier makes PKCE replayable.
	v2, c2, err := NewPKCE()
	if err != nil {
		t.Fatalf("NewPKCE: %v", err)
	}
	if v2 == verifier || c2 == challenge {
		t.Error("NewPKCE returned the same verifier/challenge pair twice")
	}
}

func TestPKCEDerivationMatchesRFC7636AppendixB(t *testing.T) {
	// The one published vector (RFC 7636 Appendix B). NewPKCE's random verifier can only be checked
	// against itself; this pins the S256 derivation against a value the RFC fixes, so a change of
	// hash, alphabet, or padding is caught by something other than tautology.
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const want = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	sum := sha256.Sum256([]byte(verifier))
	if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != want {
		t.Errorf("S256(%s) = %q, want the RFC 7636 B.1 value %q", verifier, got, want)
	}
}

func TestOIDCRPAuthorizeURL(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	cfg.RedirectURL = "https://cmx.example/login/callback"
	rp := mustRP(t, cfg)
	const state, challenge = "state-abc", "challenge-xyz"
	raw := rp.AuthorizeURL(state, challenge)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("AuthorizeURL %q is not a URL: %v", raw, err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != cfg.AuthorizationURL {
		t.Errorf("authorize endpoint = %q, want %q", got, cfg.AuthorizationURL)
	}
	q := u.Query()
	params := []struct{ key, want string }{
		// response_type=code is the only value freeidp advertises; code_challenge_method=S256 because
		// `plain` would send the verifier in the clear, which is the thing PKCE exists to avoid.
		{"response_type", "code"},
		{"client_id", "cmxweb"},
		{"redirect_uri", "https://cmx.example/login/callback"},
		{"scope", "openid profile email offline_access freeidp.admin freeidp.register"},
		{"state", state},
		{"code_challenge", challenge},
		{"code_challenge_method", "S256"},
	}
	for _, tc := range params {
		if got := q.Get(tc.key); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.key, got, tc.want)
		}
	}
	// The count too: an extra parameter is a contract change the IdP may reject outright.
	if len(q) != len(params) {
		t.Errorf("query has %d parameters, want %d", len(q), len(params))
	}

	// The AuthorizationURL-empty fallback: the issuer plus /authorize. A trailing-slip here (issuer +
	// "authorize") produces a 404 the IdP never explains.
	noAuth := DefaultOIDCConfig()
	noAuth.ClientID = "cmxweb"
	noAuth.AuthorizationURL = ""
	fallback := mustRP(t, noAuth).AuthorizeURL("s", "c")
	if want := "https://10.10.111.140/authorize?"; !strings.HasPrefix(fallback, want) {
		t.Errorf("AuthorizeURL with no AuthorizationURL = %q, want it to start with %q", fallback, want)
	}
	// The default redirect_uri when the deploy does not set one.
	dflt := DefaultOIDCConfig()
	dflt.ClientID = "cmxweb"
	dflt.RedirectURL = ""
	if got := mustRP(t, dflt).AuthorizeURL("s", "c"); !strings.Contains(got, "redirect_uri=%2Flogin%2Fcallback") {
		t.Errorf("AuthorizeURL = %q, want redirect_uri to default to /login/callback", got)
	}
}

func TestOIDCRPBeginLoginAndTakeState(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)

	loginURL, err := rp.BeginLogin("/workspaces/ws-1")
	if err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	u, err := url.Parse(loginURL)
	if err != nil {
		t.Fatalf("BeginLogin returned %q: %v", loginURL, err)
	}
	state := u.Query().Get("state")
	challenge := u.Query().Get("code_challenge")
	if state == "" || challenge == "" {
		t.Fatalf("BeginLogin URL is missing state or code_challenge: %q", loginURL)
	}
	// The state the browser was sent must be the one the server stored, and the stored verifier must be
	// the one that produced the challenge in that URL — otherwise the callback's exchange posts a
	// verifier the IdP never saw a challenge for, and every login fails at /token.
	st, ok := rp.TakeState(state)
	if !ok {
		t.Fatalf("TakeState(%q) = not found, want the state BeginLogin just stored", state)
	}
	if st.State != state {
		t.Errorf("state.State = %q, want %q", st.State, state)
	}
	if st.ReturnTo != "/workspaces/ws-1" {
		t.Errorf("ReturnTo = %q, want the gated path BeginLogin was given", st.ReturnTo)
	}
	sum := sha256.Sum256([]byte(st.CodeVerifier))
	if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != challenge {
		t.Errorf("stored verifier %q hashes to %q, want the URL's code_challenge %q", st.CodeVerifier, got, challenge)
	}
	// Single-use: a replayed callback must not get a second exchange.
	if _, ok := rp.TakeState(state); ok {
		t.Error("TakeState accepted the same state twice, want it consumed on first use")
	}
	// An unknown state (a forged or stale callback) is rejected with the zero state.
	if got, ok := rp.TakeState("never-minted"); ok || got != (LoginState{}) {
		t.Errorf("TakeState(\"never-minted\") = (%+v, %v), want the zero state and false", got, ok)
	}
	// The state length: 16 random bytes, base64url. Short enough to keep the /authorize URL a sane
	// length, long enough not to be guessable.
	if b, err := base64.RawURLEncoding.DecodeString(state); err != nil || len(b) != 16 {
		t.Errorf("state %q is not 16 bytes of base64url (decoded %d bytes, err %v)", state, len(b), err)
	}
}

func TestOIDCRPStateTTL(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	rp.stateTTL = 20 * time.Millisecond // in-package: the field main.go leaves at 5m

	// An expired state is refused *and* consumed (TakeState deletes before the TTL check), so a slow
	// callback cannot be retried after the window.
	older, err := rp.BeginLogin("/old")
	if err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	oldState := mustQueryState(t, older)
	time.Sleep(30 * time.Millisecond)
	if _, ok := rp.TakeState(oldState); ok {
		t.Error("TakeState accepted a state older than stateTTL")
	}
	if _, ok := rp.TakeState(oldState); ok {
		t.Error("an expired state was still present after being refused; TakeState must consume it")
	}
	// BeginLogin prunes expired states as it mints a new one, which is what bounds the map on a busy
	// login endpoint.
	rp.stateTTL = time.Hour
	var urls []string
	for i := 0; i < 3; i++ {
		u, err := rp.BeginLogin("/x")
		if err != nil {
			t.Fatalf("BeginLogin: %v", err)
		}
		urls = append(urls, u)
	}
	rp.stateTTL = time.Nanosecond // everything minted from here on expires immediately
	if _, err := rp.BeginLogin("/trigger"); err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	rp.mu.Lock()
	live := len(rp.states)
	rp.mu.Unlock()
	// The three earlier states are expired and pruned; only the fresh one remains.
	if live != 1 {
		t.Errorf("states map holds %d entries after a prune, want 1 (the just-minted one)", live)
	}
	for _, u := range urls {
		if _, ok := rp.TakeState(mustQueryState(t, u)); ok {
			t.Fatalf("TakeState(%s) still resolves a state pruneLocked should have removed", mustQueryState(t, u))
		}
	}
}

func mustQueryState(t *testing.T, loginURL string) string {
	t.Helper()
	u, err := url.Parse(loginURL)
	if err != nil {
		t.Fatalf("parse %q: %v", loginURL, err)
	}
	s := u.Query().Get("state")
	if s == "" {
		t.Fatalf("%q has no state parameter", loginURL)
	}
	return s
}

func TestOIDCRPStatesAreConcurrentSafe(t *testing.T) {
	// Two browsers can start a login at once and the mux serves both callbacks concurrently; the states
	// map is mutex-guarded and this is the -race exercise for it.
	//
	// The client id is set because the constructor validates a complete endpoint set (F11), and
	// DefaultOIDCConfig carries none. It is incidental here: this test is about the states map.
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	var wg sync.WaitGroup
	urls := make([]string, 8)
	for i := range urls {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			u, err := rp.BeginLogin("/p")
			if err != nil {
				t.Errorf("BeginLogin: %v", err)
				return
			}
			urls[n] = u
		}(i)
	}
	wg.Wait()
	for i, u := range urls {
		if u == "" {
			t.Fatalf("worker %d stored no login URL", i)
		}
		if _, ok := rp.TakeState(mustQueryState(t, u)); !ok {
			t.Errorf("worker %d's state is missing", i)
		}
	}
}

func TestOIDCRPExchange(t *testing.T) {
	// The /token POST (RFC 7636 §4.5). The property is the form body: grant_type, the code, the *same*
	// redirect_uri that went to /authorize, the client_id, and the code_verifier. A redirect_uri that
	// differs between the two calls is the classic reason an exchange returns invalid_grant.
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	cfg.RedirectURL = "https://cmx.example/login/callback"
	var (
		gotBody   string
		gotPath   string
		gotCT     string
		gotAccept string
		gotMethod string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		gotAccept = r.Header.Get("Accept")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","token_type":"Bearer","expires_in":3600,"refresh_token":"rt-1","id_token":"id-1"}`))
	}))
	defer srv.Close()

	cfg.TokenURL = srv.URL + "/token"
	rp := mustRP(t, cfg)
	tr, err := rp.Exchange(context.Background(), "code-123", "verifier-456")
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/token" {
		t.Errorf("exchange hit %s %s, want POST %s", gotMethod, gotPath, cfg.TokenURL)
	}
	if gotCT != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q, want application/x-www-form-urlencoded", gotCT)
	}
	if gotAccept != "application/json" {
		t.Errorf("Accept = %q, want application/json", gotAccept)
	}
	form, err := url.ParseQuery(gotBody)
	if err != nil {
		t.Fatalf("exchange body %q is not a form: %v", gotBody, err)
	}
	for _, tc := range []struct{ key, want string }{
		{"grant_type", "authorization_code"},
		{"code", "code-123"},
		{"code_verifier", "verifier-456"},
		{"client_id", "cmxweb"},
		{"redirect_uri", "https://cmx.example/login/callback"},
	} {
		if got := form.Get(tc.key); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.key, got, tc.want)
		}
	}
	if tr.AccessToken != "at-1" || tr.TokenType != "Bearer" || tr.ExpiresIn != 3600 ||
		tr.RefreshToken != "rt-1" || tr.IDToken != "id-1" {
		t.Errorf("TokenResponse = %+v, want the server's body decoded field for field", *tr)
	}
}

// TestOIDCRPExchangeClientAuth pins which client credential the /token request carries, and that it
// carries exactly one shape.
//
// The three rows are the two registration states freeidp's oauthclients.freeidp.io registry can hold for
// this client — and the unrotated REPLACE-ME placeholder, which has to take the public-client row's
// shape (F22: the placeholder counts as unconfigured). The table asserts the *pairing* rather than each
// field on its own: with a secret, an Authorization header and no client_id in the body; without one,
// client_id in the body and no Authorization header at all. The pairing is the load-bearing part — and
// since WP56 the two halves are asserted as one check, so a failure names the body/header disagreement
// instead of just "expected header to be absent". freeidp rejects a `none` client
// that presents a secret (internal/oidc/endpoints.go:2591-2597) and rejects a `confidential` client
// that presents none (its mirror at :2640), so an implementation that always sent the secret — which a
// test asserting only "the header appears when one is configured" would accept — passes today and
// breaks every login the moment the row is flipped to confidential-with-a-different-value, and an
// implementation that never sends it is broken in the other half. Checking the header string rather than
// r.BasicAuth() is deliberate: it also catches a header built from the secret alone, or from the wrong
// client id, which decodes to a valid-looking Basic credential freeidp still rejects.
func TestOIDCRPExchangeClientAuth(t *testing.T) {
	const secret = "s3cr3t-value"
	for _, tc := range []struct {
		name string
		// the config's secret, the Authorization header it must produce, the client_id the body must
		// carry ("" = the header names the client, so the body must not repeat it), and the shape the
		// failure message must name
		secret     string
		wantAuth   string
		wantBodyID string
		shape      string
	}{
		{
			name:       "secret configured → RFC 6749 §2.3.1 Basic auth, no client_id in the body",
			secret:     secret,
			wantAuth:   "Basic " + base64.StdEncoding.EncodeToString([]byte("cmxweb:"+secret)),
			wantBodyID: "",
			shape:      "confidential",
		},
		{
			name:       "no secret → public-client form, client_id in the body and no header",
			secret:     "",
			wantAuth:   "",
			wantBodyID: "cmxweb",
			shape:      "public-client",
		},
		{
			// F22: the placeholder is non-empty but is not a credential, so the row takes the ""
			// row's shape — asserted as the same pair, which is what catches a fix applied to only
			// one of Exchange's two client-auth sites.
			name:       "REPLACE-ME placeholder → still the public-client form, client_id in the body and no header",
			secret:     placeholderClientSecret,
			wantAuth:   "",
			wantBodyID: "cmxweb",
			shape:      "public-client",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth, gotBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				b, _ := io.ReadAll(r.Body)
				gotBody = string(b)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"access_token":"at-1","token_type":"Bearer"}`))
			}))
			defer srv.Close()

			cfg := DefaultOIDCConfig()
			cfg.ClientID = "cmxweb"
			cfg.ClientSecret = tc.secret
			cfg.TokenURL = srv.URL
			if _, err := mustRP(t, cfg).Exchange(context.Background(), "code", "verifier"); err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			form, err := url.ParseQuery(gotBody)
			if err != nil {
				t.Fatalf("exchange body %q is not a form: %v", gotBody, err)
			}
			// The pairing, as one check: the two halves must agree on a single shape — the Basic
			// header present iff the body omits client_id. Asserted together so a failure names the
			// body/header disagreement and which side moved, rather than reporting one field in
			// isolation and leaving the other half's disagreement invisible.
			gotBodyID := form.Get("client_id")
			if gotAuth != tc.wantAuth || gotBodyID != tc.wantBodyID {
				t.Errorf(
					"body/header disagreement (secret %q wants the %s shape): "+
						"Authorization header = %q, want %q; body client_id = %q, want %q — "+
						"the header may be present iff the body omits client_id",
					tc.secret, tc.shape, gotAuth, tc.wantAuth, gotBodyID, tc.wantBodyID)
			}
			// The rest of the form is the same in both rows — the credential shape must not disturb it.
			for _, tc := range []struct{ key, want string }{
				{"grant_type", "authorization_code"},
				{"code", "code"},
				{"code_verifier", "verifier"},
			} {
				if got := form.Get(tc.key); got != tc.want {
					t.Errorf("%s = %q, want %q", tc.key, got, tc.want)
				}
			}
		})
	}
}

// TestNewOIDCRPPlaceholderSecretWarning pins F22's construction warning: a config whose client secret
// is the unrotated placeholder degrades to the public client it actually is, the RP does not refuse
// to start, but the switch is not silent.
//
// Two halves, because each is a different way the warning could lie. The placeholder row must warn
// and the other two must not — a warning that fires for every secret explains nothing — and the line
// must never echo the value: project rule 6 says a secret is never returned raw, and the
// placeholder is the one value that would tempt the rule's exemption. So the test feeds the secret
// in through the constant as config input and asserts the warning names the config key and the
// mounted file while the placeholder's value appears nowhere in the line.
func TestNewOIDCRPPlaceholderSecretWarning(t *testing.T) {
	for _, tc := range []struct {
		name     string
		secret   string
		wantWarn bool
	}{
		{name: "the unrotated placeholder warns", secret: placeholderClientSecret, wantWarn: true},
		{name: "no secret at all is already the public client", secret: "", wantWarn: false},
		{name: "a rotated secret is the confidential client", secret: "rotated-value-4f2a9c", wantWarn: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			cfg := DefaultOIDCConfig()
			cfg.ClientID = "cmxweb"
			cfg.ClientSecret = tc.secret
			rp, err := newOIDCRP(cfg, slog.New(slog.NewTextHandler(&buf, nil)))
			if err != nil {
				t.Fatalf("newOIDCRP: %v", err)
			}
			if rp.Config().ClientSecret != tc.secret {
				t.Error("the warning pass changed ClientSecret; the RP must carry what the config carried")
			}
			line := buf.String()
			if !tc.wantWarn {
				if line != "" {
					t.Errorf("construction logged %q, want silence — a warning that fires for every secret explains nothing", line)
				}
				return
			}
			for _, want := range []string{
				"placeholderClientSecret",
				"auth.oidc.client_secret_file",
				"/etc/cmxweb/auth/oidc-client-secret",
				"public-client",
			} {
				if !strings.Contains(line, want) {
					t.Errorf("warning %q does not mention %q", line, want)
				}
			}
			if strings.Contains(line, placeholderClientSecret) {
				t.Errorf("warning %q echoes the secret's value — rule 6: the warning names the field and the file, never the value", line)
			}
		})
	}
}

// TestOIDCRPExchangeFailures covers the two 200-shaped failures: a token body that parses but names
// no access token, and a token body that does not parse. The non-200 rejections moved to
// TestOIDCRPExchangeRejection, which asserts more than a message prefix — F51's defect was a
// rejection whose §5.2 body was discarded, and the row here used to pin the discard:
//
//	{"400 from the IdP", `{"error":"invalid_grant"}`, http.StatusBadRequest,
//	 "auth: oidc: token exchange: unexpected status 400"},
//
// The old row fed the body and asserted only that the status code appeared in the message. It never
// asked whether the IdP's `error` value survived, so a fix that read the body and threw it away
// again would still have passed it. The pinned-loss row is replaced there by a table over the three
// OAuth error codes and the malformed-body cases.
func TestOIDCRPExchangeFailures(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	for _, tc := range []struct {
		name    string
		body    string
		status  int
		wantErr string
	}{
		{"ok but empty access_token", `{"token_type":"Bearer"}`, http.StatusOK, "auth: oidc: token exchange: empty access_token"},
		{"bad json", `not json`, http.StatusOK, "auth: oidc: token exchange: decode:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := cfg
			c.TokenURL = srv.URL
			_, err := mustRP(t, c).Exchange(context.Background(), "code", "verifier")
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
				t.Errorf("Exchange error = %v, want one starting %q", err, tc.wantErr)
			}
		})
	}
	// A cancelled context surfaces the transport error rather than a nil response — the guard that keeps
	// a shutdown mid-login from dereferencing nothing.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c := cfg
	c.TokenURL = srv.URL
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := mustRP(t, c).Exchange(ctx, "code", "verifier"); err == nil {
		t.Error("Exchange with a cancelled context = nil error, want the transport failure")
	}
}

// TestOIDCRPExchangeRejection is F51's guard, and it replaces the pinned-loss row the old
// TestOIDCRPExchangeFailures table carried for `{"error":"invalid_grant"}` at a 400.
//
// Three properties are asserted per rejection, because each was independently broken:
//
//   - **typed**: the error is an *AuthError, so auth.Status/auth.Code branch on it. A bare
//     fmt.Errorf fell through both to 500/internal — a bogus code answered the user a server
//     fault and the operator no way to tell their cases apart.
//   - **the fact survives**: the IdP's `error` value appears in the message. This is the
//     anti-collapse row-set — invalid_grant, invalid_client and server_error each name their own
//     value here, and a fix that read the body but discarded the `error` field would pass the old
//     row and die here naming the missing value. After the loop the surviving messages are also
//     checked distinct, so the three codes cannot silently become one string again.
//   - **the fact is bounded**: an over-long error_description is truncated on a rune boundary
//     under maxOAuthErrorDescriptionBytes, and an `error` value that is not code-shaped (a prose
//     sentence) does not ride into the message — the §1.3 rule that an error echoing a rejected
//     body echoes the fingerprint, not the value.
//
// Rows where the IdP says nothing parseable — no body, `{}`, non-JSON, prose in `error` — fall
// back to the exact pre-F51 message, so the lossy case keeps its old wording and the typed
// rejection is the only new text.
func TestOIDCRPExchangeRejection(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rows := []struct {
		name   string
		body   string
		status int
		// wantOAuth is the §5.2 `error` value that must survive into the message; empty means the
		// IdP said nothing parseable and the pre-F51 fallback message is asserted exactly.
		wantOAuth string
		// wantDesc is the error_description that must survive (already under the cap); empty means
		// the body carried none and the message must be the code alone.
		wantDesc string
	}{
		{
			"invalid_grant with a description",
			`{"error":"invalid_grant","error_description":"Code expired or was already used."}`,
			http.StatusBadRequest, "invalid_grant", "Code expired or was already used.",
		},
		{
			"invalid_grant alone",
			`{"error":"invalid_grant"}`,
			http.StatusBadRequest, "invalid_grant", "",
		},
		{
			"invalid_client with a description",
			`{"error":"invalid_client","error_description":"Unknown client."}`,
			http.StatusUnauthorized, "invalid_client", "Unknown client.",
		},
		{
			// The row F51 was observed on: an IdP 500 arrives here as a 500 only because the bare
			// fmt.Errorf fell through auth.Status. Typed, an IdP outage mid-callback is this
			// user's failed login — 401/unauthenticated — and the surviving server_error says
			// whose fault it is.
			"server_error from an IdP that answers 500",
			`{"error":"server_error"}`,
			http.StatusInternalServerError, "server_error", "",
		},
		{
			// The cap: 400 runes of description arrive; 160 plus an ellipsis come back, cut on a
			// rune boundary — every é is two bytes, so a byte cut would strand half of one.
			"an over-long description is truncated on a rune boundary",
			`{"error":"invalid_grant","error_description":"` + strings.Repeat("é", 400) + `"}`,
			http.StatusBadRequest, "invalid_grant", strings.Repeat("é", maxOAuthErrorDescriptionBytes) + "…",
		},
		{"400 with no body at all", ``, http.StatusBadRequest, "", ""},
		{"401 with an empty JSON object", `{}`, http.StatusUnauthorized, "", ""},
		{"400 with a non-JSON body", `not json`, http.StatusBadRequest, "", ""},
		{
			// `error` wearing prose: longer than maxOAuthErrorCodeBytes, so description-shaped and
			// not code-shaped — it falls back rather than echoing an unbounded string.
			"prose in the error member is not a code",
			`{"error":"Our token service is unhappy about this authorization code"}`,
			http.StatusBadRequest, "", "",
		},
	}
	msgs := make(map[string]string)
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := cfg
			c.TokenURL = srv.URL
			_, err := mustRP(t, c).Exchange(context.Background(), "code", "verifier")
			var ae *AuthError
			if !errors.As(err, &ae) {
				t.Fatalf("Exchange error %T (%v) is not an *AuthError — the rejection fell through to 500/internal", err, err)
			}
			if got := Status(err); got != http.StatusUnauthorized {
				t.Errorf("Status = %d, want 401: the exchange's rejection must ride §1.3's unauthenticated row", got)
			}
			if got := Code(err); got != "unauthenticated" {
				t.Errorf("Code = %q, want unauthenticated", got)
			}
			msg := err.Error()
			switch {
			case tc.wantOAuth == "":
				want := "auth: oidc: token exchange: unexpected status " + strconv.Itoa(tc.status)
				if msg != want {
					t.Errorf("message = %q, want the exact pre-F51 fallback %q: the IdP said nothing parseable and no fact may be claimed", msg, want)
				}
				return
			default:
				want := "auth: oidc: token exchange: the token endpoint rejected the code: " + tc.wantOAuth
				if tc.wantDesc != "" {
					want += ": " + tc.wantDesc
				}
				if !strings.HasSuffix(msg, want) {
					t.Errorf("message = %q, want it to end with %q — the surviving value is %q (with description %q)",
						msg, want, tc.wantOAuth, tc.wantDesc)
				}
				if strings.Contains(msg, "unexpected status") {
					t.Error(`the fallback swallowed the surviving error value — the body was read and the fact discarded`)
				}
				msgs[tc.name] = msg
			}
		})
	}
	// The anti-collapse assertion the table implies: every row that names an OAuth error must
	// yield a distinct message. One shared string across them is the original defect's shape.
	seen := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		seen[m] = true
	}
	if len(seen) != len(msgs) {
		t.Errorf("the OAuth rows produced %d distinct messages from %d rows — the three codes collapsed into one string again", len(seen), len(msgs))
	}
}

// TestOIDCRPExchangeBodyCap is F52's guard: the 200 path's body read is bounded at
// maxTokenSuccessBodyBytes, and the three rows pin the boundary itself.
//
// The body is `{"access_token":"at-1","extra":"<N bytes of A>"}` — valid JSON only if read
// whole. That is what makes the test prove the cap rather than decorate it: the obvious guard
// (serve a big body, assert the exchange fails) passes on unbounded code too, because an
// unbounded Decode of a big body *succeeds*. Here, with the cap in place, the over-cap row is
// cut mid-string-value by the LimitReader, json.Unmarshal dies on the truncated bytes, and the
// exchange returns the error — the very error an unbounded read could never produce. Remove the
// cap and the cap+1 row decodes cleanly and fails here; drop the cap to 1 and the cap−1 row stops
// fitting. Either mutation dies in a named row.
//
// The over-cap row's pin was re-worded by F56 (WP79): a body cut by the cap now names the cap
// instead of surfacing as `decode: unexpected end of JSON input`. This test still pins the cap;
// TestOIDCRPExchangeTruncation below pins the discrimination between the two truncation sides.
//
// The three rows straddle the boundary — cap−1, cap, cap+1 — so an off-by-one in the LimitReader
// argument is caught from both sides. cap−1 and cap must both *succeed*: the body fits, and a
// full token response must never be failed by the cap. The cap−1 row is the assertion that stops
// a future author from "fixing" F52 by lowering the cap towards zero — the failure mode the
// maxTokenSuccessBodyBytes docblock argues about.
func TestOIDCRPExchangeBodyCap(t *testing.T) {
	// The three targets below are maxTokenSuccessBodyBytes minus/plus one as of when the test
	// was written, deliberately written as literals rather than computed from the constant. A
	// test that derived its targets from the cap would follow the cap under a mutation — cap→1
	// would make the cap−1 target zero bytes — and a cap change is exactly the deliberate act a
	// re-pin should be visible for. The literals die in a named row in either direction: raise
	// the cap past 1048576 and the over-cap row decodes cleanly and fails there; lower it below
	// 1048575 and the under-cap row stops fitting and fails there.
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	// The bytes of the body that are not padding: the envelope plus an empty extra value.
	overhead := len(`{"access_token":"at-1","extra":""}`)
	for _, tc := range []struct {
		name   string
		total  int  // the full body's size in bytes
		wantOK bool // the body fits under the cap and must decode
	}{
		{"one byte under the cap", 1048575, true},
		{"exactly the cap", 1048576, true},
		{"one byte over the cap", 1048577, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"access_token":"at-1","extra":"` + strings.Repeat("A", tc.total-overhead) + `"}`
			if len(body) != tc.total {
				t.Fatalf("body is %d bytes, want %d — the row's arithmetic drifted from the cap", len(body), tc.total)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			c := cfg
			c.TokenURL = srv.URL
			tr, err := mustRP(t, c).Exchange(context.Background(), "code", "verifier")
			if tc.wantOK {
				if err != nil {
					t.Fatalf("Exchange = %v, want nil: a %d-byte body fits under maxTokenSuccessBodyBytes (%d) and must decode",
						err, tc.total, maxTokenSuccessBodyBytes)
				}
				if tr.AccessToken != "at-1" {
					t.Errorf("AccessToken = %q, want %q", tr.AccessToken, "at-1")
				}
				return
			}
			if err == nil {
				t.Fatal(`Exchange of a cap+1 body returned nil error — the success read is unbounded: ` +
					`this body is valid JSON only when read whole, so decoding it whole means nothing capped the read`)
			}
			if want := fmt.Sprintf("auth: oidc: token exchange: the response body was truncated at the %d-byte cap", maxTokenSuccessBodyBytes); err.Error() != want {
				t.Errorf("error = %q, want exactly %q — a body cut by the cap must name the cap (F56), not collapse into the decode error", err, want)
			}
		})
	}
}

// cutBodyServer is the wire side of F56's fixture: a token endpoint that hijacks the connection,
// declares the full body's length in Content-Length, writes only the first keep bytes of it and
// closes. The stream ends mid-declaration, so the client's body read fails with a transport error
// instead of a clean EOF — the connection died mid-answer. keep < 0 serves the body whole: the
// same fixture delivered complete, which is the parseable row.
//
// full must be a JSON object closed at the end: it answers only when read whole. A cut at any
// point leaves invalid JSON behind, so the fixture cannot pass on code that never looks at the
// read error — a swallowed error would surface the parse failure, not the cut.
func cutBodyServer(t *testing.T, status int, full string, keep int) *httptest.Server {
	t.Helper()
	if keep < 0 {
		keep = len(full)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack the connection for the cut-body fixture: %v", err)
			return
		}
		head := fmt.Sprintf("HTTP/1.1 %d Cut\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
			status, len(full))
		if _, err := io.WriteString(conn, head+full[:keep]); err != nil {
			t.Errorf("write the cut body (keep %d of %d): %v", keep, len(full), err)
		}
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestOIDCRPExchangeTruncation is F56's guard: each of Exchange's two response paths can report
// three distinguishable outcomes on a malformed body — it answered, it was cut by the cap, or it
// was cut on the wire — and the two truncation sides must not speak in the same voice. Before
// F56 they did: both the 3 MiB answer from a lying peer and the 200 whose connection died at
// 600 KiB surfaced as `decode: unexpected end of JSON input`, and the two want different runbooks.
//
// The table carries eleven rows: three per call site from F56 — a body that parses, a body the cap
// cuts, a body the wire cuts — plus F62's five: a complete body with no `error` member, and four
// cut positions on one fixture. Each truncation pair is cut from the *same* full body: the cap row
// serves it whole so the client's own LimitReader does the cutting, the wire row serves it through
// cutBodyServer, which closes the connection partway through the declared length.
//
// The wire fixtures cut inside a long string value. WP79 wrote that the error-path fixture must
// cut before the `error` member's value completes, because a cut landing after `invalid_grant`
// had completed "would let the partial decode claim the code and swallow the note." F62 (WP82) is
// about that avoided case — and about the premise underneath it. Go 1.26.0 — the floor go.mod
// carried before F71 moved it to 1.27.0 — validates before it fills: json.Unmarshal on a syntax error leaves the struct entirely
// zero, so the swallowing decode F62 was filed against never manifested on this toolchain at all —
// the premise both WP79's comment and F62's entry state ("members that arrived before the
// truncation stay populated") describes pre-1.26 encoding/json. tokenRejectedError now recovers
// the fill the validating decoder skips: on a failed decode, salvagedErrorEnvelope reads the
// members that completed out of the raw bytes. So the rows below prove the precedence from both
// cut positions: f62Full is cut at byte 15 (before the `error` value completed — the fallback
// speaks) and at byte 30000 (after it — the salvaged code claims, the note rides as a
// parenthetical, and the description that never completed is dropped whole). The pair differs by
// nothing but where the wire ended, which is the whole of F62's ruling.
//
// The mutation guard: drop either readErr branch and that path's wire row dies — the message
// falls back to the collapse it was filed under; drop either cap branch and that path's cap row
// dies on the exact pin; the ok rows die on any mutation that classifies a body that answers;
// neuter the salvage walk (return nothing) and the three F62 claim rows die — cut after the error
// member completed, cut after the description completed, and cut by the cap after the error member
// completed — while the fallback rows and the complete row survive, because on Go ≥ 1.26.0 no
// other row can tell the salvage from the walk never having run.
func TestOIDCRPExchangeTruncation(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"

	// The full fixtures. The success one is the same shape TestOIDCRPExchangeBodyCap builds:
	// valid JSON only when read whole. errorFull is F56's: a §5.2 envelope whose `error` member
	// is cut mid-value at every cut position it sees, so the truncation leaves no code to claim.
	// f62Full is WP82's: a 70000-byte §5.2 envelope whose `error` member completes at byte 25 and
	// whose `error_description` runs to its closing quote — cut at different points, it answers
	// every question the precedence between a claimed code and a known-cut body has.
	successOverhead := len(`{"access_token":"at-1","extra":""}`)
	successFull := `{"access_token":"at-1","extra":"` + strings.Repeat("A", 1048577-successOverhead) + `"}`
	errorOverhead := len(`{"error":""}`)
	errorFull := `{"error":"` + strings.Repeat("A", 70000-errorOverhead) + `"}`
	f62Full := `{"error":"invalid_grant","error_description":"` + strings.Repeat("A", 69952) + `"}`
	if len(f62Full) != 70000 {
		t.Fatalf("f62Full is %d bytes, want 70000 — the F62 fixture's arithmetic drifted", len(f62Full))
	}

	rows := []struct {
		name string
		// path is which call site the row drives: "200" for the success decode, "error" for
		// tokenRejectedError's non-200 path. It decides which typed contract the note rides.
		path   string
		full   string
		keep   int // bytes the wire delivers before the connection dies; -1 serves it whole
		status int
		ok     bool // the body answers: the row asserts success, not a message
		want   string
		// wantEnds is set on the F62 rows a wire cut gave a claim: the message is `want` plus
		// the transport's own error text plus this — the parenthetical F62 gives the note must
		// close, or the note leaked out of the claim's grammar.
		wantEnds string
	}{
		{
			name: "200 path: a body that parses", path: "200",
			full: `{"access_token":"at-1","token_type":"Bearer"}`, keep: -1, status: http.StatusOK,
			ok: true,
		},
		{
			name: "200 path: cut by the cap", path: "200",
			full: successFull, keep: -1, status: http.StatusOK,
			want: fmt.Sprintf("auth: oidc: token exchange: the response body was truncated at the %d-byte cap", maxTokenSuccessBodyBytes),
		},
		{
			name: "200 path: cut on the wire", path: "200",
			full: successFull, keep: 614400, status: http.StatusOK,
			want: fmt.Sprintf("auth: oidc: token exchange: the response body was cut short after %d bytes: ", 614400),
		},
		{
			name: "error path: a body that parses", path: "error",
			full: `{"error":"invalid_grant"}`, keep: -1, status: http.StatusBadRequest,
			want: "auth: oidc: token exchange: the token endpoint rejected the code: invalid_grant",
		},
		{
			name: "error path: cut by the cap", path: "error",
			full: errorFull, keep: -1, status: http.StatusBadRequest,
			want: fmt.Sprintf("auth: oidc: token exchange: unexpected status %d: the response body was truncated at the %d-byte cap",
				http.StatusBadRequest, maxTokenErrorBodyBytes),
		},
		{
			name: "error path: cut on the wire", path: "error",
			full: errorFull, keep: 30000, status: http.StatusBadRequest,
			want: fmt.Sprintf("auth: oidc: token exchange: unexpected status %d: the response body was cut short after %d bytes: ",
				http.StatusBadRequest, 30000),
		},
		{
			// F62's no-code row: the body answered — it is complete JSON — and said nothing.
			// The read shape contributes no note because nothing was cut.
			name: "error path: a body with no error member", path: "error",
			full: `{}`, keep: -1, status: http.StatusBadRequest,
			want: "auth: oidc: token exchange: unexpected status 400",
		},
		{
			// F62's ruling, wire side: the cut lands inside the description, 29975 bytes after
			// the `error` member completed. The salvage claims the code; the description that
			// never completed is dropped whole — no fragment rides the claim.
			name: "error path: cut after the error member completed", path: "error",
			full: f62Full, keep: 30000, status: http.StatusBadRequest,
			want:     fmt.Sprintf("auth: oidc: token exchange: the token endpoint rejected the code: invalid_grant (the response body was cut short after %d bytes: ", 30000),
			wantEnds: ")",
		},
		{
			// The same fixture as the row above, cut at byte 15 — mid-`error`-value. Nothing
			// completed; the fallback speaks. This row and the one above are the same bytes cut
			// at two positions: the brief's pair, differing by nothing but where the wire ended.
			name: "error path: cut before the error member completed", path: "error",
			full: f62Full, keep: 15, status: http.StatusBadRequest,
			want: fmt.Sprintf("auth: oidc: token exchange: unexpected status %d: the response body was cut short after %d bytes: ",
				http.StatusBadRequest, 15),
		},
		{
			// F62's ruling, cap side: the full envelope served whole and cut by the client's own
			// LimitReader at 65536 — deep inside the description, after the `error` member
			// completed. The code claims; the description never completed and is dropped, so the
			// claim shape matches the wire row above and only the note's wording differs.
			name: "error path: cut by the cap after the error member completed", path: "error",
			full: f62Full, keep: -1, status: http.StatusBadRequest,
			want: fmt.Sprintf("auth: oidc: token exchange: the token endpoint rejected the code: invalid_grant (the response body was truncated at the %d-byte cap)",
				maxTokenErrorBodyBytes),
		},
		{
			// The cut lands one byte short of the envelope's close: both members completed. The
			// description is claimed — and capped like any answer's — and the note still rides.
			// The fixture is deliberately small: f62Full's description completes past the 64 KiB
			// cap, where the cap would cut before the wire ever could, and the row must prove
			// the wire side.
			name: "error path: cut after the description completed", path: "error",
			full: `{"error":"invalid_grant","error_description":"Code expired or was already used."}`,
			keep: 80, status: http.StatusBadRequest,
			want:     "auth: oidc: token exchange: the token endpoint rejected the code: invalid_grant: Code expired or was already used. (the response body was cut short after 80 bytes: ",
			wantEnds: ")",
		},
	}
	msgs := make(map[string]string, len(rows))
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			c := cfg
			c.TokenURL = cutBodyServer(t, tc.status, tc.full, tc.keep).URL
			tr, err := mustRP(t, c).Exchange(context.Background(), "code", "verifier")
			if tc.ok {
				if err != nil {
					t.Fatalf("Exchange = %v, want nil: the body answers and must not be failed by how it was read", err)
				}
				if tr.AccessToken != "at-1" {
					t.Errorf("AccessToken = %q, want %q", tr.AccessToken, "at-1")
				}
				return
			}
			if err == nil {
				t.Fatalf("Exchange of a cut body returned nil error — the fixture answers only when read whole")
			}
			msg := err.Error()
			msgs[tc.name] = msg
			if strings.HasPrefix(msg, tc.want) && len(msg) > len(tc.want) {
				// A wire cut: the fixed prefix plus the transport's own error text, which is
				// why this row asserts a prefix and the cap row asserts equality.
				if strings.Contains(msg, "truncated at the") {
					t.Errorf("message = %q, want the wire phrasing — the cap note fired on a body the cap did not cut", msg)
				}
				if tc.wantEnds != "" && !strings.HasSuffix(msg, tc.wantEnds) {
					t.Errorf("message = %q, want it to end %q — the claim's parenthetical never closed, so the note rode the claim's grammar wrong", msg, tc.wantEnds)
				}
			} else if msg != tc.want {
				t.Errorf("message = %q, want exactly %q", msg, tc.want)
			}
			// The note rides the row the path already rode: the 200 path's errors are bare
			// fmt.Errorf and land on 500/internal; the error path's stay *AuthError and land
			// on 401/unauthenticated (api.md §1.3).
			var ae *AuthError
			switch tc.path {
			case "200":
				if errors.As(err, &ae) {
					t.Errorf("error %v is an *AuthError — the 200 path's truncation must stay a bare error", err)
				}
				if got := Status(err); got != http.StatusInternalServerError {
					t.Errorf("Status = %d, want 500: the 200 path's truncation keeps the row the decode error always rode", got)
				}
			case "error":
				if !errors.As(err, &ae) {
					t.Fatalf("error %T (%v) is not an *AuthError — the truncation note dropped the typed contract", err, err)
				}
				if got := Status(err); got != http.StatusUnauthorized {
					t.Errorf("Status = %d, want 401", got)
				}
				if got := Code(err); got != "unauthenticated" {
					t.Errorf("Code = %q, want unauthenticated", got)
				}
			}
		})
	}
	// The anti-collapse assertion F56 was filed under: within each path, the cap row and the
	// wire row must produce different messages — the same body cut two ways must not read as
	// one string. F62 extends it: the four outcomes must stay four strings. A claimed code on a
	// cut body must not collapse into the complete-body claim, the no-code fallback, or its own
	// other cut position — each pair below is one of the distinctions the brief demanded.
	for _, pair := range [][2]string{
		{"200 path: cut by the cap", "200 path: cut on the wire"},
		{"error path: cut by the cap", "error path: cut on the wire"},
		{"error path: a body that parses", "error path: a body with no error member"},
		{"error path: a body that parses", "error path: cut after the error member completed"},
		{"error path: cut before the error member completed", "error path: cut after the error member completed"},
		{"error path: cut after the error member completed", "error path: cut by the cap after the error member completed"},
		{"error path: cut after the error member completed", "error path: cut after the description completed"},
	} {
		if msgs[pair[0]] == "" || msgs[pair[1]] == "" {
			t.Fatalf("rows %q / %q never recorded a message", pair[0], pair[1])
		}
		if msgs[pair[0]] == msgs[pair[1]] {
			t.Errorf("the two truncation sides produced the same message %q — F56's collapse is back", msgs[pair[0]])
		}
	}
}

// TestSalvagedErrorEnvelope drives the salvage walk directly — F67 (WP83). The wire rows above
// prove the precedence between a claimed code and a cut body through tokenRejectedError; this
// table drives salvagedErrorEnvelope itself, because the property F67 filed is a property of the
// walk: a completed top-level member survives any nested value that precedes it. Every cut row
// here is a §5.2 envelope cut the way the wire cuts — inside `error_description` — with the cut
// standing where `AA` stands, and every one leads with nested value(s) before the members. The
// three nesting shapes that already worked when F67 was filed (a nested object of strings, a
// nested array holding one number) ride alongside the four that did not, so a regression in any
// nesting shape dies here by name, not only the fixed one.
//
// The mutation guard: delete the `depth > 1` skip and restore the pre-F67 state machine, and the
// walk once again runs the depth-1 key/value machine inside nested values — six rows die, and
// each names the value class that exposed it: the number ("a nested object holding a number"),
// the two-element array of numbers, the mixed-type object, the boolean, the null, and the row
// whose completed description must arrive through a number-holding object. The flat row, the
// string-valued object, the one-element array, the nested-`error` row, the deep row and the two
// complete-body rows survive that mutation — they either worked before F67 or carry no nested
// value at all — which is precisely the table the bug was measured with. A second mutant the
// orchestrator can pick: keep the skip but narrow it (say `depth > 2`), which skips only the
// deep content and leaves the depth-2 state machine in place — the same six rows die, while the
// deep row is the one that must keep passing.
func TestSalvagedErrorEnvelope(t *testing.T) {
	rows := []struct {
		name     string
		body     string
		wantCode string
		wantDesc string
	}{
		{
			// The measured baseline: F67's first row. No nesting; the cut lands inside the
			// description. The completed code claims; the cut description drops whole.
			name:     "the flat body",
			body:     `{"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// F67's second row: the shape that always worked, kept as the control. The
			// nested string value is consumed as a key by the walk and flips wantKey back,
			// so the walk reaches `}` and resumes normally.
			name:     "a nested object of strings before the members",
			body:     `{"meta":{"b":"x"},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// F67's third row: the shape that always worked. A single number in an array is
			// reached in value position and flips wantKey back on its own.
			name:     "a nested array holding one number",
			body:     `{"meta":[1],"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// F67's fourth row — the defect. `meta`'s value is an object containing a
			// number, so under the pre-F67 walk the `1` is read in key position, fails the
			// string test, and ends the walk before the top-level `error` ever arrives.
			name:     "a nested object holding a number",
			body:     `{"meta":{"b":1},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// A two-element array: a single number flips wantKey back, a second one does
			// not — `[1]` worked before F67 and `[1,2]` did not, and the brief demands the
			// array shape be covered beyond the one-element case.
			name:     "a nested array of numbers",
			body:     `{"meta":[1,2],"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// A nested object whose keys hold mixed value types: the number in key
			// position is the same class as the defect row, and the fix that handles only
			// one of these shapes is the failure mode F67 is about.
			name:     "a nested object of mixed value types",
			body:     `{"meta":{"b":1,"c":"x"},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// The boolean class: special-casing only numbers in key position leaves
			// booleans as the same bug one member over.
			name:     "a nested object holding true",
			body:     `{"meta":{"b":true},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// The null class, same argument: json.Decoder.Token hands null over as nil,
			// which is no more a member name than `1` or `true` is.
			name:     "a nested object holding null",
			body:     `{"meta":{"b":null},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// The nested member is itself named `error`: it is content of `meta`'s value
			// and must never be mistaken for the top-level member — the docblock's own
			// claim, exercised through the one key name that would be visible if it were.
			name:     "a nested member named error",
			body:     `{"meta":{"error":"meta_error"},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// Nested values three levels deep, the innermost holding a number: the skip
			// at depth > 1 must hold at every depth, not only the first below the top.
			name:     "nested values three levels deep",
			body:     `{"a":{"b":[{"c":1}]},"error":"invalid_grant","error_description":"AA`,
			wantCode: "invalid_grant",
		},
		{
			// The cut lands inside the description again, but the description completes
			// before it: a completed description must arrive through the very nested
			// object that killed the pre-F67 walk.
			name:     "a completed description arrives through a number-holding object",
			body:     `{"meta":{"b":1},"error":"invalid_grant","error_description":"completed description","AA`,
			wantCode: "invalid_grant",
			wantDesc: "completed description",
		},
		{
			// A complete body: a number wearing the `error` member contributes nothing —
			// the docblock's existing claim, now asserted directly — while the completed
			// description beside it still arrives.
			name:     "a number wearing the error member",
			body:     `{"error":42,"error_description":"ignored"}`,
			wantDesc: "ignored",
		},
		{
			// A complete body with the members reversed: neither member's position
			// decides which claims, and the description completed.
			name:     "members in reverse order",
			body:     `{"error_description":"d1","error":"invalid_grant"}`,
			wantCode: "invalid_grant",
			wantDesc: "d1",
		},
		{
			// A body that was never a JSON object: the first token is `[`, not `{`, and
			// nothing salvages — the fallback speaks.
			name: "a body that was never an object",
			body: `[{"error":"invalid_grant","error_description":"d"}]`,
		},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			code, desc := salvagedErrorEnvelope([]byte(tc.body))
			if code != tc.wantCode {
				t.Errorf("salvaged code = %q, want %q", code, tc.wantCode)
			}
			if desc != tc.wantDesc {
				t.Errorf("salvaged description = %q, want %q", desc, tc.wantDesc)
			}
		})
	}
}

// jwtFor encodes a payload as a compact JWS the way the issuer would: header naming RS256 and the kid
// of the fixture RSA key, then a signature over the literal "header.payload" bytes.
//
// Until WP30 this returned a constant signature segment ("signature", base64url'd) because F-01's
// interim checked the shape and not the signature — a non-empty segment was all the check had. Now that
// Verify consults the JWKS, a constant would fail every fixture in this file, and the helper would stop
// being a fixture and start being a lie about what the token carries.
func jwtFor(t *testing.T, payload string) string {
	t.Helper()
	return signRS256(t, `{"alg":"RS256","typ":"JWT","kid":"`+rsaJWKID+`"}`, payload)
}

func TestOIDCRPVerify(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()

	// The payloads below use the array spelling of `aud`; the string spelling — RFC 7519's normal
	// shape and what most IdPs emit — is pinned separately in TestVerifyStringAudience.
	for _, tc := range []struct {
		name    string
		payload string
		wantErr string
		want    *Claims
	}{
		{
			"array aud with exactly the client id",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":["cmxweb"],"email":"alice@example","name":"Alice","exp":FUT}`,
			"",
			&Claims{Subject: "user-1", Issuer: "https://10.10.111.140", Audience: []string{"cmxweb"}, Email: "alice@example", Name: "Alice", ExpiresAt: future},
		},
		{
			// The audience check is what stops a token minted for another client being replayed here.
			"array aud without the client id",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":["other","third"],"exp":FUT}`,
			`auth: oidc: audience [other third] does not include client_id "cmxweb"`,
			nil,
		},
		{
			// An empty audience array is not "no audience": contains() fails and the token is rejected,
			// which is the correct answer for a token that names no audience at all.
			"empty aud array",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":[],"exp":FUT}`,
			`auth: oidc: audience [] does not include client_id "cmxweb"`,
			nil,
		},
		{
			// The DNS-vs-IP bug class observed from the other side: a token from an issuer the config
			// does not name.
			"wrong issuer",
			`{"iss":"https://freeidp.svc.cluster.local","sub":"user-1","aud":["cmxweb"],"exp":FUT}`,
			`auth: oidc: issuer "https://freeidp.svc.cluster.local" does not match configured "https://10.10.111.140"`,
			nil,
		},
		{
			"expired",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":["cmxweb"],"exp":PAST}`,
			"auth: oidc: id_token expired",
			nil,
		},
		{
			// A token with no subject would yield an Authenticated() subject with an empty ID, which is
			// what the audit log would then attribute every action to.
			"no sub claim",
			`{"iss":"https://10.10.111.140","aud":["cmxweb"],"exp":FUT}`,
			"auth: oidc: id_token has no sub claim",
			nil,
		},
		{
			// exp is mandatory (F-01): the pre-fix check was `exp > 0`, so an omitted exp skipped the
			// expiry check and yielded a session token that never expired here.
			"no exp claim → mandatory, so rejected",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":["cmxweb"]}`,
			"auth: oidc: id_token has no exp claim",
			nil,
		},
		{
			// iss is mandatory too (F-01): the pre-fix `!= ""` guard let a token with no issuer validate
			// against any config.
			"no iss claim → mandatory, so rejected",
			`{"sub":"user-1","aud":["cmxweb"],"exp":FUT}`,
			"auth: oidc: id_token has no iss claim",
			nil,
		},
		{
			"groups are carried",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":["cmxweb"],"email":"a@e","groups":["freeidp.admin"],"exp":FUT}`,
			"",
			&Claims{Subject: "user-1", Issuer: "https://10.10.111.140", Audience: []string{"cmxweb"}, Email: "a@e", Groups: []string{"freeidp.admin"}, ExpiresAt: future},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := strings.ReplaceAll(strings.ReplaceAll(tc.payload, "FUT", itoa(future)), "PAST", itoa(past))
			got, err := rp.Verify(context.Background(), jwtFor(t, payload))
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("Verify error = %v, want %q", err, tc.wantErr)
				}
				if got != nil {
					t.Errorf("Verify returned %+v alongside an error, want nil", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			// The future/past timestamps are built per case, so compare the decoded claims field by field
			// against the expectation above rather than trusting the JSON round-trip.
			if got.Subject != tc.want.Subject || got.Issuer != tc.want.Issuer || got.Email != tc.want.Email ||
				got.Name != tc.want.Name || got.ExpiresAt != tc.want.ExpiresAt ||
				strings.Join(got.Audience, ",") != strings.Join(tc.want.Audience, ",") ||
				strings.Join(got.Groups, ",") != strings.Join(tc.want.Groups, ",") {
				t.Errorf("claims = %+v, want %+v", *got, *tc.want)
			}
		})
	}
}

// TestVerifySkipsAudienceWhenClientIDUnset pins the other half of the audience check's guard: with no
// client_id on the RP, `rp.cfg.ClientID != ""` is false and the check is skipped, so a token minted for
// anyone verifies.
//
// WP60 moved how the guard is reached, and the guard itself is unchanged. It used to be reached
// through the front door: Validate requires the client id but nothing called it, so --auth=oidc with
// an empty --oidc-client-id started and then accepted any audience (F11). The constructor now calls
// Validate over a complete endpoint set, so the config that used to reach this test — a bare
// DefaultOIDCConfig() — is a construction error and is pinned there instead
// (TestNewOIDCRPRejectsAnInvalidConfig). What is left here is the request-time half the package
// deliberately did not make unskippable: Verify still skips the audience check when the RP holds no
// client id, which is why the test clears the field in-package rather than through the config.
func TestVerifySkipsAudienceWhenClientIDUnset(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	rp.cfg.ClientID = "" // in-package: the state the constructor no longer lets a deploy reach
	future := itoa(time.Now().Add(time.Hour).Unix())
	claims, err := rp.Verify(context.Background(), jwtFor(t,
		`{"iss":"https://10.10.111.140","sub":"user-1","aud":["someone-else"],"exp":`+future+`}`))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Subject != "user-1" || len(claims.Audience) != 1 || claims.Audience[0] != "someone-else" {
		t.Errorf("claims = %+v, want the token's own subject and audience", *claims)
	}
}

// TestVerifyStringAudience pins RFC 7519 §4.1.3's single-audience spelling: an ID token whose `aud`
// is a bare string — the shape RFC 7519 calls normal and what mainstream IdPs emit — must verify (or
// fail on the audience check like any token), never on the decode.
//
// WP19 finding 1. Before the fix, Claims declared `Audience []string` with the json tag "aud", so the
// first json.Unmarshal in decodeJWTPayload returned
// "json: cannot unmarshal string into Go struct field Claims.aud of type []string" and the function
// returned on the next line — the string-or-array normalisation below it was unreachable for the case
// it existed to handle. The fix is the Audience type with its own UnmarshalJSON; this test is what
// the pre-fix code could not pass.
func TestVerifyStringAudience(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	future := itoa(time.Now().Add(time.Hour).Unix())
	for _, tc := range []struct {
		name    string
		payload string
		wantErr string
	}{
		{
			"a string aud that is the client id",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":"cmxweb","exp":` + future + `}`,
			"",
		},
		{
			"a string aud from another client: a mismatch, not a parse error",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":"someone-else","exp":` + future + `}`,
			`auth: oidc: audience [someone-else] does not include client_id "cmxweb"`,
		},
		{
			// An empty string names no audience: it decodes to nil (the guard the old probe block
			// used), and a nil audience never contains the client id.
			"an empty string aud",
			`{"iss":"https://10.10.111.140","sub":"user-1","aud":"","exp":` + future + `}`,
			`auth: oidc: audience [] does not include client_id "cmxweb"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := rp.Verify(context.Background(), jwtFor(t, tc.payload))
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("Verify error = %v, want %q", err, tc.wantErr)
				}
				if got != nil {
					t.Errorf("Verify returned %+v alongside the error, want nil", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Verify: %v, want the string audience accepted", err)
			}
			if len(got.Audience) != 1 || got.Audience[0] != "cmxweb" {
				t.Errorf("claims.Audience = %v, want [cmxweb]", got.Audience)
			}
		})
	}
}

// itoa keeps the test table readable: the payloads interpolate exp as a literal.
func itoa(i int64) string { return strconv.FormatInt(i, 10) }

func TestVerifyMalformedTokens(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, tc := range []struct{ token, wantErr string }{
		{"", "auth: oidc: malformed JWT (1 segments)"},
		{"abc", "auth: oidc: malformed JWT (1 segments)"},
		{"a.b", "auth: oidc: malformed JWT (2 segments)"},
		{"a.b.c.d", "auth: oidc: malformed JWT (4 segments)"},
		{"eyJhbGciOiJSUzI1NiJ9.not-base64!!!.c2ln", "auth: oidc: decode JWT payload:"},
		{"eyJhbGciOiJSUzI1NiJ9.bm90IGpzb24.c2ln", "auth: oidc: parse JWT payload:"},
		// The F-01 shape holes: an empty signature segment (the alg:none token literally ships an
		// empty one), the two classic downgrade algorithms, and a header that names none at all.
		{b64(`{"alg":"none","typ":"JWT"}`) + ".eyJzdWIiOiJ1In0.", "auth: oidc: id_token carries an empty signature"},
		{b64(`{"alg":"none","typ":"JWT"}`) + ".eyJzdWIiOiJ1In0.c2ln", `auth: oidc: id_token alg "none" is not in the allowlist [RS256 ES256]`},
		{b64(`{"alg":"HS256","typ":"JWT"}`) + ".eyJzdWIiOiJ1In0.c2ln", `auth: oidc: id_token alg "HS256" is not in the allowlist [RS256 ES256]`},
		{b64(`{"typ":"JWT"}`) + ".eyJzdWIiOiJ1In0.c2ln", `auth: oidc: id_token alg "" is not in the allowlist [RS256 ES256]`},
	} {
		t.Run(tc.token, func(t *testing.T) {
			_, err := rp.Verify(context.Background(), tc.token)
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
				t.Errorf("Verify(%q) error = %v, want one starting %q", tc.token, err, tc.wantErr)
			}
		})
	}
	// Some IdPs emit padded base64url in the payload segment. The decoder falls back to the padded
	// alphabet rather than rejecting a valid token — a fallback that only exists if the padded form is
	// actually accepted, so it is exercised directly here.
	// The space after the first colon is load-bearing: it shifts the byte count off a multiple of
	// three so the encoded fixture actually carries "=" padding.
	paddedPayload := `{"iss": "https://10.10.111.140","sub":"u","aud":["cmxweb"],"exp":` +
		itoa(time.Now().Add(time.Hour).Unix()) + `}`
	padded := base64.URLEncoding.EncodeToString([]byte(paddedPayload))
	if !strings.Contains(padded, "=") {
		t.Fatalf("test fixture %q has no padding, so it does not exercise the fallback", padded)
	}
	// The token is built by hand rather than with jwtFor because that helper re-encodes the payload with
	// the unpadded alphabet, which is the thing being tested here. The signature is computed over the
	// literal "header.<padded payload>" string — the padded segment is part of the signed input, so a
	// decoder that mangled it would fail verification instead of silently accepting the token.
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT","kid":"` + rsaJWKID + `"}`))
	sum := sha256.Sum256([]byte(header + "." + padded))
	sig := base64.RawURLEncoding.EncodeToString(rsaSigner(t, testKeys(t).rsa)(sum[:]))
	token := header + "." + padded + "." + sig
	claims, err := rp.Verify(context.Background(), token)
	if err != nil {
		t.Fatalf("Verify with a padded payload segment: %v", err)
	}
	if claims.Subject != "u" {
		t.Errorf("claims.Subject = %q, want u", claims.Subject)
	}
}

func TestOIDCRPSubject(t *testing.T) {
	// Claims → Subject is the seam between "what the IdP said" and "who the rest of the server
	// authorises". Every field the role gate and the SPA read is set here, so a wrong mapping (the
	// display name landing in Username, say) is a UI that shows the wrong user for a role they do not
	// have. The client id is set because the constructor validates a complete endpoint set (F11); it is
	// incidental here, the way it is in every sibling test.
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)
	exp := time.Now().Add(time.Hour).Unix()
	got := rp.Subject(&Claims{
		Subject:   "user-1",
		Issuer:    "https://10.10.111.140",
		Audience:  []string{"cmxweb"},
		Email:     "alice@example",
		Name:      "Alice",
		Groups:    []string{"freeidp.admin", "freeidp.register"},
		ExpiresAt: exp,
	})
	want := Subject{
		ID:          "user-1",
		Username:    "alice@example", // no preferred_username claim here, so the email answers for the account
		DisplayName: "Alice",
		Email:       "alice@example",
		Role:        RoleAdmin,
		Groups:      []string{"freeidp.admin", "freeidp.register"},
		Credential:  KindOIDC,
		ExpiresAt:   time.Unix(exp, 0).UTC(),
	}
	if !subjectEqual(got, want) {
		t.Errorf("Subject() = %+v, want %+v", got, want)
	}
	if !got.Authenticated() {
		t.Error("the mapped subject reports Authenticated() false")
	}
	// The empty-claims form: an IdP that returns no groups still yields a subject, and it is read-only.
	min := rp.Subject(&Claims{Subject: "u2", Email: "b@e"})
	if min.Role != RoleReadOnly || min.Credential != KindOIDC || min.ID != "u2" {
		t.Errorf("Subject(&Claims{Subject:u2}) = %+v, want a read-only oidc subject", min)
	}
}

// TestOIDCRPUsernamePrecedence pins where Subject.Username comes from: `preferred_username`, then
// `email`, then `sub` (F63, WP80). The bug this table was written for was the mapping reading `email`
// alone, and the row that shows it is the third one — freeidp sends no `email` for the e2e user, so
// the old code answered "" and `dto.User`'s `omitempty` dropped the key from /api/v1/me entirely.
// The first row is the correction the brief forced: with both claims present the username is now the
// *username*, not the address, so a subject's `username` value changes for every user an issuer names
// twice. Blank counts as absent (rows five and six) — a claim padded with spaces names nobody — so a
// whitespace-only `preferred_username` falls through to the email rather than becoming the name.
//
// The table is load-bearing rather than decorative in the mutation sense: dropping the `email` leg
// from the chain kills exactly rows two and five and leaves the other six green, which is what says
// the email fallback is being tested and not merely tolerated.
func TestOIDCRPUsernamePrecedence(t *testing.T) {
	cfg := DefaultOIDCConfig()
	cfg.ClientID = "cmxweb"
	rp := mustRP(t, cfg)

	// The captured freeidp id_token, decoded through the same payload decoder a login uses. Its
	// claims are the ones jwks_test.go's realFreeIDPToken fixture carries — preferred_username and
	// name, no email — so this row grades the mapping against the real issuer's shape rather than
	// against claims this file invented. Its exp is expired (the fixture was captured live); Subject
	// reads claims, it does not re-verify them, so the row still runs.
	freeidp, _, err := decodeJWTPayload(realFreeIDPToken)
	if err != nil {
		t.Fatalf("decode the captured freeidp id_token: %v", err)
	}

	for _, tc := range []struct {
		name   string
		claims Claims
		want   string
	}{
		{
			// The row that records the ruling: both claims present, and the username wins.
			name:   "both claims: preferred_username beats the email",
			claims: Claims{Subject: "user-1", PreferredUsername: "alice", Email: "alice@example"},
			want:   "alice",
		},
		{
			name:   "no preferred_username: the email answers for the account",
			claims: Claims{Subject: "user-2", Email: "bob@example"},
			want:   "bob@example",
		},
		{
			// The freeidp case — the one that was red on main: no email claim at all.
			name:   "no email: preferred_username is all there is",
			claims: Claims{Subject: "carol", PreferredUsername: "carol"},
			want:   "carol",
		},
		{
			// Neither human-facing claim: sub is RFC 7519 §4.1.2's one required claim, so it is the
			// floor the chain cannot fall below and the reason a subject never has an empty username.
			name:   "sub alone",
			claims: Claims{Subject: "user-3"},
			want:   "user-3",
		},
		{
			name:   "whitespace-only preferred_username with an email: the email answers",
			claims: Claims{Subject: "user-4", PreferredUsername: "   ", Email: "dave@example"},
			want:   "dave@example",
		},
		{
			// The chain's floor under a padded preferred_username and a padded email: sub survives.
			name:   "both human-facing claims blank",
			claims: Claims{Subject: "user-5", PreferredUsername: "\t", Email: "  \n "},
			want:   "user-5",
		},
		{
			name:   "padded preferred_username is trimmed, not shipped as-is",
			claims: Claims{Subject: "user-6", PreferredUsername: "  erin  "},
			want:   "erin",
		},
		{
			// The captured issuer's own claims, run through the mapping: "cmxweb-e2e".
			name:   "the real freeidp id_token's claims",
			claims: *freeidp,
			want:   "cmxweb-e2e",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.claims
			if got := rp.Subject(&c).Username; got != tc.want {
				t.Errorf("Subject(%+v).Username = %q, want %q", c, got, tc.want)
			}
		})
	}
}

func TestRoleFromGroups(t *testing.T) {
	// api.md §9's mapping, marked assumed: freeidp.admin → admin, everyone else → read-only. The
	// default matters more than the match — defaulting to member or admin would hand every authenticated
	// user write access until the v1.1 users table lands.
	for _, tc := range []struct {
		groups []string
		want   Role
	}{
		{nil, RoleReadOnly},
		{[]string{}, RoleReadOnly},
		{[]string{"freeidp.admin"}, RoleAdmin},
		{[]string{"admin"}, RoleAdmin},
		{[]string{"FREEIDP.ADMIN"}, RoleAdmin},
		{[]string{"Admin"}, RoleAdmin},
		{[]string{"freeidp.register"}, RoleReadOnly},
		{[]string{"freeidp.register", "freeidp.admin"}, RoleAdmin},
		{[]string{"freeidp.admin", "freeidp.register"}, RoleAdmin},
		// Exact group names, not prefixes: freeidp.admins is a different group and must not inherit.
		{[]string{"freeidp.admins"}, RoleReadOnly},
		{[]string{"cluster-admin"}, RoleReadOnly},
		{[]string{"", " "}, RoleReadOnly},
	} {
		if got := RoleFromGroups(tc.groups); got != tc.want {
			t.Errorf("RoleFromGroups(%v) = %q, want %q", tc.groups, got, tc.want)
		}
	}
}

func TestContains(t *testing.T) {
	for _, tc := range []struct {
		haystack []string
		needle   string
		want     bool
	}{
		{nil, "", false},
		{[]string{}, "a", false},
		{[]string{""}, "", true},
		{[]string{"a"}, "a", true},
		{[]string{"a"}, "A", false}, // case-sensitive: a role/group id is not matched case-insensitively
		{[]string{"a", "b", "c"}, "b", true},
		{[]string{"a", "b", "c"}, "d", false},
		{[]string{"a", "a", "a"}, "a", true},
	} {
		if got := contains(tc.haystack, tc.needle); got != tc.want {
			t.Errorf("contains(%v, %q) = %v, want %v", tc.haystack, tc.needle, got, tc.want)
		}
	}
}
