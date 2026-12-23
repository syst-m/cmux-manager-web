package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/logx"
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
	// Exchange sends it *iff one is configured* — hasClientSecret: non-empty and past the unrotated
	// placeholder, docs/deployment.md:601's "REPLACE-ME", which the deployed secret at ade-sandbox
	// still decodes to — and that condition is the whole design rather than a detail. freeidp's
	// token endpoint rejects a `none` client that presents a secret and rejects a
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

// placeholderClientSecret is the unrotated value docs/deployment.md:601 ships for the OIDC client
// secret, and the string the deployed secret at ade-sandbox decodes to. It exists so the
// "is a client secret configured?" question has one answer in one place: a plain `!= ""` cannot be
// that question, because the placeholder is non-empty, and a deploy that never rotated it would
// otherwise authenticate as a confidential client holding a value that is definitionally not a
// credential (F22).
//
// The constant lives here rather than in cmd/cmxweb/config.go because the question it answers —
// which auth shape the token endpoint sees — is Exchange's. config.go is the other side of the
// seam: the file where the value arrives already trimmed of surrounding whitespace, which is why
// hasClientSecret may compare verbatim.
const placeholderClientSecret = "REPLACE-ME"

// hasClientSecret reports whether the config names a credential the token endpoint can actually be
// told about: non-empty and past the unrotated placeholder. Both of Exchange's client-auth sites
// call this and only this. The pair of raw tests it replaced (`== ""` at the body site, `!= ""` at
// the header site) must move together: fix only one and the request carries neither a body
// client_id nor an Authorization header — the body/header disagreement the Exchange docblock names,
// which is no client authentication at all.
func (c OIDCConfig) hasClientSecret() bool {
	return c.ClientSecret != "" && c.ClientSecret != placeholderClientSecret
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

// oidcEndpointsComplete reports whether c carries the whole endpoint set api.md §2.2 names — the
// shape DefaultOIDCConfig returns and the shape cmd/cmxweb assembles before the deploy clears fields
// out of it. It is the gate on the constructor's validation (F11), and the distinction it draws is
// the one that keeps a harness from failing as a deploy: an RP config assembled by hand out of two
// or three fields — a JWKS fixture, a stub issuer — is a fragment, and validating fragments turns
// every test rig into a startup error. A deploy-shaped config, by contrast, has only ever lost
// fields, so a full set missing its client id is the F11 misconfiguration and nothing else.
//
// The two predicates read alike and mean different things: oidcConfigured asks "did anyone supply an
// OIDC block at all?" and gates auth.New's startup check; this asks "is the block a complete
// endpoint set?" and gates the constructor.
func oidcEndpointsComplete(c OIDCConfig) bool {
	return c.Issuer != "" && c.AuthorizationURL != "" && c.TokenURL != "" && c.JWKSURL != ""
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

	// logger receives the RP's construction warnings — today the one about the unrotated client
	// secret placeholder (F22). NewOIDCRP names it logx.LoggerAuth; newOIDCRP takes it as a
	// parameter so a test can capture it without swapping os.Stdout.
	logger *slog.Logger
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
// at all). A config the endpoint set is complete for is validated, and an invalid one is the same
// kind of construction error (F11; see newOIDCRP).
func NewOIDCRP(cfg OIDCConfig) (*OIDCRP, error) {
	// auth.go calls this with the config alone — the Authenticator's Logger is wired one level up,
	// out of this file's reach — so the RP names its own logger the way internal/collector and
	// internal/lease do: logx's default sink, partitioned under the auth logger.
	return newOIDCRP(cfg, logx.Named(nil, logx.LoggerAuth))
}

// newOIDCRP is NewOIDCRP with the sink injected, so the placeholder warning's test can capture the
// line without swapping os.Stdout.
func newOIDCRP(cfg OIDCConfig, logger *slog.Logger) (*OIDCRP, error) {
	// F11: the constructor's product encodes the client id into the audience guard — Verify compares
	// `aud` against rp.cfg.ClientID only when it is non-empty — so a config with no client id built
	// an RP that accepts a token minted for any audience. Validate knew the configuration was invalid
	// and nothing called it. It is called here now, which makes an invalid OIDC config a
	// construction error rather than a permissive runtime, and it is gated on oidcEndpointsComplete
	// so a hand-assembled fragment (a JWKS fixture, a stub issuer) is still a fixture: auth.go
	// builds the RP for every mode and holds the "is OIDC consulted?" half of the decision itself,
	// and the fragments in this package's tests are the same shape a deploy leaves behind.
	//
	// The error is returned unwrapped, exactly as auth.New returns it, so the two paths report the
	// same sentence rather than one of them nesting it inside "building relying party".
	if oidcEndpointsComplete(cfg) {
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
	}
	rp := &OIDCRP{
		cfg:      cfg,
		client:   &http.Client{Timeout: 15 * time.Second},
		states:   map[string]*LoginState{},
		stateTTL: 5 * time.Minute,
		jwks:     newJWKSCache(),
		logger:   logger,
	}
	// A placeholder secret counts as unconfigured — the client behaves as the public client it
	// actually is — but the switch is not silent: it gets one warning at construction rather than
	// refusing to start. The live deployment at ade-sandbox still carries the placeholder, and a
	// startup refusal would turn a login defect into a dead pod; the warning is what keeps the
	// degradation honest instead of a mode change nobody can explain from the logs (F22).
	//
	// It names the config key and the mounted file and never echoes the value: project rule 6 says
	// a secret is never returned raw, and the unrotated placeholder is the one value that would
	// tempt the rule's exemption.
	if cfg.ClientSecret != "" && !cfg.hasClientSecret() {
		logger.Warn("auth: oidc: client_secret still holds the unrotated placeholder "+
			"(placeholderClientSecret); token requests use the public-client form "+
			"until a rotated secret is configured",
			slog.String("field", "auth.oidc.client_secret_file (fallback auth.oidc.client_secret_env)"),
			slog.String("file", "/etc/cmxweb/auth/oidc-client-secret"),
		)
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
//
// `preferred_username` is OIDC Core §5.1's "Username or preferred identifier for the End-User" — the
// claim whose whole purpose is naming the account (F63, WP80). Claims used not to parse it, so the
// username the app reported was whatever the issuer put in `email`; freeidp sends no `email` for the
// e2e user, which left every OIDC subject with an empty one.
type Claims struct {
	Subject           string   `json:"sub"`
	Issuer            string   `json:"iss"`
	Audience          Audience `json:"aud"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	Name              string   `json:"name"`
	Groups            []string `json:"groups"`
	ExpiresAt         int64    `json:"exp"`
	Raw               map[string]any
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
// Client authentication rides on the request in one of two shapes, chosen by hasClientSecret —
// whether a client secret is configured rather than merely present: the REPLACE-ME placeholder
// counts as none (F22; see OIDCConfig.ClientSecret for why the condition, not the choice, is the
// design): with a secret, RFC 6749 §2.3.1's client password — the `client_secret_basic` form, an
// Authorization header built by SetBasicAuth — and no `client_id` in the body, because the header
// already names the client and sending it twice is how a body/header disagreement becomes a silent
// `invalid_client`; without one, the public-client form, `client_id` in the body and no header at
// all. Both sites call the one predicate; either one alone is the disagreement this function's
// docblock has always named.
func (rp *OIDCRP) Exchange(ctx context.Context, code, codeVerifier string) (*TokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", rp.redirectURL())
	form.Set("code_verifier", codeVerifier)
	if !rp.cfg.hasClientSecret() {
		form.Set("client_id", rp.cfg.ClientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rp.cfg.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if rp.cfg.hasClientSecret() {
		req.SetBasicAuth(rp.cfg.ClientID, rp.cfg.ClientSecret)
	}

	resp, err := rp.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("auth: oidc: token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// F51: the non-200 body is RFC 6749 §5.2's error envelope — invalid_grant, invalid_client
		// and server_error name three different causes, and discarding it collapsed them into one
		// untyped fmt.Errorf that auth.Status then mapped to 500. Read it, parse it, and return a
		// typed *AuthError so the 401/unauthenticated row of api.md §1.3 applies; the read is
		// bounded because the body comes from a network peer (see maxTokenErrorBodyBytes).
		return nil, tokenRejectedError(resp.StatusCode, resp.Body)
	}
	var tr TokenResponse
	body, readErr := readBodyCapped(resp.Body, maxTokenSuccessBodyBytes)
	if err := json.Unmarshal(body, &tr); err != nil {
		// F56: the read shape decides why a failed answer failed. A body cut on the wire and the
		// same body cut by the cap used to both surface as `decode: unexpected end of JSON
		// input`, and the two want different runbooks — a body cut on the wire is the network's
		// fault, a body at the cap is the peer's. A complete body never reaches here: the
		// classification runs only on a parse failure.
		if readErr != nil {
			return nil, fmt.Errorf("auth: oidc: token exchange: the response body was cut short after %d bytes: %w", len(body), readErr)
		}
		if int64(len(body)) == maxTokenSuccessBodyBytes {
			return nil, fmt.Errorf("auth: oidc: token exchange: the response body was truncated at the %d-byte cap", maxTokenSuccessBodyBytes)
		}
		return nil, fmt.Errorf("auth: oidc: token exchange: decode: %w", err)
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("auth: oidc: token exchange: empty access_token")
	}
	return &tr, nil
}

// maxTokenErrorBodyBytes bounds the read of the token endpoint's non-200 body. §5.2's error envelope
// is a two-field JSON object, so the cap is sized for a useful human description and nothing larger:
// a body beyond 64 KiB is padding or an attack on the relying party's memory, not an answer, and
// io.ReadAll on an unbounded response is a memory claim the package should not make about a network
// peer. 64 KiB also dwarfs maxOAuthErrorDescriptionBytes, so the cap never truncates the diagnostic
// half — only the read itself can hit it. jwks.go's jwksMaxBytes is the package's existing precedent
// for this shape of read (and runs sixteen times larger); the difference is sized by the payload:
// a JWKS legitimately grows with rotation history, a §5.2 error envelope is two fields.
const maxTokenErrorBodyBytes = 1 << 16 // 64 KiB

// maxTokenSuccessBodyBytes bounds the read of the token endpoint's 200 body (F52). The reasoning is
// jwks.go's verbatim: io.ReadAll on an unbounded response is a memory claim the package should not
// make about a network peer. The number is deliberately not the error cap's, and the difference is
// the payload. maxTokenErrorBodyBytes is sized for §5.2's two-field envelope; a success body
// carries access_token, id_token and often refresh_token — two of them JWTs, base64 of a signed
// payload plus a signature — and an id_token carrying a large groups claim set (which this app
// consumes: RoleFromGroups reads groups out of it) grows without any ceiling the IdP's own shape
// imposes. The asymmetry between the two failure modes decides the size: a cap set too low turns a
// legitimate large token into a login failure — strictly worse than the memory claim F52 is about,
// because it breaks the honest case to defend against the dishonest one — while a cap set
// generously costs only memory on bodies that never legitimately reach it. 1 MiB is the
// package's existing answer for a response of comparable shape (jwksMaxBytes), sits two orders of
// magnitude above a realistic token response (~1 KiB per token), and prices the generous failure
// at one megabyte per login. 64 KiB risks the low failure; 1 MiB does not.
const maxTokenSuccessBodyBytes = 1 << 20 // 1 MiB

// readBodyCapped reads r through a LimitReader of limit bytes. It is the single bounded-read
// helper for Exchange's two response paths — tokenRejectedError on the non-200 and the success
// decode on the 200 — and the cap is a parameter because the two caps differ: the shapes differ,
// a two-field error envelope against up to three JWTs. One helper rather than two call sites
// because the two paths must not drift into two idioms: that is exactly how F52 got filed — F51
// bounded the error read in one style and the success read stayed json.Decoder in another, and
// the unbounded half became a ticket.
//
// It returns the error io.ReadAll reports alongside the bytes — the shape jwks.go's getJSON has
// had since the beginning (F56). The read shape is the only signal that separates the three ways
// a body ends: read whole (err nil), cut at the cap (err nil and len == limit), or cut on the
// wire (err non-nil). A read that ends exactly at the cap *with* an error is the third case, and
// err != nil owns it: the error is the fact about the transport and len == limit only the fact
// about the size — both are true then, but only the error says why the read stopped.
//
// Neither caller consults the error on a body that answers: a complete, parseable body is an
// answer whether the transport grumbled afterwards or not. The error explains a failed answer,
// never a successful one.
func readBodyCapped(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit))
	return body, err
}

// maxOAuthErrorDescriptionBytes caps the `error_description` surfaced in the error message. §1.3's
// rule — an error echoing a rejected body echoes the fingerprint, not the value — is satisfied by
// the `error` machine code carrying the fact; the description is the IdP's own free prose about our
// failed login (it may name a client, a redirect URI, or a user identifier), so it rides along as a
// diagnostic under a fixed rune budget rather than pasted in unbounded because the type let us.
const maxOAuthErrorDescriptionBytes = 160

// tokenErrorResponse is RFC 6749 §5.2's error body. Only the two registered members matter;
// everything else the IdP sends alongside them is ignored.
type tokenErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// tokenRejectedError turns the token endpoint's non-200 reply into the error Exchange returns.
//
// The result is a *AuthError, never a bare fmt.Errorf: auth.Status and auth.Code branch on the
// type, so the rejection lands on api.md §1.3's 401/unauthenticated row instead of falling through
// to 500/internal. It is a *constructed* one, not a sentinel like ErrCSRF — a sentinel can say only
// "the code was rejected", and which OAuth error the IdP named is the entire point of the finding;
// the constructed Cause carries the IdP's `error` value, and Status/Code still answer 401 and
// "unauthenticated" because both match the type, not the string.
//
// Four shapes come out:
//
//   - a machine code the IdP named: the code rides in Cause, and its `error_description`, if any,
//     follows under maxOAuthErrorDescriptionBytes runes;
//   - nothing parseable — a non-JSON body, `{}` with no `error` member, or an `error` value that
//     is not code-shaped (a prose sentence or a number wearing a string): the message falls back
//     to exactly what the pre-F51 error said, "unexpected status %d", so the lossy case keeps the
//     old wording and the new wording only ever appears when there is a fact to state; under F56
//     the fallback gains the reason the body is unparseable when the read itself explains it —
//     the byte count of a body cut short by the wire (with the transport's error) or the cap a
//     truncated body hit. The settled wording stays the prefix; the truncation is appended;
//   - a code but no description: the code alone;
//   - a code the cut bytes still carried (F62): the body failed to decode — cut by the cap or by
//     the wire — yet the members that arrived still completed the `error` member. The envelope is
//     salvaged from the bytes (salvagedErrorEnvelope) and the claim rides with the note: the code,
//     the description if it completed, and the note as a parenthetical, so one message can carry
//     both facts without pretending the envelope was whole. A member that never completed is
//     dropped whole rather than claimed as a fragment — a cut `error_description` is not a
//     description.
//
// The body read is capped at maxTokenErrorBodyBytes. The read shape decides when the note speaks:
// on the no-code branch it rides under F56's settled rule — the read error is appended to the
// fallback instead of being swallowed. On the code branch F62 gave the note its own grammar: it
// rides a claim only when the envelope itself failed to decode, so an envelope that parsed — even
// one exactly the cap's size — answers untouched. A body that answers is an answer; the read shape
// never overrides one. What it does override is the claim of a body that did not answer: when the
// decode fails, the code may no longer come from the decode (Go 1.26's Unmarshal validates before
// it fills, so a cut body leaves the struct zero) but from the bytes that arrived — and a code
// claimed that way never speaks silently, because the note rides alongside it.
func tokenRejectedError(status int, body io.Reader) error {
	raw, readErr := readBodyCapped(body, maxTokenErrorBodyBytes)
	var ter tokenErrorResponse
	decodeErr := json.Unmarshal(raw, &ter)
	code, desc := ter.Error, ter.ErrorDescription
	if decodeErr != nil {
		// F62: the envelope failed as JSON. Pre-1.26 encoding/json would have left the completed
		// members populated; every Go at or above 1.26.0 — go.mod's floor is 1.27.0 — validates
		// before it fills and leaves the struct zero, so the salvage walk recovers the fill the
		// decoder skipped.
		code, desc = salvagedErrorEnvelope(raw)
	}
	// The note's wording is F56's and identical on both branches; readBodyCapped's contract owns
	// the case where the read ended exactly at the cap with an error: the error is the fact about
	// the transport, the cap only the fact about the size.
	note := ""
	switch {
	case readErr != nil:
		note = fmt.Sprintf("the response body was cut short after %d bytes: %v", len(raw), readErr)
	case int64(len(raw)) == maxTokenErrorBodyBytes:
		note = fmt.Sprintf("the response body was truncated at the %d-byte cap", maxTokenErrorBodyBytes)
	}
	if !isOAuthErrorCode(code) {
		cause := fmt.Sprintf("oidc: token exchange: unexpected status %d", status)
		if note != "" {
			cause = fmt.Sprintf("oidc: token exchange: unexpected status %d: %s", status, note)
		}
		return &AuthError{Cause: cause}
	}
	cause := fmt.Sprintf("oidc: token exchange: the token endpoint rejected the code: %s", code)
	if desc != "" {
		cause = fmt.Sprintf("%s: %s", cause, truncateRunes(desc, maxOAuthErrorDescriptionBytes))
	}
	if note != "" && decodeErr != nil {
		cause = fmt.Sprintf("%s (%s)", cause, note)
	}
	return &AuthError{Cause: cause}
}

// salvagedErrorEnvelope recovers RFC 6749 §5.2's two members from a body that failed to decode.
// tokenRejectedError calls it on a failed Unmarshal: Go 1.26.0, and every later release up to
// go.mod's current 1.27.0 floor, validates before it fills, so a cut body leaves tokenErrorResponse entirely zero and the very members F62
// is about ("members that arrived before the truncation stay populated") can never arrive through
// the decode. The Token walk gives the package the fill semantics F62 was written against, read
// out of the raw bytes: json.Decoder.Token streams — completed members arrive as tokens and the
// walk stops, with an error, at whatever the cut landed on.
//
// A member counts only when it completed: a string value whose closing quote never arrived is
// dropped whole rather than claimed as a fragment, because a half-arrived description is not a
// description and the alternative is a message that lies about what the IdP said. A non-string
// value (a number or structure wearing the `error` member) contributes nothing, matching what
// Unmarshal would have filled into the string field. A member is interpreted only at the
// top level. A token is read as a member name only when it is a direct member of the top-level
// object; everything below depth 1 — every scalar and every delimiter inside a nested object or
// array — is content the walk skips, and only the delimiters move the depth count. So an `error`
// inside a nested object is not the top-level member, and the non-string inside a nested value
// cannot end the walk: a number, boolean, or null inside `meta` is content, not a key that might
// fail the string test (F67). At the top level a non-string in key position still stops the walk
// — there it means the bytes are not an object at all. Duplicates take the last
// completed value — the way Unmarshal fills. A body that was never a JSON object at all salvages
// nothing, and the fallback speaks.
func salvagedErrorEnvelope(raw []byte) (code, desc string) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if d, ok := first.(json.Delim); err != nil || !ok || d != '{' {
		return "", ""
	}
	depth, wantKey := 1, true
	var key string
	for {
		tok, err := dec.Token()
		if err != nil {
			// The bytes ran out mid-member: what completed before the cut is the answer.
			return code, desc
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return code, desc // the top-level object closed
				}
				// The value completed; at the top level the next token opens the next
				// member. Inside a nested structure there are no members to open —
				// wantKey is consulted only at depth 1, below.
				wantKey = depth == 1
			}
			continue
		}
		if depth > 1 {
			// Content of a nested value: skip it. Only the delimiters matter here — they
			// are the walk's only state between depths — so every token inside a nested
			// object or array is consumed without being interpreted: a string does not
			// become a key, a scalar is not tested, and a nested `error` can never be
			// mistaken for the top-level member. (F67: run the depth-1 state machine here
			// and the `1` inside `meta` is read in key position, fails the isStr test, and
			// ends the walk before the top-level `error` arrives.)
			continue
		}
		s, isStr := tok.(string)
		switch {
		case wantKey:
			if !isStr {
				return code, desc // a non-string in key position at the top level: the bytes are not an object; stop salvaging
			}
			key, wantKey = s, false
		default:
			// The value position of a top-level member. A string contributes when it wears
			// one of the two names; a number or structure wearing `error` contributes
			// nothing, matching what Unmarshal fills into the string field.
			if isStr {
				switch key {
				case "error":
					code = s
				case "error_description":
					desc = s
				}
			}
			wantKey = true
		}
	}
}

// isOAuthErrorCode reports whether v is the shape of a machine code: RFC 6749 §4.2.2.1's registered
// values and vendor extensions are lowercase alphanumerics and `_-`, and a value that is not that
// shape — a free sentence, or prose the IdP stuffed into the wrong member — is description-shaped
// rather than code-shaped and does not ride into the message. The bound is generous enough for any
// registered code (`temporarily_unavailable` is the longest) and stops a code member weaponised as
// an unbounded echo channel.
func isOAuthErrorCode(v string) bool {
	if v == "" || len(v) > maxOAuthErrorCodeBytes {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// maxOAuthErrorCodeBytes is the upper bound isOAuthErrorCode accepts: longer than any registered
// code (RFC 6749 §4.2.2.1) with headroom for vendor extensions.
const maxOAuthErrorCodeBytes = 64

// truncateRunes clips s to at most max runes, appending an ellipsis when it cuts. It cuts on rune
// boundaries so the ellipsis never follows a split multi-byte character — the one place the
// description's bytes are rewritten on their way into the message.
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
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
//
// `Username` follows the precedence preferred_username → email → sub (F63, WP80). Every other
// credential kind in this package puts an *account name* there — local.go sets Username from
// user.Username and keeps Email separate, token.go sets it from t.Owner — and the OIDC branch was
// the only one that put an address there, because Claims had no better claim to read. Now that it
// has one: `email` stays the second choice rather than the first, so an issuer that sends both
// claims names the account the way the account is named rather than the way its mailbox does. A
// blank `preferred_username` counts as absent — a whitespace-only claim names nobody — as does a
// blank `email`; the chain therefore ends at `sub`, the one claim RFC 7519 §4.1.2 requires, so a
// subject that exists cannot map to an empty username. `dto.User`'s `omitempty` on `username`
// stops biting for the same reason: the field is now populated for every credential kind, so there
// is no empty value left for the tag to drop.
func (rp *OIDCRP) Subject(c *Claims) Subject {
	return Subject{
		ID:          grantSub(c),
		Username:    usernameFromClaims(c),
		DisplayName: c.Name,
		Email:       c.Email,
		Role:        RoleFromGroups(c.Groups),
		Groups:      c.Groups,
		Credential:  KindOIDC,
		ExpiresAt:   time.Unix(c.ExpiresAt, 0).UTC(),
	}
}

// grantSub names D2's claim seam: the claim namespace grants are keyed on. M8 (WP99) makes the
// choice in code — the grant key is `sub`, the one claim RFC 7519 §4.1.2 requires and the one
// freeidp cannot rename underneath a user the way `preferred_username` can (C9/F64). It is the
// value Subject.ID carries for the OIDC credential kind, and the single symbol WP101's grant
// writes and WP103's e2e leg both reference; `usernameFromClaims` above stays what it was — the
// display-username precedence — and is deliberately not the grant key.
func grantSub(c *Claims) string { return c.Subject }

// usernameFromClaims picks the account name out of verified claims: `preferred_username` first (OIDC
// Core §5.1's username claim), `email` next for the issuers that send nothing else, and `sub` last
// because it is the one claim every ID token carries. Blank means absent at every step — an
// issuer that pads the claim with spaces has not named the user — so the trimmed value is what
// comes back, never the whitespace.
func usernameFromClaims(c *Claims) string {
	for _, candidate := range [...]string{c.PreferredUsername, c.Email, c.Subject} {
		if name := strings.TrimSpace(candidate); name != "" {
			return name
		}
	}
	return ""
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
