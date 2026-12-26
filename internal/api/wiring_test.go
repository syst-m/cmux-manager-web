package api

// wiring_test.go — the two WP16 wiring fixes (wiring-audit findings 2 and 3), each pinned by the
// observation the fix exists to produce:
//
//	finding 2   cmxweb_actions_total never moved: IncAction had no caller. The audit write path
//	            (store.AuditRepository.Append) had none either — the audit repository only ever
//	            answered List. Both are now driven from one helper, so the test asserts the two
//	            sinks agree: the counter's action/actor/session labels equal the audit event's own
//	            action, actor and session for every implemented mutation.
//	finding 3   SessionStore.Refresh was never called: an authenticated session's idle window never
//	            slid and no response ever re-set the cookie. The test drives a cookie-authenticated
//	            request loop through the router and asserts the window actually moves (the session
//	            dies at last-use+Idle, not at issue time) and every accepted response re-sends
//	            Set-Cookie — and that neither happens on a request the gate rejects.
//
// The fixtures here are deliberately the real ones — a memory Store, a lease.Issuer over it, a fake
// clientset with one pod — because the fixes live in the production wiring the handlers call.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// wp16Session is the session the lease mutations in TestActionCounterTracksTheAuditWritePath target —
// the pod name doubles as the session id, and the label values below key off it.
const wp16Session = "sess-wp16"

// wp16Series is the set of (action, session) label pairs the five implemented mutation handlers owe
// cmxweb_actions_total. actor is fixed at "tester" for every one — the fixture's bearer-token owner.
// The token events carry no target session (§6.2: session is the target, absent for
// namespace-level events), so their session label is empty.
var wp16Series = []struct{ action, session string }{
	{"lease.issue", wp16Session},
	{"lease.rotate", wp16Session},
	{"lease.revoke", wp16Session},
	{"auth.token.create", ""},
	{"auth.token.delete", ""},
}

// actionTotal reads cmxweb_actions_total for one label triple. The metric lives in the process
// registry shared by every test in the package, so the test reads it as a delta rather than an
// absolute — this function creates the series at 0 if nothing has written it yet.
func actionTotal(actor, action, session string) float64 {
	return testutil.ToFloat64(metrics.ActionsTotal.WithLabelValues(action, actor, session))
}

// TestActionCounterTracksTheAuditWritePath is finding 2's test. It performs the five implemented
// mutations once each, then asserts two things about the same window:
//
//   - the counter moved by exactly one for each of the five label triples — so no mutation is
//     uncalled and no read path increments by accident; and
//   - the audit log carries exactly one event per mutation whose action/actor/session are the very
//     values the counter was keyed on — metrics.IncAction's contract ("matches the audit event's
//     action field exactly") holds by construction.
//
// The four read-only requests between the mutations and the cross-check are the negative case: a GET
// that performs no mutation must not increment anything.
func TestActionCounterTracksTheAuditWritePath(t *testing.T) {
	router, token := newWiringRouter(t)

	before := make(map[[2]string]float64, len(wp16Series))
	for _, s := range wp16Series {
		before[[2]string{s.action, s.session}] = actionTotal("tester", s.action, s.session)
	}

	// The five mutations, each once.
	issue := doBody(router, http.MethodPost, "/api/v1/sessions/"+wp16Session+"/leases", token, `{"ttl":"12h"}`)
	if issue.Code != http.StatusCreated {
		t.Fatalf("POST …/leases = %d, want 201: %s", issue.Code, truncate(issue.Body.String()))
	}
	var issued dto.Lease
	if err := json.Unmarshal(issue.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode issue response: %v", err)
	}

	rotatedRec := doBody(router, http.MethodPost, "/api/v1/leases/"+issued.LeaseID+":rotate", token, `{"ttl":"24h"}`)
	if rotatedRec.Code != http.StatusOK {
		t.Fatalf("POST …:rotate = %d, want 200: %s", rotatedRec.Code, truncate(rotatedRec.Body.String()))
	}
	var rotated dto.Lease
	if err := json.Unmarshal(rotatedRec.Body.Bytes(), &rotated); err != nil {
		t.Fatalf("decode rotate response: %v", err)
	}

	revokeRec := doBody(router, http.MethodPost, "/api/v1/leases/"+rotated.LeaseID+":revoke", token, `{"reason":"wp16"}`)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("POST …:revoke = %d, want 200: %s", revokeRec.Code, truncate(revokeRec.Body.String()))
	}

	created := doBody(router, http.MethodPost, "/api/v1/users/tester/tokens", token, `{}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("POST /users/tester/tokens = %d, want 201: %s", created.Code, truncate(created.Body.String()))
	}
	var tokenResult dto.TokenCreateResult
	if err := json.Unmarshal(created.Body.Bytes(), &tokenResult); err != nil {
		t.Fatalf("decode token-create response: %v", err)
	}

	deleted := doBody(router, http.MethodDelete, "/api/v1/users/tester/tokens/"+tokenResult.ID, token, "")
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("DELETE …/tokens/%s = %d, want 204: %s", tokenResult.ID, deleted.Code, truncate(deleted.Body.String()))
	}

	// The negative case: pure reads in the same window must not move the counter.
	for _, path := range []string{"/api/v1/sessions", "/api/v1/me", "/api/v1/audit", "/api/v1/users"} {
		if rec := doBody(router, http.MethodGet, path, token, ""); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200: %s", path, rec.Code, truncate(rec.Body.String()))
		}
	}

	for _, s := range wp16Series {
		delta := actionTotal("tester", s.action, s.session) - before[[2]string{s.action, s.session}]
		if delta != 1 {
			t.Errorf("cmxweb_actions_total{action=%q, actor=%q, session=%q} moved by %v across the five mutations, want exactly 1",
				s.action, "tester", s.session, delta)
		}
	}

	// The cross-check: the counter's labels equal the audit event's own fields.
	auditRec := doBody(router, http.MethodGet, "/api/v1/audit", token, "")
	if auditRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/audit = %d, want 200", auditRec.Code)
	}
	var audit dto.AuditListResponse
	if err := json.Unmarshal(auditRec.Body.Bytes(), &audit); err != nil {
		t.Fatalf("decode audit response: %v", err)
	}
	for _, s := range wp16Series {
		var matches []dto.AuditEntry
		for _, ev := range audit.Items {
			if ev.Actor.ID == "tester" && ev.Action == s.action {
				matches = append(matches, ev)
			}
		}
		if len(matches) != 1 {
			t.Errorf("audit log carries %d events for action %q by tester, want exactly 1", len(matches), s.action)
			continue
		}
		ev := matches[0]
		if ev.Actor.ID != "tester" {
			t.Errorf("event actor = %q, want tester", ev.Actor.ID)
		}
		if ev.Actor.Via != string(auth.KindToken) {
			t.Errorf("event actor_mode = %q, want %q (the credential the actor authenticated with)",
				ev.Actor.Via, auth.KindToken)
		}
		switch {
		case s.session == "" && ev.SessionID != nil:
			t.Errorf("event for %q carries sessionId %q, want none — session is the target, and a token op has none",
				s.action, *ev.SessionID)
		case s.session != "" && (ev.SessionID == nil || *ev.SessionID != s.session):
			got := "<absent>"
			if ev.SessionID != nil {
				got = *ev.SessionID
			}
			t.Errorf("event for %q carries sessionId %q, want %q — the counter's session label must match the audit event",
				s.action, got, s.session)
		}
	}
}

// TestRecordActionNilStoreKeepsTheSinksConsistent is WP20 finding 3's test: recordAction
// incremented cmxweb_actions_total before its `r.deps.Store == nil` check, so a nil-Store
// configuration counted actions the audit log never carried — the drift the
// "matches the audit event's action field exactly" contract exists to prevent. The decision this
// package took: the metric is gated on the same store as the audit append, so the pair of sinks
// agrees in every configuration — every counted action is an audited one, and vice versa.
//
// The test drives the three lease mutations through a router wired with Issuer and Kube but no
// Store. Pre-fix, each mutation moved the counter by one while the log stayed empty. Post-fix the
// deltas must be zero — and the 501 on /api/v1/audit at the end is what makes that zero a
// consistent pair of absent sinks rather than a lost increment: the audit surface is provably not
// there to carry the events the counter (correctly) no longer counts.
func TestRecordActionNilStoreKeepsTheSinksConsistent(t *testing.T) {
	router, token := newNoStoreRouter(t)

	before := map[string]float64{}
	for _, action := range []string{"lease.issue", "lease.rotate", "lease.revoke"} {
		before[action] = actionTotal("tester", action, wp20NoStoreSession)
	}

	issued := doBody(router, http.MethodPost, "/api/v1/sessions/"+wp20NoStoreSession+"/leases", token, `{"ttl":"12h"}`)
	if issued.Code != http.StatusCreated {
		t.Fatalf("POST …/leases = %d, want 201: %s", issued.Code, truncate(issued.Body.String()))
	}
	var first dto.Lease
	if err := json.Unmarshal(issued.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode issue response: %v", err)
	}

	rotated := doBody(router, http.MethodPost, "/api/v1/leases/"+first.LeaseID+":rotate", token, `{"ttl":"24h"}`)
	if rotated.Code != http.StatusOK {
		t.Fatalf("POST …:rotate = %d, want 200: %s", rotated.Code, truncate(rotated.Body.String()))
	}
	var second dto.Lease
	if err := json.Unmarshal(rotated.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode rotate response: %v", err)
	}

	revoked := doBody(router, http.MethodPost, "/api/v1/leases/"+second.LeaseID+":revoke", token, `{"reason":"wp20"}`)
	if revoked.Code != http.StatusOK {
		t.Fatalf("POST …:revoke = %d, want 200: %s", revoked.Code, truncate(revoked.Body.String()))
	}

	// The three mutations really happened (the status codes above), so the counter deltas over
	// the same window pin the gate: with no store behind the audit append, none of the three
	// actions may be counted anywhere.
	for _, action := range []string{"lease.issue", "lease.rotate", "lease.revoke"} {
		delta := actionTotal("tester", action, wp20NoStoreSession) - before[action]
		if delta != 0 {
			t.Errorf("cmxweb_actions_total{action=%q, actor=%q, session=%q} moved by %v on the nil-Store router, want 0 — "+
				"the metric must be gated on the same store as the audit append (WP20 finding 3)",
				action, "tester", wp20NoStoreSession, delta)
		}
	}

	// The control that makes the zero consistent: the audit surface is absent by its own guard,
	// so there is no log the counter could be drifting from.
	auditRec := doBody(router, http.MethodGet, "/api/v1/audit", token, "")
	if auditRec.Code != http.StatusNotImplemented {
		t.Fatalf("GET /api/v1/audit on the nil-Store router = %d, want 501: %s",
			auditRec.Code, truncate(auditRec.Body.String()))
	}
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(auditRec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode audit envelope: %v", err)
	}
	if env.Error.Code != "not_implemented" {
		t.Errorf("audit envelope code = %q, want not_implemented", env.Error.Code)
	}
}

// TestAuthenticatedRequestsSlideTheIdleWindow is finding 3's test. A session store on a 1s/5s policy
// backs the router; the slider session is hit every 400ms for two seconds, which is six *uses*.
// Refresh-on-use means the window slides on each use, so:
//
//   - every accepted response must re-set the cookie (the bug the audit found: no Set-Cookie ever);
//   - after the last use the session must die at last-use+1s — the probe at +1.3s must be a 401.
//
// Pre-fix, the window never moved: the hits all pass (the absolute cap has not been reached) but the
// final probe answers 200 — the session still lives at issue-time+3.3s. The failed-auth probe up
// front is the negative case: a request the gate rejects must neither refresh nor leak a Set-Cookie.
func TestAuthenticatedRequestsSlideTheIdleWindow(t *testing.T) {
	sessions := auth.NewSessionStoreConfig(auth.SessionConfig{
		Idle:     time.Second,
		Absolute: 5 * time.Second,
		Secure:   false, // httptest is not TLS; the policy is the point, not the flags
	})
	a, err := auth.New(auth.Config{Auth: "oidc", AuthMetrics: "none", OnAuthError: WriteAuthError})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	a.Sessions = sessions
	slider, err := sessions.Issue(auth.Subject{ID: "u1", Username: "alice", Role: auth.RoleAdmin, Credential: auth.KindOIDC}, nil)
	if err != nil {
		t.Fatalf("Sessions.Issue: %v", err)
	}
	router, err := NewRouter(Deps{Auth: a, Kube: newTestKube(t)})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// The negative case first: an unknown cookie is a failed authentication. It must 401 without
	// sliding anything and without leaking a Set-Cookie the refresh wrapper only owes accepted requests.
	failed := doCookie(router, "definitely-not-a-session-id")
	if failed.Code != http.StatusUnauthorized {
		t.Fatalf("request with an unknown session cookie = %d, want 401", failed.Code)
	}
	if sc := failed.Header().Get("Set-Cookie"); sc != "" {
		t.Errorf("failed authentication re-set the cookie (%q); refresh must run after the gate, not before it", sc)
	}

	// Six uses at 400ms intervals. Each must be a 200 (the window keeps sliding ahead of it) and
	// each must re-set the cookie — the observation the fix exists to produce.
	for i := range 6 {
		rec := doCookie(router, slider)
		if rec.Code != http.StatusOK {
			t.Fatalf("cookie hit %d at ~%.1fs = %d, want 200: %s", i, float64(i)*0.4, rec.Code, truncate(rec.Body.String()))
		}
		if sc := rec.Header().Get("Set-Cookie"); sc == "" {
			t.Errorf("cookie hit %d at ~%.1fs answered 200 with no Set-Cookie — Refresh never re-set the session cookie (finding 3)",
				i, float64(i)*0.4)
		}
		if i < 5 {
			time.Sleep(400 * time.Millisecond)
		}
	}

	// The window moved: the last use was at ~2.0s, so the session must be dead at ~3.3s —
	// last-use+Idle. Pre-fix it still answers 200 here: nothing ever moved its window off the
	// issue-time deadline.
	time.Sleep(1300 * time.Millisecond)
	probe := doCookie(router, slider)
	if probe.Code != http.StatusUnauthorized {
		t.Errorf("probe at ~3.3s = %d, want 401 — the idle window never slid (it should have died at last-use+1s = ~3.0s)",
			probe.Code)
	}
	if sc := probe.Header().Get("Set-Cookie"); sc != "" {
		t.Errorf("the expired probe re-set the cookie (%q); a rejected request must not refresh", sc)
	}
	if n := sessions.Len(); n != 0 {
		t.Errorf("Len() = %d after the probe, want 0 — the gate's expired lookup must have lazily revoked the slider", n)
	}
}

// ——— fixtures ———

// newWiringRouter is router_test.go's newTestRouter with the write path wired: a memory Store, a
// lease.Issuer over the store's lease repository, and a fake clientset holding the one pod the
// lease handlers resolve. The tester account is also a local user so token creation can inherit a
// role (§9.2: an unset role inherits the account's).
func newWiringRouter(t *testing.T, extra ...runtime.Object) (*Router, string) {
	t.Helper()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name:       wp16Session,
		Namespace:  kube.DefaultNamespace,
		UID:        "uid-" + wp16Session,
		Generation: 1,
	}}
	return newRouterFixture(t, append([]runtime.Object{pod}, extra...)...)
}

// newRouterFixture is newWiringRouter minus the sess-wp16 pod: the same token-authenticated,
// Store-and-Issuer-wired router over whatever objects the caller puts in the fake clientset. The
// list tests use it directly so their pod set is exactly the one they declare.
func newRouterFixture(t *testing.T, objects ...runtime.Object) (*Router, string) {
	t.Helper()
	router, token, _ := buildFixtureWithLeases(t, store.NewMemory(), objects...)
	return router, token
}

// newRouterFixtureWithLeases is newRouterFixture plus the issuer's lease repository — for the test
// that must seed a row the current API can no longer write (F131: a pre-F120 row stored under the
// StatefulSet's name), into the very repository the handler's Issuer reads.
func newRouterFixtureWithLeases(t *testing.T, objects ...runtime.Object) (*Router, string, lease.Repository) {
	t.Helper()
	return buildFixtureWithLeases(t, store.NewMemory(), objects...)
}

// wp20NoStoreSession is the session the nil-Store configuration (finding 3's test) targets. Its
// own name keeps the actions_total series clear of wp16Series's, so the two tests can each read
// deltas over the shared process registry under any run order.
const wp20NoStoreSession = "sess-wp20"

// newNoStoreRouter is finding 3's fixture: the same token-authenticated router over the sess-wp20
// pod, with the Issuer wired so the lease mutations are real — but the Store dep left nil, the
// configuration Deps allows and NewRouter accepts. The audit sink is then absent by the same
// check recordAction makes, and the lease routes answer from the Issuer's own repository.
func newNoStoreRouter(t *testing.T) (*Router, string) {
	t.Helper()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name:       wp20NoStoreSession,
		Namespace:  kube.DefaultNamespace,
		UID:        "uid-" + wp20NoStoreSession,
		Generation: 1,
	}}
	return buildFixture(t, nil, pod)
}

// buildFixture is the shared body of the fixtures: the token-authenticated router over the objects
// the caller declares, discarding the issuer repository buildFixtureWithLeases hands back.
func buildFixture(t *testing.T, st store.Store, objects ...runtime.Object) (*Router, string) {
	t.Helper()
	router, token, _ := buildFixtureWithLeases(t, st, objects...)
	return router, token
}

// buildFixtureWithLeases is buildFixture's body, with the issuer's own lease repository returned
// as the third value. st is the router's Store dep — the memory Store in the write-path fixtures,
// nil in the nil-Store configuration. The lease issuer always runs over its own memory repository,
// so the lease routes are real in both configurations. With a Store, the fixture also carries M8's
// wiring — the per-request Grants closure and the tester's own user row and cmux-u-tester grant —
// so the users reads answer from the table the way production's do.
func buildFixtureWithLeases(t *testing.T, st store.Store, objects ...runtime.Object) (*Router, string, lease.Repository) {
	t.Helper()

	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{
		ID:        "tok_test",
		Owner:     "tester",
		Role:      auth.RoleAdmin,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	// The budget is set so the fixture carries §14's limiter in the production shape rather than
	// the disabled zero value: a local-credentials failure budget of 5 per 15 minutes. Nothing
	// else in the suite spends more than a couple of failed logins per fixture, and the honest
	// configuration is the one that lets the 429's Retry-After pin (response_test.go) run through
	// the real endpoint instead of only through writeRateLimited's unit pin.
	localCfg := auth.DefaultLocalConfig()
	localCfg.Users = []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
	}
	authenticator, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError,
		Local: localCfg,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	if st != nil {
		// M8/WP101: buildDeps' shape, the same one — the grant set resolves per request from
		// the store's binding rows, and the tester account holds its users-table row and default
		// grant so the four read paths see what production wires them to. (The nil-Store fixture
		// skips all of it, which is the configuration those rows guard against.)
		authenticator.Grants = func(ctx context.Context, sub string) ([]string, error) {
			grants, err := st.Namespaces().ListForSub(ctx, sub)
			if err != nil {
				return nil, err
			}
			out := make([]string, len(grants))
			for i, g := range grants {
				out[i] = g.Namespace
			}
			return out, nil
		}
		seedCtx := context.Background()
		if err := st.Users().Upsert(seedCtx, store.User{
			ID: "tester", Username: "tester", Source: "local", Sub: "tester",
			Role: store.Role(auth.RoleAdmin), PasswordHash: "*",
		}); err != nil {
			t.Fatalf("seed the tester user row: %v", err)
		}
		if err := st.Namespaces().Put(seedCtx, store.NamespaceGrant{
			Namespace: "cmux-u-tester", Sub: "tester", Username: "tester",
		}); err != nil {
			t.Fatalf("seed the tester namespace grant: %v", err)
		}
	}
	issuerRepo := store.NewMemory()
	issuer, err := lease.NewIssuer(lease.Config{}, issuerRepo.Leases())
	if err != nil {
		t.Fatalf("lease.NewIssuer: %v", err)
	}
	clientset, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace},
		fake.NewSimpleClientset(objects...))
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := clientset.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	router, err := NewRouter(Deps{Auth: authenticator, Kube: clientset, Issuer: issuer, Store: st})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, raw, issuerRepo.Leases()
}

// doBody runs one authenticated request with a JSON body through the full chain the way http.Server
// would, returning the recorder.
func doBody(router *Router, method, path, token, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	router.ServeHTTP(rec, req)
	return rec
}

// doCookie runs one cookie-authenticated GET through the full chain.
func doCookie(router *Router, sessionID string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: sessionID})
	router.ServeHTTP(rec, req)
	return rec
}
