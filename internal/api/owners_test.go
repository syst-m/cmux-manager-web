package api

// owners_test.go — wp-users-rbac's pin on the machine-owner pair (index rows 50–51).
//
// Three readings, on the fixture shape TestSessionTenancyScoping established:
//
//   - the read answers the stamp off the StatefulSet, by either machine spelling
//     (bare name, ordinal-0 pod), and null is a real answer for a machine whose
//     set carries no stamp;
//   - the write moves the stamp and the move is observable: the patched object is
//     the response, and the informer cache — the fake clientset's watch behind it —
//     converges on the new value, so a later GET reads it back;
//   - the by-id ruling holds: a scoped member outside the machine's namespace gets
//     404 on both rows (never 403 — the enumeration-oracle ruling §4.1 states),
//     and a member who is scoped *in* but not an admin still gets 403 on the write
//     (the role floor is a different gate from the scope ruling, §2.6).

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// ownerFixture returns the StatefulSet a reassignment patches, stamped with the
// owner the read must answer: the D8 stamp, in the fake clientset, under the pod's
// name — ownerStatefulSet resolves cmux-dev-0 to cmux-dev by the convention, which
// is the resolution the handlers read through.
func ownerFixture(owner string) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:        fixtureOwner,
			Namespace:   kube.DefaultNamespace,
			Annotations: map[string]string{ownerAnnotation: owner},
		},
	}
}

// pollCachedOwner waits for the informer cache to converge on the patch — the fake
// clientset's watch delivers, but delivery is asynchronous and a GET issued the
// instant the PATCH returned can still read the pre-patch object. The ceiling is
// generous (2 s) because the assertion is convergence, not latency: a cache that
// never converges fails, a cache that converges in 5 ms passes. It returns the
// last value it saw, stamped or not, so the caller's failure message can name it.
func pollCachedOwner(t *testing.T, r *Router, name, want string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	got := "<none>"
	for time.Now().Before(deadline) {
		if sts, err := r.deps.Kube.GetStatefulSet(name); err == nil {
			got = sts.Annotations[ownerAnnotation]
			if got == want {
				return got
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return got
}

func TestSessionOwnerReadAndReassign(t *testing.T) {
	st := store.NewMemory()
	dev := stubPod("cmux-dev-0", fixtureImage, labelled("cmux-dev"))
	router, adminToken := sessionRouter(t, st, nil, dev, ownerFixture("alice"))

	// The read, by both spellings: the pod's name and the set's.
	for _, id := range []string{"cmux-dev-0", "cmux-dev"} {
		rec := doRequest(router, http.MethodGet, "/api/v1/sessions/"+id+"/owner", adminToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("admin GET %s/owner = %d, want 200: %s", id, rec.Code, truncate(rec.Body.String()))
		}
		var out dto.MachineOwnerResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode the owner read for %s: %v", id, err)
		}
		if out.Owner == nil || *out.Owner != "alice" {
			t.Errorf("GET %s/owner = %+v, want owner alice", id, out)
		}
	}

	// §1.7's probe answers the plan and writes nothing.
	rec := doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/owner?dryRun=true", adminToken, `{"owner":"bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run PUT owner = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the dry-run plan: %v", err)
	}
	if !plan.DryRun {
		t.Errorf("dry-run plan = %+v, want the dryRun arm", plan)
	}
	if plan.Action != "sessions.cmux-dev-0.owner" {
		t.Errorf("plan action = %q, want sessions.cmux-dev-0.owner (the path's own segments, the convention users.tester.role set)", plan.Action)
	}
	if plan.Before["owner"] != "alice" || plan.After["owner"] != "bob" {
		t.Errorf("plan before/after = %v/%v, want alice/bob", plan.Before["owner"], plan.After["owner"])
	}

	// The confirmed write: the response is the patched object's stamp, not a
	// re-read of a cache that may not have observed the patch yet.
	rec = doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/owner", adminToken, `{"owner":"bob"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT owner = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var out dto.MachineOwnerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode the owner write: %v", err)
	}
	if out.Owner == nil || *out.Owner != "bob" {
		t.Errorf("PUT owner response = %+v, want owner bob", out)
	}

	// The move is in the cluster, not just the response: the informer converges.
	if got := pollCachedOwner(t, router, fixtureOwner, "bob"); got != "bob" {
		t.Errorf("cached statefulset owner = %q, want bob after the patch", got)
	}
	// … and the read answers it back, the round trip a client actually makes.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev/owner", adminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET owner after the write = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	out = dto.MachineOwnerResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode the owner re-read: %v", err)
	}
	if out.Owner == nil || *out.Owner != "bob" {
		t.Errorf("GET owner after the write = %+v, want owner bob", out)
	}
}

func TestSessionOwnerReadsNullForAnUnstampedMachine(t *testing.T) {
	st := store.NewMemory()
	dev := stubPod("cmux-dev-0", fixtureImage, labelled("cmux-dev"))
	// The set carries no stamp — a fixture machine, or one created before D8's
	// stamp existed. Null is the honest answer, not an error.
	bare := ownerFixture("placeholder")
	bare.Annotations = nil
	router, adminToken := sessionRouter(t, st, nil, dev, bare)

	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/owner", adminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET owner of an unstamped machine = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var out dto.MachineOwnerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Owner != nil {
		t.Errorf("GET owner = %+v, want owner null for a machine with no stamp", out)
	}
}

func TestSessionOwnerValidation(t *testing.T) {
	st := store.NewMemory()
	dev := stubPod("cmux-dev-0", fixtureImage, labelled("cmux-dev"))
	router, adminToken := sessionRouter(t, st, nil, dev, ownerFixture("alice"))

	// An empty or whitespace owner is a body problem: 422, §1.3's validation shape.
	for _, body := range []string{`{"owner":""}`, `{"owner":"   "}`, `{}`} {
		rec := doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/owner", adminToken, body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("PUT owner %s = %d, want 422: %s", body, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if code := errorCode(t, rec); code != "validation_failed" {
			t.Errorf("PUT owner %s code = %q, want validation_failed", body, code)
		}
	}
	// A body that is not JSON at all is the caller's malformed request.
	rec := doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/owner", adminToken, `not json`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PUT owner (malformed) = %d, want 400: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestSessionOwnerScopingIsTheByIdRuling is the negative test that matters on this
// pair: the route may not become an enumeration oracle. bob holds cmux-u-bob and
// nothing else; cmux-dev lives in the fixture's namespace. Both rows answer 404 to
// him — GET and PUT alike, so a PUT probe cannot distinguish "exists, not yours"
// from "no such machine" either. A member scoped *in* but not an admin is turned
// away from the write by the role floor (403, §2.6) — the scope ruling and the
// role gate are two gates, and this pins that both hold.
func TestSessionOwnerScopingIsTheByIdRuling(t *testing.T) {
	st := store.NewMemory()
	dev := stubPod("cmux-dev-0", fixtureImage, labelled("cmux-dev"))
	router, adminToken := sessionRouter(t, st, nil, dev, ownerFixture("alice"))

	ctx := context.Background()
	if err := st.Users().Upsert(ctx, store.User{
		ID: "bob", Username: "bob", Source: "local", Sub: "bob", Role: store.RoleMember,
	}); err != nil {
		t.Fatalf("seed bob's user row: %v", err)
	}
	seedGrants(t, st, "bob", "cmux-u-bob")
	tokens, ok := router.tokenStore()
	if !ok {
		t.Fatal("the fixture's TokenStore is not the memory implementation the helper installs")
	}
	if err := tokens.Add("cmxweb_bob", auth.TokenRecord{
		ID: "tok_bob", Owner: "bob", Role: auth.RoleMember, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("tokens.Add(bob): %v", err)
	}

	// Scoped out: the read is a 404, the code the by-id ruling words — the route
	// may only ever say "no such session", never "exists but not yours". The write
	// never reaches its scope check: the role gate (admin) fires first, and its 403
	// says nothing about the machine — a member is turned away from the row before
	// the path is resolved, so the PUT cannot probe existence at all.
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/owner", "cmxweb_bob")
	if rec.Code != http.StatusNotFound {
		t.Errorf("bob GET owner = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	} else if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("bob GET code = %q, want not_found", code)
	}
	rec = doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/owner", "cmxweb_bob", `{"owner":"mallory"}`)
	if rec.Code != http.StatusForbidden {
		t.Errorf("bob PUT owner = %d, want 403 (the role gate fires before the scope ruling): %s", rec.Code, truncate(rec.Body.String()))
	}

	// The grant arrives; the scope ruling moves on his very next request (grants
	// resolve per request, M8) — the read is now his, the write still is not:
	// 403, because the row's role floor is admin and a grant is not a role.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", adminToken, `{"namespace":"ade-sandbox"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("grant bob ade-sandbox = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/owner", "cmxweb_bob")
	if rec.Code != http.StatusOK {
		t.Errorf("bob GET owner after the grant = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/owner", "cmxweb_bob", `{"owner":"mallory"}`)
	if rec.Code != http.StatusForbidden {
		t.Errorf("bob PUT owner after the grant = %d, want 403: %s", rec.Code, truncate(rec.Body.String()))
	}
}
