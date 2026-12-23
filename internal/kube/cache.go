package kube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	appsv1listers "k8s.io/client-go/listers/apps/v1"
	corev1listers "k8s.io/client-go/listers/core/v1"
)

// ErrNotFound is the cache's "no such object". Handlers map it to api.md §1.3's `not_found` /
// `session_not_found` 404; a sentinel rather than a fmt.Errorf string is what lets errors.Is tell a
// missing session apart from a failed decode.
var ErrNotFound = errors.New("kube: not found")

// IsNotFound reports whether err is a cache miss. It also recognises the apierrors "not found" the
// typed clients return on the write path, so a handler has one predicate for reads and writes
// instead of string-matching two different error families.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound) || apierrors.IsNotFound(err)
}

// secretReadTimeout caps one GetSecret round trip, layered over the context the caller supplies.
// Ten seconds is the repo's other guard constant of the same shape (cmd/cmxweb's readHeaderTimeout
// and internal/api's wsWriteTimeout); the one upstream request with a documented timeout is the
// Prometheus collector's 5s.
const secretReadTimeout = 10 * time.Second

// sortList is the shared tail of every list method: propagate the lister error, then sort by
// namespace and name so two identical reads return byte-identical JSON — the precondition for a
// stable ETag (api.md §1.5). Across the namespace set the namespace key comes first; over the
// degenerate single-namespace set it is constant and the order is the pre-WP104 name-only order.
func sortList[T metav1.Object](items []T, err error) ([]T, error) {
	if err != nil {
		return nil, fmt.Errorf("kube: list: %w", err)
	}
	sort.Slice(items, func(i, j int) bool {
		if ni, nj := items[i].GetNamespace(), items[j].GetNamespace(); ni != nj {
			return ni < nj
		}
		return items[i].GetName() < items[j].GetName()
	})
	return items, nil
}

// ListPods returns every pod across the managed namespace set from the informer's Indexer — no API
// call (data-flow.md §2: "No per-request GET in the read path"; GetSecret is the one read that makes
// one, and by name).
func (c *Client) ListPods() ([]*corev1.Pod, error) {
	var all []*corev1.Pod
	for _, ns := range c.cfg.Namespaces {
		pods, err := c.pods(ns).List(labels.Everything())
		if err != nil {
			return nil, err
		}
		all = append(all, pods...)
	}
	return sortList(all, nil)
}

// GetPod fetches one pod by name from the cache, scanning the namespace set in order and returning
// the first hit — the manager's own namespace first by construction (Normalize prepends it), so a
// name collision between namespaces resolves deterministically to the manager's own. The pod name
// is the session id: api.md §4 derives the session list from the pods, so the two strings are the
// same and a handler can resolve /api/v1/sessions/{id} straight against the cache.
func (c *Client) GetPod(name string) (*corev1.Pod, error) {
	for _, ns := range c.cfg.Namespaces {
		pod, err := c.pods(ns).Get(name)
		if err == nil {
			return pod, nil
		}
	}
	return nil, fmt.Errorf("kube: get pod %s: %w", name, ErrNotFound)
}

// ListServices lists the services across the managed namespace set from the cache.
func (c *Client) ListServices() ([]*corev1.Service, error) {
	var all []*corev1.Service
	for _, ns := range c.cfg.Namespaces {
		svcs, err := c.services(ns).List(labels.Everything())
		if err != nil {
			return nil, err
		}
		all = append(all, svcs...)
	}
	return sortList(all, nil)
}

// GetService fetches one service by name across the namespace set, first hit in order.
func (c *Client) GetService(name string) (*corev1.Service, error) {
	for _, ns := range c.cfg.Namespaces {
		svc, err := c.services(ns).Get(name)
		if err == nil {
			return svc, nil
		}
	}
	return nil, fmt.Errorf("kube: get service %s: %w", name, ErrNotFound)
}

// ListConfigMaps lists the config maps across the managed namespace set — ade-agent-env and
// ade-agent-files among them, which are api.md §5's config endpoints read directly (the endpoints
// project them, they do not re-fetch them).
func (c *Client) ListConfigMaps() ([]*corev1.ConfigMap, error) {
	var all []*corev1.ConfigMap
	for _, ns := range c.cfg.Namespaces {
		cms, err := c.configMaps(ns).List(labels.Everything())
		if err != nil {
			return nil, err
		}
		all = append(all, cms...)
	}
	return sortList(all, nil)
}

// GetConfigMap fetches one config map by name across the namespace set, first hit in order.
func (c *Client) GetConfigMap(name string) (*corev1.ConfigMap, error) {
	for _, ns := range c.cfg.Namespaces {
		cm, err := c.configMaps(ns).Get(name)
		if err == nil {
			return cm, nil
		}
	}
	return nil, fmt.Errorf("kube: get configmap %s: %w", name, ErrNotFound)
}

// GetSecret reads one secret by name. It is the only Secret accessor in this file: ListSecrets went
// with it when Secrets left the informer set (WP32), and until WP74 the read itself was the one read
// here that was not a cache read — a by-name clientset GET on every call, and the per-secret read
// the drift comparison multiplied by every connection on every poll (F37).
//
// The WP74 fix is a watch, not a TTL. The three names the Role's resourceNames rules grant —
// watchedSecretNames, informers.go — each have their own informer, scoped by the field selector
// `metadata.name=<name>`. The apiserver's request-info parser lifts that selector's value into the
// request's resource Name, so each scoped LIST and WATCH is authorised by the very rules that grant
// the GETs; no namespace-wide LIST is needed, and F-11 stays closed. Until an informer syncs — or
// for any name outside the set — the read falls through to the by-name GET the Role also grants, so
// cmd/cmxweb's startup read and the pre-sync window are answered exactly as before.
//
// What is retained: the three informers hold whole *corev1.Secret objects, and so does every read —
// GetSecret hands out the object as always. That is not a §12.3 widening. §12.3 governs what leaves
// the process: callers still reduce the object to a fingerprint and a byte length, and the retained
// set is the three names the Role already names — the same harvest a container compromise gets from
// a stolen token — not every Secret the API ever answers. A fingerprint cache would have been the
// version with the retention argument; the watch is the version without one, because the retention
// is bounded by the RBAC template, not by a policy this file chose.
//
// Freshness: a lister hit answers as of the last watch event, milliseconds behind the API, so the
// drift fingerprint is no staler than §1.5's ETag already promised ("informer generation +
// resourceVersion"). Two things the staleness does touch, ruled here so a cache cannot change an
// audited contract by accident:
//
//   - the audited :reveal handler (internal/api, sessions.go) now answers from the watch: a reveal
//     gives the key as of the last watch event. That is the contract the reveal promised — the
//     *current* key — to within watch latency, and both the REST route and the ws projection now
//     read the same view, so the two cannot disagree about a fingerprint;
//   - PatchSecret's callers discard the returned Secret, so no read-after-write happens inside one
//     request; the only write→read window is across requests, and it is the watch-latency window
//     above. An unwatched name never enters it — it GETs every time.
//
// The context comes from the caller (WP41 item 8): write.go's convention — a ctx parameter from the
// HTTP handler — finally holds here too. It used to be built from context.Background() under a
// // nolint:contextcheck, because cmd/cmxweb's startup read and internal/api's read helpers called
// it by name alone and the generated context made contextcheck demand ctx all the way down the call
// chain. Both callers can now supply one — the request's context in internal/api, the signal
// context in cmd/cmxweb — and secretReadTimeout caps the caller's context rather than replacing it,
// so the bound survives and the cancellation reaches the wire. It bounds the GET fallback only; the
// lister path is a local read with no wire to cap.
//
// The history of the removal this reverses, kept because the F-11 account is the reason the watch
// is scoped by name rather than by collection: the collection LIST was Forbidden on every start,
// Start() never returned, and the pod sat at /readyz 503 with the probe failing — while the old
// v0.1.0 pod stayed Ready on its already-established watch, which is never re-authorised.
func (c *Client) GetSecret(ctx context.Context, name string) (*corev1.Secret, error) {
	// The watch path answers first: every synced informer holds exactly one object, and the first
	// hit across the set wins. This is the shape the single-namespace version had — a synced
	// informer decides the read — repeated across the set: with one namespace, a hit returns here
	// and a miss falls through to the GET path only when that informer was not synced, which is
	// byte-for-byte the pre-WP104 behaviour.
	for _, ns := range c.cfg.Namespaces {
		informer, ok := c.secretInformers[secretTarget{namespace: ns, name: name}]
		if !ok || !informer.HasSynced() {
			continue
		}
		// The typed lister deep-copies the stored object, exactly as a GET would hand back a fresh
		// one, so a caller that mutates what it read cannot corrupt the watch's Indexer.
		if secret, err := corev1listers.NewSecretLister(informer.GetIndexer()).
			Secrets(ns).Get(name); err == nil {
			return secret, nil
		}
	}

	// The GET path covers every namespace whose informer is missing or not synced yet — the
	// pre-sync window and the unwatched name alike — under one timeout for the whole sweep.
	ctx, cancel := context.WithTimeout(ctx, secretReadTimeout)
	defer cancel()

	for _, ns := range c.cfg.Namespaces {
		secret, err := c.clientset.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			return secret, nil
		}
		if !apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("kube: get secret %s: %w", name, err)
		}
	}
	// A miss here after a synced-informer miss above means the Secret was deleted after the last
	// watch event — the same 404 the GET path reports, so both answers wrap ErrNotFound.
	return nil, fmt.Errorf("kube: get secret %s: %w", name, ErrNotFound)
}

// ListPersistentVolumeClaims lists the PVCs across the managed namespace set (data-flow.md §3:
// "PVC name / size / storage class | PVC informer").
func (c *Client) ListPersistentVolumeClaims() ([]*corev1.PersistentVolumeClaim, error) {
	var all []*corev1.PersistentVolumeClaim
	for _, ns := range c.cfg.Namespaces {
		pvcs, err := c.pvcs(ns).List(labels.Everything())
		if err != nil {
			return nil, err
		}
		all = append(all, pvcs...)
	}
	return sortList(all, nil)
}

// GetPersistentVolumeClaim fetches one PVC by name across the namespace set, first hit in order.
func (c *Client) GetPersistentVolumeClaim(name string) (*corev1.PersistentVolumeClaim, error) {
	for _, ns := range c.cfg.Namespaces {
		pvc, err := c.pvcs(ns).Get(name)
		if err == nil {
			return pvc, nil
		}
	}
	return nil, fmt.Errorf("kube: get persistentvolumeclaim %s: %w", name, ErrNotFound)
}

// ListStatefulSets lists the stateful sets across the managed namespace set — the workloads the
// scale and rollout endpoints mutate (api.md §4: restart deletes the pod, scale patches the stateful
// set).
func (c *Client) ListStatefulSets() ([]*appsv1.StatefulSet, error) {
	var all []*appsv1.StatefulSet
	for _, ns := range c.cfg.Namespaces {
		sts, err := c.statefulSets(ns).List(labels.Everything())
		if err != nil {
			return nil, err
		}
		all = append(all, sts...)
	}
	return sortList(all, nil)
}

// GetStatefulSet fetches one stateful set by name across the namespace set, first hit in order.
func (c *Client) GetStatefulSet(name string) (*appsv1.StatefulSet, error) {
	for _, ns := range c.cfg.Namespaces {
		sts, err := c.statefulSets(ns).Get(name)
		if err == nil {
			return sts, nil
		}
	}
	return nil, fmt.Errorf("kube: get statefulset %s: %w", name, ErrNotFound)
}

// ListEvents lists the events across the managed namespace set from the cache.
func (c *Client) ListEvents() ([]*corev1.Event, error) {
	var all []*corev1.Event
	for _, ns := range c.cfg.Namespaces {
		evts, err := c.events(ns).List(labels.Everything())
		if err != nil {
			return nil, err
		}
		all = append(all, evts...)
	}
	return sortList(all, nil)
}

// EventsForPod returns the events whose involvedObject is the named pod — data-flow.md §3's "Event
// informer, field-filtered by involved pod", done against the cache so the read stays off the API
// server.
//
// A shared informer cannot carry one field selector per pod (a factory has one LIST per type), so
// the filter is applied here. That is also why the informer exists: N pods × M clients hitting
// /events would otherwise be N × M field-selector queries.
func (c *Client) EventsForPod(pod string) ([]*corev1.Event, error) {
	all, err := c.ListEvents()
	if err != nil {
		return nil, err
	}
	out := make([]*corev1.Event, 0, len(all))
	for _, e := range all {
		if e.InvolvedObject.Name == pod {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastTimestamp.Time.After(out[j].LastTimestamp.Time)
	})
	return out, nil
}

// The lister accessors exist so every read goes through the informer's Indexer through one named
// path: a handler that wants a lister reaches for c.pods(), and cannot accidentally build one off a
// fresh clientset call.
//
// M9 (WP104) made all six take the namespace: the factory watches the whole set, so the lister is
// per (namespace, resource) and the *public* read methods above decide which namespaces to sweep.
// The argument is what keeps the pin honest — a call site that hardcodes c.cfg.Namespace here is
// exactly the regression the parameterised signature exists to make visible.

func (c *Client) pods(ns string) corev1listers.PodNamespaceLister {
	return c.fan.sets[ns].Pods.Lister().Pods(ns)
}

func (c *Client) services(ns string) corev1listers.ServiceNamespaceLister {
	return c.fan.sets[ns].Services.Lister().Services(ns)
}

func (c *Client) configMaps(ns string) corev1listers.ConfigMapNamespaceLister {
	return c.fan.sets[ns].ConfigMaps.Lister().ConfigMaps(ns)
}

func (c *Client) events(ns string) corev1listers.EventNamespaceLister {
	return c.fan.sets[ns].Events.Lister().Events(ns)
}

func (c *Client) pvcs(ns string) corev1listers.PersistentVolumeClaimNamespaceLister {
	return c.fan.sets[ns].PersistentVolumeClaims.Lister().PersistentVolumeClaims(ns)
}

func (c *Client) statefulSets(ns string) appsv1listers.StatefulSetNamespaceLister {
	return c.fan.sets[ns].StatefulSets.Lister().StatefulSets(ns)
}

// Fingerprint is the SHA-256 of a secret value, hex — api.md §12.3's redaction primitive: the
// response carries the fingerprint and the byte length and never the value, so an ETag over a
// Secret-bearing resource does not become a per-value oracle.
func Fingerprint(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

// ETag renders the weak validator api.md §1.5 specifies for a cached object: the informer generation
// plus the object's resourceVersion. Two reads of an unchanged object produce the same string, which
// is what lets If-None-Match answer 304.
func (c *Client) ETag(obj metav1.Object) string {
	if obj == nil {
		return ""
	}
	return fmt.Sprintf(`W/"%d-%s"`, c.generation.Load(), obj.GetResourceVersion())
}
