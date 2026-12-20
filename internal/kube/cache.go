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

// secretReadTimeout bounds one GetSecret round trip. The kube package has no deadline of its own —
// write.go's reads inherit the HTTP handler's context — and GetSecret keeps the name-only signature
// internal/api's :reveal handler calls it with, so the context is built here rather than taken. Ten
// seconds is the repo's other guard constant of the same shape (cmd/cmxweb's readHeaderTimeout and
// internal/api's wsWriteTimeout); the one upstream request with a documented timeout is the
// Prometheus collector's 5s.
const secretReadTimeout = 10 * time.Second

// sortList is the shared tail of every list method: propagate the lister error, then sort by name so
// two identical reads return byte-identical JSON — the precondition for a stable ETag (api.md §1.5).
func sortList[T metav1.Object](items []T, err error) ([]T, error) {
	if err != nil {
		return nil, fmt.Errorf("kube: list: %w", err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].GetName() < items[j].GetName() })
	return items, nil
}

// ListPods returns every pod in the namespace from the informer's Indexer — no API call (data-flow.md
// §2: "No per-request GET in the read path"; GetSecret is the one read that makes one, and by name).
func (c *Client) ListPods() ([]*corev1.Pod, error) {
	return sortList(c.pods().List(labels.Everything()))
}

// GetPod fetches one pod by name from the cache. The pod name is the session id: api.md §4 derives
// the session list from the namespace's pods, so the two strings are the same and a handler can
// resolve /api/v1/sessions/{id} straight against the cache.
func (c *Client) GetPod(name string) (*corev1.Pod, error) {
	return c.pods().Get(name)
}

// ListServices lists the namespace's services from the cache.
func (c *Client) ListServices() ([]*corev1.Service, error) {
	return sortList(c.services().List(labels.Everything()))
}

// GetService fetches one service by name.
func (c *Client) GetService(name string) (*corev1.Service, error) {
	return c.services().Get(name)
}

// ListConfigMaps lists the namespace's config maps — ade-agent-env and ade-agent-files among them,
// which are api.md §5's config endpoints read directly (the endpoints project them, they do not
// re-fetch them).
func (c *Client) ListConfigMaps() ([]*corev1.ConfigMap, error) {
	return sortList(c.configMaps().List(labels.Everything()))
}

// GetConfigMap fetches one config map by name.
func (c *Client) GetConfigMap(name string) (*corev1.ConfigMap, error) {
	return c.configMaps().Get(name)
}

// GetSecret reads one secret by name straight from the API. It is the one read in this file that is
// not a cache read, and the only Secret accessor there is: ListSecrets went with it when Secrets left
// the informer set (WP32).
//
// It was a lister read until then, and that informer was the one the Role denies. The two
// resourceNames rules in deploy/templates/00-rbac.yaml.tmpl authorise a GET of one of the three named
// Secrets; a LIST of the collection carries an empty resource name, which a rule that names
// resourceNames never matches. So the Secrets informer LISTed Forbidden on every start, Start() never
// returned, and the pod sat at /readyz 503 with the probe failing — while the old v0.1.0 pod stayed
// Ready on its already-established watch, which is never re-authorised.
//
// Both real consumers are by name anyway: cmd/cmxweb/main.go reads the local-auth Secret at startup,
// and internal/api's audited :reveal handler reads one session's key. The collection LIST existed to
// populate a cache no reader ever queried.
//
// data-flow.md §2: "Secrets are read but never served raw… the raw bytes never enter the response
// struct." The caller reduces the object to a fingerprint and a byte length; a handler that
// serialises a corev1.Secret has leaked every value in it.
//
// The context is built here rather than inherited. write.go's convention is a ctx parameter from
// the HTTP handler, and GetSecret would follow it — except the signature is a package contract:
// cmd/cmxweb's startup read and internal/api's :reveal handler both call it by name alone, and
// internal/api is not this package's to change. A body that creates its own context makes
// contextcheck mark GetSecret ctx-consuming and demand the same of its whole call chain (it
// reports sessionDetail→secretRef→GetSecret at the handler in internal/api). The linter's
// documented escape is a nolint directive on the declaration, which is why the fix lives here
// and not in the file it gets flagged from.
//
// nolint:contextcheck
func (c *Client) GetSecret(name string) (*corev1.Secret, error) {
	ctx, cancel := context.WithTimeout(context.Background(), secretReadTimeout)
	defer cancel()

	secret, err := c.clientset.CoreV1().Secrets(c.cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("kube: get secret %s: %w", name, ErrNotFound)
		}
		return nil, fmt.Errorf("kube: get secret %s: %w", name, err)
	}
	return secret, nil
}

// ListPersistentVolumeClaims lists the namespace's PVCs (data-flow.md §3: "PVC name / size / storage
// class | PVC informer").
func (c *Client) ListPersistentVolumeClaims() ([]*corev1.PersistentVolumeClaim, error) {
	return sortList(c.pvcs().List(labels.Everything()))
}

// GetPersistentVolumeClaim fetches one PVC by name.
func (c *Client) GetPersistentVolumeClaim(name string) (*corev1.PersistentVolumeClaim, error) {
	return c.pvcs().Get(name)
}

// ListStatefulSets lists the namespace's stateful sets — the workloads the scale and rollout
// endpoints mutate (api.md §4: restart deletes the pod, scale patches the stateful set).
func (c *Client) ListStatefulSets() ([]*appsv1.StatefulSet, error) {
	return sortList(c.statefulSets().List(labels.Everything()))
}

// GetStatefulSet fetches one stateful set by name.
func (c *Client) GetStatefulSet(name string) (*appsv1.StatefulSet, error) {
	return c.statefulSets().Get(name)
}

// ListEvents lists the namespace's events from the cache.
func (c *Client) ListEvents() ([]*corev1.Event, error) {
	return sortList(c.events().List(labels.Everything()))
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

func (c *Client) pods() corev1listers.PodNamespaceLister {
	return c.informers.Pods.Lister().Pods(c.cfg.Namespace)
}

func (c *Client) services() corev1listers.ServiceNamespaceLister {
	return c.informers.Services.Lister().Services(c.cfg.Namespace)
}

func (c *Client) configMaps() corev1listers.ConfigMapNamespaceLister {
	return c.informers.ConfigMaps.Lister().ConfigMaps(c.cfg.Namespace)
}

func (c *Client) events() corev1listers.EventNamespaceLister {
	return c.informers.Events.Lister().Events(c.cfg.Namespace)
}

func (c *Client) pvcs() corev1listers.PersistentVolumeClaimNamespaceLister {
	return c.informers.PersistentVolumeClaims.Lister().PersistentVolumeClaims(c.cfg.Namespace)
}

func (c *Client) statefulSets() appsv1listers.StatefulSetNamespaceLister {
	return c.informers.StatefulSets.Lister().StatefulSets(c.cfg.Namespace)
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
