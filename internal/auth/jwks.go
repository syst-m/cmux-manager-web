package auth

// jwks.go — F-01's M3 half: fetch the issuer's published keys and verify an ID token's signature
// against them.
//
// The audit's F-01 finding was that Verify decoded an ID token and trusted it without ever checking
// its signature, so any correctly shaped string authenticated as whoever its payload claimed. WP27
// shipped the interim — the alg allowlist, the non-empty signature segment, the mandatory iss/exp —
// and its doc comment named the residual in the first person: "the signature is not yet verified
// against the JWKS — M3 adds the key fetch". This file is that key fetch, and it closes the residual:
// a well-formed RS256 token with a garbage signature, which the interim accepted, is now rejected.
//
// It is a separate file so the JWK parsing and the cache policy have one home and oidc.go's Verify
// keeps reading as the plain list of checks it is.
//
// Stdlib only, deliberately. The module has no JWT dependency (and go.mod is another package's this
// wave), and a JWS signature over SHA-256 is a dozen lines of crypto/rsa and crypto/ecdsa once the
// key is parsed — the two algorithms the allowlist admits are the two the standard library verifies.

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// jwksDefaultTTL is how long a fetched JWKS document is trusted. One hour: long enough that a
	// busy server fetches the issuer's keys a handful of times a day, short enough that a key the
	// issuer retires is not trusted forever by a long-lived process.
	jwksDefaultTTL = time.Hour

	// jwksDefaultMinRefresh is the floor on the interval between two JWKS fetches. This is what
	// makes the unknown-kid refresh safe. A kid the cached document does not name has to trigger a
	// refresh — that is how a rotated key starts working without waiting out the TTL — and without a
	// floor a client minting tokens with random kids makes this server issue one HTTPS request to
	// the issuer per token: cheap amplification against the IdP, paid for in login latency. One
	// fetch per minute per process bounds it at a request rate the issuer can ignore.
	jwksDefaultMinRefresh = time.Minute

	// jwksMaxBytes caps how much of a response is read as a JWKS. A real one is small — freeidp
	// publishes eleven EC keys in about 2 KB — so the cap costs nothing and stops an endpoint that
	// answers with an HTML page or a log stream from being buffered without bound.
	jwksMaxBytes = 1 << 20

	// minRSABits is the smallest RSA modulus accepted. A 512-bit RSA key is forgeable in hours on a
	// laptop, and a JWKS entry is attacker-shaped data as far as this code is concerned: the trust
	// anchor is the TLS channel to the issuer, not the key document. 2048 is the current baseline
	// and the size freeidp's own RSA keys are; a smaller published key is refused rather than
	// silently trusted.
	minRSABits = 2048
)

// jwk is one RFC 7517 §5 JSON Web Key: the members needed to turn a published key into a Go public
// key and to name the algorithm it may verify. `use` and `alg` are optional in RFC 7517; freeidp
// publishes both, and a key that omits `alg` gets the algorithm its kty and curve imply.
type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`

	// RSA members (kty "RSA"): the modulus and the public exponent, both base64url big-endian.
	N string `json:"n"`
	E string `json:"e"`

	// EC members (kty "EC"): the curve name and the affine coordinates, fixed-width big-endian.
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// jwkKey is a usable key: the JWS algorithm it verifies and the parsed public key. Keeping the
// algorithm next to the key is what lets Verify refuse a key published for one algorithm being used
// to check a token that names another.
type jwkKey struct {
	alg string
	pub crypto.PublicKey
}

// parseJWK turns one JWK into the public-key type its kty names and the algorithm it verifies. The
// error is per-key and callers skip unusable keys rather than failing a whole document: a JWKS
// carries keys for algorithms this project does not accept (freeidp's discovery document advertises
// EdDSA and PS384 for other endpoints, and an `oct` key is a shared HMAC secret, not a public key),
// and refusing a document over a key no token of ours is signed with would lock every login out.
func parseJWK(k jwk) (jwkKey, error) {
	switch k.Kty {
	case "RSA":
		// RS256 is the only RSA algorithm in the allowlist, so a key published for RS384 or PS256
		// is not a key an RS256 token can be checked with — and it must not become one by accident.
		alg := k.Alg
		if alg == "" {
			alg = "RS256"
		}
		if alg != "RS256" {
			return jwkKey{}, fmt.Errorf("rsa key %q advertises %s; only RS256 is allowlisted", k.Kid, alg)
		}
		n, err := decodeJWTSegment(k.N)
		if err != nil {
			return jwkKey{}, fmt.Errorf("rsa key %q: modulus: %w", k.Kid, err)
		}
		e, err := decodeJWTSegment(k.E)
		if err != nil {
			return jwkKey{}, fmt.Errorf("rsa key %q: exponent: %w", k.Kid, err)
		}
		if len(e) > 8 {
			return jwkKey{}, fmt.Errorf("rsa key %q: exponent is %d bytes, not a uint64", k.Kid, len(e))
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if pub.N.BitLen() < minRSABits {
			return jwkKey{}, fmt.Errorf("rsa key %q: %d-bit modulus is below the %d-bit floor",
				k.Kid, pub.N.BitLen(), minRSABits)
		}
		if pub.E < 3 || pub.E%2 == 0 {
			return jwkKey{}, fmt.Errorf("rsa key %q: public exponent %d is not an odd integer ≥ 3", k.Kid, pub.E)
		}
		return jwkKey{alg: "RS256", pub: pub}, nil

	case "EC":
		// ES256 is by definition P-256 with SHA-256 (RFC 7518 §3.1), and ES256 is the only EC
		// algorithm in the allowlist: a P-384 key signs ES384, which Verify would reject anyway.
		if k.Crv != "P-256" {
			return jwkKey{}, fmt.Errorf("ec key %q: curve %q is not P-256, the only curve ES256 uses", k.Kid, k.Crv)
		}
		alg := k.Alg
		if alg == "" {
			alg = "ES256"
		}
		if alg != "ES256" {
			return jwkKey{}, fmt.Errorf("ec key %q advertises %s; only ES256 is allowlisted", k.Kid, alg)
		}
		xb, err := decodeJWTSegment(k.X)
		if err != nil {
			return jwkKey{}, fmt.Errorf("ec key %q: x: %w", k.Kid, err)
		}
		yb, err := decodeJWTSegment(k.Y)
		if err != nil {
			return jwkKey{}, fmt.Errorf("ec key %q: y: %w", k.Kid, err)
		}
		// P-256 coordinates are fixed-width 32 bytes. A short one is not a leading-zero-stripped
		// encoding quirk to tolerate, it is a malformed key: RFC 7518 §6.2.1.1 requires the padding.
		if len(xb) != 32 || len(yb) != 32 {
			return jwkKey{}, fmt.Errorf("ec key %q: coordinates are %d/%d bytes, want 32/32", k.Kid, len(xb), len(yb))
		}
		// ParseUncompressedPublicKey is the stdlib's decode-from-coordinates entry point, and it is
		// also the on-curve check: it rejects a point that is not on P-256 ("P256 point not on
		// curve"). Building the key struct by hand instead would accept an off-curve point that then
		// verifies signatures a real P-256 key refuses — the invalid-curve attack class, which is
		// exactly what a hand-rolled JWK parser exists to not have.
		point := make([]byte, 0, 65)
		point = append(point, 4)
		point = append(point, xb...)
		point = append(point, yb...)
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
		if err != nil {
			return jwkKey{}, fmt.Errorf("ec key %q: %w", k.Kid, err)
		}
		return jwkKey{alg: "ES256", pub: pub}, nil

	default:
		return jwkKey{}, fmt.Errorf("unsupported kty %q (kid %q)", k.Kty, k.Kid)
	}
}

// jwkSet is a parsed JWKS document: the keys in it that this project can verify with, indexed by
// kid, plus when the document was fetched. The timestamp is the cache's only clock — the TTL and the
// refresh cooldown are both measured from it.
type jwkSet struct {
	fetchedAt time.Time
	keys      map[string]jwkKey
}

// parseJWKS parses a JWKS document body. Keys this project cannot use are skipped (see parseJWK);
// a document with no usable key at all is an error. Caching an empty set would reject every token
// until the TTL expires, and that is the classic symptom of an endpoint answering 200 with something
// that is not a JWKS — so an empty result is refused loudly instead of installed.
func parseJWKS(body []byte, now time.Time) (*jwkSet, error) {
	var doc struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	set := &jwkSet{fetchedAt: now, keys: make(map[string]jwkKey, len(doc.Keys))}
	for _, k := range doc.Keys {
		// A key with no kid can never be selected by a token header, so it is not a key this
		// project can use, whatever else it claims to be.
		if k.Kid == "" {
			continue
		}
		parsed, err := parseJWK(k)
		if err != nil {
			continue
		}
		// kid is unique per RFC 7517 §4.5. A document that repeats one keeps the first entry, so a
		// rotation overlap published as two entries with the same kid is at least deterministic.
		if _, dup := set.keys[k.Kid]; dup {
			continue
		}
		set.keys[k.Kid] = parsed
	}
	if len(set.keys) == 0 {
		return nil, fmt.Errorf("document lists %d keys and none is usable (%d bytes)", len(doc.Keys), len(body))
	}
	return set, nil
}

// jwksCache is an RP's cached key set and the two time bounds that decide when to refetch. It has
// its own mutex: the login-state map and the key cache share no state, and one lock guarding both
// would make every Verify call contend with every /login.
type jwksCache struct {
	mu  sync.Mutex
	set *jwkSet
	ttl time.Duration
	// minRefresh is the floor on the interval between fetches; see jwksDefaultMinRefresh.
	minRefresh time.Duration
	// url is the resolved jwks_uri: the configured JWKSURL, or the one read from the issuer's
	// discovery document. Cached so discovery is one fetch too, not one per verification.
	url string
}

// newJWKSCache returns an empty cache on the default policy. Tests that need a short TTL or cooldown
// build the struct directly — the fields are unexported but package-visible.
func newJWKSCache() *jwksCache {
	return &jwksCache{ttl: jwksDefaultTTL, minRefresh: jwksDefaultMinRefresh}
}

// keyFor resolves the key a token's kid names, for the algorithm its header names, fetching the
// issuer's JWKS when the cache cannot answer it. The three paths through it are the whole policy:
//
//  1. the kid is in a cached document inside its TTL → return it. No HTTP. Every login after the
//     first one lands here, which is why the fetch is a cache miss and not a per-request cost.
//  2. no cached document, or one past its TTL → fetch and answer from the fresh document.
//  3. a cached, in-TTL document that does not name the kid → the key is unknown as of the last
//     fetch. Keys rotate, so this has to trigger a refresh rather than be treated as a forgery
//     forever — and the refresh is rate-limited inside the fetch, which is what stops a flood of
//     unknown-kid tokens becoming a flood of requests to the issuer.
//
// A kid the fresh document does not name is an error, never a fallback: "the signature did not match
// any key we have" and "we have no key by that name" both fail closed.
func (rp *OIDCRP) keyFor(ctx context.Context, kid, alg string) (jwkKey, error) {
	rp.jwks.mu.Lock()
	defer rp.jwks.mu.Unlock()

	if rp.jwks.set != nil && time.Since(rp.jwks.set.fetchedAt) <= rp.jwks.ttl {
		if k, ok := rp.jwks.set.keys[kid]; ok {
			if k.alg != alg {
				return jwkKey{}, fmt.Errorf("auth: oidc: id_token kid %q is a %s key, cannot verify alg %q", kid, k.alg, alg)
			}
			return k, nil
		}
	}
	if err := rp.refreshJWKSLocked(ctx); err != nil {
		return jwkKey{}, err
	}
	k, ok := rp.jwks.set.keys[kid]
	if !ok {
		return jwkKey{}, fmt.Errorf("auth: oidc: id_token kid %q is not in the issuer's JWKS at %s", kid, rp.jwks.url)
	}
	if k.alg != alg {
		return jwkKey{}, fmt.Errorf("auth: oidc: id_token kid %q is a %s key, cannot verify alg %q", kid, k.alg, alg)
	}
	return k, nil
}

// refreshJWKSLocked fetches and installs the issuer's JWKS. Callers hold rp.jwks.mu.
func (rp *OIDCRP) refreshJWKSLocked(ctx context.Context) error {
	// The cooldown, in the one place every fetch trigger passes through: a set past its TTL and an
	// unknown kid both end up here, and rate-limiting the callers instead would leave a future
	// trigger unbounded.
	if rp.jwks.set != nil && time.Since(rp.jwks.set.fetchedAt) < rp.jwks.minRefresh {
		return fmt.Errorf("auth: oidc: JWKS refresh rate-limited (fetched %s ago, minimum interval %s)",
			time.Since(rp.jwks.set.fetchedAt).Truncate(time.Second), rp.jwks.minRefresh)
	}
	u, err := rp.jwksURLLocked(ctx)
	if err != nil {
		return err
	}
	body, err := rp.getJSON(ctx, u)
	if err != nil {
		return err
	}
	set, err := parseJWKS(body, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("auth: oidc: JWKS from %s: %w", u, err)
	}
	rp.jwks.set = set
	return nil
}

// jwksURLLocked resolves the JWKS endpoint: the configured JWKSURL if the deploy set one, otherwise
// the `jwks_uri` of the issuer's RFC 8414 §3 discovery document, cached once read. The fallback
// matters because OIDCConfig.Validate does not require JWKSURL — a deploy that sets only --oidc-issuer
// and --oidc-client-id still has to find the keys, and freeidp publishes the document at the
// well-known path (verified: its jwks_uri is the same URL DefaultOIDCConfig hardcodes).
func (rp *OIDCRP) jwksURLLocked(ctx context.Context) (string, error) {
	if rp.cfg.JWKSURL != "" {
		rp.jwks.url = rp.cfg.JWKSURL
		return rp.cfg.JWKSURL, nil
	}
	if rp.jwks.url != "" {
		return rp.jwks.url, nil
	}
	if rp.cfg.Issuer == "" {
		return "", fmt.Errorf("auth: oidc: no jwks_uri configured and no issuer to discover it from")
	}
	docURL := strings.TrimSuffix(rp.cfg.Issuer, "/") + "/.well-known/openid-configuration"
	body, err := rp.getJSON(ctx, docURL)
	if err != nil {
		return "", err
	}
	var doc struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", fmt.Errorf("auth: oidc: parse discovery document at %s: %w", docURL, err)
	}
	if doc.JWKSURI == "" {
		return "", fmt.Errorf("auth: oidc: discovery document at %s has no jwks_uri", docURL)
	}
	rp.jwks.url = doc.JWKSURI
	return doc.JWKSURI, nil
}

// getJSON GETs a URL with the RP's own HTTP client and returns the capped body. Using rp.client and
// not http.DefaultClient is the point: that client carries the CA pin from --oidc-ca (F-05), so the
// JWKS and the discovery document are fetched over the same trust anchor as the token exchange
// rather than over the system root pool, which for a self-signed freeidp would fail every fetch.
func (rp *OIDCRP) getJSON(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("auth: oidc: build request for %s: %w", u, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := rp.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("auth: oidc: GET %s: %w", u, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auth: oidc: GET %s: unexpected status %d", u, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes))
	if err != nil {
		return nil, fmt.Errorf("auth: oidc: read %s: %w", u, err)
	}
	return body, nil
}

// verifySignature checks the JWS signature over the token's signing input with the key the header's
// kid names. This is the check the F-01 interim could not make: before it, any correctly shaped
// token passed, so anyone who could put a string in front of the server was authenticated as whoever
// the payload claimed — which is also the half of F-02 that let a forged `groups` claim buy admin.
//
// The signing input is the literal `header.payload` byte string, not the decoded JSON re-encoded:
// re-serialising changes the bytes and every real signature stops matching.
func (rp *OIDCRP) verifySignature(ctx context.Context, hdr jwtHeader, token string) error {
	if hdr.Kid == "" {
		return fmt.Errorf("auth: oidc: id_token header has no kid, so no JWKS key can be selected to verify it")
	}
	key, err := rp.keyFor(ctx, hdr.Kid, hdr.Alg)
	if err != nil {
		return err
	}
	i := strings.LastIndex(token, ".")
	signing, sigSeg := token[:i], token[i+1:]
	sig, err := decodeJWTSegment(sigSeg)
	if err != nil {
		return fmt.Errorf("auth: oidc: decode id_token signature: %w", err)
	}
	sum := sha256.Sum256([]byte(signing))
	switch hdr.Alg {
	case "RS256":
		rsaKey, ok := key.pub.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("auth: oidc: kid %q is a %s key, cannot verify RS256", hdr.Kid, key.alg)
		}
		if err := rsa.VerifyPKCS1v15(rsaKey, crypto.SHA256, sum[:], sig); err != nil {
			return fmt.Errorf("auth: oidc: id_token signature does not verify (RS256, kid %q): %w", hdr.Kid, err)
		}
	case "ES256":
		ecKey, ok := key.pub.(*ecdsa.PublicKey)
		if !ok {
			return fmt.Errorf("auth: oidc: kid %q is a %s key, cannot verify ES256", hdr.Kid, key.alg)
		}
		// F58, the encoding the branch verified in. It called ecdsa.VerifyASN1, which parses the
		// DER SEQUENCE{r,s} Go's ASN.1 helpers produce — and the comment here cited §3.4 for it.
		// §3.4 is RSASSA-PKCS1-v1_5, the RSA section; the rule for JWS ES256 lives in §4.1.4, and it
		// says the signature is the base64url of the fixed-width r||s concatenation — 64 bytes for
		// the P-256 every JWKS here publishes — and is emphatically not DER. That is why the branch
		// rejected every token a conformant issuer signed, the app included: no real id_token had
		// ever verified against it.
		//
		// The strict reading of §4.1.4, deliberately: exactly 2 × 32 bytes, no DER fallback. A
		// tolerant verifier — raw first, DER on a length miss — cannot tell a conformant peer from a
		// broken one, which is how F58 survived as long as it did: this app's only ES256 peers were
		// itself and a fixture suite minting the wrong form. freeidp emits the raw form; every
		// conformant issuer does. The DER case keeps its own error so the rejection stays legible
		// instead of masquerading as a bad signature — a wrong-length segment and a does-not-verify
		// signature are different failures, and the whole evidence base of F58 was that this code
		// could not tell them apart.
		if len(sig) != 64 {
			return fmt.Errorf(
				"auth: oidc: id_token signature is %d bytes, want the 64-byte fixed-width r||s form RFC 7518 §4.1.4 requires",
				len(sig))
		}
		if !ecdsa.Verify(ecKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			return fmt.Errorf("auth: oidc: id_token signature does not verify (ES256, kid %q)", hdr.Kid)
		}
	default:
		// Unreachable through Verify, whose allowlist runs first; it exists so this function cannot
		// be handed an algorithm by a future caller and silently return "verified".
		return fmt.Errorf("auth: oidc: id_token alg %q is not verifiable", hdr.Alg)
	}
	return nil
}
