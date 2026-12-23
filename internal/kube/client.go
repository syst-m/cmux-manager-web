// Package kube is the Kubernetes access layer: the client-go clients, one shared informer per
// resource type, and the synced cache that serves every read.
//
// The shape is docs/data-flow.md §2 and docs/architecture.md §3's first "decision worth its salt":
// one SharedInformerFactory scoped to the managed namespace *set*, one informer per type, and an
// Indexer behind every read. A per-request GET is the failure that pattern exists to prevent — N
// browsers × M polls × K types rate-limits the ServiceAccount and makes the first user's page slow
// for the second one — so even in scaffold form the read path goes through the cache and not the API.
// M9 (WP104) widened the scope from one namespace to Config.Namespaces: the factory watches the
// set, the read path reads across it, and the degenerate one-namespace configuration — the shape
// every release before WP104 ran — falls out of the same code.
//
// One read is the exception, and it is by name: GetSecret. It was a collection-informer read until
// WP32 took it out, and its informer was the one the Role's resourceNames rules could never
// authorise (see Informers); WP74 brought the exception back as a watch, but only one per watched
// name, field-selector-scoped so the scoped LIST carries the name the rules match (see
// wireSecretInformers). The rule the exception does not break is the one it was written against —
// a GET per *poll* per *dashboard object*, which is what a read path with no cache turns into
// thousands of requests.
//
// /readyz answers 503 until every informer reports HasSynced(): a pod that answers 200 with an
// empty cache shows the user an empty dashboard and looks healthy while lying (data-flow.md §2
// "Readiness"). HasSynced here is therefore per-resource-type and not one boolean, so the probe can
// name which informer is behind rather than just being red.
package kube

import (
	"context"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	appsv1informers "k8s.io/client-go/informers/apps/v1"
	corev1informers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// DefaultNamespace is the app's own namespace. data-flow.md §2 makes namespace scoping "a hard
// edge, not a config nicety": the identity in use (system:serviceaccount:ade-sandbox:cmux-dev) is
// namespace-scoped, so a cluster-scoped factory returns Forbidden and the pod sits at /readyz 503
// forever. Multi-namespace management needs a Role/RoleBinding per namespace — and WP104's RBAC
// triangle (ClusterRole cmux-manager-web-namespaced plus a per-namespace RoleBinding, the shape
// EnsureNamespace reproduces for every new namespace) is exactly that.
const DefaultNamespace = "ade-sandbox"

// DefaultResync is data-flow.md §2's resync period (10m — "re-delivers known state so a missed
// watch event can't strand the cache forever").
//
// deploy/plain-yaml/10-config.yaml used to ship `kube.resync: 30s`, a 20× more frequent re-list
// than the doc specified (FOLLOW-UPS F2, closed by WP64: the manifest and the doc copy now both
// say 10m); the runtime value comes from config either way, so this constant applies only when
// the key is absent.
const DefaultResync = 10 * time.Minute

// Client-side rate limits for the typed client. The informer pattern is what keeps the request rate
// low (one LIST + one WATCH per type regardless of client count), so these bound the write path and
// the log/exec streams rather than polling.
const (
	defaultQPS   = float32(20)
	defaultBurst = 30
)

// Config is the `kube:` block of config.yaml plus the flags that override it.
type Config struct {
	// Namespace is the manager's own namespace — the namespace the Deployment's informers watch
	// first and the one a write falls back to when the object's own namespace is unknown. Empty
	// means DefaultNamespace.
	Namespace string
	// Namespaces is the full set the client manages: M9's multi-namespace widening. Every
	// informer watches the set (informers.go: one factory per namespace), every List is a union
	// over it, and every Get scans it in order.
	//
	// The set's *default* is Namespace's own value — unset degenerate back to the single
	// namespace pre-WP104 ran on, byte-identical to the 086e2d3 shape. The key is therefore an
	// extension and never a requirement: unsetting CMXW_KUBE_NAMESPACES must always restore the
	// one-namespace behavior, which is what makes the rollback lever the env key itself and not a
	// flag somewhere. Normalize is where the default is built, so every entry path (env, config
	// file, flag, InCluster) converges on the same rule.
	Namespaces []string
	// API is the API server URL. Empty means in-cluster (rest.InClusterConfig), which is what the
	// Deployment uses; set it together with TokenFile to run against a cluster from a workstation.
	API string
	// TokenFile is the service-account token to authenticate with when API is set explicitly.
	TokenFile string
	// CAFile is the API server's CA bundle (in-cluster this is the mounted ca.crt).
	CAFile string
	// Kubeconfig takes precedence over API/TokenFile/CAFile for local runs.
	Kubeconfig string
	// Resync is the informer resync period; 0 means DefaultResync.
	Resync time.Duration
}

// InCluster returns the config the Deployment runs with: namespace ade-sandbox (the one
// single-namespace deployment M9 still permits by default), credentials from the mounted
// service-account volume, default resync.
func InCluster() Config {
	return Config{
		Namespace:  DefaultNamespace,
		Namespaces: []string{DefaultNamespace},
		Resync:     DefaultResync,
	}
}

// Normalize fills the defaults so callers can pass a partially-filled Config.
//
// Namespaces is normalised to the watched set: Namespace first, then every named entry, blanks
// and duplicates dropped. With Namespaces unset — the pre-WP104 shape and the rollback shape —
// the set is exactly [Namespace], which is the degenerate single-namespace default the Config
// docblock promises. The set is never empty: it always contains at least Namespace.
func (c Config) Normalize() Config {
	if c.Namespace == "" {
		c.Namespace = DefaultNamespace
	}
	set := make([]string, 0, len(c.Namespaces)+1)
	seen := make(map[string]bool, len(c.Namespaces)+1)
	add := func(ns string) {
		ns = strings.TrimSpace(ns)
		if ns == "" || seen[ns] {
			return
		}
		seen[ns] = true
		set = append(set, ns)
	}
	add(c.Namespace)
	for _, ns := range c.Namespaces {
		add(ns)
	}
	c.Namespaces = set
	if c.Resync <= 0 {
		c.Resync = DefaultResync
	}
	return c
}

// validateKubeconfig is the precondition the kubeconfig branch of RESTConfig runs before handing the
// file to clientcmd. It exists because of F23: the substitution below happens *inside*
// BuildConfigFromFlags, so no check on its return value can see it — a substituted in-cluster config
// has a perfectly good host. LoadFromFile is the loader BuildConfigFromFlags itself uses, so this is
// not a second parser: it is the same parse, done where the result is still inspectable.
//
// The check rejects the shapes the loader accepts and is not a kubeconfig: a document with no
// clusters, and one whose current-context does not resolve to a context naming an existing cluster.
// A file that fails to parse errors here too, in the same message shape the branch used before.
// The messages name the file and never echo its contents: a kubeconfig carries credentials.
//
// The order of the three predicates is load-bearing and stays as written — no clusters, then the
// context, then the named cluster's membership — for the reason F28 gave: every document the
// clusters predicate rejects is also rejected by one of the other two (an empty Clusters map makes
// the current context unresolvable or names a cluster absent from it), so the predicate is not what
// catches the file. What it owns is the *wording*: placed first, "no clusters defined" is the
// message a clusterless file gets, and placed after the context check the same file is reported as
// a context problem — a misdiagnosis of the one defect the file actually has. F28 filed the
// predicate as dead code; the correction is that it is redundant as a rejection and not as a
// diagnostic, and the mutation that proved it (`== 0` softened to `< 0`, which survived wave 22's
// suite) survived because every test then in the tree asserted that the file was rejected and never
// which predicate said so. See TestValidateKubeconfigNamesWhichCheckRejected.
func validateKubeconfig(path string) error {
	cfg, err := clientcmd.LoadFromFile(path)
	if err != nil {
		// The yaml/decoder error quotes a line number or a missing kind, never the document.
		return fmt.Errorf("kube: kubeconfig %s: %w", path, err)
	}
	// First, and deliberately: the most general statement about the file before the specific ones.
	if len(cfg.Clusters) == 0 {
		return fmt.Errorf("kube: kubeconfig %s: not a kubeconfig: no clusters defined", path)
	}
	ctx := cfg.Contexts[cfg.CurrentContext]
	if ctx == nil || ctx.Cluster == "" {
		return fmt.Errorf("kube: kubeconfig %s: no cluster for the current context", path)
	}
	if _, ok := cfg.Clusters[ctx.Cluster]; !ok {
		return fmt.Errorf("kube: kubeconfig %s: no cluster for the current context", path)
	}
	return nil
}

// RESTConfig builds the client-go rest.Config: kubeconfig if named, else an explicit API+token pair,
// else in-cluster credentials.
func (c Config) RESTConfig() (*rest.Config, error) {
	c = c.Normalize()
	switch {
	case c.Kubeconfig != "":
		// validateKubeconfig runs *before* BuildConfigFromFlags because clientcmd's merged-client
		// builder (client-go v0.37.1, merged_client_builder.go:96-127) swallows the empty-config
		// error a bogus file produces and — when KUBERNETES_SERVICE_HOST/PORT are present — returns
		// the pod's own in-cluster config instead. In a pod, a parseable file that is not a
		// kubeconfig would otherwise start the process talking to a cluster the operator never
		// configured, with the bad file named nowhere.
		if err := validateKubeconfig(c.Kubeconfig); err != nil {
			return nil, err
		}
		cfg, err := clientcmd.BuildConfigFromFlags("", c.Kubeconfig)
		if err != nil {
			return nil, fmt.Errorf("kube: kubeconfig %s: %w", c.Kubeconfig, err)
		}
		// An empty Host is never a legitimate answer here. The two sibling branches say so for free:
		// the API branch takes the host from the value that selected it, the in-cluster branch builds
		// one, and this is the only branch that derives the address from a file whose contents it
		// does not inspect. WP59 added this guard on the theory that BuildConfigFromFlags reports a
		// bogus file as an empty config; WP63's measurement says it errors or substitutes instead,
		// so the guard cannot fire on any shape F23 enumerates — it stays as defense in depth for
		// the shapes neither measurement covered, not as the check that catches F23.
		//
		// The message names the file and never its contents: a kubeconfig carries credentials.
		if cfg.Host == "" {
			return nil, fmt.Errorf("kube: kubeconfig %s: no cluster for the current context", c.Kubeconfig)
		}
		cfg.QPS, cfg.Burst = defaultQPS, defaultBurst
		return cfg, nil
	case c.API != "":
		cfg := &rest.Config{Host: c.API, QPS: defaultQPS, Burst: defaultBurst}
		if c.TokenFile != "" {
			// The eager read keeps a missing token file a startup error, not a request-time one.
			// The string is the credential in use now; BearerTokenFile is what the transport
			// re-reads after the kubelet rotates it — projected tokens expire every hour, and a
			// config with only BearerToken set 401s an hour after every pod start.
			tok, err := os.ReadFile(c.TokenFile)
			if err != nil {
				return nil, fmt.Errorf("kube: token file %s: %w", c.TokenFile, err)
			}
			cfg.BearerToken = strings.TrimSpace(string(tok))
			cfg.BearerTokenFile = c.TokenFile
		}
		if c.CAFile != "" {
			pem, err := os.ReadFile(c.CAFile)
			if err != nil {
				return nil, fmt.Errorf("kube: CA file %s: %w", c.CAFile, err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("kube: CA file %s contains no certificates", c.CAFile)
			}
			cfg.TLSClientConfig = rest.TLSClientConfig{CAData: pem}
		}
		return cfg, nil
	default:
		cfg, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("kube: in-cluster config: %w", err)
		}
		cfg.QPS, cfg.Burst = defaultQPS, defaultBurst
		return cfg, nil
	}
}

// Informers is the set of shared informers the factory exposes — the six resource types
// data-flow.md §2 draws. One per type is the contract: a second informer for a type doubles the
// watch load and the memory, and the pattern's whole argument is that the cost is per type.
//
// Secrets are absent from the set and from the lister accessors in cache.go. They were a seventh
// until WP32: the Role grants them through resourceNames rules, a collection LIST has an empty
// resource name and so matches none of them, and the informer's LIST was Forbidden from the first
// start — see wireInformers for the full account. WP74 serves the three watched names from three
// name-scoped informers beside this struct (secretInformers); GetSecret is the only reader.
type Informers struct {
	Pods                   corev1informers.PodInformer
	Services               corev1informers.ServiceInformer
	ConfigMaps             corev1informers.ConfigMapInformer
	Events                 corev1informers.EventInformer
	PersistentVolumeClaims corev1informers.PersistentVolumeClaimInformer
	StatefulSets           appsv1informers.StatefulSetInformer
}

// Synced reports HasSynced per resource type, keyed by the same names the cmxweb_cache_objects
// metric uses (observability.md §1.2), so /readyz can answer 503 and name the lagging informer.
//
// The typed informers (PodInformer, ConfigMapInformer, …) expose sync state through their embedded
// SharedIndexInformer, so every entry goes through .Informer(): that is also the object whose
// Indexer the read path in cache.go queries.
func (i Informers) Synced() map[string]bool {
	return map[string]bool{
		"pods":                   i.Pods.Informer().HasSynced(),
		"services":               i.Services.Informer().HasSynced(),
		"configmaps":             i.ConfigMaps.Informer().HasSynced(),
		"events":                 i.Events.Informer().HasSynced(),
		"persistentvolumeclaims": i.PersistentVolumeClaims.Informer().HasSynced(),
		"statefulsets":           i.StatefulSets.Informer().HasSynced(),
	}
}

// AllSynced reports whether every informer has synced — the /readyz condition, which data-flow.md
// §2 states as "503 until every informer reports HasSynced()", not "until the first one does".
func (i Informers) AllSynced() bool {
	for _, ok := range i.Synced() {
		if !ok {
			return false
		}
	}
	return true
}

// Client is the assembled Kubernetes surface: the typed clientset, the namespace-scoped informer
// factory, the six informers, and the cache they populate. One instance is built in main.go and
// shared by every handler.
type Client struct {
	cfg     Config
	restCfg *rest.Config

	// newExecutor dials the pods/exec subresource; defaultExecutorFactory is the real SPDY dialer
	// and the field exists so a test can hand in a fake executor (write.go:executorFactory).
	newExecutor executorFactory

	clientset kubernetes.Interface

	// fan is the informer set across the managed namespace set: one factory per namespace, the six
	// typed informers of each as an Informers struct, and the flat store list Start waits on
	// (informers.go:newFan). c.fan.sets[c.cfg.Namespace] is the manager's own namespace's set.
	fan informerFan

	// secretInformers holds one name-scoped Secret informer per (namespace, name) pair — the
	// watchedSecretNames set (informers.go) crossed with the managed namespace set — built beside
	// the factory rather than through it: the factory dedupes one informer per Go type, and three
	// differently-filtered Secret informers sharing a factory collapse into one. They are
	// deliberately not in Informers — /readyz keeps the six — so a Forbidden on the scoped set
	// degrades GetSecret to its by-name GET instead of re-running WP32's hang. See
	// wireSecretInformers.
	secretInformers map[secretTarget]corev1informers.SecretIndexInformer

	// names maps each informer's Go type onto the resource name used by cmxweb_cache_objects and
	// the /readyz body, so client-go's WaitForCacheSync result can be reported in the app's own
	// vocabulary instead of "k8s.io/api/core/v1.Pod".
	names map[reflect.Type]string

	// generation counts informer deltas. api.md §1.5 derives a resource's ETag from "informer
	// generation + content hash", so the counter has to exist before any handler computes one.
	generation atomic.Uint64

	mu      sync.Mutex
	started bool
	log     *slog.Logger
}

// New builds the clientset and the six informers from cfg. It does not start them — Start does —
// so main.go can finish wiring and open the listener before the first LIST lands.
func New(cfg Config) (*Client, error) {
	cfg = cfg.Normalize()
	restCfg, err := cfg.RESTConfig()
	if err != nil {
		return nil, err
	}
	cs, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("kube: clientset: %w", err)
	}
	return newClient(cfg, restCfg, cs)
}

// NewWithClientset builds the informers and cache around an existing clientset: the seam tests use
// (k8s.io/client-go/kubernetes/fake) and the seam M3 needs to build a Client without a cluster.
//
// The rest.Config is rebuilt from cfg best-effort: it is needed only by the exec and log
// subresources, and a fake clientset has no transport behind it, so a config error here is not
// fatal — the field stays nil and write.go reports "no rest config" if a caller asks for one.
func NewWithClientset(cfg Config, cs kubernetes.Interface) (*Client, error) {
	if cs == nil {
		return nil, fmt.Errorf("kube: NewWithClientset called with a nil clientset")
	}
	cfg = cfg.Normalize()
	restCfg, _ := cfg.RESTConfig()
	return newClient(cfg, restCfg, cs)
}

// NewWithExecutor is NewWithClientset with the pods/exec dialer named: the seam internal/api uses to
// build a Router whose exec sessions are served by a fake executor, because a fake clientset has no
// SPDY server for NewSPDYExecutor to talk to. Without it the exec half of /ws/exec is only testable
// inside this package, and the endpoint that exists to serve it is not testable at all.
func NewWithExecutor(
	cfg Config,
	cs kubernetes.Interface,
	exec func(*rest.Config, string, *url.URL) (remotecommand.Executor, error),
) (*Client, error) {
	if cs == nil {
		return nil, fmt.Errorf("kube: NewWithExecutor called with a nil clientset")
	}
	if exec == nil {
		return nil, fmt.Errorf("kube: NewWithExecutor called with a nil executor")
	}
	cfg = cfg.Normalize()
	restCfg, _ := cfg.RESTConfig()
	return newClientWithExecutor(cfg, restCfg, cs, exec)
}

// newClient is the shared body of both constructors: one factory, one informer set, one attach.
func newClient(cfg Config, restCfg *rest.Config, cs kubernetes.Interface) (*Client, error) {
	return newClientWithExecutor(cfg, restCfg, cs, defaultExecutorFactory)
}

// newClientWithExecutor is newClient with the exec dialer supplied rather than defaulted.
func newClientWithExecutor(cfg Config, restCfg *rest.Config, cs kubernetes.Interface, exec executorFactory) (*Client, error) {
	fan, names, err := newFan(cs, cfg)
	if err != nil {
		return nil, err
	}
	c := &Client{
		cfg:             cfg,
		restCfg:         restCfg,
		newExecutor:     exec,
		clientset:       cs,
		fan:             fan,
		secretInformers: wireSecretInformers(cs, cfg),
		names:           names,
		log:             logx.Named(nil, logx.LoggerKube),
	}
	// Handlers attach before Start so the very first LIST's deltas are counted; attaching after the
	// factory runs would miss the initial batch and leave the ETag counter at zero.
	if err := c.attachHandlers(); err != nil {
		return nil, err
	}
	return c, nil
}

// Config returns the normalised configuration the client was built with.
func (c *Client) Config() Config { return c.cfg }

// RESTConfig exposes the rest.Config to the exec and log subresources, which build their own
// transport from it (remotecommand takes a rest.Config, not a clientset).
func (c *Client) RESTConfig() *rest.Config { return c.restCfg }

// Clientset exposes the typed client for the write path. Reads go through the cache: a handler that
// reaches for the clientset to read is the pattern this package exists to prevent. The one read that
// does reach for it is GetSecret's fallback (cache.go) — a by-name GET of one of three Secrets, for
// a name the scoped watch does not cover or has not synced yet.
func (c *Client) Clientset() kubernetes.Interface { return c.clientset }

// Informers exposes the six informers of the manager's own namespace, and through them their
// Listers and Indexers. The whole set — every namespace Config.Namespaces names — is the fan
// behind them; this accessor is the single-namespace view the M8-era callers were written against.
func (c *Client) Informers() Informers { return c.fan.sets[c.cfg.Namespace] }

// Generation returns the informer delta counter — the first half of an ETag (api.md §1.5).
func (c *Client) Generation() uint64 { return c.generation.Load() }

// Start runs the shared informer factory and blocks until every informer has synced or ctx is
// cancelled. main.go calls it before the listener opens, which is what lets /readyz answer 503
// during the first LIST instead of serving an empty dashboard as truth.
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return nil
	}
	c.started = true
	c.mu.Unlock()

	// StartWithContext does not block, and client-go warns that calling it from a goroutine races
	// with the wait below — so each factory runs inline here and the wait follows it in program
	// order. One factory per namespace (newFan), each started the same way.
	for _, factory := range c.fan.factories {
		factory.StartWithContext(ctx)
	}

	// The scoped Secret informers run beside the factories, not inside them: one goroutine each, and
	// the wait below does not include them. That exclusion is the graceful-degradation path —
	// GetSecret answers from the by-name GET until each informer syncs, so a slow or Forbidden
	// scoped watch delays the cache, never the readiness gate.
	for _, secretInf := range c.secretInformers {
		secretInf := secretInf
		go func() { secretInf.RunWithContext(ctx) }()
	}

	// Wait without polling. The two client-go waits differ by exactly this: the factory's own
	// WaitForCacheSyncWithContext collects HasSyncedChecker() DoneCheckers and calls cache.WaitFor
	// — "Wait for informers to sync, without polling" — while the free WaitForCacheSync polls at
	// syncedPollPeriod (100ms), and its first poll lands before an informer's initial List has run
	// on any fast client. On a fake clientset that is every call, so the polling form costs a full
	// poll period per Start and every api-package fixture pays it. cache.WaitFor blocks on the
	// informer's own done channel instead and returns the moment the last informer syncs.
	syncCheckers := make([]cache.DoneChecker, 0, len(c.fan.stores))
	for _, ni := range c.fan.stores {
		syncCheckers = append(syncCheckers, ni.informer.HasSyncedChecker())
	}
	if !cache.WaitFor(ctx, "" /* no logging */, syncCheckers...) {
		for _, ni := range c.fan.stores {
			if !ni.informer.HasSynced() {
				return fmt.Errorf("kube: informer %s did not sync: %w", ni.name, ctx.Err())
			}
		}
		return fmt.Errorf("kube: informers did not sync: %w", ctx.Err())
	}
	c.log.Info("informers synced", slog.Any("namespaces", c.cfg.Namespaces),
		slog.Duration("resync", c.cfg.Resync))
	return ctx.Err()
}

// HasSynced is the /readyz condition: every informer of every namespace in the set has synced.
func (c *Client) HasSynced() bool {
	for _, set := range c.fan.sets {
		if !set.AllSynced() {
			return false
		}
	}
	return true
}

// Synced is the per-type breakdown for the /readyz body and the cmxweb_cache_objects gauge. Across
// the set a type is synced when every namespace's informer for it has synced.
func (c *Client) Synced() map[string]bool {
	out := c.fan.sets[c.cfg.Namespace].Synced()
	for ns, set := range c.fan.sets {
		if ns == c.cfg.Namespace {
			continue
		}
		for resource, ok := range out {
			out[resource] = ok && set.Synced()[resource]
		}
	}
	return out
}
