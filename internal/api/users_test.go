package api

// users_test.go — WP28's coverage of api.md §9: the whoami read, the user list, the role write, and the
// API-token CRUD.
//
// The role write is the one piece of §9 this work package implements, so the tests around it are written
// as a contract rather than a smoke test: the response is the account re-read from the store (not the
// request echoed back), the body's message lands in the audit entry, ?dryRun=true answers a plan without
// touching the store, and every rejection path answers with its own §1.3 code. The losslessness test is
// the direct answer to the stub comment's objection — SetUsers replaces the whole list, so the only
// implementation risk in this handler is collateral damage to the other accounts, and that is exactly what
// is asserted against.
//
// The token routes are covered through the same fixture because handleMe and handleUsers read the token
// store too: the count on a user and the value returned once at creation are the two places §2.4's
// "hashed, shown once" rule is observable in a response.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	return router, raw, st
}

// ——— §2.7 whoami and §9.1 the list ———

// TestMe is GET /api/v1/me: the subject projected onto dto.User — the same schema the list is built from
// — with the token count the store can answer, plus the handler's own 500 when the gate stored no subject.
func TestMe(t *testing.T) {
	router, token, _ := usersRouter(t, []auth.LocalUser{
		{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*", DisplayName: "Test Account"},
	})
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
	router, token, _ := usersRouter(t, []auth.LocalUser{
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
		username string
		role     dto.Role
		tokens   int64
	}{
		{"alice", dto.RoleReadOnly, 2},
		{"bob", dto.RoleMember, 0},
		{"carol", dto.RoleAdmin, 1},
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

	// The 501 arm: a router whose Authenticator has no local source. auth.New always builds one, so this is
	// the hand-assembled Authenticator shape Deps allows — and the guard is what keeps it a 501 rather than
	// a nil dereference.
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
	bareRouter, _ := newAuthRouter(t, bare)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/users"},
		{http.MethodPut, "/api/v1/users/tester/role"},
	} {
		rec := doBody(bareRouter, tc.method, tc.path, raw, `{"role":"member"}`)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s with no local user source = %d, want 501: %s", tc.method, tc.path, rec.Code, truncate(rec.Body.String()))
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

// TestUserRoleChangeIsLossless is the answer to the stub comment's objection. The handler writes through
// SetUsers, which replaces the whole list, so the failure mode to test for is collateral: three accounts,
// change one, and prove the other two come back field for field identical.
func TestUserRoleChangeIsLossless(t *testing.T) {
	users := []auth.LocalUser{
		{Username: "alice", Role: auth.RoleMember, PasswordHash: "$2a$10$alicealicealicealicea", Email: "alice@example.test", DisplayName: "Alice A"},
		{Username: "bob", Role: auth.RoleAdmin, PasswordHash: "$2a$10$bobbobbobbobbobbobobb", Email: "bob@example.test", DisplayName: "Bob B"},
		{Username: "carol", Role: auth.RoleReadOnly, PasswordHash: "$2a$10$carolcarolcarolcarolc", Email: "carol@example.test", DisplayName: "Carol C"},
	}
	router, token, _ := usersRouter(t, users)
	before := router.deps.Auth.Local.Users()
	if len(before) != 3 {
		t.Fatalf("the fixture indexed %d accounts, want 3", len(before))
	}
	rec := doBody(router, http.MethodPut, "/api/v1/users/bob/role", token, `{"role":"member","message":"demote bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT users/bob/role = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	after := router.deps.Auth.Local.Users()
	if len(after) != len(before) {
		t.Fatalf("the account count moved from %d to %d — SetUsers(Users()) is supposed to be lossless", len(before), len(after))
	}
	for i := range before {
		if before[i].Username != after[i].Username {
			t.Fatalf("users[%d] = %s after the write, want %s", i, after[i].Username, before[i].Username)
		}
		if after[i].Username == "bob" {
			continue // the account the write targeted; its role is asserted by TestUserRoleChange
		}
		if after[i] != before[i] {
			t.Errorf("users[%d] (%s) changed as collateral damage: %+v, want %+v", i, before[i].Username, after[i], before[i])
		}
	}
	// The targeted account kept everything but the role.
	bob, ok := router.deps.Auth.Local.Get("bob")
	if !ok {
		t.Fatal("bob is not indexed after his own role write")
	}
	if bob.Role != auth.RoleMember {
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
	if bob, _ := router.deps.Auth.Local.Get("bob"); bob.Role != auth.RoleAdmin {
		t.Errorf("bob.role = %q after a write addressed as BOB, want admin", bob.Role)
	}
}

// TestLocalUserDTO pins the single user projection §9.1's list and §9.2's response share, including the
// token count's dependence on the concrete store being available.
func TestLocalUserDTO(t *testing.T) {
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
	cases := []struct {
		user      auth.LocalUser
		tokens    *auth.MemoryTokenStore
		hasTokens bool
		want      dto.User
	}{
		{auth.LocalUser{Username: "alice", Role: auth.RoleMember, PasswordHash: "*", DisplayName: "ignored"},
			tokens, true, dto.User{ID: "alice", Username: "alice", Source: "local", Sub: "alice", Role: dto.RoleMember, TokenCount: 2}},
		// A revoked token is not counted, and a user with no tokens answers 0 rather than omitting the field
		// in a way that reads as "unknown".
		{auth.LocalUser{Username: "bob", Role: auth.RoleReadOnly}, tokens, true,
			dto.User{ID: "bob", Username: "bob", Source: "local", Sub: "bob", Role: dto.RoleReadOnly, TokenCount: 0}},
		// No concrete store (v1's interface-only Authenticator): the projection still answers, without a count.
		{auth.LocalUser{Username: "carol", Role: auth.RoleAdmin}, nil, false,
			dto.User{ID: "carol", Username: "carol", Source: "local", Sub: "carol", Role: dto.RoleAdmin}},
		{auth.LocalUser{Username: "dave", Role: auth.RoleMember}, tokens, false,
			dto.User{ID: "dave", Username: "dave", Source: "local", Sub: "dave", Role: dto.RoleMember}},
	}
	for _, tc := range cases {
		// JSON-compared: dto.User holds a slice, so the structs are not directly comparable.
		got, err := json.Marshal(localUserDTO(tc.user, tc.tokens, tc.hasTokens))
		if err != nil {
			t.Fatalf("marshal the projection for %s: %v", tc.user.Username, err)
		}
		want, err := json.Marshal(tc.want)
		if err != nil {
			t.Fatalf("marshal the expected projection for %s: %v", tc.user.Username, err)
		}
		if string(got) != string(want) {
			t.Errorf("localUserDTO(%+v, hasTokens %v) = %s, want %s", tc.user, tc.hasTokens, got, want)
		}
	}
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
