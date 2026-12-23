package kube

// write_test.go — the write half: the pod delete behind /sessions/{id}/restart, the stateful-set
// patches behind scale and rollout, the config-map and secret merges behind /config and /keys, the
// four patch renderers, and the two streaming subresources.
//
// The assertions deliberately look at what the *API server would have received*, not only at what the
// method returned: the fake clientset records every action, so the grace period a delete asked for,
// the patch type a merge was sent as, and the bytes of each patch are all observable. That matters
// because the two patch types are load-bearing and invisible from the return value — a StatefulSet
// patched with JSON merge instead of strategic merge replaces the container array wholesale and drops
// the env volumes silently, and nothing in the response says so.

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// int64Ptr and int32Ptr are the pointers the API types and the delete grace period want.
func int64Ptr(v int64) *int64 { return &v }
func int32Ptr(v int32) *int32 { return &v }

// TestDeletePodUsesTheDocumentedGracePeriod is the restart contract's default: a caller that names no
// grace gets DefaultGracePeriod, and a caller that names one — a session with an attached terminal
// wanting longer than a headless one — gets exactly that, including zero.
func TestDeletePodUsesTheDocumentedGracePeriod(t *testing.T) {
	if DefaultGracePeriod != 30 {
		t.Errorf("DefaultGracePeriod = %d, want 30 — the pod spec's own terminationGracePeriodSeconds "+
			"default, which is also what kubectl sends", DefaultGracePeriod)
	}

	cases := []struct {
		what  string
		grace *int64
		want  int64
	}{
		{"nil means the default", nil, 30},
		{"an explicit 30 agrees with the default", int64Ptr(30), 30},
		{"an explicit zero means immediate", int64Ptr(0), 0},
		{"an explicit 120 is honoured", int64Ptr(120), 120},
	}
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			client, cs := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

			if err := client.DeletePod(context.Background(), "sess-one", tc.grace); err != nil {
				t.Fatalf("DeletePod: %v", err)
			}

			opts := deleteOptionsOf(t, cs, "sess-one")
			if opts.GracePeriodSeconds == nil {
				t.Fatal("DeleteOptions.GracePeriodSeconds is nil; the method must always send one so " +
					"the API server does not fall back to its own default")
			}
			if *opts.GracePeriodSeconds != tc.want {
				t.Errorf("grace period = %d seconds, want %d", *opts.GracePeriodSeconds, tc.want)
			}
			if _, err := cs.CoreV1().Pods(DefaultNamespace).Get(context.Background(), "sess-one",
				metav1.GetOptions{}); err == nil {
				t.Error("the pod survived the delete in the fake clientset")
			}
		})
	}
}

// TestDeletePodReportsAMissingPodAsNotFound is the 404 path api.md §4.1 maps: the sentinel, not a
// string, so a handler can use one predicate for the read and the write path.
func TestDeletePodReportsAMissingPodAsNotFound(t *testing.T) {
	client, _ := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	err := client.DeletePod(context.Background(), "sess-absent", nil)
	if err == nil {
		t.Fatal("DeletePod of an absent pod returned nil")
	}
	if !IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
	if !containsSub(err.Error(), "sess-absent") {
		t.Errorf("error = %q, want the pod's name in it", err)
	}
	if !containsSub(err.Error(), "delete pod") {
		t.Errorf("error = %q, want it to say which operation failed", err)
	}
}

// TestScaleStatefulSetPatchesReplicas is api.md §4.3's hibernate/wake. Two things are pinned: the
// replicas the endpoint asked for land on the object, and the patch went as a *strategic* merge —
// the type whose merge-key semantics keep the container array intact.
func TestScaleStatefulSetPatchesReplicas(t *testing.T) {
	sts := stsWith(DefaultNamespace, "cmux-dev")
	sts.Spec.Replicas = int32Ptr(1)
	client, cs := startedTestClient(t, Config{}, sts)

	ctx := context.Background()
	scaled, err := client.ScaleStatefulSet(ctx, "cmux-dev", 0)
	if err != nil {
		t.Fatalf("ScaleStatefulSet: %v", err)
	}
	if scaled.Spec.Replicas == nil || *scaled.Spec.Replicas != 0 {
		t.Errorf("replicas after scaling to 0 = %v, want 0", scaled.Spec.Replicas)
	}
	if got := patchTypeOf(t, cs, "patch", "statefulsets", "cmux-dev"); got != types.StrategicMergePatchType {
		t.Errorf("patch type = %q, want %q — a JSON merge patch of a partial pod template replaces the "+
			"container array instead of merging into it", got, types.StrategicMergePatchType)
	}

	woken, err := client.ScaleStatefulSet(ctx, "cmux-dev", 1)
	if err != nil {
		t.Fatalf("ScaleStatefulSet back to 1: %v", err)
	}
	if woken.Spec.Replicas == nil || *woken.Spec.Replicas != 1 {
		t.Errorf("replicas after waking = %v, want 1", woken.Spec.Replicas)
	}
}

// TestRolloutStatefulSetWritesTheKubectlAnnotation is api.md §4.2's restart: the annotation kubectl
// itself writes, valued with the timestamp the *caller* supplies so two rollouts in the same second
// are two distinct patches and the audit trail names the clock.
func TestRolloutStatefulSetWritesTheKubectlAnnotation(t *testing.T) {
	at := time.Date(2026, 12, 17, 12, 30, 0, 0, time.FixedZone("+02:00", 2*3600))
	client, cs := startedTestClient(t, Config{}, stsWith(DefaultNamespace, "cmux-dev"))

	sts, err := client.RolloutStatefulSet(context.Background(), "cmux-dev", at)
	if err != nil {
		t.Fatalf("RolloutStatefulSet: %v", err)
	}
	got := sts.Annotations["kubectl.kubernetes.io/restartedAt"]
	if want := "2026-12-17T10:30:00Z"; got != want {
		t.Errorf("restartedAt = %q, want %q — the value is the caller's clock rendered in UTC", got, want)
	}
	if got := patchTypeOf(t, cs, "patch", "statefulsets", "cmux-dev"); got != types.StrategicMergePatchType {
		t.Errorf("patch type = %q, want %q", got, types.StrategicMergePatchType)
	}
}

// TestTheFourPatchRenderers pins the bytes the four exported renderers produce. Each one is the only
// place its patch is built, so a change here changes what the API server merges.
func TestTheFourPatchRenderers(t *testing.T) {
	replicas, err := StatefulSetReplicasPatch(2)
	if err != nil {
		t.Fatalf("StatefulSetReplicasPatch: %v", err)
	}
	assertJSON(t, "StatefulSetReplicasPatch(2)", replicas, map[string]any{
		"spec": map[string]any{"replicas": float64(2)},
	})

	replicas, err = StatefulSetReplicasPatch(0)
	if err != nil {
		t.Fatalf("StatefulSetReplicasPatch(0): %v", err)
	}
	assertJSON(t, "StatefulSetReplicasPatch(0)", replicas, map[string]any{
		"spec": map[string]any{"replicas": float64(0)},
	})

	at := time.Date(2026, 12, 17, 12, 30, 0, 0, time.FixedZone("+02:00", 2*3600))
	restart, err := RestartAnnotationPatch(at)
	if err != nil {
		t.Fatalf("RestartAnnotationPatch: %v", err)
	}
	assertJSON(t, "RestartAnnotationPatch", restart, map[string]any{
		"metadata": map[string]any{"annotations": map[string]any{
			"kubectl.kubernetes.io/restartedAt": "2026-12-17T10:30:00Z",
		}},
	})

	data, err := ConfigMapDataPatch(map[string]string{"ade-agent-env": "value"})
	if err != nil {
		t.Fatalf("ConfigMapDataPatch: %v", err)
	}
	assertJSON(t, "ConfigMapDataPatch", data, map[string]any{
		"data": map[string]any{"ade-agent-env": "value"},
	})

	secret, err := SecretStringDataPatch(map[string]string{"authorized_keys": "ssh-ed25519 AAAA…"})
	if err != nil {
		t.Fatalf("SecretStringDataPatch: %v", err)
	}
	assertJSON(t, "SecretStringDataPatch", secret, map[string]any{
		"stringData": map[string]any{"authorized_keys": "ssh-ed25519 AAAA…"},
	})
	// The secret patch is built through stringData so the caller passes plain text and the server
	// stores the base64 form — a patch carrying `data` would round-trip a value the handler should
	// never have held in the clear.
	if containsSub(string(secret), `"data"`) {
		t.Errorf("SecretStringDataPatch carried a `data` key: %s", secret)
	}
}

// TestPatchConfigMapMergesRatherThanReplaces is api.md §5's config write: the keys named in the patch
// change and the others survive. This is the property the "only the changed key appears" history diff
// depends on.
func TestPatchConfigMapMergesRatherThanReplaces(t *testing.T) {
	cm := cmWith(DefaultNamespace, "ade-agent-env")
	cm.Data = map[string]string{"ade-agent-env": "one", "ade-agent-files": "two"}
	client, cs := startedTestClient(t, Config{}, cm)

	patch, err := ConfigMapDataPatch(map[string]string{"ade-agent-env": "three"})
	if err != nil {
		t.Fatalf("ConfigMapDataPatch: %v", err)
	}
	out, err := client.PatchConfigMap(context.Background(), "ade-agent-env", patch)
	if err != nil {
		t.Fatalf("PatchConfigMap: %v", err)
	}
	if out.Data["ade-agent-env"] != "three" {
		t.Errorf("the patched key = %q, want %q", out.Data["ade-agent-env"], "three")
	}
	if out.Data["ade-agent-files"] != "two" {
		t.Errorf("the untouched key = %q, want %q — the patch replaced the data map instead of merging "+
			"into it", out.Data["ade-agent-files"], "two")
	}
	if got := patchTypeOf(t, cs, "patch", "configmaps", "ade-agent-env"); got != types.MergePatchType {
		t.Errorf("patch type = %q, want %q", got, types.MergePatchType)
	}
}

// TestPatchSecretWritesStringData is api.md §7's key write. The fake object tracker does not run the
// API server's stringData→data conversion, so the observable is the patch that went out.
func TestPatchSecretWritesStringData(t *testing.T) {
	sec := secretWith(DefaultNamespace, "ade-agent-env")
	sec.Data = map[string][]byte{"authorized_keys": []byte("old key\n")}
	client, cs := startedTestClient(t, Config{}, sec)

	patch, err := SecretStringDataPatch(map[string]string{"authorized_keys": "new key\n"})
	if err != nil {
		t.Fatalf("SecretStringDataPatch: %v", err)
	}
	if _, err := client.PatchSecret(context.Background(), "ade-agent-env", patch); err != nil {
		t.Fatalf("PatchSecret: %v", err)
	}
	sent := patchOf(t, cs, "patch", "secrets", "ade-agent-env")
	assertJSON(t, "the patch PatchSecret sent", sent, map[string]any{
		"stringData": map[string]any{"authorized_keys": "new key\n"},
	})
	if got := patchTypeOf(t, cs, "patch", "secrets", "ade-agent-env"); got != types.MergePatchType {
		t.Errorf("patch type = %q, want %q", got, types.MergePatchType)
	}
}

// TestPatchesOfAMissingObjectAreNotFound is the 404 half of the write path: each patch method maps the
// typed client's not-found onto the same sentinel the read path uses.
func TestPatchesOfAMissingObjectAreNotFound(t *testing.T) {
	client, _ := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))
	ctx := context.Background()

	replicas, err := StatefulSetReplicasPatch(1)
	if err != nil {
		t.Fatalf("StatefulSetReplicasPatch: %v", err)
	}
	data, err := ConfigMapDataPatch(map[string]string{"k": "v"})
	if err != nil {
		t.Fatalf("ConfigMapDataPatch: %v", err)
	}
	secret, err := SecretStringDataPatch(map[string]string{"k": "v"})
	if err != nil {
		t.Fatalf("SecretStringDataPatch: %v", err)
	}

	cases := []struct {
		what string
		err  error
	}{
		{"ScaleStatefulSet", func() error { _, e := client.ScaleStatefulSet(ctx, "no-such-sts", 1); return e }()},
		{"RolloutStatefulSet", func() error {
			_, e := client.RolloutStatefulSet(ctx, "no-such-sts", time.Now())
			return e
		}()},
		{"PatchConfigMap", func() error {
			_, e := client.PatchConfigMap(ctx, "no-such-cm", data)
			return e
		}()},
		{"PatchSecret", func() error {
			_, e := client.PatchSecret(ctx, "no-such-secret", secret)
			return e
		}()},
		{"replicas patch", func() error { _, e := client.PatchStatefulSet(ctx, "no-such-sts", replicas); return e }()},
	}
	for _, tc := range cases {
		if !IsNotFound(tc.err) {
			t.Errorf("%s of an absent object: err = %v, want one IsNotFound recognises", tc.what, tc.err)
		}
	}
}

// TestWritesResolveTheirNamespaceAcrossTheSet is C9's gate. WP104 parameterised the read path; the
// write path follows it through writeNamespace — the object's own namespace wins, the manager's own
// is the fallback. Each case places its object in the second namespace *only*, so a write whose
// namespace resolution stayed pinned to c.cfg.Namespace targets ade-sandbox and misses.
//
// This is the C9 mutation's gate: parameterise cache.go, leave write.go's StatefulSets
// call pinned to c.cfg.Namespace, and the ScaleStatefulSet case fails — the shipped wave could
// list a machine in namespace B and could not restart, roll, scale, read the logs of, or exec
// into it.
func TestWritesResolveTheirNamespaceAcrossTheSet(t *testing.T) {
	two := testSecondNamespace
	ctx := context.Background()

	client, cs := startedTestClient(t, Config{
		Namespace:  DefaultNamespace,
		Namespaces: []string{DefaultNamespace, two},
	},
		podWith(two, "sess-two", nil),
		podWith(two, "sess-three", nil),
		stsWith(two, "cmux-dev-two"),
		cmWith(two, "ade-agent-env"),
		secretWith(two, "ade-agent-env"),
	)

	t.Run("DeletePod reaches the second namespace", func(t *testing.T) {
		if err := client.DeletePod(ctx, "sess-two", nil); err != nil {
			t.Fatalf("DeletePod: %v — a delete pinned to the manager's own namespace 404s here, "+
				"the pod exists only in %s", err, two)
		}
		if ns := recordedNamespace(t, cs, "delete", "pods", "sess-two"); ns != two {
			t.Errorf("the delete went to namespace %q, want %q", ns, two)
		}
		if _, err := cs.CoreV1().Pods(two).Get(ctx, "sess-two", metav1.GetOptions{}); err == nil {
			t.Errorf("the pod survived the delete in %s", two)
		}
	})

	t.Run("the StatefulSet patches land in the second namespace", func(t *testing.T) {
		scaled, err := client.ScaleStatefulSet(ctx, "cmux-dev-two", 3)
		if err != nil {
			t.Fatalf("ScaleStatefulSet: %v — the C9 mutation: the patch went to %s and missed, "+
				"because the object lives only in %s", err, DefaultNamespace, two)
		}
		if scaled.Spec.Replicas == nil || *scaled.Spec.Replicas != 3 {
			t.Errorf("replicas after scaling = %v, want 3", scaled.Spec.Replicas)
		}
		if ns := recordedNamespace(t, cs, "patch", "statefulsets", "cmux-dev-two"); ns != two {
			t.Errorf("the patch went to namespace %q, want %q", ns, two)
		}
	})

	t.Run("PatchConfigMap reaches the second namespace", func(t *testing.T) {
		patch, err := ConfigMapDataPatch(map[string]string{"k": "v"})
		if err != nil {
			t.Fatalf("ConfigMapDataPatch: %v", err)
		}
		if _, err := client.PatchConfigMap(ctx, "ade-agent-env", patch); err != nil {
			t.Fatalf("PatchConfigMap: %v", err)
		}
		if ns := recordedNamespace(t, cs, "patch", "configmaps", "ade-agent-env"); ns != two {
			t.Errorf("the config map patch went to namespace %q, want %q", ns, two)
		}
	})

	t.Run("PatchSecret reaches the second namespace", func(t *testing.T) {
		patch, err := SecretStringDataPatch(map[string]string{"authorized_keys": "x"})
		if err != nil {
			t.Fatalf("SecretStringDataPatch: %v", err)
		}
		if _, err := client.PatchSecret(ctx, "ade-agent-env", patch); err != nil {
			t.Fatalf("PatchSecret: %v", err)
		}
		if ns := recordedNamespace(t, cs, "patch", "secrets", "ade-agent-env"); ns != two {
			t.Errorf("the secret patch went to namespace %q, want %q", ns, two)
		}
	})

	t.Run("PodLogs streams the second namespace's pod", func(t *testing.T) {
		stream, err := client.PodLogs(ctx, PodLogsRequest{Pod: "sess-three"})
		if err != nil {
			t.Fatalf("PodLogs: %v", err)
		}
		body, err := io.ReadAll(stream)
		if err != nil {
			t.Fatalf("read the log stream: %v", err)
		}
		if string(body) != "fake logs" {
			t.Errorf("the stream served %q, want the fake clientset's log body", body)
		}
		if err := stream.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if ns := recordedLogNamespace(t, cs); ns != two {
			t.Errorf("the log read went to namespace %q, want %q", ns, two)
		}
	})
}

// recordedNamespace is the action inspector the cross-namespace cases need: the namespace the
// fake recorded for one action of the given verb and resource, matched by object name. The
// informers' own LIST/WATCH actions are in the log too, so verb and resource pin the write under
// test; an assertion the fake recorded none fails here rather than returning "".
func recordedNamespace(t *testing.T, cs *fake.Clientset, verb, resource, name string) string {
	t.Helper()
	for _, action := range cs.Actions() {
		if action.GetVerb() != verb || action.GetResource().Resource != resource {
			continue
		}
		if verb == "get" {
			// The fake records a pods/log read as a nameless generic get on the log
			// subresource — the request names no object, the stream does — so the
			// subresource, not the name, pins it. One subtest reads one pod's log; the
			// match is unambiguous. (No GetAction assertion: GetLogs goes through the REST
			// client's Get and the fake records a GenericActionImpl, which carries only the
			// base Action interface.)
			if action.GetSubresource() == "log" {
				return action.GetNamespace()
			}
			continue
		}
		switch a := action.(type) {
		case k8stesting.DeleteAction:
			if a.GetName() == name {
				return a.GetNamespace()
			}
		case k8stesting.PatchAction:
			if a.GetName() == name {
				return a.GetNamespace()
			}
		}
	}
	t.Fatalf("the fake recorded no %s of %s %q", verb, resource, name)
	return ""
}

// recordedLogNamespace reads the namespace off the fake's recorded pods/log GET — the same scan,
// spelled out so the log case above reads as the log case.
func recordedLogNamespace(t *testing.T, cs *fake.Clientset) string {
	t.Helper()
	return recordedNamespace(t, cs, "get", "pods", "")
}

// TestPodLogsCountsItsStreamAndRetiresItOnClose is observability.md §1.2's cmxweb_log_streams — "in-
// flight pods/log followers" — and the claim in PodLogs' docstring that the count is only truthful
// when it goes down on Close. A gauge decremented when PodLogs returned would report zero for every
// open stream.
func TestPodLogsCountsItsStreamAndRetiresItOnClose(t *testing.T) {
	client, _ := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	labels := map[string]string{"session": "sess-one", "container": "ade-agent"}
	if value, ok := metricGauge(t, metrics.LogStreams, labels); ok && value != 0 {
		t.Fatalf("cmxweb_log_streams{session=sess-one} started at %v; a previous test left it open", value)
	}

	stream, err := client.PodLogs(context.Background(), PodLogsRequest{Pod: "sess-one", Tail: 10})
	if err != nil {
		t.Fatalf("PodLogs: %v", err)
	}
	// The stream is readable while it is open — the WS shape copies until the client disconnects.
	body, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("read the log stream: %v", err)
	}
	if string(body) != "fake logs" {
		t.Errorf("the stream served %q, want the fake clientset's log body", body)
	}
	if value := mustMetricGauge(t, metrics.LogStreams, labels); value != 1 {
		t.Errorf("cmxweb_log_streams = %v with one stream open, want 1", value)
	}

	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if value, ok := metricGauge(t, metrics.LogStreams, labels); ok && value != 0 {
		t.Errorf("cmxweb_log_streams = %v after Close, want 0 or gone — the gauge is retired when the "+
			"stream closes and not when PodLogs returned", value)
	}
}

// TestPodLogsResolvesTheContainerFromTheCache is api.md §4.9's optional container parameter: an empty
// name means the pod's first container, resolved from the cache the handler already holds.
func TestPodLogsResolvesTheContainerFromTheCache(t *testing.T) {
	client, _ := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))

	stream, err := client.PodLogs(context.Background(), PodLogsRequest{Pod: "sess-one", Container: "sidecar"})
	if err != nil {
		t.Fatalf("PodLogs with an explicit container: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// The two containers are the same series only if containerFor resolved to the same name; the
	// explicit name here is the pod's own first container, so both writes land on one series.
	labels := map[string]string{"session": "sess-one", "container": "ade-agent"}
	stream, err = client.PodLogs(context.Background(), PodLogsRequest{Pod: "sess-one"})
	if err != nil {
		t.Fatalf("PodLogs without a container: %v", err)
	}
	if value := mustMetricGauge(t, metrics.LogStreams, labels); value != 1 {
		t.Errorf("cmxweb_log_streams{session,container} = %v, want 1 — an empty container name must "+
			"resolve to the pod's first container", value)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// A pod that is not in the cache cannot be resolved, and the error names it.
	if _, err := client.PodLogs(context.Background(), PodLogsRequest{Pod: "sess-absent"}); err == nil {
		t.Error("PodLogs of an absent pod returned a stream")
	} else if !IsNotFound(err) {
		t.Errorf("PodLogs of an absent pod: err = %v, want one IsNotFound recognises", err)
	}
}

// TestExecWithoutARestConfigSaysSo is the guard write.go puts first: the exec subresource needs a
// transport built from a rest.Config, and a client constructed from a bare clientset has none.
func TestExecWithoutARestConfigSaysSo(t *testing.T) {
	// The host may look in-cluster on this machine, so the two variables are cleared to make the
	// "no credential source" branch the one that runs and leave restCfg nil.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	client := newTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))
	if client.RESTConfig() != nil {
		t.Fatal("the client has a rest config; the fixture no longer exercises the guard")
	}

	err := client.Exec(context.Background(), ExecRequest{Pod: "sess-one", Actor: "alice"})
	if err == nil {
		t.Fatal("Exec returned nil without a rest config")
	}
	if !containsSub(err.Error(), "no rest config") {
		t.Errorf("error = %q, want it to name the missing rest config", err)
	}
	if !containsSub(err.Error(), "sess-one") {
		t.Errorf("error = %q, want the pod's name in it", err)
	}
}

// TestContainerForIsASyncedCacheRead covers the two ways containerFor answers: a name given, a name
// resolved from the cache, and the two failures — an unsynced cache and a pod with no containers.
func TestContainerForIsASyncedCacheRead(t *testing.T) {
	// Unstarted: the cache has never LISTed, so resolution must fail rather than silently pick one.
	cold := newTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))
	if _, err := cold.containerFor("sess-one", ""); !IsNotFound(err) {
		t.Errorf("containerFor with an unsynced cache: err = %v, want one IsNotFound recognises", err)
	}

	client, _ := startedTestClient(t, Config{},
		podWith(DefaultNamespace, "sess-one", nil),
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: DefaultNamespace, Name: "bare"}},
	)

	if got, err := client.containerFor("sess-one", "sidecar"); err != nil || got != "sidecar" {
		t.Errorf("containerFor(%q, %q) = (%q, %v), want the name given", "sess-one", "sidecar", got, err)
	}
	if got, err := client.containerFor("sess-one", ""); err != nil || got != "ade-agent" {
		t.Errorf("containerFor(%q, \"\") = (%q, %v), want the pod's first container", "sess-one", got, err)
	}
	if _, err := client.containerFor("bare", ""); err == nil {
		t.Error("containerFor of a container-less pod returned a name")
	}
}

// The action inspectors: what the fake clientset recorded, filtered to the write under test. The
// informers' own LIST and WATCH actions are also in the log, so the verb and resource are matched.

func deleteOptionsOf(t *testing.T, cs *fake.Clientset, name string) metav1.DeleteOptions {
	t.Helper()

	for _, action := range cs.Actions() {
		if action.GetVerb() != "delete" || action.GetResource().Resource != "pods" {
			continue
		}
		impl, ok := action.(k8stesting.DeleteAction)
		if !ok || impl.GetName() != name {
			continue
		}
		return impl.GetDeleteOptions()
	}
	t.Fatalf("the fake recorded no delete of pod %q", name)
	return metav1.DeleteOptions{}
}

func patchTypeOf(t *testing.T, cs *fake.Clientset, verb, resource, name string) types.PatchType {
	t.Helper()

	for _, action := range cs.Actions() {
		if action.GetVerb() != verb || action.GetResource().Resource != resource {
			continue
		}
		impl, ok := action.(k8stesting.PatchAction)
		if !ok || impl.GetName() != name {
			continue
		}
		return impl.GetPatchType()
	}
	t.Fatalf("the fake recorded no %s of %s %q", verb, resource, name)
	return ""
}

func patchOf(t *testing.T, cs *fake.Clientset, verb, resource, name string) []byte {
	t.Helper()

	for _, action := range cs.Actions() {
		if action.GetVerb() != verb || action.GetResource().Resource != resource {
			continue
		}
		impl, ok := action.(k8stesting.PatchAction)
		if !ok || impl.GetName() != name {
			continue
		}
		return impl.GetPatch()
	}
	t.Fatalf("the fake recorded no %s of %s %q", verb, resource, name)
	return nil
}

// assertJSON unmarshals both sides and compares the decoded documents, so the check is about the
// patch's shape rather than the encoder's key order.
func assertJSON(t *testing.T, what string, got []byte, want map[string]any) {
	t.Helper()

	var gotDoc, wantDoc map[string]any
	if err := json.Unmarshal(got, &gotDoc); err != nil {
		t.Fatalf("%s: %s is not JSON (%q)", what, what, got)
	}
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("encode the expectation: %v", err)
	}
	if err := json.Unmarshal(encoded, &wantDoc); err != nil {
		t.Fatalf("decode the expectation: %v", err)
	}
	if !equalMaps(gotDoc, wantDoc) {
		t.Errorf("%s = %s, want %s", what, got, encoded)
	}
}

func equalMaps(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			return false
		}
		switch x := av.(type) {
		case map[string]any:
			y, ok := bv.(map[string]any)
			if !ok || !equalMaps(x, y) {
				return false
			}
		default:
			if bv != av {
				return false
			}
		}
	}
	return true
}
