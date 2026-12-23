package kube

// client_test.go — the constructor and the lifecycle: what Config normalises to, which of the three
// credential sources RESTConfig picks and what it says when none of them is there, what
// NewWithClientset does with a nil clientset, and the sync contract /readyz is built on.
//
// The sync half is the property the package's header comment stakes the design on: an informer that
// answers reads before it has synced shows the user an empty dashboard and looks healthy while lying.
// So the tests read the cache *before* Start and assert it is empty — and that HasSynced is false —
// which is exactly the pair of facts the readiness probe has to catch. Everything after Start is the
// same read returning the truth.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// metricResourceNames is the six-key vocabulary /readyz's body and cmxweb_cache_objects share
// (observability.md §1.2). Spelled out here on purpose: it is the set the doc's metric names imply,
// and a rename of any key would change the readyz body and the gauge at once.
//
// Secrets is absent because it left the informer set in WP32 — the gauge has no resource="secrets"
// series any more, and /readyz's body must not demand a key the Synced() map never sets.
var metricResourceNames = []string{
	"pods", "services", "configmaps", "events", "persistentvolumeclaims", "statefulsets",
}

func TestConfigNormalizeFillsTheDefaults(t *testing.T) {
	got := Config{}.Normalize()
	if got.Namespace != DefaultNamespace {
		t.Errorf("empty Namespace normalised to %q, want %q — data-flow.md §2 makes the namespace a "+
			"hard edge, and an empty one would scope every informer to the cluster",
			got.Namespace, DefaultNamespace)
	}
	if got.Resync != DefaultResync {
		t.Errorf("zero Resync normalised to %s, want %s (data-flow.md §2)", got.Resync, DefaultResync)
	}

	// A negative resync is the same as absent: 0 is the "unset" sentinel, and a negative one would
	// make the factory resync in a tight loop.
	for _, resync := range []time.Duration{0, -time.Minute} {
		if n := (Config{Resync: resync}).Normalize().Resync; n != DefaultResync {
			t.Errorf("Resync %s normalised to %s, want %s", resync, n, DefaultResync)
		}
	}

	// And the explicit case must survive: Normalize fills gaps, it does not overwrite.
	kept := Config{Namespace: "ade-other", Resync: 30 * time.Second}.Normalize()
	if kept.Namespace != "ade-other" || kept.Resync != 30*time.Second {
		t.Errorf("an explicit Config was overwritten: %+v", kept)
	}

	// Normalize is idempotent, which is what lets New call it once and hand the result to everything.
	// (A DeepEqual, not a ==: M9's Namespaces slice makes Config incomparable — the M104 lesson
	// the three comparisons in this file all carry now.)
	if twice := (Config{}).Normalize().Normalize(); !reflect.DeepEqual(twice, got) {
		t.Errorf("Normalize is not idempotent: %+v then %+v", got, twice)
	}

	// The M9 default: an unset Namespaces degenerates to the set the old single key implied —
	// exactly [Namespace]. This is the rollback lever's other end: unset CMXW_KUBE_NAMESPACES
	// and the client watches the one namespace it watched before WP104.
	if len(got.Namespaces) != 1 || got.Namespaces[0] != DefaultNamespace {
		t.Errorf("empty Namespaces normalised to %v, want [%s] — the set's default IS Namespace's "+
			"value and must never be empty", got.Namespaces, DefaultNamespace)
	}

	// An explicit set survives, deduped and trimmed, with Namespace prepended: a caller may name
	// the manager's own namespace inside the list, or pad it with blanks, and the set is the same.
	multi := Config{Namespace: "ade-home", Namespaces: []string{"ade-home", " beta ", "beta", "gamma", ""}}.Normalize()
	if want := []string{"ade-home", "beta", "gamma"}; !slicesEqual(multi.Namespaces, want) {
		t.Errorf("Namespaces %+v normalised to %+v, want %v (deduped, trimmed, Namespace first)",
			multi.Namespaces, multi.Namespaces, want)
	}
}

// slicesEqual compares two string slices by value; Config's Namespaces field makes it the only
// way to compare two Configs' sets in this file.
func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestInClusterIsTheDocumentedDeploymentConfig pins the shape the Deployment runs with. It is the one
// Config built in code rather than read from config.yaml, so it is the one nobody's review catches.
func TestInClusterIsTheDocumentedDeploymentConfig(t *testing.T) {
	got := InCluster()
	if got.Namespace != DefaultNamespace {
		t.Errorf("InCluster().Namespace = %q, want %q", got.Namespace, DefaultNamespace)
	}
	if got.Resync != DefaultResync {
		t.Errorf("InCluster().Resync = %s, want %s", got.Resync, DefaultResync)
	}
	if got.API != "" || got.Kubeconfig != "" || got.TokenFile != "" || got.CAFile != "" {
		t.Errorf("InCluster() named credentials (%+v); in-cluster means the mounted service account "+
			"volume supplies them", got)
	}
	if want := []string{DefaultNamespace}; !slicesEqual(got.Namespaces, want) {
		t.Errorf("InCluster().Namespaces = %v, want %v — the Deployment's single-namespace shape",
			got.Namespaces, want)
	}
	if n := got.Normalize(); !reflect.DeepEqual(n, got) {
		t.Errorf("InCluster() is not already normalised: %+v vs %+v", got, n)
	}
}

// TestRESTConfigPicksTheRightCredentialSource covers the precedence §8.1 states: a named kubeconfig
// wins over an explicit API+token pair, which wins over the mounted service account. Each branch also
// pins the rate limits, which are the package's own (defaultQPS/defaultBurst) rather than client-go's
// default of 5.
func TestRESTConfigPicksTheRightCredentialSource(t *testing.T) {
	kubeconfig := writeKubeconfig(t, "https://kubeconfig.example:6443")
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte("  sa-token\n"), 0o600); err != nil {
		t.Fatalf("write the token file: %v", err)
	}
	caFile := filepath.Join(dir, "ca.crt")
	caPEM := selfSignedCA(t)
	if err := os.WriteFile(caFile, caPEM, 0o644); err != nil {
		t.Fatalf("write the CA file: %v", err)
	}

	t.Run("kubeconfig wins over an explicit API", func(t *testing.T) {
		cfg, err := Config{
			Namespace:  DefaultNamespace,
			API:        "https://explicit.example:6443",
			TokenFile:  tokenFile,
			Kubeconfig: kubeconfig,
		}.RESTConfig()
		if err != nil {
			t.Fatalf("RESTConfig: %v", err)
		}
		if got := cfg.Host; got != "https://kubeconfig.example:6443" {
			t.Errorf("host = %q, want the kubeconfig's — API and kubeconfig together should resolve "+
				"to the kubeconfig", got)
		}
		assertRateLimits(t, cfg)
	})

	t.Run("an explicit API reads its token and CA", func(t *testing.T) {
		cfg, err := Config{
			Namespace: DefaultNamespace,
			API:       "https://explicit.example:6443",
			TokenFile: tokenFile,
			CAFile:    caFile,
		}.RESTConfig()
		if err != nil {
			t.Fatalf("RESTConfig: %v", err)
		}
		if got := cfg.Host; got != "https://explicit.example:6443" {
			t.Errorf("host = %q", got)
		}
		// The file holds a trailing newline; the bearer token is the file's contents trimmed.
		// It used to be pinned verbatim — the pre-WP57 contract, where the string was the only
		// credential and nothing re-read the file — and the trim came in with BearerTokenFile
		// below: a rotation-aware transport reads the file itself, so the eager value must not
		// carry the file's whitespace into the Authorization header.
		if cfg.BearerToken != "sa-token" {
			t.Errorf("bearer token = %q, want the token file's contents trimmed", cfg.BearerToken)
		}
		if string(cfg.TLSClientConfig.CAData) != string(caPEM) {
			t.Error("CAData does not match the CA file — the handshake would trust a different bundle")
		}
		if cfg.TLSClientConfig.CAFile != "" {
			t.Errorf("CAFile = %q, want the bundle inlined in CAData", cfg.TLSClientConfig.CAFile)
		}
		assertRateLimits(t, cfg)
	})

	t.Run("an API alone needs no token file", func(t *testing.T) {
		cfg, err := Config{API: "https://explicit.example:6443"}.RESTConfig()
		if err != nil {
			t.Fatalf("RESTConfig: %v", err)
		}
		if cfg.BearerToken != "" {
			t.Errorf("bearer token = %q, want none when no token file was named", cfg.BearerToken)
		}
		if cfg.BearerTokenFile != "" {
			t.Errorf("bearer token file = %q, want none when no token file was named", cfg.BearerTokenFile)
		}
	})

	t.Run("nothing named means in-cluster", func(t *testing.T) {
		// rest.InClusterConfig errors when KUBERNETES_SERVICE_HOST/PORT are unset, which is the
		// deterministic way to say "this is a workstation" without depending on the pod's mounts.
		t.Setenv("KUBERNETES_SERVICE_HOST", "")
		t.Setenv("KUBERNETES_SERVICE_PORT", "")

		_, err := Config{Namespace: DefaultNamespace}.RESTConfig()
		if err == nil {
			t.Fatal("RESTConfig with no credentials named returned a config; the in-cluster branch " +
				"should have run and failed")
		}
		if !strings.Contains(err.Error(), "kube: in-cluster config:") {
			t.Errorf("error = %q, want the in-cluster branch to name itself in the message", err)
		}
	})
}

// TestRESTConfigFollowsTheTokenFile grades the rotation contract. A projected service-account token
// expires every hour and the kubelet rewrites the file; a config carrying only BearerToken freezes
// the startup credential and the pod 401s an hour after every start. The test cannot observe the
// clock, so it grades the field that carries the rotation: with a token file named, BearerTokenFile
// must be that path — and BearerToken must be the trimmed contents, the way the fix sets both.
// This is the test that fails before WP57: the pre-fix config set BearerToken alone.
func TestRESTConfigFollowsTheTokenFile(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte("  sa-token\n"), 0o600); err != nil {
		t.Fatalf("write the token file: %v", err)
	}

	cfg, err := Config{
		Namespace: DefaultNamespace,
		API:       "https://explicit.example:6443",
		TokenFile: tokenFile,
	}.RESTConfig()
	if err != nil {
		t.Fatalf("RESTConfig: %v", err)
	}
	if cfg.BearerTokenFile != tokenFile {
		t.Errorf("BearerTokenFile = %q, want %q — without the file the transport cannot follow "+
			"the kubelet's rotation and the pod 401s one token lifetime after every start",
			cfg.BearerTokenFile, tokenFile)
	}
	if cfg.BearerToken != "sa-token" {
		t.Errorf("bearer token = %q, want the file's contents trimmed", cfg.BearerToken)
	}
}

// TestRESTConfigNamesTheBrokenFile is the error half of §8.1: each of the three sources has its own
// failure message, and the operator diagnosing a bad mount needs the message to name the file.
func TestRESTConfigNamesTheBrokenFile(t *testing.T) {
	dir := t.TempDir()

	_, err := Config{Kubeconfig: filepath.Join(dir, "absent.kubeconfig")}.RESTConfig()
	if err == nil || !strings.Contains(err.Error(), "kube: kubeconfig ") {
		t.Errorf("absent kubeconfig: err = %v, want one naming the kubeconfig", err)
	}

	// An unparseable file must fail at build time rather than hand back a config pointing nowhere.
	// (The well-formed document that merely *is not* a kubeconfig is the next block: it parses, so
	// this line cannot be what rejects it.)
	bogus := filepath.Join(dir, "bogus.kubeconfig")
	if err := os.WriteFile(bogus, []byte("clusters:\n- name: test\n\tcluster:\n    server: https://x\n"), 0o600); err != nil {
		t.Fatalf("write the bogus kubeconfig: %v", err)
	}
	if _, err := (Config{Kubeconfig: bogus}).RESTConfig(); err == nil {
		t.Error("an unparseable kubeconfig built a rest.Config; the kubeconfig branch should have " +
			"rejected it")
	}

	// A well-formed YAML document that is not a kubeconfig: it parses, so the assertion above is
	// silent about it. clientcmd finds no clusters, no contexts and no authinfos; the
	// validateKubeconfig precondition in RESTConfig is what turns that into a startup error instead
	// of a client pointing nowhere.
	//
	// The in-cluster environment is cleared for the block below on purpose: this is the workstation
	// half of F23, where the loader simply errors. The cluster half — where BuildConfigFromFlags
	// substitutes the pod's own config for the bogus file and the bad file is named nowhere — is the
	// test below that *sets* fake values: TestRESTConfigCatchesTheInClusterSubstitution.
	// (Each `leaked` token below is a string unique to its own document: the message
	// must name the path and add nothing of the file. client-go's own wrapped error does quote the
	// kind or the cluster name — that is client-go talking, and the rule under test is what *our*
	// message contributes.)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	for _, doc := range []struct {
		name   string
		body   string
		leaked string
	}{
		{"configmap", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cmxweb-test\n", "cmxweb-test"},
		{"plain document", "someKey: someDistinctiveValue\n", "someDistinctiveValue"},
		{
			"cluster without a server",
			"apiVersion: v1\nkind: Config\ncontexts:\n- name: someDistinctiveContext\n" +
				"  context:\n    cluster: test\n    user: test\ncurrent-context: someDistinctiveContext\n" +
				"users:\n- name: test\n  user: {}\n",
			"someDistinctiveContext",
		},
	} {
		path := filepath.Join(dir, "not-a-kubeconfig-"+strings.ReplaceAll(doc.name, " ", "-"))
		if err := os.WriteFile(path, []byte(doc.body), 0o600); err != nil {
			t.Fatalf("write the %s document: %v", doc.name, err)
		}
		cfg, err := (Config{Kubeconfig: path}).RESTConfig()
		if err == nil {
			t.Errorf("%s: RESTConfig built a rest.Config with no error (Host %q); a well-formed "+
				"document that is not a kubeconfig should have been rejected rather than handed "+
				"back as a client pointing nowhere", doc.name, cfg.Host)
			continue
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("%s: err = %q, want the message to name %s", doc.name, err, path)
		}
		if strings.Contains(err.Error(), doc.leaked) {
			t.Errorf("%s: err = %q echoes the document's contents (%q); a kubeconfig carries "+
				"credentials, so the message must name the file and not read it", doc.name, err, doc.leaked)
		}
	}

	// The guard must not reject a working config either: the minimum kubeconfig clientcmd accepts
	// still builds, with the host it names.
	live := writeKubeconfig(t, "https://live.example:6443")
	liveCfg, err := (Config{Kubeconfig: live}).RESTConfig()
	if err != nil {
		t.Fatalf("a valid kubeconfig: %v", err)
	}
	if liveCfg.Host != "https://live.example:6443" {
		t.Errorf("a valid kubeconfig built Host %q, want the one the file names", liveCfg.Host)
	}

	_, err = Config{API: "https://explicit.example:6443", TokenFile: filepath.Join(dir, "absent")}.
		RESTConfig()
	if err == nil || !strings.Contains(err.Error(), "kube: token file ") {
		t.Errorf("absent token file: err = %v, want one naming the token file", err)
	}

	_, err = Config{API: "https://explicit.example:6443", CAFile: filepath.Join(dir, "absent.crt")}.
		RESTConfig()
	if err == nil || !strings.Contains(err.Error(), "kube: CA file ") {
		t.Errorf("absent CA file: err = %v, want one naming the CA file", err)
	}

	// A readable file with no certificates is a distinct failure: the read succeeds and the pool
	// parses to empty.
	noCerts := filepath.Join(dir, "no-certs.crt")
	if err := os.WriteFile(noCerts, []byte("not a certificate\n"), 0o644); err != nil {
		t.Fatalf("write the junk CA file: %v", err)
	}
	_, err = (Config{API: "https://explicit.example:6443", CAFile: noCerts}).RESTConfig()
	if err == nil || !strings.Contains(err.Error(), "contains no certificates") {
		t.Errorf("junk CA file: err = %v, want the no-certificates message", err)
	}
}

// TestRESTConfigCatchesTheInClusterSubstitution is the regression test for F23, and the difference
// between it and the broken-file block above is the environment. The block above *clears*
// KUBERNETES_SERVICE_HOST/PORT: with in-cluster impossible, BuildConfigFromFlags errors on the bogus
// file — which is true before and after the fix, so it proves the error path and nothing about the
// substitution. This test *sets* the two variables to a fake value, which is the condition a pod
// provides and the condition F23 needs: clientcmd's merged-client builder swallows the empty-config
// error and returns the pod's own in-cluster config instead (client-go v0.37.1,
// merged_client_builder.go:96-127), so pre-fix the bogus file produced a config whose Host was the
// fake in-cluster host — a perfectly good host that the empty-Host guard passes — and the process
// came up talking to a cluster the operator never configured. This is the test that fails before
// the fix, and its failure message names the substituted host.
func TestRESTConfigCatchesTheInClusterSubstitution(t *testing.T) {
	// t.Setenv restores the real environment at cleanup — mid-test failures included — so the fake
	// pod environment cannot leak into the rest of the package.
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.192.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")

	dir := t.TempDir()
	for _, doc := range []struct {
		name   string
		body   string
		leaked string
	}{
		{"plain document", "someKey: someDistinctiveValue\n", "someDistinctiveValue"},
		{
			"cluster without a server",
			"apiVersion: v1\nkind: Config\ncontexts:\n- name: someDistinctiveContext\n" +
				"  context:\n    cluster: test\n    user: test\ncurrent-context: someDistinctiveContext\n" +
				"users:\n- name: test\n  user: {}\n",
			"someDistinctiveContext",
		},
		// An empty file loads as an empty config (Load has no input to reject) — the substitution
		// shape in its purest form.
		{"empty file", "", ""},
		// The ConfigMap shape is the parse-error half: LoadFromFile rejects it *before* the loader
		// can substitute, and the wrap keeps the same message shape the branch always used.
		{"configmap", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cmxweb-test\n", "cmxweb-test"},
	} {
		path := filepath.Join(dir, "substitution-"+strings.ReplaceAll(doc.name, " ", "-"))
		if err := os.WriteFile(path, []byte(doc.body), 0o600); err != nil {
			t.Fatalf("write the %s document: %v", doc.name, err)
		}
		cfg, err := (Config{Kubeconfig: path}).RESTConfig()
		if err == nil {
			t.Errorf("%s: RESTConfig built a rest.Config with Host %q and no error under a fake "+
				"in-cluster environment; if %q is the fake host, the substitution went uncaught — "+
				"the bogus file silently became the pod's own cluster", doc.name, cfg.Host,
				"https://10.192.0.1:443")
			continue
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("%s: err = %q, want the message to name %s", doc.name, err, path)
		}
		if doc.leaked != "" && strings.Contains(err.Error(), doc.leaked) {
			t.Errorf("%s: err = %q echoes the document's contents (%q); the message must name the "+
				"file and not read it", doc.name, err, doc.leaked)
		}
	}

	// The precondition must not reject a working config under the fake pod environment either: a
	// valid kubeconfig has a host of its own, and the substitution must not swallow it.
	live := writeKubeconfig(t, "https://live.example:6443")
	liveCfg, err := (Config{Kubeconfig: live}).RESTConfig()
	if err != nil {
		t.Fatalf("a valid kubeconfig under a fake in-cluster environment: %v", err)
	}
	if liveCfg.Host != "https://live.example:6443" {
		t.Errorf("a valid kubeconfig built Host %q under the fake pod environment, want the one the "+
			"file names — a substituted or broken config is the same bug either way", liveCfg.Host)
	}
}

// TestValidateKubeconfigNamesWhichCheckRejected is F28's test. The precondition has three
// predicates and the suite that arrived with it graded rejection as a boolean — `err != nil` and a
// path named in the message — so the mutation that softened `len(cfg.Clusters) == 0` to `< 0`
// passed the whole of wave 22. A boolean cannot tell which predicate rejected a file, and the
// context check and the membership check share one message between them, which is precisely what
// let an unreachable-looking predicate ship for a wave.
//
// This table asserts the exact message each input must produce, through both doors: the
// precondition directly, and the kubeconfig branch of RESTConfig, which is where an operator meets
// it. Each row is the input that isolates one predicate — the question F28's entry asks of a guard
// ("which input only that guard rejects") turned around and asked of the three that are already in:
//
//	1–4  the clusters predicate — a document with no clusters. Row 1 is the one the context check
//	     cannot catch: its current-context resolves and names a cluster, so the only predicate
//	     that rejects it is `len(cfg.Clusters) == 0`.
//	5    the membership predicate — the context resolves and names a cluster the file does not define.
//	6    the `ctx.Cluster == ""` clause — a cluster *is* named "" and the context names it, so
//	     membership passes and only the empty-name clause rejects. This is the row that dies when
//	     the context check is softened rather than the clusters one.
//	7    the context predicate's nil half — no contexts at all, so cfg.Contexts[""] is nil.
//	8    the guard against the table rejecting a working kubeconfig.
func TestValidateKubeconfigNamesWhichCheckRejected(t *testing.T) {
	docs := []struct {
		name string
		body string
		// want is the message tail after "kube: kubeconfig <path>: ", or "" for the valid file.
		want string
	}{
		{
			name: "no clusters, a current context that resolves",
			body: `apiVersion: v1
kind: Config
contexts:
- name: c
  context:
    cluster: real
    user: u
current-context: c
users:
- name: u
  user: {}
`,
			want: "not a kubeconfig: no clusters defined",
		},
		{
			name: "no clusters, no current context",
			body: `apiVersion: v1
kind: Config
contexts:
- name: c
  context:
    cluster: real
    user: u
users:
- name: u
  user: {}
`,
			want: "not a kubeconfig: no clusters defined",
		},
		{
			name: "no clusters, an unresolvable current context",
			body: `apiVersion: v1
kind: Config
contexts:
- name: c
  context:
    cluster: real
    user: u
current-context: nowhere
users:
- name: u
  user: {}
`,
			want: "not a kubeconfig: no clusters defined",
		},
		{
			// An explicit empty list is the same shape as the absent key; `clusters: {}` is not,
			// because the loader rejects a map where it wants a list.
			name: "an explicit empty clusters list",
			body: `apiVersion: v1
kind: Config
clusters: []
contexts:
- name: c
  context:
    cluster: real
    user: u
current-context: c
users:
- name: u
  user: {}
`,
			want: "not a kubeconfig: no clusters defined",
		},
		{
			name: "a context naming a cluster the file does not define",
			body: `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: https://defined.example:6443
contexts:
- name: c
  context:
    cluster: ghost
    user: u
current-context: c
users:
- name: u
  user: {}
`,
			want: "no cluster for the current context",
		},
		{
			name: "a cluster named \"\" that the context names",
			body: `apiVersion: v1
kind: Config
clusters:
- name: ""
  cluster:
    server: https://defined.example:6443
contexts:
- name: c
  context:
    cluster: ""
    user: u
current-context: c
users:
- name: u
  user: {}
`,
			want: "no cluster for the current context",
		},
		{
			name: "no contexts at all",
			body: `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: https://defined.example:6443
`,
			want: "no cluster for the current context",
		},
		{
			name: "the minimum that is a kubeconfig",
			body: `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: https://defined.example:6443
contexts:
- name: c
  context:
    cluster: test
    user: u
current-context: c
users:
- name: u
  user: {}
`,
			want: "",
		},
	}

	for _, doc := range docs {
		t.Run(doc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "kubeconfig")
			if err := os.WriteFile(path, []byte(doc.body), 0o600); err != nil {
				t.Fatalf("write the %q kubeconfig: %v", doc.name, err)
			}

			cfg, err := (Config{Kubeconfig: path}).RESTConfig()
			assertKubeconfigRejection(t, doc.name, path, doc.want, err, cfg, "RESTConfig")

			// The same file through the precondition itself, so a change in the branch cannot be
			// what the assertion above is really watching.
			assertKubeconfigRejection(t, doc.name, path, doc.want, validateKubeconfig(path), nil,
				"validateKubeconfig")
		})
	}
}

// assertKubeconfigRejection grades one row of the table above: want == "" means the file is valid
// and must build, anything else is the exact message tail the predicate must produce. Comparing the
// whole message rather than a substring is the point — a table that asked whether the error
// *mentions* "no clusters" would pass for the `< 0` mutation's output too, and one that asked only
// whether err was non-nil is the boolean this test replaces.
//
// cfg is the rest.Config the RESTConfig door returned and is nil for the direct door, which has
// nothing to say about a Host.
func assertKubeconfigRejection(t *testing.T, name, path, want string, err error, cfg *rest.Config, door string) {
	t.Helper()

	if want == "" {
		if err != nil {
			t.Errorf("%s via %s: err = %v, want nil — the table must not reject a working "+
				"kubeconfig", name, door, err)
			return
		}
		if cfg != nil && cfg.Host != "https://defined.example:6443" {
			t.Errorf("%s via %s: Host = %q, want the one the file names", name, door, cfg.Host)
		}
		return
	}

	if err == nil {
		t.Errorf("%s via %s: err = nil, want %q", name, door, want)
		return
	}
	if got := err.Error(); got != "kube: kubeconfig "+path+": "+want {
		t.Errorf("%s via %s:\n got  %q\nwant  %q\na kubeconfig must name which of the three "+
			"predicates rejected it, and the two context-shaped ones share a message — an error "+
			"that only *says* something went wrong is what let F28 ship", name, door, got,
			"kube: kubeconfig "+path+": "+want)
	}
}

func assertRateLimits(t *testing.T, cfg *rest.Config) {
	t.Helper()

	if cfg.QPS != 20 {
		t.Errorf("QPS = %v, want 20 — the package's own limit, not client-go's default of 5", cfg.QPS)
	}
	if cfg.Burst != 30 {
		t.Errorf("Burst = %d, want 30", cfg.Burst)
	}
}

// TestNewWithClientsetRejectsANilClientset is the constructor's guard: a nil clientset compiles, then
// panics on the first LIST inside Start — in a goroutine the caller does not control.
func TestNewWithClientsetRejectsANilClientset(t *testing.T) {
	client, err := NewWithClientset(Config{Namespace: DefaultNamespace}, nil)
	if err == nil {
		t.Fatalf("NewWithClientset(nil) returned a Client (%v), want an error", client)
	}
	if !strings.Contains(err.Error(), "nil clientset") {
		t.Errorf("error = %q, want it to say the clientset was nil", err)
	}
}

// TestTheClientExposesWhatItWasBuiltWith closes the accessors main.go and internal/api use.
func TestTheClientExposesWhatItWasBuiltWith(t *testing.T) {
	cfg := Config{Namespace: "ade-other", API: "https://explicit.example:6443", Resync: 30 * time.Second}
	client := newTestClient(t, cfg)

	if got, want := client.Config(), cfg.Normalize(); !reflect.DeepEqual(got, want) {
		t.Errorf("Config() = %+v, want the normalised %+v", got, want)
	}
	rc := client.RESTConfig()
	if rc == nil {
		t.Fatal("RESTConfig() is nil although an API was named")
	}
	if rc.Host != cfg.API {
		t.Errorf("RESTConfig().Host = %q, want %q", rc.Host, cfg.API)
	}
	if client.Clientset() == nil {
		t.Error("Clientset() is nil")
	}
	if client.Informers().Synced() == nil {
		t.Error("Informers().Synced() is nil")
	}
}

// TestReadsBeforeStartSeeAnEmptyCacheIsTheReadyZCase is the property the package's header comment
// rests on: until the factory syncs, the cache answers *successfully* with nothing in it. A read is
// not an error before Start — that is what makes an unsynced pod dangerous — so the only thing that
// distinguishes "empty cluster" from "not yet synced" is HasSynced, and /readyz 503s on it.
func TestReadsBeforeStartSeeAnEmptyCacheIsTheReadyZCase(t *testing.T) {
	pod := podWith(DefaultNamespace, "sess-one", houseLabels("cmux-dev", "session"))
	client := newTestClient(t, Config{}, pod)

	if client.HasSynced() {
		t.Fatal("HasSynced is true before Start — the informers would have to be running already")
	}
	if client.Informers().AllSynced() {
		// Both feed the probe, so both must agree.
		t.Error("Informers().AllSynced() disagrees with Client.HasSynced() before Start")
	}

	// Every accessor reads empty rather than blocking or erroring.
	if pods, err := client.ListPods(); err != nil || len(pods) != 0 {
		t.Errorf("ListPods before Start = %d pods (err %v), want 0 — the informer has not LISTed",
			len(pods), err)
	}
	if _, err := client.GetPod("sess-one"); err == nil || !IsNotFound(err) {
		t.Errorf("GetPod before Start: err = %v, want a not-found cache miss", err)
	}

	// The per-type breakdown must be false for all six, not just the one a caller happened to poll.
	for _, name := range metricResourceNames {
		if ok, present := client.Synced()[name]; !present || ok {
			t.Errorf("Synced()[%q] = (%t, present=%t) before Start, want (false, true)", name, ok, present)
		}
	}

	// And the same reads, after Start, tell the truth.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("Client.Start: %v", err)
	}
	if !client.HasSynced() {
		t.Error("HasSynced is false after Start returned nil")
	}
	pods, err := client.ListPods()
	if err != nil {
		t.Fatalf("ListPods: %v", err)
	}
	if len(pods) != 1 {
		t.Errorf("ListPods after Start = %d pods, want the 1 the fake holds", len(pods))
	}
	got, err := client.GetPod("sess-one")
	if err != nil {
		t.Fatalf("GetPod after Start: %v", err)
	}
	if got.Name != "sess-one" {
		t.Errorf("GetPod after Start returned %q", got.Name)
	}
}

// TestSyncedIsKeyedByTheMetricResourceNames pins the vocabulary /readyz's body and
// cmxweb_cache_objects share: exactly the six names, no seventh, nothing missing.
func TestSyncedIsKeyedByTheMetricResourceNames(t *testing.T) {
	client := newTestClient(t, Config{})

	synced := client.Synced()
	if len(synced) != len(metricResourceNames) {
		t.Errorf("Synced() has %d keys (%v), want the %d documented resource names",
			len(synced), synced, len(metricResourceNames))
	}
	for _, name := range metricResourceNames {
		if _, ok := synced[name]; !ok {
			t.Errorf("Synced() has no key %q", name)
		}
	}
}

// TestStartIsIdempotent is what lets main.go start the factory from a goroutine and a test call it
// twice: the second call must return nil immediately rather than restarting the factory.
func TestStartIsIdempotent(t *testing.T) {
	client, _ := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	if err := client.Start(context.Background()); err != nil {
		t.Errorf("the second Start returned %v, want nil — the started flag should short-circuit it", err)
	}
	if !client.HasSynced() {
		t.Error("HasSynced is false after a second Start")
	}
}

// TestGenerationCountsDeltas is api.md §1.5's first half: the counter every ETag quotes has to move
// when the cluster moves. It is not zero after Start — the handlers attach before Start, so the
// initial LIST is itself counted — and it moves again on every delta.
func TestGenerationCountsDeltas(t *testing.T) {
	client, cs := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	// The initial LIST's deltas are counted like any other, but they are counted asynchronously:
	// client-go closes the informer's synced channel when DeltaFIFO.Pop has taken the first batch
	// off the queue — before that batch has been distributed to the handler goroutines — so Start
	// can return, HasSynced can be true, and Generation() can still read 0 for one more moment.
	// Poll for the first delta rather than asserting it at the instant Start returns.
	await(t, "the initial LIST's deltas to be counted", func() bool {
		return client.Generation() > 0
	})

	// The counter is sampled before the write and then polled: watch delivery is asynchronous, so
	// the delta lands after the API call returns rather than inside it.
	before := client.Generation()
	if _, err := cs.CoreV1().Pods(DefaultNamespace).Create(context.Background(),
		podWith(DefaultNamespace, "sess-two", nil), metav1.CreateOptions{}); err != nil {
		t.Fatalf("create the second pod: %v", err)
	}
	await(t, "a create delta to reach the informer", func() bool {
		return client.Generation() > before
	})
	afterAdd := client.Generation()

	// A delete is a delta too, which is what makes /sessions/{id}/restart change the ETag.
	if err := client.DeletePod(context.Background(), "sess-one", nil); err != nil {
		t.Fatalf("DeletePod: %v", err)
	}
	await(t, "a delete delta to reach the informer", func() bool {
		return client.Generation() > afterAdd
	})
	if _, err := cs.CoreV1().Pods(DefaultNamespace).Get(context.Background(), "sess-one",
		metav1.GetOptions{}); err == nil {
		t.Fatal("the pod is still in the fake clientset after DeletePod")
	}
}

// TestETagIsTheGenerationAndResourceVersion pins api.md §1.5's weak validator: W/"<generation>-<rv>".
// Two reads of an unchanged object must produce the identical string, because If-None-Match answering
// 304 off a validator that moves on every read is worse than no validator at all.
func TestETagIsTheGenerationAndResourceVersion(t *testing.T) {
	client, _ := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	// The counter can still be moving when Start returns (see TestGenerationCountsDeltas), and a
	// delta landing between the sample below and ETag()'s own read would move the validator
	// between the two reads this test compares. Nothing writes to the cluster after the initial
	// LIST, so waiting for the counter to hold steady across polls makes every later read agree.
	settled := client.Generation()
	steady := 0
	await(t, "the generation counter to settle after the initial LIST", func() bool {
		if now := client.Generation(); now == settled {
			steady++
		} else {
			settled, steady = now, 0
		}
		return steady >= 5
	})

	pod, err := client.GetPod("sess-one")
	if err != nil {
		t.Fatalf("GetPod: %v", err)
	}
	want := fmt.Sprintf(`W/"%d-%s"`, client.Generation(), pod.ResourceVersion)
	if got := client.ETag(pod); got != want {
		t.Errorf("ETag = %q, want %q — the format is api.md §1.5's W/\"generation-resourceVersion\"",
			got, want)
	}
	if got := client.ETag(pod); got != want {
		t.Errorf("the second read gave %q and the first %q; an unchanged object keeps its validator",
			got, want)
	}
	if got := client.ETag(nil); got != "" {
		t.Errorf(`ETag(nil) = %q, want the empty string`, got)
	}
}

// TestFingerprintIsTheHexSHA256 pins api.md §12.3's redaction primitive against fixed vectors, so a
// swap to another hash or a truncated encoding fails here rather than in a dashboard.
func TestFingerprintIsTheHexSHA256(t *testing.T) {
	cases := []struct {
		value string
		want  string
	}{
		{"", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	}
	for _, tc := range cases {
		got := Fingerprint([]byte(tc.value))
		if got != tc.want {
			t.Errorf("Fingerprint(%q) = %q, want %q", tc.value, got, tc.want)
		}
		if len(got) != 64 {
			t.Errorf("Fingerprint(%q) returned %d hex characters, want the 64 of a SHA-256",
				tc.value, len(got))
		}
	}
}

// TestCacheObjectsFollowsTheWorkingSet is the gauge informers.go maintains on every delta: it must
// equal what the informer holds, which is what makes it the read path's working set rather than a
// count of API calls.
func TestCacheObjectsFollowsTheWorkingSet(t *testing.T) {
	_, cs := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	// Wait for the initial LIST's deltas to have been distributed; the gauge is then the pod count.
	await(t, "cmxweb_cache_objects to settle at the initial count", func() bool {
		return cachedPods(t) == 1
	})

	if _, err := cs.CoreV1().Pods(DefaultNamespace).Create(context.Background(),
		podWith(DefaultNamespace, "sess-two", nil), metav1.CreateOptions{}); err != nil {
		t.Fatalf("create the second pod: %v", err)
	}
	await(t, "cmxweb_cache_objects to rise to 2", func() bool {
		return cachedPods(t) == 2
	})

	if err := cs.CoreV1().Pods(DefaultNamespace).Delete(context.Background(), "sess-two",
		metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete the second pod: %v", err)
	}
	await(t, "cmxweb_cache_objects to fall back to 1", func() bool {
		return cachedPods(t) == 1
	})
}

// TestRestConfigIsNilOnlyWhenNothingWasNamed documents the other half of NewWithClientset's
// best-effort rest config: the exec subresource needs one, and a client built from a bare fake
// clientset with no API or kubeconfig has none — the state Exec's guard reports.
func TestRestConfigIsNilOnlyWhenNothingWasNamed(t *testing.T) {
	// The host may genuinely look in-cluster (this workstation's shell does), so the two variables
	// are cleared to make the "no credential source" branch the one that runs.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	if rc := newTestClient(t, Config{}).RESTConfig(); rc != nil {
		t.Errorf("RESTConfig() = %v although no credential source was named; the best-effort build "+
			"should have failed and left the field nil", rc)
	}
	if rc := newTestClient(t, Config{
		API: "https://explicit.example:6443",
	}).RESTConfig(); rc == nil {
		t.Error("RESTConfig() is nil although an API was named")
	}
}

// cachedPods reads cmxweb_cache_objects{resource="pods"} out of the registry rather than out of the
// Go variable, so the assertion is about the exposed series.
func cachedPods(t *testing.T) float64 {
	t.Helper()

	return mustMetricGauge(t, metrics.CacheObjects, map[string]string{"resource": "pods"})
}

// selfSignedCA returns the PEM of a throwaway CA certificate. RESTConfig inlines the bytes, so the
// test can compare what it wrote with what the config carries.
func selfSignedCA(t *testing.T) []byte {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate the CA key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "cmxweb-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("self-sign the CA: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// writeKubeconfig writes the minimum kubeconfig clientcmd accepts and returns its path.
func writeKubeconfig(t *testing.T, server string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "kubeconfig")
	body := `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: ` + server + `
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the kubeconfig: %v", err)
	}
	return path
}

// TestStartDoesNotPollForTheFirstSync guards the one line of Start the suite could measure
// rather than assert. The fan's informers are waited on with HasSyncedChecker() + cache.WaitFor
// — client-go's own "wait for informers to sync, without polling", the form the factory's
// WaitForCacheSyncWithContext uses — and the free cache.WaitForCacheSync was the polling cousin:
// it sleeps syncedPollPeriod (100ms) whenever its first poll beats the informer's initial List.
// On a fake clientset that is every single call, so the polling form silently cost a full poll
// period per Start: 100ms per test fixture across the api package's 133 tests, a 3.7x suite
// slowdown no assertion could fail. A fake clientset syncs its six informers in microseconds, so
// 50ms is a margin of ~50x on the honest number while still catching the regression, which adds
// a guaranteed 100ms.
func TestStartDoesNotPollForTheFirstSync(t *testing.T) {
	c, err := NewWithClientset(Config{Namespace: DefaultNamespace}, fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	started := time.Now()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if took := time.Since(started); took >= 50*time.Millisecond {
		t.Errorf("Client.Start took %v on a fake clientset — the informer wait is polling "+
			"(cache.WaitForCacheSync) rather than blocking on the informers' done channels "+
			"(cache.WaitFor + HasSyncedChecker), so it pays a full syncedPollPeriod per Start",
			took)
	}
}
