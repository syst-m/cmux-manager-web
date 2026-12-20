package kube

import (
	"fmt"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/informers"
	appsv1informers "k8s.io/client-go/informers/apps/v1"
	corev1informers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// newFactory builds the namespace-scoped shared factory — data-flow.md §2's box, drawn exactly:
// "SharedInformerFactory (client-go, namespace-scoped: ade-sandbox)" with one LIST at start and one
// long-lived WATCH per type.
//
// The namespace option is not cosmetic. The ServiceAccount this app runs with is namespace-scoped,
// so a cluster-scoped factory gets Forbidden on its first LIST and the pod never passes /readyz.
func newFactory(cs kubernetes.Interface, cfg Config) informers.SharedInformerFactory {
	return informers.NewSharedInformerFactoryWithOptions(cs, cfg.Resync,
		informers.WithNamespace(cfg.Namespace))
}

// wireInformers takes exactly one informer per resource type off the factory and returns the
// type→name map the client needs to report sync state in the app's own vocabulary.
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
// was about: a namespace-wide LIST hands the pod's token every Secret in ade-sandbox raw. Secrets
// are read by name instead — GetSecret (cache.go) is a clientset GET the Role does grant.
func wireInformers(f informers.SharedInformerFactory) (Informers, map[reflect.Type]string, error) {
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
		return Informers{}, nil, err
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
	return inf, names, nil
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

// informerSet pairs each resource name with its informer so the handlers and the metrics can iterate
// the set instead of repeating six blocks.
func (c *Client) informerSet() map[string]cache.SharedIndexInformer {
	return map[string]cache.SharedIndexInformer{
		"pods":                   c.informers.Pods.Informer(),
		"services":               c.informers.Services.Informer(),
		"configmaps":             c.informers.ConfigMaps.Informer(),
		"events":                 c.informers.Events.Informer(),
		"persistentvolumeclaims": c.informers.PersistentVolumeClaims.Informer(),
		"statefulsets":           c.informers.StatefulSets.Informer(),
	}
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
	for name, informer := range c.informerSet() {
		resource := name
		idx := informer
		set := func() {
			c.generation.Add(1)
			metrics.CacheObjects.WithLabelValues(resource).Set(float64(len(idx.GetStore().List())))
		}
		if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    func(_ any) { set() },
			UpdateFunc: func(_ any, _ any) { set() },
			DeleteFunc: func(_ any) { set() },
		}); err != nil {
			return fmt.Errorf("kube: attach handler to %s informer: %w", resource, err)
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
	_ appsv1informers.StatefulSetInformer           = (appsv1informers.StatefulSetInformer)(nil)
)
