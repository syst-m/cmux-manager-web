package api

import (
	"net"
	"net/http"
	"strings"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// login.go — api.md §2.2 and §2.3, the three entry points that establish a credential — plus
// §2.8's logout (WP61), the one entry that ends it.
//
// They are implemented rather than stubbed because everything they need already exists in internal/auth
// and because they are the front door: an unimplemented /login means nothing behind it is reachable.
//
// The shape is asymmetric by design. The two OIDC routes answer 302 with a Location header — no body,
// because a browser following an authorization redirect has no use for JSON — while §2.3's local login
// is the only JSON auth endpoint in the spec: it takes dto.LoginLocalRequest and answers dto.LoginResult
// plus the session cookie, so a client can authenticate without a browser.
//
// All three are in the open group in auth's table even though openapi.yaml marks two of them
// x-auth-group: app: a login route behind the gate cannot authenticate anyone — the flow it belongs to
// is the one that produces the credential the gate checks. routes.go documents the same reasoning.

// handleLogin is GET /login (api.md §2.2): mint a state + PKCE verifier and 302 to freeidp's
// /authorize. The browser never holds an OIDC token — the code and verifier stay server-side, which is
// why this route is a redirect and not a JSON call.
func (r *Router) handleLogin(w http.ResponseWriter, req *http.Request) {
	if r.deps.Auth == nil || r.deps.Auth.OIDC == nil {
		notImplemented(w, req)
		return
	}
	// The destination is the path the gate redirected here from. openapi.yaml declares /login with
	// parameters: [] — the spec never names the parameter that carries it — so the handler reads
	// `returnTo`, after auth.LoginState's field, and the gap is in the WP6 FOLLOW-UPS.
	// sanitizeReturnTo (F-02) validates it before it reaches the state: an unvalidated value let an
	// attacker aim the whole flow at their own origin.
	loginURL, err := r.deps.Auth.OIDC.BeginLogin(sanitizeReturnTo(req.URL.Query().Get("returnTo")))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	w.Header().Set("Location", loginURL)
	w.WriteHeader(http.StatusFound)
}

// handleLoginCallback is GET /login/callback (api.md §2.2): exchange the code server-side, validate
// iss/aud, map claims to a role, set cmxweb_session, and 302 back to the intended path.
//
// The state is single-use (auth.TakeState deletes it before checking expiry), so a replayed callback
// fails at the state rather than at the token endpoint — which is the behaviour §2.2's "server-generated
// state" exists to provide.
func (r *Router) handleLoginCallback(w http.ResponseWriter, req *http.Request) {
	rp := r.deps.Auth.OIDC
	if r.deps.Auth == nil || rp == nil {
		notImplemented(w, req)
		return
	}
	q := req.URL.Query()
	code, state := q.Get("code"), q.Get("state")
	if code == "" || state == "" {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request",
			"both code and state are required on the callback")
		return
	}
	st, ok := rp.TakeState(state)
	if !ok {
		WriteErrorf(w, req, http.StatusUnauthorized, "invalid_state",
			"state is unknown, already used, or older than the callback window")
		return
	}
	tok, err := rp.Exchange(req.Context(), code, st.CodeVerifier)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	claims, err := rp.Verify(req.Context(), tok.IDToken)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	sub := rp.Subject(claims)
	if r.deps.Auth.Sessions == nil {
		notImplemented(w, req)
		return
	}
	if _, err := r.deps.Auth.Sessions.Issue(sub, w); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	// The same seam as handleLoginLocal: the OIDC callback resolves the subject the login
	// established and hands it to the audit write. The row is a GET today (no auditWrite wrapper, so
	// the call is a no-op), and it stays wired so the row is already named correctly the day
	// /login/callback becomes an audited write.
	r.setAuditSubject(req, sub)
	// Back to wherever the gate sent the browser from; "/" when login was reached directly.
	target := st.ReturnTo
	if target == "" {
		target = "/"
	}
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusFound)
}

// handleLoginLocal is POST /api/v1/login/local (api.md §2.3): bcrypt against the Secret's users, the
// always-working floor when freeidp is down. Failed attempts are rate-limited per (username, IP) —
// §14's 429 row — which is why the IP is part of the check rather than a log field.
func (r *Router) handleLoginLocal(w http.ResponseWriter, req *http.Request) {
	if r.deps.Auth == nil || r.deps.Auth.Local == nil {
		notImplemented(w, req)
		return
	}
	var body dto.LoginLocalRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	ip := r.clientIP(req)
	if !r.deps.Auth.Local.AllowAttempt(body.Username, ip) {
		// WP40: the 429 goes through writeRateLimited so it carries Retry-After (§14 and the
		// spec's 429 row both promised the header; no Go sent it). The wait is the time until
		// the oldest live failure leaves the 15-minute window — RetryAfter.
		writeRateLimited(w, req, r.deps.Auth.Local.RetryAfter(body.Username, ip),
			"too many failed attempts for this account and address (§14)")
		return
	}
	sub, err := r.deps.Auth.Local.Authenticate(body.Username, body.Password)
	if err != nil {
		r.deps.Auth.Local.RecordFailure(body.Username, ip)
		WriteAuthError(w, req, err)
		return
	}
	r.deps.Auth.Local.ClearFailures(body.Username, ip)
	if r.deps.Auth.Sessions == nil {
		notImplemented(w, req)
		return
	}
	if _, err := r.deps.Auth.Sessions.Issue(sub, w); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	// WP36: this POST is a write row, so the router's auditWrite wrapper builds its row from the
	// request — and the request passed the open gate anonymously: the subject below is the first one
	// this flow ever has. Hand it to the write so the row names the person who just logged in,
	// instead of serialising the actor as {} the way the pre-WP36 generic row did.
	r.setAuditSubject(req, sub)
	// The body is the credential's own summary — the cookie is set in the same response, and this is
	// what a non-browser client reads to confirm which identity it got.
	_ = writeDTO(w, req, http.StatusOK, dto.LoginResult{Username: sub.Username, Role: dto.Role(sub.Role)})
}

// handleLogout is POST /api/v1/logout (api.md §2.8, index row 40): end the caller's own session.
//
// The two halves F10's missing method names, done in one call via Sessions.Logout: the session row
// is revoked server-side — a captured cookie stops resolving — and the cmxweb_session cookie is
// expired in the same response. The route sits in the app group, so the caller is already past the
// gate with a resolved subject; a Bearer caller's logout still works, its Revoke is a no-op on the
// empty SessionID and the Clear writes a cookie the client may ignore. refreshOnUse runs before
// this handler and may have re-set the live cookie; the expired Set-Cookie written here wins
// because a browser applies Set-Cookie headers in order.
//
// The body reuses §2.3's dto.LoginResult — the ended credential's own summary — so a non-browser
// client can confirm which identity it dropped without a schema the DTO generator does not carry.
func (r *Router) handleLogout(w http.ResponseWriter, req *http.Request) {
	if r.deps.Auth == nil || r.deps.Auth.Sessions == nil {
		notImplemented(w, req)
		return
	}
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		// The app group's gate always stores a subject before the handler runs; a missing one is a
		// wiring bug and reports like every other handler-side failure (the same branch handleMe
		// carries).
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "no authenticated subject on the request")
		return
	}
	r.deps.Auth.Sessions.Logout(sub.SessionID, w)
	// auditWrite builds this POST's row from the pre-gate request; hand it the resolved subject the
	// way handleLoginLocal does, so the audit row names the user who logged out instead of
	// serialising the actor as {} (WP36's fix, same shape).
	r.setAuditSubject(req, sub)
	_ = writeDTO(w, req, http.StatusOK, dto.LoginResult{Username: sub.Username, Role: dto.Role(sub.Role)})
}

// sanitizeReturnTo validates the returnTo query parameter before it is stored in the login state
// (the audit's F-02: login.go stored it verbatim and handleLoginCallback 302'd to it, so an
// attacker-crafted /login?returnTo=https://evil.example/steal aimed the whole OIDC flow — and the
// session cookie set in the callback — at the attacker's origin).
//
// The rule is a whitelist: the value must be a root-relative path with no scheme, no protocol
// relative "//host" form, no backslash (browsers treat it as "/"), and no control characters —
// and it must match a path in auth.Default()'s set. Anything else falls back to "/", the home
// page. Note for the report: the table's path set covers /login*, /healthz*, /, /assets/* and
// /api/** — an SPA deep link (/sessions, /settings) does not match, so a returnTo naming one
// falls back to "/" rather than the deep link. That is the conservative side of the trade the
// report prescribes; widening the set is a follow-up if the SPA starts sending returnTo.
func sanitizeReturnTo(raw string) string {
	if raw == "" {
		return "/"
	}
	if raw[0] != '/' {
		return "/" // "evil.example/x" — no scheme test needed, it is not root-relative.
	}
	if strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, `\\`) {
		return "/"
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}
	if returnToKnown(raw) {
		return raw
	}
	return "/"
}

// returnToKnown reports whether path matches one of auth.Default()'s paths, treating `{…}` and a
// trailing `*` as wildcards over non-empty segments.
func returnToKnown(path string) bool {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	for _, row := range auth.Default() {
		pat := strings.Split(strings.Trim(row.Path, "/"), "/")
		if len(pat) != len(segs) {
			continue
		}
		ok := true
		for i, p := range pat {
			if p == segs[i] || strings.HasPrefix(p, "{") || p == "*" {
				continue
			}
			ok = false
			break
		}
		if ok {
			return true
		}
	}
	return false
}

// clientIP is the caller's address for the per-(username, IP) rate limit. X-Forwarded-For is read
// only when the direct peer is inside a configured trusted-proxy CIDR (Deps.TrustedProxies, the
// audit's F-03); otherwise the header is attacker-supplied text and the first entry becomes a
// per-request key that defeats the limit. The default — no proxies configured — is to never trust
// it, and the peer address alone.
func (r *Router) clientIP(req *http.Request) string {
	if fwd := req.Header.Get("X-Forwarded-For"); fwd != "" && r.peerTrusted(req) {
		if first := strings.TrimSpace(strings.Split(fwd, ",")[0]); first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return req.RemoteAddr
	}
	return host
}

// peerTrusted reports whether the direct peer of req is inside the router's trusted-proxy set.
func (r *Router) peerTrusted(req *http.Request) bool {
	if len(r.trustedProxies) == 0 {
		return false
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer == nil {
		return false
	}
	for _, block := range r.trustedProxies {
		if block.Contains(peer) {
			return true
		}
	}
	return false
}
