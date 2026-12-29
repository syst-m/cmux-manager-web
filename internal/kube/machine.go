package kube

// machine.go is M9's cluster core: the machine bundle. A *machine* is the StatefulSet and its two
// Services — the cmux dev shell or the orca workspace — rendered from D8's template, stamped with
// the two annotations deploy/machine-templates' header names, and applied into any namespace of the
// managed set.
//
// The render pipeline is the whole file's argument, so it goes slowly:
//
//  1. the template is read from the embedded tree (the machinetemplates/ package — go:embed
//     cannot cross `..`, which is why the mirror lives under the top level like api/ and web/);
//  2. seven placeholders are substituted — six with the spec's values and __IMAGE__ with a fixed
//     sentinel, because the caller's image never becomes YAML text (F2): it is set as a field on
//     the typed StatefulSet in applyDocument, below; any leftover __PLACEHOLDER__ fails the render
//     rather than shipping a manifest with a hole in it;
//  3. every document is stamped: cmux.io/rendered-from carries the sha256 of the template's raw
//     bytes, so an audit can say exactly which template produced a running machine, and
//     cmux.io/owner names the user who asked for it (D8);
//  4. the stamped documents are decoded — gopkg.in/yaml.v3 into a generic map, a JSON round trip
//     into the typed k8s structs whose json tags match the YAML keys — and applied.
//
// The round trip is why yaml.v3 and not sigs.k8s.io/yaml: the latter would promote an indirect
// dependency in go.mod, and go.mod is owned by the dependency gate (tidy-check), not by this work
// package.
//
// Apply is create-or-update, never blind create: a machine that already exists is fetched, its
// ResourceVersion carried onto the new object, and the update replaces it. That is what makes
// ApplyMachine idempotent — the same spec applied twice lands the same cluster.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"gopkg.in/yaml.v3"

	machinetemplates "github.com/syst-m/cmux-manager-web/machinetemplates"
)

// The two stamps D8 puts on every document the bundle renders. renderedFrom is the provenance:
// sha256 of the template file's raw bytes. owner is the human — the machine belongs to someone.
const (
	renderedFromAnnotation = "cmux.io/rendered-from"
	ownerAnnotation        = "cmux.io/owner"
)

// The ClusterRole names of the RBAC triangle (deploy/templates/00-rbac.yaml.tmpl): the per-
// namespace rules every managed namespace binds through a RoleBinding, and the provisioner grant
// EnsureNamespace acts through. EnsureNamespace binds the first in every namespace it creates; the
// second is what lets it.
const (
	namespacedClusterRole  = "cmux-manager-web-namespaced"
	provisionerClusterRole = "cmux-manager-web-provisioner"
)

// Machine defaults. The spec is the caller's except these: a machine is one replica unless told
// otherwise, sized like the dev shell's committed defaults, and storage is the data volume.
const (
	defaultMachineCPU     = "500m"
	defaultMachineMemory  = "1Gi"
	defaultMachineStorage = "20Gi"
)

// defaultMachineImages is the per-template default image — the newest tag each machine repository
// carried in the internal registry when this default was pinned (2026-12-28):
//
//	cmux: 10.10.111.134:5000/ade-sandbox/cmux:v1.0.2  (= latest, manifest ead4188f16ac4, built 2026-12-24)
//	orca: 10.10.111.134:5000/ade-sandbox/orca:v1.0.0 (= latest, manifest 6a0148e370045, built 2026-12-18)
//
// Pinning strategy — an explicit version tag, deliberately neither of the other two:
//
//   - NOT `latest`: it moves on every push, so "what a new machine means" would silently change
//     with no code change, no audit and nothing recording which image an old machine ran.
//   - NOT a registry lookup at create time: provisioning would gain a network dependency and a
//     failure mode (unreachable registry → refused provisioning, or — worse — a silent
//     fallback), neither of which passed review.
//
// An explicit tag keeps provisioning deterministic and the default auditable: when it goes stale,
// updating it is a deliberate code change in git history. To refresh, resolve the newest tag
// against the registry (tag → index → amd64 manifest → config.created) and update this map and
// web/src/pages/CreateMachine.tsx's DEFAULT_IMAGES together. F110: this is the default the
// "empty takes the template's default" promise always meant — machineDefaults applies it here,
// and provision.go's boundary applies the same value (DefaultMachineImage) so the dry-run plan's
// After["image"] carries what will actually be applied.
var defaultMachineImages = map[string]string{
	"cmux": "10.10.111.134:5000/ade-sandbox/cmux:v1.0.2",
	"orca": "10.10.111.134:5000/ade-sandbox/orca:v1.0.0",
}

// DefaultMachineImage returns the template's default image — the pinned newest tag above — and
// whether the template has one. Exported because the API boundary applies the default at the door
// (so the dry-run's plan carries the value the apply will land), not because it may invent its
// own: the map above is the single source, and a second copy drifting from it is F110 again.
func DefaultMachineImage(template string) (string, bool) {
	img, ok := defaultMachineImages[template]
	return img, ok
}

// leftoverPlaceholder catches a __PLACEHOLDER__ the substitution table did not cover — the same
// shape scripts/render-manifests.py's LEFTOVER check fails on, at runtime.
var leftoverPlaceholder = regexp.MustCompile(`__[A-Z0-9_]+__`)

// imageTextSentinel is what stands in the template text where __IMAGE__ sits. F2: the caller's
// image used to be substituted as raw text, and a value carrying a newline widened the scalar —
// `securityContext` became a sibling key of `image` inside the container, and both templates carry
// __IMAGE__ in their header comment too, so the payload also minted documents. The render now
// substitutes this fixed, caller-independent scalar and the real image is set as a *field* on the
// typed StatefulSet in applyDocument — the value never becomes text, so there is nothing to
// inject. The sentinel is deliberately unresolvable (RFC 2606's .invalid): were the field-set
// ever lost, the pod fails to pull rather than runs something unintended.
const imageTextSentinel = "machine-image.invalid"

// safeScalar is the character set every value that lands in the template *as text* may use:
// letters, digits, dot, underscore, hyphen. No whitespace, no control characters, no YAML
// structural characters — a value outside it cannot be steered out of its scalar context no
// matter what the pipeline above does. validateMachine applies it to Name, Namespace, CPU, Memory
// and Storage; Replicas is an int32 and Owner is stamped through the generic map (a YAML value,
// never text), so neither needs a character gate.
var safeScalar = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// imageRef is the same gate for the image, widened by the characters an OCI reference legitimately
// carries (: and /). It is the kube layer's backstop — the API boundary answers the same shape
// with §1.3's validation_failed before the request ever reaches here — and it applies to the
// value applyDocument sets on the typed object, not to any text.
var imageRef = regexp.MustCompile(`^[A-Za-z0-9._:@/-]+$`)

// MachineSpec is one machine request: the name it gets, the namespace it lands in, the human who
// owns it, which of D8's templates renders it (cmux or orca), the image it runs, and the shape of
// its workload.
//
// Namespace, CPU, Memory, Storage and Image have defaults — the manager's own namespace, the
// constants above, and the template's pinned newest tag (defaultMachineImages, F110). Name,
// Template and Owner are required: an unnamed machine, an untemplated one and an unowned one are
// three different caller bugs, and each says so by name below rather than silently landing
// something. An Image left blank is not a bug — it is the documented "takes the template's
// default" — but one that survives machineDefaults (an unknown template has no default) still
// says so by name.
type MachineSpec struct {
	Name      string
	Namespace string
	Owner     string
	Template  string
	Image     string
	Replicas  int32
	CPU       string
	Memory    string
	Storage   string
}

// MachineResult is what an apply produced: the identity the spec resolved to, the provenance
// stamp both documents carry, and the "kind/name" list of the objects applied — sorted, so two
// identical applies produce byte-identical results and the list can be diffed.
type MachineResult struct {
	Name         string
	Namespace    string
	RenderedFrom string
	Applied      []string
}

// machineDefaults fills the spec's defaulted fields. It is a method so the namespace default is the
// manager's own — the first entry of the watched set — and not a free-floating guess.
func (c *Client) machineDefaults(spec MachineSpec) MachineSpec {
	if spec.Namespace == "" {
		spec.Namespace = c.cfg.Namespace
	}
	if spec.Replicas <= 0 {
		spec.Replicas = 1
	}
	if spec.CPU == "" {
		spec.CPU = defaultMachineCPU
	}
	if spec.Memory == "" {
		spec.Memory = defaultMachineMemory
	}
	if spec.Storage == "" {
		spec.Storage = defaultMachineStorage
	}
	// F110: a blank image takes the template's default — the pinned newest tag in
	// defaultMachineImages. The lookup runs before validateMachine, so the default itself passes
	// the imageRef gate like any other value; an unknown template has no entry here, its image
	// stays blank, and validateMachine still names Image as required for it.
	if spec.Image == "" {
		spec.Image = defaultMachineImages[spec.Template]
	}
	return spec
}

// validateMachine is the four required fields, the template membership test, and F2's scalar
// gates. The template name is checked against the embedded tree itself — a template that renders
// but is not in the embed is a file the image build dropped, which is the failure this check is
// for. The scalar gates run last so the required-field and membership messages keep their place in
// the history: a spec that is missing a field says so before one whose field is malformed.
//
// The gates are the seam's own contract, not a copy of the API boundary's: every value renderMachine
// substitutes as text must be a bare scalar (safeScalar), and the image must be a bare OCI
// reference (imageRef) — a spec built in Go with structural characters must not render either.
func validateMachine(spec MachineSpec) error {
	for _, req := range []struct{ field, value string }{
		{"Name", spec.Name},
		{"Template", spec.Template},
		{"Owner", spec.Owner},
		{"Image", spec.Image},
	} {
		if strings.TrimSpace(req.value) == "" {
			return fmt.Errorf("kube: machine %q: %s is required", spec.Name, req.field)
		}
	}
	known, err := MachineTemplates()
	if err != nil {
		return err
	}
	for _, name := range known {
		if spec.Template == name {
			for _, req := range []struct{ field, value string }{
				{"Name", spec.Name},
				{"Namespace", spec.Namespace},
				{"CPU", spec.CPU},
				{"Memory", spec.Memory},
				{"Storage", spec.Storage},
			} {
				if !safeScalar.MatchString(req.value) {
					return fmt.Errorf("kube: machine %q: %s must be a bare scalar (letters, digits, . _ - only): %q",
						spec.Name, req.field, req.value)
				}
			}
			if !imageRef.MatchString(spec.Image) {
				return fmt.Errorf("kube: machine %q: Image must be a bare reference (letters, digits, . _ : @ / - only): %q",
					spec.Name, spec.Image)
			}
			return nil
		}
	}
	return fmt.Errorf("kube: machine %q: unknown template %q (have: %s)",
		spec.Name, spec.Template, strings.Join(known, ", "))
}

// renderMachine runs the pipeline's steps 1-3: template, substitution, stamp. The returned map is
// the generic-YAML form every document decodes from, and the string is the rendered-from value.
func renderMachine(spec MachineSpec) (docs []map[string]any, renderedFrom string, err error) {
	raw, err := fs.ReadFile(mustTemplates(), spec.Template+".yaml.tmpl")
	if err != nil {
		return nil, "", fmt.Errorf("kube: machine %q: read template %q: %w", spec.Name, spec.Template, err)
	}
	sum := sha256.Sum256(raw)
	renderedFrom = "sha256:" + hex.EncodeToString(sum[:])

	// F2: __IMAGE__ takes the fixed sentinel, never the caller's value — the image is set on the
	// typed StatefulSet in applyDocument, so no caller string ever becomes YAML text. The other
	// six are gated by validateMachine's safeScalar/imageRef checks before the render runs.
	text := strings.NewReplacer(
		"__NAME__", spec.Name,
		"__NAMESPACE__", spec.Namespace,
		"__IMAGE__", imageTextSentinel,
		"__REPLICAS__", fmt.Sprint(spec.Replicas),
		"__CPU__", spec.CPU,
		"__MEMORY__", spec.Memory,
		"__STORAGE__", spec.Storage,
	).Replace(string(raw))

	if leftover := leftoverPlaceholder.FindString(text); leftover != "" {
		return nil, "", fmt.Errorf("kube: machine %q: template %q left the placeholder %s unsubstituted",
			spec.Name, spec.Template, leftover)
	}

	// Step 3: stamp every document. The annotations go on the generic map before decoding, so the
	// stamps survive the round trip and cannot be lost by a template that forgets the keys — the
	// templates deliberately carry no annotations block at all.
	// yaml.v3's Decoder returns io.EOF at end of stream; anything else is a parse failure.
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, "", fmt.Errorf("kube: machine %q: template %q: %w", spec.Name, spec.Template, err)
		}
		if doc == nil {
			continue
		}
		stamp(doc, renderedFrom, spec.Owner)
		docs = append(docs, doc)
	}
	if len(docs) == 0 {
		return nil, "", fmt.Errorf("kube: machine %q: template %q rendered no documents", spec.Name, spec.Template)
	}
	return docs, renderedFrom, nil
}

// stamp sets the two D8 annotations on one generic document's metadata, creating the blocks it
// needs. It writes through the map, so a template that already carries either annotation is
// overwritten rather than merged — the render's stamps are the truth.
func stamp(doc map[string]any, renderedFrom, owner string) {
	meta, _ := doc["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		doc["metadata"] = meta
	}
	ann, _ := meta["annotations"].(map[string]any)
	if ann == nil {
		ann = map[string]any{}
		meta["annotations"] = ann
	}
	ann[renderedFromAnnotation] = renderedFrom
	ann[ownerAnnotation] = owner
}

// MachineTemplates lists D8's templates — the embedded file names without their .tmpl suffix,
// sorted: "cmux", "orca".
func MachineTemplates() ([]string, error) {
	entries, err := fs.ReadDir(mustTemplates(), ".")
	if err != nil {
		return nil, fmt.Errorf("kube: read the embedded machine templates: %w", err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml.tmpl") {
			// The name minus the *whole* suffix: renderMachine reads spec.Template+".yaml.tmpl",
			// so the names this returns are "cmux" and "orca" — stripping only ".tmpl" would
			// leave "cmux.yaml", which no valid spec.Template can ever name and validateMachine
			// would reject every request for.
			out = append(out, strings.TrimSuffix(e.Name(), ".yaml.tmpl"))
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("kube: the embedded machine templates are empty")
	}
	return out, nil
}

// ApplyMachine renders the spec's machine and applies every document it produced. The write is
// create-or-update: an object that already exists is fetched and its ResourceVersion carried onto
// the replacement, so applying the same spec twice — a retry, a re-render after a template edit —
// converges instead of colliding.
func (c *Client) ApplyMachine(ctx context.Context, spec MachineSpec) (*MachineResult, error) {
	spec = c.machineDefaults(spec)
	if err := validateMachine(spec); err != nil {
		return nil, err
	}
	docs, renderedFrom, err := renderMachine(spec)
	if err != nil {
		return nil, err
	}

	result := &MachineResult{Name: spec.Name, Namespace: spec.Namespace, RenderedFrom: renderedFrom}
	for _, doc := range docs {
		ref, err := applyDocument(ctx, c, spec, doc)
		if err != nil {
			return nil, err
		}
		result.Applied = append(result.Applied, ref)
	}
	sort.Strings(result.Applied)
	return result, nil
}

// applyDocument decodes one generic document into its typed object and creates or updates it. The
// kind decides the type: the bundle is StatefulSets and Services and nothing else, and a document
// claiming another kind is a template bug the message names.
func applyDocument(ctx context.Context, c *Client, spec MachineSpec, doc map[string]any) (string, error) {
	kind, _ := doc["kind"].(string)
	meta, _ := doc["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	if name == "" {
		return "", fmt.Errorf("kube: apply a %s document with no metadata.name", kind)
	}
	ref := kind + "/" + name

	// The JSON round trip: the generic map (yaml.v3's vocabulary) becomes JSON (the typed structs'
	// json tags' vocabulary), and the typed structs parse it natively.
	asJSON, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("kube: %s %s: re-encode: %w", kind, name, err)
	}

	switch kind {
	case "StatefulSet":
		var sts appsv1.StatefulSet
		if err := json.Unmarshal(asJSON, &sts); err != nil {
			return "", fmt.Errorf("kube: %s %s: decode: %w", kind, name, err)
		}
		sts.Namespace = spec.Namespace
		// F2: the image is set here — as a field on the typed object, the last point before the
		// API server — replacing the sentinel renderMachine left in the text. The caller's value
		// never passes through the template as YAML, so no shape of it can restructure the
		// manifest; whatever it contains, this is the image the container runs.
		for i := range sts.Spec.Template.Spec.Containers {
			sts.Spec.Template.Spec.Containers[i].Image = spec.Image
		}
		return ref, applyStatefulSet(ctx, c, &sts)
	case "Service":
		var svc corev1.Service
		if err := json.Unmarshal(asJSON, &svc); err != nil {
			return "", fmt.Errorf("kube: %s %s: decode: %w", kind, name, err)
		}
		svc.Namespace = spec.Namespace
		return ref, applyService(ctx, c, &svc)
	default:
		return "", fmt.Errorf("kube: apply %s: the document carries no kind a machine bundle knows", ref)
	}
}

// applyStatefulSet and applyService are the create-or-update the two kinds share: Create first,
// and an AlreadyExists fetches the live object so the update carries the ResourceVersion the API
// server will optimistically-concurrency-check.
func applyStatefulSet(ctx context.Context, c *Client, sts *appsv1.StatefulSet) error {
	_, err := c.clientset.AppsV1().StatefulSets(sts.Namespace).Create(ctx, sts, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		live, getErr := c.clientset.AppsV1().StatefulSets(sts.Namespace).
			Get(ctx, sts.Name, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("kube: apply statefulset %s: %w", sts.Name, getErr)
		}
		sts.ResourceVersion = live.ResourceVersion
		_, err = c.clientset.AppsV1().StatefulSets(sts.Namespace).
			Update(ctx, sts, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("kube: apply statefulset %s: %w", sts.Name, err)
	}
	return nil
}

func applyService(ctx context.Context, c *Client, svc *corev1.Service) error {
	_, err := c.clientset.CoreV1().Services(svc.Namespace).Create(ctx, svc, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		live, getErr := c.clientset.CoreV1().Services(svc.Namespace).
			Get(ctx, svc.Name, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("kube: apply service %s: %w", svc.Name, getErr)
		}
		svc.ResourceVersion = live.ResourceVersion
		_, err = c.clientset.CoreV1().Services(svc.Namespace).
			Update(ctx, svc, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("kube: apply service %s: %w", svc.Name, err)
	}
	return nil
}

// EnsureNamespace admits one namespace to the managed set: the Namespace object itself, plus the
// RoleBinding binding the CMXW_KUBE_NAMESPACES member to the manager's ClusterRole. This is the
// per-namespace leg of the RBAC triangle (00-rbac.yaml.tmpl ships the ade-sandbox one; every
// namespace added later arrives through this helper), and it is why the provisioner ClusterRole —
// create/update on namespaces and rolebindings — exists at all.
//
// Both writes are create-or-update on the same rule ApplyMachine uses, so ensuring the same
// namespace twice converges.
func (c *Client) EnsureNamespace(ctx context.Context, namespace string) (*MachineResult, error) {
	if strings.TrimSpace(namespace) == "" {
		return nil, fmt.Errorf("kube: EnsureNamespace: the namespace is required")
	}

	result := &MachineResult{Name: namespace, Namespace: namespace}

	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: namespace,
			Labels: map[string]string{
				"app.kubernetes.io/part-of": "ade-sandbox",
			},
		},
	}
	_, err := c.clientset.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		live, getErr := c.clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		if getErr != nil {
			return nil, fmt.Errorf("kube: ensure namespace %s: %w", namespace, getErr)
		}
		ns.ResourceVersion = live.ResourceVersion
		_, err = c.clientset.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("kube: ensure namespace %s: %w", namespace, err)
	}
	result.Applied = append(result.Applied, "Namespace/"+namespace)

	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "cmux-manager-web", Namespace: namespace},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "ClusterRole",
			Name:     namespacedClusterRole,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      "cmux-manager-web",
			Namespace: c.cfg.Namespace,
		}},
	}
	_, err = c.clientset.RbacV1().RoleBindings(namespace).Create(ctx, binding, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		live, getErr := c.clientset.RbacV1().RoleBindings(namespace).
			Get(ctx, binding.Name, metav1.GetOptions{})
		if getErr != nil {
			return nil, fmt.Errorf("kube: ensure namespace %s: %w", namespace, getErr)
		}
		binding.ResourceVersion = live.ResourceVersion
		_, err = c.clientset.RbacV1().RoleBindings(namespace).
			Update(ctx, binding, metav1.UpdateOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("kube: ensure namespace %s: %w", namespace, err)
	}
	result.Applied = append(result.Applied, "RoleBinding/"+binding.Name)
	sort.Strings(result.Applied)
	return result, nil
}

// DestroyMachine is ApplyMachine's inverse: the teardown POST /api/v1/sessions/{id} calls through
// the API side's seam. The StatefulSet goes with background propagation — the API server
// cascades its pods, and the tmux sessions inside them die with the pod (D5's persistence is a
// promise to a live machine). The two Services the templates name (<name> and <name>-headless) go
// by name, and the claim template's PVCs go by prefix — both templates' volumeClaimTemplate is
// data, so the bound claims are <name>-data-<ordinal>, and the prefix covers any replica count.
//
// Every delete tolerates NotFound: a retried teardown converges the way an apply does, and the
// "granted but absent" half of the world needs no cluster read to decide either direction.
func (c *Client) DestroyMachine(ctx context.Context, namespace, name string) (*MachineResult, error) {
	if strings.TrimSpace(namespace) == "" {
		return nil, fmt.Errorf("kube: DestroyMachine: the namespace is required")
	}
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("kube: DestroyMachine: the machine name is required")
	}

	result := &MachineResult{Name: name, Namespace: namespace}
	background := metav1.DeletionPropagation("background")

	err := c.clientset.AppsV1().StatefulSets(namespace).Delete(ctx, name, metav1.DeleteOptions{
		PropagationPolicy: &background,
	})
	switch {
	case err == nil:
		result.Applied = append(result.Applied, "StatefulSet/"+name)
	case !apierrors.IsNotFound(err):
		return nil, fmt.Errorf("kube: destroy machine %q: statefulset: %w", name, err)
	}

	for _, svc := range []string{name, name + "-headless"} {
		err := c.clientset.CoreV1().Services(namespace).Delete(ctx, svc, metav1.DeleteOptions{})
		switch {
		case err == nil:
			result.Applied = append(result.Applied, "Service/"+svc)
		case !apierrors.IsNotFound(err):
			return nil, fmt.Errorf("kube: destroy machine %q: service %s: %w", name, svc, err)
		}
	}

	claims, err := c.clientset.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("kube: destroy machine %q: list claims: %w", name, err)
	}
	for _, claim := range claims.Items {
		if !strings.HasPrefix(claim.Name, name+"-data-") {
			continue
		}
		err := c.clientset.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, claim.Name, metav1.DeleteOptions{})
		switch {
		case err == nil:
			result.Applied = append(result.Applied, "PersistentVolumeClaim/"+claim.Name)
		case !apierrors.IsNotFound(err):
			return nil, fmt.Errorf("kube: destroy machine %q: claim %s: %w", name, claim.Name, err)
		}
	}

	sort.Strings(result.Applied)
	return result, nil
}

// mustTemplates is Templates() for the call sites that cannot fail — the embed is compiled in, so
// the fs.Sub error is a programming error, and the one it would be is named here.
func mustTemplates() fs.FS {
	templates, err := machinetemplates.Templates()
	if err != nil {
		// Reached only if the embed pattern stops matching, which no build of this tree survives
		// unnoticed anyway — the name says which side broke.
		panic("kube: deploy/machine-templates is missing from the embed: " + err.Error())
	}
	return templates
}
