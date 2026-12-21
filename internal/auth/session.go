package auth

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// CookieName is the session cookie's name — api.md §2.5 names it exactly, and the SPA, the handler
// and the manifest all have to agree, so it is a constant rather than a default argument.
const CookieName = "cmxweb_session"

// HeaderCSRF is the header api.md §2.5 requires on cookie-authenticated writes ("CSRF is covered by
// X-Cmxweb: 1, rejected server-side"). HeaderRequestID is the correlation id the mux mints per
// request and the error envelope echoes as requestId (api.md §1.3).
//
// HeaderRequestID is the single declaration of that header name: internal/api aliased its own
// second copy (WP27's F-09) to it. The value keeps the app's X-Cmxweb- family — the X-Cmxweb-
// prefix is what makes the header recognisable as this app's to a proxy or a scanner, and it is
// the value the response side shipped before the collapse, so nothing on the wire moves.
const (
	HeaderCSRF      = "X-Cmxweb"
	HeaderRequestID = "X-Cmxweb-Request-Id"
)

// SessionConfig is the cookie policy from api.md §2.5: 12h idle, 7d absolute, refresh-on-use.
type SessionConfig struct {
	// Idle is how long a session lives without being used; MaxAge in the cookie.
	Idle time.Duration
	// Absolute is the hard cap regardless of activity.
	Absolute time.Duration
	// Secure and SameSite are fixed by the doc (Secure, Lax) but kept as fields so a test can build
	// a non-TLS variant without editing production defaults.
	Secure   bool
	SameSite http.SameSite
}

// DefaultSessionConfig is api.md §2.5 verbatim: HttpOnly, Secure, SameSite=Lax, 12h idle / 7d
// absolute. Lax and not Strict because the OIDC callback is a top-level navigation from freeidp,
// which Strict would drop.
func DefaultSessionConfig() SessionConfig {
	return SessionConfig{
		Idle:     12 * time.Hour,
		Absolute: 7 * 24 * time.Hour,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
}

// Cookie builds the Set-Cookie value for a session id. HttpOnly is unconditional: api.md §2.2's
// threat model is "a leaked SPA bundle is not a credential", which requires the browser's JS to be
// unable to read the value.
func (c SessionConfig) Cookie(value string) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   int(c.Idle.Seconds()),
		Expires:  time.Now().Add(c.Idle),
		HttpOnly: true,
		Secure:   c.Secure,
		SameSite: c.SameSite,
	}
}

// session is one issued cookie. The kind is stored with it because the two credential paths
// (OIDC, local) share one cookie name and a request must be attributed to the path that issued it.
type session struct {
	subject   Subject
	issued    time.Time
	expiresAt time.Time
	lastUsed  time.Time
}

// SessionStore is the in-process session table: it issues cookies, resolves them back to subjects,
// and applies refresh-on-use.
//
// v1 keeps sessions in memory (plan.md: v1 is stateless apart from audit/config/leases, and those
// are internal/store's v1.1 problem). A restart logs everyone out, which is the documented v1
// behaviour and the reason the OIDC refresh token is requested with the offline_access scope — the
// server can mint a new session without a browser round-trip once store exists.
type SessionStore struct {
	cfg  SessionConfig
	mu   sync.RWMutex
	byID map[string]*session
}

// NewSessionStore returns an empty store with the default policy.
func NewSessionStore() *SessionStore {
	return NewSessionStoreConfig(DefaultSessionConfig())
}

// NewSessionStoreConfig is the injectable form (tests shorten the idle window instead of waiting).
func NewSessionStoreConfig(cfg SessionConfig) *SessionStore {
	if cfg.Idle <= 0 {
		cfg = DefaultSessionConfig()
	}
	return &SessionStore{cfg: cfg, byID: map[string]*session{}}
}

// Config exposes the policy so the router can set the cookie on a login response.
func (s *SessionStore) Config() SessionConfig { return s.cfg }

// Issue registers a session for sub and writes the cookie on w, returning the session id.
//
// The seed expiry is min(Idle, Absolute), not the absolute cap: §2.5's window is the idle window,
// and Refresh slides it up to the cap. Seeding at the cap would leave Refresh nowhere to slide to.
func (s *SessionStore) Issue(sub Subject, w http.ResponseWriter) (string, error) {
	id, err := NewSessionID()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	sub.SessionID = id
	s.mu.Lock()
	s.byID[id] = &session{
		subject:   sub,
		issued:    now,
		expiresAt: sessionDeadline(now, now, s.cfg),
		lastUsed:  now,
	}
	s.mu.Unlock()
	if w != nil {
		http.SetCookie(w, s.cfg.Cookie(id))
	}
	return id, nil
}

// NewSessionID mints a 32-byte hex session id (api.md §2.5 gives no format; hex over 32 bytes
// matches the token rule in §2.4 so one generator serves both).
func NewSessionID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Lookup resolves an OIDC-issued cookie on r. It is the path --auth=oidc consults.
func (s *SessionStore) Lookup(r *http.Request) (Subject, bool) { return s.lookupKind(r, KindOIDC) }

// LookupLocal resolves a cookie issued by POST /api/v1/login/local (api.md §2.3).
func (s *SessionStore) LookupLocal(r *http.Request) (Subject, bool) {
	return s.lookupKind(r, KindLocal)
}

func (s *SessionStore) lookupKind(r *http.Request, kind CredentialKind) (Subject, bool) {
	if r == nil {
		return Subject{}, false
	}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return Subject{}, false
	}
	s.mu.RLock()
	sess, ok := s.byID[c.Value]
	s.mu.RUnlock()
	if !ok || sess.subject.Credential != kind {
		return Subject{}, false
	}
	now := time.Now().UTC()
	if now.After(sess.expiresAt) {
		s.Revoke(c.Value)
		return Subject{}, false
	}
	return sess.subject, true
}

// sessionDeadline is §2.5's window: min(now+Idle, issued+Absolute). Now measures the current moment
// (issue time, or the last use); the issued term is the hard cap that holds regardless of activity.
func sessionDeadline(now, issued time.Time, cfg SessionConfig) time.Time {
	if idle := now.Add(cfg.Idle); idle.Before(issued.Add(cfg.Absolute)) {
		return idle
	}
	return issued.Add(cfg.Absolute)
}

// Refresh applies refresh-on-use (api.md §2.5): the idle window slides forward on every accepted
// request — newExpiry = min(now+Idle, issued+Absolute) — up to the absolute cap. It extends, never
// shortens: a session refreshed late is never pulled back under a deadline it had already outlived.
// The router calls it after a successful authentication so a long-lived browser session does not
// expire mid-session, and it re-sets the cookie so the browser's MaxAge keeps tracking the window.
func (s *SessionStore) Refresh(r *http.Request, w http.ResponseWriter) {
	if r == nil {
		return
	}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return
	}
	s.mu.Lock()
	sess, ok := s.byID[c.Value]
	if ok {
		now := time.Now().UTC()
		sess.lastUsed = now
		if exp := sessionDeadline(now, sess.issued, s.cfg); exp.After(sess.expiresAt) {
			sess.expiresAt = exp
		}
	}
	s.mu.Unlock()
	if ok && w != nil {
		http.SetCookie(w, s.cfg.Cookie(c.Value))
	}
}

// Revoke drops one session (logout, or a credential whose role changed under it).
func (s *SessionStore) Revoke(id string) {
	s.mu.Lock()
	delete(s.byID, id)
	s.mu.Unlock()
}

// Clear expires the cookie on the client without touching the store's other sessions — the logout
// response.
func (s *SessionStore) Clear(w http.ResponseWriter) {
	if w == nil {
		return
	}
	c := s.cfg.Cookie("")
	c.MaxAge = -1
	c.Expires = time.Unix(0, 0)
	http.SetCookie(w, c)
}

// Logout ends one session — the combined method F10 names as missing: the server half Revoke does
// and the client half Clear does, in one call. Both halves or neither. Revoke alone expires the
// session but hands the browser back a cookie that still resolves for anything that did not call
// this; Clear alone is the bug F10 described — a logout that only cleans up the browser while the
// session stays valid server-side until its idle timeout.
func (s *SessionStore) Logout(id string, w http.ResponseWriter) {
	s.Revoke(id)
	s.Clear(w)
}

// Len reports the live session count (a metric hook and a test affordance).
func (s *SessionStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byID)
}
