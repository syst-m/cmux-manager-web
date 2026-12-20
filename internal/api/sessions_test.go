package api

// sessions_test.go — the runtime discriminator, WP21 finding 1.
//
// docs/data-flow.md's projection table names the inputs it reads: "pod label
// app.kubernetes.io/name + container image". docs/deployment.md §6.1 fixes what that label can
// hold — the session pods are cmux-dev and orca-dev, and the manager's own pods in the same
// namespace are cmux-manager-web — and internal/kube/cache_test.go pins the same vocabulary from
// the other side, naming the bug this file exists to keep fixed: "a discriminator written as a
// substring test for `cmux` classifies the manager itself as a session".
//
// podRuntime now matches the label exactly against that documented vocabulary and consults the
// container image only for pods that carry no name label at all, which is the order data-flow.md
// describes and the only order that cannot mistake the manager for a machine.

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
		{"the manager's own pod", stubPod("cmux-manager-web-abc", "registry.local/cmux-manager-web:v0.1.0", labelled("cmux-manager-web")), ""},
		{"a labelled pod that is not a session", stubPod("devbox-0", "devbox:1", labelled("devbox")), ""},
		{"the bare cmux name", stubPod("cmux-0", "registry.local/cmux:1.4.0", labelled("cmux")), "cmux"},
		{"the bare orca name", stubPod("orca-0", "registry.local/orca:2.0", labelled("orca")), "orca"},
		{"no label, image names cmux", stubPod("legacy-0", "registry.local/cmux:1.4.0", nil), "cmux"},
		{"no label, image names orca", stubPod("legacy-1", "orca-agent:3.1", nil), "orca"},
		{"no label, no image", stubPod("legacy-2", "", nil), ""},
		{"no label, image names neither", stubPod("legacy-3", "busybox:latest", nil), ""},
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
