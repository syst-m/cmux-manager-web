package kube

// fixtures_test.go — the fixtures every kube test builds its client from.
//
// The seam is NewWithClientset over k8s.io/client-go/kubernetes/fake: it is the documented way to get
// a Client with no cluster behind it (the same seam cmd/cmxweb/main_test.go uses), and it is the only
// one that lets the read path be exercised for real — the informers run against the fake's watch, so
// the cache, the generation counter and cmxweb_cache_objects are all the production code's, not a
// stand-in's.
//
// Two builders and one waiter live here. The objects carry the label set docs/deployment.md §6.1
// fixes, because that set — not the namespace — is what says an object is a cmux/orca machine.
//
// M9 (WP104) made the managed surface a namespace *set* (Config.Namespaces), and the builders
// needed nothing for it: podWith and its siblings already take the namespace as their first
// argument, so a second namespace needs no new plumbing — only agreement. The tests below build
// Config{Namespaces: []string{DefaultNamespace, testSecondNamespace}} and Normalize confirms the
// order, the manager's own namespace always first.

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// newTestClient builds a Client over a fake clientset holding objs and does not start it. The
// unstarted state is the point for the /readyz tests: the informers have never run, so every read
// sees an empty cache and HasSynced is false until Start says otherwise.
func newTestClient(t *testing.T, cfg Config, objs ...runtime.Object) *Client {
	t.Helper()

	client, err := NewWithClientset(withTestNamespace(cfg), fake.NewSimpleClientset(objs...))
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	return client
}

// startedTestClient builds and starts the client, waiting for the factory's initial LIST/WATCH to
// land. Start blocks until every informer has synced, so the returned Client serves the cache the
// same way a deployed one does; the fake clientset is handed back so a test can inspect the actions
// the write path recorded, or mutate the cluster behind the client's back.
func startedTestClient(t *testing.T, cfg Config, objs ...runtime.Object) (*Client, *fake.Clientset) {
	t.Helper()

	cs := fake.NewSimpleClientset(objs...)
	client, err := NewWithClientset(withTestNamespace(cfg), cs)
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	return client, cs
}

// testSecondNamespace is the second managed namespace the M9 tests place objects in — the shape
// every multi-namespace case is built on: the set is [DefaultNamespace, testSecondNamespace], and
// the fixtures' namespace argument decides which of the two an object lives in.
const testSecondNamespace = "ade-two"

// withTestNamespace fills the namespace a test did not name, so the fixtures and the client agree
// without every call site spelling ade-sandbox out.
func withTestNamespace(cfg Config) Config {
	if cfg.Namespace == "" {
		cfg.Namespace = DefaultNamespace
	}
	return cfg
}

// podWith is one session pod: the name is the session id (api.md §4), the container list is the shape
// containerFor reads, and the labels are whatever the test says they are.
func podWith(namespace, name string, labels map[string]string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
			Labels:    labels,
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "ade-agent", Image: "cmux:latest"}},
		},
	}
}

// houseLabels renders the docs/deployment.md §6.1 label set for one object. Every object the app
// ships carries all six keys; the session workloads in the namespace use app.kubernetes.io/name
// cmux-dev / orca-dev, and the manager itself uses cmux-manager-web.
func houseLabels(name, component string) map[string]string {
	return map[string]string{
		"app":                         name,
		"app.kubernetes.io/name":      name,
		"app.kubernetes.io/instance":  name,
		"app.kubernetes.io/version":   "v0.1.0",
		"app.kubernetes.io/part-of":   "ade-sandbox",
		"app.kubernetes.io/component": component,
	}
}

// containsSub is a substring test, used by the failure messages and by the one assertion that wants
// the naive discriminator internal/api's podRuntime writes.
func containsSub(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}

// metricGauge reads one collector's value for exactly these labels, straight out of the registry —
// the same path /metrics renders — rather than out of the Go variable. A gauge that cannot be read
// back through Gather is a gauge no dashboard can plot. The bool is false when the family holds no
// such series, which is the state a retired gauge's series goes to: Delete drops it.
func metricGauge(t *testing.T, c prometheus.Collector, labels map[string]string) (float64, bool) {
	t.Helper()

	reg := prometheus.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("register the collector in a private registry: %v", err)
	}
	for _, fam := range mustGather(t, reg) {
		for _, m := range fam.GetMetric() {
			if sameLabels(labelSet(m), labels) {
				switch {
				case m.GetGauge() != nil:
					return m.GetGauge().GetValue(), true
				case m.GetCounter() != nil:
					return m.GetCounter().GetValue(), true
				}
				t.Fatalf("%s series %v is not a gauge or counter", fam.GetName(), labels)
			}
		}
	}
	return 0, false
}

// mustMetricGauge is metricGauge for the readings a test expects to exist.
func mustMetricGauge(t *testing.T, c prometheus.Collector, labels map[string]string) float64 {
	t.Helper()

	value, ok := metricGauge(t, c, labels)
	if !ok {
		t.Fatalf("the collector exposes no series with labels %v", labels)
	}
	return value
}

// labelSet renders one metric's labels as a map, and sameLabels compares two such maps. They mirror
// the readers internal/metrics' own tests use; the kube tests need the same view from the other side
// of the package boundary.
func labelSet(m *dto.Metric) map[string]string {
	out := make(map[string]string, len(m.GetLabel()))
	for _, l := range m.GetLabel() {
		out[l.GetName()] = l.GetValue()
	}
	return out
}

func sameLabels(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func mustGather(t *testing.T, r *prometheus.Registry) []*dto.MetricFamily {
	t.Helper()

	fams, err := r.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	return fams
}

// await polls cond until it holds or five seconds pass. The fake clientset delivers watch events
// through a goroutine, so a delta reaches the informer's handlers and the metrics gauge shortly after
// the API call returns rather than inside it; waiting on the observable is what keeps a timing test
// from being a flake.
func await(t *testing.T, what string, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after 5s waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
