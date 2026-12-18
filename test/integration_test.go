//go:build integration

// Package test is deployment.md §2's integration-test home: the checks that need a cluster, behind a
// build tag so the default `go test ./...` stays unit-only (CI has no cluster) and
// `go test -tags integration ./test/...` runs the ones that do.
//
// What counts as "needs a cluster": a kubeconfig in $KUBECONFIG or ~/.kube/config. Without one every
// test here skips instead of failing, so the file is safe to run from any machine and M3 has one place
// to add the tests that only make sense against real objects — informer sync against a populated
// namespace, a pod delete round-trip, a log stream.
//
// The default build's coverage of the same surface is internal/api/router_test.go, which builds the
// router over a fake clientset and needs nothing; this file is the same wiring against a real client.
package test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/syst-m/cmux-manager-web/internal/api"
	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
)

// clusterClient returns a kube.Client against the developer's cluster, skipping the caller's test when
// no kubeconfig exists. The build tag is what makes this file opt-in; the skip is what makes it
// harmless when it is opted in on a machine with no cluster.
func clusterClient(t *testing.T) *kube.Client {
	t.Helper()

	path := os.Getenv("KUBECONFIG")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skipf("no $KUBECONFIG and no home directory to look in: %v", err)
		}
		path = filepath.Join(home, ".kube", "config")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("no kubeconfig at %s: %v", path, err)
	}

	client, err := kube.New(kube.Config{Namespace: kube.DefaultNamespace, Kubeconfig: path})
	if err != nil {
		t.Fatalf("kube.New(%s): %v", path, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	return client
}

// anonymousAuth is the configuration these tests use: the app group off, so the test exercises routing
// and handler bodies rather than credentials. The gate itself is covered in internal/api, where a
// token store can be built without a cluster.
func anonymousAuth(t *testing.T) *auth.Authenticator {
	t.Helper()
	a, err := auth.New(auth.Config{Auth: "off", AuthMetrics: "none", OnAuthError: api.WriteAuthError})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	return a
}

// TestRouterAgainstACluster is the deploy-time smoke set: the five routes a container answers with no
// data in the namespace. It is the same assertion internal/api makes over a fake clientset, run against
// a real client — which is what catches a client that builds but never syncs.
func TestRouterAgainstACluster(t *testing.T) {
	router, err := api.NewRouter(api.Deps{Auth: anonymousAuth(t), Kube: clusterClient(t)})
	if err != nil {
		t.Fatalf("api.NewRouter: %v", err)
	}
	for _, path := range []string{"/healthz", "/readyz", "/api/v1/version", "/metrics", "/"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200: %s", path, rec.Code, truncate(rec.Body.String()))
		}
	}
}

// TestSessionListAgainstACluster reads the session list through the informer cache and decodes it, so
// a namespace the manager cannot watch shows up here as a decode or status failure rather than as a
// blank SPA.
func TestSessionListAgainstACluster(t *testing.T) {
	router, err := api.NewRouter(api.Deps{Auth: anonymousAuth(t), Kube: clusterClient(t)})
	if err != nil {
		t.Fatalf("api.NewRouter: %v", err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.SessionList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode dto.SessionList: %v (body %s)", err, truncate(rec.Body.String()))
	}
	t.Logf("namespace %s: %d sessions, totalCount %d", kube.DefaultNamespace, len(body.Items), body.TotalCount)
}

// truncate shortens a body for an error message; the same helper internal/api's tests use, duplicated
// here because that one is in a different package and not exported for it.
func truncate(s string) string {
	if len(s) <= 120 {
		return s
	}
	return s[:120] + "…"
}
