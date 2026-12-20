package api

// leases_test.go — actorFrom and actorOf, the naming half of WP36.
//
// The defect this package fixes was visible in the JSON and invisible in the struct: a subject-less
// request audited as `"actor": {}` because actorFrom's !ok arm returned ("", "") and the enum
// openapi.yaml declares for the audit actor had no member "" could name. So the tests below assert
// the serialised form — each case is projected through store.AuditDTO, the projection the GET
// /api/v1/audit handler itself uses, and compared as JSON — not just the Go tuple.
//
// The vacuous version of this test asserts actorFrom(req) == ("", "") when there is no subject.
// That is the pre-fix behaviour restated as an expectation, and it would have passed before the
// fix too. The no-subject cases here assert ("", "none") and `{"via":"none"}` instead.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// actorJSON marshals an (actor, mode) pair the way the wire carries it: store.AuditDTO projects the
// pair onto dto.AuditActor{ID: actor, Username: actor, Via: mode} and the field tags decide which
// keys survive. This is the same route the API's own audit list takes.
func actorJSON(t *testing.T, actor, mode string) string {
	t.Helper()
	out, err := json.Marshal(store.AuditDTO(logx.AuditEvent{Actor: actor, ActorMode: mode}).Actor)
	if err != nil {
		t.Fatalf("marshal audit actor: %v", err)
	}
	return string(out)
}

// reqWithSubject is a request the gate has already seen: the subject sits on its context the way
// auth.Middleware's ContextWithSubject puts it.
func reqWithSubject(sub auth.Subject) *http.Request {
	return auth.ContextWithSubject(httptest.NewRequest(http.MethodPost, "/api/v1/sessions/s/leases", nil), sub)
}

// TestActorFrom covers the four credential cases the spec names — oidc, local, token — plus the
// anonymous one that was broken, in the three shapes it arrives in: no subject on the context at
// all, the gate's own auth.Anonymous() answer, and a zero Subject (authenticated in shape only).
func TestActorFrom(t *testing.T) {
	cases := []struct {
		name      string
		req       *http.Request
		wantActor string
		wantMode  string
		wantJSON  string
	}{
		{
			name: "oidc subject", req: reqWithSubject(auth.Subject{ID: "ada", Credential: auth.KindOIDC}),
			wantActor: "ada", wantMode: "oidc",
			wantJSON: `{"id":"ada","username":"ada","via":"oidc"}`,
		},
		{
			name: "local subject", req: reqWithSubject(auth.Subject{ID: "linus", Credential: auth.KindLocal}),
			wantActor: "linus", wantMode: "local",
			wantJSON: `{"id":"linus","username":"linus","via":"local"}`,
		},
		{
			name: "token subject", req: reqWithSubject(auth.Subject{ID: "tok-owner", Credential: auth.KindToken}),
			wantActor: "tok-owner", wantMode: "token",
			wantJSON: `{"id":"tok-owner","username":"tok-owner","via":"token"}`,
		},
		{
			// The broken case. The gate never saw the request: a direct handler call in a unit test,
			// or any wiring that skips the middleware.
			name: "no subject on the request", req: httptest.NewRequest(http.MethodPost, "/x", nil),
			wantActor: "", wantMode: "none",
			wantJSON: `{"via":"none"}`,
		},
		{
			// The gate's own anonymous answer: the open group in ModeOff. Same fact as the case
			// above — no credential named the caller — so the same name it must get.
			name: "anonymous subject", req: reqWithSubject(auth.Anonymous()),
			wantActor: "", wantMode: "none",
			wantJSON: `{"via":"none"}`,
		},
		{
			// A zero Subject: Authenticated() is false by its own rule. The mode must still be
			// nameable — "" is not an enum member.
			name: "zero subject", req: reqWithSubject(auth.Subject{}),
			wantActor: "", wantMode: "none",
			wantJSON: `{"via":"none"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			actor, mode := actorFrom(tc.req)
			if actor != tc.wantActor || mode != tc.wantMode {
				t.Errorf("actorFrom = (%q, %q), want (%q, %q)", actor, mode, tc.wantActor, tc.wantMode)
			}
			if got := actorJSON(t, actor, mode); got != tc.wantJSON {
				t.Errorf("actorFrom serialised = %s, want %s", got, tc.wantJSON)
			}
			// The invariant that makes the fourth case non-vacuous: neither arm may return an
			// empty mode. This is the hand-forward's contract on actorFrom.
			if mode == "" {
				t.Errorf("actorFrom returned an empty mode — via: \"\" is not a member of the declared enum")
			}
		})
	}
}

// TestActorOf is the explicit-subject form: same derivation, no request. The case that motivated it
// is the login — the subject Local.Authenticate returns carries the username as ID and KindLocal as
// the credential, which is exactly what the post-fix login.local audit row must name.
func TestActorOf(t *testing.T) {
	actor, mode := actorOf(auth.Subject{ID: "frank", Username: "frank", Credential: auth.KindLocal})
	if actor != "frank" || mode != "local" {
		t.Errorf("actorOf(login subject) = (%q, %q), want (\"frank\", \"local\")", actor, mode)
	}
	if got := actorJSON(t, actor, mode); got != `{"id":"frank","username":"frank","via":"local"}` {
		t.Errorf("actorOf(login subject) serialised = %s", got)
	}
	// The anonymous and zero shapes agree with actorFrom's arms by construction — actorOf is the
	// derivation both forms share.
	if a, m := actorOf(auth.Anonymous()); a != "" || m != string(auth.KindNone) {
		t.Errorf("actorOf(auth.Anonymous()) = (%q, %q), want (\"\", \"none\")", a, m)
	}
}
