package kube

import (
	"fmt"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	appsv1informers "k8s.io/client-go/informers/apps/v1"
	corev1informers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// newFactory builds one namespace-scoped shared factory — data-flow.md §2's box, drawn exactly:
// "SharedInformerFactory (client-go, namespace-scoped: ade-sandbox)" with one LIST at start and one
// long-lived WATCH per type.
//
// The namespace option is not cosmetic. The ServiceAccount this app runs with is namespace-scoped,
// so a cluster-scoped factory gets Forbidden on its first LIST and the pod never passes /readyz.
//
// M9 (WP104) widened the scope to the managed *set*, and client-go's WithNamespace takes one
// namespace — so the set is one factory per namespace (see newFan). Every LIST and WATCH therefore
// stays namespace-scoped, which is exactly what the per-namespace RoleBinding of the RBAC triangle
// authorises: one namespace in the set sends the same request the single-namespace pre-WP104 code
// sent, byte-for-byte.
func newFactory(cs kubernetes.Interface, cfg Config, namespace string) informers.SharedInformerFactory {
	return informers.NewSharedInformerFactoryWithOptions(cs, cfg.Resync,
		informers.WithNamespace(namespace))
}

// informerFan is the informer set across the whole managed namespace set: one factory per
// namespace, the six typed informers of each as an Informers struct, and one flat list of every
// informer's store for Start, the sync gate, and the cmxweb_cache_objects gauge.
type informerFan struct {
	namespaces []string
	factories  []informers.SharedInformerFactory
	sets       map[string]Informers
	stores     []namedInformer
}

// namedInformer is one informer with the resource name cmxweb_cache_objects and the /readyz body
// use, so the sync gate can say which informer lagged instead of its Go type.
type namedInformer struct {
	name     string
	informer cache.SharedIndexInformer
}

// newFan builds the fan over cfg.Namespaces and returns the type→name map the client needs to
// report sync state in the app's own vocabulary.
//
// The six per namespace are the closed set wireInformers documents, per namespace one of each: the
// cost argument still holds per namespace, and it is bought by an operator naming a namespace they
// manage — the set is a config value, not a handler asking for its own informer.
func newFan(cs kubernetes.Interface, cfg Config) (informerFan, map[reflect.Type]string, error) {
	fan := informerFan{
		namespaces: cfg.Namespaces,
		factories:  make([]informers.SharedInformerFactory, 0, len(cfg.Namespaces)),
		sets:       make(map[string]Informers, len(cfg.Namespaces)),
	}
	for _, ns := range cfg.Namespaces {
		f := newFactory(cs, cfg, ns)
		fan.factories = append(fan.factories, f)
		inf, err := wireInformers(f)
		if err != nil {
			return informerFan{}, nil, err
		}
		fan.sets[ns] = inf
		fan.stores = append(fan.stores,
			namedInformer{name: "pods", informer: inf.Pods.Informer()},
			namedInformer{name: "services", informer: inf.Services.Informer()},
			namedInformer{name: "configmaps", informer: inf.ConfigMaps.Informer()},
			namedInformer{name: "events", informer: inf.Events.Informer()},
			namedInformer{name: "persistentvolumeclaims", informer: inf.PersistentVolumeClaims.Informer()},
			namedInformer{name: "statefulsets", informer: inf.StatefulSets.Informer()},
		)
	}

	// The keys are the pointer types: that is what client-go keys an informer by (InformerFor takes a
	// typed object pointer, and WaitForCacheSync hands those keys back), so a value type here would
	// compile and then fall through to the Go type name in every log line.
	names := map[reflect.Type]string{
		reflect.TypeOf(&corev1.Pod{}):                   "pods",
		reflect.TypeOf(&corev1.Service{}):               "services",
		reflect.TypeOf(&corev1.ConfigMap{}):             "configmaps",
		reflect.TypeOf(&corev1.Event{}):                 "events",
		reflect.TypeOf(&corev1.PersistentVolumeClaim{}): "persistentvolumeclaims",
		reflect.TypeOf(&appsv1.StatefulSet{}):           "statefulsets",
	}
	return fan, names, nil
}

// wireInformers takes exactly one informer per resource type off one namespace's factory.
//
// The set is closed: pods, services, configmaps, events, PVCs and statefulsets, because those six
// are what the UI's screens are built from (data-flow.md §3 sources every visible field from one of
// them). Adding a seventh informer is a real cost — one more LIST, one more WATCH, one more copy of
// every object in memory — so it happens by changing this function, not by a handler asking for its
// own informer.
//
// Secrets are not in it, and the absence is the load-bearing part. They were, until WP32 found the
// informer could never have synced: the Role grants Secrets only through resourceNames rules, a
// collection LIST carries an empty resource name, and a rule that names resourceNames never matches
// one — so the Secrets LIST was Forbidden and Start() never returned (v0.1.1's pod never became
// Ready). Removing it rather than widening the Role back to an unscoped secrets list is what F-11
// was about: a namespace-wide LIST hands the pod's token every Secret in ade-sandbox raw. WP74
// (F37) brought a Secret watch back beside the factory — not through it — as one informer per
// watched name, scoped by field selector; see wireSecretInformers and GetSecret (cache.go).
func wireInformers(f informers.SharedInformerFactory) (Informers, error) {
	core := f.Core().V1()
	apps := f.Apps().V1()

	inf := Informers{
		Pods:                   core.Pods(),
		Services:               core.Services(),
		ConfigMaps:             core.ConfigMaps(),
		Events:                 core.Events(),
		PersistentVolumeClaims: core.PersistentVolumeClaims(),
		StatefulSets:           apps.StatefulSets(),
	}
	if err := validateInformers(inf); err != nil {
		return Informers{}, err
	}
	return inf, nil
}

// watchedSecretNames is the set the ClusterRole's two resourceNames rules name — the local-auth
// Secret (deploy/templates/00-rbac.yaml.tmpl:161-164) and the two SSH keys (:165-168). It is the
// exact set GetSecret serves from a watch (cache.go); any other name still answers, from the
// by-name GET the ClusterRole also grants. The list lives here rather than in cache.go because the
// RBAC template's two rules are what it means, and this file already carries the F-11 account
// those rules are for.
var watchedSecretNames = []string{
	"cmux-manager-web-auth",
	"cmux-ssh-key",
	"cmux-ssh-host-key",
}

// secretTarget is one (namespace, name) pair — the key secretInformers is built under. M9
// (WP104) turned the map's key from the bare name into the pair because the informer set is now
// watchedSecretNames crossed with the managed namespace set.
type secretTarget struct {
	namespace string
	name      string
}

// wireSecretInformers builds one independent, name-scoped Secret informer per (namespace, name)
// pair: watchedSecretNames crossed with the managed namespace set. This is the shape WP32 said the
// Role could never authorise, and it can — the premise WP12's package rested on ("a filtered LIST
// still has an empty name") is false: the apiserver's request-info parser (staging/src/k8s.io/
// apiserver/pkg/endpoints/request/requestinfo.go, the RequiresExactMatch branch) lifts
// `metadata.name=X` out of a nameless LIST/WATCH and fills the request's resource Name with X, so
// a field-selector-scoped LIST carries the name the resourceNames rule matches. It is what the
// "harmless decoration" list/watch verbs in the RBAC template's comment finally authorise. The
// selector stays single-valued — one selector, one name — which is why the name is a loop axis at
// all: one informer per name per namespace.
//
// They are deliberately built with NewTypedFilteredSecretInformer rather than off the factory:
// the factory dedupes one informer per Go type (InformerFor keys on reflect.Type), so the
// differently-filtered Secret informers through one factory would collapse into the first
// requested. Standalone informers are also what keeps a Forbidden on the scoped set from
// reproducing WP32's hang — they run outside the factory's sync gate (Client.Start), and until
// each one syncs, GetSecret answers from the GET path. No RBAC edit is needed either way.
func wireSecretInformers(cs kubernetes.Interface, cfg Config) map[secretTarget]corev1informers.SecretIndexInformer {
	out := make(map[secretTarget]corev1informers.SecretIndexInformer,
		len(watchedSecretNames)*len(cfg.Namespaces))
	for _, ns := range cfg.Namespaces {
		for _, name := range watchedSecretNames {
			// Go 1.22+ loop semantics make the capture safe, and the tweak sets the selector the
			// RBAC story depends on — it must pin the name into every List and Watch the informer sends.
			tweak := func(o *metav1.ListOptions) { o.FieldSelector = "metadata.name=" + name }
			out[secretTarget{namespace: ns, name: name}] =
				corev1informers.NewTypedFilteredSecretInformer(cs, ns, cfg.Resync, nil, tweak)
		}
	}
	return out
}

// validateInformers is the guard against a half-built set: every field must be non-nil, because a
// nil informer compiles and then panics on the first request that reads it.
func validateInformers(inf Informers) error {
	required := map[string]any{
		"pods":                   inf.Pods,
		"services":               inf.Services,
		"configmaps":             inf.ConfigMaps,
		"events":                 inf.Events,
		"persistentvolumeclaims": inf.PersistentVolumeClaims,
		"statefulsets":           inf.StatefulSets,
	}
	for name, i := range required {
		if i == nil || reflect.ValueOf(i).IsNil() {
			return fmt.Errorf("kube: informer %s is nil", name)
		}
	}
	return nil
}

// informerSet pairs each resource name with every informer holding it — one store per namespace in
// the managed set — so the handlers and the metrics can iterate the set instead of repeating six
// blocks. The gauge it feeds sums the stores: cmxweb_cache_objects{resource} counts the read
// path's working set, which across the set is the sum.
func (c *Client) informerSet() map[string][]cache.SharedIndexInformer {
	out := make(map[string][]cache.SharedIndexInformer, len(c.fan.stores))
	for _, ni := range c.fan.stores {
		out[ni.name] = append(out[ni.name], ni.informer)
	}
	return out
}

// attachHandlers installs the two things every informer in this app does on a delta:
//
//  1. bump the generation counter — api.md §1.5's ETag is "informer generation + content hash", so
//     a handler answering GET /api/v1/sessions needs the counter to exist before it can hash;
//  2. set cmxweb_cache_objects{resource} (observability.md §1.2: "Objects held in each shared
//     informer — the read path's working set").
//
// The WS fan-out hook (data-flow.md §2's "broadcast to WS subscribers") is M3's: it needs the frame
// schema in api.md §13, and a broadcast with no subscribers is a no-op, so the seam lives in
// internal/api/ws.go rather than as an unused channel here.
func (c *Client) attachHandlers() error {
	for resource, stores := range c.informerSet() {
		r := resource
		hold := stores
		set := func() {
			total := 0
			for _, store := range hold {
				total += len(store.GetStore().List())
			}
			c.generation.Add(1)
			metrics.CacheObjects.WithLabelValues(r).Set(float64(total))
		}
		for _, informer := range hold {
			if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
				AddFunc:    func(_ any) { set() },
				UpdateFunc: func(_ any, _ any) { set() },
				DeleteFunc: func(_ any) { set() },
			}); err != nil {
				return fmt.Errorf("kube: attach handler to %s informer: %w", r, err)
			}
		}
	}
	return nil
}

// Compile-time proof that the informers the factory hands back are the typed interfaces the
// Informers struct declares — the check that keeps a client-go refactor from silently changing the
// set this package promises.
var (
	_ corev1informers.PodInformer                   = (corev1informers.PodInformer)(nil)
	_ corev1informers.ServiceInformer               = (corev1informers.ServiceInformer)(nil)
	_ corev1informers.ConfigMapInformer             = (corev1informers.ConfigMapInformer)(nil)
	_ corev1informers.EventInformer                 = (corev1informers.EventInformer)(nil)
	_ corev1informers.PersistentVolumeClaimInformer = (corev1informers.PersistentVolumeClaimInformer)(nil)
	_ corev1informers.SecretIndexInformer           = (corev1informers.SecretIndexInformer)(nil)
	_ appsv1informers.StatefulSetInformer           = (appsv1informers.StatefulSetInformer)(nil)
)
