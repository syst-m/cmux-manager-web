package api

// drift_secret_reads_test.go — F37's count, made re-checkable.
//
// F37 is a claim about a number: every drift report re-runs the §12.3 secret comparison, and the
// comparison reads one Secret per secret reference straight from the API — so the /ws/live drift
// poll multiplies those reads by connections. A fix with no count on it is a fix nobody can
// re-check, so the test counts GetSecret calls the fake clientset records across one drift report
// and asserts the post-fix number: the fixture machine references three Secrets, two of them are in
// the watched set the Role grants by name, and after the fix exactly one by-name GET may remain —
// the reference outside the set. Before the fix the same call reads all three; the failure this
// test produced on the pre-change tree is the before-number the package asks for.
//
// Two things keep the count honest:
//
//   - the expected fingerprints are recomputed here from the seed data with secretRef's own blob
//     rule (sorted keys, k\0v\0 …), so the assertion is not "whatever GetSecret returned";
//   - the warm-up loop polls until the scoped informers serve the watched names without recording a
//     GET, so the measured count is the hit path and not the pre-sync fallback. The loop is
//     deliberately not fatal: run against the pre-change tree, where nothing is ever served from a
//     watch, it exhausts and falls through — and the count below reports 3, which is the record.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
)

// countSecretGets counts the by-name `get` actions the fake clientset recorded on secrets — the
// fake records nothing for a read that never reaches the wire, which is what makes the count a
// measurement of the API path and not of the value returned.
func countSecretGets(cs *fake.Clientset) int64 {
	var n int64
	for _, a := range cs.Actions() {
		if a.GetVerb() == "get" && a.GetResource().Resource == "secrets" {
			n++
		}
	}
	return n
}

// driftCountFixture builds the session fixture on its own fake clientset — newTestRouter's shape,
// but with the clientset handed back so a test can read its action log.
func driftCountFixture(t *testing.T) (*Router, *fake.Clientset) {
	t.Helper()
	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{
		ID: "tok_test", Owner: "tester", Role: auth.RoleAdmin, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	authenticator, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	cs := fake.NewSimpleClientset(fixtureObjects(t)...)
	client, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace}, cs)
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	router, err := NewRouter(Deps{Auth: authenticator, Kube: client})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, cs
}

// seedSecretFingerprint hashes one seeded Secret's data under secretRef's blob rule — sorted keys,
// each key NUL-terminated, each value NUL-terminated — independently of the code under test, so the
// expected fingerprint cannot drift with the implementation. The seed reads go through the fake's
// clientset directly and happen before the action log is cleared.
func seedSecretFingerprint(t *testing.T, cs *fake.Clientset, name string) string {
	t.Helper()
	secret, err := cs.CoreV1().Secrets(kube.DefaultNamespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("seed read of %q: %v", name, err)
	}
	keys := make([]string, 0, len(secret.Data))
	for k := range secret.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var blob []byte
	for _, k := range keys {
		blob = append(blob, k...)
		blob = append(blob, 0)
		blob = append(blob, secret.Data[k]...)
		blob = append(blob, 0)
	}
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}

// The names the fixture machine references. Two are the Role's watched set; cmux-anthropic is the
// Secret no informer watches, and is the one read the fix must leave behind. The auth Secret is
// not in the fixture — the machine's third reference is the unwatched one — so warm-up polls the
// two watched names the fixture actually carries.
var (
	fixtureUnwatchedSecret  = "cmux-anthropic"
	fixtureWatchedSecretSet = []string{sshKeySecretName, hostKeySecretName}
)

func TestDriftReportSecretReadsComeFromTheWatchedCache(t *testing.T) {
	router, cs := driftCountFixture(t)

	expected := map[string]string{
		sshKeySecretName:       seedSecretFingerprint(t, cs, sshKeySecretName),
		hostKeySecretName:      seedSecretFingerprint(t, cs, hostKeySecretName),
		fixtureUnwatchedSecret: seedSecretFingerprint(t, cs, fixtureUnwatchedSecret),
	}

	// Warm-up: the scoped informers start beside the factory and sync asynchronously, so a watched
	// name may still answer from the GET fallback for a moment. Poll until every watched name is
	// served without recording a GET — or, on the pre-change tree where no watch exists at all,
	// run out of attempts and fall through: the count below is then the before-number.
	for attempt := 0; attempt < 100; attempt++ {
		cs.ClearActions()
		for _, name := range fixtureWatchedSecretSet {
			// An error here is not the measurement: before the sync the name falls through to
			// the GET (and 404s on any name absent from the cluster) — either way the loop just
			// means "not synced yet", and the count below is what the run is graded on.
			_, _ = router.deps.Kube.GetSecret(context.Background(), name)
		}
		if countSecretGets(cs) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	cs.ClearActions()
	report, err := router.driftReport(context.Background(), fixturePod(t))
	if err != nil {
		t.Fatalf("driftReport: %v", err)
	}
	if got := countSecretGets(cs); got != 1 {
		t.Errorf("one drift report for pod %q issued %d by-name Secret GETs; after F37 it must be "+
			"exactly 1 — the reference outside the watched set (%q) — and before the fix the same "+
			"call read all 3. A count of 3 means the watched cache was never consulted and the "+
			"fix is decoration.", fixtureSession, got, fixtureUnwatchedSecret)
	}

	// Correctness half: every secrets.<name>.fingerprint field must carry the seed's own hash on
	// both sides — the check that names a served-but-wrong Secret.
	seen := map[string]bool{}
	for _, f := range report.Fields {
		rest, ok := strings.CutPrefix(f.Path, "secrets.")
		if !ok {
			continue
		}
		name, _, ok := strings.Cut(rest, ".fingerprint")
		if !ok {
			continue
		}
		seen[name] = true
		want := expected[name]
		for side, v := range map[string]any{"committed": f.Committed, "live": f.Live} {
			got, _ := v.(string)
			if got != want {
				t.Errorf("drift field %q carries %q on the %s side, but %s's data hashes to %q — "+
					"the Secret read served the wrong name (or an empty ref where the read fell through)",
					f.Path, got, side, name, want)
			}
		}
	}
	if len(seen) != 3 {
		t.Errorf("the report carries %d secret fingerprint fields %v, want the fixture's 3", len(seen), seen)
	}
}
