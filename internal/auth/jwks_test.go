package auth

// jwks_test.go — the F-01 M3 half: JWK parsing, the JWKS cache policy, and the signature check
// Verify was missing until WP30.
//
// Three things are under test here and only one of them is a return value. The parse tests check that
// a published key becomes the right Go key type, and that a key this code cannot use is refused rather
// than trusted. The cache tests check a *request count*: "one fetch, then cached", "a set past its TTL
// refetches" and "an unknown kid refetches at most once per cooldown" are all claims about how many
// HTTP calls the issuer sees, which is the only way to test a rate limit at all. The signature tests
// check the crypto itself — including the case the interim got wrong, a well-formed token whose
// signature comes from a key the issuer never published.
//
// The fixture key material here is shared with oidc_test.go: jwtFor signs with the RSA key below and
// mustRP points every RP in this package at the JWKS document built here, so the oidc_test.go claim
// tests verify a real signature instead of the constant "signature" segment the interim used.

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testIssuer   = "https://10.10.111.140"
	testClient   = "cmxweb"
	rsaJWKID     = "test-rsa-1"
	ecJWKID      = "test-ec-1"
	otherJWKID   = "test-rsa-other"
	testJWKSPath = "/jwks.json"
)

// testKeySet is the key material every test in this package verifies against: one RSA key (RS256) and
// one P-256 key (ES256) — the two algorithms the F-01 allowlist admits — published as a JWKS document
// and served over a local HTTP server, so Verify's fetch path runs for real instead of being stubbed.
//
// Built once per test binary and deliberately never closed: RSA generation costs ~100 ms and every
// test that verifies a token needs the same set, so a per-test server would buy isolation nothing here
// needs at ten times the cost. Tests that need a *different* server — a counting one, a broken one —
// build their own with stubIssuer and are cleaned up by t.Cleanup.
type testKeySet struct {
	rsa    *rsa.PrivateKey
	ec     *ecdsa.PrivateKey
	rsaJWK jwk
	ecJWK  jwk
	doc    []byte
	url    string
}

var (
	testKeysMu    sync.Mutex
	testKeysCache *testKeySet
)

func testKeys(t *testing.T) *testKeySet {
	t.Helper()
	testKeysMu.Lock()
	defer testKeysMu.Unlock()
	if testKeysCache == nil {
		testKeysCache = buildTestKeys(t)
	}
	return testKeysCache
}

func buildTestKeys(t *testing.T) *testKeySet {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	rj := jwk{
		Kty: "RSA", Kid: rsaJWKID, Use: "sig", Alg: "RS256",
		N: b64(rsaKey.N.Bytes()),
		E: b64(big.NewInt(int64(rsaKey.E)).Bytes()),
	}
	// FillBytes gives the fixed-width 32-byte big-endian coordinate a JWK requires — including for a
	// key whose X has leading zero bytes, which X.Bytes() would drop. (elliptic.Marshal returns the
	// same bytes as a 0x04||X||Y point but is deprecated since Go 1.21, and a JWK wants the
	// coordinates apart, not the point.)
	xb, yb := make([]byte, 32), make([]byte, 32)
	ecKey.X.FillBytes(xb)
	ecKey.Y.FillBytes(yb)
	ej := jwk{
		Kty: "EC", Kid: ecJWKID, Use: "sig", Alg: "ES256", Crv: "P-256",
		X: b64(xb), Y: b64(yb),
	}
	doc, err := json.Marshal(struct {
		Keys []jwk `json:"keys"`
	}{Keys: []jwk{rj, ej}})
	if err != nil {
		t.Fatalf("marshal JWKS: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != testJWKSPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(doc)
	}))
	// The URL carries the path: a config's jwks_uri is a full URL, and "http://127.0.0.1:port" alone
	// would hit "/" and get a 404 — which is exactly how a missing path shows up.
	return &testKeySet{rsa: rsaKey, ec: ecKey, rsaJWK: rj, ecJWK: ej, doc: doc, url: srv.URL + testJWKSPath}
}

// rsaSigner/es256Signer return signers over a pre-hashed input, for the fixture RSA key or any other.
func rsaSigner(t *testing.T, key *rsa.PrivateKey) func([]byte) []byte {
	t.Helper()
	return func(hash []byte) []byte {
		t.Helper()
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash)
		if err != nil {
			t.Fatalf("rsa.SignPKCS1v15: %v", err)
		}
		return sig
	}
}

// ecSigner signs the way a conformant issuer does: RFC 7518 §4.1.4 fixes a JWS ES256 signature as
// the fixed-width 32||32 r||s concatenation, and this is the form the ES256 branch in jwks.go now
// requires. Before WP77 it minted every fixture with ecdsa.SignASN1 and base64url-encoded the DER
// straight into the JWS — so the fixtures and the verifier shared the one wrong encoding and agreed
// with each other, which is the other half of F58: every ES256 token in this file was one no IdP
// would ever have issued.
func ecSigner(t *testing.T, key *ecdsa.PrivateKey) func([]byte) []byte {
	t.Helper()
	return func(hash []byte) []byte {
		t.Helper()
		r, s, err := ecdsa.Sign(rand.Reader, key, hash)
		if err != nil {
			t.Fatalf("ecdsa.Sign: %v", err)
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return sig
	}
}

// ecSignerASN1 is the DER-signing form ecSigner used before WP77, kept on purpose: the table in
// TestVerifySignature carries a DER-signed row and pins what the strict branch does with it — the
// wrong-length rejection — so the suite covers both encodings, not only the one it now accepts.
func ecSignerASN1(t *testing.T, key *ecdsa.PrivateKey) func([]byte) []byte {
	t.Helper()
	return func(hash []byte) []byte {
		t.Helper()
		sig, err := ecdsa.SignASN1(rand.Reader, key, hash)
		if err != nil {
			t.Fatalf("ecdsa.SignASN1: %v", err)
		}
		return sig
	}
}

// jwsSigned builds a compact JWS from header and payload JSON with a caller-supplied signer. The
// signer receives the SHA-256 of the *literal* "header.payload" string, as RFC 7515 §5.1 requires:
// re-encoding a segment, or signing re-serialised JSON, changes the bytes and every real signature
// stops matching — the mistake this helper exists to prevent in every test that needs a valid token.
func jwsSigned(t *testing.T, hdrJSON, claimsJSON string, sign func([]byte) []byte) string {
	t.Helper()
	b64 := base64.RawURLEncoding.EncodeToString
	hb, pb := b64([]byte(hdrJSON)), b64([]byte(claimsJSON))
	sum := sha256.Sum256([]byte(hb + "." + pb))
	return hb + "." + pb + "." + b64(sign(sum[:]))
}

// headerJSON builds the JWS header body naming an alg and a kid, and headerB64 is that body encoded.
// Both exist because the tests that need a *specific* header (a wrong kid, a missing kid, an algorithm
// the key set does not serve) cannot get one from a signer that always writes the same three segments —
// and because passing the encoded form where the JSON is wanted double-encodes it, which is the failure
// mode the two names keep apart.
func headerJSON(alg, kid string) string {
	return `{"alg":"` + alg + `","typ":"JWT","kid":"` + kid + `"}`
}

func headerB64(t *testing.T, alg, kid string) string {
	t.Helper()
	return base64.RawURLEncoding.EncodeToString([]byte(headerJSON(alg, kid)))
}

func payloadB64(t *testing.T, payloadJSON string) string {
	t.Helper()
	return base64.RawURLEncoding.EncodeToString([]byte(payloadJSON))
}

// signRS256/signES256 sign with the shared fixture keys; the header the caller passes names the kid the
// key is published under, so the token resolves to the key that signed it.
func signRS256(t *testing.T, hdrJSON, claimsJSON string) string {
	t.Helper()
	return jwsSigned(t, hdrJSON, claimsJSON, rsaSigner(t, testKeys(t).rsa))
}

func signES256(t *testing.T, hdrJSON, claimsJSON string) string {
	t.Helper()
	return jwsSigned(t, hdrJSON, claimsJSON, ecSigner(t, testKeys(t).ec))
}

// signES256ASN1 is signES256 with the ASN.1 signer: a DER SEQUENCE{r,s} signature where RFC 7518
// §4.1.4 requires the fixed-width r||s form. It exists for the DER row of TestVerifySignature.
func signES256ASN1(t *testing.T, hdrJSON, claimsJSON string) string {
	t.Helper()
	return jwsSigned(t, hdrJSON, claimsJSON, ecSignerASN1(t, testKeys(t).ec))
}

// payloadFor is a claims body that passes every claim check for an RP configured with the given issuer,
// so a Verify failure in these tests can only have come from the signature or the key. The issuer is a
// parameter because the discovery tests run against a local stub whose origin *is* the issuer string.
func payloadFor(t *testing.T, issuer string) string {
	t.Helper()
	return `{"iss":"` + issuer + `","sub":"user-1","aud":["` + testClient + `"],"exp":` +
		itoa(time.Now().Add(time.Hour).Unix()) + `}`
}

// validPayload is payloadFor(testIssuer), the issuer every fixture in this package is configured with.
func validPayload(t *testing.T) string {
	t.Helper()
	return payloadFor(t, testIssuer)
}

// stubIssuer starts an httptest server answering the two paths an OIDC relying party fetches: the
// RFC 8414 discovery document and the JWKS. An empty body means that path answers 404. `discovery` is
// a function of the server's own origin because the document's jwks_uri has to name the server that
// serves it. It records every path it served, in order — the only way to assert "the cache did not
// refetch", which is a claim about requests and not about return values.
func stubIssuer(t *testing.T, jwks string, discovery func(origin string) string) (origin, jwksURL string, requests func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	// Declared before the handler is built: the discovery document is generated from the server's own
	// URL, and a variable named in its own initialiser is not in scope inside it.
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		var body string
		switch r.URL.Path {
		case testJWKSPath:
			body = jwks
		case "/.well-known/openid-configuration":
			if discovery != nil {
				body = discovery(srv.URL)
			}
		}
		if body == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	// The origin (what a config would put in `issuer`) and the JWKS URL (origin + path, the full URL a
	// config's jwks_uri needs). The request log records paths, which is what the cache assertions
	// compare against.
	return srv.URL, srv.URL + testJWKSPath, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// jwksServer starts an httptest server serving only the JWKS — the shape a config with an explicit
// jwks_uri produces — and returns its URL with the request log.
func jwksServer(t *testing.T, jwks string) (string, func() []string) {
	t.Helper()
	_, url, requests := stubIssuer(t, jwks, nil)
	return url, requests
}

// rpAgainst builds an RP pointed at a stub issuer with an explicit cache policy. The policy is a
// parameter because the defaults (1h TTL, 1min cooldown) are not testable by waiting, and every test
// here is about *when* a fetch happens.
func rpAgainst(t *testing.T, jwksURL string, ttl, minRefresh time.Duration) *OIDCRP {
	t.Helper()
	rp, err := NewOIDCRP(OIDCConfig{
		Issuer:           testIssuer,
		ClientID:         testClient,
		AuthorizationURL: testIssuer + "/authorize",
		TokenURL:         testIssuer + "/token",
		JWKSURL:          jwksURL,
	})
	if err != nil {
		t.Fatalf("NewOIDCRP: %v", err)
	}
	rp.jwks = &jwksCache{ttl: ttl, minRefresh: minRefresh}
	return rp
}

func TestParseJWK(t *testing.T) {
	keys := testKeys(t)
	b64 := base64.RawURLEncoding.EncodeToString

	// A 1024-bit key, generated here because the fixture set is 2048 and the floor under minRSABits can
	// only be shown by a key that is a valid RSA key and still too small to trust.
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("rsa.GenerateKey(1024): %v", err)
	}
	// An EC key whose coordinates are not a point on P-256: (1, 2) is a perfectly well-formed pair of
	// 32-byte integers that no P-256 key has.
	offCurve := jwk{
		Kty: "EC", Kid: "off-curve", Alg: "ES256", Crv: "P-256",
		X: b64(big.NewInt(1).FillBytes(make([]byte, 32))),
		Y: b64(big.NewInt(2).FillBytes(make([]byte, 32))),
	}

	for _, tc := range []struct {
		name    string
		jwk     jwk
		wantAlg string
		wantErr string
	}{
		{"RSA key, alg RS256", keys.rsaJWK, "RS256", ""},
		{"RSA key, no alg (implied by kty)", jwk{Kty: "RSA", Kid: "no-alg", N: keys.rsaJWK.N, E: keys.rsaJWK.E}, "RS256", ""},
		{"RSA key, alg RS512 (not allowlisted)", jwk{Kty: "RSA", Kid: "rs512", Alg: "RS512", N: keys.rsaJWK.N, E: keys.rsaJWK.E}, "", "advertises RS512"},
		{"RSA key, alg PS256 (not allowlisted)", jwk{Kty: "RSA", Kid: "ps256", Alg: "PS256", N: keys.rsaJWK.N, E: keys.rsaJWK.E}, "", "advertises PS256"},
		{"RSA key, 1024-bit modulus (below the floor)", jwk{Kty: "RSA", Kid: "small", Alg: "RS256", N: b64(small.N.Bytes()), E: b64(big.NewInt(int64(small.E)).Bytes())}, "", "below the 2048-bit floor"},
		{"RSA key, even public exponent", jwk{Kty: "RSA", Kid: "bad-e", Alg: "RS256", N: keys.rsaJWK.N, E: b64([]byte{2})}, "", "not an odd integer"},
		{"RSA key, unparseable modulus", jwk{Kty: "RSA", Kid: "bad-n", Alg: "RS256", N: "not base64!", E: keys.rsaJWK.E}, "", "modulus:"},
		{"EC key, alg ES256", keys.ecJWK, "ES256", ""},
		{"EC key, no alg (implied by crv)", jwk{Kty: "EC", Kid: "ec-no-alg", Crv: "P-256", X: keys.ecJWK.X, Y: keys.ecJWK.Y}, "ES256", ""},
		{"EC key, curve P-384 (not the ES256 curve)", jwk{Kty: "EC", Kid: "p384", Alg: "ES256", Crv: "P-384", X: keys.ecJWK.X, Y: keys.ecJWK.Y}, "", "not P-256"},
		{"EC key, alg ES384", jwk{Kty: "EC", Kid: "es384", Alg: "ES384", Crv: "P-256", X: keys.ecJWK.X, Y: keys.ecJWK.Y}, "", "advertises ES384"},
		{"EC key, 31-byte x coordinate", jwk{Kty: "EC", Kid: "short-x", Alg: "ES256", Crv: "P-256", X: keys.ecJWK.X[:42], Y: keys.ecJWK.Y}, "", "coordinates are 31/32"},
		{"EC key, point not on the curve", offCurve, "", "point not on curve"},
		{"oct key (a shared HMAC secret, not a public key)", jwk{Kty: "oct", Kid: "hs256-secret", Alg: "HS256"}, "", "unsupported kty"},
		{"OKP key (EdDSA, not allowlisted)", jwk{Kty: "OKP", Kid: "ed25519", Alg: "EdDSA"}, "", "unsupported kty"},
		{"empty kty", jwk{Kid: "none"}, "", "unsupported kty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseJWK(tc.jwk)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseJWK(%s %q) error = %v, want one containing %q", tc.jwk.Kty, tc.jwk.Kid, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseJWK(%s %q): %v", tc.jwk.Kty, tc.jwk.Kid, err)
			}
			if got.alg != tc.wantAlg {
				t.Errorf("parseJWK(%q).alg = %q, want %q", tc.jwk.Kid, got.alg, tc.wantAlg)
			}
		})
	}
}

func TestParseJWKS(t *testing.T) {
	keys := testKeys(t)
	now := time.Now().UTC()
	doc := func(keys ...jwk) []byte {
		b, err := json.Marshal(struct {
			Keys []jwk `json:"keys"`
		}{Keys: keys})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return b
	}

	t.Run("both fixture keys parse and index by kid", func(t *testing.T) {
		set, err := parseJWKS(keys.doc, now)
		if err != nil {
			t.Fatalf("parseJWKS: %v", err)
		}
		if !set.fetchedAt.Equal(now) {
			t.Errorf("fetchedAt = %v, want %v", set.fetchedAt, now)
		}
		if len(set.keys) != 2 {
			t.Fatalf("len(keys) = %d, want 2", len(set.keys))
		}
		if k, ok := set.keys[rsaJWKID]; !ok || k.alg != "RS256" {
			t.Errorf("keys[%q] = %+v, want the RS256 entry", rsaJWKID, k)
		}
		if k, ok := set.keys[ecJWKID]; !ok || k.alg != "ES256" {
			t.Errorf("keys[%q] = %+v, want the ES256 entry", ecJWKID, k)
		}
	})

	t.Run("a document with no usable key is an error", func(t *testing.T) {
		// Caching an empty set would reject every token until the TTL expires, and an empty result is
		// the classic symptom of an endpoint answering 200 with something that is not a JWKS.
		if _, err := parseJWKS(doc(), now); err == nil {
			t.Error("parseJWKS({keys:[]}) = nil error, want one")
		}
		if _, err := parseJWKS(doc(jwk{Kty: "oct", Kid: "hs", Alg: "HS256"}), now); err == nil {
			t.Error("parseJWKS(one unusable key) = nil error, want one")
		}
	})

	t.Run("a body that is not JSON is an error", func(t *testing.T) {
		// The shape a misconfigured endpoint returns when it answers with an HTML page.
		if _, err := parseJWKS([]byte("<html><body>502 Bad Gateway</body></html>"), now); err == nil {
			t.Error("parseJWKS(html) = nil error, want one")
		}
	})

	t.Run("a key with no kid is skipped", func(t *testing.T) {
		// A key no token header can name is not a key this project can use.
		set, err := parseJWKS(doc(jwk{Kty: "RSA", Alg: "RS256"}, keys.rsaJWK), now)
		if err != nil {
			t.Fatalf("parseJWKS: %v", err)
		}
		if len(set.keys) != 1 {
			t.Errorf("len(keys) = %d, want 1 (the kidless entry is skipped)", len(set.keys))
		}
	})

	t.Run("a duplicated kid keeps the first entry", func(t *testing.T) {
		// kid is unique per RFC 7517 §4.5; a document that repeats one must at least be deterministic.
		dup := keys.ecJWK
		dup.Kid = rsaJWKID
		set, err := parseJWKS(doc(keys.rsaJWK, dup), now)
		if err != nil {
			t.Fatalf("parseJWKS: %v", err)
		}
		if got := set.keys[rsaJWKID]; got.alg != "RS256" {
			t.Errorf("keys[%q].alg = %q, want RS256 (the first entry wins)", rsaJWKID, got.alg)
		}
	})
}

// TestParseJWKSRealFreeIDPDocument parses the JWKS freeidp serves. The fixture keys above are
// generated to be exactly what the parser expects; this is the document a real deploy fetches, and it
// is the only cheap way to know the parser reads real-world encodings and not just its own test data.
// It also pins what freeidp publishes: twelve EC/P-256/ES256 keys (eleven at WP30's capture, twelve
// at the 2026-12-22 re-capture that added aCRH0cdcyk3fK5oV) and no RSA key at all, so every real
// token lands on the ECDSA path even though the discovery document advertises RS256 too.
func TestParseJWKSRealFreeIDPDocument(t *testing.T) {
	set, err := parseJWKS([]byte(realFreeIDPJWKS), time.Now().UTC())
	if err != nil {
		t.Fatalf("parseJWKS(real freeidp document): %v", err)
	}
	if len(set.keys) != 12 {
		t.Errorf("len(keys) = %d, want the 12 keys the document lists", len(set.keys))
	}
	for kid, k := range set.keys {
		if k.alg != "ES256" {
			t.Errorf("key %q has alg %q, want ES256 (freeidp publishes no RSA key today)", kid, k.alg)
		}
		if _, ok := k.pub.(*ecdsa.PublicKey); !ok {
			t.Errorf("key %q parsed to %T, want *ecdsa.PublicKey", kid, k.pub)
		}
	}
}

func TestJWKSFetchIsCached(t *testing.T) {
	url, requests := jwksServer(t, string(testKeys(t).doc))
	rp := rpAgainst(t, url, time.Hour, time.Minute)
	tok := signRS256(t, headerJSON("RS256", rsaJWKID), validPayload(t))

	// Three verifications, one fetch. The fetch is a cache miss and not a per-request cost: without the
	// cache, every login would be an HTTPS round trip to the issuer before the login could be answered.
	for i := 0; i < 3; i++ {
		if _, err := rp.Verify(context.Background(), tok); err != nil {
			t.Fatalf("Verify #%d: %v", i+1, err)
		}
	}
	if got := requests(); len(got) != 1 || got[0] != testJWKSPath {
		t.Errorf("3 Verifies caused %d fetches (%v), want exactly one GET %s", len(got), got, testJWKSPath)
	}
}

func TestJWKSTTLExpiryRefetches(t *testing.T) {
	url, requests := jwksServer(t, string(testKeys(t).doc))
	// A one-nanosecond TTL: the document is stale the instant it is installed, so every Verify after the
	// first fetches again. This is the TTL half of the policy — a long-lived process that never
	// refetched would keep trusting a key the issuer retired.
	rp := rpAgainst(t, url, time.Nanosecond, 0)
	tok := signRS256(t, headerJSON("RS256", rsaJWKID), validPayload(t))
	for i := 0; i < 3; i++ {
		if _, err := rp.Verify(context.Background(), tok); err != nil {
			t.Fatalf("Verify #%d: %v", i+1, err)
		}
	}
	if got := requests(); len(got) != 3 {
		t.Errorf("3 Verifies with an expired TTL caused %d fetches (%v), want 3", len(got), got)
	}
}

func TestJWKSUnknownKidRefreshIsRateLimited(t *testing.T) {
	url, requests := jwksServer(t, string(testKeys(t).doc))
	rp := rpAgainst(t, url, time.Hour, time.Minute)
	good := signRS256(t, headerJSON("RS256", rsaJWKID), validPayload(t))
	if _, err := rp.Verify(context.Background(), good); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	// Ten tokens with ten kids the cached document does not name, inside the cooldown: one fetch total,
	// not ten. This is the amplification guard — without the cooldown, a client that presents tokens
	// with random kids makes this server issue one HTTPS request to the issuer per token. Their
	// signatures are garbage and that is fine: the key lookup fails first, so nothing here depends on
	// them verifying.
	for i := 0; i < 10; i++ {
		tok := fmt.Sprintf("%s.%s.ZmFrZQ", headerB64(t, "RS256", fmt.Sprintf("unknown-%d", i)), payloadB64(t, validPayload(t)))
		if _, err := rp.Verify(context.Background(), tok); err == nil {
			t.Fatalf("Verify(unknown kid %d) = nil error, want a rejection", i)
		}
	}
	if got := requests(); len(got) != 1 {
		t.Fatalf("10 unknown-kid tokens caused %d fetches (%v), want the 1 from the first Verify", len(got), got)
	}

	// With the cooldown spent (minRefresh 0), an unknown kid does trigger the refresh the brief asks
	// for — and the token is still rejected, because the refreshed document does not name the kid
	// either. A kid that is not in the JWKS is an error, never a fallback.
	rp.jwks.mu.Lock()
	rp.jwks.minRefresh = 0
	rp.jwks.mu.Unlock()
	tok := fmt.Sprintf("%s.%s.ZmFrZQ", headerB64(t, "RS256", "unknown-after-cooldown"), payloadB64(t, validPayload(t)))
	_, err := rp.Verify(context.Background(), tok)
	if err == nil {
		t.Fatal("Verify(unknown kid, cooldown elapsed) = nil error, want one")
	}
	if !strings.Contains(err.Error(), `kid "unknown-after-cooldown" is not in the issuer's JWKS`) {
		t.Errorf("Verify error = %v, want it to name the kid and the JWKS", err)
	}
	if got := requests(); len(got) != 2 {
		t.Errorf("the post-cooldown Verify caused %d total fetches (%v), want 2", len(got), got)
	}
}

func TestJWKSDiscoveryFallback(t *testing.T) {
	keys := testKeys(t)
	// A config with no JWKSURL: OIDCConfig.Validate does not require one, so a deploy that sets only
	// --oidc-issuer has to find the keys through the RFC 8414 discovery document.
	origin, _, requests := stubIssuer(t, string(keys.doc), func(o string) string {
		return `{"issuer":"` + o + `","jwks_uri":"` + o + testJWKSPath + `"}`
	})
	// The stub's own origin is the issuer here. jwksURLLocked derives the discovery URL from cfg.Issuer,
	// so a test that left the real freeidp address there would fetch the real issuer's document, never
	// reach the stub, and fail on any machine with no route to the pod.
	rp, err := NewOIDCRP(OIDCConfig{
		Issuer: origin, ClientID: testClient,
		AuthorizationURL: origin + "/authorize", TokenURL: origin + "/token",
	})
	if err != nil {
		t.Fatalf("NewOIDCRP: %v", err)
	}
	rp.jwks = &jwksCache{ttl: time.Hour, minRefresh: time.Minute}
	tok := signRS256(t, headerJSON("RS256", rsaJWKID), payloadFor(t, origin))
	if _, err := rp.Verify(context.Background(), tok); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	got := requests()
	if len(got) != 2 || got[0] != "/.well-known/openid-configuration" || got[1] != testJWKSPath {
		t.Fatalf("requests = %v, want the discovery document then the jwks_uri it names", got)
	}
	// The discovered URL is cached: discovery is one fetch too, not one per verification.
	if _, err := rp.Verify(context.Background(), tok); err != nil {
		t.Fatalf("second Verify: %v", err)
	}
	if got := requests(); len(got) != 2 {
		t.Errorf("requests after a second Verify = %v, want no new fetch", got)
	}
}

func TestJWKSFetchFailures(t *testing.T) {
	tok := signRS256(t, headerJSON("RS256", rsaJWKID), validPayload(t))

	t.Run("a non-200 JWKS response is an error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		rp := rpAgainst(t, srv.URL, time.Hour, time.Minute)
		_, err := rp.Verify(context.Background(), tok)
		if err == nil || !strings.Contains(err.Error(), "unexpected status 503") {
			t.Errorf("Verify error = %v, want one naming status 503", err)
		}
	})

	t.Run("a discovery document with no jwks_uri is an error", func(t *testing.T) {
		// The condition WP30's brief says to refuse on rather than work around. freeidp's real document
		// does publish a jwks_uri (see realFreeIDPJWKS and the WP30 report), so this row is the
		// hypothetical — and it fails closed: no keys, no session.
		origin, _, _ := stubIssuer(t, string(testKeys(t).doc), func(o string) string {
			return `{"issuer":"` + o + `"}`
		})
		rp, err := NewOIDCRP(OIDCConfig{Issuer: origin, ClientID: testClient})
		if err != nil {
			t.Fatalf("NewOIDCRP: %v", err)
		}
		rp.jwks = &jwksCache{ttl: time.Hour, minRefresh: time.Minute}
		_, err = rp.Verify(context.Background(),
			signRS256(t, headerJSON("RS256", rsaJWKID), payloadFor(t, origin)))
		if err == nil || !strings.Contains(err.Error(), "has no jwks_uri") {
			t.Errorf("Verify error = %v, want one saying the discovery document has no jwks_uri", err)
		}
	})

	t.Run("no jwks_uri and no issuer is an error", func(t *testing.T) {
		rp, err := NewOIDCRP(OIDCConfig{ClientID: testClient})
		if err != nil {
			t.Fatalf("NewOIDCRP: %v", err)
		}
		rp.jwks = &jwksCache{ttl: time.Hour, minRefresh: time.Minute}
		_, err = rp.Verify(context.Background(), tok)
		if err == nil || !strings.Contains(err.Error(), "no jwks_uri configured") {
			t.Errorf("Verify error = %v, want one saying there is no JWKS to consult", err)
		}
	})
}

func TestKeyFor(t *testing.T) {
	keys := testKeys(t)
	url, _ := jwksServer(t, string(keys.doc))
	// No cooldown here: with one active, an unknown kid reports the cooldown instead of the key lookup
	// (TestJWKSUnknownKidRefreshIsRateLimited owns that message), and every row below is about the key.
	rp := rpAgainst(t, url, time.Hour, 0)
	ctx := context.Background()

	t.Run("a published kid resolves to its key, for its own alg", func(t *testing.T) {
		k, err := rp.keyFor(ctx, rsaJWKID, "RS256")
		if err != nil {
			t.Fatalf("keyFor(RS256): %v", err)
		}
		if !k.pub.(*rsa.PublicKey).Equal(&keys.rsa.PublicKey) {
			t.Error("keyFor returned a different RSA key than the one published")
		}
		e, err := rp.keyFor(ctx, ecJWKID, "ES256")
		if err != nil {
			t.Fatalf("keyFor(ES256): %v", err)
		}
		if !e.pub.(*ecdsa.PublicKey).Equal(&keys.ec.PublicKey) {
			t.Error("keyFor returned a different EC key than the one published")
		}
	})

	t.Run("a key cannot verify an algorithm it is not for", func(t *testing.T) {
		// The confusion this closes: a token that names the EC key's kid but claims alg RS256 would
		// otherwise let one published key stand in for another.
		for _, tc := range []struct{ kid, alg, want string }{
			{rsaJWKID, "ES256", `kid "test-rsa-1" is a RS256 key, cannot verify alg "ES256"`},
			{ecJWKID, "RS256", `kid "test-ec-1" is a ES256 key, cannot verify alg "RS256"`},
		} {
			_, err := rp.keyFor(ctx, tc.kid, tc.alg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("keyFor(%q, %q) error = %v, want one containing %q", tc.kid, tc.alg, err, tc.want)
			}
		}
	})

	t.Run("an unknown kid is an error, not a fallback", func(t *testing.T) {
		_, err := rp.keyFor(ctx, "never-published", "RS256")
		if err == nil || !strings.Contains(err.Error(), `kid "never-published" is not in the issuer's JWKS`) {
			t.Errorf("keyFor(unknown) error = %v, want one naming the kid", err)
		}
	})
}

func TestVerifySignature(t *testing.T) {
	keys := testKeys(t)
	url, _ := jwksServer(t, string(keys.doc))
	// No cooldown, for the same reason as in TestKeyFor: the unlisted-kid row has to reach the key lookup
	// to report the key, and a cooldown active would report the cooldown instead.
	rp := rpAgainst(t, url, time.Hour, 0)
	ctx := context.Background()
	payload := validPayload(t)

	// A second RSA key that the stub issuer above does not publish: a signature from it is
	// cryptographically valid, and a key set that does not know it must still reject the token. This is
	// the exact token the interim accepted — well-formed, correctly signed by someone who is not the
	// issuer. Signing it is the point: "the signature is valid but the key is not trusted" and "the
	// signature is invalid" are different failures, and the proof has to distinguish them.
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	otherDoc, err := json.Marshal(struct {
		Keys []jwk `json:"keys"`
	}{Keys: []jwk{{
		Kty: "RSA", Kid: otherJWKID, Alg: "RS256",
		N: base64.RawURLEncoding.EncodeToString(other.N.Bytes()),
		E: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(other.E)).Bytes()),
	}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	otherURL, _ := jwksServer(t, string(otherDoc))
	rpOther := rpAgainst(t, otherURL, time.Hour, time.Minute)
	signedByOther := jwsSigned(t, headerJSON("RS256", otherJWKID), payload, rsaSigner(t, other))

	// A token whose signature was computed over a *different* payload: the bytes were signed, just not
	// these. This is the token-substitution case the interim could not see.
	swapped := swapPayloadSegment(t,
		signRS256(t, headerJSON("RS256", rsaJWKID), payload),
		payloadB64(t, strings.ReplaceAll(payload, "user-1", "user-2")))

	// An RP against the real freeidp JWKS document (realFreeIDPJWKS), so the captured-token row below
	// verifies against the key the live issuer actually published under kid aCRH0cdcyk3fK5oV. The
	// token is not signed by the fixture key set and cannot be: nothing here minted it.
	realURL, _ := jwksServer(t, realFreeIDPJWKS)
	rpReal := rpAgainst(t, realURL, time.Hour, 0)

	// 64 bytes of arithmetic progression: the does-not-verify counterpart to the garbage row. It is
	// the right *length*, so the F58 length check lets it through to the math — and the math
	// refuses it. Between the two rows, "wrong-length segment" and "signature that does not verify"
	// are pinned to different error strings, which is exactly the distinction F58's evidence base
	// said this code could not make.
	esGarbage := make([]byte, 64)
	for i := range esGarbage {
		esGarbage[i] = byte(i)
	}

	for _, tc := range []struct {
		name    string
		rp      *OIDCRP
		token   string
		wantErr string
	}{
		{"RS256, signed by the published key", rp, signRS256(t, headerJSON("RS256", rsaJWKID), payload), ""},
		// The three shapes F58's fix must tell apart, each pinned by its own row: the raw 64-byte
		// r||s form (verifies — the form §4.1.4 requires and a conformant issuer signs), the DER
		// form (the strict branch's answer: the wrong-length error, not a silent re-verification),
		// and the token captured from the live issuer itself.
		{"ES256, signed by the published key", rp, signES256(t, headerJSON("ES256", ecJWKID), payload), ""},
		{"ES256, DER signature from the published key — the encoding §4.1.4 forbids", rp, signES256ASN1(t, headerJSON("ES256", ecJWKID), payload), "want the 64-byte fixed-width r||s form"},
		{"ES256, the id_token captured from the live issuer on 2026-12-22", rpReal, realFreeIDPToken, ""},
		{"RS256, signed by a key its own issuer publishes", rpOther, signedByOther, ""},
		{
			// The row the interim could not fail: a valid RS256 signature from a key the fixture issuer
			// does not publish. Before WP30 this token authenticated; now it does not.
			"a signature from an unlisted key, presented to the fixture key set",
			rp, signedByOther, `kid "test-rsa-other" is not in the issuer's JWKS`,
		},
		{"RS256, signature computed over a different payload", rp, swapped, "signature does not verify"},
		{"RS256, garbage signature", rp, headerB64(t, "RS256", rsaJWKID) + "." + payloadB64(t, payload) + ".ZmFrZQ", "signature does not verify"},
		// The ES256 garbage row, verbatim from the WP30 table with its assertion re-pinned: three
		// bytes is a wrong-length segment, and under the strict reading the length check answers
		// before any crypto does — three bytes is not valid DER either, so no encoding quirk can
		// rescue it. The row after it is the does-not-verify counterpart at the right length.
		{"ES256, garbage signature", rp, headerB64(t, "ES256", ecJWKID) + "." + payloadB64(t, payload) + ".ZmFrZQ", "want the 64-byte fixed-width r||s form"},
		{"ES256, 64-byte garbage signature", rp, headerB64(t, "ES256", ecJWKID) + "." + payloadB64(t, payload) + "." + base64.RawURLEncoding.EncodeToString(esGarbage), "signature does not verify"},
		{"RS256, signature segment is not base64url", rp, headerB64(t, "RS256", rsaJWKID) + "." + payloadB64(t, payload) + ".!!!!", "decode id_token signature"},
		{"RS256, header with no kid", rp, base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + payloadB64(t, payload) + ".ZmFrZQ", "header has no kid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.rp.verifySignature(ctx, headerOf(t, tc.token), tc.token)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("verifySignature: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("verifySignature error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

// headerOf decodes the header segment of a token, the way Verify does, so the signature tests can call
// verifySignature with the same inputs Verify would.
func headerOf(t *testing.T, token string) jwtHeader {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q has %d segments", token, len(parts))
	}
	raw, err := decodeJWTSegment(parts[0])
	if err != nil {
		t.Fatalf("decode header: %v", err)
	}
	var hdr jwtHeader
	if err := json.Unmarshal(raw, &hdr); err != nil {
		t.Fatalf("parse header: %v", err)
	}
	return hdr
}

// swapPayloadSegment replaces a token's payload segment with an already-encoded one the signature was
// not computed over, leaving the header and signature bytes alone.
func swapPayloadSegment(t *testing.T, token, newPayloadB64 string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q has %d segments", token, len(parts))
	}
	return parts[0] + "." + newPayloadB64 + "." + parts[2]
}

// realFreeIDPJWKS is the JWKS document freeidp served at https://10.10.111.140/.well-known/jwks.json,
// verbatim: captured by WP30 on 2026-12-20 (eleven keys) and re-captured on 2026-12-22, when the
// issuer added the twelfth — aCRH0cdcyk3fK5oV, the key realFreeIDPToken below is signed with. It is
// a fixture and not a generated key on purpose: the keys below are what a real deploy of this code
// fetches, and their encodings (URL-safe base64, fixed-width coordinates) are the ones the parser has
// to get right in production.
const realFreeIDPJWKS = `{
  "keys": [
    {"kty":"EC","use":"sig","alg":"ES256","kid":"AV4eGsKI5DVp69YA","crv":"P-256","x":"1spfV-813m7Mb-Zr-gQQRWkeL9KXYBgIzRmMUcFVtj8","y":"cg0uEjqow_birceC9XQVegJFpIVSx2LsQ-ZQuFUbPwQ"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"IRl7XArW9jt2eq7f","crv":"P-256","x":"W1cK-kp3ury9Y_VlO2kgz4hFOmcIh7RQ6X_hKPAlRJs","y":"CfbB1JqQI9YeRz6o9IwzTCSpteewM31n2u76VQrNYBI"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"IqGSiCN0To6aVBF4","crv":"P-256","x":"o4WXTNqhUf49gDKN3vecIqqWI66O-hs6Ei0pj_PQ5so","y":"pOo9u4oDSDSZ9QOM0ASGrl2uJ-b9SzNw77VWqlGLwrY"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"L0Q3AMx3jQlanUzR","crv":"P-256","x":"OtwuBtZ6HNoFa8hmU-B8PNvK44jZhj0Yk3ASkrLN5qg","y":"KgI0ivsnmaHVU5fKpwNoiHYAOfFvp6GIPMnoT5WYHTc"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"RMYo676v-XnSXidw","crv":"P-256","x":"T6oidWJ1WQu7eWGnn5-2sgZQnG9eMVCTP4DJ7lUFYxs","y":"vovZpL3bmOQVln10AavXP0kZQdBQwqZv28qhOnuI9-g"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"Vw9IVH15IWB15nGt","crv":"P-256","x":"ivynfFSq6T_SFh6pABj_pWC_vgFkwXCgZLl7ruWGVOQ","y":"AaNhCiniXMbUeMWLudbALgQd491KXC1_azrnMyCCUHo"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"aCRH0cdcyk3fK5oV","crv":"P-256","x":"RpE8yBiqcQ907LAYHSiUDLwutxw8NbJWZsAw7I8w84M","y":"h95iOWcXfrOj6VZAVZhl7Pmz4hnm1esl_CYQrkXtr2o"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"ba07oMH1ifDR5p3e","crv":"P-256","x":"yi5gkRBpWMzaTc5X9K5FeJi5QG9L-fm2ZO-8GLg-y84","y":"2Gu-g7p7u0pEM7hfz08MX_J_FP9Abg9KrkNL7L96ijU"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"fPiKAkb73XWQmaks","crv":"P-256","x":"059h2Ns5b2KCighvdIj3tfpp9UXIekFOHoeW0WqQZbE","y":"f7KGip_Y_MiA2YE2hH3Pt1HES24uq-ndSvkUdIroc_Q"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"olVeyBU7FyMGKwSh","crv":"P-256","x":"Rxc4jP_Yz4N-Ccof2QK3xf0Wee7qTHhymqINTZTXVPY","y":"WpRCGP4ackzYcui8ZGX5HK3TQKNqNW7juSEZ50mjZAM"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"wsBQ06nJjwDx4W1F","crv":"P-256","x":"Yw8Qk6LeFVFt3QKbLTT5BLmX4B0wlzKGp-0fkFB2u7c","y":"Emg_lsRKdSvEHr3C4RIDUnPB3Gj-Bm7ul7WqCh0al8I"},
    {"kty":"EC","use":"sig","alg":"ES256","kid":"zCq-U_Jeta9tcgxB","crv":"P-256","x":"fSB0s0bCRn1L0K4-Q9swFk4dT6IppDR_NohxVYOtAss","y":"SIrJTlNMpvaIcnF-MLR8fKC86VzvLRCknYe5YkhNk8E"}
  ]
}`

// realFreeIDPToken is the id_token freeidp issued on 2026-12-22 through the real authorization-code
// flow (iat 1797902903), captured verbatim: header, payload, and the 86-character signature
// segment that decodes to the 64-byte fixed-width r||s form — nothing here re-minted it. It is the
// token F58 was measured on, and the TestVerifySignature row that carries it runs the token through
// the same code path a login does. verifySignature rather than the full Verify is deliberate: the
// claim checks are Verify's own, and the exp below expired within the hour — the table is about the
// signature, which is the half F58 broke. The old code verified it with VerifyASN1 and got false;
// this row is the proof the fixed branch gets true.
const realFreeIDPToken = `eyJhbGciOiJFUzI1NiIsImtpZCI6ImFDUkgwY2RjeWszZks1b1YiLCJ0eXAiOiJKV1QifQ.eyJhdF9oYXNoIjoidUNwdGI2SVBxT0F4UXBBcWdMMzQ4USIsImF1ZCI6ImNtdXgtbWFuYWdlci13ZWIiLCJhdXRoX3RpbWUiOjE3OTc5MDI5MDMsImF6cCI6ImNtdXgtbWFuYWdlci13ZWIiLCJleHAiOjE3OTc5MDY1MDMsImZhbWlseV9uYW1lIjoiZTJlIiwiZ2l2ZW5fbmFtZSI6ImNteHdlYiIsImlhdCI6MTc5NzkwMjkwMywiaXNzIjoiaHR0cHM6Ly8xMC4xMC4xMTEuMTQwIiwibG9jYWxlIjoiZW4iLCJuYW1lIjoiY214d2ViIGUyZSIsInByZWZlcnJlZF91c2VybmFtZSI6ImNteHdlYi1lMmUiLCJzdWIiOiJjbXh3ZWItZTJlIn0.0zuephCsPQq1w__HDW8FZ0nXWPm-5_Tx1Dmpmu5cbOBgjEuRLFjFZ4D8WGvKMNvw0c6LSkQbRb-t2K2WX28xww`
