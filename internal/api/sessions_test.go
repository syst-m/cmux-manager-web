package api

// sessions_test.go — the runtime discriminator, WP21 finding 1, narrowed by WP26.
//
// docs/data-flow.md's projection table names the inputs it reads: "pod label
// app.kubernetes.io/name + container image". docs/deployment.md §6.1 fixes the manager's own label
// value (cmux-manager-web), and internal/kube/cache_test.go pins the substring trap from the other
// side: "a discriminator written as a substring test for `cmux` classifies the manager itself as a
// session".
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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
