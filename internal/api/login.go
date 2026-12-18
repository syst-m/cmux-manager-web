package api

import (
	"net"
	"net/http"
	"strings"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
)

// login.go — api.md §2.2 and §2.3, the three entry points that establish a credential.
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
	loginURL, err := r.deps.Auth.OIDC.BeginLogin(req.URL.Query().Get("returnTo"))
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
	ip := clientIP(req)
	if !r.deps.Auth.Local.AllowAttempt(body.Username, ip) {
		WriteErrorf(w, req, http.StatusTooManyRequests, "rate_limited",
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
	// The body is the credential's own summary — the cookie is set in the same response, and this is
	// what a non-browser client reads to confirm which identity it got.
	_ = writeDTO(w, req, http.StatusOK, dto.LoginResult{Username: sub.Username, Role: dto.Role(sub.Role)})
}

// clientIP is the caller's address for the per-(username, IP) rate limit. X-Forwarded-For is read
// first because the Deployment sits behind a Service and a pod-local address would collapse every
// caller into one key; the first entry is the client, the rest are proxies.
func clientIP(req *http.Request) string {
	if fwd := req.Header.Get("X-Forwarded-For"); fwd != "" {
		if first := strings.TrimSpace(strings.Split(fwd, ",")[0]); first != "" {
			return first
		}
	}
	if host, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
		return host
	}
	return req.RemoteAddr
}
