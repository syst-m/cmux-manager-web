package kube

// machine_test.go — M9's gate on the machine bundle. machine.go renders at runtime, so the gate
// covers both ends of the render:
//
//   - the bundle itself, rendered against fixtures: both templates, both owners, the two stamps,
//     and the substitution surface — every placeholder lands its value and none is left over;
//   - the mirror gate machinetemplates' docblock promises: deploy/machine-templates/ is the
//     canonical tree and machinetemplates/ carries the copy the image build ships (an embed
//     directive cannot cross `..`, which is why the mirror exists). The two must agree in both
//     directions or this test names the file that drifted. render-manifests.py never touches
//     either tree — this is the gate D8 allowed the directory of its own.
//
// Apply and EnsureNamespace run over the fake clientset — fixtures_test.go's seam — the same way
// the write-path tests do: the observable is what the API server would have received.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/syst-m/cmux-manager-web/machinetemplates"
)

// canonicalMachineTemplates is the D8 tree the mirror must carry. The path is from the package
// directory to the repo root; only the tests read it — the embed package and the Dockerfile
// agree on the copy under machinetemplates/ by construction.
const canonicalMachineTemplates = "../../deploy/machine-templates"

// TestTheMirrorCarriesTheCanonicalTemplates is the gate D8 allowed deploy/machine-templates/:
// an embed directive cannot cross `..`, so the embedded tree is a mirror of the canonical one,
// and a mirror is only a mirror while the two agree. Both directions fail it: a canonical file missing
// from (or differing in) the mirror ships an image that renders a different machine than the
// tree the operator edits; a mirror file with no canonical counterpart is a template nothing
// reviews. The message names the file that moved in either direction.
func TestTheMirrorCarriesTheCanonicalTemplates(t *testing.T) {
	diskEntries, err := os.ReadDir(canonicalMachineTemplates)
	if err != nil {
		t.Fatalf("read the canonical machine templates: %v", err)
	}
	embedded, err := machinetemplates.Templates()
	if err != nil {
		t.Fatalf("the embed package is broken: %v", err)
	}

	onDisk := map[string]bool{}
	for _, e := range diskEntries {
		if e.IsDir() {
			continue
		}
		onDisk[e.Name()] = true
		disk, err := os.ReadFile(filepath.Join(canonicalMachineTemplates, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		mirror, err := fs.ReadFile(embedded, e.Name())
		if err != nil {
			t.Errorf("%s: the canonical tree carries it and the mirror does not — "+
				"copy deploy/machine-templates/%s to machinetemplates/ and commit both",
				e.Name(), e.Name())
			continue
		}
		if !bytes.Equal(disk, mirror) {
			sumDisk, sumMirror := sha256.Sum256(disk), sha256.Sum256(mirror)
			t.Errorf("%s: the mirror has drifted — canonical sha256 %s, mirror sha256 %s. "+
				"Edit one, copy the other, commit both.",
				e.Name(), hex.EncodeToString(sumDisk[:]), hex.EncodeToString(sumMirror[:]))
		}
	}

	mirrorEntries, err := fs.ReadDir(embedded, ".")
	if err != nil {
		t.Fatalf("read the embedded tree: %v", err)
	}
	for _, e := range mirrorEntries {
		if e.IsDir() {
			continue
		}
		if !onDisk[e.Name()] {
			t.Errorf("%s: the mirror carries it and the canonical tree does not — a template "+
				"nothing reviews. Delete it from machinetemplates/ (and from the Dockerfile's "+
				"view of the tree if it was meant to ship).", e.Name())
		}
	}
}

// TestTheBundleRendersBothTemplatesForBothOwners is the spec row's own gate: the bundle
// rendered against fixtures. Every template × owner pair renders three documents — the
// StatefulSet and its two Services — each stamped with cmux.io/rendered-from (the sha256 of the
// template's raw bytes, computed here off the *canonical* tree) and cmux.io/owner.
func TestTheBundleRendersBothTemplatesForBothOwners(t *testing.T) {
	for _, tmpl := range []string{"cmux", "orca"} {
		for _, owner := range []string{"alice", "carol"} {
			t.Run(tmpl+"/"+owner, func(t *testing.T) {
				spec := MachineSpec{
					Name:      "team-" + tmpl,
					Namespace: DefaultNamespace,
					Template:  tmpl,
					Owner:     owner,
					Image:     "cmux:fixture",
					Replicas:  1,
					CPU:       defaultMachineCPU,
					Memory:    defaultMachineMemory,
					Storage:   defaultMachineStorage,
				}

				docs, renderedFrom, err := renderMachine(spec)
				if err != nil {
					t.Fatalf("renderMachine: %v", err)
				}

				raw, err := os.ReadFile(filepath.Join(canonicalMachineTemplates, tmpl+".yaml.tmpl"))
				if err != nil {
					t.Fatalf("read the canonical template: %v", err)
				}
				sum := sha256.Sum256(raw)
				if want := "sha256:" + hex.EncodeToString(sum[:]); renderedFrom != want {
					t.Errorf("renderedFrom = %s, want %s — the stamp is the template's own bytes",
						renderedFrom, want)
				}

				if len(docs) != 3 {
					t.Fatalf("the bundle rendered %d documents, want 3 — the StatefulSet and its "+
						"headless and ClusterIP Services", len(docs))
				}

				kinds := map[string]int{}
				sts, headless, front := 0, "", ""
				for _, doc := range docs {
					kind, _ := doc["kind"].(string)
					kinds[kind]++
					meta, _ := doc["metadata"].(map[string]any)
					name, _ := meta["name"].(string)
					ns, _ := meta["namespace"].(string)
					if ns != spec.Namespace {
						t.Errorf("%s %s: metadata.namespace = %q, want %q", kind, name, ns, spec.Namespace)
					}

					ann, _ := meta["annotations"].(map[string]any)
					if got := ann[renderedFromAnnotation]; got != renderedFrom {
						t.Errorf("%s %s: %s = %v, want the rendered-from stamp on every document",
							kind, name, renderedFromAnnotation, got)
					}
					if got := ann[ownerAnnotation]; got != owner {
						t.Errorf("%s %s: %s = %v, want the requesting user",
							kind, name, ownerAnnotation, got)
					}

					switch {
					case kind == "StatefulSet":
						sts++
						if name != spec.Name {
							t.Errorf("the StatefulSet is named %q, want %q", name, spec.Name)
						}
					case name == spec.Name+"-headless":
						headless = name
					case kind == "Service":
						front = name
					}
				}
				if sts != 1 {
					t.Errorf("%d StatefulSets in the bundle, want exactly 1", sts)
				}
				if headless == "" || front == "" || front == headless {
					t.Errorf("the two Services are %q and %q, want %q-headless and %q",
						headless, front, spec.Name, spec.Name)
				}

				// The template's own shape: the component label per template, the ports the
				// machine speaks, and the headless Service's clusterIP: None.
				component := map[string]string{"cmux": "cmux", "orca": "orca"}[tmpl]
				wantPorts := []int{2222}
				if tmpl == "cmux" {
					wantPorts = append(wantPorts, 7777)
				} else {
					wantPorts = []int{6768}
				}
				headlessDoc := findDoc(t, docs, "Service", headless)
				if ip, _ := headlessDoc["spec"].(map[string]any)["clusterIP"].(string); ip != "None" {
					t.Errorf("the %q Service carries clusterIP %q, want None — a headless Service "+
						"is the StatefulSet's serviceName", headless, ip)
				}
				for _, doc := range []map[string]any{findDoc(t, docs, "StatefulSet", spec.Name), findDoc(t, docs, "Service", front)} {
					meta, _ := doc["metadata"].(map[string]any)
					labels, _ := meta["labels"].(map[string]any)
					if got := labels["app.kubernetes.io/component"]; got != component {
						t.Errorf("component label = %v, want %q — the house label set is what says "+
							"which objects are machines (deployment.md §6.1)", got, component)
					}
				}
				ports := podTemplatePorts(t, findDoc(t, docs, "StatefulSet", spec.Name))
				for _, want := range wantPorts {
					if !slices.Contains(ports, want) {
						t.Errorf("the %s machine's container ports = %v, want %v", tmpl, ports, wantPorts)
					}
				}
			})
		}
	}
}

// TestTheSubstitutionSurfaceLandsEveryValue is the other half: the seven placeholders carry the
// spec's values into the documents — replicas, image, cpu, memory, storage all arrive where the
// template put them — and the defaults fill what the caller left silent.
func TestTheSubstitutionSurfaceLandsEveryValue(t *testing.T) {
	spec := MachineSpec{
		Name:      "team-one",
		Namespace: "ade-two",
		Template:  "cmux",
		Owner:     "dave",
		Image:     "registry.example/cmux:1.2.3",
		Replicas:  2,
		CPU:       "2",
		Memory:    "4Gi",
		Storage:   "50Gi",
	}
	docs, _, err := renderMachine(spec)
	if err != nil {
		t.Fatalf("renderMachine: %v", err)
	}
	sts := findDoc(t, docs, "StatefulSet", spec.Name)

	specDoc, _ := sts["spec"].(map[string]any)
	if got := fmt.Sprint(specDoc["replicas"]); got != "2" {
		t.Errorf("replicas = %v, want 2 — __REPLICAS__ did not land", specDoc["replicas"])
	}
	containers, _ := specDoc["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
	if len(containers) != 1 {
		t.Fatalf("the StatefulSet carries %d containers, want 1", len(containers))
	}
	container, _ := containers[0].(map[string]any)
	if got := fmt.Sprint(container["image"]); got != spec.Image {
		t.Errorf("image = %v, want %q — __IMAGE__ did not land", container["image"], spec.Image)
	}
	requests, _ := container["resources"].(map[string]any)["requests"].(map[string]any)
	if got := fmt.Sprint(requests["cpu"]); got != spec.CPU {
		t.Errorf("cpu request = %v, want %q — __CPU__ did not land", requests["cpu"], spec.CPU)
	}
	if got := fmt.Sprint(requests["memory"]); got != spec.Memory {
		t.Errorf("memory request = %v, want %q — __MEMORY__ did not land", requests["memory"], spec.Memory)
	}
	vcts, _ := specDoc["volumeClaimTemplates"].([]any)
	if len(vcts) != 1 {
		t.Fatalf("the StatefulSet carries %d volumeClaimTemplates, want 1", len(vcts))
	}
	vctRequests, _ := vcts[0].(map[string]any)["spec"].(map[string]any)["resources"].(map[string]any)["requests"].(map[string]any)
	if got := fmt.Sprint(vctRequests["storage"]); got != spec.Storage {
		t.Errorf("storage request = %v, want %q — __STORAGE__ did not land", vctRequests["storage"], spec.Storage)
	}

	// The defaults the caller did not name: the manager's own namespace, one replica, the
	// committed sizing constants.
	c := newTestClient(t, Config{})
	filled := c.machineDefaults(MachineSpec{Template: "cmux", Owner: "e", Image: "i", Name: "n"})
	if filled.Namespace != DefaultNamespace || filled.Replicas != 1 ||
		filled.CPU != defaultMachineCPU || filled.Memory != defaultMachineMemory ||
		filled.Storage != defaultMachineStorage {
		t.Errorf("machineDefaults(%+v) = %+v, want the manager's namespace, 1 replica and the "+
			"committed %s/%s/%s sizing", MachineSpec{Template: "cmux", Owner: "e", Image: "i", Name: "n"},
			filled, defaultMachineCPU, defaultMachineMemory, defaultMachineStorage)
	}
}

// TestApplyMachineConvergesOnTheFakeCluster is the idempotence claim in ApplyMachine's
// docblock, observed: the first apply creates all three documents; a tampered live object is
// replaced by the second apply carrying the ResourceVersion the fake hands back.
func TestApplyMachineConvergesOnTheFakeCluster(t *testing.T) {
	c, cs := startedTestClient(t, Config{
		Namespace:  DefaultNamespace,
		Namespaces: []string{DefaultNamespace, testSecondNamespace},
	})
	spec := MachineSpec{
		Name: "team-one", Namespace: testSecondNamespace, Template: "orca",
		Owner: "alice", Image: "cmux:fixture",
	}

	ctx := context.Background()
	res, err := c.ApplyMachine(ctx, spec)
	if err != nil {
		t.Fatalf("ApplyMachine: %v", err)
	}
	want := []string{"Service/team-one", "Service/team-one-headless", "StatefulSet/team-one"}
	if !slices.Equal(res.Applied, want) {
		t.Errorf("Applied = %v, want the sorted %v", res.Applied, want)
	}

	sts, err := cs.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get the applied StatefulSet: %v", err)
	}
	if sts.Annotations[ownerAnnotation] != spec.Owner {
		t.Errorf("the applied StatefulSet carries owner %q, want %q", sts.Annotations[ownerAnnotation], spec.Owner)
	}
	if got := sts.Annotations[renderedFromAnnotation]; got != res.RenderedFrom {
		t.Errorf("the applied StatefulSet carries rendered-from %q, want %q", got, res.RenderedFrom)
	}

	// Tamper, then re-apply: convergence means the second apply replaces the object, not
	// collides with it and not silently leaves it.
	sts.Spec.Replicas = int32Ptr(7)
	if _, err := cs.AppsV1().StatefulSets(spec.Namespace).Update(ctx, sts, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("tamper the live StatefulSet: %v", err)
	}
	if _, err := c.ApplyMachine(ctx, spec); err != nil {
		t.Fatalf("the second ApplyMachine: %v — create-or-update must converge", err)
	}
	again, err := cs.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get the re-applied StatefulSet: %v", err)
	}
	if again.Spec.Replicas == nil || *again.Spec.Replicas != 1 {
		t.Errorf("replicas after the second apply = %v, want 1 — the apply converged by replacing "+
			"the tampered object", again.Spec.Replicas)
	}
}

// TestApplyMachineRejectsWhatItMust is the required-fields contract and the template membership
// test: the four named bugs each say so by name, and a template outside the embed is a file the
// image build dropped.
func TestApplyMachineRejectsWhatItMust(t *testing.T) {
	c := newTestClient(t, Config{})
	ctx := context.Background()

	cases := []struct {
		what string
		spec MachineSpec
		want string
	}{
		{"no name", MachineSpec{Template: "cmux", Owner: "o", Image: "i"}, "Name is required"},
		{"no template", MachineSpec{Name: "n", Owner: "o", Image: "i"}, "Template is required"},
		{"no owner", MachineSpec{Name: "n", Template: "cmux", Image: "i"}, "Owner is required"},
		{"no image", MachineSpec{Name: "n", Template: "cmux", Owner: "o"}, "Image is required"},
		{"unknown template", MachineSpec{Name: "n", Template: "nope", Owner: "o", Image: "i"}, "unknown template"},
	}
	for _, tc := range cases {
		_, err := c.ApplyMachine(ctx, tc.spec)
		if err == nil {
			t.Errorf("%s: ApplyMachine returned nil", tc.what)
			continue
		}
		if !containsSub(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one naming %q", tc.what, err, tc.want)
		}
	}

	known, err := MachineTemplates()
	if err != nil {
		t.Fatalf("MachineTemplates: %v", err)
	}
	if want := []string{"cmux", "orca"}; !slices.Equal(known, want) {
		t.Errorf("MachineTemplates() = %v, want the sorted %v", known, want)
	}

	// The leftover-placeholder guard itself: the render table covers seven names, so this is the
	// one placeholder shape the table does not cover, checked directly.
	if got := leftoverPlaceholder.FindString("a __CPU__ and __MYSTERY__ b"); got != "__CPU__" {
		t.Errorf("leftoverPlaceholder matched %q, want the first placeholder", got)
	}
	if leftoverPlaceholder.FindString("500m and 1Gi and ade-sandbox") != "" {
		t.Error("leftoverPlaceholder matched a substituted document")
	}
}

// TestEnsureNamespaceAdmitsANamespace is the per-namespace leg of the RBAC triangle: the Namespace
// object and the RoleBinding, both create-or-update, both observable on the fake.
func TestEnsureNamespaceAdmitsANamespace(t *testing.T) {
	c, cs := startedTestClient(t, Config{})
	ctx := context.Background()

	res, err := c.EnsureNamespace(ctx, testSecondNamespace)
	if err != nil {
		t.Fatalf("EnsureNamespace: %v", err)
	}
	want := []string{"Namespace/" + testSecondNamespace, "RoleBinding/cmux-manager-web"}
	if !slices.Equal(res.Applied, want) {
		t.Errorf("Applied = %v, want the sorted %v", res.Applied, want)
	}

	ns, err := cs.CoreV1().Namespaces().Get(ctx, testSecondNamespace, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get the ensured Namespace: %v", err)
	}
	if got := ns.Labels["app.kubernetes.io/part-of"]; got != "ade-sandbox" {
		t.Errorf("part-of label = %q, want ade-sandbox — the namespace joins this cluster's shape", got)
	}

	rb, err := cs.RbacV1().RoleBindings(testSecondNamespace).Get(ctx, "cmux-manager-web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get the ensured RoleBinding: %v", err)
	}
	if rb.RoleRef.Kind != "ClusterRole" || rb.RoleRef.Name != namespacedClusterRole {
		t.Errorf("roleRef = %s/%s, want ClusterRole/%s — the binding turns the ClusterRole's "+
			"cluster-wide text into namespace-wide authority", rb.RoleRef.Kind, rb.RoleRef.Name,
			namespacedClusterRole)
	}
	if len(rb.Subjects) != 1 || rb.Subjects[0].Kind != "ServiceAccount" ||
		rb.Subjects[0].Name != "cmux-manager-web" || rb.Subjects[0].Namespace != DefaultNamespace {
		t.Errorf("subjects = %+v, want the manager's own ServiceAccount", rb.Subjects)
	}

	// Idempotent, like every write in machine.go: the second ensure converges.
	again, err := c.EnsureNamespace(ctx, testSecondNamespace)
	if err != nil {
		t.Fatalf("the second EnsureNamespace: %v", err)
	}
	if !slices.Equal(again.Applied, want) {
		t.Errorf("the second ensure applied %v, want %v", again.Applied, want)
	}

	if _, err := c.EnsureNamespace(ctx, "  "); err == nil {
		t.Error("EnsureNamespace of a blank namespace returned nil")
	}
}

// findDoc pulls one document out of a rendered bundle by kind and metadata.name.
func findDoc(t *testing.T, docs []map[string]any, kind, name string) map[string]any {
	t.Helper()
	for _, doc := range docs {
		if k, _ := doc["kind"].(string); k != kind {
			continue
		}
		meta, _ := doc["metadata"].(map[string]any)
		if n, _ := meta["name"].(string); n == name {
			return doc
		}
	}
	t.Fatalf("the bundle holds no %s %q", kind, name)
	return nil
}

// podTemplatePorts lists the containerPort values of the StatefulSet's single container.
func podTemplatePorts(t *testing.T, sts map[string]any) []int {
	t.Helper()
	containers, _ := sts["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
	if len(containers) != 1 {
		t.Fatalf("the StatefulSet carries %d containers, want 1", len(containers))
	}
	ports, _ := containers[0].(map[string]any)["ports"].([]any)
	out := make([]int, 0, len(ports))
	for _, p := range ports {
		// yaml.v3's generic decode hands small integers back as int; the cast tolerates int64
		// too so a future JSON decode of the same document still reads.
		switch port := p.(map[string]any)["containerPort"].(type) {
		case int:
			out = append(out, port)
		case int64:
			out = append(out, int(port))
		}
	}
	return out
}
