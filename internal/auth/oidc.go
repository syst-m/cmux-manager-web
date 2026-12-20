package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// OIDCConfig is the relying-party configuration api.md §2.2 describes: the freeidp endpoints, the
// client id from --oidc-client-id, the client secret the two `client_secret_*` keys name, and the CA
// bundle from --oidc-ca.
//
// The issuer is the IP form `https://10.10.111.140` and not the in-cluster DNS name — freeidp signs
// with the IP issuer, so validating `iss` against a name it never signs with fails every login. The
// CA bundle is the entire trust anchor (self-signed cert), which is why the client builds a pool from
// the file instead of setting InsecureSkipVerify: skipping verification makes the issuer check
// decorative.
type OIDCConfig struct {
	Issuer           string
	AuthorizationURL string
	TokenURL         string
	UserInfoURL      string
	JWKSURL          string
	// ClientID is --oidc-client-id. api.md §2.2: "The client_id is config, not code" — registered
	// via the oauthclients.freeidp.io CRD (preferred, reviewable in git) or RFC 7591 dynamic
	// registration as the fallback.
	ClientID string
	// ClientSecret is the confidential-client credential for the token endpoint: RFC 6749 §2.3.1's
	// client password, presented as HTTP Basic auth. It is empty for a public client — the row
	// freeidp's oauthclients.freeidp.io registry holds for cmux-manager-web today — and cmd/cmxweb
	// fills it from `auth.oidc.client_secret_file` / `client_secret_env`, the two keys the deploy
	// manifest has been carrying (and the Deployment mounting at /etc/cmxweb/auth/oidc-client-secret)
	// since the manifest was written while nothing here read them.
	//
	// Exchange sends it *iff it is non-empty*, and that condition is the whole design rather than a
	// detail. freeidp's token endpoint rejects a `none` client that presents a secret and rejects a
	// `confidential` client that presents none (internal/oidc/endpoints.go:2591-2597 and its mirror at
	// :2640), so the two states that authenticate are (row `none`, sends nothing) and (row
	// `confidential`, sends the secret) — and every unconditional choice is correct in exactly one of
	// them. Sending one exactly when one is configured is correct in both, permanently, which is what
	// lets freeidp flip its row to `confidential` without a coordinated release.
	ClientSecret string
	// CABundle is --oidc-ca: a mounted PEM bundle, not a boolean.
	CABundle string
	// RedirectURL is the absolute callback URL registered with the IdP; defaults to
	// <public origin>/login/callback when the deploy knows its own hostname.
	RedirectURL string
	// Scopes is the set freeidp advertises: openid profile email offline_access freeidp.admin
	// freeidp.register.
	Scopes []string
}

// DefaultOIDCConfig is the verified freeidp endpoint set from api.md §2.2, for a deploy that only
// sets --oidc-client-id and --oidc-ca.
func DefaultOIDCConfig() OIDCConfig {
	return OIDCConfig{
		Issuer:           "https://10.10.111.140",
		AuthorizationURL: "https://10.10.111.140/authorize",
		TokenURL:         "https://10.10.111.140/token",
		UserInfoURL:      "https://10.10.111.140/userinfo",
		JWKSURL:          "https://10.10.111.140/.well-known/jwks.json",
		Scopes: []string{
			"openid", "profile", "email", "offline_access", "freeidp.admin", "freeidp.register",
		},
	}
}

// Validate rejects the two configurations that produce a login that can never complete: no client id
// in a mode that needs one, and an issuer that is not absolute.
func (c OIDCConfig) Validate() error {
	if strings.TrimSpace(c.ClientID) == "" {
		return fmt.Errorf("auth: oidc: client_id is required (--oidc-client-id, api.md §2.2)")
	}
	if u, err := url.Parse(c.Issuer); err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("auth: oidc: issuer %q is not an absolute URL", c.Issuer)
	}
	if c.AuthorizationURL == "" || c.TokenURL == "" {
		return fmt.Errorf("auth: oidc: authorization and token URLs are required")
	}
	return nil
}

// oidcConfigured reports whether any part of the OIDC config was supplied. New uses it to gate
// Validate: the check must fire when a deployment actually configured OIDC (WP19 finding 2), not
// when a caller built auth.Config with a zero OIDCConfig and no mode that consults it — cmd/cmxweb's
// own path always fills the default endpoint set, so a zero config only arises from direct
// auth.Config construction, and Validate would reject every --auth=local-only deploy that never
// set an --oidc-* flag.
func oidcConfigured(c OIDCConfig) bool {
	return c.Issuer != "" || c.AuthorizationURL != "" || c.TokenURL != "" ||
		c.UserInfoURL != "" || c.JWKSURL != "" || c.ClientID != "" || c.ClientSecret != "" ||
		c.CABundle != "" || c.RedirectURL != "" || len(c.Scopes) > 0
}

// OIDCRP is the authorization-code-with-PKCE relying party. The SPA is a public client: no client
// secret exists in the browser and the token exchange is server-side, so the browser holds only the
// session cookie (api.md §2.2).
//
// That leaves the RP's own credential at the token endpoint as a separate question, and PKCE does not
// answer it — it is answered by OIDCConfig.ClientSecret, which the deploy fills from the two
// `client_secret_*` config keys and Exchange presents only when one is set.
//
// The PKCE pair, the authorize URL, the state store, the token exchange and the ID-token
// verification are all implemented. The M2/M3 split that used to be documented here — "Verify decodes
// the ID token's claims without JWKS signature validation, which M3 adds" — is closed: the interim
// shipped in WP27 and the JWKS fetch and signature check (jwks.go) in WP30, so the only F-01
// residual left is nothing.
type OIDCRP struct {
	cfg    OIDCConfig
	client *http.Client

	mu     sync.Mutex
	states map[string]*LoginState
	// stateTTL bounds how long a /login → /login/callback round-trip may take.
	stateTTL time.Duration

	// jwks is the cached issuer key set Verify verifies signatures against (F-01's M3 half). Its own
	// mutex and its own policy — see jwksCache.
	jwks *jwksCache
}

// LoginState is a pending authorization redirect: the code_verifier that must accompany the code at
// the token endpoint, plus the URL to return the browser to once the session exists.
type LoginState struct {
	State        string
	CodeVerifier string
	ReturnTo     string
	CreatedAt    time.Time
}

// NewOIDCRP builds the RP. A config with no CA bundle falls back to the system pool rather than
// skipping verification; an unreadable bundle is a construction error surfaced by the return value,
// not a silently weakened client (the audit's F-05: the error existed and was discarded, so a
// configured-but-unreadable pin fell back to the system root pool indistinguishably from no pin
// at all).
func NewOIDCRP(cfg OIDCConfig) (*OIDCRP, error) {
	rp := &OIDCRP{
		cfg:      cfg,
		client:   &http.Client{Timeout: 15 * time.Second},
		states:   map[string]*LoginState{},
		stateTTL: 5 * time.Minute,
		jwks:     newJWKSCache(),
	}
	if cfg.CABundle != "" {
		pool, err := caPool(cfg.CABundle)
		if err != nil {
			return nil, fmt.Errorf("auth: oidc: building relying party: %w", err)
		}
		if pool != nil {
			tlsCfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
			rp.client.Transport = &http.Transport{TLSClientConfig: tlsCfg, ForceAttemptHTTP2: true}
		}
	}
	return rp, nil
}

// caPool loads the mounted bundle named by --oidc-ca. Exported behaviour: an empty path yields
// (nil, nil) so callers can treat "no bundle" as "use the default client".
func caPool(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("auth: oidc: read CA bundle: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("auth: oidc: CA bundle %q contains no certificates", path)
	}
	return pool, nil
}

// Config returns the RP's configuration.
func (rp *OIDCRP) Config() OIDCConfig { return rp.cfg }

// Client exposes the configured HTTP client so the token exchange, the userinfo calls and the JWKS
// fetch all reuse the CA pin instead of building a default client that would ignore it.
func (rp *OIDCRP) Client() *http.Client { return rp.client }

// NewPKCE generates an RFC 7636 code_verifier and its S256 code_challenge: 32 random bytes,
// base64url without padding, and the base64url SHA-256 of that string.
func NewPKCE() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// AuthorizeURL builds the /authorize redirect for a state and challenge. response_type is `code`
// because that is the only value freeidp advertises (api.md §2.2), and code_challenge_method is
// S256 — `plain` would send the verifier in the clear, which is the thing PKCE exists to avoid.
func (rp *OIDCRP) AuthorizeURL(state, challenge string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", rp.cfg.ClientID)
	q.Set("redirect_uri", rp.redirectURL())
	q.Set("scope", strings.Join(rp.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	base := rp.cfg.AuthorizationURL
	if base == "" {
		base = rp.cfg.Issuer + "/authorize"
	}
	return base + "?" + q.Encode()
}

func (rp *OIDCRP) redirectURL() string {
	if rp.cfg.RedirectURL != "" {
		return rp.cfg.RedirectURL
	}
	return "/login/callback"
}

// BeginLogin mints the state and verifier for a gated-path redirect and remembers them for the
// callback. It is the server side of api.md §2.2's "server generates state + code_verifier →
// /authorize", and returns the absolute URL the handler 302s to.
func (rp *OIDCRP) BeginLogin(returnTo string) (loginURL string, err error) {
	verifier, challenge, err := NewPKCE()
	if err != nil {
		return "", err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	state := base64.RawURLEncoding.EncodeToString(b)
	rp.mu.Lock()
	rp.pruneLocked()
	rp.states[state] = &LoginState{
		State: state, CodeVerifier: verifier, ReturnTo: returnTo, CreatedAt: time.Now().UTC(),
	}
	rp.mu.Unlock()
	return rp.AuthorizeURL(state, challenge), nil
}

// TakeState consumes a pending state (single-use: a replayed callback must not exchange twice).
func (rp *OIDCRP) TakeState(state string) (LoginState, bool) {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	st, ok := rp.states[state]
	if !ok {
		return LoginState{}, false
	}
	delete(rp.states, state)
	if time.Since(st.CreatedAt) > rp.stateTTL {
		return LoginState{}, false
	}
	return *st, true
}

func (rp *OIDCRP) pruneLocked() {
	for k, v := range rp.states {
		if time.Since(v.CreatedAt) > rp.stateTTL {
			delete(rp.states, k)
		}
	}
}

// TokenResponse is the /token body (RFC 6749 §5.1). id_token is present because the openid scope was
// requested; access_token is what the userinfo call uses.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
}

// Claims is the subset of ID-token claims this project acts on. `aud` is a string-or-array per
// RFC 7519 §4.1.3; the Audience type carries both spellings through encoding/json (WP19 finding 1).
type Claims struct {
	Subject   string   `json:"sub"`
	Issuer    string   `json:"iss"`
	Audience  Audience `json:"aud"`
	Email     string   `json:"email"`
	Name      string   `json:"name"`
	Groups    []string `json:"groups"`
	ExpiresAt int64    `json:"exp"`
	Raw       map[string]any
}

// Audience is a JWT audience claim. RFC 7519 §4.1.3 allows either a single string or an array of
// strings, and a bare []string field decodes only the second: `json.Unmarshal` of a string aud
// fails the whole decode with "cannot unmarshal string into Go struct field Claims.aud of type
// []string" before any post-hoc normalisation can run. The custom unmarshaler makes the type
// accept both spellings at the source — string→one element, array→decode, null/absent→nil.
type Audience []string

// UnmarshalJSON accepts both RFC 7519 §4.1.3 spellings: a bare string becomes a one-element
// audience (empty decodes to nil, as an empty string names no audience), and an array decodes
// directly.
func (a *Audience) UnmarshalJSON(b []byte) error {
	var single string
	if err := json.Unmarshal(b, &single); err == nil {
		// An empty string names no audience; nil matches "absent", so contains never sees it.
		if single != "" {
			*a = Audience{single}
		} else {
			*a = nil
		}
		return nil
	}
	var list []string
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	*a = Audience(list)
	return nil
}

// Exchange posts the authorization code with its verifier to the token endpoint (RFC 7636 §4.5).
//
// Client authentication rides on the request in one of two shapes, chosen by whether a client secret
// is configured (see OIDCConfig.ClientSecret for why the condition, not the choice, is the design):
// with a secret, RFC 6749 §2.3.1's client password — the `client_secret_basic` form, an Authorization
// header built by SetBasicAuth — and no `client_id` in the body, because the header already names the
// client and sending it twice is how a body/header disagreement becomes a silent `invalid_client`;
// without one, the public-client form, `client_id` in the body and no header at all.
func (rp *OIDCRP) Exchange(ctx context.Context, code, codeVerifier string) (*TokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", rp.redirectURL())
	form.Set("code_verifier", codeVerifier)
	if rp.cfg.ClientSecret == "" {
		form.Set("client_id", rp.cfg.ClientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rp.cfg.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if rp.cfg.ClientSecret != "" {
		req.SetBasicAuth(rp.cfg.ClientID, rp.cfg.ClientSecret)
	}

	resp, err := rp.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("auth: oidc: token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auth: oidc: token exchange: unexpected status %d", resp.StatusCode)
	}
	var tr TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, fmt.Errorf("auth: oidc: token exchange: decode: %w", err)
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("auth: oidc: token exchange: empty access_token")
	}
	return &tr, nil
}

// Verify validates an ID token and returns its claims.
//
// Every check the F-01 interim shipped with is still here, and the check the interim could not make
// is now made. In order: the token must be a well-formed compact JWS (three segments, a decodable
// header and payload); `alg` must be one the issuer signs with (RS256 or ES256 — HS256 and alg:none
// are the classic downgrade pair, and the pair matches freeidp's own
// `id_token_signing_alg_values_supported`); the signature must verify against the JWKS key the
// header's `kid` names (jwks.go, F-01's M3 half — the interim accepted a correctly shaped token with
// a garbage signature, this no longer does); and only then are the claims read, with `iss` and `exp`
// mandatory rather than conditionally checked, so omitting a claim fails it instead of skipping the
// check.
//
// The order is the point. A claim is only worth reading once the signature says the issuer wrote it,
// so verification runs before the claim checks; and the allowlist runs before verification because
// an algorithm the key cache cannot serve would otherwise turn every downgrade attempt into an HTTP
// request to the issuer.
func (rp *OIDCRP) Verify(ctx context.Context, idToken string) (*Claims, error) {
	claims, hdr, err := decodeJWTPayload(idToken)
	if err != nil {
		return nil, err
	}
	switch hdr.Alg {
	case "RS256", "ES256":
	default:
		return nil, fmt.Errorf("auth: oidc: id_token alg %q is not in the allowlist [RS256 ES256]", hdr.Alg)
	}
	if err := rp.verifySignature(ctx, hdr, idToken); err != nil {
		return nil, err
	}
	if claims.Issuer == "" {
		return nil, fmt.Errorf("auth: oidc: id_token has no iss claim")
	}
	if claims.Issuer != rp.cfg.Issuer {
		return nil, fmt.Errorf("auth: oidc: issuer %q does not match configured %q",
			claims.Issuer, rp.cfg.Issuer)
	}
	if rp.cfg.ClientID != "" && !contains(claims.Audience, rp.cfg.ClientID) {
		return nil, fmt.Errorf("auth: oidc: audience %v does not include client_id %q",
			claims.Audience, rp.cfg.ClientID)
	}
	if claims.ExpiresAt == 0 {
		return nil, fmt.Errorf("auth: oidc: id_token has no exp claim")
	}
	if time.Now().Unix() > claims.ExpiresAt {
		return nil, fmt.Errorf("auth: oidc: id_token expired")
	}
	if claims.Subject == "" {
		return nil, fmt.Errorf("auth: oidc: id_token has no sub claim")
	}
	return claims, nil
}

// Subject maps verified claims onto the Subject the rest of the server authenticates with.
func (rp *OIDCRP) Subject(c *Claims) Subject {
	return Subject{
		ID:          c.Subject,
		Username:    c.Email,
		DisplayName: c.Name,
		Email:       c.Email,
		Role:        RoleFromGroups(c.Groups),
		Groups:      c.Groups,
		Credential:  KindOIDC,
		ExpiresAt:   time.Unix(c.ExpiresAt, 0).UTC(),
	}
}

// RoleFromGroups maps a freeidp group claim onto a role. The mapping is api.md §9's, marked
// assumed: membership in freeidp.admin is admin, and any other authenticated user is read-only
// until the users table (v1.1) says otherwise. A group→role table is the v1.1 shape; the function
// exists so the rule has one home.
func RoleFromGroups(groups []string) Role {
	for _, g := range groups {
		if strings.EqualFold(g, "freeidp.admin") || strings.EqualFold(g, "admin") {
			return RoleAdmin
		}
	}
	return RoleReadOnly
}

// jwtHeader is the decoded JWS header. Verify acts on two of its members: `alg`, which the F-01
// allowlist constrains, and `kid`, which selects the JWKS key the signature is checked with. `typ` is
// parsed because freeidp sends it and a header worth decoding once is worth decoding properly.
type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// decodeJWTPayload splits a compact JWS and decodes the payload segment, returning it alongside the
// decoded header. Signature verification proper is not here (see Verify and verifySignature); what is
// here is the F-01 structural floor — exactly three segments, a non-empty signature (the "alg:none"
// token literally ships an empty one), and a header that parses and names an algorithm at all — plus
// the `kid` the signature check needs.
func decodeJWTPayload(token string) (*Claims, jwtHeader, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, jwtHeader{}, fmt.Errorf("auth: oidc: malformed JWT (%d segments)", len(parts))
	}
	if parts[2] == "" {
		return nil, jwtHeader{}, fmt.Errorf("auth: oidc: id_token carries an empty signature")
	}
	head, err := decodeJWTSegment(parts[0])
	if err != nil {
		return nil, jwtHeader{}, fmt.Errorf("auth: oidc: decode JWT header: %w", err)
	}
	var hdr jwtHeader
	if err := json.Unmarshal(head, &hdr); err != nil {
		return nil, jwtHeader{}, fmt.Errorf("auth: oidc: parse JWT header: %w", err)
	}
	raw, err := decodeJWTSegment(parts[1])
	if err != nil {
		return nil, jwtHeader{}, fmt.Errorf("auth: oidc: decode JWT payload: %w", err)
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, jwtHeader{}, fmt.Errorf("auth: oidc: parse JWT payload: %w", err)
	}
	// No post-hoc `aud` normalisation any more: Audience.UnmarshalJSON covers the string and
	// array spellings during the unmarshal itself (WP19 finding 1).
	_ = json.Unmarshal(raw, &claims.Raw)
	return &claims, hdr, nil
}

// decodeJWTSegment decodes one base64url segment. Some IdPs emit padded base64url; accept that too
// rather than fail a valid token.
func decodeJWTSegment(s string) ([]byte, error) {
	if raw, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
