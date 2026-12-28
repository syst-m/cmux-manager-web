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

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	// cs is the fake clientset underneath the fixture's kube.Client. The teardown's
	// bare-pod branch deletes through it (F115), and the fake deletes synchronously, so
	// a test can assert the pod is gone against cs — without racing the informer
	// cache the handler's own reads use.
	cs *fake.Clientset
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
	return &provisionFixture{router: router, store: st, token: raw, cs: cs}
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

// TestProvisionCreateDefaultsTheBlankImage pins F110's boundary contract, the second and final
// resolution: **the image is optional and a blank one takes the template's default** — the pinned
// newest registry tag in kube.defaultMachineImages, read here through the same exported
// DefaultMachineImage the handler applies, so this test grades the wiring and not a second copy
// of the value. A create whose image is blank — absent, empty, whitespace, explicit null —
// answers 201, applies the default, and the plan's After["image"] carries that same value: the
// dry-run must not preview "" while the apply lands a tag. The default is per-template — an
// orca body takes the orca default, not the cmux one — and a supplied image still wins: the 201
// carries back exactly the trimmed value the caller sent, never the default.
func TestProvisionCreateDefaultsTheBlankImage(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleAdmin)
	seedProvisionGrants(t, f.store, "tester", "scratch")
	applier := stubProvisionApplier(t)

	wantCmux, ok := kube.DefaultMachineImage("cmux")
	if !ok {
		t.Fatal("kube.DefaultMachineImage(\"cmux\") has no entry — the template and the default map disagree")
	}
	wantOrca, ok := kube.DefaultMachineImage("orca")
	if !ok {
		t.Fatal("kube.DefaultMachineImage(\"orca\") has no entry — the template and the default map disagree")
	}
	if wantCmux == wantOrca {
		t.Errorf("the cmux and orca defaults are both %q — the default map is not per-template", wantCmux)
	}

	for _, tc := range []struct{ name, body, want string }{
		{"no image at all", `{"namespace": "scratch"}`, wantCmux},
		{"empty string", `{"namespace": "scratch", "image": ""}`, wantCmux},
		{"whitespace only", `{"namespace": "scratch", "image": "   "}`, wantCmux},
		// An explicit null is a blank, not a value: encoding/json decodes it to "" and
		// the field is still missing. (`{}` with neither field is not this arm — the
		// namespace check runs first, and a body naming no namespace answers on that.)
		{"image: null", `{"namespace": "scratch", "image": null}`, wantCmux},
		// The default follows the template: an orca body takes the orca default.
		{"orca template", `{"namespace": "scratch", "template": "orca"}`, wantOrca},
	} {
		rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wiz-0", tc.body, f.token)
		if rec.Code != http.StatusCreated {
			t.Errorf("%s = %d, want 201: %s", tc.name, rec.Code, truncate(rec.Body.String()))
			continue
		}
		// The plan's After carries the image that will actually be applied — the defaulted
		// value, never the empty string the body carried.
		var result struct {
			After map[string]any `json:"after"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatalf("%s: decode the create result: %v (%s)", tc.name, err, truncate(rec.Body.String()))
		}
		if got, _ := result.After["image"].(string); got != tc.want {
			t.Errorf("%s: After[\"image\"] = %q, want the template default %q", tc.name, got, tc.want)
		}
	}
	if got := applier.applied[len(applier.applied)-1]; got.Image != wantOrca {
		t.Errorf("applied spec image = %q, want the orca default %q", got.Image, wantOrca)
	}

	// A supplied image still wins: the default never overrides an explicit choice.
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
		t.Errorf("After[\"image\"] = %q, want the caller's trimmed image — the default must not override it", got)
	}
}

// TestProvisionCreateRejectsYamlInjectionThroughImage is F2's boundary gate: the image is
// substituted into the machine template, so a value carrying YAML structure — a newline that
// widens the scalar into sibling keys (a privileged container), or a `---` that appends a whole
// second document — must be refused at the door with §1.3's validation_failed, before anything is
// ensured, applied, or audited. On the unfixed handler both payloads answer 201 and travel into
// the bundle as raw text.
//
// The positive leg pins the fix's cost side: a legitimate registry reference — the shape 18-
// provisioning's wizard fills — still answers 201 and reaches the applier verbatim.
func TestProvisionCreateRejectsYamlInjectionThroughImage(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleMember)
	seedProvisionGrants(t, f.store, "tester", "team-a")
	applier := stubProvisionApplier(t)

	for _, tc := range []struct{ name, body string }{
		{"sibling-key", `{"namespace":"team-a","template":"cmux","image":"nginx\n          securityContext:\n            privileged: true"}`},
		{"second-document", `{"namespace":"team-a","template":"cmux","image":"nginx\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: evil\n"}`},
		{"quote breakout", `{"namespace":"team-a","template":"cmux","image":"nginx\" # evil"}`},
	} {
		rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-pwn-0", tc.body, f.token)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422: %s", tc.name, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if code, _ := provisionError(t, rec); code != "validation_failed" {
			t.Errorf("%s: code = %q, want validation_failed", tc.name, code)
		}
	}
	if len(applier.applied) != 0 || len(applier.ensured) != 0 {
		t.Errorf("applied/ensured = %v/%v, want none — an injective image is refused before the render",
			applier.applied, applier.ensured)
	}

	// The happy path the fix must not break: a real-looking reference provisions.
	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-ok-0",
		`{"namespace":"team-a","template":"cmux","image":"registry.example.com/app:tag"}`, f.token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST provision with a legitimate image = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := applier.applied[len(applier.applied)-1]; got.Image != "registry.example.com/app:tag" {
		t.Errorf("applied spec image = %q, want the reference the caller sent", got.Image)
	}
}

// TestProvisionCreateRejectsYamlInjectionThroughNamespace is F2's sibling hole: __NAMESPACE__ is
// substituted into every document's metadata the same way __IMAGE__ is, and the grant-set check
// does not constrain an admin at all (scope == nil admits every namespace), so the body's
// namespace is the one injection channel that was unvalidated for the role that can write anywhere.
// A namespace is a DNS-1123 label by construction; the boundary says so and answers 422.
func TestProvisionCreateRejectsYamlInjectionThroughNamespace(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleAdmin) // unscoped: no grant set to fail against.
	applier := stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-pwn-1",
		`{"namespace":"ade-sandbox\nmetadata:\n  annotations:\n    x: \"y\"","image":"nginx"}`, f.token)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST provision with a structural namespace = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, _ := provisionError(t, rec); code != "validation_failed" {
		t.Errorf("code = %q, want validation_failed", code)
	}
	if len(applier.applied) != 0 || len(applier.ensured) != 0 {
		t.Errorf("applied/ensured = %v/%v, want none — an injective namespace is refused before the render",
			applier.applied, applier.ensured)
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

// provisionPodWithOwner is wsPod carrying one controller ownerReference of the given kind —
// the fixture the F115 guard needs, because the shape that matters is a pod whose name ends
// in digits but whose owner is NOT a StatefulSet.
func provisionPodWithOwner(name, kind, owner string) *corev1.Pod {
	p := wsPod(name)
	controller := true
	p.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "apps/v1", Kind: kind, Name: owner, Controller: &controller,
	}}
	return p
}

// TestProvisionDeleteTargetsTheRealMachine is F115's guard, and the one this handler family
// was missing: TestProvisionDeleteGateAndTrail discards the fake applier and asserts only 204
// and the audit rows, so reverting the owner resolution to pod.Name leaves the Go suite green.
// This test asserts the *value* handed to DestroyMachine, and — because the bare-pod branch
// deletes through the kube client rather than the applier — that the addressed pod actually
// goes down when there is no machine behind it.
//
// The CronJob case is the one that matters. If someone later "helpfully" restores the
// ordinal-strip fallback for non-StatefulSet owners (or hands DestroyMachine pod.Name again),
// the backup-1766553600 case records a destroy of machine "backup" and fails here — the
// unrelated machine's Services and <name>-data-* PVCs, which is exactly what the strip fed
// DestroyMachine before the fix.
//
// The StatefulSet case also pins F117: the executed audit row's Target names the machine —
// the StatefulSet that went down — not the pod that was addressed, and the dry-run plan's
// reversibility line offers POST of the machine's own name, since POST of the pod's name
// would mint a different machine.
func TestProvisionDeleteTargetsTheRealMachine(t *testing.T) {
	for _, tc := range []struct {
		name string
		pod  *corev1.Pod
		// machine is the name DestroyMachine must receive — the pod's controller
		// ownerReference when it is a StatefulSet, and "" when the pod must be deleted
		// itself and the machine applier must never be called.
		machine string
	}{
		{name: "StatefulSet-owned machine", pod: provisionPodWithOwner("cmux-dev-0", "StatefulSet", "cmux-dev"), machine: "cmux-dev"},
		// No owner and a numeric suffix: the strip would name machine "loose" —
		// there is no such machine, and the addressed pod is what must go down.
		{name: "ownerless pod with a numeric suffix", pod: wsPod("loose-3")},
		// The F115 case: a CronJob's Job pod in a user-writable namespace. Its name
		// ends in digits and its owner is a Job, so only the pod is the session.
		{name: "CronJob's Job pod", pod: provisionPodWithOwner("backup-1766553600", "Job", "backup")},
		// No owner, no numeric suffix: the pre-F115 pod.Name branch handed
		// DestroyMachine a name that matched no object — a 204 that tore nothing
		// down. The pod itself must go down.
		{name: "bare pod, no suffix", pod: wsPod("standalone")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProvisionFixture(t, auth.RoleAdmin, tc.pod)
			applier := stubProvisionApplier(t)

			rec := doRequestJSON(f.router, http.MethodDelete,
				"/api/v1/sessions/"+tc.pod.Name+"?confirm=true", "", f.token)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("DELETE ?confirm = %d, want 204: %s", rec.Code, truncate(rec.Body.String()))
			}

			// The value handed to DestroyMachine — the assertion the old test skipped.
			if tc.machine == "" {
				if len(applier.destroyed) != 0 {
					t.Fatalf("DestroyMachine calls = %v, want none — only a StatefulSet's "+
						"controller ownerReference may feed the prefix-deleting teardown (F115)",
						applier.destroyed)
				}
				// The addressed pod itself is what was deleted: the bare-pod branch
				// goes through kube.Client.DeletePod, and the fake clientset deletes
				// synchronously.
				if _, err := f.cs.CoreV1().Pods(tc.pod.Namespace).Get(context.Background(),
					tc.pod.Name, metav1.GetOptions{}); !kube.IsNotFound(err) {
					t.Errorf("pod %s still exists after DELETE (err = %v), want gone — the "+
						"204 must mean the addressed pod went down", tc.pod.Name, err)
				}
			} else {
				if got := applier.destroyed; len(got) != 1 || got[0] != [2]string{tc.pod.Namespace, tc.machine} {
					t.Fatalf("DestroyMachine calls = %v, want exactly [[%s %s]]", got, tc.pod.Namespace, tc.machine)
				}
			}

			// F117: the audit trail names what was torn down — the machine, when there
			// was one, and the pod otherwise.
			events, _, err := f.store.Audit().List(context.Background(), store.AuditQuery{Action: "sessions.delete"})
			if err != nil {
				t.Fatalf("audit list: %v", err)
			}
			wantTarget := tc.pod.Name
			if tc.machine != "" {
				wantTarget = tc.machine
			}
			executed := 0
			for _, ev := range events {
				if ev.DryRun {
					continue
				}
				executed++
				if ev.Target != wantTarget {
					t.Errorf("executed audit row target = %q, want %q", ev.Target, wantTarget)
				}
			}
			if executed != 1 {
				t.Errorf("executed audit rows = %d, want 1", executed)
			}
		})
	}
}

// TestProvisionDeletePlanNamesTheRealMachine pins F117's dry-run half: for a machine, the
// plan's reversibility line offers POST of the StatefulSet's name — the name that restores
// *that* machine — and never the pod's, because POST of cmux-dev-0 would mint StatefulSet
// cmux-dev-0 and pod cmux-dev-0-0, a different machine under a different id.
func TestProvisionDeletePlanNamesTheRealMachine(t *testing.T) {
	f := newProvisionFixture(t, auth.RoleAdmin, provisionPodWithOwner("cmux-dev-0", "StatefulSet", "cmux-dev"))
	stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodDelete, "/api/v1/sessions/cmux-dev-0?dryRun=true", "", f.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE ?dryRun = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var plan struct {
		Reversibility string   `json:"reversibility"`
		SideEffects   []string `json:"sideEffects"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the plan: %v (%s)", err, truncate(rec.Body.String()))
	}
	if !strings.Contains(plan.Reversibility, "sessions/cmux-dev —") {
		t.Errorf("reversibility = %q, want it to offer POST /api/v1/sessions/cmux-dev — the machine's own name", plan.Reversibility)
	}
	if strings.Contains(plan.Reversibility, "cmux-dev-0") {
		t.Errorf("reversibility = %q, want no POST of the pod's name — it would mint a different machine", plan.Reversibility)
	}
	found := false
	for _, s := range plan.SideEffects {
		if strings.Contains(s, "cmux-dev-data-") {
			found = true
		}
	}
	if !found {
		t.Errorf("sideEffects = %v, want the machine's PVC prefix cmux-dev-data-* named", plan.SideEffects)
	}
}

// TestProvisionCreateConflictResolvesTheSetSpelling is F118's guard: the conflict probe
// must resolve the same two spellings the reads do. POST of a StatefulSet's name against
// the machine it already materialised as pod <name>-0 is a conflict, not a silent re-apply
// — the probe only probed the bare name, so the repeat POST re-applied the bundle.
func TestProvisionCreateConflictResolvesTheSetSpelling(t *testing.T) {
	pod := wsPod("cmux-wp108-1-0") // the machine a POST of cmux-wp108-1 creates.
	f := newProvisionFixture(t, auth.RoleAdmin, pod)
	seedProvisionGrants(t, f.store, "tester", "scratch")
	applier := stubProvisionApplier(t)

	rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/sessions/cmux-wp108-1",
		`{"namespace": "scratch", "image": "registry/cmux-dev:1.4.2"}`, f.token)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST provision of the set's name over its <name>-0 pod = %d, want 409: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code, msg := provisionError(t, rec); code != "conflict" {
		t.Errorf("code = %q, want conflict (%s)", code, msg)
	} else if !strings.Contains(msg, "cmux-wp108-1-0") {
		t.Errorf("message = %q, want it to name the pod that answered", msg)
	}
	if len(applier.applied) != 0 || len(applier.ensured) != 0 {
		t.Errorf("applied/ensured = %v/%v, want none — the conflict answers before the render", applier.applied, applier.ensured)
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
