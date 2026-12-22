// File f01_test.go holds the proof for finding F-01, split out from harness_test.go so
// that fixing F-01 can update this proof without moving every other finding's proof with
// it. The shared helpers it uses (jwt, do, mustRouter, adminToken, ns) stay in
// harness_test.go and remain package-visible.
package proofs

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
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// The kids the proof publishes its own keys under. The RSA one is the kid the pre-WP30 proof
// already used ("key-1"), so the header fixtures read the same as they did before; the EC one is
// new because the ES256 rows need a key whose algorithm is ES256, and a kid names exactly one
// algorithm.
const (
	f01RSAKid = "key-1"
	f01ECKid  = "key-2"
)

// TestF01_OIDCIdTokenSignatureNotVerified proves what auth.OIDCRP.Verify enforces. At the audit it
// proved the pre-remediation shape: no signature check at all, and each claim check conditional on
// the claim being present — a token that omitted a claim skipped the matching check instead of
// failing it.
//
// WP27's interim fix flipped the proof to assert the fixed behaviour: `alg` must be RS256 or ES256
// (the HS256/none downgrade pair is rejected), `iss`/`exp`/`sub` are mandatory claims, and an empty
// signature segment is rejected outright. One row stayed accepted and named itself as the residual:
// the RS256 baseline under the garbage signature "Z2FyYmFnZQ", because the signature was not yet
// checked against the JWKS.
//
// WP30 closed that residual (internal/auth/jwks.go) and the proof moved with it. The garbage
// signature is now a rejected row — same header, same payload, and the only thing that changed is
// that the signature has to be the issuer's. So the accepted baseline row carries a real signature
// now, and every interim row keeps failing for its own reason: each is signed over its own payload,
// so a row that omits `iss` fails the `iss` check and not the signature check. The rows added with
// the fix are the ES256 pair (the algorithm freeidp actually signs with today) and an `alg`/key
// mismatch in the table, plus the unknown-`kid` case beside it — the other half of "an unverifiable
// token is an error, not a fallback".
//
// WP77 closed F58 and the proof moved once more, by the file's own charter above ("fixing F-01 can
// update this proof"): the ES256 rows' signer was minting DER SEQUENCE{r,s} signatures — the same
// encoding mismatch internal/auth/jwks_test.go's ecSigner carried — so the pair's "valid signature"
// row was a token no IdP issues and it agreed with a verifier that could not verify one. The signer
// now emits the RFC 7518 §4.1.4 fixed-width r||s form freeidp actually sends, and the garbage
// row's assertion moved to the wrong-length error the strict branch names for it.
//
// The proof needs key material the RP can find. internal/auth's test keys are package-private, so
// this file generates its own RSA and EC pair, publishes them as a JWKS over a local HTTP server,
// and sets that server's URL as the RP's jwks_uri — which also keeps the proof off the network: with
// the real issuer as the jwks_uri, every Verify here would be an HTTPS call to 10.10.111.140 and the
// suite would fail on a machine with no route to the pod.
func TestF01_OIDCIdTokenSignatureNotVerified(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()
	hdrNone := map[string]any{"alg": "none", "typ": "JWT"}
	hdrRS256 := map[string]any{"alg": "RS256", "typ": "JWT", "kid": f01RSAKid}
	hdrES256 := map[string]any{"alg": "ES256", "typ": "JWT", "kid": f01ECKid}
	good := map[string]any{
		"iss": "https://10.10.111.140", "aud": "cmux-manager-web", "sub": "u-1",
		"email": "u@example", "name": "U", "groups": []string{"freeidp.admin"}, "exp": future,
	}
	with := func(kv map[string]any) map[string]any {
		m := map[string]any{}
		for k, v := range good {
			m[k] = v
		}
		for k, v := range kv {
			m[k] = v
		}
		return m
	}
	without := func(keys ...string) map[string]any {
		m := map[string]any{}
		for k, v := range good {
			skip := false
			for _, k2 := range keys {
				if k == k2 {
					skip = true
				}
			}
			if !skip {
				m[k] = v
			}
		}
		return m
	}
	jwksURL := f01JWKSServer(t)
	rp, err := auth.NewOIDCRP(auth.OIDCConfig{
		Issuer: "https://10.10.111.140", ClientID: "cmux-manager-web",
		AuthorizationURL: "https://10.10.111.140/authorize", TokenURL: "https://10.10.111.140/token",
		JWKSURL: jwksURL,
	})
	if err != nil {
		t.Fatalf("auth.NewOIDCRP: %v", err)
	}
	// A second RP, identical but with a cache that has never fetched. The unknown-kid row needs it:
	// once the table's RP has a document, an unknown kid inside the refresh cooldown is answered
	// with the rate-limit error (which is also a rejection, and internal/auth/jwks_test.go proves
	// it), not with the "not in the issuer's JWKS" message this row is about.
	freshRP, err := auth.NewOIDCRP(auth.OIDCConfig{
		Issuer: "https://10.10.111.140", ClientID: "cmux-manager-web",
		AuthorizationURL: "https://10.10.111.140/authorize", TokenURL: "https://10.10.111.140/token",
		JWKSURL: jwksURL,
	})
	if err != nil {
		t.Fatalf("auth.NewOIDCRP: %v", err)
	}

	cases := []struct {
		name string
		tok  string
		// wantErr is a substring the rejection must mention, so each row proves it failed for its
		// own check and not for some earlier one. Empty means the token must verify.
		wantErr string
	}{
		// The baseline, now signed: this is the header/payload pair the interim accepted on shape
		// alone, and with the JWKS in place it is accepted because the signature is the issuer's.
		{"RS256 header, valid signature", signRS256(t, hdrRS256, good), ""},
		// The documented residual, closed: the identical header and payload under the garbage
		// signature "Z2FyYmFnZQ" the interim accepted. This is the row WP30 flips to rejected.
		{"RS256 header, garbage signature", jwt(t, hdrRS256, good, "Z2FyYmFnZQ"),
			`auth: oidc: id_token signature does not verify (RS256, kid "key-1")`},
		// WP27/F-01: the downgrade pair flips to rejected. The empty signature is caught while the
		// token is parsed, before the allowlist is read, so the row the audit named for "alg: none"
		// now fails on its signature — and the row after it is the one that proves the allowlist
		// itself refuses the algorithm.
		{"alg:none, empty signature", jwt(t, hdrNone, good, ""),
			"auth: oidc: id_token carries an empty signature"},
		{"alg:none with a non-empty signature segment", jwt(t, hdrNone, good, "AAAA"),
			`auth: oidc: id_token alg "none" is not in the allowlist [RS256 ES256]`},
		{"alg:HS256 header, garbage signature",
			jwt(t, map[string]any{"alg": "HS256", "typ": "JWT"}, good, "AAAA"),
			`auth: oidc: id_token alg "HS256" is not in the allowlist [RS256 ES256]`},
		// WP27/F-01: iss/exp/sub are mandatory — omitting a claim fails it. Each is signed over the
		// modified payload, so the signature check passes and the claim check is what rejects it.
		{"iss omitted → rejected (mandatory claim)", signRS256(t, hdrRS256, without("iss")),
			"auth: oidc: id_token has no iss claim"},
		{"exp omitted → rejected (mandatory claim)", signRS256(t, hdrRS256, without("exp")),
			"auth: oidc: id_token has no exp claim"},
		{"aud omitted → rejected (checked whenever client_id is configured)",
			signRS256(t, hdrRS256, without("aud")),
			`auth: oidc: audience [] does not include client_id "cmux-manager-web"`},
		// The checks that do run when the claim is present.
		{"exp in the past → rejected", signRS256(t, hdrRS256, with(map[string]any{"exp": past})),
			"auth: oidc: id_token expired"},
		{"wrong iss → rejected",
			signRS256(t, hdrRS256, with(map[string]any{"iss": "https://other.idp"})),
			`auth: oidc: issuer "https://other.idp" does not match configured "https://10.10.111.140"`},
		{"wrong aud → rejected",
			signRS256(t, hdrRS256, with(map[string]any{"aud": "some-other-client"})),
			`auth: oidc: audience [some-other-client] does not include client_id "cmux-manager-web"`},
		{"empty sub → rejected", signRS256(t, hdrRS256, with(map[string]any{"sub": ""})),
			"auth: oidc: id_token has no sub claim"},
		// WP30/F-01: the ES256 pair. freeidp publishes only EC/P-256 keys today, so every real
		// token this server verifies arrives over this path — leaving it unproven while RS256 was
		// the only signed row would have proved the half that matters least.
		{"ES256 header, valid signature", signES256(t, hdrES256, good), ""},
		// Three bytes: neither the 64-byte r||s form nor valid DER, so the F58 length check names
		// it before any crypto runs — the message moved here in WP77, when the branch stopped
		// accepting the DER form and the row it used to answer with ("does not verify") went to
		// the 64-byte-garbage case this file no longer needs to carry.
		{"ES256 header, garbage signature", jwt(t, hdrES256, good, "Zm9v"),
			`auth: oidc: id_token signature is 3 bytes, want the 64-byte fixed-width r||s form RFC 7518 §4.1.4 requires`},
		// The key the kid names must be the key for the algorithm the header names: an RS256 header
		// pointing at the EC key is not verifiable, whatever its signature bytes are.
		{"RS256 header naming the ES256 key → rejected",
			jwt(t, map[string]any{"alg": "RS256", "typ": "JWT", "kid": f01ECKid}, good, "Z2FyYmFnZQ"),
			`auth: oidc: id_token kid "key-2" is a ES256 key, cannot verify alg "RS256"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claims, err := rp.Verify(context.Background(), tc.tok)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("want Verify(%s) to fail, got claims %+v", tc.name, claims)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Verify error = %q, want it to mention %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if claims.Subject != "u-1" {
				t.Fatalf("sub = %q, want u-1", claims.Subject)
			}
			if auth.RoleFromGroups(claims.Groups) != auth.RoleAdmin {
				t.Fatalf("groups %v → role %q, want admin", claims.Groups, auth.RoleFromGroups(claims.Groups))
			}
		})
	}

	// The structural row, kept as its own sub-test because jwt() always emits three segments and a
	// two-segment string cannot be built with it.
	t.Run("two segments → rejected", func(t *testing.T) {
		hb := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
		pb := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"u"}`))
		if _, err := rp.Verify(context.Background(), hb+"."+pb); err == nil {
			t.Fatal("want a 2-segment token to be rejected")
		}
	})

	// The other half of the M3 policy: a kid the JWKS does not name is an error, not a fallback.
	// It runs against freshRP rather than the table's rp — an RP that already holds a document
	// answers an unknown kid inside the refresh cooldown with the rate-limit error, and this row is
	// about the key lookup. internal/auth/jwks_test.go owns the cooldown message.
	t.Run("unknown kid → rejected", func(t *testing.T) {
		tok := jwt(t, map[string]any{"alg": "RS256", "typ": "JWT", "kid": "key-never-published"}, good, "Z2FyYmFnZQ")
		_, err := freshRP.Verify(context.Background(), tok)
		if err == nil {
			t.Fatal("want a token whose kid is not in the issuer's JWKS to be rejected")
		}
		if !strings.Contains(err.Error(), `id_token kid "key-never-published" is not in the issuer's JWKS`) {
			t.Fatalf("Verify error = %q, want it to name the kid as not in the JWKS", err)
		}
	})

	// The audience check stays gated on the *config* after the fix: with ClientID empty, a token
	// issued for a different client validates. That gate is deliberate — a deploy that never
	// consults OIDC (auth.go builds NewOIDCRP(cfg.OIDC) for every mode) must not fail construction
	// or verification over a partial oidc block — and this sub-test pins that it survived F-01.
	t.Run("empty ClientID in config → any audience accepted", func(t *testing.T) {
		other, err := auth.NewOIDCRP(auth.OIDCConfig{Issuer: "https://10.10.111.140", JWKSURL: jwksURL})
		if err != nil {
			t.Fatalf("auth.NewOIDCRP: %v", err)
		}
		tok := signRS256(t, hdrRS256, map[string]any{
			"iss": "https://10.10.111.140", "aud": "a-different-client", "sub": "u-2",
			"exp": future,
		})
		if _, err := other.Verify(context.Background(), tok); err != nil {
			t.Fatalf("Verify with empty ClientID: %v", err)
		}
	})

	// The four-group vocabulary the role mapping accepts, so a forged groups claim is the privilege
	// lever once the token is unsigned.
	t.Run("groups→role mapping", func(t *testing.T) {
		for _, g := range []string{"freeidp.admin", "admin", "FREEIDP.Admin"} {
			if got := auth.RoleFromGroups([]string{g}); got != auth.RoleAdmin {
				t.Errorf("RoleFromGroups([%q]) = %q, want admin", g, got)
			}
		}
		if got := auth.RoleFromGroups([]string{"dev", "everyone"}); got != auth.RoleReadOnly {
			t.Errorf("RoleFromGroups([dev everyone]) = %q, want read-only", got)
		}
	})
}

// The F-02 proof — TestF02_OpenRedirectAndAdminSessionFromUnsignedToken — lives in
// harness_test.go with the rest of the HTTP-surface findings; it was split out of this file's
// neighbour comment during the 8ae17c2 split and its full doc comment travels with the test.

// ————————————————————————— this proof's key material —————————————————————————
//
// The table needs tokens Verify accepts, which means tokens signed by a key the RP's JWKS publishes.
// internal/auth's fixtures (internal/auth/jwks_test.go) are package-private, so the proof generates
// its own pair. The RSA key is generated once per test binary and memoised — a 2048-bit key takes
// ~100 ms and every other proof in this package that needs a signed token goes through the same two
// keys.

var (
	f01KeysOnce sync.Once
	f01RSAKey   *rsa.PrivateKey
	f01ECKey    *ecdsa.PrivateKey
)

func f01Keys(t *testing.T) (*rsa.PrivateKey, *ecdsa.PrivateKey) {
	t.Helper()
	f01KeysOnce.Do(func() {
		rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatalf("rsa.GenerateKey: %v", err)
		}
		ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatalf("ecdsa.GenerateKey: %v", err)
		}
		f01RSAKey, f01ECKey = rsaKey, ecKey
	})
	return f01RSAKey, f01ECKey
}

// f01JWK is one published key. The members a kty does not use are omitted rather than empty, so the
// document is what a real issuer would publish.
type f01JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	N   string `json:"n,omitempty"`
	E   string `json:"e,omitempty"`
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
}

// f01JWKSServer publishes the proof's keys as a JWKS over a local HTTP server and returns the URL
// the RP is configured with. The URL carries the path: a jwks_uri is a full URL, and the origin
// alone would hit "/" and get a 404.
func f01JWKSServer(t *testing.T) string {
	t.Helper()
	rsaKey, ecKey := f01Keys(t)
	b64 := base64.RawURLEncoding.EncodeToString
	x, y := make([]byte, 32), make([]byte, 32)
	ecKey.X.FillBytes(x)
	ecKey.Y.FillBytes(y)
	doc := struct {
		Keys []f01JWK `json:"keys"`
	}{Keys: []f01JWK{
		{
			Kty: "RSA", Kid: f01RSAKid, Use: "sig", Alg: "RS256",
			N: b64(rsaKey.N.Bytes()), E: bigBytes(int64(rsaKey.E)),
		},
		{
			Kty: "EC", Kid: f01ECKid, Use: "sig", Alg: "ES256", Crv: "P-256",
			X: b64(x), Y: b64(y),
		},
	}}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal JWKS: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jwks.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/jwks.json"
}

// bigBytes encodes a public exponent, which is an int on rsa.PublicKey and not a *big.Int.
func bigBytes(e int64) string {
	return base64.RawURLEncoding.EncodeToString(big.NewInt(e).Bytes())
}

// signJWT returns the token jwt() would build for header/claims, with sign producing the signature
// over the exact bytes jwt() emits. The signing input has to be byte-identical to what the verifier
// re-reads from the token — the literal "header.payload" — so the helper derives it from the same
// encoding jwt() uses instead of re-serialising the JSON (which changes the bytes and breaks every
// real signature).
func signJWT(t *testing.T, header, claims map[string]any, sign func([]byte) []byte) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	sum := sha256.Sum256([]byte(b64(hb) + "." + b64(cb)))
	return jwt(t, header, claims, b64(sign(sum[:])))
}

// rsaSigner/ecSigner bind a key to the SHA-256 sign operation the algorithm names, so the table
// reads as signRS256/signES256 rather than as a crypto call at every row.
func rsaSigner(t *testing.T, key *rsa.PrivateKey) func([]byte) []byte {
	t.Helper()
	return func(sum []byte) []byte {
		t.Helper()
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum)
		if err != nil {
			t.Fatalf("rsa.SignPKCS1v15: %v", err)
		}
		return sig
	}
}

// ecSigner signs the way a conformant issuer does: RFC 7518 §4.1.4 fixes a JWS ES256 signature as
// the fixed-width 32||32 r||s concatenation. Before WP77 it minted its token with ecdsa.SignASN1
// — DER, the encoding the pre-fix verifier in internal/auth/jwks.go demanded and no IdP emits — so
// the proof's "valid signature" row and the verifier behind it shared the defect and agreed. This
// is the same fix internal/auth/jwks_test.go's ecSigner got in the same wave.
func ecSigner(t *testing.T, key *ecdsa.PrivateKey) func([]byte) []byte {
	t.Helper()
	return func(sum []byte) []byte {
		t.Helper()
		r, s, err := ecdsa.Sign(rand.Reader, key, sum)
		if err != nil {
			t.Fatalf("ecdsa.Sign: %v", err)
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return sig
	}
}

func signRS256(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	rsaKey, _ := f01Keys(t)
	return signJWT(t, header, claims, rsaSigner(t, rsaKey))
}

func signES256(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	_, ecKey := f01Keys(t)
	return signJWT(t, header, claims, ecSigner(t, ecKey))
}
