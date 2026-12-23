package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// Role is the authorization level of a subject — the api.md §3 "Role" column and the spec's
// components.schemas.Role enum (dto.Role is the wire form of the same three values; the two stay
// separate declarations so internal/auth does not import internal/api/dto, and a handler converts
// with dto.Role(subject.Role)).
//
// The three are ordered: admin ⊃ member ⊃ read-only. api.md §2.6 makes the ordering the contract —
// a read-only caller on a member endpoint gets 403 with details.requiredRole, which only makes
// sense if "insufficient role" is a comparable thing.
type Role string

const (
	// RoleReadOnly may read everything and mutate nothing.
	RoleReadOnly Role = "read-only"
	// RoleMember may mutate sessions (restart, rollout, scale, authorized keys, exec).
	RoleMember Role = "member"
	// RoleAdmin may also write config, manage users and tokens, reveal secrets, and read audit.
	RoleAdmin Role = "admin"
)

// Rank orders the roles for comparison. An empty role ranks below every named role, so a subject
// with no role satisfies only endpoints whose Route.Role is empty.
func (r Role) Rank() int {
	switch r {
	case RoleReadOnly:
		return 1
	case RoleMember:
		return 2
	case RoleAdmin:
		return 3
	default:
		return 0
	}
}

// AtLeast reports whether r is at least the role want (an empty want is satisfied by any subject).
func (r Role) AtLeast(want Role) bool { return r.Rank() >= want.Rank() }

// ParseRole maps a config or claim value to a role; unknown values are an error so a typo in the
// credentials Secret cannot silently become the most permissive role.
func ParseRole(s string) (Role, error) {
	switch Role(strings.ToLower(strings.TrimSpace(s))) {
	case RoleReadOnly:
		return RoleReadOnly, nil
	case RoleMember:
		return RoleMember, nil
	case RoleAdmin:
		return RoleAdmin, nil
	default:
		return "", fmt.Errorf("auth: unknown role %q (want read-only|member|admin)", s)
	}
}

// CredentialKind names how a subject was established. api.md §2.4: "A token authorizes identically
// to a cookie session; the difference is only how the subject is established, plus tokens skip the
// login redirect and the cookie CSRF check" — so the kind is carried on the Subject rather than
// inferred at the call site.
type CredentialKind string

const (
	// KindNone is an anonymous request: legal only on the open group, or on a group whose Mode is off.
	KindNone CredentialKind = "none"
	// KindOIDC is a session cookie issued by the OIDC callback (api.md §2.2).
	KindOIDC CredentialKind = "oidc"
	// KindLocal is a session cookie issued by POST /api/v1/login/local (api.md §2.3).
	KindLocal CredentialKind = "local"
	// KindToken is an Authorization: Bearer cmxweb_… credential (api.md §2.4).
	KindToken CredentialKind = "token"
)

// Subject is an authenticated caller. Handlers read it from the request context (SubjectFrom),
// never from a handler argument, so the middleware and the handler cannot disagree about who is
// calling — the seam a per-handler `user string` parameter tends to create.
type Subject struct {
	// ID is the stable identifier behind the credential: the OIDC `sub`, the local username, or the
	// token's owner. It is what the audit log's `actor` field records (observability.md §6.2).
	ID string
	// Username and DisplayName are the human-facing pair; Email is the OIDC claim or the local
	// record's mail, empty when the source has none.
	Username    string
	DisplayName string
	Email       string
	// Role is resolved per request in v1 — api.md §2.3: "in v1 roles resolve per request from the
	// Secret / freeidp group claim"; v1.1 reads the merged users table from internal/store.
	Role Role
	// Groups carries the OIDC group claim (freeidp.admin, freeidp.register, …) verbatim so a
	// future group→role mapping does not have to re-fetch userinfo.
	Groups []string
	// Namespaces is the subject's M8 grant set — the namespaces store.Namespaces() binds to the
	// subject's key. It resolves **per request**, in authenticate, not at login: SessionStore.Issue
	// snapshots this struct and deliberately carries no grant field, so a grant added mid-session
	// takes effect on the next request and a revoked grant stops working when it is revoked (C3's
	// ruling — no in-process grant cache in M8). A subject with no grants carries nil, not an
	// empty slice: "member with nothing" and "not a member" are different to every caller that
	// distinguishes them.
	Namespaces []string
	// Credential records which path authenticated the request.
	Credential CredentialKind
	// SessionID is the cookie value for cookie credentials; empty for tokens.
	SessionID string
	// ExpiresAt is the credential's absolute expiry (cookie max-age or token expiry); zero when the
	// credential has none.
	ExpiresAt time.Time
}

// Anonymous is the subject the open group and any off-mode group authenticate to.
func Anonymous() Subject { return Subject{Credential: KindNone} }

// Authenticated reports whether the subject carries a credential, as opposed to being anonymous
// because the group requires none. api.md §2.6's 401/403 split hangs on this: no credential is a
// 401, a credential without the role is a 403.
func (s Subject) Authenticated() bool { return s.Credential != KindNone && s.Credential != "" }

// Can reports whether the subject satisfies want.
func (s Subject) Can(want Role) bool { return s.Role.AtLeast(want) }

// RequireRole is the per-endpoint check api.md §2.6 specifies: nil, or a *PermissionError carrying
// the required role so the handler answers 403 with details.requiredRole instead of a generic
// "forbidden".
func (s Subject) RequireRole(want Role) error {
	if want == "" || s.Can(want) {
		return nil
	}
	return &PermissionError{Subject: s.Role, Required: want}
}

// PermissionError is the 403 half of api.md §2.6. It carries both roles because the response body
// names the required one and the log line wants the actual one.
type PermissionError struct {
	Subject  Role
	Required Role
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("auth: role %q is insufficient, %q required", e.Subject, e.Required)
}

// AuthError is the 401 half: no credentials, an expired cookie, a bad Bearer token, or a missing
// CSRF header (api.md §2.5-2.6). Cause is for the log line and never part of the wire contract.
//
// The name stutters — revive would call it auth.Error — but auth.AuthError is what every call site in
// this repo and the docs' error table already say, so it stays and the rule is silenced for the
// declaration rather than the name being changed under M3.
//
//nolint:revive // the name is the contract here, not the style rule; see the note above.
type AuthError struct {
	Cause string
}

func (e *AuthError) Error() string { return "auth: " + e.Cause }

// Is lets errors.Is match an *AuthError by cause, so a caller can branch on "401 or 403" without
// enumerating the strings.
func (e *AuthError) Is(target error) bool {
	t, ok := target.(*AuthError)
	return ok && t.Cause == e.Cause
}

// ErrUnauthenticated is the sentinel for "no credentials / expired / bad token" (api.md §1.3 code
// `unauthenticated`).
var ErrUnauthenticated = &AuthError{Cause: "unauthenticated"}

// ErrCSRF rejects a cookie-authenticated write that did not send X-Cmxweb: 1 (api.md §2.5: "CSRF is
// covered by X-Cmxweb: 1, rejected server-side on cookie-authenticated writes"). It is a 403, not a
// 401: the caller is authenticated, the request shape is the problem.
var ErrCSRF = &AuthError{Cause: "missing X-Cmxweb header on a cookie-authenticated write"}

// RouteError reports a request path the table has no row for. api.md §1.3 makes it a 404 `not_found`
// and not an auth decision — the mux routed the request, the table just has nothing to say about it —
// so Middleware hands the request to the handler the mux chose instead of writing an auth body.
//
// It is a type and not a plain fmt.Errorf so the two callers that need to branch on it can: Status and
// Code below (404/not_found instead of 500/internal) and Middleware (pass through). The case is not
// exotic: Go's `/` pattern is the global catch-all, so every path the table does not describe still
// reaches a handler — the SPA shell, which is the right answer for /sessions/foo and, through
// handleSPA's /api/ branch, for a typo'd endpoint.
type RouteError struct {
	Method string
	Path   string
}

func (e *RouteError) Error() string {
	return fmt.Sprintf("auth: no table row for %s %s", e.Method, e.Path)
}

// Status maps an auth error onto the HTTP status api.md §1.3's table assigns it: 404 for a path with
// no route (RouteError), 403 for a role or CSRF failure, 401 for everything else the authenticator
// rejects, and 500 for a non-auth error that arrived here by mistake.
func Status(err error) int {
	var re *RouteError
	if errors.As(err, &re) {
		return http.StatusNotFound
	}
	var pe *PermissionError
	if errors.As(err, &pe) {
		return http.StatusForbidden
	}
	var ae *AuthError
	if errors.As(err, &ae) {
		if ae == ErrCSRF {
			return http.StatusForbidden
		}
		return http.StatusUnauthorized
	}
	return http.StatusInternalServerError
}

// Code maps an auth error onto the api.md §1.3 machine-readable error code.
func Code(err error) string {
	var re *RouteError
	if errors.As(err, &re) {
		return "not_found"
	}
	var pe *PermissionError
	if errors.As(err, &pe) {
		return "forbidden"
	}
	var ae *AuthError
	if errors.As(err, &ae) {
		if ae == ErrCSRF {
			return "forbidden"
		}
		return "unauthenticated"
	}
	return "internal"
}

// Config is the auth half of the server configuration: the two flags api.md §2.1 defines plus the
// credential sources behind them. Modes are strings here rather than Modes so main.go can hand the
// raw flag values over and let ParseMode be the single validator — "unset or invalid is a startup
// error" is auth's rule, not main's.
type Config struct {
	// Table overrides the route table; empty means auth.Default().
	Table Table
	// Auth is --auth, the app group's gate.
	Auth string
	// AuthMetrics is --auth-metrics, the metrics group's gate.
	AuthMetrics string
	// OIDC configures the relying party (api.md §2.2): issuer, client id, CA bundle.
	OIDC OIDCConfig
	// Local configures the credentials source (api.md §2.3): the Secret name and its users.
	Local LocalConfig
	// Tokens is the API-token source (api.md §2.4). v1 injects an implementation; v1.1 gets the
	// Postgres-backed one from internal/store behind the same interface.
	Tokens TokenStore
	// Grants is M8's grant source: given a subject's key it returns the namespaces it holds, and
	// authenticate attaches them to the subject on every authenticated request. It is a function
	// rather than the store.NamespaceRepository itself so internal/auth does not import
	// internal/store for one method — main.go closes over st.Namespaces(). ListForSub. Nil means
	// no grant source is wired and the resolver attaches nothing.
	Grants GrantSource
	// Logger receives auth events; nil uses logx.Default().
	Logger *slog.Logger
	// OnAuthError lets internal/api shape the failure with its own error envelope. When nil the
	// middleware writes the dto-shaped body itself, which keeps auth usable without api.
	OnAuthError func(http.ResponseWriter, *http.Request, error)
	// TrustedProxies is the set of proxy CIDRs allowed to speak for a caller through
	// X-Forwarded-For (the 2026-12-20 audit's F-03). Empty — the default — means no proxy is
	// trusted and the header is ignored, so the login rate limit keys on RemoteAddr alone. An
	// invalid CIDR is a startup error, not a silently dropped entry.
	TrustedProxies []string
}

// GrantSource resolves one subject's namespace grant set — M8's resolver seam. The concrete
// implementation is store.NamespaceRepository.ListForSub projected to its namespaces, wired in
// main.go's buildDeps; a func type keeps this package's dependency graph flat.
type GrantSource func(ctx context.Context, sub string) ([]string, error)

// Authenticator is the assembled auth surface: the table, the per-group modes, the three credential
// sources, and M8's grant source. One instance is built in main.go and handed to the router, which
// wraps each group's handlers with Middleware — the single place that decides "who is this request".
type Authenticator struct {
	Table    Table
	Modes    map[Group]Mode
	OIDC     *OIDCRP
	Local    *LocalUsers
	Tokens   TokenStore
	Sessions *SessionStore
	Logger   *slog.Logger
	// Grants is Config.Grants: the M8 grant source authenticate consults after the credential
	// check, on every authenticated request. Nil leaves Subject.Namespaces unset.
	Grants GrantSource
	// TrustedProxies is Config.TrustedProxies parsed once: the CIDRs whose peer addresses may
	// assert an upstream client through X-Forwarded-For.
	TrustedProxies []*net.IPNet

	onAuthError func(http.ResponseWriter, *http.Request, error)
}

// New validates Config and assembles the Authenticator. Every mode is validated up front (including
// the open group's implicit off) so an invalid flag is a startup error before the listener opens,
// and the OIDC config is validated under the same rule: only when a configured OIDC block is
// actually needed by --auth or --auth-metrics (WP19 finding 2).
func New(cfg Config) (*Authenticator, error) {
	table := cfg.Table
	if len(table) == 0 {
		table = Default()
	}
	app, err := ParseMode(cfg.Auth)
	if err != nil {
		return nil, err
	}
	metricsMode, err := ParseMode(cfg.AuthMetrics)
	if err != nil {
		return nil, err
	}
	modes := map[Group]Mode{GroupOpen: ModeOff, GroupMetrics: metricsMode, GroupApp: app}
	for g, m := range modes {
		if err := ValidateFor(g, m); err != nil {
			return nil, err
		}
	}
	// Validate the OIDC config only where OIDC is actually consulted: the app group (--auth=oidc or
	// both) or the metrics group (--auth-metrics=oidc or both). A supplied-but-broken config under a
	// real deploy fails here instead of at first login; a zero config under a pure local/token
	// deploy is simply absent, not invalid.
	if oidcConfigured(cfg.OIDC) && (app.Accepts(KindOIDC) || metricsMode.Accepts(KindOIDC)) {
		if err := cfg.OIDC.Validate(); err != nil {
			return nil, err
		}
	}
	oidcRP, err := NewOIDCRP(cfg.OIDC)
	if err != nil {
		return nil, err
	}
	proxies := make([]*net.IPNet, 0, len(cfg.TrustedProxies))
	for _, cidr := range cfg.TrustedProxies {
		_, block, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("auth: trusted proxy %q is not a CIDR: %w", cidr, err)
		}
		proxies = append(proxies, block)
	}
	a := &Authenticator{
		Table:          table,
		Modes:          modes,
		OIDC:           oidcRP,
		Local:          NewLocalUsers(cfg.Local),
		Tokens:         cfg.Tokens,
		Sessions:       NewSessionStore(),
		Logger:         cfg.Logger,
		Grants:         cfg.Grants,
		TrustedProxies: proxies,
		onAuthError:    cfg.OnAuthError,
	}
	return a, nil
}

// ModeFor returns the mode configured for one group, re-validating the pairing so a caller cannot
// ask about a group that has no gate.
func (a *Authenticator) ModeFor(g Group) (Mode, error) {
	m, ok := a.Modes[g]
	if !ok {
		return "", fmt.Errorf("auth: no mode configured for group %q", g)
	}
	if err := ValidateFor(g, m); err != nil {
		return "", err
	}
	return m, nil
}

// Middleware returns the gate for one route group, wrapping next. It is why the table is a type: the
// group comes from the request's path, not from a global exclusion list, so /healthz cannot be
// gated by forgetting to add it to a list.
//
// It does four things and nothing else: resolve the row, authenticate per the group's mode, check
// the row's role, put the subject on the context. Response shaping goes through onAuthError so the
// error envelope stays internal/api's single implementation.
func (a *Authenticator) Middleware(group Group, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub, err := a.AuthenticateGroup(group, r)
		if err != nil {
			// A path with no table row is a routing answer, not an auth one (auth.RouteError): the mux
			// already picked a handler for it, so that handler answers — handleSPA's JSON 404 for a
			// typo'd /api/v1 path, the shell for a client-side route — instead of the gate inventing a
			// body for a request it was only asked to gate.
			var unrouted *RouteError
			if errors.As(err, &unrouted) {
				next.ServeHTTP(w, r)
				return
			}
			a.WriteError(w, r, err)
			return
		}
		next.ServeHTTP(w, ContextWithSubject(r, sub))
	})
}

// AuthenticateGroup authenticates r against one group's mode and checks the role the matched route
// requires. The mux middleware calls it; tests call it directly, which is why it returns the
// subject instead of only an error.
func (a *Authenticator) AuthenticateGroup(group Group, r *http.Request) (Subject, error) {
	if a == nil {
		return Subject{}, &AuthError{Cause: "no authenticator configured"}
	}
	mode, err := a.ModeFor(group)
	if err != nil {
		return Subject{}, err
	}
	route, ok := a.Table.Lookup(r.Method, r.URL.Path)
	if !ok {
		// The mux routed the request — to a {name} wildcard, a subtree, or the `/` catch-all — but the
		// table describes no row for it. RouteError is the 404-shaped form; Middleware hands the request
		// to the handler the mux chose rather than answering for it.
		return Subject{}, &RouteError{Method: r.Method, Path: r.URL.Path}
	}
	sub, err := a.authenticate(mode, r)
	if err != nil {
		return Subject{}, err
	}
	if err := sub.RequireRole(route.Role); err != nil {
		// Under ModeOff the gate admitted an unauthenticated subject by design, so a role failure
		// here is "no credential at all", not "a credential with the wrong role" — api.md §2.6
		// splits the two with 401 vs 403, and a raw PermissionError would misreport the off-mode
		// anonymous as the latter. It has to be right for the SPA, not only for the table:
		// web/src/state/app.ts's loadSession renders the login form on a 401 from /api/v1/me and
		// nothing else, so an off-mode /me answering 403 would put the error panel where the form
		// belongs — the G4 profile would serve the SPA and still not be able to reach its login
		// screen. The invariant PermissionError implies elsewhere (the subject carries a credential)
		// now holds under every mode.
		if mode == ModeOff && !sub.Authenticated() {
			return Subject{}, ErrUnauthenticated
		}
		return Subject{}, err
	}
	return sub, nil
}

// Authenticate is the route-less form for callers outside the mux (the login handlers): it applies
// the group's mode without a per-route role check.
func (a *Authenticator) Authenticate(group Group, r *http.Request) (Subject, error) {
	if a == nil {
		return Subject{}, &AuthError{Cause: "no authenticator configured"}
	}
	mode, err := a.ModeFor(group)
	if err != nil {
		return Subject{}, err
	}
	return a.authenticate(mode, r)
}

// authenticate is the M8 entry point: resolve the credential, then attach the grant set. The
// split between this and resolveSubject is the wave's whole revocation argument (C3): the subject
// is established once per request below, and the grants are read from the store once per request
// here — never snapshot at Issue time — so a grant added mid-session works on the next request and
// a revoked grant is dead when it is revoked. There is no in-process cache; a future one has to
// cover writes from both the UI and any future OIDC group sync.
//
// Anonymous subjects (off-mode requests with no credential) skip the read — there is no key to
// look up — and so does a wired-nil source. A source that fails is an error, not a silent empty
// set: dropping grants on a store hiccup would hand every member of a failed sub an empty fleet.
func (a *Authenticator) authenticate(mode Mode, r *http.Request) (Subject, error) {
	sub, err := a.resolveSubject(mode, r)
	if err != nil {
		return Subject{}, err
	}
	if sub.Authenticated() && sub.ID != "" && a.Grants != nil {
		namespaces, err := a.Grants(r.Context(), sub.ID)
		if err != nil {
			return Subject{}, err
		}
		// nil, not []string{}: a member with no grants and a non-member must stay distinguishable
		// to every caller that reads the field.
		if len(namespaces) > 0 {
			sub.Namespaces = namespaces
		}
	}
	return sub, nil
}

// resolveSubject establishes the subject for r under one mode — the credential half of what
// authenticate answers. Bearer is checked first: api.md §2.4 gives
// tokens their own path and their own rate-limit bucket, and a request carrying both a cookie and a
// token is a script, not a browser.
//
// ModeOff is the one exception, and it is the WP19 finding-3 rule: a stray Authorization header on
// an open route (/healthz, /readyz, /login…) must not re-open the gate. ModeOff's contract is
// "the only value that lets an unauthenticated request through", so the header is ignored and the
// request resolves anonymously — a stale proxy header or a client that always sends its token must
// not 401 the login page. (!mode.Accepts(KindToken) was the old spelling of the same test — every
// non-off mode accepts KindToken — but stated at the wrong level.) The rule is about the bearer
// header alone: under ModeOff the session stores are still consulted (WP58), because a cookie the
// app itself minted is the credential the off profile exists to obtain, not a stray one.
func (a *Authenticator) resolveSubject(mode Mode, r *http.Request) (Subject, error) {
	if r == nil {
		return Subject{}, ErrUnauthenticated
	}
	if tok := bearerToken(r); tok != "" && mode != ModeOff {
		sub, err := a.lookupToken(r.Context(), tok)
		if err != nil {
			a.event(KindToken, "denied")
			return Subject{}, err
		}
		a.event(KindToken, "success")
		return sub, nil
	}
	switch mode {
	case ModeOff:
		// WP58: WP19 finding 3 ignores the bearer *header* here — see the docblock — but a session
		// the app minted itself is not a stray header. Off mode means "no credential required", not
		// "credentials discarded": honour one when it is present, else resolve anonymously. Both
		// lookups are two-value, so an expired or absent cookie falls through, not errors.
		if sub, ok := a.Sessions.Lookup(r); ok {
			if err := csrf(r, sub); err != nil {
				return Subject{}, err
			}
			a.event(KindOIDC, "success")
			return sub, nil
		}
		if sub, ok := a.Sessions.LookupLocal(r); ok {
			if err := csrf(r, sub); err != nil {
				return Subject{}, err
			}
			a.event(KindLocal, "success")
			return sub, nil
		}
		return Anonymous(), nil
	case ModeToken:
		// Token-only: the bearer branch above already ran, so reaching here means no usable
		// Authorization header was present.
		return Subject{}, ErrUnauthenticated
	case ModeOIDC, ModeBoth:
		if sub, ok := a.Sessions.Lookup(r); ok {
			if err := csrf(r, sub); err != nil {
				return Subject{}, err
			}
			a.event(KindOIDC, "success")
			return sub, nil
		}
		if mode == ModeOIDC {
			a.event(KindOIDC, "denied")
			return Subject{}, ErrUnauthenticated
		}
		fallthrough // ModeBoth: no OIDC session, try the local path before giving up
	case ModeLocal:
		if sub, ok := a.Sessions.LookupLocal(r); ok {
			if err := csrf(r, sub); err != nil {
				return Subject{}, err
			}
			a.event(KindLocal, "success")
			return sub, nil
		}
		a.event(KindLocal, "denied")
		return Subject{}, ErrUnauthenticated
	default:
		return Subject{}, &AuthError{Cause: "unhandled mode " + string(mode)}
	}
}

// csrf enforces the X-Cmxweb header on cookie-authenticated writes (api.md §2.5). Token callers are
// exempt — a script is not a browser and cannot be CSRF'd — which is why the check takes the subject
// rather than the request alone.
func csrf(r *http.Request, sub Subject) error {
	if !isWrite(r.Method) || sub.Credential == KindToken {
		return nil
	}
	if r.Header.Get("X-Cmxweb") != "1" {
		return ErrCSRF
	}
	return nil
}

// isWrite reports whether a method mutates, which is what decides the CSRF check.
func isWrite(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// lookupToken resolves a Bearer value, tolerating a nil TokenStore on a --auth=oidc install that has
// no token source yet (v1: tokens come from internal/store in v1.1).
func (a *Authenticator) lookupToken(ctx context.Context, token string) (Subject, error) {
	if a.Tokens == nil {
		return Subject{}, ErrUnauthenticated
	}
	return a.Tokens.Lookup(ctx, token)
}

// event records one authentication outcome on cmxweb_auth_events_total (observability.md §1.2).
func (a *Authenticator) event(kind CredentialKind, result string) {
	metrics.IncAuthEvent(string(kind), result)
	if a.Logger == nil {
		return
	}
	a.Logger.Debug("auth event", slog.String("mode", string(kind)), slog.String("result", result))
}

// WriteError renders an auth failure, preferring the injected OnAuthError so internal/api's error
// envelope is the only one on the wire. The fallback writes the same dto shape for callers that
// build an Authenticator without one.
func (a *Authenticator) WriteError(w http.ResponseWriter, r *http.Request, err error) {
	if a.onAuthError != nil {
		a.onAuthError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(Status(err))
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"code": Code(err), "message": err.Error()},
	})
}

type ctxKey int

const subjectKey ctxKey = iota

// ContextWithSubject stores the authenticated subject on the request context.
func ContextWithSubject(r *http.Request, s Subject) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), subjectKey, s))
}

// SubjectFrom reads the subject the middleware stored. ok is false when the request never passed
// through the middleware — a wiring bug, not a runtime condition, and a handler should treat it as a
// 500 rather than log an empty actor.
func SubjectFrom(r *http.Request) (Subject, bool) {
	if r == nil {
		return Subject{}, false
	}
	s, ok := r.Context().Value(subjectKey).(Subject)
	return s, ok
}
