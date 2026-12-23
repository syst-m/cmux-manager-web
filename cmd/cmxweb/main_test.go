package main

// main_test.go — the first test for cmd/cmxweb's one non-config job: buildDeps, the function that
// decides what the router is handed.
//
// It exists because of a specific bug. auth.TokenStoreFromSecretData was written in WP6 and never
// called: buildDeps passed auth.NewMemoryTokenStore() — always empty — to auth.New, so --auth=token
// authenticated nobody in a real deploy whatever the mounted Secret held. Nothing caught it, because
// cmd/cmxweb had no test file and the constructor's only other mentions were two comments. The two
// cases below pin the property the rest of the auth surface depends on: the Secret the block reads is
// the store the authenticator gets, and the local-credential half still loads from the same fetch.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api"
	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// buildTestDeps runs the real buildDeps over a fake clientset holding one auth Secret, with the modes
// the Deployment ships. No Start is needed: buildDeps' only kube read is GetSecret, and since WP32
// that is a by-name GET straight to the API — it answers on a client whose informers never ran, so
// the token store gets seeded without a started cache behind it.
func buildTestDeps(t *testing.T, mode string, secretData map[string][]byte) api.Deps {
	t.Helper()

	cfg := defaultConfig()
	cfg.Auth.Mode = mode
	cfg.Auth.AuthMetrics = "none"

	var objs []runtime.Object
	if secretData != nil {
		objs = append(objs, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: cfg.Auth.Local.SecretName, Namespace: cfg.Kube.Namespace},
			Data:       secretData,
		})
	}
	client, err := kube.NewWithClientset(kube.Config{Namespace: cfg.Kube.Namespace},
		fake.NewSimpleClientset(objs...))
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}

	deps, err := buildDeps(t.Context(), cfg, serveFlags{}, client, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildDeps: %v", err)
	}
	if deps.Auth == nil {
		t.Fatal("buildDeps returned Deps with a nil Auth")
	}
	return deps
}

// TestBuildDepsSeedsTokenStoreFromSecret is the regression guard for the bug the comment describes: a
// Secret carrying an admin-token must produce an authenticator that resolves that token. Before the
// fix this failed with ErrUnauthenticated in every configuration, because the store handed to auth.New
// was a freshly built empty one rather than the Secret's.
func TestBuildDepsSeedsTokenStoreFromSecret(t *testing.T) {
	deps := buildTestDeps(t, "token", map[string][]byte{
		"admin-username": []byte("tester"),
		"admin-password": []byte("pw"),
		"admin-token":    []byte("tok_from_secret"),
		// F-06: an unset admin-role now means read-only. The manifest sets admin-role explicitly,
		// and so does this test — the role it intends to pin is admin.
		"admin-role": []byte("admin"),
	})

	subj, err := deps.Auth.Tokens.Lookup(context.Background(), "tok_from_secret")
	if err != nil {
		t.Fatalf("Lookup(token from the mounted Secret) failed: %v — the store was not seeded from "+
			"the Secret buildDeps had already read", err)
	}
	if subj.Username != "tester" || subj.ID != "tester" {
		t.Errorf("subject = (%q,%q), want owner \"tester\" from admin-username", subj.ID, subj.Username)
	}
	if subj.Role != auth.RoleAdmin {
		t.Errorf("subject role %q, want %q (admin-role defaults to admin)", subj.Role, auth.RoleAdmin)
	}
	if subj.Credential != auth.KindToken {
		t.Errorf("subject credential %q, want %q", subj.Credential, auth.KindToken)
	}

	// The same fetch still has to fill the local users — the half that worked before this change and
	// must not regress. LoadSecretData and TokenStoreFromSecretData read one Secret's data, two keys
	// each, and neither may consume the other's.
	if users := deps.Auth.Local.Users(); len(users) != 1 || users[0].Username != "tester" {
		t.Errorf("local users %v, want the one admin-username/admin-password pair from the same Secret",
			users)
	}
}

// TestBuildDepsEmptyAdminTokenIsTheDisabledBearerPath covers the other documented half of the
// constructor's contract: "An empty admin-token yields an empty store — the disabled bearer path, not
// an error." The shipped manifest ships admin-token: "" (deploy/plain-yaml/10-config.yaml), so this is
// the configuration every existing deploy is in, and it must keep working with local auth intact.
func TestBuildDepsEmptyAdminTokenIsTheDisabledBearerPath(t *testing.T) {
	deps := buildTestDeps(t, "token", map[string][]byte{
		"admin-username": []byte("tester"),
		"admin-password": []byte("pw"),
		"admin-token":    []byte(""),
	})

	if _, err := deps.Auth.Tokens.Lookup(context.Background(), "anything"); !errors.Is(err,
		auth.ErrUnauthenticated) {
		t.Errorf("Lookup on an empty store = %v, want ErrUnauthenticated", err)
	}
	if users := deps.Auth.Local.Users(); len(users) != 1 {
		t.Errorf("local users %v, want the pair still loaded — an empty bearer token must not "+
			"cost the local credentials", users)
	}
}

// TestBuildDepsMissingSecretStillStarts is the rule the block's comment states: a missing Secret must
// not stop the server, because a pod that cannot answer the probes is dropped from the Service. The
// auth modes here are valid and the deps still assemble, with both credential paths empty.
func TestBuildDepsMissingSecretStillStarts(t *testing.T) {
	deps := buildTestDeps(t, "oidc", nil)

	if _, err := deps.Auth.Tokens.Lookup(context.Background(), "anything"); !errors.Is(err,
		auth.ErrUnauthenticated) {
		t.Errorf("Lookup with no Secret = %v, want ErrUnauthenticated", err)
	}
	if n := len(deps.Auth.Local.Users()); n != 0 {
		t.Errorf("local users = %d, want 0 with no Secret present", n)
	}
}

// TestTrustedProxiesAreEnforcedAgainstThePeer is WP41 item 6's enforcement half. The package is
// specific that this one must prove enforcement, not reading: a test that only checks a listed proxy
// works proves the config field is parsed, and the mutant that would pass it is one that trusts
// everyone's X-Forwarded-For. So the two arms run in opposite directions against the rate limit the
// set exists to protect — POST /api/v1/login/local's per-(username, IP) budget (§14, MaxAttempts 5):
//
//   - An unlisted peer talking to the pod directly, rotating the header per attempt so each attempt
//     claims a fresh bucket. The peer must NOT be trusted: every failure keys on 203.0.113.9 and the
//     sixth attempt meets the limit. A mutant that trusts any peer passes this arm too... which the
//     second arm catches.
//   - A listed peer — the ingress LB at 10.10.111.144, the value deploy/templates ships — asserting
//     clients through the header. The limit must key on the asserted address, so unique XFF values
//     never collide and no attempt ever meets the budget. A mutant that never trusts anyone (the
//     pre-fix state, which is what shipped for thirteen waves) buckets all eight attempts on the
//     peer and 429s the sixth.
//
// The fixture writes exactly what the template writes and runs the real chain: loadFile →
// authConfig → buildDeps → NewRouter.
func TestTrustedProxiesAreEnforcedAgainstThePeer(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("auth:\n  mode: both\n  trusted_proxies: [\"10.10.111.128/25\"]\n"), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	cfg, err := loadFile(cfgFile)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}

	hash, err := auth.HashPassword("hunter2")
	if err != nil {
		t.Fatalf("auth.HashPassword: %v", err)
	}
	client, err := kube.NewWithClientset(kube.Config{Namespace: cfg.Kube.Namespace},
		fake.NewSimpleClientset(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: cfg.Auth.Local.SecretName, Namespace: cfg.Kube.Namespace},
			Data: map[string][]byte{"users.yaml": []byte(
				"- username: frank\n  role: admin\n  password_hash: " + hash + "\n")},
		}))
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	deps, err := buildDeps(t.Context(), cfg, serveFlags{}, client, testLogger())
	if err != nil {
		t.Fatalf("buildDeps: %v", err)
	}
	router, err := api.NewRouter(deps)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	attempt := func(remoteAddr, xff string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login/local",
			strings.NewReader(`{"username":"frank","password":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remoteAddr
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}

	// Arm A: the unlisted attacker. Five rotations must each land a 401 under the same bucket —
	// the peer's address — and the sixth must meet the limit.
	for i := 1; i <= 5; i++ {
		if code := attempt("203.0.113.9:41001", fmt.Sprintf("198.51.100.%d", i)); code != http.StatusUnauthorized {
			t.Fatalf("unlisted peer, attempt %d = %d, want 401: the header moved the bucket off the peer", i, code)
		}
	}
	if code := attempt("203.0.113.9:41001", "198.51.100.99"); code != http.StatusTooManyRequests {
		t.Errorf("unlisted peer, attempt 6 = %d, want 429 — an unlisted peer's X-Forwarded-For "+
			"was honored and the rotation bought a fresh bucket", code)
	}

	// Arm B: the listed ingress. Eight attempts, each asserting a distinct client; every one must
	// be 401, because the buckets follow the header and none of them fills.
	for i := 1; i <= 8; i++ {
		if code := attempt("10.10.111.144:41002", fmt.Sprintf("198.51.100.%d", 50+i)); code != http.StatusUnauthorized {
			t.Fatalf("listed peer, attempt %d = %d, want 401 — the ingress's X-Forwarded-For was "+
				"ignored and every attempt bucketed on the peer (the pre-fix state)", i, code)
		}
	}
}

// TestSeededRowsCarryTheUsernameAsTheirID is WP101's review finding A. The M8 seed loop wrote its
// store.User literal without an ID while the comment above it claimed "the ids resolve from the
// usernames" — the literal set none, so Upsert minted u_<8hex> for every Secret-seeded account.
// internal/api's own fixtures could not catch it: users_test.go says outright that its fixture
// pins the row id to the username. This test is the fixture that could — the seed loop running for
// real over a users.yaml the way a deploy's Secret carries one.
//
// Two clauses, one per half of the finding:
//
//   - Identity: every row buildDeps seeds carries its username as its id. Pre-fix both rows sat
//     under minted u_xxx ids and this fails before any route runs.
//   - Resolution: the route family resolves the account by that id. A legacy row — the shape the
//     pre-fix loop left behind, a minted id whose Username differs — is placed beside the seeded
//     rows, and PUT /users/{id}/role must reach it and the freshly seeded accounts alike. Pre-fix,
//     PUT /users/alice/role 404s: userByID's Get misses the minted index and the lowercase retry
//     is skipped for an already-lowercase name.
func TestSeededRowsCarryTheUsernameAsTheirID(t *testing.T) {
	hash, err := auth.HashPassword("s3cret-alice-and-bob")
	if err != nil {
		t.Fatalf("auth.HashPassword: %v", err)
	}
	deps := buildTestDeps(t, "token", map[string][]byte{
		"admin-username": []byte("tester"),
		"admin-password": []byte("pw"),
		"admin-token":    []byte("tok_from_secret"),
		"admin-role":     []byte("admin"),
		"users.yaml": []byte("- username: alice\n  role: member\n  password_hash: " + hash + "\n" +
			"- username: bob\n  role: member\n  password_hash: " + hash + "\n"),
	})

	// The identity clause: the table holds exactly the two Secret accounts, and every row's id is
	// its username.
	rows, total, err := deps.Store.Users().List(t.Context(), 100, "")
	if err != nil {
		t.Fatalf("Users().List: %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("the seeded table holds %d row(s) (total %d), want exactly alice and bob", len(rows), total)
	}
	for _, row := range rows {
		if row.ID != row.Username {
			t.Errorf("seeded row %q sits under id %q — the literal set no ID and Upsert minted it; "+
				"the id must be the username the comment claims", row.Username, row.ID)
		}
	}

	// The legacy row: the mixed table a pre-fix deployment still holds after an upgrade — one row
	// whose id is a minted u_xxx and whose username differs from it.
	if err := deps.Store.Users().Upsert(t.Context(), store.User{
		ID: "u_1a2b3c4d", Username: "legacy", Source: "local", Role: store.RoleMember,
		PasswordHash: hash,
	}); err != nil {
		t.Fatalf("upsert the legacy row: %v", err)
	}

	router, err := api.NewRouter(deps)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	putRole := func(path, role string) dto.User {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/users"+path+"/role",
			strings.NewReader(`{"role":"`+role+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer tok_from_secret")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT /api/v1/users%s/role = %d, want 200: %s", path, rec.Code,
				rec.Body.String())
		}
		var got dto.User
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode the role response: %v (body %s)", err, rec.Body.String())
		}
		return got
	}

	// The resolution clause, first on the freshly seeded account: pre-fix this 404s.
	alice := putRole("/alice", "read-only")
	if alice.Username != "alice" || alice.Role != dto.Role(auth.RoleReadOnly) {
		t.Errorf("PUT /users/alice/role answered %q/%q, want alice/read-only", alice.Username, alice.Role)
	}
	// Then on the legacy row: the route reaches an account the table still holds under a minted
	// id — the fixture row whose ID is u_xxx and whose Username differs from it.
	legacy := putRole("/u_1a2b3c4d", "read-only")
	if legacy.Username != "legacy" || legacy.Role != dto.Role(auth.RoleReadOnly) {
		t.Errorf("PUT /users/u_1a2b3c4d/role answered %q/%q, want legacy/read-only", legacy.Username, legacy.Role)
	}
}
