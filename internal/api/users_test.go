package api

// users_test.go — WP28's coverage of api.md §9: the whoami read, the user list, the role write, and the
// API-token CRUD; WP101 added the namespace-grant routes to it.
//
// The role write was the one piece of §9 WP28 implements, so the tests around it are written as a
// contract rather than a smoke test: the response is the account re-read from the store (not the
// request echoed back), the body's message lands in the audit entry, ?dryRun=true answers a plan without
// touching the store, and every rejection path answers with its own §1.3 code. The losslessness test was
// the direct answer to the stub comment's objection — SetUsers replaced the whole list — and M8 kept it
// meaningful: the write is now Users().SetRole, and what it must not damage is every other row.
//
// M8 (WP101) moved the read and the write onto store.Users(), so the fixture seeds the table the way
// buildDeps does — and with the row id and sub pinned to the username, so the identity assertions below
// mean the same thing they meant on the LocalUsers read path. The grant routes get the same treatment:
// CRUD plus the idempotent re-assert, the validation and 404 arms, the dry-run, and the audit rows.
//
// The token routes are covered through the same fixture because handleMe and handleUsers read the token
// store too: the count on a user and the value returned once at creation are the two places §2.4's
// "hashed, shown once" rule is observable in a response.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// ——— fixtures ———

// newAuthRouter is buildFixture's body with the Authenticator as the parameter instead of the
// one-account default: the same kube client and memory Store, so a test can exercise a router whose
// local-user list or token source differs from the fixture's without rebuilding the rest of the wiring.
func newAuthRouter(t *testing.T, a *auth.Authenticator) (*Router, *store.Memory) {
	t.Helper()
	st := store.NewMemory()
	clientset, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace}, fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := clientset.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	router, err := NewRouter(Deps{Auth: a, Kube: clientset, Store: st})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, st
}

// usersRouter is newAuthRouter over an arbitrary local-user list. The first account in the list owns the
// admin token the requests authenticate with, so a role write on any later account is a write on a
// different subject than the one performing it — which is what makes the audit row's actor meaningful.
func usersRouter(t *testing.T, users []auth.LocalUser) (*Router, string, *store.Memory) {
	t.Helper()
	// The token belongs to the first account in the list, so a role write on any later account is a write on
	// a different subject than the one performing it. With no accounts at all the token is owned by a name
	// the list does not contain — the shape of a token whose account left, which the projection still answers.
	owner := "tester"
	if len(users) > 0 {
		owner = users[0].Username
	}
	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{
		ID: "tok_test", Owner: owner, Role: auth.RoleAdmin, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	a, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError,
		Local: auth.LocalConfig{Users: users},
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	router, st := newAuthRouter(t, a)
	// M8 wiring, the same closure shape main.go's buildDeps installs: the grant set resolves per
	// request from the store's binding rows, so a test seeds grants through the store and the
	// subject authenticate builds carries them.
	a.Grants = func(ctx context.Context, sub string) ([]string, error) {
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
	// The buildDeps seed, so the table is not empty when handleUsers reads it — with the id and the
	// sub pinned to the username rather than buildDeps' minted u_xxx / empty, which keeps the
	// identity assertions below exact on both read surfaces.
	ctx := context.Background()
	for _, u := range users {
		if err := st.Users().Upsert(ctx, store.User{
			ID:           u.Username,
			Username:     u.Username,
			DisplayName:  u.DisplayName,
			Email:        u.Email,
			Source:       "local",
			Sub:          u.Username,
			Role:         store.Role(u.Role),
			PasswordHash: u.PasswordHash,
		}); err != nil {
			t.Fatalf("seed user %s: %v", u.Username, err)
		}
	}
	return router, raw, st
}

// seedGrants writes namespace bindings for one subject through the store — the write path the grant
// routes and login.go's seed share, used directly where a test wants grants without a request.
func seedGrants(t *testing.T, st store.Store, sub string, namespaces ...string) {
	t.Helper()
	ctx := context.Background()
	for _, ns := range namespaces {
		if err := st.Namespaces().Put(ctx, store.NamespaceGrant{
			Namespace: ns,
			Sub:       sub,
			Username:  sub,
		}); err != nil {
			t.Fatalf("seed grant %s/%s: %v", sub, ns, err)
		}
	}
}

// noStoreRouter is newAuthRouter on the one axis it varies: no Store. The shape Deps allows that
// production never builds — every real router has a store — and the shape the users table's guards
// are written against: Store == nil answers 501 rather than dereferencing.
func noStoreRouter(t *testing.T, a *auth.Authenticator) *Router {
	t.Helper()
	clientset, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace}, fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := clientset.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	router, err := NewRouter(Deps{Auth: a, Kube: clientset})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

// sameUser compares two store rows field by field — the losslessness assertion's equality. User
// holds a slice (Groups), so the struct is not comparable with ==.
func sameUser(a, b store.User) bool {
	return a.ID == b.ID && a.Username == b.Username && a.DisplayName == b.DisplayName &&
		a.Email == b.Email && a.Source == b.Source && a.Sub == b.Sub &&
		a.Role == b.Role && a.PasswordHash == b.PasswordHash && a.LastSeenAt.Equal(b.LastSeenAt) &&
		reflect.DeepEqual(a.Groups, b.Groups)
}

// snapshotUsers reads the whole table as one map keyed on username.
func snapshotUsers(t *testing.T, st *store.Memory) map[string]store.User {
	t.Helper()
	users, _, err := st.Users().List(context.Background(), 200, "")
	if err != nil {
		t.Fatalf("snapshot users: %v", err)
	}
	out := make(map[string]store.User, len(users))
	for _, u := range users {
		out[u.Username] = u
	}
	return out
}

// ——— §2.7 whoami and §9.1 the list ———

// TestMe is GET /api/v1/me: the subject projected onto dto.User — the same schema the list is built from
// — with the token count the store can answer, plus the handler's own 500 when the gate stored no subject.
func TestMe(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*", DisplayName: "Test Account"},
	})
	// M8: the fixture wires auth.Config.Grants over the store, so the subject authenticate builds
	// carries the grant set the same way production's does — and the whoami body answers it.
	seedGrants(t, st, "tester", "cmux-u-tester")
	rec := doRequest(router, http.MethodGet, "/api/v1/me", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET me = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var me dto.User
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode me: %v (body %s)", err, truncate(rec.Body.String()))
	}
	if me.ID != "tester" || me.Username != "tester" || me.Sub != "tester" {
		t.Errorf("me identity = {%s %s %s}, want tester three times", me.ID, me.Username, me.Sub)
	}
	if me.Role != dto.RoleAdmin {
		t.Errorf("me.role = %q, want admin (the role rides from the token record)", me.Role)
	}
	if me.Source != "local" {
		t.Errorf("me.source = %q, want local — the token's owner is a local account", me.Source)
	}
	if me.TokenCount != 1 {
		t.Errorf("me.tokenCount = %d, want 1 (tok_test)", me.TokenCount)
	}
	// M8: the grant set rides on the subject — asserted by value, so a handler that stops
	// forwarding sub.Namespaces cannot hide behind an empty expectation.
	if len(me.Namespaces) != 1 || me.Namespaces[0] != "cmux-u-tester" {
		t.Errorf("me.namespaces = %v, want [cmux-u-tester]", me.Namespaces)
	}
	if rec.Header().Get("ETag") == "" {
		t.Error("GET me carried no ETag; §1.5 makes every read conditional")
	}

	// The same account from the list: §9.1 and §2.7 answer with one user type, so the two bodies must agree
	// field for field on everything the list knows.
	list := doRequest(router, http.MethodGet, "/api/v1/users", token)
	var users dto.UserListResponse
	if err := json.Unmarshal(list.Body.Bytes(), &users); err != nil {
		t.Fatalf("decode users: %v", err)
	}
	// Compared as JSON because dto.User holds a slice, so the structs are not directly comparable.
	if len(users.Users) != 1 {
		t.Fatalf("the list holds %d accounts, want 1", len(users.Users))
	}
	entry, err := json.Marshal(users.Users[0])
	if err != nil {
		t.Fatalf("re-marshal the list entry: %v", err)
	}
	self, err := json.Marshal(me)
	if err != nil {
		t.Fatalf("re-marshal the whoami body: %v", err)
	}
	if string(entry) != string(self) {
		t.Errorf("the list's entry for tester is %s, want the whoami body %s", entry, self)
	}

	// The handler's own guard: a request the gate never authenticated. Reached by calling the handler
	// directly, because the app group's gate always stores a subject before the handler runs.
	bare := httptest.NewRecorder()
	router.handleMe(bare, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	if bare.Code != http.StatusInternalServerError {
		t.Errorf("handleMe with no subject on the request = %d, want 500: %s", bare.Code, truncate(bare.Body.String()))
	}
	if code := errorCode(t, bare); code != "internal" {
		t.Errorf("code = %q, want internal", code)
	}
}

// TestUserSource pins the credential-to-source mapping §9.1's source enum needs: the kind of credential
// decides, except for a token, whose owner is looked up because a token carries an identity but not a
// source.
func TestUserSource(t *testing.T) {
	withLocal, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: auth.NewMemoryTokenStore(),
		Local: auth.LocalConfig{Users: []auth.LocalUser{{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"}}},
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	cases := []struct {
		sub  auth.Subject
		auth *auth.Authenticator
		want string
	}{
		{auth.Subject{ID: "u1", Username: "alice", Credential: auth.KindOIDC}, withLocal, "oidc"},
		{auth.Subject{ID: "u2", Username: "bob", Credential: auth.KindLocal}, withLocal, "local"},
		// A token whose owner is a local account reports that account's source; §9.1's v1.1 merge is what
		// adds "both", and v1 has no table to say it with.
		{auth.Subject{ID: "tester", Username: "tester", Credential: auth.KindToken}, withLocal, "local"},
		{auth.Subject{ID: "ghost", Username: "ghost", Credential: auth.KindToken}, withLocal, "oidc"},
		// An unknown kind falls into the same default as a token, and a router with no local source at all
		// can only answer oidc.
		{auth.Subject{ID: "tester", Credential: auth.CredentialKind("made-up")}, withLocal, "local"},
		{auth.Subject{ID: "tester", Credential: auth.KindNone}, nil, "oidc"},
		{auth.Subject{ID: "tester", Credential: auth.KindToken}, nil, "oidc"},
	}
	for _, tc := range cases {
		if got := userSource(tc.sub, tc.auth); got != tc.want {
			t.Errorf("userSource({id %s credential %q}, auth %v) = %q, want %q",
				tc.sub.ID, tc.sub.Credential, tc.auth != nil, got, tc.want)
		}
	}
}

// TestUsersList is GET /api/v1/users over three accounts: sorted, counted, each with its own token count,
// and the empty-list shape when the source has no accounts.
func TestUsersList(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "carol", Role: auth.RoleAdmin, PasswordHash: "*"},
		{Username: "alice", Role: auth.RoleReadOnly, PasswordHash: "*"},
		{Username: "bob", Role: auth.RoleMember, PasswordHash: "*", Email: "bob@example.test"},
	})
	// Two tokens for alice, none for bob: the count is per account, not global.
	tokens, ok := router.tokenStore()
	if !ok {
		t.Fatal("the fixture's TokenStore is not the memory implementation the helper installs")
	}
	for _, raw := range []string{"cmxweb_alice_one", "cmxweb_alice_two"} {
		if err := tokens.Add(raw, auth.TokenRecord{
			ID: "tok_" + raw, Owner: "alice", Role: auth.RoleMember, CreatedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("tokens.Add(%s): %v", raw, err)
		}
	}
	seedGrants(t, st, "alice", "cmux-u-alice")
	rec := doRequest(router, http.MethodGet, "/api/v1/users", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET users = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.UserListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode users: %v", err)
	}
	if body.TotalCount != 3 || len(body.Users) != 3 {
		t.Fatalf("users = %+v, want three accounts and totalCount 3", body)
	}
	want := []struct {
		username   string
		role       dto.Role
		tokens     int64
		namespaces []string
	}{
		{"alice", dto.RoleReadOnly, 2, []string{"cmux-u-alice"}},
		{"bob", dto.RoleMember, 0, nil},
		{"carol", dto.RoleAdmin, 1, nil},
	}
	for i, w := range want {
		got := body.Users[i]
		if got.Username != w.username || got.Role != w.role || got.TokenCount != w.tokens {
			t.Errorf("users[%d] = {%s %s %d}, want {%s %s %d}", i, got.Username, got.Role, got.TokenCount,
				w.username, w.role, w.tokens)
		}
		if got.Source != "local" || got.ID != w.username || got.Sub != w.username {
			t.Errorf("users[%d] identity = {%s %s %s}, want local and %s twice", i, got.ID, got.Source, got.Sub, w.username)
		}
		// M8: User.namespaces is the row's grant set; an account with none carries null, the
		// same empty shape /api/v1/me answers from an ungranted subject.
		if !reflect.DeepEqual(got.Namespaces, w.namespaces) {
			t.Errorf("users[%d].namespaces = %v, want %v", i, got.Namespaces, w.namespaces)
		}
	}
	if body.NextCursor != nil {
		t.Errorf("nextCursor = %q, want null on an unpaginated v1 list", derefString(body.NextCursor))
	}

	// The empty source still answers the list shape rather than 404: an operator with no local accounts has a
	// real, empty answer.
	emptyRouter, emptyToken, _ := usersRouter(t, nil)
	rec = doRequest(emptyRouter, http.MethodGet, "/api/v1/users", emptyToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET users on an empty source = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var emptyBody dto.UserListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &emptyBody); err != nil {
		t.Fatalf("decode the empty list: %v", err)
	}
	if emptyBody.TotalCount != 0 || len(emptyBody.Users) != 0 {
		t.Errorf("empty source listed %+v, want totalCount 0 and no users", emptyBody)
	}
}

// ——— §9.2 the role write ———

// TestUserRoleChange is the §9.2 contract in one request: validate, write, audit with the body's message,
// and answer with the account as the store now holds it.
func TestUserRoleChange(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*", DisplayName: "Test Account"},
		{Username: "tester2", Role: auth.RoleAdmin, PasswordHash: "*"},
	})
	rec := doBody(router, http.MethodPut, "/api/v1/users/tester2/role", token, `{"role":"member","message":"wp28 role"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT users/tester2/role = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var user dto.User
	if err := json.Unmarshal(rec.Body.Bytes(), &user); err != nil {
		t.Fatalf("decode the role-write response: %v (body %s)", err, truncate(rec.Body.String()))
	}
	// openapi's putUserRole answers "The user with the new role" — and the handler re-reads the account
	// rather than echoing the request, so this body is the store's answer, not the caller's.
	if user.Username != "tester2" || user.Role != dto.RoleMember || user.Source != "local" {
		t.Errorf("response user = %+v, want {tester2 member local}", user)
	}
	if rec.Header().Get("ETag") == "" {
		t.Error("the role-write response carried no ETag; §1.5 makes every read conditional")
	}

	audits := auditEvents(t, st, "users.tester2.role")
	if len(audits) != 1 {
		t.Fatalf("audit rows for users.tester2.role = %d, want 1", len(audits))
	}
	ev := audits[0]
	if ev.Actor != "tester" || ev.ActorMode == "" {
		t.Errorf("audit actor = %q/%q, want tester and a named credential mode", ev.Actor, ev.ActorMode)
	}
	if ev.Target != "tester2" || ev.Session != "tester2" {
		t.Errorf("audit target/session = %q/%q, want tester2 twice (the path param is the session field here)",
			ev.Target, ev.Session)
	}
	if asString(ev.Before, "role") != "admin" || asString(ev.After, "role") != "member" {
		t.Errorf("audit before/after = %v / %v, want admin / member", ev.Before, ev.After)
	}
	if asString(ev.Extra, "message") != "wp28 role" {
		t.Errorf("audit extra.message = %q, want the body's message (§9.2 requires it in the entry)",
			asString(ev.Extra, "message"))
	}
	if ev.RequestID == "" {
		t.Error("audit row has no request id, so it cannot be tied to the request that caused it")
	}

	// The list now agrees with the response — the write reached the shared source, not just the handler.
	list := doRequest(router, http.MethodGet, "/api/v1/users", token)
	var users dto.UserListResponse
	if err := json.Unmarshal(list.Body.Bytes(), &users); err != nil {
		t.Fatalf("decode users: %v", err)
	}
	for _, u := range users.Users {
		if u.Username == "tester2" && u.Role != dto.RoleMember {
			t.Errorf("the list still shows tester2 as %q after the write", u.Role)
		}
	}
}

// TestUserRoleChangeValidation covers the three rejection codes §9.2 can answer besides 200: 422 for a
// role the parser rejects, 404 for an account that does not exist, 400 for a body that is not JSON — and
// 501 for the one configuration where there is no user source to write to.
func TestUserRoleChangeValidation(t *testing.T) {
	router, token, st := usersRouter(t, nil)
	cases := []struct {
		path, body, why, issue string
		status                 int
	}{
		{"/api/v1/users/tester/role", `{"role":"supervisor","message":"x"}`, "a role ParseRole rejects",
			`auth: unknown role "supervisor" (want read-only|member|admin)`, http.StatusUnprocessableEntity},
		{"/api/v1/users/tester/role", `{"role":""}`, "an empty role",
			`auth: unknown role "" (want read-only|member|admin)`, http.StatusUnprocessableEntity},
		{"/api/v1/users/ghost/role", `{"role":"member"}`, "an account that does not exist", "", http.StatusNotFound},
		{"/api/v1/users/tester/role", `not json`, "a body that is not JSON", "", http.StatusBadRequest},
	}
	for _, tc := range cases {
		rec := doBody(router, http.MethodPut, tc.path, token, tc.body)
		if rec.Code != tc.status {
			t.Errorf("PUT %s (%s) = %d, want %d: %s", tc.path, tc.why, rec.Code, tc.status, truncate(rec.Body.String()))
			continue
		}
		switch tc.status {
		case http.StatusUnprocessableEntity:
			if got := issueList(t, rec); !containsString(got, tc.issue) {
				t.Errorf("PUT %s details.issues = %v, want it to contain %q", tc.path, got, tc.issue)
			}
		case http.StatusBadRequest:
			if code := errorCode(t, rec); code != "invalid_request" {
				t.Errorf("PUT %s code = %q, want invalid_request", tc.path, code)
			}
		case http.StatusNotFound:
			if code := errorCode(t, rec); code != "not_found" {
				t.Errorf("PUT %s code = %q, want not_found", tc.path, code)
			}
		}
	}
	// None of the four wrote anything: a rejected role change must not leave an audit row behind.
	if n := auditCount(t, st, "users.tester.role") + auditCount(t, st, "users.ghost.role"); n != 0 {
		t.Errorf("the rejected role writes audited %d rows, want 0", n)
	}

	// The 501 arm — M8 moved the guard: the users routes sit behind the store now, so the shape that
	// answers 501 is the router without a Store (every production router has one; this is the shape
	// Deps allows and no cmd/ builds). The bare Authenticator is hand-assembled for the same reason
	// it always was: auth.New always builds a Local source, and the guard no longer consults it.
	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{ID: "tok_x", Owner: "tester", Role: auth.RoleAdmin, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	bare := &auth.Authenticator{
		Table: auth.Default(),
		Modes: map[auth.Group]auth.Mode{
			auth.GroupApp: auth.ModeToken, auth.GroupMetrics: auth.ModeNone, auth.GroupOpen: auth.ModeOff,
		},
		Tokens: tokens,
	}
	bareRouter := noStoreRouter(t, bare)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/users"},
		{http.MethodPut, "/api/v1/users/tester/role"},
		{http.MethodGet, "/api/v1/users/tester/namespaces"},
		{http.MethodPost, "/api/v1/users/tester/namespaces"},
		{http.MethodDelete, "/api/v1/users/tester/namespaces/cmux-u-tester"},
	} {
		rec := doBody(bareRouter, tc.method, tc.path, raw, `{"role":"member"}`)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s with no users table = %d, want 501: %s", tc.method, tc.path, rec.Code, truncate(rec.Body.String()))
		}
	}
}

// TestUserRoleChangeDryRun is §1.7's arm on this route: the plan is the answer, the store is untouched,
// and the audit row exists with dryRun set so it cannot read as an execution.
func TestUserRoleChangeDryRun(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"}})
	rec := doBody(router, http.MethodPut, "/api/v1/users/tester/role?dryRun=true", token, `{"role":"read-only","message":"dry"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT users/tester/role?dryRun=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if rec.Header().Get("X-DryRun") != "true" {
		t.Errorf("X-DryRun = %q, want true", rec.Header().Get("X-DryRun"))
	}
	if rec.Header().Get("ETag") != "" {
		t.Errorf("a dry-run shipped an ETag (%s); §1.7 mints a validator only for work actually done",
			rec.Header().Get("ETag"))
	}
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the dry-run body: %v (body %s)", err, truncate(rec.Body.String()))
	}
	if !plan.DryRun || plan.Action != "users.tester.role" {
		t.Errorf("plan = {dryRun %v action %q}, want {true users.tester.role}", plan.DryRun, plan.Action)
	}
	if asString(plan.Before, "role") != "admin" || asString(plan.After, "role") != "read-only" {
		t.Errorf("plan before/after = %v / %v, want admin / read-only", plan.Before, plan.After)
	}
	if len(plan.SideEffects) == 0 || plan.Reversibility == "" {
		t.Errorf("plan = %+v, want side effects and a reversibility note", plan)
	}
	audits := auditEvents(t, st, "users.tester.role")
	if len(audits) != 1 {
		t.Fatalf("audit rows = %d, want 1 (the dry-run itself)", len(audits))
	}
	if !audits[0].DryRun {
		t.Error("the dry-run's audit row has dryRun unset, so it reads as an execution")
	}
	// The account is unchanged: the dry-run answered and stopped.
	after := doRequest(router, http.MethodGet, "/api/v1/users", token)
	var users dto.UserListResponse
	if err := json.Unmarshal(after.Body.Bytes(), &users); err != nil {
		t.Fatalf("decode users: %v", err)
	}
	if len(users.Users) != 1 || users.Users[0].Role != dto.RoleAdmin {
		t.Errorf("users after the dry-run = %+v, want tester still admin", users.Users)
	}
}

// TestUserRoleChangeIsLossless is the answer to the stub comment's objection, carried across the M8
// move. The handler used to write through SetUsers — a rewrite of the whole list — and the failure
// mode was collateral; the write is now Users().SetRole, and the failure mode is unchanged: three
// accounts, change one, and prove the other two come back field for field identical from the table.
func TestUserRoleChangeIsLossless(t *testing.T) {
	users := []auth.LocalUser{
		{Username: "alice", Role: auth.RoleMember, PasswordHash: "$2a$10$alicealicealicealicea", Email: "alice@example.test", DisplayName: "Alice A"},
		{Username: "bob", Role: auth.RoleAdmin, PasswordHash: "$2a$10$bobbobbobbobbobbobobb", Email: "bob@example.test", DisplayName: "Bob B"},
		{Username: "carol", Role: auth.RoleReadOnly, PasswordHash: "$2a$10$carolcarolcarolcarolc", Email: "carol@example.test", DisplayName: "Carol C"},
	}
	router, token, st := usersRouter(t, users)
	before := snapshotUsers(t, st)
	if len(before) != 3 {
		t.Fatalf("the fixture seeded %d accounts, want 3", len(before))
	}
	rec := doBody(router, http.MethodPut, "/api/v1/users/bob/role", token, `{"role":"member","message":"demote bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT users/bob/role = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	after := snapshotUsers(t, st)
	if len(after) != len(before) {
		t.Fatalf("the account count moved from %d to %d — SetRole must not insert or drop a row", len(before), len(after))
	}
	for name, b := range before {
		a, ok := after[name]
		if !ok {
			t.Fatalf("%s vanished from the table after the write", name)
		}
		if name == "bob" {
			continue // the account the write targeted; its role is asserted below
		}
		if !sameUser(a, b) {
			t.Errorf("user %s changed as collateral damage: %+v, want %+v", name, a, b)
		}
	}
	// The targeted account kept everything but the role.
	ctx := context.Background()
	bob, err := st.Users().Get(ctx, "bob")
	if err != nil {
		t.Fatalf("bob is not in the table after his own role write: %v", err)
	}
	if bob.Role != store.RoleMember {
		t.Errorf("bob.role = %q, want member", bob.Role)
	}
	if bob.PasswordHash != "$2a$10$bobbobbobbobbobbobobb" || bob.Email != "bob@example.test" || bob.DisplayName != "Bob B" {
		t.Errorf("bob's other fields changed: %+v", bob)
	}
	// Case-insensitive addressing: the same write addressed as BOB resolves to the same account.
	rec = doBody(router, http.MethodPut, "/api/v1/users/BOB/role", token, `{"role":"admin","message":"back"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT users/BOB/role = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if bob, err = st.Users().Get(ctx, "bob"); err != nil || bob.Role != store.RoleAdmin {
		t.Errorf("bob.role = %q after a write addressed as BOB, want admin", bob.Role)
	}
}

// TestRowUserDTO pins the single user projection §9.1's list and §9.2's response share — rowUserDTO,
// the store row plus the two fields the row does not carry — including the token count's dependence
// on the concrete store being available and the grant set's dependence on the bindings table.
func TestRowUserDTO(t *testing.T) {
	tokens := auth.NewMemoryTokenStore()
	for _, raw := range []string{"cmxweb_a1", "cmxweb_a2", "cmxweb_r1"} {
		owner := "alice"
		revoked := raw == "cmxweb_r1"
		if raw == "cmxweb_r1" {
			owner = "bob"
		}
		if err := tokens.Add(raw, auth.TokenRecord{
			ID: "tok_" + raw, Owner: owner, Role: auth.RoleMember, CreatedAt: time.Now().UTC(), Revoked: revoked,
		}); err != nil {
			t.Fatalf("tokens.Add(%s): %v", raw, err)
		}
	}
	st := store.NewMemory()
	seedGrants(t, st, "alice", "cmux-u-alice")
	ctx := context.Background()
	cases := []struct {
		user      store.User
		tokens    *auth.MemoryTokenStore
		hasTokens bool
		want      dto.User
	}{
		{store.User{ID: "alice", Username: "alice", Source: "local", Sub: "alice", Role: store.RoleMember},
			tokens, true, dto.User{ID: "alice", Username: "alice", Source: "local", Sub: "alice", Role: dto.RoleMember,
				TokenCount: 2, Namespaces: []string{"cmux-u-alice"}}},
		// A revoked token is not counted, and a user with no tokens answers 0 rather than omitting the field
		// in a way that reads as "unknown". An ungranted user's namespaces are null — the same empty
		// shape /api/v1/me answers from an ungranted subject.
		{store.User{ID: "bob", Username: "bob", Source: "local", Sub: "bob", Role: store.RoleReadOnly}, tokens, true,
			dto.User{ID: "bob", Username: "bob", Source: "local", Sub: "bob", Role: dto.RoleReadOnly}},
		// No concrete store: the projection still answers, without a count.
		{store.User{ID: "carol", Username: "carol", Source: "local", Sub: "carol", Role: store.RoleAdmin}, nil, false,
			dto.User{ID: "carol", Username: "carol", Source: "local", Sub: "carol", Role: dto.RoleAdmin}},
		{store.User{ID: "dave", Username: "dave", Source: "oidc", Sub: "dave", Role: store.RoleMember}, tokens, false,
			dto.User{ID: "dave", Username: "dave", Source: "oidc", Sub: "dave", Role: dto.RoleMember}},
	}
	for _, tc := range cases {
		// JSON-compared: dto.User holds a slice, so the structs are not directly comparable.
		got, err := json.Marshal(rowUserDTO(st, ctx, tc.user, tc.tokens, tc.hasTokens))
		if err != nil {
			t.Fatalf("marshal the projection for %s: %v", tc.user.Username, err)
		}
		want, err := json.Marshal(tc.want)
		if err != nil {
			t.Fatalf("marshal the expected projection for %s: %v", tc.user.Username, err)
		}
		if string(got) != string(want) {
			t.Errorf("rowUserDTO(%+v, hasTokens %v) = %s, want %s", tc.user, tc.hasTokens, got, want)
		}
	}
}

// ——— M8: the users table is the users table ———

// TestUsersListIsTheUsersTable is C1's consequence, asserted: the list reads store.Users(), so an
// OIDC-only account — a row whose PasswordHash is empty and that LocalUsers structurally refuses to
// index — appears on it. This is the case that dies when the handler swaps back to
// Auth.Local.Users(): the local source has never seen dana.
func TestUsersListIsTheUsersTable(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
	})
	ctx := context.Background()
	if err := st.Users().Upsert(ctx, store.User{
		ID: "sub-dana123", Username: "dana", Source: "oidc", Sub: "sub-dana123", Role: store.RoleMember,
	}); err != nil {
		t.Fatalf("seed the OIDC-only row: %v", err)
	}
	// The premise, checked: the local source the old read path used has never indexed her.
	if _, found := router.deps.Auth.Local.Get("dana"); found {
		t.Fatal("dana is indexed by LocalUsers — the fixture no longer distinguishes the two sources")
	}
	seedGrants(t, st, "sub-dana123", "cmux-u-dana")
	rec := doRequest(router, http.MethodGet, "/api/v1/users", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET users = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.UserListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode users: %v", err)
	}
	if body.TotalCount != 2 || len(body.Users) != 2 {
		t.Fatalf("users = %+v, want the local account and dana, totalCount 2", body)
	}
	dana := body.Users[0] // sorted ascending by username: dana < tester
	if dana.Username != "dana" || dana.Source != "oidc" || dana.ID != "sub-dana123" || dana.Sub != "sub-dana123" {
		t.Errorf("dana on the list = %+v, want the OIDC row's own identity and source", dana)
	}
	if !reflect.DeepEqual(dana.Namespaces, []string{"cmux-u-dana"}) {
		t.Errorf("dana.namespaces = %v, want [cmux-u-dana]", dana.Namespaces)
	}
}

// ——— M8: the namespace-grant routes ———

// TestUserNamespaceGrants walks the grant family end to end: the empty read, the grant write and its
// response, the idempotent re-assert that preserves the grant's clock, the sorted multi-row read, the
// delete and its empty read, every rejection arm (empty namespace, unknown user, unknown grant), and
// the dry-run on both writes. The audit rows are counted at the end: POST and DELETE share one action
// name — auditActionForPath's dot-join drops the {id} and the namespace alike — and the dry-runs
// must be among them flagged as dry.
func TestUserNamespaceGrants(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*", DisplayName: "Test Account"},
		{Username: "bob", Role: auth.RoleMember, PasswordHash: "*"},
	})

	// The empty read answers the page shape rather than a 404: a user with no grants has one.
	rec := doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET users/bob/namespaces = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var empty dto.NamespaceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode the empty grant list: %v", err)
	}
	if empty.TotalCount != 0 || len(empty.Namespaces) != 0 || empty.NextCursor != nil {
		t.Errorf("empty grant list = %+v, want totalCount 0, no rows, nextCursor null", empty)
	}

	// The rejections, first — none of them may write.
	{
		rec := doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"","message":"x"}`)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("POST an empty namespace = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
		}
		rec = doBody(router, http.MethodPost, "/api/v1/users/ghost/namespaces", token, `{"namespace":"x"}`)
		if rec.Code != http.StatusNotFound {
			t.Errorf("POST on an unknown user = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
		} else if code := errorCode(t, rec); code != "not_found" {
			t.Errorf("POST on an unknown user: code = %q, want not_found", code)
		}
		rec = doRequest(router, http.MethodGet, "/api/v1/users/ghost/namespaces", token)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET namespaces of an unknown user = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
		}
		rec = doRequest(router, http.MethodDelete, "/api/v1/users/ghost/namespaces/cmux-u-bob", token)
		if rec.Code != http.StatusNotFound {
			t.Errorf("DELETE a namespace of an unknown user = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
		}
	}

	// The grant write: the response is the grant as the store holds it.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"cmux-u-bob","message":"wp101"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST the first grant = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var first dto.NamespaceGrant
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode the grant: %v (body %s)", err, truncate(rec.Body.String()))
	}
	if first.Namespace != "cmux-u-bob" || first.Sub != "bob" || first.Username != "bob" {
		t.Errorf("grant = %+v, want {cmux-u-bob bob bob}", first)
	}
	if first.GrantedAt == "" {
		t.Error("the grant's grantedAt is empty; the store stamps it and the response carries it")
	}

	// The idempotent re-assert: the clock survives.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"cmux-u-bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST the re-assert = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var again dto.NamespaceGrant
	if err := json.Unmarshal(rec.Body.Bytes(), &again); err != nil {
		t.Fatalf("decode the re-asserted grant: %v", err)
	}
	if again.GrantedAt != first.GrantedAt {
		t.Errorf("re-assert rewrote grantedAt: %q, want the original %q", again.GrantedAt, first.GrantedAt)
	}

	// A second grant: the list is sorted and counted.
	if rec := doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"cmux-u-bob-2"}`); rec.Code != http.StatusOK {
		t.Fatalf("POST the second grant = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces", token)
	var two dto.NamespaceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &two); err != nil {
		t.Fatalf("decode the grant list: %v", err)
	}
	if two.TotalCount != 2 || len(two.Namespaces) != 2 {
		t.Fatalf("grant list = %+v, want two rows", two)
	}
	if two.Namespaces[0].Namespace != "cmux-u-bob" || two.Namespaces[1].Namespace != "cmux-u-bob-2" {
		t.Errorf("grant list order = [%s %s], want the repository's namespace order",
			two.Namespaces[0].Namespace, two.Namespaces[1].Namespace)
	}

	// The delete: bare 204, the row gone, and a second delete answered 404.
	rec = doRequest(router, http.MethodDelete, "/api/v1/users/bob/namespaces/cmux-u-bob", token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE the grant = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
	}
	if rec.Body.Len() != 0 {
		t.Errorf("a 204 carried a body (%s); §1.1 says a delete has none", truncate(rec.Body.String()))
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces", token)
	var one dto.NamespaceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatalf("decode the list after the delete: %v", err)
	}
	if one.TotalCount != 1 || len(one.Namespaces) != 1 || one.Namespaces[0].Namespace != "cmux-u-bob-2" {
		t.Errorf("grant list after the delete = %+v, want only cmux-u-bob-2", one)
	}
	rec = doRequest(router, http.MethodDelete, "/api/v1/users/bob/namespaces/cmux-u-bob", token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE the same grant again = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequest(router, http.MethodDelete, "/api/v1/users/bob/namespaces/nope", token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE an unknown grant = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The dry-run arms: the plan is the answer and the store is untouched — on both writes.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces?dryRun=true", token, `{"namespace":"cmux-u-bob"}`)
	if rec.Code != http.StatusOK || rec.Header().Get("X-DryRun") != "true" {
		t.Fatalf("POST dryRun = %d / X-DryRun %q, want 200 / true: %s",
			rec.Code, rec.Header().Get("X-DryRun"), truncate(rec.Body.String()))
	}
	if plan := dryRunAction(t, rec); plan != "users.bob.namespaces" {
		t.Errorf("POST dry-run plan action = %q, want users.bob.namespaces", plan)
	}
	rec = doBody(router, http.MethodDelete, "/api/v1/users/bob/namespaces/cmux-u-bob-2?dryRun=true", token, "")
	if rec.Code != http.StatusOK || rec.Header().Get("X-DryRun") != "true" {
		t.Fatalf("DELETE dryRun = %d / X-DryRun %q, want 200 / true: %s",
			rec.Code, rec.Header().Get("X-DryRun"), truncate(rec.Body.String()))
	}
	if plan := dryRunAction(t, rec); plan != "users.bob.namespaces" {
		t.Errorf("DELETE dry-run plan action = %q, want users.bob.namespaces", plan)
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces", token)
	var still dto.NamespaceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &still); err != nil {
		t.Fatalf("decode the list after the dry-runs: %v", err)
	}
	if still.TotalCount != 1 || len(still.Namespaces) != 1 {
		t.Errorf("grant list after the dry-runs = %+v, want the delete still only dry-run", still)
	}

	// The audit rows: three POSTs, one DELETE, and the two dry-runs — the action name is the same
	// for both writes, and the dry-run rows carry the flag so they cannot read as executions.
	if n := auditCount(t, st, "users.bob.namespaces"); n != 6 {
		t.Errorf("audit rows for users.bob.namespaces = %d, want 6 (three POSTs, one DELETE, two dry-runs)", n)
	}
	dry := 0
	for _, ev := range auditEvents(t, st, "users.bob.namespaces") {
		if ev.DryRun {
			dry++
		}
	}
	if dry != 2 {
		t.Errorf("%d of the grant audit rows carry dryRun, want 2", dry)
	}
}

// TestUserNamespacePutTrimsTheNamespace is WP101's review finding E: the required-check validated
// strings.TrimSpace(body.Namespace) while the Put stored the untrimmed value, so
// `{"namespace":"  cmux-u-bob  "}` passed the check and landed as a grant named "  cmux-u-bob  " —
// a grant no ListForSub lookup or sessions scope ever names again, the trim living on the check
// alone. The handler normalises once (the E commit's `ns`); this test pins the stored row to the
// trimmed value, read back on all three surfaces that can disagree: the response body, the
// §9.2 list route, and the store itself.
//
// Whitespace-only is the same TrimSpace read as a rejection: "   " fails the required-check the
// way "" does, so a future regression that swaps the trim for a length check cannot hide behind
// the non-empty assertion alone. The re-assert below is the E fix's other arm: a padded repeat of
// the same grant must find the trimmed row and keep its clock — pre-E the re-assert lookup compared
// against the raw value, missed the row, and re-stamped GrantedAt through the Put.
func TestUserNamespacePutTrimsTheNamespace(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
		{Username: "bob", Role: auth.RoleMember, PasswordHash: "*"},
	})

	// Whitespace-only must fail the required-check exactly as the empty string does.
	rec := doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"   ","message":"wp101 review E"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST a whitespace-only namespace = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The padded grant.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"  cmux-u-bob  ","message":"wp101 review E"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST the padded grant = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var grant dto.NamespaceGrant
	if err := json.Unmarshal(rec.Body.Bytes(), &grant); err != nil {
		t.Fatalf("decode the grant: %v (body %s)", err, truncate(rec.Body.String()))
	}
	if grant.Namespace != "cmux-u-bob" {
		t.Errorf("response grant namespace = %q, want cmux-u-bob — the stored row kept the padding",
			grant.Namespace)
	}

	// The list route reads the same trimmed row — one row, and its name has no spaces.
	rec = doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces", token)
	var list dto.NamespaceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode the grant list: %v", err)
	}
	if list.TotalCount != 1 || len(list.Namespaces) != 1 || list.Namespaces[0].Namespace != "cmux-u-bob" {
		t.Errorf("grant list = %+v, want exactly one row named cmux-u-bob", list)
	}

	// The store itself holds the trimmed row — the surface neither route would notice.
	grants, err := st.Namespaces().ListForSub(context.Background(), "bob")
	if err != nil {
		t.Fatalf("ListForSub(bob): %v", err)
	}
	if len(grants) != 1 || grants[0].Namespace != "cmux-u-bob" {
		t.Errorf("store holds %+v, want exactly one grant named cmux-u-bob", grants)
	}

	// The padded repeat: the re-assert lookup runs against the trimmed value and finds the row,
	// so grantedAt survives — the rewrite api.md:775-776 promises.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", token, `{"namespace":"  cmux-u-bob  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST the padded re-assert = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var again dto.NamespaceGrant
	if err := json.Unmarshal(rec.Body.Bytes(), &again); err != nil {
		t.Fatalf("decode the re-asserted grant: %v", err)
	}
	if again.Namespace != "cmux-u-bob" {
		t.Errorf("re-assert grant namespace = %q, want cmux-u-bob", again.Namespace)
	}
	if again.GrantedAt != grant.GrantedAt {
		t.Errorf("re-assert rewrote grantedAt: %q, want the original %q — the padded lookup missed "+
			"the trimmed row and the Put re-stamped it", again.GrantedAt, grant.GrantedAt)
	}
}

// countingGrants wraps a NamespaceRepository and counts which read the handler reaches for.
// F88's whole point is invisible without it: the per-row ListForSub loop and the one bulk
// ListForSubs answer the same responses, so only the call counts can tell them apart.
type countingGrants struct {
	store.NamespaceRepository
	lists, bulk int
}

func (c *countingGrants) ListForSub(ctx context.Context, sub string) ([]store.NamespaceGrant, error) {
	c.lists++
	return c.NamespaceRepository.ListForSub(ctx, sub)
}

func (c *countingGrants) ListForSubs(ctx context.Context, subs []string) (map[string][]store.NamespaceGrant, error) {
	c.bulk++
	return c.NamespaceRepository.ListForSubs(ctx, subs)
}

// countingStore swaps the grant repository under an otherwise real store, so a test can watch
// which read path the handlers take without replacing any behaviour.
type countingStore struct {
	store.Store
	grants *countingGrants
}

func (s *countingStore) Namespaces() store.NamespaceRepository { return s.grants }

// TestUsersListGrantsComeFromOneBulkRead is F88's guard: the §9.1 users list fills the page's
// User.namespaces from one Namespaces().ListForSubs, not one ListForSub per row. The per-row loop
// and the bulk read are response-identical on a healthy store, so the assertion is on the call
// counts — the N+1 is otherwise a test-invisible regression — plus the projection itself, so a
// bulk read that drops a sub's rows fails on the affected user's empty namespaces field.
func TestUsersListGrantsComeFromOneBulkRead(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
		{Username: "bob", Role: auth.RoleMember, PasswordHash: "*"},
		{Username: "carol", Role: auth.RoleMember, PasswordHash: "*"},
	})
	seedGrants(t, st, "tester", "cmux-u-tester")
	seedGrants(t, st, "bob", "cmux-u-bob", "shared")
	// carol holds nothing: her namespaces must come back null, the shape nothing-granted always had.

	counts := &countingGrants{NamespaceRepository: st.Namespaces()}
	router.deps.Store = &countingStore{Store: router.deps.Store, grants: counts}

	rec := doRequest(router, http.MethodGet, "/api/v1/users", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET users = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.UserListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the users list: %v", err)
	}
	if counts.bulk != 1 {
		t.Errorf("the page answered with %d ListForSubs calls, want exactly 1", counts.bulk)
	}
	if counts.lists != 0 {
		t.Errorf("the page answered with %d per-row ListForSub calls — F88's N+1 is back", counts.lists)
	}
	want := map[string][]string{
		"tester": {"cmux-u-tester"},
		"bob":    {"cmux-u-bob", "shared"},
		"carol":  nil,
	}
	if len(body.Users) != len(want) {
		t.Fatalf("users list = %d rows, want %d", len(body.Users), len(want))
	}
	for _, u := range body.Users {
		got := u.Namespaces
		if len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, want[u.Username]) {
			t.Errorf("user %s namespaces = %v, want %v", u.Username, got, want[u.Username])
		}
	}
}

// dryRunAction decodes a §1.7 dry-run body and returns its action.
func dryRunAction(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the dry-run body: %v (body %s)", err, truncate(rec.Body.String()))
	}
	return plan.Action
}

// ——— §9.2 the token CRUD ———

// TestUserTokensCRUD walks the §9.2 flow end to end: mint, list, use, revoke, list again. The value is
// returned once at creation and never again, so the list must carry no value field — and the revocation
// must actually end the credential, which is checked by authenticating with it.
func TestUserTokensCRUD(t *testing.T) {
	router, token, st := usersRouter(t, nil)

	create := doBody(router, http.MethodPost, "/api/v1/users/tester/tokens", token,
		`{"name":"ci","role":"member","expiresAt":"2030-01-01T00:00:00Z"}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("POST users/tester/tokens = %d, want 201: %s", create.Code, truncate(create.Body.String()))
	}
	var res dto.TokenCreateResult
	if err := json.Unmarshal(create.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode the create result: %v (body %s)", err, truncate(create.Body.String()))
	}
	if res.Token == "" {
		t.Fatal("the create response carries no token value; §2.4 shows it once, here")
	}
	if res.ID == "" || res.Owner != "tester" || res.Role != dto.RoleMember || res.Name == nil || *res.Name != "ci" {
		t.Errorf("created token = %+v, want {id non-empty owner tester role member name ci}", res.ApiToken)
	}
	if res.CreatedAt == "" || res.ExpiresAt != "2030-01-01T00:00:00Z" {
		t.Errorf("created token timestamps = {%q %q}, want a now-stamped createdAt and the requested expiry",
			res.CreatedAt, res.ExpiresAt)
	}
	// The value is the credential: it authenticates, and it authenticates as its owner.
	asNew := doRequest(router, http.MethodGet, "/api/v1/me", res.Token)
	if asNew.Code != http.StatusOK {
		t.Fatalf("GET me with the new token = %d, want 200: %s", asNew.Code, truncate(asNew.Body.String()))
	}
	var newMe dto.User
	if err := json.Unmarshal(asNew.Body.Bytes(), &newMe); err != nil {
		t.Fatalf("decode me with the new token: %v", err)
	}
	if newMe.Username != "tester" || newMe.Role != dto.RoleMember {
		t.Errorf("the new token resolves to %+v, want {tester member}", newMe)
	}

	list := doRequest(router, http.MethodGet, "/api/v1/users/tester/tokens", token)
	if list.Code != http.StatusOK {
		t.Fatalf("GET users/tester/tokens = %d, want 200: %s", list.Code, truncate(list.Body.String()))
	}
	var listed dto.TokenListResponse
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode the token list: %v", err)
	}
	if listed.TotalCount != 2 || len(listed.Tokens) != 2 {
		t.Fatalf("token list = %+v, want two tokens and totalCount 2", listed)
	}
	// §2.4: the value is shown once. The list body must not carry it anywhere.
	if strings.Contains(list.Body.String(), res.Token) {
		t.Errorf("the list body repeats the token value (%s); §2.4 shows it only at creation", truncate(list.Body.String()))
	}

	del := doRequest(router, http.MethodDelete, "/api/v1/users/tester/tokens/"+res.ID, token)
	if del.Code != http.StatusNoContent {
		t.Fatalf("DELETE users/tester/tokens/%s = %d, want 204: %s", res.ID, del.Code, truncate(del.Body.String()))
	}
	if del.Body.Len() != 0 {
		t.Errorf("a 204 carried a body (%s); §1.1 says a delete has none", truncate(del.Body.String()))
	}
	// The revoked token no longer authenticates, and the list drops it.
	if after := doRequest(router, http.MethodGet, "/api/v1/me", res.Token); after.Code != http.StatusUnauthorized {
		t.Errorf("GET me with the revoked token = %d, want 401: %s", after.Code, truncate(after.Body.String()))
	}
	after := doRequest(router, http.MethodGet, "/api/v1/users/tester/tokens", token)
	var afterList dto.TokenListResponse
	if err := json.Unmarshal(after.Body.Bytes(), &afterList); err != nil {
		t.Fatalf("decode the list after the revoke: %v", err)
	}
	if afterList.TotalCount != 1 || len(afterList.Tokens) != 1 || afterList.Tokens[0].ID != "tok_test" {
		t.Errorf("token list after the revoke = %+v, want only tok_test", afterList.Tokens)
	}

	// Both writes audited their own row, keyed by the action names §10 uses.
	if n := auditCount(t, st, "auth.token.create"); n != 1 {
		t.Errorf("auth.token.create rows = %d, want 1", n)
	}
	if n := auditCount(t, st, "auth.token.delete"); n != 1 {
		t.Errorf("auth.token.delete rows = %d, want 1", n)
	}
}

// TestUserTokenCreateValidation covers the create route's three 400 arms and the store's own rejection.
func TestUserTokenCreateValidation(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"}})
	cases := []struct {
		path, body, why string
		status          int
	}{
		{"/api/v1/users/tester/tokens", `not json`, "a body that is not JSON", http.StatusBadRequest},
		{"/api/v1/users/tester/tokens", `{"name":"x","expiresAt":"soon"}`, "expiresAt that is not RFC 3339", http.StatusBadRequest},
		// The role string reaches auth.TokenRecord's own validation: an unparseable role is refused rather
		// than stored as a role the auth package cannot rank. auth.Status maps a non-auth error to 500, which
		// is WriteAuthError's honest answer for a store rejection.
		{"/api/v1/users/tester/tokens", `{"name":"x","role":"supervisor"}`, "a role ParseRole rejects", http.StatusInternalServerError},
		// An unset role inherits the account's; with no account to inherit from, the role becomes required.
		{"/api/v1/users/ghost/tokens", `{"name":"x"}`, "no role and no account to inherit one from", http.StatusBadRequest},
	}
	for _, tc := range cases {
		rec := doBody(router, http.MethodPost, tc.path, token, tc.body)
		if rec.Code != tc.status {
			t.Errorf("POST %s (%s) = %d, want %d: %s", tc.path, tc.why, rec.Code, tc.status, truncate(rec.Body.String()))
			continue
		}
		if tc.status == http.StatusBadRequest {
			if code := errorCode(t, rec); code != "invalid_request" {
				t.Errorf("POST %s (%s) code = %q, want invalid_request", tc.path, tc.why, code)
			}
		}
	}
	if n := auditCount(t, st, "auth.token.create"); n != 0 {
		t.Errorf("the rejected creates audited %d rows, want 0", n)
	}
	// A delete of an unknown token id: 404, and no audit row.
	if rec := doRequest(router, http.MethodDelete, "/api/v1/users/tester/tokens/tok_nope", token); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE an unknown token = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	} else if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("code = %q, want not_found", code)
	}
	if n := auditCount(t, st, "auth.token.delete"); n != 0 {
		t.Errorf("the rejected delete audited %d rows, want 0", n)
	}
}

// TestTokenStoreAssertionIsHonest covers tokenStore()'s false arm: a TokenStore that is not the memory
// implementation (v1.1's Postgres store behind the same interface) turns the three token routes into 501
// and drops tokenCount from the user projection, rather than panicking on a type assertion.
func TestTokenStoreAssertionIsHonest(t *testing.T) {
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	stub := stubTokenStore{sub: auth.Subject{ID: "tester", Username: "tester", Role: auth.RoleAdmin, Credential: auth.KindToken}}
	a := &auth.Authenticator{
		Table: auth.Default(),
		Modes: map[auth.Group]auth.Mode{
			auth.GroupApp: auth.ModeToken, auth.GroupMetrics: auth.ModeNone, auth.GroupOpen: auth.ModeOff,
		},
		Tokens: stub,
		Local:  auth.NewLocalUsers(auth.LocalConfig{Users: []auth.LocalUser{{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"}}}),
	}
	router, _ := newAuthRouter(t, a)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/users/tester/tokens"},
		{http.MethodPost, "/api/v1/users/tester/tokens"},
		{http.MethodDelete, "/api/v1/users/tester/tokens/tok_x"},
	} {
		rec := doBody(router, tc.method, tc.path, raw, `{}`)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s with a non-memory TokenStore = %d, want 501: %s",
				tc.method, tc.path, rec.Code, truncate(rec.Body.String()))
		}
	}
	// The routes that do not need the concrete store still answer, and the count is simply absent.
	rec := doRequest(router, http.MethodGet, "/api/v1/me", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET me with a non-memory TokenStore = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var me dto.User
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if me.TokenCount != 0 {
		t.Errorf("me.tokenCount = %d with no enumerable store, want 0", me.TokenCount)
	}
}

// stubTokenStore is a TokenStore that implements Lookup only — the v1 interface exactly, and the shape
// tokenStore()'s type assertion has to decline.
type stubTokenStore struct{ sub auth.Subject }

func (s stubTokenStore) Lookup(context.Context, string) (auth.Subject, error) { return s.sub, nil }

// TestTokenID pins the id derivation: the id is a function of the value, which is what lets the create
// response's id address the record in the delete route.
func TestTokenID(t *testing.T) {
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	id := tokenID(raw)
	if want := "tok_" + auth.HashToken(raw)[:8]; id != want {
		t.Errorf("tokenID = %q, want %q", id, want)
	}
	if id != tokenID(raw) {
		t.Error("tokenID is not stable for one value, so a caller could not use it to address the record")
	}
	other, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if tokenID(other) == id {
		t.Error("two distinct tokens share one id")
	}
	// The short-hash branch: an implementation whose HashToken is truncated still prefixes correctly.
	if got := tokenID(""); got != "tok_"+auth.HashToken("")[:8] {
		t.Errorf("tokenID(\"\") = %q, want the hash prefix of the empty value", got)
	}
}

// ——— §9.2 the declared pagination, applied (F87) ———

// TestUserNamespacesPagination pins what F87 gave the grant list: the Limit/Cursor parameters
// openapi.yaml has declared since M8 now do something. No ?limit= stays backward-compatible — the
// full set, null cursor — which is what every client since WP101 has been getting; ?limit= gets a
// page and a nextCursor that advances through the set and answers null on the last page. The
// cursor is the offset cursor() emits, the same encoding the store-backed lists use.
func TestUserNamespacesPagination(t *testing.T) {
	router, token, st := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
		{Username: "bob", Role: auth.RoleMember, PasswordHash: "*"},
	})
	seedGrants(t, st, "bob", "ns-3", "cmux-u-bob", "ns-2") // stored order is sorted: bob, ns-2, ns-3

	list := func(query string) dto.NamespaceListResponse {
		t.Helper()
		rec := doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces"+query, token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET namespaces%s = %d, want 200: %s", query, rec.Code, truncate(rec.Body.String()))
		}
		var body dto.NamespaceListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode the grant list%s: %v", query, err)
		}
		return body
	}
	names := func(body dto.NamespaceListResponse) []string {
		out := make([]string, len(body.Namespaces))
		for i, g := range body.Namespaces {
			out[i] = g.Namespace
		}
		return out
	}

	// No ?limit=: the whole set, null cursor — the pre-F87 answer, unchanged.
	full := list("")
	if full.TotalCount != 3 || len(full.Namespaces) != 3 || full.NextCursor != nil {
		t.Errorf("no-limit list = %+v, want all three rows, totalCount 3, nextCursor null", full)
	}
	if got := names(full); !reflect.DeepEqual(got, []string{"cmux-u-bob", "ns-2", "ns-3"}) {
		t.Errorf("no-limit rows = %v, want the repository's namespace order", got)
	}

	// ?limit=2: the first page, and a cursor that points past it.
	first := list("?limit=2")
	if first.TotalCount != 3 || len(first.Namespaces) != 2 {
		t.Fatalf("limit=2 list = %+v, want two rows over totalCount 3", first)
	}
	if got := names(first); !reflect.DeepEqual(got, []string{"cmux-u-bob", "ns-2"}) {
		t.Errorf("first page rows = %v, want [cmux-u-bob ns-2]", got)
	}
	if first.NextCursor == nil || *first.NextCursor != "2" {
		t.Errorf("first page nextCursor = %v, want \"2\" (the offset cursor() emits)", first.NextCursor)
	}

	// The cursor's page: the tail, and no cursor — the last page answers null.
	last := list("?limit=2&cursor=2")
	if last.TotalCount != 3 || len(last.Namespaces) != 1 {
		t.Fatalf("cursor=2 list = %+v, want one row over totalCount 3", last)
	}
	if got := names(last); !reflect.DeepEqual(got, []string{"ns-3"}) {
		t.Errorf("last page rows = %v, want [ns-3]", got)
	}
	if last.NextCursor != nil {
		t.Errorf("last page nextCursor = %v, want null — there is no page after it", *last.NextCursor)
	}

	// A cursor past the end is an empty page, like the store's page() answers it — not an error.
	past := list("?limit=2&cursor=9")
	if past.TotalCount != 3 || len(past.Namespaces) != 0 || past.NextCursor != nil {
		t.Errorf("cursor past the end = %+v, want an empty page, totalCount 3, null cursor", past)
	}

	// A cursor that is not an offset is the caller's to fix: 400 invalid_request.
	rec := doRequest(router, http.MethodGet, "/api/v1/users/bob/namespaces?limit=2&cursor=abc", token)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a malformed cursor = %d, want 400: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "invalid_request" {
		t.Errorf("malformed cursor code = %q, want invalid_request", code)
	}

	// F112: no ?limit= means *no cap*. The three-row default above cannot tell the whole set from
	// a default cap of 50 — every row fits under any plausible ceiling, so a regression to
	// `min(total, 50)` on pageSlice's no-limit branch ships green. Seed past one: 57 more grants,
	// 60 total, and the un-limited answer must carry all 60 with a null cursor.
	big := make([]string, 0, 57)
	for i := 4; i <= 60; i++ {
		big = append(big, fmt.Sprintf("ns-%02d", i))
	}
	seedGrants(t, st, "bob", big...)
	sixty := list("")
	if sixty.TotalCount != 60 || len(sixty.Namespaces) != 60 || sixty.NextCursor != nil {
		t.Errorf("no-limit list at 60 rows = totalCount %d, %d rows, nextCursor %v — no ?limit= answers the whole set (F112)",
			sixty.TotalCount, len(sixty.Namespaces), sixty.NextCursor)
	}
}

// TestUserTokensPagination is the tokens half of F87: the same pageSlice, the same default — the
// owner's whole set with a null cursor when no ?limit= is given — and pages that walk the id-sorted
// set without overlap or gap.
func TestUserTokensPagination(t *testing.T) {
	router, token, _ := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
	})
	ts, ok := router.deps.Auth.Tokens.(*auth.MemoryTokenStore)
	if !ok {
		t.Fatal("the fixture's token store is not a MemoryTokenStore")
	}
	// tok_test already exists (the fixture's admin token); two more make three, and Tokens()
	// answers them sorted by id: tok_a, tok_test, tok_z.
	for _, id := range []string{"tok_a", "tok_z"} {
		raw, err := auth.NewToken()
		if err != nil {
			t.Fatalf("auth.NewToken: %v", err)
		}
		if err := ts.Add(raw, auth.TokenRecord{ID: id, Owner: "tester", Role: auth.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatalf("tokens.Add(%s): %v", id, err)
		}
	}

	list := func(query string) dto.TokenListResponse {
		t.Helper()
		rec := doRequest(router, http.MethodGet, "/api/v1/users/tester/tokens"+query, token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET tokens%s = %d, want 200: %s", query, rec.Code, truncate(rec.Body.String()))
		}
		var body dto.TokenListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode the token list%s: %v", query, err)
		}
		return body
	}
	ids := func(body dto.TokenListResponse) []string {
		out := make([]string, len(body.Tokens))
		for i, tok := range body.Tokens {
			out[i] = tok.ID
		}
		return out
	}

	full := list("")
	if full.TotalCount != 3 || len(full.Tokens) != 3 || full.NextCursor != nil {
		t.Errorf("no-limit list = %+v, want all three tokens, totalCount 3, nextCursor null", full)
	}

	paged := list("?limit=2")
	if paged.TotalCount != 3 || len(paged.Tokens) != 2 {
		t.Fatalf("limit=2 list = %+v, want two rows over totalCount 3", paged)
	}
	if paged.NextCursor == nil || *paged.NextCursor != "2" {
		t.Errorf("first page nextCursor = %v, want \"2\"", paged.NextCursor)
	}
	tail := list("?limit=2&cursor=2")
	if tail.TotalCount != 3 || len(tail.Tokens) != 1 || tail.NextCursor != nil {
		t.Fatalf("cursor=2 list = %+v, want one row, totalCount 3, null cursor", tail)
	}
	seen := append(ids(paged), ids(tail)...)
	sort.Strings(seen)
	if !reflect.DeepEqual(seen, []string{"tok_a", "tok_test", "tok_z"}) {
		t.Errorf("the pages walked %v, want the whole id-sorted set without overlap or gap", seen)
	}

	// F112: the same no-cap pin as the grant half. Three tokens cannot distinguish the whole set
	// from a default cap of 50, so seed a second owner past one — 60 tokens — and require the
	// un-limited answer to carry all 60 with a null cursor. The list is per-owner, so this leaves
	// tester's three-row set above untouched.
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("bulk-%02d", i)
		if err := ts.Add("cmxweb_bulk_"+id, auth.TokenRecord{ID: id, Owner: "bulk-owner", Role: auth.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatalf("tokens.Add(%s): %v", id, err)
		}
	}
	rec := doRequest(router, http.MethodGet, "/api/v1/users/bulk-owner/tokens", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET bulk-owner tokens = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var big dto.TokenListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &big); err != nil {
		t.Fatalf("decode the bulk token list: %v", err)
	}
	if big.TotalCount != 60 || len(big.Tokens) != 60 || big.NextCursor != nil {
		t.Errorf("no-limit token list at 60 rows = totalCount %d, %d tokens, nextCursor %v — no ?limit= answers the whole set (F112)",
			big.TotalCount, len(big.Tokens), big.NextCursor)
	}
}
