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
	"errors"
	"io"
	"log/slog"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
)

// buildTestDeps runs the real buildDeps over a fake clientset holding one auth Secret, with the modes
// the Deployment ships. The client is started because GetSecret reads the informer cache: an unstarted
// client errors on every read and buildDeps would fall through to its not-found branch, which is the
// path the test is not testing.
func buildTestDeps(t *testing.T, mode string, secretData map[string][]byte) api.Deps {
	t.Helper()

	cfg := defaultConfig()
	cfg.Auth.Mode = mode
	cfg.Auth.AuthMetrics = "none"
	// defaultConfig points the OIDC CA bundle at /etc/cmxweb/freeidp/freeidp-ca.pem, a path that
	// exists only on a deployed pod. Since WP27's F-05 fix an unreadable bundle is a hard error
	// from auth.New, so clear the path here: empty means "no pinned bundle", and the bundle
	// behaviour itself is pinned in internal/auth/oidc_test.go. What these tests build is the
	// Secret wiring, which has nothing to do with the CA file.
	cfg.Auth.OIDC.CAFile = ""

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
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}

	deps, err := buildDeps(cfg, serveFlags{}, client, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
