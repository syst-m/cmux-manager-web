package api

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/kube"
)

// sessions.go — api.md §4, the largest resource group in the spec: 17 paths under /api/v1/sessions.
//
// Two of them are implemented against real data today, because everything they need already exists:
// the informer cache (internal/kube) holds pods, and the spec's list and detail projections are pure
// functions over a Pod. The other fifteen are declared here with 501 bodies and a note naming the
// dependency each one is waiting on — the spec's own §4.3-§4.8 need the collector, the committed
// manifest checkout, or the exec/log plumbing, and M3 fills those bodies without touching a signature.
//
// The projection lives here rather than in internal/kube because dto is the API's vocabulary and kube
// deliberately does not import it: a Pod has no notion of a "session", and the mapping from one to the
// other is exactly the kind of decision that should be visible in the package that owns the wire shape.

// ——— list and detail (implemented) ———

// handleSessions is GET /api/v1/sessions (api.md §4.1): the cached pods, projected and paginated.
//
// The read is a cache read — one LIST at startup plus a WATCH, not a LIST per request — which is the
// failure architecture.md §3's informer pattern exists to prevent.
func (r *Router) handleSessions(w http.ResponseWriter, req *http.Request) {
	pods, err := r.deps.Kube.ListPods()
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	f := parseSessionFilter(req.URL.Query())
	items := make([]dto.SessionSummary, 0, len(pods))
	for _, pod := range pods {
		summary := r.sessionSummary(pod)
		if !f.matches(summary) {
			continue
		}
		items = append(items, summary)
	}
	sortSessions(items, req.URL.Query().Get("sort"))

	total := len(items)
	n := limit(req)
	if n > total {
		n = total
	}
	body := dto.SessionList{
		Items:      items[:n],
		TotalCount: int64(total),
		NextCursor: cursor(total, n),
	}
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleSession is GET /api/v1/sessions/{id} (api.md §4.2): the list projection plus conditions,
// volumes, config/secret refs, owner refs, the image tag-and-digest pair, and the persistence note.
func (r *Router) handleSession(w http.ResponseWriter, req *http.Request) {
	pod, err := r.deps.Kube.GetPod(pathParam(req, "id"))
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "session", pathParam(req, "id"))
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, r.sessionDetail(pod))
}

// ——— the fifteen routes whose data is not in the cache yet ———

// handleSessionEvents is GET …/events (api.md §4.3). kube.EventsForPod already returns the cached
// Event objects the response is built from; the body is M3's, and dto.EventList is its shape.
func (r *Router) handleSessionEvents(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionContainers is GET …/containers (api.md §4.3): the per-container status list, which is
// a projection of pod.Status.ContainerStatuses onto dto.ContainerStatusResponse.
func (r *Router) handleSessionContainers(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionStats is GET …/stats (api.md §4.3): cpu/memory/network/disk for one session. The
// numbers come from the collector (api.md §11), so this handler is a named-query call plus the
// degraded-vs-503 rule §11.3 defines — the same shape handleQuery already implements.
func (r *Router) handleSessionStats(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleSessionMetrics is GET …/metrics (api.md §4.6): the sparkline series for one session, i.e.
// QueryNamedRange over the session's pod (collector.QueryNamedWindow is the helper it wants).
func (r *Router) handleSessionMetrics(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionConnect is GET …/connect (api.md §4.4): the ssh/in-cluster/knownHosts block. The list
// already inlines the same connect pair, so the projection exists; what is missing is the v1.1
// wsLease field, which needs the lease issuer's answer for this session.
func (r *Router) handleSessionConnect(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionDrift is GET …/drift (api.md §4.5): live pod/StatefulSet spec vs the committed
// manifest, read from the pinned ade-sandbox checkout the spec assumes ships in the image. The
// comparison — and its `ignored` allowlist — is a body of work the spec describes in full and M3 owns.
func (r *Router) handleSessionDrift(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleSessionConfig is GET …/config (api.md §4.7): the session's own env/files view, the
// per-session twin of the namespace surface in config.go.
func (r *Router) handleSessionConfig(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionLogs is GET …/logs (api.md §5): a bounded pods/log read with tail/container/since/
// previous. kube.PodLogs(kube.PodLogsRequest{…}) already returns the stream and the line-splitting
// rules are in §5; the body is a read plus dto.LogsResponse.
func (r *Router) handleSessionLogs(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleSessionRestart is POST …/restart (api.md §4.8, member): kube.RestartAnnotationPatch +
// PatchStatefulSet, with the §7 idempotency key and the dry-run response.
func (r *Router) handleSessionRestart(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionRollout is POST …/rollout (api.md §4.8): the same patch path with the rollout
// annotation, for a session whose StatefulSet needs a template change applied.
func (r *Router) handleSessionRollout(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionScale is POST …/scale (api.md §4.8, member): kube.ScaleStatefulSet with
// dto.ScaleRequest's replicas, plus the §7 dry-run path.
func (r *Router) handleSessionScale(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleSessionKeys is GET …/keys (api.md §6.1): the session's authorized keys and its host key
// fingerprint, both read off the pod's annotations/secret.
func (r *Router) handleSessionKeys(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleSessionKeysAuthorized is PUT …/keys/authorized (api.md §6.1, member): replace the authorized
// keys, which is a Secret patch plus the §6.1 restart-if-required contract in
// dto.AuthorizedKeyResultRestart.
func (r *Router) handleSessionKeysAuthorized(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionHostKeyRegenerate is POST …/keys/host:regenerate (api.md §6.2, admin): regenerate the
// host key pair, with the known-hosts footgun §6.2 spells out.
func (r *Router) handleSessionHostKeyRegenerate(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// handleSessionSecretReveal is POST …/secrets/{key}:reveal (api.md §12.3, admin): the one endpoint
// allowed to return a secret value, gated on a reason, an expiry, and an audit record. The value is
// read through the cache and never cached itself (§12.3's rule).
func (r *Router) handleSessionSecretReveal(w http.ResponseWriter, req *http.Request) {
	notImplemented(w, req)
}

// ——— the projection ———

// sessionSummary projects a cached Pod onto dto.SessionSummary (api.md §4.1's list shape).
func (r *Router) sessionSummary(pod *corev1.Pod) dto.SessionSummary {
	out := dto.SessionSummary{
		ID:        pod.Name,
		Runtime:   podRuntime(pod),
		State:     podState(pod),
		Ready:     podReady(pod),
		Node:      strPtrIfNotEmpty(pod.Spec.NodeName),
		Resources: podResources(pod),
	}
	if pod.Spec.TerminationGracePeriodSeconds != nil {
		out.TerminationGracePeriodSeconds = *pod.Spec.TerminationGracePeriodSeconds
	}
	for _, cs := range pod.Status.ContainerStatuses {
		out.Restarts += int64(cs.RestartCount)
		if cs.Ready {
			out.ReadyContainers++
		}
	}
	if started := podStartTime(pod); started != "" {
		out.StartedAt = started
	}
	// drift is the §4.5 comparison's answer, and that comparison needs the committed manifest
	// checkout the spec assumes ships in the image. Until it exists the honest value is false — the
	// field is required by the schema, so it ships as a declared default rather than a guess.
	out.Drift = false
	out.Connect = podConnect(pod)
	if r.deps.Kube != nil {
		out.ETag = r.deps.Kube.ETag(pod)
	}
	return out
}

// sessionDetail projects a cached Pod onto dto.SessionDetail — the summary plus everything §4.2 says
// belongs only on the detail page.
func (r *Router) sessionDetail(pod *corev1.Pod) dto.SessionDetail {
	out := dto.SessionDetail{SessionSummary: r.sessionSummary(pod)}
	if pod.Status.PodIP != "" {
		ip := pod.Status.PodIP
		out.PodIP = &ip
	}
	for _, c := range pod.Status.Conditions {
		out.Conditions = append(out.Conditions, dto.SessionCondition{
			Type:               string(c.Type),
			Status:             string(c.Status),
			Reason:             strPtrIfNotEmpty(c.Reason),
			Message:            strPtrIfNotEmpty(c.Message),
			LastTransitionTime: rfc3339(c.LastTransitionTime.Time),
		})
	}
	for _, v := range pod.Spec.Volumes {
		vol := dto.SessionVolume{Name: v.Name}
		switch {
		case v.PersistentVolumeClaim != nil:
			vol.Claim = strPtrIfNotEmpty(v.PersistentVolumeClaim.ClaimName)
			vol.Size = r.volumeSize(v.PersistentVolumeClaim.ClaimName)
		case v.Secret != nil:
			vol.MountPath = strPtrIfNotEmpty(firstMountPath(pod, v.Name))
		case v.ConfigMap != nil:
			vol.MountPath = strPtrIfNotEmpty(firstMountPath(pod, v.Name))
		}
		out.Volumes = append(out.Volumes, vol)
		if v.Secret != nil {
			out.SecretRefs = append(out.SecretRefs, r.secretRef(pod.Namespace, v.Secret.SecretName))
		}
		if v.ConfigMap != nil {
			out.ConfigMapRefs = append(out.ConfigMapRefs, v.ConfigMap.Name)
		}
	}
	for _, c := range pod.Spec.Containers {
		for _, ef := range c.EnvFrom {
			if ef.ConfigMapRef != nil {
				out.ConfigMapRefs = append(out.ConfigMapRefs, ef.ConfigMapRef.Name)
			}
			if ef.SecretRef != nil {
				out.SecretRefs = append(out.SecretRefs, r.secretRef(pod.Namespace, ef.SecretRef.Name))
			}
		}
	}
	for _, o := range pod.OwnerReferences {
		out.OwnerRefs = append(out.OwnerRefs, dto.OwnerRef{
			Kind: o.Kind, Name: o.Name, UID: strPtrIfNotEmpty(string(o.UID)),
		})
	}
	if len(pod.Spec.Containers) > 0 {
		out.ImageRef = splitImage(pod.Spec.Containers[0].Image)
		out.Persistence = podPersistence(pod)
	}
	return out
}

// managerName is the manager's own app.kubernetes.io/name value, the one name documented in
// deployment.md §6.1 and carried by every pod it deploys. It is excluded from the runtime
// vocabulary by name: its leading segment is "cmux", so the segment rule below would otherwise
// classify the manager as a machine — WP21's original bug, read from the other side.
const managerName = "cmux-manager-web"

// runtimeOfSegment answers "cmux or orca" for a name or image base by reading its leading segment —
// everything before the first "-" — and returning that segment when it is exactly "cmux" or "orca".
// Machine names are an open vocabulary (the fixture cluster alone carries cmux-dev, cmux-web,
// cmux-api and orca-ml), so the vocabulary is the segment, not a closed list of full names: the
// segment must equal a runtime exactly, which is why this is a comparison and not the substring
// test that started WP21 — and not WP21's four-entry map, which replaced too loose with too tight.
func runtimeOfSegment(name string) string {
	segment := name
	if i := strings.Index(segment, "-"); i >= 0 {
		segment = segment[:i]
	}
	switch segment {
	case "cmux", "orca":
		return segment
	default:
		return ""
	}
}

// podRuntime answers "cmux or orca" the way data-flow.md §3's table orders it: the
// app.kubernetes.io/name label first, read by its leading segment through runtimeOfSegment, and the
// container image — same rule, on its base — only as the fallback for a pod that carries no name
// label at all. The label comes first because it is what the kube cache's session selector matches
// on, and the image alone cannot separate a session from the manager's own pod.
//
// Two WP27/F-12 corrections:
//
//   - The manager exclusion is prefix-aware. It used to test `name == managerName`, so
//     cmux-manager-web-2 — a second manager, a renamed install's replica — classified as a cmux
//     machine and podConnect offered it an ssh endpoint. Anything under the manager's name is the
//     manager.
//   - The name is case-folded here, once, before both the exclusion and the segment read. The
//     classification decision the audit left open is settled this way: `CMUX-x` is folded to
//     `cmux-x` and classifies as cmux rather than being rejected, because a runtime label that
//     differs from its lowercase twin only in case is a typo of it, not a different machine.
//     The decision (fold, not reject) is recorded in
//     pen/2026-12-20-cmux-manager-web/proofs/fuzz/runtimeofsegment.tsv.
func podRuntime(pod *corev1.Pod) string {
	name, labelled := pod.Labels["app.kubernetes.io/name"]
	if !labelled {
		image := firstImage(pod)
		if image == "" {
			return ""
		}
		base := image
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		base = strings.SplitN(base, ":", 2)[0]
		if i := strings.Index(base, "@"); i >= 0 {
			base = base[:i]
		}
		name = base
	}
	name = strings.ToLower(name)
	if name == managerName || strings.HasPrefix(name, managerName+"-") {
		return ""
	}
	return runtimeOfSegment(name)
}

// podState maps a pod phase onto the spec's lowercase state string (openapi's SessionSummary.state:
// "running, pending, terminated, …"). A pod that is Running but not ready is reported as running —
// the `ready` boolean is what distinguishes the two, and inventing a "starting" state would put a
// value on the wire the schema does not define.
func podState(pod *corev1.Pod) string {
	if pod.DeletionTimestamp != nil {
		return "terminating"
	}
	return strings.ToLower(string(pod.Status.Phase))
}

// podReady is the AND over the container statuses, which is what kubelet's own readiness means and
// what the spec's `ready` boolean carries.
func podReady(pod *corev1.Pod) bool {
	if len(pod.Status.ContainerStatuses) == 0 {
		return pod.Status.Phase == corev1.PodRunning
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if !cs.Ready {
			return false
		}
	}
	return true
}

// podResources reads the first container's requests and limits, the pair §4.1's example shows. A
// multi-container pod reports the app container's numbers, which is the reading the spec's single
// requests/limits pair implies.
func podResources(pod *corev1.Pod) dto.Resources {
	var out dto.Resources
	if len(pod.Spec.Containers) == 0 {
		return out
	}
	c := pod.Spec.Containers[0]
	if v, ok := c.Resources.Requests[corev1.ResourceCPU]; ok {
		out.Requests.CPU = v.String()
	}
	if v, ok := c.Resources.Requests[corev1.ResourceMemory]; ok {
		out.Requests.Memory = v.String()
	}
	if v, ok := c.Resources.Limits[corev1.ResourceCPU]; ok {
		out.Limits.CPU = v.String()
	}
	if v, ok := c.Resources.Limits[corev1.ResourceMemory]; ok {
		out.Limits.Memory = v.String()
	}
	return out
}

// dnsNameish is the character set a pod name or namespace may put into a URL: F-12's gate on
// podConnect's ws branch. pod.Name lands inside `http://<name>.<namespace>.svc.cluster.local`,
// and the informer cache answers whatever the API server holds — a name forged with a `;`, a quote
// or a space would reshape the URL every caller renders. Deliberately a character set and not a
// full RFC 1123 grammar: the fix is against metacharacters that re-shape the host, not against
// every cosmetic name shape (an orca pod named `orca-` still gets its URL).
var dnsNameish = regexp.MustCompile(`^[a-z0-9.-]+$`)

// podConnect inlines the connect pair in the list, which §4.1 says is deliberate ("the Connect panel
// on the list page costs zero extra requests"). A cmux session has an ssh endpoint on the pod IP and
// no ws one until v1.1's lease exists; an orca session is the mirror image — no ssh, an in-cluster ws
// URL on its service port.
//
// WP27/F-12: both fields are cluster data written back into the connect pair, so both are validated
// before use — the PodIP through netip.ParseAddr (a pod with no usable address gets no ssh
// endpoint rather than `cmux@<anything>:2222`), and the name and namespace through dnsNameish on
// the ws branch. A failed validation drops that half of the pair; the pair stays optional per
// endpoint, exactly as an absent PodIP already made it.
func podConnect(pod *corev1.Pod) dto.SessionListConnect {
	var out dto.SessionListConnect
	switch podRuntime(pod) {
	case "cmux":
		if ip, err := netip.ParseAddr(pod.Status.PodIP); err == nil && !ip.IsUnspecified() {
			ssh := fmt.Sprintf("cmux@%s:%d", pod.Status.PodIP, cmuxSSHPort)
			out.SSH = &ssh
		}
	case "orca":
		if dnsNameish.MatchString(pod.Name) && dnsNameish.MatchString(pod.Namespace) {
			ws := fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", pod.Name, pod.Namespace, orcaWSPort)
			out.WS = &ws
		}
	}
	return out
}

// The two ports §4.4's in-cluster block names: cmux's sshd on 2222 (7777 is the lease port, which is
// internal/lease's constant) and orca's gateway on 6768.
const (
	cmuxSSHPort = 2222
	orcaWSPort  = 6768
)

// podStartTime is the earliest container start, which is the timestamp §4.1's startedAt carries; a
// pod with no running container falls back to the pod's own startTime.
func podStartTime(pod *corev1.Pod) string {
	var earliest *string
	for i := range pod.Status.ContainerStatuses {
		cs := pod.Status.ContainerStatuses[i]
		if cs.State.Running == nil {
			continue
		}
		if s := rfc3339(cs.State.Running.StartedAt.Time); s != "" {
			if earliest == nil || s < *earliest {
				earliest = &s
			}
		}
	}
	if earliest != nil {
		return *earliest
	}
	if pod.Status.StartTime != nil {
		return rfc3339(pod.Status.StartTime.Time)
	}
	return ""
}

// firstImage is the app container's image string, the discriminator podRuntime reads.
func firstImage(pod *corev1.Pod) string {
	if len(pod.Spec.Containers) == 0 {
		return ""
	}
	return pod.Spec.Containers[0].Image
}

// splitImage turns "registry/repo:tag@sha256:abc…" into the tag-and-digest pair §4.2 requires: "the
// tag is a claim and the digest is evidence", so both ship.
func splitImage(image string) dto.ImageRef {
	var out dto.ImageRef
	name := image
	if i := strings.Index(name, "@"); i >= 0 {
		out.Digest = name[i+1:]
		name = name[:i]
	}
	// The tag is what follows the last colon — guarded against a registry:port, which is a colon
	// followed by a path segment rather than by the end of the string.
	if i := strings.LastIndex(name, ":"); i >= 0 && !strings.Contains(name[i+1:], "/") {
		out.Tag = name[i+1:]
	}
	return out
}

// podPersistence is §4.2's renderable persistence note: what survives a rebuild and what does not.
// The mounts answer the first half; the second is the spec's own sentence, shipped verbatim because
// inventing a per-runtime phrasing is not this layer's call.
func podPersistence(pod *corev1.Pod) dto.SessionPersistence {
	out := dto.SessionPersistence{Resets: "everything else in $HOME"}
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim == nil {
			continue
		}
		for _, c := range pod.Spec.Containers {
			for _, m := range c.VolumeMounts {
				if m.Name == v.Name && m.MountPath != "" {
					out.Survives = append(out.Survives, m.MountPath)
				}
			}
		}
	}
	return out
}

// secretRef projects a Secret onto dto.SecretRef — name, fingerprint, byte length, last modified —
// which is §12.3's redaction rule applied to a reference: the value never appears, so an ETag over a
// Secret-bearing response cannot become a per-value oracle.
func (r *Router) secretRef(namespace, name string) dto.SecretRef {
	ref := dto.SecretRef{Name: name}
	if r.deps.Kube == nil || name == "" {
		return ref
	}
	secret, err := r.deps.Kube.GetSecret(name)
	if err != nil || (namespace != "" && secret.Namespace != namespace) {
		return ref
	}
	// The fingerprint covers the whole data map, not one value: §12.3's rule is that a Secret-bearing
	// response exposes a fingerprint instead of values, and a per-key hash would leak which keys share
	// a value. The bytes are concatenated in sorted-key order so the hash is stable across map
	// iteration, and the key is part of the hashed input so renaming a key changes the fingerprint.
	keys := make([]string, 0, len(secret.Data))
	for k := range secret.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// The capacity is exact — every key name, its separator, its value and that value's length are all
	// known before the loop — so the appends never reallocate.
	var size int64
	capacity := 0
	for _, k := range keys {
		size += int64(len(secret.Data[k]))
		capacity += len(k) + 1 + len(secret.Data[k]) + 1
	}
	blob := make([]byte, 0, capacity)
	for _, k := range keys {
		blob = append(blob, k...)
		blob = append(blob, 0)
		blob = append(blob, secret.Data[k]...)
		blob = append(blob, 0)
	}
	ref.Fingerprint = kube.Fingerprint(blob)
	ref.ByteLength = &size
	if !secret.CreationTimestamp.IsZero() {
		ref.LastModified = rfc3339(secret.CreationTimestamp.Time)
	}
	return ref
}

// volumeSize reads a PVC's requested size off the cache for the volumes list. It is a method rather
// than a (client, claim) pair so every cache read in this file goes through the same Deps.
func (r *Router) volumeSize(claim string) dto.Quantity {
	if r.deps.Kube == nil || claim == "" {
		return ""
	}
	pvc, err := r.deps.Kube.GetPersistentVolumeClaim(claim)
	if err != nil {
		return ""
	}
	if q, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
		return q.String()
	}
	return ""
}

// firstMountPath is where a named volume is mounted first, the field §4.2's volumes[] carries.
func firstMountPath(pod *corev1.Pod, volume string) string {
	for _, c := range pod.Spec.Containers {
		for _, m := range c.VolumeMounts {
			if m.Name == volume {
				return m.MountPath
			}
		}
	}
	return ""
}

// ——— filter and sort (api.md §4.1's params) ———

// sessionFilter is the parsed `filter` parameter: runtime=cmux, state=running, drift=true, each
// repeatable in the spec's phrasing and ANDed together.
type sessionFilter struct {
	runtime string
	state   string
	drift   *bool
}

// parseSessionFilter reads the `filter` query values. An unrecognised key is ignored rather than a
// 400: the spec's param list is closed but a client sending `label=x` should get a list, not an error
// the way a strict parser would produce.
func parseSessionFilter(q url.Values) sessionFilter {
	var f sessionFilter
	for _, raw := range q["filter"] {
		key, value, ok := strings.Cut(raw, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "runtime":
			f.runtime = value
		case "state":
			f.state = value
		case "drift":
			if b, err := strconv.ParseBool(value); err == nil {
				f.drift = &b
			}
		}
	}
	return f
}

// matches applies the filter to one projected session.
func (f sessionFilter) matches(s dto.SessionSummary) bool {
	if f.runtime != "" && s.Runtime != f.runtime {
		return false
	}
	if f.state != "" && s.State != f.state {
		return false
	}
	if f.drift != nil && s.Drift != *f.drift {
		return false
	}
	return true
}

// sortSessions applies the `sort` parameter (name|state|restarts|startedAt, `-` prefix for
// descending). The default is name ascending, which is the order the spec's example shows and the only
// stable one — an unsorted cache read returns map order.
func sortSessions(items []dto.SessionSummary, sortKey string) {
	desc := strings.HasPrefix(sortKey, "-")
	key := strings.TrimPrefix(sortKey, "-")
	if key == "" {
		key = "name"
	}
	less := func(a, b dto.SessionSummary) bool {
		switch key {
		case "state":
			if a.State != b.State {
				return a.State < b.State
			}
			return a.ID < b.ID
		case "restarts":
			if a.Restarts != b.Restarts {
				return a.Restarts < b.Restarts
			}
			return a.ID < b.ID
		case "startedAt":
			if a.StartedAt != b.StartedAt {
				return a.StartedAt < b.StartedAt
			}
			return a.ID < b.ID
		default:
			return a.ID < b.ID
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if desc {
			return less(items[j], items[i])
		}
		return less(items[i], items[j])
	})
}
