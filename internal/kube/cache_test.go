package kube

// cache_test.go — the read surface: the six list/get pairs (Secrets has no list — GetSecret answers
// the three Role-granted names from their scoped informers and every other name from a by-name
// GET), the ordering that makes their JSON byte-stable, the namespace the
// whole set is scoped to, the label set that says which of the namespace's objects are cmux/orca
// machines, the pod-event field filter, and the two sentinel errors the handlers map to 404.
//
// The ordering and the scoping are not cosmetics. sortList is the precondition for the stable ETag in
// api.md §1.5 — a list whose order came back off the watch would change the hash on every read and
// defeat If-None-Match. The namespace is data-flow.md §2's "hard edge, not a config nicety": the
// ServiceAccount is namespace-scoped, so a cluster-scoped factory gets Forbidden and the pod sits at
// /readyz 503 forever.

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// objects widens a typed list into the interface sortList sorts, so one table can assert the ordering
// of all six list methods.
func objects[T metav1.Object](items []T) []metav1.Object {
	out := make([]metav1.Object, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out
}

// listCase is one resource type: what the fake holds, and the list method under test.
type listCase struct {
	resource string
	seed     []runtime.Object
	list     func(*Client) ([]metav1.Object, error)
}

// TestListIsSortedByNameAndStaysThatWay is the ETag precondition: the same two reads, twice, must
// return the same order. The fake is seeded in deliberately scattered order, so an implementation
// that returned the watch's order would fail here.
func TestListIsSortedByNameAndStaysThatWay(t *testing.T) {
	ns := DefaultNamespace
	cases := []listCase{
		{
			resource: "pods",
			seed: []runtime.Object{
				podWith(ns, "zeta", nil), podWith(ns, "alpha", nil), podWith(ns, "mid", nil),
			},
			list: func(c *Client) ([]metav1.Object, error) { return objects(c.mustListPods(t)), nil },
		},
		{
			resource: "services",
			seed: []runtime.Object{
				svcWith(ns, "zeta"), svcWith(ns, "alpha"), svcWith(ns, "mid"),
			},
			list: func(c *Client) ([]metav1.Object, error) {
				objs, err := c.ListServices()
				return objects(objs), err
			},
		},
		{
			resource: "configmaps",
			seed: []runtime.Object{
				cmWith(ns, "zeta"), cmWith(ns, "alpha"), cmWith(ns, "mid"),
			},
			list: func(c *Client) ([]metav1.Object, error) {
				objs, err := c.ListConfigMaps()
				return objects(objs), err
			},
		},
		{
			resource: "persistentvolumeclaims",
			seed: []runtime.Object{
				pvcWith(ns, "zeta"), pvcWith(ns, "alpha"), pvcWith(ns, "mid"),
			},
			list: func(c *Client) ([]metav1.Object, error) {
				objs, err := c.ListPersistentVolumeClaims()
				return objects(objs), err
			},
		},
		{
			resource: "statefulsets",
			seed: []runtime.Object{
				stsWith(ns, "zeta"), stsWith(ns, "alpha"), stsWith(ns, "mid"),
			},
			list: func(c *Client) ([]metav1.Object, error) {
				objs, err := c.ListStatefulSets()
				return objects(objs), err
			},
		},
		{
			resource: "events",
			seed: []runtime.Object{
				eventWith(ns, "zeta", "sess-one", time.Now()),
				eventWith(ns, "alpha", "sess-one", time.Now()),
				eventWith(ns, "mid", "sess-one", time.Now()),
			},
			list: func(c *Client) ([]metav1.Object, error) { return objects(c.mustListEvents(t)), nil },
		},
	}

	for _, tc := range cases {
		t.Run(tc.resource, func(t *testing.T) {
			client, _ := startedTestClient(t, Config{}, tc.seed...)

			want := []string{}
			for _, obj := range tc.seed {
				want = append(want, obj.(metav1.Object).GetName())
			}
			sort.Strings(want)

			first, err := tc.list(client)
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if got := objectNames(first); !equal(got, want) {
				t.Errorf("list order = %v, want the name-sorted %v — an unsorted list gives every read "+
					"a different ETag", got, want)
			}

			second, err := tc.list(client)
			if err != nil {
				t.Fatalf("list again: %v", err)
			}
			if got := objectNames(second); !equal(got, want) {
				t.Errorf("the second read returned %v, want the same %v — the ordering is not stable",
					got, want)
			}
		})
	}
}

// TestTheCacheIsScopedToOneNamespace is the hard edge — in the degenerate configuration the set
// still has: with Namespaces unset, the set is [DefaultNamespace] (Normalize's default) and an
// object of the same type in another namespace — even one with a colliding name — never enters
// the Indexer. This is the pre-WP104 shape and the rollback shape; the test below is the set
// doing its M9 job.
func TestTheCacheIsScopedToOneNamespace(t *testing.T) {
	client, _ := startedTestClient(t, Config{},
		podWith(DefaultNamespace, "sess-one", nil),
		podWith("kube-system", "sess-one", nil),
		podWith("kube-system", "coredns", nil),
		svcWith(DefaultNamespace, "cmux-manager-web"),
		svcWith("kube-system", "cmux-manager-web"),
	)

	pods, err := client.ListPods()
	if err != nil {
		t.Fatalf("ListPods: %v", err)
	}
	if got := objectNamesAll(pods); !equal(got, []string{"sess-one"}) {
		t.Errorf("ListPods returned %v, want only the managed namespace's pods — a cluster-scoped "+
			"factory would have listed all three and, with a namespace-scoped ServiceAccount, been "+
			"Forbidden", got)
	}
	services, err := client.ListServices()
	if err != nil {
		t.Fatalf("ListServices: %v", err)
	}
	if got := objectNamesAll(services); !equal(got, []string{"cmux-manager-web"}) {
		t.Errorf("ListServices returned %v, want the managed namespace's only", got)
	}

	// The collision case: a same-named object in the other namespace is invisible under either name.
	if _, err := client.GetPod("coredns"); !IsNotFound(err) {
		t.Errorf("GetPod(\"coredns\") = %v, want a miss — another namespace's pod is not in the cache",
			err)
	}
	got, err := client.GetPod("sess-one")
	if err != nil {
		t.Fatalf("GetPod: %v", err)
	}
	if got.Namespace != DefaultNamespace {
		t.Errorf("GetPod(\"sess-one\") resolved to namespace %q, want %q — the colliding object in "+
			"kube-system shadowed the managed one", got.Namespace, DefaultNamespace)
	}
}

// TestTheCacheSpansTheNamespacesSet is M9's read-path case: with the managed set holding two
// namespaces, every lister resolves per namespace and the public reads sweep both. The second
// namespace's objects enter the list — sorted with the namespace key first — a name collision
// resolves to the manager's own namespace (Normalize prepends it), and a namespace *outside* the
// set stays invisible.
//
// This is also the mutation's gate: restore `.Pods(c.cfg.Namespace)` inside the lister accessors
// and the second namespace's pods silently stop entering the list, because the pinned lister reads
// one namespace's Indexer for every sweep.
func TestTheCacheSpansTheNamespacesSet(t *testing.T) {
	two := testSecondNamespace
	client, _ := startedTestClient(t, Config{
		Namespace:  DefaultNamespace,
		Namespaces: []string{DefaultNamespace, two},
	},
		podWith(DefaultNamespace, "sess-one", nil),
		podWith(two, "sess-two", nil),
		podWith(two, "sess-one", nil), // the collision: same name, other namespace
		svcWith(DefaultNamespace, "cmux-manager-web"),
		svcWith(two, "orca-dev"),
		stsWith(two, "cmux-dev"),
		podWith("kube-system", "coredns", nil), // outside the set entirely
	)

	pods, err := client.ListPods()
	if err != nil {
		t.Fatalf("ListPods: %v", err)
	}
	got := []string{}
	for _, pod := range pods {
		got = append(got, pod.Namespace+"/"+pod.Name)
	}
	want := []string{DefaultNamespace + "/sess-one", two + "/sess-one", two + "/sess-two"}
	if !equal(got, want) {
		t.Errorf("ListPods across [%s %s] = %v, want %v — the second namespace's pods must enter "+
			"the list, namespace key first", DefaultNamespace, two, got, want)
	}

	// The collision resolves deterministically: the manager's own namespace is first in the set.
	collided, err := client.GetPod("sess-one")
	if err != nil {
		t.Fatalf("GetPod(\"sess-one\"): %v", err)
	}
	if collided.Namespace != DefaultNamespace {
		t.Errorf("GetPod(\"sess-one\") resolved to namespace %q, want %q — the collision resolved "+
			"the wrong way round", collided.Namespace, DefaultNamespace)
	}
	other, err := client.GetPod("sess-two")
	if err != nil {
		t.Fatalf("GetPod(\"sess-two\"): %v", err)
	}
	if other.Namespace != two {
		t.Errorf("GetPod(\"sess-two\") resolved to namespace %q, want %q", other.Namespace, two)
	}

	// A namespace the set does not name is not watched: no informer holds it, so it misses.
	if _, err := client.GetPod("coredns"); !IsNotFound(err) {
		t.Errorf("GetPod(\"coredns\") = %v, want a miss — kube-system is outside the managed set", err)
	}

	// The other listers sweep the set the same way.
	services, err := client.ListServices()
	if err != nil {
		t.Fatalf("ListServices: %v", err)
	}
	if svc := services[len(services)-1]; svc.Namespace != two || svc.Name != "orca-dev" {
		t.Errorf("the second namespace's service did not enter the list: %v", objectNamesAll(services))
	}
	sts, err := client.ListStatefulSets()
	if err != nil {
		t.Fatalf("ListStatefulSets: %v", err)
	}
	if len(sts) != 1 || sts[0].Namespace != two || sts[0].Name != "cmux-dev" {
		t.Errorf("ListStatefulSets = %v, want the one in %s", objectNamesAll(sts), two)
	}
}

// TestHouseLabelsSayWhichObjectsAreMachines is the docs/deployment.md §6.1 contract read through the
// cache. The list methods apply labels.Everything() — the cache holds the whole namespace — so the
// label set is what the API layer reads to decide an object is a cmux or orca session, and the
// namespace also contains the manager's own objects.
//
// The last assertion is the one worth its keep: the manager's own pods carry
// app.kubernetes.io/name: cmux-manager-web, so a discriminator written as a substring test for
// "cmux" classifies the manager itself as a session. The `byNaiveSubstring` loop below is that
// substring test, kept here as the thing internal/api's podRuntime used to be before WP21 replaced
// it with an exact lookup over api.labelRuntime; the manifest in §6.1 still supplies the label that
// trips it, so the trap has to stay demonstrated somewhere.
func TestHouseLabelsSayWhichObjectsAreMachines(t *testing.T) {
	ns := DefaultNamespace
	client, _ := startedTestClient(t, Config{},
		podWith(ns, "cmux-dev-0", houseLabels("cmux-dev", "session")),
		podWith(ns, "orca-dev-0", houseLabels("orca-dev", "session")),
		podWith(ns, "cmux-manager-web-abc", houseLabels("cmux-manager-web", "web")),
		podWith(ns, "cmux-manager-web-xyz", houseLabels("cmux-manager-web", "metrics")),
		podWith(ns, "unlabelled", nil),
	)

	all, err := client.ListPods()
	if err != nil {
		t.Fatalf("ListPods: %v", err)
	}
	if got := objectNamesAll(all); !equal(got, []string{
		"cmux-dev-0", "cmux-manager-web-abc", "cmux-manager-web-xyz", "orca-dev-0", "unlabelled",
	}) {
		t.Fatalf("the cache holds %v, want all five — the list methods filter on the namespace only", got)
	}

	sessions, err := labels.Parse("app.kubernetes.io/name in (cmux-dev,orca-dev)")
	if err != nil {
		t.Fatalf("parse the session selector: %v", err)
	}
	one := labels.SelectorFromSet(map[string]string{"app.kubernetes.io/name": "cmux-dev"})

	byRuntime := map[string][]string{"cmux": {}, "orca": {}}
	byNaiveSubstring := []string{}
	unlabelled := 0
	for _, pod := range all {
		switch {
		case one.Matches(labels.Set(pod.Labels)):
			byRuntime["cmux"] = append(byRuntime["cmux"], pod.Name)
		case sessions.Matches(labels.Set(pod.Labels)):
			byRuntime["orca"] = append(byRuntime["orca"], pod.Name)
		case len(pod.Labels) == 0:
			unlabelled++
		}
		if containsSub(pod.Labels["app.kubernetes.io/name"], "cmux") {
			byNaiveSubstring = append(byNaiveSubstring, pod.Name)
		}
	}

	if got := byRuntime["cmux"]; !equal(got, []string{"cmux-dev-0"}) {
		t.Errorf("app.kubernetes.io/name=cmux-dev selects %v, want exactly the cmux session pod", got)
	}
	if got := byRuntime["orca"]; !equal(got, []string{"orca-dev-0"}) {
		t.Errorf("app.kubernetes.io/name=orca-dev selects %v, want exactly the orca session pod", got)
	}
	if unlabelled != 1 {
		t.Errorf("%d of the five pods carry no labels at all, want 1 — the fixture drifted", unlabelled)
	}
	// The manager's own two pods are in the cache and are not machines, which is what the selector
	// above excludes and the naive test below cannot.
	if len(byNaiveSubstring) != 3 {
		t.Errorf(`a substring test for "cmux" over app.kubernetes.io/name matches %v, want the three `+
			"objects whose name contains it — the session plus the manager's own web and metrics pods",
			byNaiveSubstring)
	}
}

// TestGetAccessorsFindAndMiss is the other half of the read surface: each Get finds its object and
// answers a miss with the sentinel IsNotFound recognises.
//
// The secrets row reaches the API rather than an Indexer — GetSecret is a by-name clientset GET
// (WP32) — and the fake answers it the same way, which is why this table still covers it and why this
// table alone would not have caught a GetSecret that silently read a cache. TestGetSecretReadsTheAPI
// below is the test that can.
func TestGetAccessorsFindAndMiss(t *testing.T) {
	ns := DefaultNamespace
	client, _ := startedTestClient(t, Config{},
		podWith(ns, "sess-one", nil),
		svcWith(ns, "cmux-manager-web"),
		cmWith(ns, "ade-agent-env"),
		secretWith(ns, "ade-agent-env"),
		pvcWith(ns, "home-sess-one"),
		stsWith(ns, "cmux-dev"),
		eventWith(ns, "ev-one", "sess-one", time.Now()),
	)

	hits := []struct {
		resource string
		name     string
		get      func(*Client) (metav1.Object, error)
	}{
		{"pods", "sess-one", func(c *Client) (metav1.Object, error) { return c.GetPod("sess-one") }},
		{"services", "cmux-manager-web", func(c *Client) (metav1.Object, error) {
			return c.GetService("cmux-manager-web")
		}},
		{"configmaps", "ade-agent-env", func(c *Client) (metav1.Object, error) {
			return c.GetConfigMap("ade-agent-env")
		}},
		{"secrets", "ade-agent-env", func(c *Client) (metav1.Object, error) {
			return c.GetSecret(t.Context(), "ade-agent-env")
		}},
		{"persistentvolumeclaims", "home-sess-one", func(c *Client) (metav1.Object, error) {
			return c.GetPersistentVolumeClaim("home-sess-one")
		}},
		{"statefulsets", "cmux-dev", func(c *Client) (metav1.Object, error) {
			return c.GetStatefulSet("cmux-dev")
		}},
		// Events is the one type the list/get set covers on the list side only — there is no
		// GetEvent accessor — so its two rows go through the lister the other accessors are built
		// from, which is the same Indexer read.
		{"events", "ev-one", func(c *Client) (metav1.Object, error) { return c.events(c.cfg.Namespace).Get("ev-one") }},
	}

	misses := []struct {
		resource string
		get      func(*Client) error
	}{
		{"pods", func(c *Client) error { _, err := c.GetPod("nope"); return err }},
		{"services", func(c *Client) error { _, err := c.GetService("nope"); return err }},
		{"configmaps", func(c *Client) error { _, err := c.GetConfigMap("nope"); return err }},
		{"secrets", func(c *Client) error { _, err := c.GetSecret(t.Context(), "nope"); return err }},
		{"persistentvolumeclaims", func(c *Client) error {
			_, err := c.GetPersistentVolumeClaim("nope")
			return err
		}},
		{"statefulsets", func(c *Client) error { _, err := c.GetStatefulSet("nope"); return err }},
		{"events", func(c *Client) error { _, err := c.events(c.cfg.Namespace).Get("nope"); return err }},
	}

	for _, tc := range hits {
		obj, err := tc.get(client)
		if err != nil {
			t.Errorf("%s get %q: %v", tc.resource, tc.name, err)
			continue
		}
		if obj.GetName() != tc.name {
			t.Errorf("%s get returned %q, want %q", tc.resource, obj.GetName(), tc.name)
		}
	}
	for _, tc := range misses {
		if err := tc.get(client); !IsNotFound(err) {
			t.Errorf("%s get of an absent object: err = %v, want one IsNotFound recognises",
				tc.resource, err)
		}
	}
}

// TestGetSecretIsServedFromTheScopedInformersOnceSynced pins the read F37 was about: the one read in
// this file that was not an Indexer read, which WP74 turned into a watch for the three names the
// Role grants.
//
// A fake clientset answers a GET the same way whether or not an informer backs the client, so the
// obvious test — seed a Secret, assert GetSecret returns it — passes under every implementation and
// proves nothing. The sub-tests instead observe what the implementations disagree about: the fake
// records what the client actually put on the wire, and a read served by a lister records no action
// at all, even though both answers return the value.
//
//   - on an unstarted client, no informer has ever LISTed and every Indexer is empty, so GetSecret
//     must fall through to the by-name GET — the pre-WP74 path, kept for cmd/cmxweb's startup read
//     and for any name outside watchedSecretNames;
//   - on a started and synced one, a watched name records no GET and still answers with the value —
//     the hit path F37's count is about;
//   - an unwatched name on the same started client still records exactly one GET — the fix must not
//     silently 404 a Secret the three informers do not hold;
//   - a write through the fake reaches the lister by watch: the value changes with no GET behind it —
//     the freshness cache.go's docblock claims ("as of the last watch event"), and the ruling on the
//     audited :reveal read.
func TestGetSecretIsServedFromTheScopedInformersOnceSynced(t *testing.T) {
	const (
		ns    = DefaultNamespace
		name  = "cmux-manager-web-auth"
		value = "s3cr3t\n"
	)
	// Every sub-test that starts the client seeds the whole watched set, because the sync wait
	// below reads each name; cmux-anthropic rides along as the unwatched fixture.
	fixtures := []runtime.Object{
		secretWithData(ns, name, value),
		secretWithData(ns, "cmux-ssh-key", "ssh-fixture\n"),
		secretWithData(ns, "cmux-ssh-host-key", "host-fixture\n"),
		secretWithData(ns, "cmux-anthropic", "sk-fixture\n"),
	}

	t.Run("before the informers ever ran", func(t *testing.T) {
		// newTestClient does not Start: every informer is wired and none has LISTed, so the caches are
		// empty and only the call that goes to the API can find this Secret.
		client := newTestClient(t, Config{}, secretWithData(ns, name, value))

		secret, err := client.GetSecret(t.Context(), name)
		if err != nil {
			t.Fatalf("GetSecret on an unstarted client: %v — a GetSecret that reads only the cache "+
				"misses here, because the informer has never run", err)
		}
		assertSecretValue(t, secret, name, value)
	})

	t.Run("a watched name records no GET once its informer syncs", func(t *testing.T) {
		client, cs := startedTestClient(t, Config{}, fixtures...)
		waitScopedSecretsSync(t, client, cs)

		// Drop the wait's noise: from here on the only actions the fake records are the ones
		// GetSecret itself put on the wire.
		cs.ClearActions()

		secret, err := client.GetSecret(t.Context(), name)
		if err != nil {
			t.Fatalf("GetSecret on a started client: %v", err)
		}
		assertSecretValue(t, secret, name, value)

		if gets := secretGetNames(cs); len(gets) != 0 {
			t.Errorf("GetSecret of a watched name left %v of `get` actions on secrets, want none — "+
				"a hit on the scoped informer records nothing at all; a GET here means the watch "+
				"is never consulted and F37's count is unfixed", gets)
		}
	})

	t.Run("a name outside the watched set still falls through to the GET", func(t *testing.T) {
		client, cs := startedTestClient(t, Config{}, fixtures...)
		waitScopedSecretsSync(t, client, cs)
		cs.ClearActions()

		secret, err := client.GetSecret(t.Context(), "cmux-anthropic")
		if err != nil {
			t.Fatalf("GetSecret of an unwatched name: %v", err)
		}
		assertSecretValue(t, secret, "cmux-anthropic", "sk-fixture\n")

		if got := strings.Join(secretGetNames(cs), ","); got != "cmux-anthropic" {
			t.Errorf("GetSecret of %q left %q of `get` actions on secrets, want exactly one named "+
				"\"cmux-anthropic\" — a Secret outside the watched set must still answer, from the "+
				"by-name GET the Role grants", "cmux-anthropic", got)
		}
	})

	t.Run("a write through the API reaches the lister by watch, with no GET behind it", func(t *testing.T) {
		client, cs := startedTestClient(t, Config{}, fixtures...)
		waitScopedSecretsSync(t, client, cs)

		updated, err := cs.CoreV1().Secrets(ns).Get(t.Context(), "cmux-ssh-key", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("seed Get of cmux-ssh-key: %v", err)
		}
		updated.Data["token"] = []byte("rotated\n")
		if _, err := cs.CoreV1().Secrets(ns).Update(t.Context(), updated, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("Update of cmux-ssh-key: %v", err)
		}

		cs.ClearActions()
		rotated := false
		for attempt := 0; attempt < 500 && !rotated; attempt++ {
			secret, err := client.GetSecret(t.Context(), "cmux-ssh-key")
			if err != nil && !IsNotFound(err) {
				t.Fatalf("GetSecret during the freshness wait: %v", err)
			}
			if err == nil && string(secret.Data["token"]) == "rotated\n" {
				rotated = true
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !rotated {
			t.Fatalf("the freshness wait timed out: GetSecret(%q) never returned %q — the watch "+
				"never invalidated the lister, or the wrong name's informer answered forever",
				"cmux-ssh-key", "rotated\n")
		}

		if gets := secretGetNames(cs); len(gets) != 0 {
			t.Errorf("the freshness wait left %v of `get` actions on secrets, want none — the new "+
				"value must arrive by watch; a GET here means the lister never changed", gets)
		}
	})
}

// waitScopedSecretsSync polls GetSecret across every watched name until none of the reads records a
// GET — the scoped informers' initial LIST/WATCH has landed — so the action-count assertions above
// measure the hit path and not the pre-sync fallback. Start does not wait for these informers (that
// exclusion is the graceful-degradation path), so a started test client needs this the way a real
// pod needs the seconds between readyz and the first drift poll.
func waitScopedSecretsSync(t *testing.T, client *Client, cs *fake.Clientset) {
	t.Helper()
	for attempt := 0; attempt < 100; attempt++ {
		cs.ClearActions()
		for _, name := range watchedSecretNames {
			// An error here is not the measurement: before the sync the name falls through to the
			// GET — either way the wait just means "not synced yet".
			_, _ = client.GetSecret(t.Context(), name)
		}
		if len(secretGetNames(cs)) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the scoped Secret informers never synced")
}

// secretGetNames lists the names of the Secrets the fake clientset recorded `get` actions on — the
// measurement behind every action-count assertion here: a read served by a lister sent nothing and
// records nothing.
func secretGetNames(cs *fake.Clientset) []string {
	var names []string
	for _, action := range cs.Actions() {
		if action.GetVerb() != "get" || action.GetResource().Resource != "secrets" {
			continue
		}
		if get, ok := action.(k8stesting.GetAction); ok {
			names = append(names, get.GetName())
		}
	}
	return names
}

// assertSecretValue checks the object GetSecret returned is the named Secret in the managed namespace
// carrying the one value it was seeded with — the assertion that makes "it came back" mean something.
func assertSecretValue(t *testing.T, secret *corev1.Secret, name, value string) {
	t.Helper()

	if secret == nil {
		t.Fatal("GetSecret returned a nil Secret and a nil error")
	}
	if secret.Name != name || secret.Namespace != DefaultNamespace {
		t.Errorf("GetSecret returned %s/%s, want %s/%s",
			secret.Namespace, secret.Name, DefaultNamespace, name)
	}
	if got := string(secret.Data["token"]); got != value {
		t.Errorf("the returned Secret carries %q under token, want %q", got, value)
	}
}

// TestIsNotFoundRecognisesBothErrorFamilies is the predicate the handlers use for reads *and* writes:
// the cache's sentinel and the typed clients' apierrors status.
func TestIsNotFoundRecognisesBothErrorFamilies(t *testing.T) {
	wrapped := fmt.Errorf("kube: delete pod sess-one: %w", ErrNotFound)
	apiErr := apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "sess-one")

	cases := []struct {
		what string
		err  error
		want bool
	}{
		{"the bare sentinel", ErrNotFound, true},
		{"the sentinel wrapped twice", fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", ErrNotFound)), true},
		{"the sentinel behind a formatted message", wrapped, true},
		{"an apierrors NotFound", apiErr, true},
		{"an apierrors NotFound wrapped", fmt.Errorf("kube: %w", apiErr), true},
		{"nil", nil, false},
		{"an unrelated error", errors.New("kube: list: connection reset"), false},
		{"an apierrors 409", apierrors.NewConflict(schema.GroupResource{Resource: "pods"}, "p", nil), false},
	}
	for _, tc := range cases {
		if got := IsNotFound(tc.err); got != tc.want {
			t.Errorf("IsNotFound(%s) = %t, want %t", tc.what, got, tc.want)
		}
	}
	if ErrNotFound.Error() != "kube: not found" {
		t.Errorf("ErrNotFound = %q — handlers match on the sentinel's identity, but the message is what "+
			"an operator sees in a log line", ErrNotFound.Error())
	}
}

// TestEventsForPodFiltersToOnePodAndOrdersNewestFirst is data-flow.md §3's field-filtered event
// list, applied against the cache: the namespace's events come back filtered to the involved pod and
// newest first, which is the order a UI wants to read them in.
func TestEventsForPodFiltersToOnePodAndOrdersNewestFirst(t *testing.T) {
	client, _ := startedTestClient(t, Config{},
		eventWith(DefaultNamespace, "ev-oldest", "sess-one", time.Now().Add(-3*time.Hour)),
		eventWith(DefaultNamespace, "ev-middle", "sess-one", time.Now().Add(-1*time.Hour)),
		eventWith(DefaultNamespace, "ev-newest", "sess-one", time.Now()),
		eventWith(DefaultNamespace, "ev-other", "sess-two", time.Now()),
		eventWith(DefaultNamespace, "ev-node", "", time.Now()),
	)

	events, err := client.EventsForPod("sess-one")
	if err != nil {
		t.Fatalf("EventsForPod: %v", err)
	}
	got := []string{}
	for _, e := range events {
		got = append(got, e.Name)
	}
	if want := []string{"ev-newest", "ev-middle", "ev-oldest"}; !equal(got, want) {
		t.Errorf("EventsForPod(\"sess-one\") = %v, want %v — the pod's own events, newest first", got, want)
	}

	// A pod with no events is an empty list, not an error and not the whole namespace.
	empty, err := client.EventsForPod("sess-no-events")
	if err != nil {
		t.Fatalf("EventsForPod of a pod with no events: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("EventsForPod of an event-free pod returned %v", empty)
	}
}

// The per-type fixture builders and the small readers the table above needs.

func svcWith(namespace, name string) *corev1.Service {
	return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

func cmWith(namespace, name string) *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

func secretWith(namespace, name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

// secretWithData is secretWith with a value under the `token` key — the shape cmd/cmxweb/main.go's
// local-auth Secret and the :reveal handler both read.
func secretWithData(namespace, name, value string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Data:       map[string][]byte{"token": []byte(value)},
	}
}

func pvcWith(namespace, name string) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
	}
}

func stsWith(namespace, name string) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

func eventWith(namespace, name, pod string, at time.Time) *corev1.Event {
	return &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		InvolvedObject: corev1.ObjectReference{
			Kind:      "Pod",
			Name:      pod,
			Namespace: namespace,
		},
		LastTimestamp: metav1.NewTime(at),
	}
}

// mustListPods and mustListEvents are the two accessors the table above spells out, kept together so
// the failure message can be written once.
func (c *Client) mustListPods(t *testing.T) []*corev1.Pod {
	t.Helper()

	objs, err := c.ListPods()
	if err != nil {
		t.Fatalf("ListPods: %v", err)
	}
	return objs
}

func (c *Client) mustListEvents(t *testing.T) []*corev1.Event {
	t.Helper()

	objs, err := c.ListEvents()
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	return objs
}

func objectNames(objs []metav1.Object) []string {
	out := make([]string, 0, len(objs))
	for _, obj := range objs {
		out = append(out, obj.GetName())
	}
	return out
}

func objectNamesAll[T metav1.Object](objs []T) []string {
	return objectNames(objects(objs))
}

func equal(a, b []string) bool {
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
