package api

// provision_test.go — M9's API surface: POST /api/v1/sessions/{id} and DELETE
// /api/v1/sessions/{id}. The file pins the grant/namespace contract both writes share —
// a member writes only into namespaces their grant set carries (the write counterpart of
// the list's scoping ruling, and mutation (1)'s target: drop the grant-set check and the
// namespace-permission case here dies), the conflict probe's scope, the 428 half of the
// teardown's confirmation gate, and the audit row the executed teardown leaves behind
// (mutation (3)'s target).
//
// The renderer is a fake rather than WP104's machine.go: the tests drive the seam provision.go
// declares — provisionApplier, overridden here the way kube's defaultExecutorFactory is
// overridden for the exec tests. The merge settled the seam's signatures to kube.MachineSpec
// and kube.MachineResult and added DestroyMachine to machine.go; the compile-time assertion
// in provision.go holds the three signatures against *kube.Client so drift on either side
// fails the build. ProvisionWithoutApplier pins the unwired case with an explicit nil, since
// the fixture's real Client now satisfies the interface by construction.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// fakeMachineApplier records every call the handler makes through the seam, so a test can
// assert what was rendered, ensured and destroyed without a cluster behind it.
type fakeMachineApplier struct {
	mu        sync.Mutex
	ensured   []string
	applied   []kube.MachineSpec
	destroyed [][2]string
}

var _ machineRenderer = (*fakeMachineApplier)(nil)

func (f *fakeMachineApplier) ApplyMachine(_ context.Context, spec kube.MachineSpec) (*kube.MachineResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = append(f.applied, spec)
	return nil, nil
}

func (f *fakeMachineApplier) EnsureNamespace(_ context.Context, namespace string) (*kube.MachineResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensured = append(f.ensured, namespace)
	return nil, nil
}

func (f *fakeMachineApplier) DestroyMachine(_ context.Context, namespace, name string) (*kube.MachineResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyed = append(f.destroyed, [2]string{namespace, name})
	return nil, nil
}

// stubProvisionApplier installs the fake as the seam's resolver for the router and returns
// it. The restore rides t.Cleanup, so a test that bailed early cannot leave the fake
// standing for the next one — the hub-hygiene rule WS105 filed, applied to this variable.
func stubProvisionApplier(t *testing.T) *fakeMachineApplier {
	t.Helper()
	saved := provisionApplier
	fakeApplier := &fakeMachineApplier{}
	t.Cleanup(func() { provisionApplier = saved })
	provisionApplier = func(*Router) machineRenderer { return fakeApplier }
	return fakeApplier
}

// provisionFixture is the router a provision test needs: a token-mode authenticator (the
// bearer branch, so the subject carries Owner/Username "tester" and the role the test asks
// for), a kube.Client over a fake clientset the test seeds pods into, a Store for the
// audit rows the writes leave, and auth.Config.Grants wired over the store's binding rows —
// the same closure shape main.go's buildDeps installs.
type provisionFixture struct {
	router *Router
	store  *store.Memory
	token  string
}

func newProvisionFixture(t *testing.T, role auth.Role, objects ...runtime.Object) *provisionFixture {
	t.Helper()
	cs := fake.NewSimpleClientset(objects...)
	client, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace}, cs)
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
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
	return &provisionFixture{router: router, store: st, token: raw}
}

// seedProvisionGrants writes the caller's namespace grants through the store — the same
// write path login.go's default seed and the grant routes use, applied directly where a test
// wants grants without a request.
func seedProvisionGrants(t *testing.T, st store.Store, sub string, namespaces ...string) {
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

// doRequestJSON runs one request through the full handler chain with a JSON body, the way
// http.Server would. doRequest (router_test.go) sends none, which is why every write test
// here carries its own.
func doRequestJSON(router *Router, method, path, body, token string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	router.ServeHTTP(rec, req)
	return rec
}

// provisionError decodes the §1.3 envelope's two fields a provision assertion reads.
func provisionError(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", truncate(rec.Body.String()), err)
	}
	return body.Error.Code, body.Error.Message
}

// TestProvisionCreateAppliesTheBundle: a member holding the target namespace provisions into
// it. The applier must see one EnsureNamespace for it and one ApplyMachine carrying the
// name, the namespace, the template (defaulting to cmux when the body omits it) and the
// owner (defaulting to the actor when the body omits it).
func TestProvisionCreateAppliesTheBundle(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleMember)
	seedProvisionGrants(t, f.store, "tester", "scratch", kube.DefaultNamespace)
	applier := stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wiz-0",
		`{"namespace": "scratch", "template": "orca", "image": "registry/cmux-orca:1.0"}`, f.token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST provision = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := applier.ensured; len(got) != 1 || got[0] != "scratch" {
		t.Errorf("EnsureNamespace calls = %v, want [scratch]", got)
	}
	if got := applier.applied; len(got) != 1 {
		t.Fatalf("ApplyMachine calls = %v, want exactly one", got)
	} else if want := (kube.MachineSpec{Name: "cmux-wiz-0", Namespace: "scratch", Template: "orca", Image: "registry/cmux-orca:1.0", Owner: "tester"}); got[0] != want {
		t.Errorf("applied spec = %+v, want %+v", got[0], want)
	}
	// A second create omitting template and owner takes both defaults. The image has no
	// default to take (F110), so it is the one field this body cannot omit.
	rec = doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wiz-1",
		`{"namespace": "scratch", "image": "registry/cmux-dev:1.4.2"}`, f.token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST provision (bare body) = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := applier.applied[len(applier.applied)-1]; got.Template != "cmux" || got.Owner != "tester" || got.Name != "cmux-wiz-1" {
		t.Errorf("bare-body spec = %+v, want template cmux, owner tester", got)
	}
}

// TestProvisionCreateRejectsUngrantedNamespace is mutation (1)'s target: the create into a
// namespace the caller's grant set does not carry answers 403 — the write counterpart of
// WP101's list-scoping ruling. Drop the grant-set check from the handler and this case is
// the one that dies.
func TestProvisionCreateRejectsUngrantedNamespace(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleMember)
	// The member holds only their own default namespace; "scratch" is someone else's.
	seedProvisionGrants(t, f.store, "tester", "cmux-u-tester")
	stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wiz-0",
		`{"namespace": "scratch", "image": "registry/cmux-dev:1.4.2"}`, f.token)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST provision into an ungranted namespace = %d, want 403: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, _ := provisionError(t, rec); code != "forbidden" {
		t.Errorf("code = %q, want forbidden", code)
	}
}

// TestProvisionCreateValidatesTheBody: the namespace is required, the template is one of
// the D8 pair, and the name must be a DNS label.
func TestProvisionCreateValidatesTheBody(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleAdmin)
	seedProvisionGrants(t, f.store, "tester", "scratch")
	stubProvisionApplier(t)

	for _, tc := range []struct{ name, path, body string }{
		{"no namespace", "/api/v1/sessions/cmux-wiz-0", `{"template": "cmux"}`},
		{"bad template", "/api/v1/sessions/cmux-wiz-0", `{"namespace": "scratch", "template": "zorb"}`},
		// A name outside the DNS-label grammar. (An *empty* one never reaches the handler:
		// the gate's route lookup answers not_found for "/api/v1/sessions/", so the case
		// is spelled with a non-empty value the handler can reject.)
		{"undns name", "/api/v1/sessions/UPPER", `{"namespace": "scratch"}`},
		// F105: a well-formed name the route tree reserves — `new` is the wizard. Drop
		// the reservedSegments check and this is the case that answers 201 and shadows
		// the wizard's own detail page forever.
		{"reserved segment", "/api/v1/sessions/new", `{"namespace": "scratch"}`},
	} {
		rec := doRequestJSON(f.router, http.MethodPost, tc.path, tc.body, f.token)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422: %s", tc.name, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if code, _ := provisionError(t, rec); code != "validation_failed" {
			t.Errorf("%s: code = %q, want validation_failed", tc.name, code)
		}
	}
}

// TestProvisionCreateConflicts: a create for a name the cache already holds, inside the
// caller's scope, is a 409 — the create is idempotent at the URL, not at the cluster. The
// conflict probe is scoped like the grant check: an admin (unscoped) sees the conflict; a
// member holding only their own namespace does not, and gets the create.
func TestProvisionCreateConflicts(t *testing.T) {
	pod := wsPod("cmux-dev-0") // default namespace; the member below scopes it away.
	f := newProvisionFixture(t, auth.RoleAdmin, pod)
	seedProvisionGrants(t, f.store, "tester", "scratch")
	applier := stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-dev-0",
		`{"namespace": "scratch", "image": "registry/cmux-dev:1.4.2"}`, f.token)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST provision over an existing session (admin) = %d, want 409: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, _ := provisionError(t, rec); code != "conflict" {
		t.Errorf("code = %q, want conflict", code)
	}
	if len(applier.applied) != 0 {
		t.Errorf("applied = %v, want none — the conflict answers before the render", applier.applied)
	}
}

// TestProvisionCreateRequiresAnImage pins F110's chosen contract: **the image is required and
// there is no default**, so a create whose image is blank — absent, or present and whitespace —
// answers 422 `validation_failed` naming the field, and nothing is applied or audited.
//
// The finding offered the mirror-image resolution too — default the image so the old
// "empty takes the template's default" hint became true — and this test is written against the
// one that was chosen, with the positive leg asserting *why* the other was rejected: the 201
// carries back exactly the image the caller sent, never a value the server invented. Drop the
// boundary check and the absent-image case falls through to kube.validateMachine's "Image is
// required", which is a different status and a message naming no fixable field.
func TestProvisionCreateRequiresAnImage(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleAdmin)
	seedProvisionGrants(t, f.store, "tester", "scratch")
	applier := stubProvisionApplier(t)

	for _, tc := range []struct{ name, body string }{
		{"no image at all", `{"namespace": "scratch"}`},
		{"empty string", `{"namespace": "scratch", "image": ""}`},
		{"whitespace only", `{"namespace": "scratch", "image": "   "}`},
		// An explicit null is a blank, not a value: encoding/json decodes it to "" and
		// the field is still missing. (`{}` with neither field is not this arm — the
		// namespace check runs first, and a body naming no namespace answers on that.)
		{"image: null", `{"namespace": "scratch", "image": null}`},
	} {
		rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wiz-0", tc.body, f.token)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422: %s", tc.name, rec.Code, truncate(rec.Body.String()))
			continue
		}
		code, _ := provisionError(t, rec)
		if code != "validation_failed" {
			t.Errorf("%s: code = %q, want validation_failed", tc.name, code)
			continue
		}
		// The issue names the field, the way every other required field's does.
		var body struct {
			Error struct {
				Details map[string]any `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode the error envelope: %v", tc.name, err)
		}
		issues, _ := body.Error.Details["issues"].([]any)
		found := false
		for _, raw := range issues {
			s, _ := raw.(string)
			if strings.HasPrefix(s, "image:") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no issue names `image` — details = %v", tc.name, body.Error.Details)
		}
	}
	if len(applier.applied) != 0 || len(applier.ensured) != 0 {
		t.Errorf("applied/ensured = %v/%v, want none — a rejected body renders nothing", applier.applied, applier.ensured)
	}

	// The positive leg: the image the caller sent travels into the spec and into the plan's
	// After verbatim. `After["image"]` carrying the caller's value — and not a defaulted one —
	// is the contract the finding asked to be pinned.
	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wiz-0",
		`{"namespace": "scratch", "image": "  registry/cmux-dev:1.4.2  "}`, f.token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST provision with an image = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := applier.applied[len(applier.applied)-1]; got.Image != "registry/cmux-dev:1.4.2" {
		t.Errorf("applied spec image = %q, want the trimmed value the caller sent", got.Image)
	}
	var result struct {
		After map[string]any `json:"after"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode the create result: %v (%s)", err, truncate(rec.Body.String()))
	}
	if got, _ := result.After["image"].(string); got != "registry/cmux-dev:1.4.2" {
		t.Errorf("After[\"image\"] = %q, want the caller's trimmed image — no default is invented", got)
	}
}

// TestProvisionDeleteGateAndTrail: the teardown is OQ-3's flagged half — a bare DELETE
// answers 428 dry_run_required, the plan rides in details.plan, and only the ?confirm=true
// replay destroys. The audit assertion is mutation (3)'s target: the executed teardown must
// stage a `sessions.delete` row (the generic wrapper's row would be named "sessions", the
// path minus its parameter — so the filter the row must survive is exact).
func TestProvisionDeleteGateAndTrail(t *testing.T) {
	pod := wsPod("cmux-wiz-1")
	f := newProvisionFixture(t, auth.RoleAdmin, pod)
	stubProvisionApplier(t)

	// The dry run answers the plan and destroys nothing.
	rec := doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-wiz-1?dryRun=true", "", f.token)
	if rec.Code != http.StatusOK || rec.Header().Get("X-DryRun") != "true" {
		t.Fatalf("DELETE ?dryRun = %d (X-DryRun %q), want 200 with the header", rec.Code, rec.Header().Get("X-DryRun"))
	}

	// A bare DELETE answers 428 and still destroys nothing.
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-wiz-1", "", f.token)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("bare DELETE = %d, want 428: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, _ := provisionError(t, rec); code != "dry_run_required" {
		t.Errorf("code = %q, want dry_run_required", code)
	}

	// The confirmed replay destroys the machine.
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-wiz-1?confirm=true", "", f.token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE ?confirm = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The audit trail: one executed row, one dry-run row, and nothing before the gate.
	events, _, err := f.store.Audit().List(context.Background(), store.AuditQuery{Action: "sessions.delete"})
	if err != nil {
		t.Fatalf("audit list: %v", err)
	}
	executed, dry := 0, 0
	for _, ev := range events {
		if ev.Action != "sessions.delete" {
			t.Errorf("audit row action = %q, want sessions.delete", ev.Action)
			continue
		}
		if ev.DryRun {
			dry++
		} else {
			executed++
			if ev.Result != "ok" || ev.Target != "cmux-wiz-1" {
				t.Errorf("executed row = result %q target %q, want ok/cmux-wiz-1", ev.Result, ev.Target)
			}
		}
	}
	if executed != 1 || dry != 1 {
		t.Errorf("audit rows: %d executed, %d dry-run, want 1 and 1", executed, dry)
	}
}

// TestProvisionDeleteScopedMember: the {id} resolves through the shared spine, so a member
// whose grant set does not name the pod's namespace gets the by-id denial — 404, not 403 —
// and the teardown never reaches the applier.
func TestProvisionDeleteScopedMember(t *testing.T) {
	pod := wsPod("cmux-dev-0") // lives in ade-sandbox.
	f := newProvisionFixture(t, auth.RoleMember, pod)
	seedProvisionGrants(t, f.store, "tester", "cmux-u-tester") // not ade-sandbox.
	applier := stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-dev-0", "", f.token)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("scoped member DELETE = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if len(applier.destroyed) != 0 {
		t.Errorf("destroyed = %v, want none", applier.destroyed)
	}

	// The same member holding the namespace gets the gate instead.
	seedProvisionGrants(t, f.store, "tester", kube.DefaultNamespace)
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-dev-0", "", f.token)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("granted member DELETE = %d, want 428: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestProvisionWithoutApplier: the route declares itself and the WP104 package has not
// merged — an unwired seam answers 501 like every other unwired dependency. This is also
// the state the branch ships in until machine.go lands: the default resolver's type
// assertion against the real *kube.Client is simply false today.
func TestProvisionWithoutApplier(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleAdmin, wsPod("cmux-dev-0"))
	// On the merged tree the fixture's Deps.Kube is a real *kube.Client and the default
	// resolver's assertion succeeds — so "no seam" is now the test's own override, the way
	// an unwired deployment answers. Before the merge the same assertion was simply false
	// and the route answered 501 by itself; the test pinning that behavior moved here.
	saved := provisionApplier
	t.Cleanup(func() { provisionApplier = saved })
	provisionApplier = func(*Router) machineRenderer { return nil }

	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-new-0",
		`{"namespace": "scratch"}`, f.token)
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("POST provision (no seam) = %d, want 501: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-dev-0", "", f.token)
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("DELETE provision (no seam) = %d, want 501: %s", rec.Code, truncate(rec.Body.String()))
	}
}
