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
// client id from --oidc-client-id, and the CA bundle from --oidc-ca.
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
		c.UserInfoURL != "" || c.JWKSURL != "" || c.ClientID != "" ||
		c.CABundle != "" || c.RedirectURL != "" || len(c.Scopes) > 0
}

// OIDCRP is the authorization-code-with-PKCE relying party. The SPA is a public client: no client
// secret exists in the browser and the token exchange is server-side, so the browser holds only the
// session cookie (api.md §2.2).
//
// M2 scope (docs/plan.md): the PKCE pair, the authorize URL, the state store and the token exchange
// are implemented; Verify decodes the ID token's claims without JWKS signature validation, which
// M3 adds. The split is deliberate — the signature check needs the JWKS fetch and key rotation, and
// a stub with the right signature is what M3 fills in.
type OIDCRP struct {
	cfg    OIDCConfig
	client *http.Client

	mu     sync.Mutex
	states map[string]*LoginState
	// stateTTL bounds how long a /login → /login/callback round-trip may take.
	stateTTL time.Duration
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
// skipping verification; an unreadable bundle is a construction error surfaced by New, not a
// silently weakened client.
func NewOIDCRP(cfg OIDCConfig) *OIDCRP {
	rp := &OIDCRP{
		cfg:      cfg,
		client:   &http.Client{Timeout: 15 * time.Second},
		states:   map[string]*LoginState{},
		stateTTL: 5 * time.Minute,
	}
	if cfg.CABundle != "" {
		if pool, err := caPool(cfg.CABundle); err == nil && pool != nil {
			tlsCfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
			rp.client.Transport = &http.Transport{TLSClientConfig: tlsCfg, ForceAttemptHTTP2: true}
		}
	}
	return rp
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

// Client exposes the configured HTTP client so M3's exchange and userinfo calls reuse the CA pin
// instead of building a default client that would ignore it.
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
func (rp *OIDCRP) Exchange(ctx context.Context, code, codeVerifier string) (*TokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", rp.redirectURL())
	form.Set("client_id", rp.cfg.ClientID)
	form.Set("code_verifier", codeVerifier)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rp.cfg.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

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
// M2 status: the JWT is parsed and its `iss`/`aud`/`exp` are checked against the config (the checks
// api.md §2.2 calls the load-bearing ones), but the JWKS signature is not yet verified — M3 adds the
// key fetch. The function signature is final so callers do not change when the verification lands.
func (rp *OIDCRP) Verify(ctx context.Context, idToken string) (*Claims, error) {
	claims, err := decodeJWTPayload(idToken)
	if err != nil {
		return nil, err
	}
	if claims.Issuer != "" && claims.Issuer != rp.cfg.Issuer {
		return nil, fmt.Errorf("auth: oidc: issuer %q does not match configured %q",
			claims.Issuer, rp.cfg.Issuer)
	}
	if rp.cfg.ClientID != "" && !contains(claims.Audience, rp.cfg.ClientID) {
		return nil, fmt.Errorf("auth: oidc: audience %v does not include client_id %q",
			claims.Audience, rp.cfg.ClientID)
	}
	if claims.ExpiresAt > 0 && time.Now().Unix() > claims.ExpiresAt {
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

// decodeJWTPayload splits a compact JWS and decodes the payload segment. Signature verification is
// deliberately not here (see Verify).
func decodeJWTPayload(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("auth: oidc: malformed JWT (%d segments)", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// Some IdPs emit padded base64url; accept that too rather than fail a valid token.
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("auth: oidc: decode JWT payload: %w", err)
		}
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, fmt.Errorf("auth: oidc: parse JWT payload: %w", err)
	}
	// No post-hoc `aud` normalisation any more: Audience.UnmarshalJSON covers the string and
	// array spellings during the unmarshal itself (WP19 finding 1).
	_ = json.Unmarshal(raw, &claims.Raw)
	return &claims, nil
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
