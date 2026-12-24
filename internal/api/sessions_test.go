package api

// sessions_test.go — the runtime discriminator, WP21 finding 1, narrowed by WP26.
//
// docs/data-flow.md's projection table names the inputs it reads: "pod label
// app.kubernetes.io/name + container image". docs/deployment.md §6.1 fixes the manager's own label
// value (cmux-manager-web), and internal/kube/cache_test.go pins the substring trap from the other
// side: "a discriminator written as a substring test for `cmux` classifies the manager itself as a
// session".
//
// WP101 (M8) added one more axis to the same fixtures: the tenancy scope. A member subject's
// session list is the pod set intersected with their grant set, `?namespace=` names one of those
// grants or answers 403, and a pod outside the set answers 404 by id — the enumeration-oracle
// ruling — so sessionRouter carries buildDeps' Grants wiring and TestSessionTenancyScoping pins
// all three readings against a scoped and an unscoped subject.
//
// WP21 replaced the substring test with a four-entry allowlist and overcorrected: the fixture
// cluster's other machines — cmux-web, cmux-api, orca-ml — classified as no runtime at all, and
// podConnect's switch left all three of them without a connect pair. Machine names are an open
// vocabulary, so WP26 reads the leading segment of the label (everything before the first "-") and
// requires that segment to be exactly "cmux" or "orca", with the manager's own name excluded by
// name. The image stays the fallback for pods that carry no name label at all, read by the same
// rule. The table below therefore has to exercise both failure modes at once: the manager must
// still read "" (WP21), and cmux-web / cmux-api / orca-ml must read their runtime (WP26) — a test
// set that covers only cmux-dev and orca-dev is how the allowlist shipped.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// labelled returns a mutate that pins the one label podRuntime reads, leaving every other knob at
// the stubPod zero value so each case says exactly what it varies.
func labelled(name string) func(*corev1.Pod) {
	return func(p *corev1.Pod) { p.Labels = map[string]string{"app.kubernetes.io/name": name} }
}

// str shows a *string in an error message instead of an address.
func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestPodRuntimeMatchesTheLabelVocabulary(t *testing.T) {
	cases := []struct {
		name string
		pod  *corev1.Pod
		want string
	}{
		{"cmux-dev session pod", stubPod("cmux-dev-0", "registry.local/cmux:1.4.0@sha256:ab12cd34", labelled("cmux-dev")), "cmux"},
		{"orca-dev session pod", stubPod("orca-dev-0", "orca-agent:3.1", labelled("orca-dev")), "orca"},
		// The three fixture label values WP21's four-entry allowlist dropped.
		{"cmux-web fixture pod", stubPod("cmux-web-1", "10.10.111.134:5000/ade-sandbox/cmux-web:0.9.7", labelled("cmux-web")), "cmux"},
		{"cmux-api fixture pod", stubPod("cmux-api-2", "10.10.111.134:5000/ade-sandbox/cmux-api:2.1.0", labelled("cmux-api")), "cmux"},
		{"orca-ml fixture pod", stubPod("orca-ml-0", "10.10.111.134:5000/ade-sandbox/orca-ml:0.3.1", labelled("orca-ml")), "orca"},
		{"any suffixed cmux name", stubPod("cmux-anything-0", "cmux:1", labelled("cmux-anything")), "cmux"},
		{"any suffixed orca name", stubPod("orca-anything-0", "orca:1", labelled("orca-anything")), "orca"},
		{"the manager's own pod", stubPod("cmux-manager-web-abc", "registry.local/cmux-manager-web:v0.1.0", labelled("cmux-manager-web")), ""},
		{"a labelled pod that is not a session", stubPod("devbox-0", "devbox:1", labelled("devbox")), ""},
		{"a segment that only starts with a runtime word", stubPod("cmuxbox-0", "cmuxbox:1", labelled("cmuxbox")), ""},
		{"an orca-prefixed non-runtime", stubPod("oracled-0", "oracled:1", labelled("oracled")), ""},
		{"the bare cmux name", stubPod("cmux-0", "registry.local/cmux:1.4.0", labelled("cmux")), "cmux"},
		{"the bare orca name", stubPod("orca-0", "registry.local/orca:2.0", labelled("orca")), "orca"},
		{"no label, image names cmux", stubPod("legacy-0", "registry.local/cmux:1.4.0", nil), "cmux"},
		{"no label, image names orca", stubPod("legacy-1", "orca-agent:3.1", nil), "orca"},
		{"no label, image is the manager's own", stubPod("legacy-4", "registry.local/cmux-manager-web:v0.1.0", nil), ""},
		{"no label, no image", stubPod("legacy-2", "", nil), ""},
		{"no label, image names neither", stubPod("legacy-3", "busybox:latest", nil), ""},
		{"no label, image carries only a digest", stubPod("legacy-5", "registry.local/cmux@sha256:ab12cd34", nil), "cmux"},
		{"the label wins over a contradicting image", stubPod("mixed-0", "orca-agent:3.1", labelled("cmux-dev")), "cmux"},
		{"no containers, no labels", &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "empty-0", Namespace: "cmux"}}, ""},
	}
	for _, tc := range cases {
		got := podRuntime(tc.pod)
		if got != tc.want {
			t.Errorf("podRuntime(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// needsInput returns a mutate that pins the NeedsInput condition at the given status. It is a
// helper because the condition is the one knob most of the cases below vary, and inlining the
// corev1.PodCondition literal in every row would bury the value each case actually argues about.
func needsInput(status corev1.ConditionStatus) func(*corev1.Pod) {
	return func(p *corev1.Pod) {
		p.Status.Conditions = []corev1.PodCondition{
			{Type: corev1.PodConditionType(needsInputCondition), Status: status},
		}
	}
}

// TestPodStateIsTheThreeSources covers podState — the single place the API mints a session's
// state (openapi's SessionSummary.state). Three sources: the lowercase phase, `terminating` for a
// deletion timestamp, `needs` for the cmux.io/NeedsInput condition. The condition exists on no
// real pod yet — the package that added the branch says so in the docblock and in api.md — so
// this suite, which builds its own stubPod and never reads e2e/fixtures/kube.json, is where the
// condition currently lives. The precedence rows pin the order the three sources are tried in:
// deletion beats the condition, the condition beats the phase. The two near-miss rows pin the
// matcher: a False status is the opposite signal, and a condition under another vendor prefix is
// a different condition — the mutations that would soften the match are exactly these.
func TestPodStateIsTheThreeSources(t *testing.T) {
	cases := []struct {
		name string
		pod  *corev1.Pod
		want string
	}{
		{"a plain running pod", stubPod("state-0", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
		}), "running"},
		{"a pending pod", stubPod("state-1", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodPending
		}), "pending"},
		{"a terminated pod", stubPod("state-2", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodFailed
		}), "failed"},
		// The intended case: a Running pod whose agent waits on a prompt. Readiness is not part
		// of the argument — this pod carries no container statuses either way.
		{"condition True on a running pod", stubPod("state-3", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
			needsInput(corev1.ConditionTrue)(p)
		}), "needs"},
		{"condition True wins over the phase", stubPod("state-4", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodFailed
			needsInput(corev1.ConditionTrue)(p)
		}), "needs"},
		{"a deletion timestamp still wins over the condition", stubPod("state-5", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
			p.DeletionTimestamp = &metav1.Time{Time: time.Now().UTC()}
			needsInput(corev1.ConditionTrue)(p)
		}), "terminating"},
		{"a deletion timestamp without the condition", stubPod("state-6", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
			p.DeletionTimestamp = &metav1.Time{Time: time.Now().UTC()}
		}), "terminating"},
		// False is the runtime saying it does not need input — not a neutral third value.
		{"condition False on a running pod", stubPod("state-7", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
			needsInput(corev1.ConditionFalse)(p)
		}), "running"},
		{"condition Unknown on a pending pod", stubPod("state-8", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodPending
			needsInput(corev1.ConditionUnknown)(p)
		}), "pending"},
		// A condition under another vendor prefix is a different condition: the type is matched
		// exactly, never by substring.
		{"a same-named condition under another prefix", stubPod("state-9", "registry.local/cmux:1.4.0", func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
			p.Status.Conditions = []corev1.PodCondition{
				{Type: corev1.PodConditionType("orca.io/NeedsInput"), Status: corev1.ConditionTrue},
			}
		}), "running"},
	}
	for _, tc := range cases {
		got := podState(tc.pod)
		if got != tc.want {
			t.Errorf("podState(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestManagerPodAndSessionPodGetDifferentRuntimes is the pair the finding is about: two pods in one
// namespace whose images share the "cmux" prefix, one a machine and one the manager itself. Both
// call sites are checked, because the wrong answer is not only a bad table cell — podConnect hands
// the manager an ssh endpoint and the list page offers to connect to the manager's own pod.
func TestManagerPodAndSessionPodGetDifferentRuntimes(t *testing.T) {
	manager := stubPod("cmux-manager-web-abc", "registry.local/cmux-manager-web:v0.1.0", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "cmux-manager-web"}
		p.Status.PodIP = "10.0.0.5"
		p.Status.Phase = corev1.PodRunning
	})
	session := stubPod("cmux-dev-0", "registry.local/cmux:1.4.0@sha256:ab12cd34", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "cmux-dev"}
		p.Status.PodIP = "10.0.0.7"
		p.Status.Phase = corev1.PodRunning
	})
	orca := stubPod("orca-dev-0", "orca-agent:3.1", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "orca-dev"}
		p.Status.PodIP = "10.0.0.9"
		p.Status.Phase = corev1.PodRunning
	})

	mr, sr := podRuntime(manager), podRuntime(session)
	if mr != "" {
		t.Errorf("podRuntime(manager pod) = %q, want %q — the manager is not a session, and its image "+
			"shares the cmux prefix with the runtime name", mr, "")
	}
	if sr != "cmux" {
		t.Errorf("podRuntime(cmux session pod) = %q, want %q", sr, "cmux")
	}
	if mr == sr {
		t.Errorf("the manager and the session both classify as %q — the discriminator cannot tell a "+
			"machine from the thing managing it", mr)
	}

	// Call site 1: the list projection's runtime field.
	if got := (&Router{}).sessionSummary(manager).Runtime; got != "" {
		t.Errorf("sessionSummary(manager).Runtime = %q, want %q", got, "")
	}
	if got := (&Router{}).sessionSummary(session).Runtime; got != "cmux" {
		t.Errorf("sessionSummary(session).Runtime = %q, want %q", got, "cmux")
	}

	// Call site 2: the connect switch. A pod with no runtime has no endpoint to offer; an ssh
	// string on the manager would put a connect button on a pod you cannot ssh into.
	if c := podConnect(manager); c.SSH != nil || c.WS != nil {
		t.Errorf("podConnect(manager) = {ssh %q, ws %q}, want the empty pair — no runtime, no endpoint",
			str(c.SSH), str(c.WS))
	}
	if c := podConnect(session); c.SSH == nil || *c.SSH != "cmux@10.0.0.7:2222" {
		t.Errorf("podConnect(session).ssh = %q, want %q", str(c.SSH), "cmux@10.0.0.7:2222")
	}
	if c := podConnect(orca); c.WS == nil || !strings.HasSuffix(*c.WS, ":6768") {
		t.Errorf("podConnect(orca).ws = %q, want the in-cluster URL on port 6768", str(c.WS))
	}
}

// TestFixtureMachinesKeepTheirConnectPairs is WP26's downstream pin. podConnect switches on
// podRuntime with no default, so the four-entry allowlist's empty string did not only blank the
// list's runtime cell — it dropped the connect pair on every machine it didn't name, which is four
// of the six e2e assertions the brief counts. The three values are the e2e fixture cluster's own
// (e2e/fixtures/kube.json), so the machine names below are not invented edge cases; they are the
// machines the manager ships beside.
func TestFixtureMachinesKeepTheirConnectPairs(t *testing.T) {
	cmuxPods := []struct {
		name string
		ip   string
	}{
		{"cmux-web-1", "10.42.7.24"},
		{"cmux-api-2", "10.42.7.30"},
	}
	for _, tc := range cmuxPods {
		pod := stubPod(tc.name, "10.10.111.134:5000/ade-sandbox/"+strings.SplitN(tc.name, "-", 2)[0]+":1",
			func(p *corev1.Pod) {
				p.Labels = map[string]string{"app.kubernetes.io/name": strings.SplitN(tc.name, "-", 2)[0]}
				p.Status.PodIP = tc.ip
				p.Status.Phase = corev1.PodRunning
			})
		c := podConnect(pod)
		want := "cmux@" + tc.ip + ":2222"
		if c.SSH == nil || *c.SSH != want {
			t.Errorf("podConnect(%s).ssh = %q, want %q", tc.name, str(c.SSH), want)
		}
		if c.WS != nil {
			t.Errorf("podConnect(%s).ws = %q, want nil — a cmux machine has no ws endpoint until v1.1's lease", tc.name, str(c.WS))
		}
	}
	orcaML := stubPod("orca-ml-0", "10.10.111.134:5000/ade-sandbox/orca-ml:0.3.1", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "orca-ml"}
		p.Namespace = "ade-sandbox"
		p.Status.PodIP = "10.42.7.41"
		p.Status.Phase = corev1.PodRunning
	})
	c := podConnect(orcaML)
	wantWS := "http://orca-ml-0.ade-sandbox.svc.cluster.local:6768"
	if c.WS == nil || *c.WS != wantWS {
		t.Errorf("podConnect(orca-ml-0).ws = %q, want %q", str(c.WS), wantWS)
	}
	if c.SSH != nil {
		t.Errorf("podConnect(orca-ml-0).ssh = %q, want nil — an orca machine connects over its gateway", str(c.SSH))
	}
}

// ——— WP28: the fifteen routes, and the helpers they are built from ———
//
// Everything above predates the handlers: it was written while every route in this file answered 501,
// so it could only test the pure projection helpers. What follows covers the handlers themselves — one
// test per route — plus the helper tables they are built from (log parsing, the query-failure
// classification, the container and volume projections, the Secret lookups, host-key generation).
//
// The fixture is one machine, cmux-dev-0, with everything its projections read attached: the owning
// StatefulSet, the workspace PVC, the two SSH Secrets, an application Secret, and both config
// ConfigMaps. Nine of the fifteen handlers read the pod plus one of those attachments, so a fixture per
// route would re-declare the same object set nine times.

const (
	fixtureSession = "cmux-dev-0"
	fixtureOwner   = "cmux-dev"
	fixtureImage   = "registry.local/cmux:1.4.0@sha256:ab12cd34"
	fixturePVC     = "workspace-cmux-dev"
	fixturePodIP   = "10.42.7.11"
)

// sessionRouter is wiring_test.go's buildFixture with the two knobs the session routes need and it
// does not take: the Store, so a test can read the audit rows a write produced instead of trusting the
// response body alone, and the Collector, which two routes have to be tested with and without.
// M8's Grants closure rides along with a non-nil Store — the same per-request shape main.go's
// buildDeps installs — so a session test can seed grants through the store and a scoped subject
// comes out of authenticate.
func sessionRouter(t *testing.T, st store.Store, col *collector.Client, objects ...runtime.Object) (*Router, string) {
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
		Local: auth.LocalConfig{Users: []auth.LocalUser{
			{Username: "tester", Role: auth.RoleAdmin, PasswordHash: "*"},
		}},
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	if st != nil {
		authenticator.Grants = func(ctx context.Context, sub string) ([]string, error) {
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
	}
	clientset, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace},
		fake.NewSimpleClientset(objects...))
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := clientset.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	router, err := NewRouter(Deps{Auth: authenticator, Kube: clientset, Collector: col, Store: st})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, raw
}

// The four canned Prometheus payloads the two metrics routes need. They are keyed on the query string
// rather than the endpoint because /stats reads session_cpu and session_memory through /api/v1/query
// while /metrics reads the same two through /api/v1/query_range — one canned body per endpoint, which
// is what stubs_test.go's stubTransport returns, cannot tell cpu from memory.
const (
	cpuInstantBody = `{"status":"success","data":{"resultType":"vector","result":[` +
		`{"metric":{"__name__":"session_cpu","pod":"cmux-dev-0","container":"cmux-dev"},` +
		`"value":[1768800000,"0.42"]}]}}`
	memoryInstantBody = `{"status":"success","data":{"resultType":"vector","result":[` +
		`{"metric":{"__name__":"session_memory","pod":"cmux-dev-0","container":"cmux-dev"},` +
		`"value":[1768800000,"134217728"]}]}}`
	cpuRangeBody = `{"status":"success","data":{"resultType":"matrix","result":[` +
		`{"metric":{"__name__":"session_cpu","container":"cmux-dev"},` +
		`"values":[[1768800000,"0.40"],[1768800060,"0.42"]]}]}}`
	memoryRangeBody = `{"status":"success","data":{"resultType":"matrix","result":[` +
		`{"metric":{"__name__":"session_memory","container":"cmux-dev"},` +
		`"values":[[1768800000,"130023424"],[1768800060,"134217728"]]}]}}`
)

// sessionTransport answers the collector's two endpoints from those four bodies, and answers badly
// when broken — the unreachable-source case §11.3 turns into a degraded 200.
type sessionTransport struct{ broken bool }

func (tr sessionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := cpuInstantBody
	switch {
	case tr.broken:
		body = "boom"
	case strings.Contains(req.URL.Path, "query_range") && strings.Contains(req.URL.RawQuery, "cpu"):
		body = cpuRangeBody
	case strings.Contains(req.URL.Path, "query_range"):
		body = memoryRangeBody
	case strings.Contains(req.URL.RawQuery, "cpu"):
		body = cpuInstantBody
	case strings.Contains(req.URL.RawQuery, "memory"):
		body = memoryInstantBody
	}
	status := http.StatusOK
	if tr.broken {
		status = http.StatusInternalServerError
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// sessionAllowlist is the fixture's allowlist: the two session metrics with the fixture pod's name
// already substituted into them, which is what collector.QueryNamed hands back for the default set.
//
// It is not collector.DefaultAllowlist() itself because of a bug in internal/collector (WP29's file,
// recorded in FOLLOW-UPS): Query validates the query string it is given against a table keyed on the
// unrendered template (allowlist.go:149 LookupExpr vs :114 Render), so every templated named query —
// every entry of the default set that takes a namespace or a session — comes back
// ErrNotAllowlisted, and the two metrics routes answer 422 for a query the allowlist does contain.
// Substituting the session here is the smallest thing that lets the routes be tested as written; the
// fix belongs in the collector, not in a handler that called the helper the stub comment named.
func sessionAllowlist(t *testing.T) *collector.Allowlist {
	t.Helper()
	allowlist, err := collector.NewAllowlist(
		collector.NamedQuery{
			Name: statCPUQuery, Source: collector.SourceCadvisor, Version: "v1",
			Expr:        `rate(container_cpu_usage_seconds_total{namespace="ade-sandbox",pod="` + fixtureSession + `"}[5m])`,
			Description: "panel 4 / api.md §4.6 — per-container CPU for the session sparklines",
		},
		collector.NamedQuery{
			Name: statMemoryQuery, Source: collector.SourceCadvisor, Version: "v1",
			Expr:        `container_memory_working_set_bytes{namespace="ade-sandbox",pod="` + fixtureSession + `"}`,
			Description: "panel 5 / api.md §4.6 — per-container memory working set",
		},
	)
	if err != nil {
		t.Fatalf("collector.NewAllowlist: %v", err)
	}
	return allowlist
}

// sessionCollector builds the collector dep over that transport and that allowlist.
func sessionCollector(t *testing.T, broken bool) *collector.Client {
	t.Helper()
	col, err := collector.New(collector.Config{
		Transport: sessionTransport{broken: broken},
		Allowlist: sessionAllowlist(t),
	})
	if err != nil {
		t.Fatalf("collector.New: %v", err)
	}
	return col
}

// fixtureKeys mints the SSH pair the fixture's Secrets carry. It is generated rather than hardcoded
// because the routes under test compute fingerprints over these bytes, and a literal that is not a
// parseable key would silently route every assertion through sshFingerprint's fallback branch.
func fixtureKeys(t *testing.T) (private, public string) {
	t.Helper()
	private, public, err := generateHostKey()
	if err != nil {
		t.Fatalf("generateHostKey: %v", err)
	}
	return private, public
}

// fixturePod is the machine the read-path tests share: three containers (the third one absent from the
// owning template, which is a case the drift comparison reports), the workspace PVC, the three Secrets
// and two ConfigMaps the pod reads, and a status covering every container the spec declares — one per
// state arm, because containerState has three and the dto requires each one's extra fields.
func fixturePod(t *testing.T) *corev1.Pod {
	t.Helper()
	grace := int64(30)
	controller := true
	started := metav1.Time{Time: time.Now().UTC().Add(-2 * time.Hour)}
	secretVolume := func(name string) corev1.Volume {
		return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{SecretName: name}}}
	}
	configVolume := func(name string) corev1.Volume {
		return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}}
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fixtureSession,
			Namespace: kube.DefaultNamespace,
			UID:       "uid-" + fixtureSession,
			Labels:    map[string]string{"app.kubernetes.io/name": fixtureOwner},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1", Kind: "StatefulSet", Name: fixtureOwner, Controller: &controller,
			}},
		},
		Spec: corev1.PodSpec{
			TerminationGracePeriodSeconds: &grace,
			Containers: []corev1.Container{
				{
					Name:  fixtureOwner,
					Image: fixtureImage,
					// The inline TZ contradicts the ConfigMap's on purpose: §4.8's documented surface is
					// the ConfigMap, so the projection has to answer UTC and not the inline value.
					Env: []corev1.EnvVar{{Name: "TZ", Value: "Europe/Berlin"}, {Name: "INLINE_ONLY", Value: "yes"}},
					Resources: corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("500m"),
							corev1.ResourceMemory: resource.MustParse("1024Mi"),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("1000m"),
						},
					},
					LivenessProbe: &corev1.Probe{
						ProbeHandler:        corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(2222)}},
						InitialDelaySeconds: 10,
						PeriodSeconds:       30,
						TimeoutSeconds:      3,
						FailureThreshold:    3,
					},
					ReadinessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromInt32(8080), Scheme: corev1.URISchemeHTTPS},
						},
					},
					VolumeMounts: []corev1.VolumeMount{
						{Name: "workspace", MountPath: "/home/cmux/workspace"},
						{Name: sshKeySecretName, MountPath: "/home/cmux/.ssh", ReadOnly: true},
						{Name: hostKeySecretName, MountPath: "/etc/ssh", ReadOnly: true},
						{Name: "cmux-anthropic", MountPath: "/etc/cmux/secrets", ReadOnly: true},
						{Name: configMapEnv, MountPath: "/etc/cmux/env", ReadOnly: true},
						{Name: configMapFiles, MountPath: "/etc/cmux/files", ReadOnly: true},
					},
				},
				{Name: "sidecar", Image: "busybox:1.37"},
				{Name: "logger", Image: "fluent-bit:2.0"},
			},
			Volumes: []corev1.Volume{
				{Name: "workspace", VolumeSource: corev1.VolumeSource{
					PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: fixturePVC}}},
				secretVolume(sshKeySecretName),
				secretVolume(hostKeySecretName),
				secretVolume("cmux-anthropic"),
				configVolume(configMapEnv),
				configVolume(configMapFiles),
			},
		},
		Status: corev1.PodStatus{
			Phase:     corev1.PodRunning,
			PodIP:     fixturePodIP,
			PodIPs:    []corev1.PodIP{{IP: fixturePodIP}},
			StartTime: &started,
			Conditions: []corev1.PodCondition{
				{Type: corev1.PodReady, Status: corev1.ConditionTrue, LastTransitionTime: started},
			},
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name: fixtureOwner, Image: fixtureImage,
					ImageID: "docker-pullable://registry.local/cmux@sha256:ab12cd34", RestartCount: 2,
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}},
				},
				{
					Name: "sidecar", Image: "busybox:1.37",
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
						Reason: "CrashLoopBackOff", Message: "back-off 5m0s restarting failed container"}},
				},
				{
					Name: "logger", Image: "fluent-bit:2.0", RestartCount: 1,
					State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
						ExitCode: 137, Reason: "OOMKilled", FinishedAt: started}},
				},
			},
		},
	}
}

// fixtureObjects is the whole fixture cluster: the pod plus every object its projections read. The
// resourceVersions are declared rather than discovered — client-go's fake tracker only assigns one
// through a typed Create call, so objects handed to NewSimpleClientset keep whatever they carry (see
// the same note in config_test.go's configFixture).
func fixtureObjects(t *testing.T) []runtime.Object {
	t.Helper()
	private, public := fixtureKeys(t)
	replicas := int32(1)
	grace := int64(30)
	pod := fixturePod(t)
	objs := []runtime.Object{
		pod,
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name: fixtureOwner, Namespace: kube.DefaultNamespace, ResourceVersion: "201",
				CreationTimestamp: metav1.Time{Time: time.Now().UTC().Add(-72 * time.Hour)},
			},
			Spec: appsv1.StatefulSetSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
					TerminationGracePeriodSeconds: &grace,
					Containers: []corev1.Container{
						{
							Name:  fixtureOwner,
							Image: fixtureImage,
							// The template's cpu limit is written "1" and the pod's "1000m": the same quantity
							// rendered differently, which is the case jsonEqual exists for. Its memory request is
							// genuinely different (1Gi vs the pod's 1024Mi), which is the drift this fixture
							// exists to show.
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("500m"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("1"),
									corev1.ResourceMemory: resource.MustParse("2Gi"),
								},
							},
						},
						{Name: "sidecar", Image: "busybox:1.36"},
					},
					Volumes: []corev1.Volume{
						{Name: "workspace", VolumeSource: corev1.VolumeSource{
							PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: fixturePVC}}},
						{Name: sshKeySecretName, VolumeSource: corev1.VolumeSource{
							Secret: &corev1.SecretVolumeSource{SecretName: sshKeySecretName}}},
					},
				}},
			},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: fixturePVC, Namespace: kube.DefaultNamespace, ResourceVersion: "401"},
			Spec: corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("20Gi")}}},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: sshKeySecretName, Namespace: kube.DefaultNamespace, ResourceVersion: "301",
				Annotations: map[string]string{
					secretAddedAtAnnotation: "2026-11-02T09:14:00Z",
					secretAddedByAnnotation: "tester",
				},
			},
			// One real key plus the two shapes the parser has to drop: a comment line and a value that
			// is neither an authorized_keys line nor base64.
			Data: map[string][]byte{sshPublicKeyKey: []byte(public + "\n# added by the deploy script\nnot-an-openssh-key\n")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: hostKeySecretName, Namespace: kube.DefaultNamespace, ResourceVersion: "302"},
			Data: map[string][]byte{
				hostPrivateKeyKey: []byte(private),
				hostPublicKeyKey:  []byte(public),
			},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "cmux-anthropic", Namespace: kube.DefaultNamespace, ResourceVersion: "303"},
			Data:       map[string][]byte{"anthropic_api_key": []byte("sk-ant-fixture-value")},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: configMapEnv, Namespace: kube.DefaultNamespace, ResourceVersion: "101"},
			Data: map[string]string{
				"TZ": "UTC", "ADMIN_USERNAME": "tester", "settings.json": `{"inline":true}`,
				"mcp.json": `{"mcpServers":{}}`,
			},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: configMapFiles, Namespace: kube.DefaultNamespace, ResourceVersion: "102"},
			Data: map[string]string{
				"codex-config.toml":    "model = \"gpt-5\"\n",
				"claude-settings.json": "{\"permissions\":{}}\n",
			},
		},
	}
	return objs
}

// richFixture is the fixture the route tests share: the full object set, a healthy collector, and a
// fresh memory Store returned so every write test can read the audit rows it produced.
func richFixture(t *testing.T) (*Router, string, *store.Memory) {
	t.Helper()
	st := store.NewMemory()
	router, token := sessionRouter(t, st, sessionCollector(t, false), fixtureObjects(t)...)
	return router, token, st
}

// TestSessionRoutesCoverTheWholeFixtureCluster is the WP28 counterpart of the WP26 test above: the
// fixture's other machines (cmux-web-1, orca-ml-0) are the ones the e2e specs navigate to, and each of
// them exercises a projection branch cmux-dev-0 cannot — a session with no PVC volume, an orca session
// with no ssh endpoint, a pod with no owning StatefulSet.
func TestSessionRoutesCoverTheWholeFixtureCluster(t *testing.T) {
	st := store.NewMemory()
	pod := stubPod("cmux-web-1", "10.10.111.134:5000/ade-sandbox/cmux-web:0.9.7", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "cmux-web"}
		p.Status.PodIP = "10.42.7.24"
		p.Status.Phase = corev1.PodRunning
	})
	router, token := sessionRouter(t, st, sessionCollector(t, false), pod)

	// The reads run first and the write last, and that order is not a style choice: every read route resolves
	// the session through kube's informer listers, and the restart deletes the pod, so a read that follows the
	// write races with the watch delivering the deletion — it passes while the informer has not caught up and
	// fails once it has. The drift and rollout assertions need the pod present, so they go before it.

	// No ownerReferences, with no StatefulSet behind the name its pod name implies either → the drift route's
	// empty report, not a 404 about a StatefulSet nobody addressed.
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-web-1/drift", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/cmux-web-1/drift = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var drift dto.DriftResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &drift); err != nil {
		t.Fatalf("decode the drift body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if len(drift.Fields) != 0 || drift.Drifted || drift.CommittedAt != "" {
		t.Errorf("drift of an ownerless session = %+v, want no fields, drifted false, no committedAt", drift)
	}
	if len(drift.Ignored) != len(driftIgnored) {
		t.Errorf("drift ignored list = %v, want the §4.5 ignore list %v", drift.Ignored, driftIgnored)
	}

	// The same pod's rollout: §4.7 makes the StatefulSet the object of the action, and the StatefulSet this
	// pod's name implies ("cmux-web") has no object behind it — so the answer is the 404 kube's lookup
	// gives for the write target, not a 422 about the request.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-web-1/rollout", token, `{}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST sessions/cmux-web-1/rollout = %d, want 404 (no statefulset named cmux-web, §4.7): %s",
			rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("rollout with a missing owner: code = %q, want not_found", code)
	}

	// The restart, last: no PVC volume → no pvc block on an action result (§4.7).
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-web-1/restart", token, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST sessions/cmux-web-1/restart = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var result dto.SessionActionResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode the restart result: %v (%s)", err, truncate(rec.Body.String()))
	}
	if result.PVC != nil {
		t.Errorf("restart result pvc = %+v, want nil — cmux-web-1 mounts no PVC, so §4.7's pvc block is absent", *result.PVC)
	}

	// A pod whose name yields no owner at all (no ownerReferences, no numeric suffix) is the branch
	// sessionOwner guards, and that one §4.7 answers with 422: the session exists, so the request is not
	// addressed at a missing resource — it is a request that cannot be satisfied.
	bareRouter, bareToken := sessionRouter(t, store.NewMemory(), nil,
		stubPod("standalone", "registry.local/cmux:1.4.0", nil))
	rec = doBody(bareRouter, http.MethodPost, "/api/v1/sessions/standalone/rollout", bareToken, `{}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("POST sessions/standalone/rollout = %d, want 422 (no owner derivable, §4.7): %s",
			rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "validation_failed" {
		t.Errorf("rollout with no derivable owner: code = %q, want validation_failed", code)
	}
}

// TestSessionEventsRoute is GET …/events (§4.3): the cached Events for one pod, newest first, on the
// shared §1.4 page shape. The two events differ only in recency, so the ordering the spec promises is
// the assertion — kube.EventsForPod sorts newest-first and the handler slices it by limit(), so a
// handler that took the oldest page shows up here.
func TestSessionEventsRoute(t *testing.T) {
	pod := fixturePod(t)
	recent := time.Now().UTC()
	router, token := sessionRouter(t, store.NewMemory(), nil,
		pod,
		&corev1.Event{
			ObjectMeta: metav1.ObjectMeta{Name: "cmux-dev-0.18ac9f", Namespace: kube.DefaultNamespace},
			InvolvedObject: corev1.ObjectReference{
				Kind: "Pod", Name: fixtureSession, Namespace: kube.DefaultNamespace, UID: "uid-" + fixtureSession},
			Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container",
			Count: 1, FirstTimestamp: metav1.Time{Time: recent}, LastTimestamp: metav1.Time{Time: recent},
		},
		&corev1.Event{
			ObjectMeta: metav1.ObjectMeta{Name: "cmux-dev-0.18ac80", Namespace: kube.DefaultNamespace},
			InvolvedObject: corev1.ObjectReference{
				Kind: "Pod", Name: fixtureSession, Namespace: kube.DefaultNamespace, UID: "uid-" + fixtureSession},
			Type: "Normal", Reason: "Pulled", Message: "Successfully pulled image",
			Count: 2, FirstTimestamp: metav1.Time{Time: recent.Add(-90 * time.Second)},
			LastTimestamp: metav1.Time{Time: recent.Add(-30 * time.Second)},
		},
		// An event about a different pod: EventsForPod's filter is the thing under test, and an event
		// that leaked in would inflate totalCount without changing the two rows above.
		&corev1.Event{
			ObjectMeta: metav1.ObjectMeta{Name: "orca-ml-0.18ab11", Namespace: kube.DefaultNamespace},
			InvolvedObject: corev1.ObjectReference{
				Kind: "Pod", Name: "orca-ml-0", Namespace: kube.DefaultNamespace},
			Type: "Normal", Reason: "Scheduled", Message: "Successfully assigned pod",
			Count: 1, FirstTimestamp: metav1.Time{Time: recent}, LastTimestamp: metav1.Time{Time: recent},
		},
	)

	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/events", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/events = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.EventList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the event list: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.TotalCount != 2 {
		t.Errorf("totalCount = %d, want 2 — the orca-ml-0 event must not count toward this pod", body.TotalCount)
	}
	if body.NextCursor != nil {
		t.Errorf("nextCursor = %q, want null — the page returned every event", *body.NextCursor)
	}
	if len(body.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(body.Items))
	}
	want := []struct {
		reason, typ, message string
		count                int64
	}{
		{"BackOff", "Warning", "Back-off restarting failed container", 1},
		{"Pulled", "Normal", "Successfully pulled image", 2},
	}
	for i, w := range want {
		got := body.Items[i]
		if got.Reason != w.reason || got.Type != w.typ || got.Message != w.message || got.Count != w.count {
			t.Errorf("items[%d] = %+v, want {%s %s %q %d}", i, got, w.typ, w.reason, w.message, w.count)
		}
		if got.InvolvedObject.Kind != "Pod" || got.InvolvedObject.Name != fixtureSession {
			t.Errorf("items[%d].involvedObject = %+v, want {Pod %s}", i, got.InvolvedObject, fixtureSession)
		}
		if got.LastTimestamp == "" {
			t.Errorf("items[%d].lastTimestamp is empty, want the RFC 3339 stamp the event carries", i)
		}
	}

	// The 404 every …/{id} route shares: sessionPod's kube.IsNotFound arm.
	if rec := doRequest(router, http.MethodGet, "/api/v1/sessions/ghost/events", token); rec.Code != http.StatusNotFound {
		t.Errorf("GET sessions/ghost/events = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	} else if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("GET sessions/ghost/events: code = %q, want not_found", code)
	}
}

// TestSessionContainersRoute is GET …/containers (§4.3). The projection's whole difficulty is that a
// Pod keeps status and spec in two separate lists, so a status entry alone cannot answer "what were
// this container's limits" — the dto carries both halves and containerStatus pairs them by name. Every
// status in the fixture has a spec to match, and each one exercises a different state arm.
func TestSessionContainersRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/containers", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/containers = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.ContainerStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the container status response: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.SessionID != fixtureSession {
		t.Errorf("sessionId = %q, want %q", body.SessionID, fixtureSession)
	}
	if len(body.Containers) != 3 {
		t.Fatalf("containers = %d, want 3 (one per status entry)", len(body.Containers))
	}

	// The primary container: the spec half (resources, probes) has to come from spec.containers, and the
	// digest from the image string — neither is on the status entry alone.
	primary := body.Containers[0]
	if primary.Name != fixtureOwner || primary.Image != fixtureImage {
		t.Errorf("containers[0] = {%s %s}, want {%s %s}", primary.Name, primary.Image, fixtureOwner, fixtureImage)
	}
	if primary.Digest != "sha256:ab12cd34" {
		t.Errorf("containers[0].digest = %q, want the digest split off the image (sha256:ab12cd34)", primary.Digest)
	}
	if primary.Restarts.Count != 2 {
		t.Errorf("containers[0].restarts.count = %d, want 2", primary.Restarts.Count)
	}
	if primary.State.Phase == nil || *primary.State.Phase != "Running" || primary.State.StartedAt == "" {
		t.Errorf("containers[0].state = %+v, want Running with a startedAt", primary.State)
	}
	// The spec's 1024Mi renders as "1Gi" and its 1000m as "1": resourceValue goes through
	// resource.Quantity.String(), so the dto carries the canonical form and not the pod's spelling — the
	// same normalisation that lets the drift report compare a manifest's "1" to a live "1000m".
	if primary.Resources.Requests.CPU != "500m" || primary.Resources.Requests.Memory != "1Gi" ||
		primary.Resources.Limits.CPU != "1" || primary.Resources.Limits.Memory != "" {
		t.Errorf("containers[0].resources = %+v, want the spec's 500m/1Gi requests and its 1 cpu limit", primary.Resources)
	}
	if _, ok := primary.Probes["liveness"]; !ok {
		t.Errorf("containers[0].probes has no liveness entry: %v", primary.Probes)
	}
	if _, ok := primary.Probes["readiness"]; !ok {
		t.Errorf("containers[0].probes has no readiness entry: %v", primary.Probes)
	}
	if _, ok := primary.Probes["startup"]; ok {
		t.Errorf("containers[0].probes has a startup entry, want it absent — the spec defines none")
	}

	// The waiting and terminated arms, each with the fields only that state carries.
	waiting, terminated := body.Containers[1], body.Containers[2]
	if waiting.State.Phase == nil || *waiting.State.Phase != "Waiting" ||
		waiting.State.Reason == nil || *waiting.State.Reason != "CrashLoopBackOff" {
		t.Errorf("containers[1].state = %+v, want Waiting/CrashLoopBackOff", waiting.State)
	}
	if waiting.State.StartedAt != "" {
		t.Errorf("containers[1].state.startedAt = %q, want empty — a waiting container has not started", waiting.State.StartedAt)
	}
	if terminated.State.Phase == nil || *terminated.State.Phase != "Terminated" ||
		terminated.State.ExitCode == nil || *terminated.State.ExitCode != 137 {
		t.Errorf("containers[2].state = %+v, want Terminated with exitCode 137", terminated.State)
	}
	if terminated.State.FinishedAt == "" {
		t.Error("containers[2].state.finishedAt is empty, want the RFC 3339 stamp the status carries")
	}

	// A status entry with no spec counterpart keeps the status half and leaves the spec half empty —
	// containerSpec's nil arm, which is the difference between "no such container" and "zero limits".
	bare := stubPod("orca-ml-0", "10.10.111.134:5000/ade-sandbox/orca-ml:0.3.1", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "orca-ml"}
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "gateway", Image: "orca-agent:3.1", RestartCount: 4}}
	})
	orcaRouter, orcaToken := sessionRouter(t, store.NewMemory(), nil, bare)
	rec = doRequest(orcaRouter, http.MethodGet, "/api/v1/sessions/orca-ml-0/containers", orcaToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET orca-ml-0/containers = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var orcaBody dto.ContainerStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &orcaBody); err != nil {
		t.Fatalf("decode orca-ml-0's container status response: %v", err)
	}
	if len(orcaBody.Containers) != 1 {
		t.Fatalf("orca-ml-0 containers = %d, want 1", len(orcaBody.Containers))
	}
	if orcaBody.Containers[0].Resources != (dto.Resources{}) || orcaBody.Containers[0].Probes != nil {
		t.Errorf("a status with no spec counterpart = %+v, want empty resources and no probes", orcaBody.Containers[0])
	}
}

// TestSessionStatsRoute is GET …/stats (§4.3) and the route M3 names by name. Three shapes: the healthy
// read (both allowlisted numbers), §11.3's degraded 200 when the source is unreachable (still a body
// with sessionId and takenAt, cpu/memory empty), and the 501 of a router with no collector at all.
func TestSessionStatsRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/stats", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/stats = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var stats dto.SessionStats
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode the stats body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if stats.SessionID != fixtureSession || stats.TakenAt == "" {
		t.Errorf("stats = %+v, want sessionId %s and a takenAt", stats, fixtureSession)
	}
	if stats.CPU != "0.42" || stats.Memory != "134217728" {
		t.Errorf("stats cpu/memory = %q/%q, want 0.42/134217728 — the two named queries' values", stats.CPU, stats.Memory)
	}
	if stats.Degraded != nil {
		t.Errorf("stats.degraded = %+v, want nil on a healthy read", *stats.Degraded)
	}
	// §11.2 carries no allowlisted network or disk query for a session, so the two fields stay empty
	// rather than being filled from something the allowlist does not have.
	// §11.2's allowlist has no network or disk query for a session, so both blocks stay zero and the SPA
	// renders "— / — this hour" rather than the handler inventing a number.
	if stats.Network != (dto.SessionStatsNetwork{}) || stats.Disk != (dto.SessionStatsDisk{}) {
		t.Errorf("stats network/disk = %+v/%+v, want both zero (no allowlisted session query exists for either)",
			stats.Network, stats.Disk)
	}

	// The degraded arm: same route, unreachable source, still a 200 with a reason.
	brokenRouter, brokenToken := sessionRouter(t, store.NewMemory(), sessionCollector(t, true), fixturePod(t))
	rec = doRequest(brokenRouter, http.MethodGet, "/api/v1/sessions/cmux-dev-0/stats", brokenToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET stats (broken source) = %d, want a degraded 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var degraded dto.SessionStats
	if err := json.Unmarshal(rec.Body.Bytes(), &degraded); err != nil {
		t.Fatalf("decode the degraded stats body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if degraded.Degraded == nil || degraded.Degraded.Reason == "" || degraded.Degraded.CheckedAt == "" {
		t.Errorf("degraded stats = %+v, want a degraded block with a reason and a checkedAt", degraded)
	}
	if degraded.SessionID != fixtureSession || degraded.TakenAt == "" {
		t.Errorf("degraded stats = %+v, want sessionId and takenAt — §11.3's degraded read is still a read", degraded)
	}
	if degraded.CPU != "" || degraded.Memory != "" {
		t.Errorf("degraded stats cpu/memory = %q/%q, want both empty", degraded.CPU, degraded.Memory)
	}

	// No collector at all: the route cannot answer, and 501 is the honest answer rather than a body of
	// empty numbers that would read as "the session used no cpu".
	emptyRouter, emptyToken := sessionRouter(t, store.NewMemory(), nil, fixturePod(t))
	rec = doRequest(emptyRouter, http.MethodGet, "/api/v1/sessions/cmux-dev-0/stats", emptyToken)
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("GET stats (no collector) = %d, want 501: %s", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequest(emptyRouter, http.MethodGet, "/api/v1/sessions/cmux-dev-0/metrics", emptyToken)
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("GET metrics (no collector) = %d, want 501: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestSessionMetricsRoute is GET …/metrics (§4.6): the named-query wrapper behind the detail page's
// sparklines. The defaults are the spec's own (range 1h, step 60s), the parameters are validated
// before anything is queried, and the two allowlisted session metrics become two series.
func TestSessionMetricsRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/metrics", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/metrics = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.SessionMetricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the metrics body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.Range != defaultMetricsRange || body.Step != defaultStepString {
		t.Errorf("range/step = %q/%q, want the documented defaults %s/%s",
			body.Range, body.Step, defaultMetricsRange, defaultStepString)
	}
	if len(body.Series) != 2 {
		t.Fatalf("series = %d, want 2 (session_cpu, session_memory)", len(body.Series))
	}
	for i, want := range []struct{ metric, container string }{
		{statCPUQuery, "cmux-dev"}, {statMemoryQuery, "cmux-dev"},
	} {
		got := body.Series[i]
		if got.Metric != want.metric || got.Container != want.container {
			t.Errorf("series[%d] = {%s %s}, want {%s %s}", i, got.Metric, got.Container, want.metric, want.container)
		}
		if len(got.Points) != 2 {
			t.Errorf("series[%d] has %d points, want the two the range payload carries", i, len(got.Points))
			continue
		}
		for _, p := range got.Points {
			if p.Ts == "" || p.Value == nil {
				t.Errorf("series[%d] has a point without ts/value: %+v", i, p)
			}
		}
	}

	// Explicit parameters are echoed back verbatim, the way §4.6's example body echoes them.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/metrics?range=6h&step=300s", token)
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the explicit-parameter metrics body: %v", err)
	}
	if body.Range != "6h" || body.Step != "300s" {
		t.Errorf("range/step = %q/%q, want 6h/300s echoed back", body.Range, body.Step)
	}

	// The parameter layer: both names are validated before the query runs, and the message names which
	// one failed — the same shape query.go's parameter layer uses.
	for _, tc := range []struct{ query, want string }{
		{"range=nope", "range:"},
		{"range=1h&step=abc", "step:"},
	} {
		rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/metrics?"+tc.query, token)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET metrics?%s = %d, want 400: %s", tc.query, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("GET metrics?%s body = %s, want it to name %q", tc.query, truncate(rec.Body.String()), tc.want)
		}
	}

	// The degraded arm, projected onto this route's own body (range and step instead of takenAt).
	brokenRouter, brokenToken := sessionRouter(t, store.NewMemory(), sessionCollector(t, true), fixturePod(t))
	rec = doRequest(brokenRouter, http.MethodGet, "/api/v1/sessions/cmux-dev-0/metrics?range=1h&step=60s", brokenToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET metrics (broken source) = %d, want a degraded 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var degraded dto.SessionMetricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &degraded); err != nil {
		t.Fatalf("decode the degraded metrics body: %v", err)
	}
	if degraded.Degraded == nil || degraded.Degraded.Reason == "" {
		t.Errorf("degraded metrics = %+v, want a degraded block with a reason", degraded)
	}
	if degraded.Range != "1h" || degraded.Step != "60s" || len(degraded.Series) != 0 {
		t.Errorf("degraded metrics = %+v, want range 1h, step 60s and an empty series list", degraded)
	}
}

// TestSessionConnectRoute is GET …/connect (§4.4). The list already inlines the same pair, so this is
// the same data split into host/port/user plus the CLI command; wsLease is v1.1's field and v1 answers
// with it absent, which is what the spec's own sentence describes.
func TestSessionConnectRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/connect", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/connect = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.ConnectResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the connect body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.SessionID != fixtureSession {
		t.Errorf("sessionId = %q, want %q", body.SessionID, fixtureSession)
	}
	if body.SSH == nil {
		t.Fatal("ssh is null, want the cmux ssh endpoint the list also carries")
	}
	if body.SSH.Host != fixturePodIP || body.SSH.Port != 2222 || body.SSH.User != "cmux" {
		t.Errorf("ssh = %+v, want {%s 2222 cmux}", *body.SSH, fixturePodIP)
	}
	if want := "cmux ssh -p 2222 cmux@" + fixturePodIP; body.SSH.Command != want {
		t.Errorf("ssh.command = %q, want %q", body.SSH.Command, want)
	}
	if want := fixtureSession + "." + kube.DefaultNamespace + ".svc.cluster.local"; body.InCluster.DNS != want {
		t.Errorf("inCluster.dns = %q, want %q", body.InCluster.DNS, want)
	}
	if body.InCluster.SSHPort != cmuxSSHPort || body.InCluster.WSPort != cmuxLeasePort {
		t.Errorf("inCluster = %+v, want sshPort %d and wsPort %d", body.InCluster, cmuxSSHPort, cmuxLeasePort)
	}
	if body.KnownHosts.Note != knownHostsNote {
		t.Errorf("knownHosts.note = %q, want §4.4's note", body.KnownHosts.Note)
	}
	if want := "ssh-keygen -R '[" + fixturePodIP + "]:2222'"; body.KnownHosts.Fix != want {
		t.Errorf("knownHosts.fix = %q, want %q", body.KnownHosts.Fix, want)
	}

	// wsLease: a pointer, absent from the body. Asserted on the raw JSON because a decoded nil is the
	// same as an explicit null, and §4.4's v1.1 wording is about the key not existing yet.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("re-decode the connect body as a map: %v", err)
	}
	if v, ok := raw["wsLease"]; ok {
		t.Errorf("wsLease = %s, want the key absent until v1.1 mints leases", string(v))
	}

	// An orca session has no ssh block, so §4.4's known_hosts pair — which only exists for a session you
	// can ssh to — is absent with it, and the ws port is the orca one.
	orca := stubPod("orca-ml-0", "10.10.111.134:5000/ade-sandbox/orca-ml:0.3.1", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "orca-ml"}
		p.Status.PodIP = "10.42.7.41"
		p.Status.Phase = corev1.PodRunning
	})
	orcaRouter, orcaToken := sessionRouter(t, store.NewMemory(), nil, orca)
	rec = doRequest(orcaRouter, http.MethodGet, "/api/v1/sessions/orca-ml-0/connect", orcaToken)
	// A fresh variable, not `body`: json.Unmarshal merges into the value it is given, so decoding a body
	// without an "ssh" key into the cmux response would keep the old ssh block and hide the difference.
	var orcaBody dto.ConnectResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &orcaBody); err != nil {
		t.Fatalf("decode orca-ml-0's connect body: %v", err)
	}
	if orcaBody.SSH != nil || orcaBody.KnownHosts.Note != "" {
		t.Errorf("orca connect = {ssh %+v, knownHosts %+v}, want both empty", orcaBody.SSH, orcaBody.KnownHosts)
	}
	if orcaBody.InCluster.WSPort != orcaWSPort || orcaBody.InCluster.SSHPort != 0 {
		t.Errorf("orca inCluster = %+v, want wsPort %d and no sshPort", orcaBody.InCluster, orcaWSPort)
	}
	if want := "orca-ml-0." + kube.DefaultNamespace + ".svc.cluster.local"; orcaBody.InCluster.DNS != want {
		t.Errorf("orca inCluster.dns = %q, want %q", orcaBody.InCluster.DNS, want)
	}
}

// TestSessionDriftRoute is GET …/drift (§4.5), the hardest of the fifteen: the committed side §4.5
// sources from a git checkout that does not ship, so the handler substitutes the owning StatefulSet's
// pod template. The fixture is built so the answer is knowable: two field pairs that differ in
// *spelling* and must compare equal (the cpu limit's "1" vs "1000m", the memory request's "1Gi" vs
// "1024Mi" — both go through resource.Quantity.String()), three that differ for real (the memory limit
// the running pod dropped, the sidecar image at a different tag, and the volumes the pod mounts beyond
// the template's), a container the pod runs that the template never defined, and the Secret fingerprints.
func TestSessionDriftRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/drift", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/drift = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.DriftResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the drift body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.SessionID != fixtureSession || body.CommittedAt == "" {
		t.Errorf("drift = %+v, want sessionId %s and a committedAt (the template's creation time, the closest v1 has to a commit)", body, fixtureSession)
	}
	if len(body.Ignored) != len(driftIgnored) {
		t.Errorf("ignored = %v, want §4.5's ignore list %v", body.Ignored, driftIgnored)
	}

	// The handler counts the differences; recount them from its own field list so a field it reported
	// as differing but did not count (or vice versa) fails here rather than in the SPA.
	var counted int64
	differing := map[string]bool{}
	for _, f := range body.Fields {
		if !jsonEqual(f.Committed, f.Live) {
			counted++
			differing[f.Path] = true
		}
	}
	if counted != body.DriftedFields {
		t.Errorf("driftedFields = %d, but %d of the reported fields differ — the count and the field list disagree", body.DriftedFields, counted)
	}
	if body.Drifted != (body.DriftedFields > 0) {
		t.Errorf("drifted = %v with driftedFields %d, want the two to agree", body.Drifted, body.DriftedFields)
	}
	for _, want := range []string{
		"spec.template.spec.containers[0].resources.limits.memory", // committed 2Gi, the pod runs with none
		"spec.template.spec.containers[1].image",                   // busybox:1.36 vs busybox:1.37
		"spec.template.spec.containers[2].image",                   // committed null, the pod runs fluent-bit:2.0
		"spec.template.spec.volumes",                               // the pod mounts more than the template declares
	} {
		if !differing[want] {
			t.Errorf("field %s does not differ, want it to (fields: %d reported)", want, len(body.Fields))
		}
	}
	// The pairs the doc's own example calls out — reported with equal values, not omitted, so a caller can
	// see what was compared and not only what moved.
	for _, want := range []string{
		"spec.template.spec.containers[0].image",
		"spec.template.spec.containers[0].resources.requests.cpu",
		"spec.template.spec.containers[0].resources.requests.memory", // "1Gi" vs "1024Mi": one quantity, two spellings
		"spec.template.spec.containers[0].resources.limits.cpu",      // "1" vs "1000m": the same normalisation
		"spec.template.spec.terminationGracePeriodSeconds",
	} {
		if differing[want] {
			t.Errorf("field %s differs, want it reported equal", want)
		}
		found := false
		for _, f := range body.Fields {
			if f.Path == want {
				found = true
			}
		}
		if !found {
			t.Errorf("field %s is missing, want every compared field reported, not only the differing ones", want)
		}
	}
	// §12.3's rule applied inside a drift report: a Secret comparison is fingerprint-vs-fingerprint, so
	// the report can mention a Secret without shipping a value.
	secrets := 0
	for _, f := range body.Fields {
		if strings.HasPrefix(f.Path, "secrets.") {
			secrets++
			if !jsonEqual(f.Committed, f.Live) {
				t.Errorf("%s: v1 has one copy of each Secret, so the two sides must agree", f.Path)
			}
		}
	}
	if secrets == 0 {
		t.Error("the report names no secrets, want one entry per Secret the session attaches to")
	}
}

// TestSessionConfigRoute is GET …/config (§4.8): the per-session view of §7's namespace config. The env
// half has two sources (inline and ConfigMap, the ConfigMap winning), the file half comes from the mount
// table, and the secret half rides on the same projection §4.2 uses so the two cannot disagree.
func TestSessionConfigRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/config", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/config = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.SessionConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the session config body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.SessionID != fixtureSession {
		t.Errorf("sessionId = %q, want %q", body.SessionID, fixtureSession)
	}
	// The ConfigMap's TZ wins over the pod's inline one (Europe/Berlin), and the inline-only key proves
	// the inline half is read at all.
	if got, want := asString(body.Env, "TZ"), "UTC"; got != want {
		t.Errorf("env.TZ = %q, want %q — the ConfigMap is §7.1's documented surface and the inline value is the older shape", got, want)
	}
	if got, want := asString(body.Env, "INLINE_ONLY"), "yes"; got != want {
		t.Errorf("env.INLINE_ONLY = %q, want %q", got, want)
	}
	if got, want := asString(body.Env, "ADMIN_USERNAME"), "tester"; got != want {
		t.Errorf("env.ADMIN_USERNAME = %q, want %q", got, want)
	}
	// settings.json is not in the mount table, so in ade-agent-env it is an env value — and the same name
	// in ade-agent-files is a file. Both halves of that rule are the fixture's two ConfigMaps.
	if _, ok := body.Env["settings.json"]; !ok {
		t.Error("env has no settings.json, want it — a key the mount table does not name is an env value in ade-agent-env")
	}
	// Ordered the way the handler walks them: ConfigMaps in name order (ade-agent-env, then
	// ade-agent-files), keys sorted inside each.
	wantFiles := []struct {
		name, content string
	}{
		{"mcp.json", `{"mcpServers":{}}`},
		{"claude-settings.json", "{\"permissions\":{}}\n"},
		{"codex-config.toml", "model = \"gpt-5\"\n"},
	}
	if len(body.Files) != len(wantFiles) {
		t.Fatalf("files = %d, want %d (%v)", len(body.Files), len(wantFiles), wantFiles)
	}
	for i, want := range wantFiles {
		got := body.Files[i]
		if got.Name != want.name {
			t.Errorf("files[%d].name = %q, want %q", i, got.Name, want.name)
			continue
		}
		if got.Content != base64.StdEncoding.EncodeToString([]byte(want.content)) {
			t.Errorf("files[%d].content = %q, want the base64 of %q", i, got.Content, want.content)
		}
		if got.Size != int64(len(want.content)) {
			t.Errorf("files[%d].size = %d, want %d", i, got.Size, len(want.content))
		}
		if got.Mount.Path == "" || got.Mount.Mechanism == "" {
			t.Errorf("files[%d].mount = %+v, want the §7.1 mount entry from the table", i, got.Mount)
		}
	}
	// The secret half: §12.3's redaction rule, applied through the same secretRef projection §4.2 uses.
	wantSecrets := []string{sshKeySecretName, hostKeySecretName, "cmux-anthropic"}
	if len(body.SecretRefs) != len(wantSecrets) {
		t.Fatalf("secretRefs = %d, want %d (%v)", len(body.SecretRefs), len(wantSecrets), wantSecrets)
	}
	for i, want := range wantSecrets {
		got := body.SecretRefs[i]
		if got.Name != want {
			t.Errorf("secretRefs[%d].name = %q, want %q", i, got.Name, want)
		}
		if got.Fingerprint == "" || got.ByteLength == nil {
			t.Errorf("secretRefs[%d] = %+v, want a fingerprint and a byteLength and no value", i, got)
		}
	}
}

// TestSessionLogsRoute is GET …/logs (§5), the endpoint M3 names. The client-go fake answers a pods/log
// subresource with the literal body "fake logs", which is enough to pin the route's contract: which
// container a bare call reads, what an explicit one selects, and the two 400s of the parameter layer.
// The line-splitting rules themselves are pinned directly on readLogLines/parseLogLine below.
func TestSessionLogsRoute(t *testing.T) {
	router, token, _ := richFixture(t)
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/logs", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/logs = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.LogsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the logs body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.SessionID != fixtureSession {
		t.Errorf("sessionId = %q, want %q", body.SessionID, fixtureSession)
	}
	if body.Container != fixtureOwner {
		t.Errorf("container = %q, want %q — the pod's first container, the same one the SPA's picker selects first", body.Container, fixtureOwner)
	}
	if body.Truncated {
		t.Error("truncated = true, want false — one line is far under the default tail")
	}
	if len(body.Lines) != 1 || body.Lines[0].Text != "fake logs" {
		t.Errorf("lines = %+v, want the one line the fake subresource returns", body.Lines)
	}

	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/logs?container=sidecar&tail=10", token)
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the ?container= logs body: %v", err)
	}
	if body.Container != "sidecar" {
		t.Errorf("container = %q, want sidecar", body.Container)
	}

	// The wants are quote-free on purpose: the encoder escapes the quotes around the offending value
	// (`tail: tail \"abc\" is not an integer`), so a substring with quotes in it never matches a body.
	for _, tc := range []struct{ query, want string }{
		{"tail=abc", "tail: tail"},
		{"tail=-1", "tail: tail must not be negative"},
		{"tail=10&since=yesterday", "since: since"},
	} {
		rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/logs?"+tc.query, token)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET logs?%s = %d, want 400: %s", tc.query, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if code := errorCode(t, rec); code != "invalid_request" {
			t.Errorf("GET logs?%s: code = %q, want invalid_request", tc.query, code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("GET logs?%s body = %s, want it to say %q", tc.query, truncate(rec.Body.String()), tc.want)
		}
	}

	// The 404 arm of the same route, and the same one every …/{id} route shares.
	if rec := doRequest(router, http.MethodGet, "/api/v1/sessions/ghost/logs", token); rec.Code != http.StatusNotFound {
		t.Errorf("GET sessions/ghost/logs = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// ——— the writes: §4.7's scale, §6.2's authorized keys, §6.3's host key, §12.3's reveal ———
//
// All four go through writeGate (sessions.go:1360), and each of the gate's arms gets an assertion below: the
// ?dryRun=true plan (X-DryRun header, the plan body, and the dry_run audit row keyed on the plan's own action
// name), the 428 a gated action answers until the same call is replayed with ?confirm=true, and the executed
// write with the audit row auditActionForPath derives from the URL. §6.2's PUT is not gated, so it is the one
// route here where the plan arm is reachable and the 428 is not — the test says so rather than skipping it
// silently. The restart and rollout coverage lives in TestSessionRoutesCoverTheWholeFixtureCluster above.

// asCount reads a numeric field out of a plan's map[string]any, where every JSON number decodes to float64.
// config_test.go's asString is string-only and returns "" for a number, so the scale route's replicas — an
// *int32 on the Go side and a number on the wire — needs its own reader.
func asCount(t *testing.T, m map[string]any, key string) float64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("%s = %#v, want a JSON number", key, m[key])
	}
	return v
}

// TestSessionScaleRoute is POST …/scale (§4.7, member): the hibernate/wake action, whose whole request is a
// replicas count of 0 or 1 and whose response is the plan §4.7 promises — the before/after pair, the side
// effects, and the reversibility line that tells the operator how to undo it.
func TestSessionScaleRoute(t *testing.T) {
	router, token, st := richFixture(t)

	// The gated arm: a bare POST answers 428 dry_run_required and carries the plan in details, which is how
	// the SPA's ConfirmDialog renders a diff without a second round trip (client.ts's write() replays with
	// ?dryRun=true, so the client's "confirm" click lands on the plan arm below, not on this one).
	rec := doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/scale", token, `{"replicas":0}`)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("POST scale (no confirm) = %d, want 428: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "dry_run_required" {
		t.Errorf("bare scale: code = %q, want dry_run_required (§1.3)", code)
	}
	if !strings.Contains(rec.Body.String(), "the workspace PVC detaches and survives") {
		t.Errorf("bare scale body = %s, want the plan's side effects in the 428 details", truncate(rec.Body.String()))
	}
	if n := auditCount(t, st, "sessions.cmux-dev-0.scale"); n != 0 {
		t.Errorf("audit rows after a 428 = %d, want 0 — a gated rejection executes nothing", n)
	}

	// The dry-run arm: the plan itself with X-DryRun set, audited as a dry_run row whose action is the plan's
	// action name (writeGate's rule) rather than the path-derived one the executed write uses.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/scale?dryRun=true", token, `{"replicas":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST scale?dryRun=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := rec.Header().Get("X-DryRun"); got != "true" {
		t.Errorf("dry-run X-DryRun = %q, want true", got)
	}
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the scale plan: %v (%s)", err, truncate(rec.Body.String()))
	}
	if !plan.DryRun || plan.Action != "session.scale" || derefString(plan.SessionID) != fixtureSession {
		t.Errorf("scale plan = %+v, want dryRun true, action session.scale, sessionId %s", plan, fixtureSession)
	}
	if got := asCount(t, plan.Before, "replicas"); got != 1 {
		t.Errorf("plan before.replicas = %v, want the owning StatefulSet's 1", got)
	}
	if got := asCount(t, plan.After, "replicas"); got != 0 {
		t.Errorf("plan after.replicas = %v, want the requested 0", got)
	}
	if len(plan.SideEffects) != 2 || plan.SideEffects[0] != "statefulset "+fixtureOwner+" scaled" {
		t.Errorf("plan sideEffects = %v, want the StatefulSet scaled and the workspace PVC detached", plan.SideEffects)
	}
	if plan.Reversibility == "" {
		t.Error("plan has no reversibility, which §4.7 requires of every plan")
	}
	if n := auditCount(t, st, "session.scale"); n != 1 {
		t.Errorf("audit rows for session.scale after a dry run = %d, want 1 (writeGate's dry_run row)", n)
	}
	if n := auditCount(t, st, "sessions.cmux-dev-0.scale"); n != 0 {
		t.Errorf("audit rows for sessions.cmux-dev-0.scale after a dry run = %d, want 0 — the dry_run row is keyed on the plan's action, not the path", n)
	}

	// §4.7's validation runs before the gate, so a confirmed call with a bad count is a 422 about the request
	// rather than a plan: two replicas is neither hibernate nor wake.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/scale?confirm=true", token, `{"replicas":2}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("POST scale replicas=2 = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "validation_failed" {
		t.Errorf("scale replicas=2: code = %q, want validation_failed", code)
	}
	if !strings.Contains(rec.Body.String(), "replicas must be 0 or 1") {
		t.Errorf("scale replicas=2 body = %s, want it to name the 0-or-1 rule", truncate(rec.Body.String()))
	}

	// A malformed body is a 400 from decodeJSON, not a 422: the request is unparseable, not invalid (§1.3
	// separates the two, and every write handler in the package keeps them apart).
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/scale?confirm=true", token, ``)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("POST scale with an empty body = %d, want 400: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The confirmed write, last because it mutates the StatefulSet: §4.7's result body, the pvc block read
	// off the pod's workspace volume, and the path-derived audit row.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/scale?confirm=true", token, `{"replicas":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST scale?confirm=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var result dto.SessionActionResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode the scale result: %v (%s)", err, truncate(rec.Body.String()))
	}
	if result.SessionID != fixtureSession || result.Action != "session.scale" {
		t.Errorf("scale result = %+v, want sessionId %s, action session.scale", result, fixtureSession)
	}
	if got := asCount(t, result.Before, "replicas"); got != 1 {
		t.Errorf("result before.replicas = %v, want 1", got)
	}
	if got := asCount(t, result.After, "replicas"); got != 0 {
		t.Errorf("result after.replicas = %v, want 0", got)
	}
	if result.PVC == nil || result.PVC.Claim != fixturePVC || result.PVC.Phase != "Bound" {
		t.Errorf("scale result pvc = %+v, want the workspace claim %s in phase Bound", result.PVC, fixturePVC)
	}
	if result.Persistence == nil {
		t.Error("scale result has no persistence block, which §4.7 pairs with pvc on every session write")
	}
	events := auditEvents(t, st, "sessions.cmux-dev-0.scale")
	if len(events) != 1 {
		t.Fatalf("audit rows for sessions.cmux-dev-0.scale = %d, want 1", len(events))
	}
	if ev := events[0]; ev.Session != fixtureSession || ev.Result != "ok" || ev.Actor != "tester" {
		t.Errorf("scale audit row = %+v, want session %s, result ok, actor tester", ev, fixtureSession)
	}
}

// keysRouter is a router over a pod that mounts one Secret holding the fixture's generated key plus the two
// junk lines a real authorized_keys file carries. The fixture's own pod mounts cmux-ssh-key only through its
// StatefulSet template, so the keys routes need a pod that mounts it directly — and the test needs the key
// material itself to compute the fingerprint the response must carry, which fixtureObjects does not return.
func keysRouter(t *testing.T) (*Router, string, *store.Memory, string) {
	t.Helper()
	_, public := fixtureKeys(t)
	st := store.NewMemory()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: sshKeySecretName, Namespace: kube.DefaultNamespace, ResourceVersion: "301",
			Annotations: map[string]string{
				secretAddedAtAnnotation: "2026-01-05T10:00:00Z",
				secretAddedByAnnotation: "deploy@ci",
			},
		},
		Data: map[string][]byte{sshPublicKeyKey: []byte(public + "\n# added by the deploy script\nnot-an-openssh-key\n")},
	}
	pod := stubPod(fixtureSession, fixtureImage, func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": fixtureOwner}
		p.Status.PodIP = fixturePodIP
		p.Status.Phase = corev1.PodRunning
		p.Spec.Volumes = []corev1.Volume{{Name: sshKeySecretName, VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{SecretName: sshKeySecretName}}}}
	})
	router, token := sessionRouter(t, st, nil, pod, secret)
	return router, token, st, public
}

// TestSessionKeysRoute is GET …/keys (§6.1): the authorized public keys parsed out of cmux-ssh-key's
// publicKey entry. The fixture's Secret holds one real key, a comment line and a value that is neither an
// authorized_keys line nor base64, which is the shape a real file has and what authorizedKey's drop rules
// exist for — a list of three keys where the spec promises one is the failure mode.
func TestSessionKeysRoute(t *testing.T) {
	router, token, _, public := keysRouter(t)

	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0/keys", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/keys = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.KeysResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the keys body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.Secret != sshKeySecretName {
		t.Errorf("secret = %q, want %s", body.Secret, sshKeySecretName)
	}
	if len(body.Keys) != 1 {
		t.Fatalf("keys = %d (%+v), want 1 — the comment line and the unparseable value must be dropped", len(body.Keys), body.Keys)
	}
	key := body.Keys[0]
	if key.Name != sshPublicKeyKey || key.Type != "ssh-ed25519" {
		t.Errorf("key[0] name/type = %q/%q, want %s/ssh-ed25519", key.Name, key.Type, sshPublicKeyKey)
	}
	// generateHostKey's MarshalAuthorizedKey emits no comment field, so the parsed key has none either —
	// asserted because a handler that guessed the comment from the Secret's name would pass every other
	// assertion here.
	if key.Comment != "" {
		t.Errorf("key[0] comment = %q, want empty — the fixture's authorized_keys line carries no comment", key.Comment)
	}
	if key.Fingerprint != sshFingerprint(public) {
		t.Errorf("key[0] fingerprint = %q, want %s", key.Fingerprint, sshFingerprint(public))
	}
	if key.AddedAt != "2026-01-05T10:00:00Z" || derefString(key.AddedBy) != "deploy@ci" {
		t.Errorf("key[0] addedAt/addedBy = %q/%q, want the Secret's annotations", key.AddedAt, derefString(key.AddedBy))
	}

	// A session with no Secret attached answers with an empty object, not a 404: §6.1's route reads the
	// session's key set, and "no keys" is a valid answer where "no session" is not. Both of
	// dto.KeysResponse's fields are omitempty, so the empty answer serialises as {} — checked on the raw
	// body because %v prints a nil slice and an empty one identically, which is how a null-versus-empty-list
	// question slips past a check on the decoded value.
	bareRouter, bareToken := sessionRouter(t, store.NewMemory(), nil, stubPod("orca-ml-0", "busybox:1.37", nil))
	rec = doRequest(bareRouter, http.MethodGet, "/api/v1/sessions/orca-ml-0/keys", bareToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET orca-ml-0/keys = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "{}" {
		t.Errorf("GET orca-ml-0/keys body = %s, want {} — an empty secret and an empty key list are both omitted", truncate(got))
	}
	var bare dto.KeysResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &bare); err != nil {
		t.Fatalf("decode the empty keys body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if len(bare.Keys) != 0 {
		t.Errorf("keys of a session with no Secret = %+v, want none", bare.Keys)
	}
}

// TestSessionKeysAuthorizedRoute is PUT …/keys/authorized (§6.2, member): replace publicKey in cmux-ssh-key,
// optionally deleting the pod so sshd re-reads it. §6.2's substance is that this turns today's hand-run
// `kubectl create secret` into one audited API call, so the audit row is as much the deliverable as the
// Secret patch — and the test checks both, plus the patch's shape by reading the keys back.
func TestSessionKeysAuthorizedRoute(t *testing.T) {
	router, token, st, existing := keysRouter(t)
	_, newPublic := fixtureKeys(t)

	// §6.2's two validation arms, both 422 with the spec's wording, both before any write: an empty key and
	// a value that is not an OpenSSH public key. (The route is not confirmation-gated, so this is the one
	// write here with no 428 arm — writeGate's confirmRequired is false for §6.2.)
	for _, tc := range []struct{ body, want string }{
		{`{}`, "publicKey is required (§6.2)"},
		{`{"publicKey":"not-an-openssh-key"}`, "publicKey is not an OpenSSH public key (§6.2)"},
	} {
		rec := doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/keys/authorized", token, tc.body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("PUT keys/authorized %s = %d, want 422: %s", tc.body, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if code := errorCode(t, rec); code != "validation_failed" {
			t.Errorf("PUT keys/authorized %s: code = %q, want validation_failed", tc.body, code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("PUT keys/authorized %s body = %s, want it to say %q", tc.body, truncate(rec.Body.String()), tc.want)
		}
	}

	// A session with no cmux-ssh-key has nothing to replace, and §1.3 answers that with a 404 naming the
	// write target rather than a plan for it.
	bareRouter, bareToken := sessionRouter(t, store.NewMemory(), nil, stubPod("orca-ml-0", "busybox:1.37", nil))
	rec := doBody(bareRouter, http.MethodPut, "/api/v1/sessions/orca-ml-0/keys/authorized", bareToken, `{"publicKey":"`+newPublic+`"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT orca-ml-0/keys/authorized = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if !strings.Contains(rec.Body.String(), "no secret named") {
		t.Errorf("PUT with no secret body = %s, want it to name the missing secret", truncate(rec.Body.String()))
	}

	// The plan arm: the before fingerprint is the one the GET just reported (authorizedFingerprint reads the
	// same field), the after is the new key's, and with restart false the side effects name only the patch.
	rec = doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/keys/authorized?dryRun=true", token, `{"publicKey":"`+newPublic+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT keys/authorized?dryRun=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := rec.Header().Get("X-DryRun"); got != "true" {
		t.Errorf("dry-run X-DryRun = %q, want true", got)
	}
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the keys plan: %v (%s)", err, truncate(rec.Body.String()))
	}
	if plan.Action != "session.keys.authorized" || derefString(plan.SessionID) != fixtureSession {
		t.Errorf("keys plan = %+v, want action session.keys.authorized on %s", plan, fixtureSession)
	}
	if got := asString(plan.Before, "fingerprint"); got != sshFingerprint(existing) {
		t.Errorf("plan before.fingerprint = %q, want the current key's %s", got, sshFingerprint(existing))
	}
	if got := asString(plan.After, "fingerprint"); got != sshFingerprint(newPublic) {
		t.Errorf("plan after.fingerprint = %q, want the new key's %s", got, sshFingerprint(newPublic))
	}
	if len(plan.SideEffects) != 1 || plan.SideEffects[0] != "secret "+sshKeySecretName+" patched" {
		t.Errorf("plan sideEffects = %v, want only the Secret patch — restart is false, so no pod deletion", plan.SideEffects)
	}
	if n := auditCount(t, st, "session.keys.authorized"); n != 1 {
		t.Errorf("audit rows for session.keys.authorized after a dry run = %d, want 1", n)
	}

	// The write itself (no gate, so a plain PUT executes). The response's fingerprint is the new key's and
	// restart.performed is false, and the Secret's content is checked by reading it back through the GET:
	// secretDataWith has to preserve the rest of the map while replacing one key, and the GET is the only
	// consumer of that map the test can reach without a second kube client.
	rec = doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/keys/authorized", token, `{"publicKey":"`+newPublic+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT keys/authorized = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var result dto.AuthorizedKeyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode the keys result: %v (%s)", err, truncate(rec.Body.String()))
	}
	if !result.Replaced || result.Fingerprint != sshFingerprint(newPublic) || result.Restart.Performed {
		t.Errorf("keys result = %+v, want replaced true, fingerprint %s, restart not performed",
			result, sshFingerprint(newPublic))
	}
	events := auditEvents(t, st, "sessions.keys.authorized")
	if len(events) != 1 {
		t.Fatalf("audit rows for sessions.keys.authorized = %d, want 1", len(events))
	}
	if got := asString(events[0].After, "fingerprint"); got != result.Fingerprint {
		t.Errorf("audit after.fingerprint = %q, want the fingerprint the response returned (%s)", got, result.Fingerprint)
	}
	// The write's evidence is the response and the audit row, not a re-read of the Secret: kube's
	// SecretStringDataPatch (write.go:163) patches stringData, which a real apiserver folds into data,
	// while the client-go fake stores it as a second field and leaves data holding the old key. A GET after
	// the write therefore still reports the old fingerprint in a unit test — asserting the new one would fail
	// and asserting the old one would pin the fake's limitation instead of the handler's behaviour. The
	// audit row is the artifact §6.2 is actually about, and it carries the new fingerprint.

	// The restart variant goes last: §6.2's restart:true deletes the pod, and every assertion above needs
	// the pod still there.
	rec = doBody(router, http.MethodPut, "/api/v1/sessions/cmux-dev-0/keys/authorized", token,
		`{"publicKey":"`+existing+`","restart":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT keys/authorized restart:true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var restarted dto.AuthorizedKeyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &restarted); err != nil {
		t.Fatalf("decode the restart variant: %v (%s)", err, truncate(rec.Body.String()))
	}
	if !restarted.Restart.Performed {
		t.Error("restart.performed = false with restart:true, want true")
	}
	if restarted.Fingerprint != sshFingerprint(existing) {
		t.Errorf("restart variant fingerprint = %q, want the original key's", restarted.Fingerprint)
	}
	if n := auditCount(t, st, "sessions.keys.authorized"); n != 2 {
		t.Errorf("audit rows after both writes = %d, want 2", n)
	}
}

// TestSessionKeysAuthorizedIfMatch is §6.2's precondition half (WP41 item 1): the PUT that accepts any
// body overwrites the deploy script's key silently, so the test that matters is the mismatch, not the 200
// — TestSessionKeysAuthorizedRoute above passes a PUT that enforces nothing. The tag the precondition
// compares against is re-derived from the current KeysResponse (etagForBody), so the client hands back
// what GET …/keys itself put on the wire and no cached validator is involved.
func TestSessionKeysAuthorizedIfMatch(t *testing.T) {
	router, token, st, _ := keysRouter(t)
	_, newPublic := fixtureKeys(t)
	path := "/api/v1/sessions/" + fixtureSession + "/keys/authorized"

	get := doRequest(router, http.MethodGet, "/api/v1/sessions/"+fixtureSession+"/keys", token)
	if get.Code != http.StatusOK {
		t.Fatalf("GET …/keys = %d, want 200: %s", get.Code, truncate(get.Body.String()))
	}
	tag := get.Header().Get("ETag")
	if tag == "" {
		t.Fatal(`GET …/keys carried no ETag; the If-Match precondition has nothing to compare against`)
	}

	// A stale validator — another writer got there first. §1.3's answer is 409 conflict, the code the
	// two config PUTs use, and the body names the §6.2 failure the precondition exists for.
	rec := doBodyIfMatch(router, http.MethodPut, path, token, `{"publicKey":"`+newPublic+`"}`, `"W/stale0000000000000"`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("PUT keys/authorized with a stale If-Match = %d, want 409: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "conflict" {
		t.Errorf("stale If-Match: code = %q, want conflict", code)
	}
	if !strings.Contains(rec.Body.String(), "changed since they were read") {
		t.Errorf("stale If-Match body = %s, want it to say the keys changed since they were read",
			truncate(rec.Body.String()))
	}
	// A rejected write stages no event — the same rule F-07's audit wrapper states for every write.
	if n := auditCount(t, st, "sessions.keys.authorized"); n != 0 {
		t.Errorf("audit rows after a rejected PUT = %d, want 0", n)
	}

	// `*` matches any current representation (§1.3), so it passes the precondition.
	rec = doBodyIfMatch(router, http.MethodPut, path, token, `{"publicKey":"`+newPublic+`"}`, `*`)
	if rec.Code != http.StatusOK {
		t.Fatalf(`PUT keys/authorized with If-Match "*" = %d, want 200: %s`, rec.Code, truncate(rec.Body.String()))
	}

	// The tag the GET itself attached passes, and does so after a successful write too: kube's fake
	// folds stringData on a real apiserver but keeps it separate here, so the fake's Data — and with
	// it the re-derived tag — still holds the original key. That is the fake's limitation the write
	// test above already documents; here it keeps the tag valid across both passes.
	rec = doBodyIfMatch(router, http.MethodPut, path, token, `{"publicKey":"`+newPublic+`"}`, tag)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT keys/authorized with the GET's own ETag = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if n := auditCount(t, st, "sessions.keys.authorized"); n != 2 {
		t.Errorf("audit rows after the two accepted writes = %d, want 2", n)
	}

	// And the header stays optional, exactly as it is on the config PUTs: an absent If-Match means no
	// precondition. TestSessionKeysAuthorizedRoute already PUTs without one throughout; this pins it
	// beside the arms that do send one.
	rec = doBody(router, http.MethodPut, path, token, `{"publicKey":"`+newPublic+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT keys/authorized with no If-Match = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestSessionHostKeyRegenerateRoute is POST …/keys/host:regenerate (§6.3, role A): the second
// confirmation-gated action, and the one whose remediation is a footgun — every client's known_hosts entry
// dies with the old key, which is why the response carries the ssh-keygen command the operator must run.
func TestSessionHostKeyRegenerateRoute(t *testing.T) {
	router, token, st := richFixture(t)

	// The 404 arm first, on a session with no host key: there is nothing to regenerate, so no plan either.
	bareRouter, bareToken := sessionRouter(t, store.NewMemory(), nil, stubPod("orca-ml-0", "busybox:1.37", nil))
	rec := doBody(bareRouter, http.MethodPost, "/api/v1/sessions/orca-ml-0/keys/host:regenerate", bareToken, `{}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST orca-ml-0/keys/host:regenerate = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if !strings.Contains(rec.Body.String(), "no secret named") {
		t.Errorf("regenerate with no host key body = %s, want it to name the missing secret", truncate(rec.Body.String()))
	}

	// §6.3 names this action as gated, so a bare POST is a 428 carrying the plan.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/keys/host:regenerate", token, `{}`)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("POST host:regenerate (no confirm) = %d, want 428: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "dry_run_required" {
		t.Errorf("bare host:regenerate: code = %q, want dry_run_required", code)
	}

	// The plan arm. The keypair is generated before the gate on purpose (the handler's comment says why: the
	// plan and the executed result then describe the same pair), so the dry-run's after fingerprint is a real
	// SHA256 and differs from the before one.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/keys/host:regenerate?dryRun=true", token, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST host:regenerate?dryRun=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the regenerate plan: %v (%s)", err, truncate(rec.Body.String()))
	}
	if plan.Action != "session.keys.host:regenerate" || !plan.DryRun {
		t.Errorf("regenerate plan = %+v, want a dry_run session.keys.host:regenerate", plan)
	}
	before := asString(plan.Before, "fingerprint")
	after := asString(plan.After, "fingerprint")
	if !strings.HasPrefix(before, "SHA256:") || !strings.HasPrefix(after, "SHA256:") {
		t.Errorf("regenerate fingerprints before/after = %q / %q, want both in SHA256:… form", before, after)
	}
	if before == after {
		t.Errorf("regenerate plan before and after fingerprints are both %q, want a new pair", before)
	}
	if asString(plan.Before, "secret") != hostKeySecretName || asString(plan.After, "secret") != hostKeySecretName {
		t.Errorf("regenerate plan secret = %q/%q, want %s on both sides",
			asString(plan.Before, "secret"), asString(plan.After, "secret"), hostKeySecretName)
	}
	if len(plan.SideEffects) != 3 || plan.SideEffects[2] != "every client's known_hosts entry is invalidated" {
		t.Errorf("regenerate sideEffects = %v, want the patch, the restart, and the known_hosts invalidation", plan.SideEffects)
	}
	if n := auditCount(t, st, "session.keys.host:regenerate"); n != 1 {
		t.Errorf("audit rows for session.keys.host:regenerate after a dry run = %d, want 1", n)
	}

	// The confirmed write, last because it deletes the pod. The assertion that matters is the one that ties the
	// response to the audit row: the fingerprint the caller was told about is the one stored, so a reveal of a
	// rotated host key cannot disagree with its own audit trail.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/keys/host:regenerate?confirm=true", token, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST host:regenerate?confirm=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var result dto.HostKeyRegenerateResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode the regenerate result: %v (%s)", err, truncate(rec.Body.String()))
	}
	if !result.Regenerated || !strings.HasPrefix(result.Fingerprint, "SHA256:") {
		t.Errorf("regenerate result = %+v, want regenerated true and a SHA256 fingerprint", result)
	}
	if !result.Restart.Performed {
		t.Error("regenerate restart.performed = false, want true — §6.3 always restarts the pod")
	}
	if want := "[10.42.7.11]:2222"; !strings.Contains(result.ClientAction, want) {
		t.Errorf("regenerate clientAction = %q, want it to name %s", result.ClientAction, want)
	}
	events := auditEvents(t, st, "sessions.keys.host:regenerate")
	if len(events) != 1 {
		t.Fatalf("audit rows for sessions.keys.host:regenerate = %d, want 1", len(events))
	}
	if got := asString(events[0].After, "fingerprint"); got != result.Fingerprint {
		t.Errorf("audit after.fingerprint = %q, want the fingerprint the response returned (%s)", got, result.Fingerprint)
	}
}

// TestSessionSecretRevealRoute is POST …/secrets/{key}:reveal (§12.3, admin): the one endpoint allowed to
// return a Secret value, gated on a reason (§12.2, min 8 chars) and answered with no ETag and no-store
// (§12.3's "never inside an ETag'd projection"). The two ways the {key} slot is addressed — a Secret name,
// which web/src/pages/Secrets.tsx sends, and a data key, which §12.2's example uses — both get an arm here.
func TestSessionSecretRevealRoute(t *testing.T) {
	router, token, st := richFixture(t)

	// §12.2's reason gate: too short and the value stays in the Secret.
	rec := doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/secrets/cmux-anthropic:reveal", token, `{"reason":"short"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reveal with a 5-char reason = %d, want 422: %s", rec.Code, truncate(rec.Body.String()))
	}
	if !strings.Contains(rec.Body.String(), "reason must be at least 8 characters") {
		t.Errorf("short-reason body = %s, want it to name §12.2's 8-character minimum", truncate(rec.Body.String()))
	}
	if n := auditCount(t, st, "sessions.secrets.reveal"); n != 0 {
		t.Errorf("audit rows after a rejected reveal = %d, want 0", n)
	}
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/secrets/cmux-anthropic:reveal", token, ``)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("reveal with an empty body = %d, want 400: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The Secret-name form. The response uppercases the data key on its way out (§12.2's "ANTHROPIC_API_KEY"
	// for a Secret whose key is anthropic_api_key), and the headers are the part a handler most easily gets
	// wrong: writeDTO would mint an ETag, which §12.3 forbids on a revealed value.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/secrets/cmux-anthropic:reveal", token, `{"reason":"rotating the key"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reveal cmux-anthropic = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("reveal Cache-Control = %q, want no-store (§12.3)", got)
	}
	if got := rec.Header().Get("ETag"); got != "" {
		t.Errorf("reveal ETag = %q, want none — §12.3 forbids a revealed value inside an ETag'd projection", got)
	}
	var revealed dto.SecretRevealResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &revealed); err != nil {
		t.Fatalf("decode the reveal body: %v (%s)", err, truncate(rec.Body.String()))
	}
	if !revealed.Revealed || revealed.Key != "ANTHROPIC_API_KEY" || revealed.Value != "sk-ant-fixture-value" {
		t.Errorf("reveal body = %+v, want revealed true, key ANTHROPIC_API_KEY, value sk-ant-fixture-value", revealed)
	}
	if revealed.RevealedAt == "" || revealed.ExpiresIn != revealWindow {
		t.Errorf("reveal revealedAt/expiresIn = %q/%q, want a timestamp and %s", revealed.RevealedAt, revealed.ExpiresIn, revealWindow)
	}
	events := auditEvents(t, st, "sessions.secrets.reveal")
	if len(events) != 1 {
		t.Fatalf("audit rows for sessions.secrets.reveal = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Session != fixtureSession || ev.Target != "ANTHROPIC_API_KEY" || ev.Result != "ok" {
		t.Errorf("reveal audit row = %+v, want session %s, target ANTHROPIC_API_KEY, result ok", ev, fixtureSession)
	}
	// §12.2's audit row records "actor, key name, reason — no value": the reason is present and the value is
	// not, which is the whole reason the route is audited rather than logged.
	if asString(ev.Extra, "reason") != "rotating the key" {
		t.Errorf("reveal audit extra.reason = %q, want the reason the caller sent", asString(ev.Extra, "reason"))
	}
	if strings.Contains(mustJSON(t, ev.Extra), "sk-ant-fixture-value") {
		t.Error("reveal audit row carries the secret value, which §12.2 forbids")
	}

	// The data-key form §12.2's example uses, on the same Secret: same value, same key name, and it is the
	// second lookup in revealSecret (a Secret name wins, a data key is the fallback).
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/secrets/anthropic_api_key:reveal", token, `{"reason":"verifying rotation"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reveal anthropic_api_key = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var byKey dto.SecretRevealResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &byKey); err != nil {
		t.Fatalf("decode the data-key reveal: %v (%s)", err, truncate(rec.Body.String()))
	}
	if byKey.Key != "ANTHROPIC_API_KEY" || byKey.Value != "sk-ant-fixture-value" {
		t.Errorf("data-key reveal = %+v, want ANTHROPIC_API_KEY / sk-ant-fixture-value", byKey)
	}

	// A key the session has no material for: the shared 404, naming the slot the caller addressed.
	rec = doBody(router, http.MethodPost, "/api/v1/sessions/cmux-dev-0/secrets/ghost:reveal", token, `{"reason":"checking a gap"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("reveal ghost = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if !strings.Contains(rec.Body.String(), "no secret named") {
		t.Errorf("reveal ghost body = %s, want it to name the missing secret", truncate(rec.Body.String()))
	}
}

// mustJSON renders a map as JSON for a containment check that must not pass by accident — the audit row's
// value-freedom assertion needs the whole map serialised, not one field.
func mustJSON(t *testing.T, m map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal %+v: %v", m, err)
	}
	return string(raw)
}

// ——— M8: the tenancy scope ———

// TestSessionTenancyScoping is WP101's pin. bob is the scoped subject: a row in the users table
// with one grant (cmux-u-bob) and a token whose subject authenticate carries that grant set; admin
// tester is the unscoped control. Three readings, one subject:
//
//   - the unfiltered list is the intersection of the pod set with the grant set. Every pod in the
//     cluster lives in ade-sandbox (the fixture's namespace) or staging; cmux-u-bob holds neither,
//     so bob's list is the empty intersection — the assertion that dies when the default
//     intersection is dropped, because then the list returns every namespace he can name.
//   - ?namespace= scopes the list to exactly one of his grants, and a value outside the set —
//     ade-sandbox included — answers 403 with code "forbidden".
//   - by id, a pod outside the set answers 404, not 403: cmux-dev-0 exists in the cache and in
//     the fixture's namespace; bob simply may not see it. (The enumeration-oracle ruling: the
//     {id} route may only ever say "no such session".)
//
// Then the grants route drives the scoping: an admin grants bob ade-sandbox, and bob's world
// changes on his very next request — grants resolve per request, with no cache to invalidate.
func TestSessionTenancyScoping(t *testing.T) {
	st := store.NewMemory()
	dev := stubPod("cmux-dev-0", fixtureImage, labelled("cmux-dev"))
	web := stubPod("cmux-web-1", "registry.local/cmux-web:1.4.0", labelled("cmux-web"))
	// The foreign-namespace pod. The fake clientset's watch never re-Replaces the informer after
	// Start, so it goes straight into the indexer — the one door an object added post-sync has.
	// It keeps the by-id 404 honest: GetPod finds it, and the scope check is what turns it away.
	foreign := stubPod("cmux-foreign-0", fixtureImage, func(p *corev1.Pod) {
		p.Namespace = "staging"
		p.Labels = map[string]string{"app.kubernetes.io/name": "cmux-dev"}
	})
	router, adminToken := sessionRouter(t, st, nil, dev, web)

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
	bobToken := "cmxweb_bob"
	if err := router.deps.Kube.Informers().Pods.Informer().GetIndexer().Add(foreign); err != nil {
		t.Fatalf("index the foreign-namespace pod: %v", err)
	}

	// The unfiltered list: the empty intersection.
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions", bobToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("bob's list = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var list dto.SessionList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode bob's list: %v", err)
	}
	if list.TotalCount != 0 || len(list.Items) != 0 {
		t.Errorf("bob's unfiltered list = %+v, want the empty intersection", list)
	}

	// ?namespace= naming one of his grants: 200, and still empty — scoping holds.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions?namespace=cmux-u-bob", bobToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("bob's list ?namespace=cmux-u-bob = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	list = dto.SessionList{}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode the scoped list: %v", err)
	}
	if list.TotalCount != 0 || len(list.Items) != 0 {
		t.Errorf("bob's list ?namespace=cmux-u-bob = %+v, want the empty namespace", list)
	}

	// ?namespace= outside the set: the 403 the parameter ruling fixes.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions?namespace=ade-sandbox", bobToken)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bob's list ?namespace=ade-sandbox = %d, want 403: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "forbidden" {
		t.Errorf("403 code = %q, want forbidden", code)
	}

	// By id: both existing pods — the fixture's and the foreign one — answer 404 to bob.
	for _, id := range []string{"cmux-dev-0", "cmux-foreign-0"} {
		rec = doRequest(router, http.MethodGet, "/api/v1/sessions/"+id, bobToken)
		if rec.Code != http.StatusNotFound {
			t.Errorf("bob GET sessions/%s = %d, want 404: %s", id, rec.Code, truncate(rec.Body.String()))
		}
	}

	// The admin control: never scoped. The full list, and the Namespace field says where each pod
	// lives — the same field the member's scoping reads.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions", adminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin's list = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	list = dto.SessionList{}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode the admin's list: %v", err)
	}
	if list.TotalCount != 2 || len(list.Items) != 2 {
		t.Fatalf("admin's list = %+v, want the two fixture pods", list)
	}
	for _, s := range list.Items {
		if s.Namespace != kube.DefaultNamespace {
			t.Errorf("session %s namespace = %q, want %q", s.ID, s.Namespace, kube.DefaultNamespace)
		}
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0", adminToken)
	if rec.Code != http.StatusOK {
		t.Errorf("admin GET sessions/cmux-dev-0 = %d, want 200", rec.Code)
	}

	// Phase 2: the grants route grants bob ade-sandbox. From his next request onward the grant
	// set — and with it every scoping reading above — has moved.
	rec = doBody(router, http.MethodPost, "/api/v1/users/bob/namespaces", adminToken, `{"namespace":"ade-sandbox"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("grant bob ade-sandbox = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var granted dto.NamespaceGrant
	if err := json.Unmarshal(rec.Body.Bytes(), &granted); err != nil {
		t.Fatalf("decode the grant: %v", err)
	}
	if granted.Namespace != "ade-sandbox" || granted.Sub != "bob" || granted.GrantedAt == "" {
		t.Errorf("the grant = %+v, want ade-sandbox/bob with a store-stamped GrantedAt", granted)
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions", bobToken)
	list = dto.SessionList{}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode bob's list after the grant: %v", err)
	}
	if list.TotalCount != 2 || len(list.Items) != 2 {
		t.Errorf("bob's list after the grant = %+v, want both fixture pods", list)
	}
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/cmux-dev-0", bobToken)
	if rec.Code != http.StatusOK {
		t.Errorf("bob GET sessions/cmux-dev-0 after the grant = %d, want 200", rec.Code)
	}
	// And the 403 is now a 200: the namespace he was turned away from is his.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions?namespace=ade-sandbox", bobToken)
	if rec.Code != http.StatusOK {
		t.Errorf("bob ?namespace=ade-sandbox after the grant = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestSessionNamespaceFilterOnTheAdminIsAPlainFilter is WP101's review finding D: `?namespace=`
// was documented at api.md §4.1 from WP101 but sat only inside handleSessions' `if scope != nil`
// branch — and sessionScope answers nil for admins — so an admin asking ?namespace=anything got
// the whole cache, the filter skipped entirely. The parameter was also missing from openapi.yaml's
// listSessions list until the review's D added it.
//
// The ruling the test pins: the parameter reads the same for both populations — "exactly this
// namespace, and only this namespace" — while the 403 rule stays the member's. The admin's list
// narrows; a value no pod lives in answers an empty 200 rather than a denial, because a denial
// exists to protect a grant set an admin does not have.
//
// Why the test cannot assert on a second namespace's pods: the kube cache is single-namespace by
// design (client.go's package comment: one factory scoped to cfg.Namespace, LIST + WATCH of that
// one namespace), and ListPods reads a namespace-scoped lister. A staging pod handed to the fake
// clientset never survives the scoped LIST, and one added straight to the indexer — the door
// TestSessionTenancyScoping uses, where only the by-id GetPod has to resolve — is dropped by the
// lister's namespace filter. So the narrowing shows itself through the namespace with no pods in
// it: pre-fix that value answers the full list, post-fix the empty one.
func TestSessionNamespaceFilterOnTheAdminIsAPlainFilter(t *testing.T) {
	st := store.NewMemory()
	dev := stubPod("cmux-dev-0", fixtureImage, labelled("cmux-dev"))
	web := stubPod("cmux-web-1", "registry.local/cmux-web:1.4.0", labelled("cmux-web"))
	router, adminToken := sessionRouter(t, st, nil, dev, web)

	adminList := func(t *testing.T, url string) dto.SessionList {
		t.Helper()
		rec := doRequest(router, http.MethodGet, url, adminToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("admin list %s = %d, want 200: %s", url, rec.Code, truncate(rec.Body.String()))
		}
		var list dto.SessionList
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
		return list
	}

	// A value no pod lives in: an empty 200, not a 403 — the denial protects a grant set the
	// admin does not have. This is the assertion that dies on the regression: pre-fix the admin
	// never enters the scope branch, the filter never runs, and the full cache answers.
	list := adminList(t, "/api/v1/sessions?namespace=no-such-namespace")
	if list.TotalCount != 0 || len(list.Items) != 0 {
		t.Errorf("admin ?namespace=no-such-namespace = %+v, want the empty list", list)
	}

	// The fixture's namespace: both of them, and only those. The named filter passes the cache
	// through untouched when the value names it — no 403 (the member's rule), no narrowing.
	list = adminList(t, "/api/v1/sessions?namespace="+kube.DefaultNamespace)
	if list.TotalCount != 2 || len(list.Items) != 2 {
		t.Errorf("admin ?namespace=%s = %+v, want the two fixture pods", kube.DefaultNamespace, list)
	} else if list.Items[0].ID != "cmux-dev-0" || list.Items[1].ID != "cmux-web-1" {
		t.Errorf("the named-namespace list = %s/%s, want the two fixture pods in name order",
			list.Items[0].ID, list.Items[1].ID)
	}
}

// TestSessionResolvesStatefulSetName pins F109: the {id} a session route addresses may be the
// StatefulSet's name, not only the pod's. POST /api/v1/sessions/{id} provisions the *set* —
// `cmux-wp108-1` — and Kubernetes materialises it as the pod `cmux-wp108-1-0`, so before F109 the
// API accepted a machine's name to create it and answered 404 for that same name to read it. The
// wizard's own success path navigated to the name it had just posted and rendered an ErrorPanel.
//
// Three arms, and the third is the one that matters as much as the first:
//
//  1. the set's name resolves to its pod, and the body is the pod's — id `cmux-wp108-1-0`;
//  2. a pod's own name still resolves by exact match, so nothing that worked before changed;
//  3. the by-id 404 ruling is untouched — a scoped member is answered 404 for the set's name and
//     404 for the pod's, identically. Drop the scope check from sessionPod's resolved path and
//     this is the arm that answers 200 instead, which is the enumeration oracle the ruling exists
//     to prevent: the set's name would confirm a machine the caller cannot see.
func TestSessionResolvesStatefulSetName(t *testing.T) {
	// The machine the wizard provisions: a set named `cmux-wp108-1` materialised as its
	// ordinal-0 pod carrying the controller ownerReference. It sits in the managed namespace —
	// kube.GetPod reads the pod index per managed namespace, so a pod anywhere else is invisible
	// to the spine before it is ever scoped.
	machine := wsPod("cmux-wp108-1-0")
	machine.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "apps/v1", Kind: "StatefulSet", Name: "cmux-wp108-1", Controller: boolPtr(true),
	}}
	f := newProvisionFixture(t, auth.RoleAdmin, machine)

	// (1) The set's name resolves. This is the leg the wizard's landing page reads.
	rec := doRequest(f.router, http.MethodGet, "/api/v1/sessions/cmux-wp108-1", f.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/cmux-wp108-1 = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.SessionDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the session detail: %v (%s)", err, truncate(rec.Body.String()))
	}
	if body.ID != "cmux-wp108-1-0" {
		t.Errorf("id = %q, want the pod the set materialised (cmux-wp108-1-0)", body.ID)
	}
	if body.Namespace != kube.DefaultNamespace {
		t.Errorf("namespace = %q, want %s", body.Namespace, kube.DefaultNamespace)
	}

	// (2) The pod's own name — the spelling api.md's examples use — is unchanged.
	rec = doRequest(f.router, http.MethodGet, "/api/v1/sessions/cmux-wp108-1-0", f.token)
	if rec.Code != http.StatusOK {
		t.Errorf("GET sessions/cmux-wp108-1-0 = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}

	// A set whose pod is absent still answers 404, naming the id the caller asked for — the
	// fallback must not turn "no such machine" into "no such pod under a different name".
	rec = doRequest(f.router, http.MethodGet, "/api/v1/sessions/cmux-absent", f.token)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET sessions/cmux-absent = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("code = %q, want not_found", code)
	}
	// …and the 404 says `cmux-absent`, not the `cmux-absent-0` the spine looked up on the way
	// there: an error that echoes an id the caller never typed is how a lookup becomes a leak.
	if _, msg := provisionError(t, rec); msg != `no session named "cmux-absent"` {
		t.Errorf("message = %q, want it to name the id the caller asked for", msg)
	}

	// (3) The scoped member: the machine lives in the managed namespace, the member holds only
	// their own. Both spellings answer 404 with one identical message — the set's name must not
	// become a way to confirm that `cmux-wp108-1` exists somewhere. Its own fixture, because
	// sessionScope never scopes an admin (sessions.go:66) and the admin above is therefore
	// unscoped by construction.
	member := newProvisionFixture(t, auth.RoleMember, machine)
	seedProvisionGrants(t, member.store, "tester", "cmux-u-tester")
	scoped := doRequest(member.router, http.MethodGet, "/api/v1/sessions/cmux-wp108-1", member.token)
	byPod := doRequest(member.router, http.MethodGet, "/api/v1/sessions/cmux-wp108-1-0", member.token)
	for _, arm := range []struct {
		label string
		rec   *httptest.ResponseRecorder
	}{{"by the set's name", scoped}, {"by the pod's name", byPod}} {
		if arm.rec.Code != http.StatusNotFound {
			t.Errorf("scoped member, %s = %d, want 404: %s", arm.label, arm.rec.Code, truncate(arm.rec.Body.String()))
			continue
		}
		if code := errorCode(t, arm.rec); code != "not_found" {
			t.Errorf("scoped member, %s: code = %q, want not_found", arm.label, code)
		}
	}
	// One shape of answer for both spellings, and each names the id the caller typed — the
	// fallback resolves the machine, it does not rewrite the caller's own words back at them.
	for _, arm := range []struct {
		label, id string
		rec       *httptest.ResponseRecorder
	}{{"by the set's name", "cmux-wp108-1", scoped}, {"by the pod's name", "cmux-wp108-1-0", byPod}} {
		if _, msg := provisionError(t, arm.rec); msg != fmt.Sprintf("no session named %q", arm.id) {
			t.Errorf("scoped member, %s: message = %q, want it to name %q", arm.label, msg, arm.id)
		}
	}
}
