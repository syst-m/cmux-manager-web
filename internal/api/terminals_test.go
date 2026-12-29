package api

// terminals_test.go — D6's /api/v1/terminals/* family over store.TerminalSessions()'s ts_
// rows. The file pins the CRUD contract: the create's two derivations (the name from the minted
// row id, the namespace from the machine's pod), the UNIQUE-name collision the store answers as
// a 409, the list's ?namespace= filter and 403 rule, the by-id denial, and — mutation (2)'s
// target — the delete's order: the captured argv assertion is what separates "delete kills the
// session" from "delete tidies the index". The exec side rides ws_test.go's fakeExecutor: a
// fake clientset has no SPDY server for the real one to reach, and the URL the factory hands it
// carries the argv the kill was built from.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// terminalsFixture is the router a terminals test needs: a token-mode authenticator (Owner/
// Username "tester", the role asked for), a kube.Client over a fake clientset behind
// ws_test.go's fakeExecutor, a Store so the ts_ rows and the audit rows are readable, and
// auth.Config.Grants wired over the store's binding rows.
type terminalsFixture struct {
	router *Router
	store  *store.Memory
	tokens *auth.MemoryTokenStore
	exec   *fakeExecutor
	token  string
}

func newTerminalsFixture(t *testing.T, role auth.Role, objects ...runtime.Object) *terminalsFixture {
	t.Helper()
	exec := newFakeExecutor(wsExecScript{})
	cs := fake.NewSimpleClientset(objects...)
	client, err := kube.NewWithExecutor(
		kube.Config{Namespace: kube.DefaultNamespace, API: "https://kube.test:6443"}, cs, exec.executor())
	if err != nil {
		t.Fatalf("kube.NewWithExecutor: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{
		ID: "tok_test", Owner: "tester", Role: role, CreatedAt: now(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	a, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	st := store.NewMemory()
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
	router, err := NewRouter(Deps{Auth: a, Kube: client, Store: st})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return &terminalsFixture{router: router, store: st, tokens: tokens, exec: exec, token: raw}
}

// seedTerminalGrants writes the caller's namespace grants through the store, the same
// shape provision_test.go's seed uses.
func seedTerminalGrants(t *testing.T, st store.Store, sub string, namespaces ...string) {
	t.Helper()
	ctx := context.Background()
	for _, ns := range namespaces {
		if err := st.Namespaces().Put(ctx, store.NamespaceGrant{
			Namespace: ns, Sub: sub, Username: sub,
		}); err != nil {
			t.Fatalf("seed grant %s/%s: %v", sub, ns, err)
		}
	}
}

// terminalBody is the wire shape the family answers with — the TerminalSession dto.
type terminalBody struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Socket     *string `json:"socket"`
	Machine    string  `json:"machine"`
	Namespace  string  `json:"namespace"`
	Owner      string  `json:"owner"`
	CreatedAt  string  `json:"createdAt"`
	LastSeenAt string  `json:"lastSeenAt"`
}

func decodeTerminal(t *testing.T, rec *httptest.ResponseRecorder) terminalBody {
	t.Helper()
	var body terminalBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode terminal body %q: %v", truncate(rec.Body.String()), err)
	}
	return body
}

// createTerminal is the family's common step: register one terminal and return the row.
func createTerminal(t *testing.T, f *terminalsFixture, body string) terminalBody {
	t.Helper()
	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/terminals", body, f.token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /terminals %s = %d, want 201: %s", body, rec.Code, truncate(rec.Body.String()))
	}
	return decodeTerminal(t, rec)
}

// TestTerminalsCreateDerivesBothFields: only the machine is required; the name derives from
// the minted row id (wsExecResolve's own convention, so the two minters cannot collide) and
// the namespace from the machine's pod in the cache.
func TestTerminalsCreateDerivesBothFields(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	row := createTerminal(t, f, `{"machine": "cmux-dev-0"}`)

	if !strings.HasPrefix(row.ID, "ts_") {
		t.Errorf("id = %q, want the ts_ shape", row.ID)
	}
	if !strings.HasPrefix(row.Name, "term-") || row.Name != "term-"+strings.TrimPrefix(row.ID, "ts_") {
		t.Errorf("name = %q (id %q), want term-<id suffix>", row.Name, row.ID)
	}
	if row.Namespace != kube.DefaultNamespace {
		t.Errorf("namespace = %q, want the pod's namespace %q", row.Namespace, kube.DefaultNamespace)
	}
	if row.Machine != "cmux-dev-0" || row.Owner != "tester" {
		t.Errorf("row = %+v, want machine cmux-dev-0, owner tester", row)
	}
	if row.Socket == nil || *row.Socket != "cmux-tester" {
		t.Errorf("socket = %v, want cmux-tester", row.Socket)
	}
}

// TestTerminalsCreateRequiresMachine: the machine is the one field a create cannot derive.
func TestTerminalsCreateRequiresMachine(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/terminals", `{"name": "term-x"}`, f.token)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /terminals (no machine) = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, _ := provisionError(t, rec); code != "validation_failed" {
		t.Errorf("code = %q, want validation_failed", code)
	}
	// An unknown machine names no namespace either — the derivation fails the same way.
	rec = doRequestJSON(f.router, http.MethodPost, "/api/v1/terminals", `{"machine": "ghost-0"}`, f.token)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /terminals (unknown machine) = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestTerminalsCreateNameCollision: names are the ts_ table's UNIQUE column; the second write
// of a taken name is a conflict, both drivers mapping the refusal out of ErrInvalidConfig.
func TestTerminalsCreateNameCollision(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	first := createTerminal(t, f, `{"machine": "cmux-dev-0", "name": "term-a"}`)
	if first.Name != "term-a" {
		t.Fatalf("name = %q, want term-a", first.Name)
	}
	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/terminals",
		`{"machine": "cmux-dev-0", "name": "term-a"}`, f.token)
	if rec.Code != http.StatusConflict {
		t.Fatalf("collision POST = %d, want 409: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, _ := provisionError(t, rec); code != "conflict" {
		t.Errorf("code = %q, want conflict", code)
	}
}

// TestTerminalsCreateNamespaceGrant: a member registering a terminal is checked against their
// grant set like the provision create is — the write half of the family's scoping rule.
func TestTerminalsCreateNamespaceGrant(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleMember, wsPod("cmux-dev-0"))
	seedTerminalGrants(t, f.store, "tester", "cmux-u-tester")

	// The derived namespace (the pod's, ade-sandbox) is outside the member's grants.
	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/terminals", `{"machine": "cmux-dev-0"}`, f.token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /terminals (ungranted derived namespace) = %d, want 403: %s", rec.Code, truncate(rec.Body.String()))
	}
	// The explicit one is.
	row := createTerminal(t, f, `{"machine": "cmux-dev-0", "namespace": "cmux-u-tester"}`)
	if row.Namespace != "cmux-u-tester" {
		t.Errorf("namespace = %q, want cmux-u-tester", row.Namespace)
	}
}

// TestTerminalsReadBack: the list carries the row with §1.4's envelope, the by-id read
// answers it, and an unknown id is the not_found 404.
func TestTerminalsReadBack(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	created := createTerminal(t, f, `{"machine": "cmux-dev-0"}`)

	var list struct {
		Items      []terminalBody `json:"items"`
		TotalCount int64          `json:"totalCount"`
		NextCursor *string        `json:"nextCursor"`
	}
	rec := doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals", "", f.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /terminals = %d: %s", rec.Code, truncate(rec.Body.String()))
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.TotalCount != 1 || len(list.Items) != 1 || list.Items[0].ID != created.ID {
		t.Errorf("list = %+v, want the one row %s", list, created.ID)
	}

	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/"+created.ID, "", f.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET one = %d: %s", rec.Code, truncate(rec.Body.String()))
	}
	one := decodeTerminal(t, rec)
	if one.ID != created.ID || one.Name != created.Name {
		t.Errorf("get one = %+v, want the created row", one)
	}

	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/ts_ghost", "", f.token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET unknown = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The namespace filter: the row's own namespace finds it; any other finds nothing.
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals?namespace="+kube.DefaultNamespace, "", f.token)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode filtered list: %v", err)
	}
	if list.TotalCount != 1 {
		t.Errorf("filtered list total = %d, want 1", list.TotalCount)
	}
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals?namespace=somewhere-else", "", f.token)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode filtered list: %v", err)
	}
	if list.TotalCount != 0 || len(list.Items) != 0 {
		t.Errorf("foreign-namespace list = %+v, want empty", list)
	}
	// The same parameter on an unscoped caller is a plain filter and answers 200 — the
	// 403 rule is the member's (the WP101 review's D, restated for this family); the member
	// fixture below covers that half.
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals?namespace=somewhere-else", "", f.token)
	if rec.Code != http.StatusOK {
		t.Errorf("admin ?namespace= = %d, want 200 (a plain filter): %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestTerminalsScopedMember: the member rule on both parameter and row — ?namespace= outside
// the grant set answers 403, and a row in an ungranted namespace answers 404 by id.
func TestTerminalsScopedMember(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleMember, wsPod("cmux-dev-0"))
	seedTerminalGrants(t, f.store, "tester", "cmux-u-tester")
	row := createTerminal(t, f, `{"machine": "cmux-dev-0", "namespace": "cmux-u-tester"}`)

	rec := doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals?namespace=somewhere-else", "", f.token)
	if rec.Code != http.StatusForbidden {
		t.Errorf("member ?namespace= foreign = %d, want 403: %s", rec.Code, truncate(rec.Body.String()))
	}

	// A second member without the grant: the row reads as 404 to them, and the delete never
	// reaches the exec — the by-id denial closes before the kill. The token rides the same
	// store the fixture's authenticator holds, so the second credential resolves.
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := f.tokens.Add(raw, auth.TokenRecord{
		ID: "tok_bob", Owner: "bob", Role: auth.RoleMember, CreatedAt: now(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	// The same router serves both credentials; bob's token authenticates as the second member.
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/"+row.ID, "", raw)
	if rec.Code != http.StatusNotFound {
		t.Errorf("bob GETs the row = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	before := len(f.exec.execCommands())
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+row.ID, "", raw)
	if rec.Code != http.StatusNotFound {
		t.Errorf("bob DELETEs the row = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if after := len(f.exec.execCommands()); after != before {
		t.Errorf("exec dialed %d time(s) for a denied delete, want 0", after-before)
	}
	// The owner still sees and may delete it.
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/"+row.ID, "", f.token)
	if rec.Code != http.StatusOK {
		t.Errorf("owner GET = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestTerminalsDeleteKillsThenRemoves is mutation (2)'s target. The delete execs the kill
// half of the attach line on the machine — the captured argv is the only observation point —
// and removes the row. The order matters: the argv assertion is what says the delete kills
// the session, not that it tidies the index; and the row's absence afterwards says the kill
// was not the whole story either.
func TestTerminalsDeleteKillsThenRemoves(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	row := createTerminal(t, f, `{"machine": "cmux-dev-0", "name": "term-kill"}`)

	rec := doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+row.ID, "", f.token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /terminals/{id} = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The kill argv: tmux -L cmux-tester kill-session -t term-kill, on the machine.
	commands := f.exec.execCommands()
	if len(commands) != 1 {
		t.Fatalf("exec dialed %d time(s), want exactly one", len(commands))
	}
	want := []string{"tmux", "-L", "cmux-tester", "kill-session", "-t", "term-kill"}
	got := commands[0]
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("kill argv = %v, want %v", got, want)
	}

	// The row is gone — the store answers its ErrNotFound.
	if _, err := f.store.TerminalSessions().Get(context.Background(), row.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get after delete: err = %v, want ErrNotFound", err)
	}

	// The paper trail: one executed terminals.delete row.
	events, _, err := f.store.Audit().List(context.Background(), store.AuditQuery{Action: "terminals.delete"})
	if err != nil {
		t.Fatalf("audit list: %v", err)
	}
	if len(events) != 1 || events[0].Target != row.ID || events[0].DryRun {
		t.Errorf("audit rows = %+v, want the one executed row for %s", events, row.ID)
	}
}

// TestTerminalsDeleteDryRun: the dry-run arm answers the plan and touches nothing — no kill,
// no removal.
func TestTerminalsDeleteDryRun(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	row := createTerminal(t, f, `{"machine": "cmux-dev-0"}`)

	rec := doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+row.ID+"?dryRun=true", "", f.token)
	if rec.Code != http.StatusOK || rec.Header().Get("X-DryRun") != "true" {
		t.Fatalf("DELETE ?dryRun = %d (X-DryRun %q), want 200 with the header", rec.Code, rec.Header().Get("X-DryRun"))
	}
	if len(f.exec.execCommands()) != 0 {
		t.Errorf("exec dialed %d time(s) for a dry run, want 0", len(f.exec.execCommands()))
	}
	if _, err := f.store.TerminalSessions().Get(context.Background(), row.ID); err != nil {
		t.Errorf("Get after dry run: %v, want the row still present", err)
	}
}

// TestTerminalsDeleteScopedKill: the kill lands on the row's own socket even when the deleter
// is not the owner — an admin deleting someone else's terminal kills on cmux-<owner>.
func TestTerminalsDeleteScopedKill(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	// The row as an exec session would have written it: the owner's appuser on the socket.
	if err := f.store.TerminalSessions().Put(context.Background(), store.TerminalSession{
		Name: "term-bobs", Socket: "cmux-bob", Machine: "cmux-dev-0",
		Namespace: kube.DefaultNamespace, Owner: "bob",
	}); err != nil {
		t.Fatalf("seed terminal: %v", err)
	}
	rows, _, err := f.store.TerminalSessions().List(context.Background(), "", 0, "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("list seed: %v (%d rows)", err, len(rows))
	}
	rec := doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+rows[0].ID, "", f.token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin DELETEs bob's terminal = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
	}
	commands := f.exec.execCommands()
	if len(commands) != 1 {
		t.Fatalf("exec dialed %d time(s), want one", len(commands))
	}
	want := []string{"tmux", "-L", "cmux-bob", "kill-session", "-t", "term-bobs"}
	if strings.Join(commands[0], " ") != strings.Join(want, " ") {
		t.Errorf("kill argv = %v, want %v", commands[0], want)
	}
}

// ——— F3: the member's grant set must bind the rows, not only the parameter ———
//
// Both halves are the authorization hole the security review filed as F3. F3(a): the unparameterised
// list ignored the caller's scope entirely, so a member granted one namespace received every ts_ row
// in the cluster — machine, namespace, owner username, tmux session name and socket, fleet-wide.
// F3(b): get/delete checked the namespace grant and nothing else, so a member granted team-a could
// read and DELETE another owner's row in team-a — and the delete execs `tmux -L cmux-<victim>
// kill-session`, taking the victim's shell and scrollback with it.

// TestTerminalsListMemberSeesOnlyGrantedNamespaces is F3(a)'s guard. The member holds one
// namespace; the unparameterised list must answer the intersection of the index with the grant
// set (handleSessions' rule restated for the terminal family), and an admin — the population
// the scoping rule never binds — still sees every row.
func TestTerminalsListMemberSeesOnlyGrantedNamespaces(t *testing.T) {
	ctx := context.Background()
	seed := func(t *testing.T, f *terminalsFixture) {
		t.Helper()
		for _, row := range []store.TerminalSession{
			{Name: "term-a", Socket: "cmux-tester", Machine: "cmux-dev-0", Namespace: "team-a", Owner: "tester"},
			{Name: "term-b", Socket: "cmux-bob", Machine: "cmux-dev-0", Namespace: "team-b", Owner: "bob"},
		} {
			if err := f.store.TerminalSessions().Put(ctx, row); err != nil {
				t.Fatalf("seed terminal %q: %v", row.Name, err)
			}
		}
	}

	f := newTerminalsFixture(t, auth.RoleMember, wsPod("cmux-dev-0"))
	seedTerminalGrants(t, f.store, "tester", "team-a")
	seed(t, f)

	type listBody struct {
		Items      []terminalBody `json:"items"`
		TotalCount int64          `json:"totalCount"`
	}
	// The unparameterised list: only the granted namespace's row answers.
	rec := doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals", "", f.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("member GET /terminals = %d: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body listBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode member list: %v", err)
	}
	if body.TotalCount != 1 || len(body.Items) != 1 || body.Items[0].Namespace != "team-a" {
		t.Errorf("member's unparameterised list = %+v, want only the team-a row — F3(a): the fleet-wide index "+
			"leaked to a member holding one namespace", body)
	}
	for _, item := range body.Items {
		if item.Owner == "bob" {
			t.Errorf("the member's list carries another tenant's row %+v", item)
		}
	}

	// The admin path is untouched: an admin is unscoped and still sees every row.
	admin := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	seed(t, admin)
	rec = doRequestJSON(admin.router, http.MethodGet, "/api/v1/terminals", "", admin.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /terminals = %d: %s", rec.Code, truncate(rec.Body.String()))
	}
	body = listBody{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode admin list: %v", err)
	}
	if body.TotalCount != 2 || len(body.Items) != 2 {
		t.Errorf("admin's list = %+v, want both rows — the admin path must never be scoped", body)
	}
}

// TestTerminalsForeignOwnerDenied is F3(b)'s guard. The member holds the row's namespace but is
// not its owner: get answers 404, delete answers 404 without reaching the exec, and the member's
// own row in the same namespace still reads and deletes. The admin still reads and deletes the
// foreign row — the ownership rule binds members, not admins.
func TestTerminalsForeignOwnerDenied(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleMember, wsPod("cmux-dev-0"))
	seedTerminalGrants(t, f.store, "tester", "team-a")
	ctx := context.Background()
	// Bob's row, inside a namespace the member holds — the exact shape the namespace-only check let
	// through: granted team-a, Bob's terminal lives in team-a.
	if err := f.store.TerminalSessions().Put(ctx, store.TerminalSession{
		Name: "term-bobs", Socket: "cmux-bob", Machine: "cmux-dev-0",
		Namespace: "team-a", Owner: "bob",
	}); err != nil {
		t.Fatalf("seed bob's terminal: %v", err)
	}
	rows, _, err := f.store.TerminalSessions().List(ctx, "team-a", 0, "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("list seed: %v (%d rows)", err, len(rows))
	}
	bobs := rows[0]

	rec := doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/"+bobs.ID, "", f.token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("member GETs another owner's row = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	before := len(f.exec.execCommands())
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+bobs.ID, "", f.token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("member DELETEs another owner's row = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if after := len(f.exec.execCommands()); after != before {
		t.Errorf("exec dialed %d time(s) for a denied delete, want 0 — the kill must not reach another user's socket", after-before)
	}
	if _, err := f.store.TerminalSessions().Get(ctx, bobs.ID); err != nil {
		t.Errorf("bob's row after the denied delete: %v, want it still present", err)
	}

	// The member's own row in the same namespace: reads and deletes, on the member's own socket.
	mine := createTerminal(t, f, `{"machine": "cmux-dev-0", "namespace": "team-a"}`)
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/"+mine.ID, "", f.token)
	if rec.Code != http.StatusOK {
		t.Errorf("owner GETs own row = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+mine.ID, "", f.token)
	if rec.Code != http.StatusNoContent {
		t.Errorf("owner DELETEs own row = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The admin path is untouched: an admin reads and deletes any row, owner or not.
	admin := newTerminalsFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	if err := admin.store.TerminalSessions().Put(ctx, store.TerminalSession{
		Name: "term-bobs", Socket: "cmux-bob", Machine: "cmux-dev-0",
		Namespace: "team-a", Owner: "bob",
	}); err != nil {
		t.Fatalf("seed admin fixture's terminal: %v", err)
	}
	admRows, _, err := admin.store.TerminalSessions().List(ctx, "team-a", 0, "")
	if err != nil || len(admRows) != 1 {
		t.Fatalf("admin list seed: %v (%d rows)", err, len(admRows))
	}
	rec = doRequestJSON(admin.router, http.MethodGet, "/api/v1/terminals/"+admRows[0].ID, "", admin.token)
	if rec.Code != http.StatusOK {
		t.Errorf("admin GETs another owner's row = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequestJSON(admin.router, http.MethodDelete, "/api/v1/terminals/"+admRows[0].ID, "", admin.token)
	if rec.Code != http.StatusNoContent {
		t.Errorf("admin DELETEs another owner's row = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestTerminalsRevokedGrantDeniesOwnedRow pins the namespace half of terminalRow's denial: the
// grant set resolves per request (C3 — no in-process grant cache), so revoking a member's grant
// on a namespace they still own a row in must 404 by id at once, and the list must stop answering
// it. The owner check alone cannot catch this shape — the member IS the owner — which is why
// terminalRow keeps both conditions: the grant set is the tenancy boundary, ownership the object
// boundary inside it, and neither subsumes the other.
func TestTerminalsRevokedGrantDeniesOwnedRow(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleMember, wsPod("cmux-dev-0"))
	seedTerminalGrants(t, f.store, "tester", "team-a")
	row := createTerminal(t, f, `{"machine": "cmux-dev-0", "namespace": "team-a"}`)

	// The grant is revoked mid-session; the row is still the member's.
	if err := f.store.Namespaces().Delete(context.Background(), "tester", "team-a"); err != nil {
		t.Fatalf("revoke the grant: %v", err)
	}

	rec := doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals/"+row.ID, "", f.token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("member GETs own row after the grant was revoked = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	before := len(f.exec.execCommands())
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/terminals/"+row.ID, "", f.token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("member DELETEs own row after the grant was revoked = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if after := len(f.exec.execCommands()); after != before {
		t.Errorf("exec dialed %d time(s) for the revoked delete, want 0", after-before)
	}
	rec = doRequestJSON(f.router, http.MethodGet, "/api/v1/terminals", "", f.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /terminals after revocation = %d: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body struct {
		Items      []terminalBody `json:"items"`
		TotalCount int64          `json:"totalCount"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if body.TotalCount != 0 || len(body.Items) != 0 {
		t.Errorf("list after revocation = %+v, want empty — the revoked namespace's rows must not answer", body)
	}
}

// TestTerminalsScopedListHonoursTheCursor is WS1's pagination guard. The scoped member's list
// intersects the grant set in memory and used to answer the first `limit` rows while IGNORING the
// request's cursor — a member paging past the first page got the first page again, forever. With
// tabs the index answers N rows per user per machine, so the cursor is load-bearing: the walk must
// honour it, and a member paging past the end gets an empty page, never the first page back.
func TestTerminalsScopedListHonoursTheCursor(t *testing.T) {
	ctx := context.Background()
	f := newTerminalsFixture(t, auth.RoleMember, wsPod("cmux-dev-0"))
	seedTerminalGrants(t, f.store, "tester", "team-a")
	for i, name := range []string{"term-a1", "term-a2", "term-a3"} {
		row := store.TerminalSession{
			ID: store.NewID("ts"), Name: name, Socket: "cmux-tester", Machine: "cmux-dev-0",
			Namespace: "team-a", Owner: "tester",
		}
		_ = i
		if err := f.store.TerminalSessions().Put(ctx, row); err != nil {
			t.Fatalf("seed %q: %v", name, err)
		}
	}

	type listBody struct {
		Items      []terminalBody `json:"items"`
		TotalCount int64          `json:"totalCount"`
		NextCursor *string        `json:"nextCursor"`
	}
	page := func(cursor string) listBody {
		t.Helper()
		path := "/api/v1/terminals?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec := doRequestJSON(f.router, http.MethodGet, path, "", f.token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, truncate(rec.Body.String()))
		}
		var body listBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		return body
	}

	// Page one: the first two granted rows, and a cursor that moves.
	first := page("")
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %+v, want 2 items and a nextCursor", first)
	}
	// Page two: the NEXT rows — not the first two again. The cursor is the store's own
	// offset (a string over the unfiltered index), so it moves even when the granted set
	// is small; what the assertion pins is that the page CHANGES. The mutation that
	// reverts the cursor handling answers page one here, and this is the one that dies.
	second := page(*first.NextCursor)
	if len(second.Items) == 0 {
		t.Fatalf("second page is empty with cursor %q (totalCount %d) — the cursor was dropped", *first.NextCursor, first.TotalCount)
	}
	if second.Items[0].Name == first.Items[0].Name && len(second.Items) == len(first.Items) {
		t.Errorf("second page repeats the first (%q) — the scoped list ignores its cursor", second.Items[0].Name)
	}
	// Past the end: empty, never the first page back.
	third := page("99")
	if len(third.Items) != 0 {
		t.Errorf("page past the end = %+v, want empty", third)
	}
}
