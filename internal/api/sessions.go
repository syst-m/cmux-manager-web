package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// sessions.go — api.md §4, the largest resource group in the spec: 17 paths under /api/v1/sessions.
//
// All seventeen are implemented. The first two (the list and the detail) shipped with the package
// because everything they need already exists in the informer cache (internal/kube) and the spec's
// projections are pure functions over a Pod; WP28 filled the fifteen bodies that were left as 501
// stubs, each of which names in its own comment the source it reads — the cache, the collector
// (internal/collector, api.md §11), or the kube write layer — because that source is what the route
// exists to expose. The only session route still not answered here is the streaming one, /ws/logs,
// which lives in ws.go.
//
// The projection lives here rather than in internal/kube because dto is the API's vocabulary and kube
// deliberately does not import it: a Pod has no notion of a "session", and the mapping from one to the
// other is exactly the kind of decision that should be visible in the package that owns the wire shape.

// ——— list and detail (implemented) ———

// sessionScope resolves the caller's tenancy scope (M8/WP101): the set of namespaces their grant
// set names, and nothing else — a non-nil set *is* the "scoped" answer. Scoped means a resolved
// subject that is authenticated and not an admin, which is exactly the population
// auth.Config.Grants attached the set to per request: an admin passes every namespace they can see,
// and an anonymous (--auth off) caller has no grants to scope by. A member's session list is the
// intersection of the pod set with their grant set; ?namespace= names one of theirs, and a value
// outside it is a 403 on the list and a 404 by id (the enumeration-oracle ruling: the list is the
// surface that may say "that namespace is not yours", the {id} route may only say "no such
// session", so a probe cannot walk the cluster through a denial). The 403 rule binds only the
// scoped population — for an admin the same parameter is a plain namespace filter, not a scoped
// one (the WP101 review's D), so a nil scope never exempts it.
func (r *Router) sessionScope(req *http.Request) map[string]bool {
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		return nil
	}
	return r.sessionScopeFor(sub)
}

// sessionScopeFor is sessionScope's ruling over an already-resolved subject. It exists because
// F140's live-stream closures need the scope at points a request no longer exists (a 2 s poll fires
// after the handler's connect returned), so the handleWSLive handler resolves the subject once and
// hands it here rather than re-deriving the scope from a request the poll never had. The ruling is
// byte-for-byte the one above — nil for an unauthenticated subject, an admin, or a Router assembled
// without auth (the test shape); the grant set for everyone else.
func (r *Router) sessionScopeFor(sub auth.Subject) map[string]bool {
	if !sub.Authenticated() || sub.Role == auth.RoleAdmin {
		return nil
	}
	set := make(map[string]bool, len(sub.Namespaces))
	for _, ns := range sub.Namespaces {
		set[ns] = true
	}
	return set
}

// handleSessions is GET /api/v1/sessions (api.md §4.1): the cached pods, projected and paginated.
//
// The read is a cache read — one LIST at startup plus a WATCH, not a LIST per request — which is the
// failure architecture.md §3's informer pattern exists to prevent.
//
// M8 added the tenancy scoping: a member's list is the intersection of the pod set with their grant
// set, and ?namespace= (the M8 parameter — `filter=` is not extended for it) asks for exactly one
// namespace, answered 403 when it falls outside the caller's set. The 403 rule is the member's: an
// admin is never scoped, so for an admin the parameter is a plain filter — the WP101 review's D,
// which moved it out of the scope branch. Before D an admin asking ?namespace=staging got every
// namespace, and a spec parameter docs/api.md already documented was invisible to the handler's
// only population that could not be turned away by it.
func (r *Router) handleSessions(w http.ResponseWriter, req *http.Request) {
	pods, err := r.deps.Kube.ListPods()
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	scope := r.sessionScope(req)
	nsParam := req.URL.Query().Get("namespace")
	if scope != nil && nsParam != "" && !scope[nsParam] {
		WriteErrorf(w, req, http.StatusForbidden, "forbidden",
			"namespace %q is outside the caller's grant set (§9.2's ?namespace scoping)", nsParam)
		return
	}
	f := parseSessionFilter(req.URL.Query())
	items := make([]dto.SessionSummary, 0, len(pods))
	for _, pod := range pods {
		summary := r.sessionSummary(pod)
		if !f.matches(summary) {
			continue
		}
		// ?namespace= applies to both populations: a member's value has already passed the 403
		// above, and an admin's is a plain narrowing — the two readings of the parameter agree
		// on "exactly this namespace, and only this namespace".
		if nsParam != "" {
			if pod.Namespace != nsParam {
				continue
			}
		} else if scope != nil && !scope[pod.Namespace] {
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
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	_ = writeDTO(w, req, http.StatusOK, r.sessionDetail(req.Context(), pod))
}

// ——— the fifteen §4.3-§6 and §12 routes (WP28) ———
//
// WP28 replaced the fifteen 501 bodies this group shipped with. Each handler below names the source it
// reads — the informer cache, the collector, or the kube write layer — because that source is what the
// route exists to expose. Where an old stub comment and docs/api.md disagreed about what a route does
// (restart's mechanism, the keys response's shape) the doc won, and each of those choices is argued in
// the handler that had to make it; api.md's closing rule is "Where the two disagree, the spec wins".

// sessionPod resolves the {id} a session route addresses and answers the two error branches every one
// of them shares: 404 for an unknown session, the §1.3 envelope for anything else. handleSession used
// to inline them and the fifteen stubs each re-derived them from pathParam, which is how one 404
// wording ("no session named %q") becomes seventeen wordings.
//
// M8 added the third branch to this shared spine: a pod the caller's grant set does not name answers
// 404 — the by-id half of the scoping ruling. Deliberately 404 and not 403: the list route is the
// only surface allowed to say "not yours" (it can already enumerate the set), while a denial on a
// {id} route would confirm the pod exists and leak which namespaces hold sessions.
//
// F109 added a fourth resolution step — not a third outcome — and it answers with the *same* two
// errors the first one does: a name that is not a pod but is the StatefulSet that owns one resolves
// to that pod. The write half of this route
// family already takes the set's name — POST /api/v1/sessions/{id} provisions `cmux-wp108-1`, and
// Kubernetes names the pod it materialises `cmux-wp108-1-0` — so before F109 the API accepted a
// machine's name to create it and refused that same name to read it. The wizard's success path
// navigated to the name it had just posted and landed on an ErrorPanel.
//
// The arm is deliberately *not* an existence check. It reads the pod at `<id>-0` and nothing else:
// no StatefulSet lookup, no enumeration, no second answer to scope. A pod named `<id>-0` belongs to
// the set `<id>` by the StatefulSet naming rule alone, so the read cannot invent a machine — and
// because the not-found branch below is the same `notFound(w, req, "session", id)` the bare name
// would have taken, and the scope check runs against the resolved pod's namespace exactly as before,
// the by-id ruling is untouched: a scoped member's "not yours" is still one 404 for the set's name
// and one for the pod's, never a 403 that confirms the set exists.
func (r *Router) sessionPod(w http.ResponseWriter, req *http.Request) (*corev1.Pod, bool) {
	id := pathParam(req, "id")
	// F109: the id named a StatefulSet, not a pod. resolvePod tries the ordinal the set owns before
	// declaring the machine absent — and the *caller's* id is carried into every error below, so the
	// 404 names what was asked for, not the pod that answered.
	pod, err := r.resolvePod(id)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "session", id)
			return nil, false
		}
		WriteAuthError(w, req, err)
		return nil, false
	}
	if scope := r.sessionScope(req); scope != nil && !scope[pod.Namespace] {
		notFound(w, req, "session", id)
		return nil, false
	}
	return pod, true
}

// resolvePod is the name resolution itself, with none of sessionPod's response writing: read a machine
// by either of the two spellings this API accepts — the bare name, then the ordinal-0 pod a
// StatefulSet of that name materialises (F109) — and hand back the pod or the error.
//
// It exists because the resolution grew out of the read spine and the writes never followed it.
// handleLeaseIssue, the /ws/exec and /ws/logs handlers, the terminal register and (later) the create's
// conflict probe each inlined `GetPod(name)`, so a machine the wizard provisioned as `cmux-wp108-1`
// could be read by either spelling and leased, terminalled or websocketed only as `cmux-wp108-1-0`
// (F120). The helper is the "one helper they all call" that finding asked for; sessionPod and the
// create's probe were the two that already had it, and both now call this instead of carrying a copy.
//
// It returns the error rather than writing it, on purpose. The callers do not share an error shape:
// a WS handler answers 404 *before* the upgrade, the lease handler answers 404 through notFound, the
// terminal register answers validation_failed because a machine it cannot find is a body problem and
// not a missing row. sessionPod's (w, req) cannot serve those — and calling it from a handler whose
// scope ruling differs would also *add* a by-id scope check that route never had. So the helper
// resolves and returns; each caller keeps its own miss branch, and each still names the caller's own
// string in it, which is what keeps the by-id ruling one answer rather than an oracle.
//
// Like the read spine's arm, this is not an existence check: it reads `<name>-0` and nothing else, so
// it cannot invent a machine, and a name that is neither a pod nor the set owning one comes back
// not-found exactly as the bare read would have answered it.
func (r *Router) resolvePod(name string) (*corev1.Pod, error) {
	pod, err := r.deps.Kube.GetPod(name)
	if err != nil {
		if !kube.IsNotFound(err) {
			return nil, err
		}
		if pod, err = r.deps.Kube.GetPod(statefulSetPod(name)); err != nil && !kube.IsNotFound(err) {
			return nil, err
		}
	}
	return pod, err
}

// handleSessionEvents is GET …/events (api.md §4.3): the cached Event objects for one pod, newest
// first. kube.EventsForPod already filters by involvedObject.name and sorts newest-first — §4.3's
// "newest first" — so the body is the projection onto dto.K8sEvent plus the shared §1.4 page.
func (r *Router) handleSessionEvents(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	events, err := r.deps.Kube.EventsForPod(pod.Name)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	total := len(events)
	n := limit(req)
	if n > total {
		n = total
	}
	body := dto.EventList{
		Items:      make([]dto.K8sEvent, 0, n),
		NextCursor: cursor(total, n),
		TotalCount: int64(total),
	}
	for _, e := range events[:n] {
		body.Items = append(body.Items, dto.K8sEvent{
			Type:           e.Type,
			Reason:         e.Reason,
			Message:        e.Message,
			Count:          int64(e.Count),
			LastTimestamp:  rfc3339(e.LastTimestamp.Time),
			InvolvedObject: dto.K8sEventInvolvedObject{Kind: e.InvolvedObject.Kind, Name: e.InvolvedObject.Name},
		})
	}
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleSessionContainers is GET …/containers (api.md §4.3): the per-container status list, a
// projection of pod.Status.ContainerStatuses onto dto.ContainerStatusResponse.
func (r *Router) handleSessionContainers(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	body := dto.ContainerStatusResponse{SessionID: pod.Name, Containers: []dto.ContainerStatus{}}
	for _, cs := range pod.Status.ContainerStatuses {
		body.Containers = append(body.Containers, containerStatus(pod, cs))
	}
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleSessionStats is GET …/stats (api.md §4.3): the point-in-time cpu/memory read, and §11.3's
// degrade rule rendered into a dto.SessionStats body — which is why it does not call query.go's
// writeQueryError; see queryFailure.
//
// The two numbers come from the collector's session_cpu and session_memory allowlist names. Network and
// disk have no allowlisted name at all (§11.2's session queries include neither), so those two fields
// stay empty rather than being filled from a query the allowlist does not carry — the SPA's "— / — this
// hour" is the honest rendering of that.
func (r *Router) handleSessionStats(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	if r.deps.Collector == nil {
		notImplemented(w, req)
		return
	}
	samples, err := r.sessionSamples(req.Context(), pod.Name, statCPUQuery, statMemoryQuery)
	if err != nil {
		r.writeStatsFailure(w, req, pod, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, dto.SessionStats{
		SessionID: pod.Name,
		TakenAt:   nowString(),
		CPU:       sampleValue(samples[statCPUQuery]),
		Memory:    sampleValue(samples[statMemoryQuery]),
	})
}

// handleSessionMetrics is GET …/metrics (api.md §4.6): the named-query wrapper behind the detail page's
// sparklines — "?range=1h&step=60s", per-container cpu and memory series, "Same degrade semantics".
// collector.QueryNamedWindow is the helper the stub comment named and it is the right one: end is now,
// start is now minus the window, which is what a "1h" range means.
func (r *Router) handleSessionMetrics(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	if r.deps.Collector == nil {
		notImplemented(w, req)
		return
	}
	q := req.URL.Query()
	rangeStr := strings.TrimSpace(q.Get("range"))
	if rangeStr == "" {
		rangeStr = defaultMetricsRange
	}
	window, err := parseDuration(rangeStr)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "range: %v", err)
		return
	}
	stepStr := strings.TrimSpace(q.Get("step"))
	if stepStr == "" {
		stepStr = defaultStepString
	}
	step, err := parseStep(stepStr)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "step: %v", err)
		return
	}
	series := []dto.SessionMetricsResponseSeries{}
	for _, metric := range []string{statCPUQuery, statMemoryQuery} {
		res, err := r.deps.Collector.QueryNamedWindow(req.Context(), metric, pod.Name, window, step)
		if err != nil {
			r.writeMetricsFailure(w, req, pod, rangeStr, stepStr, err)
			return
		}
		series = append(series, metricsSeries(metric, res)...)
	}
	_ = writeDTO(w, req, http.StatusOK, dto.SessionMetricsResponse{
		SessionID: pod.Name, Range: rangeStr, Step: stepStr, Series: series,
	})
}

// handleSessionConnect is GET …/connect (api.md §4.4): the ssh/in-cluster/knownHosts block. The list
// already inlines the same pair (§4.1), so the projection existed; what the stub comment called missing
// is the wsLease field, and that is a version marker rather than a gap — §4.4 puts it in v1.1 ("In v1.1
// it gains "wsLease": {"active": true, "expiresAt": "…"} when a lease (§8) exists"). The field is a
// pointer, so v1 answers with the key absent: minting a lease the v1.1 issuer has not granted would be a
// worse answer than one the spec's own sentence describes.
func (r *Router) handleSessionConnect(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	_ = writeDTO(w, req, http.StatusOK, r.connectResponse(pod))
}

// handleSessionDrift is GET …/drift (api.md §4.5): the live pod/StatefulSet spec vs the committed
// manifest, field by field, plus the ignore list. The body is driftReport's — the same per-session
// projection the `/ws/live` drift resource carries in its items (ws.go), so the two transports serve
// one drift answer the way parseLogLineParts gives the two log parsers one prefix cut (WP66, F19).
func (r *Router) handleSessionDrift(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	report, err := r.driftReport(req.Context(), pod)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, report)
}

// driftReport is §4.5's per-session drift answer: the comparison handleSessionDrift writes and the
// ws/live `drift` resource projects. It is a Router method rather than a handler body because both
// callers need the dto, and one of them has no ResponseWriter.
//
// §4.5 sources the committed side from "a pinned checkout of the ade-sandbox git repo shipped into the
// image" (assumed), and that checkout does not ship — the reason this was the last of the fifteen and the
// hardest. The answer taken here is the manifest the pod was actually built from: its owning StatefulSet's
// pod template, which is the same document §4.5's own field paths ("spec.template.spec.containers[0].
// resources.requests.cpu") are written against, and whose creationTimestamp is the closest thing v1 has to
// a commit time. It is a real comparison against real data and it is not the git comparison; when the
// checkout lands, only the committed side changes.
func (r *Router) driftReport(ctx context.Context, pod *corev1.Pod) (dto.DriftResponse, error) {
	owner := ownerStatefulSet(pod)
	if owner == "" {
		// No owner means no template to compare against. The honest answer is an empty report on a
		// session that exists, not a 404 about a resource the caller never addressed.
		return dto.DriftResponse{
			SessionID: pod.Name, Fields: []dto.DriftField{}, Ignored: driftIgnored,
		}, nil
	}
	ss, err := r.deps.Kube.GetStatefulSet(owner)
	if err != nil {
		// The name-derived owner may name a StatefulSet that does not exist — a pod whose ownerReferences
		// were dropped and whose <name>-<n> set has since been deleted. That is the same "no template to
		// compare against" as an ownerless pod and gets the same empty report: a 404 naming a StatefulSet
		// the caller never addressed reads as "no such session", which here is false.
		if kube.IsNotFound(err) {
			return dto.DriftResponse{
				SessionID: pod.Name, Fields: []dto.DriftField{}, Ignored: driftIgnored,
			}, nil
		}
		return dto.DriftResponse{}, err
	}
	fields, drifted := r.comparePodToTemplate(ctx, pod, ss)
	return dto.DriftResponse{
		SessionID:     pod.Name,
		Drifted:       drifted > 0,
		CommittedAt:   rfc3339(ss.CreationTimestamp.Time),
		DriftedFields: drifted,
		Fields:        fields,
		Ignored:       driftIgnored,
	}, nil
}

// handleSessionConfig is GET …/config (api.md §4.8): the session's env keys, its file blobs, and its
// secret refs — the per-session view of §7's namespace config, with §12.3's fingerprint-not-value rule
// applied to the secret half (r.secretRef is what §4.2 already uses, so the two endpoints cannot disagree
// about a fingerprint).
func (r *Router) handleSessionConfig(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	body := dto.SessionConfig{
		SessionID:  pod.Name,
		Env:        map[string]any{},
		Files:      []dto.ConfigFile{},
		SecretRefs: []dto.SecretRef{},
	}
	// The env half has two sources: keys the pod carries inline on its containers, and the ConfigMaps it
	// references. §4.8's example is the former's content and the pod's refs are how they are found; both
	// are read, and the ConfigMap wins on a collision because it is the documented surface while an inline
	// duplicate is the older shape.
	for _, c := range pod.Spec.Containers {
		for _, e := range c.Env {
			body.Env[e.Name] = e.Value
		}
	}
	for _, name := range configMapNames(pod) {
		cm, err := r.deps.Kube.GetConfigMap(name)
		if err != nil {
			WriteAuthError(w, req, err)
			return
		}
		for _, key := range sortedKeys(cm.Data) {
			if isConfigFileKey(name, key) {
				body.Files = append(body.Files, dto.ConfigFile{
					Name:    key,
					Content: base64.StdEncoding.EncodeToString([]byte(cm.Data[key])),
					Size:    int64(len(cm.Data[key])),
					Mount:   configFileMounts[key],
				})
				continue
			}
			body.Env[key] = cm.Data[key]
		}
	}
	body.SecretRefs = append(body.SecretRefs, r.sessionDetail(req.Context(), pod).SecretRefs...)
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleSessionLogs is GET …/logs (api.md §5): the bounded REST tail whose parameters mirror the WS
// stream's exactly, and the endpoint M3's §5 names by name. kube.PodLogs returns the stream; the body is
// §5's line-splitting rules and dto.LogsResponse:
//
//   - ?container= picks the container, defaulting to the pod's first one — openapi's LogContainer default
//     ("the pod's primary container"), which is also what the SPA's picker selects first, so the two
//     never disagree about which log a bare call reads.
//   - ?tail= caps the lines (default 200) and hitting the cap sets truncated: true — §5's "truncated:
//     true means tail clipped older lines", which is why the answer keeps the newest lines, not the first.
//   - ?since= (RFC 3339, openapi's LogSince format) and ?previous= pass through to the subresource's
//     sinceSeconds and previous parameters.
//   - the stream is read with Timestamps=true, because that prefix is the only source for the ts and
//     stream fields dto.LogLine requires beside the text.
func (r *Router) handleSessionLogs(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	q := req.URL.Query()
	container := strings.TrimSpace(q.Get("container"))
	if container == "" {
		container = firstContainerName(pod)
	}
	tail, err := parseTail(q.Get("tail"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "tail: %v", err)
		return
	}
	since, err := sinceDuration(q.Get("since"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "since: %v", err)
		return
	}
	stream, err := r.deps.Kube.PodLogs(req.Context(), kube.PodLogsRequest{
		Pod:        pod.Name,
		Container:  container,
		Tail:       tail,
		Since:      since,
		Previous:   strings.EqualFold(q.Get("previous"), "true"),
		Timestamps: true,
		LimitBytes: maxLogBytes,
	})
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	// Close is what releases kube's cmxweb_log_streams gauge — the gauge decrements only there, so a
	// handler that returned early after a successful open would leak the stream forever.
	defer func() { _ = stream.Close() }()

	lines, truncated, err := readLogLines(stream, tail)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, dto.LogsResponse{
		SessionID: pod.Name, Container: container, Truncated: truncated, Lines: lines,
	})
}

// handleSessionRestart is POST …/restart (api.md §4.7, member): "Pod delete is `restart`" —
// kube.DeletePod with the pod's own grace period, and the StatefulSet recreates it on the same name and
// identity, which is §4.7's "PVC untouched: ~/workspace survives, everything else in $HOME resets".
//
// The stub comment here named kube.RestartAnnotationPatch + PatchStatefulSet, which is §4.7's *rollout*;
// the body follows the doc's own sentence ("Pod delete is `restart`, StatefulSet patch `rollout`") and the
// annotation patch lives in handleSessionRollout. This is the one place in the file where a comment and the
// doc disagreed about which verb does what, and api.md's closing line is "Where the two disagree, the spec
// wins".
func (r *Router) handleSessionRestart(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	plan := dto.DryRunResponse{
		Action:    "session.restart",
		SessionID: strPtrIfNotEmpty(pod.Name),
		Before:    map[string]any{"phase": podState(pod), "startedAt": strPtrIfNotEmpty(podStartTime(pod))},
		After:     map[string]any{"phase": "pending", "startedAt": nil},
		SideEffects: []string{
			"pod deleted",
			"everything outside the mounted PVCs resets",
		},
		Reversibility: "immediate — the StatefulSet recreates the pod",
	}
	// openapi's restart row carries OQ-3's "a bare POST may answer 428", and §4.7's operator-flagged v1
	// set names scale and host-key regeneration — so restart executes directly and the dry-run half is
	// still honoured.
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if err := r.deps.Kube.DeletePod(req.Context(), pod.Name, pod.Spec.TerminationGracePeriodSeconds); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.finishSessionAction(w, req, pod, plan)
}

// handleSessionRollout is POST …/rollout (api.md §4.7, member): "patches the
// kubectl.kubernetes.io/restartedAt annotation. Same net effect today (single replica); the audit trail
// says which one a human meant, and under v2 multi-replica they diverge genuinely: restart surgical,
// rollout declarative." The patch target is the session's owning StatefulSet, which is what
// kube.RolloutStatefulSet wraps — RestartAnnotationPatch + PatchStatefulSet, the pair the restart stub
// comment named and §4.7 assigns here.
func (r *Router) handleSessionRollout(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	owner, ok := r.sessionOwner(w, req, pod)
	if !ok {
		return
	}
	ss, err := r.deps.Kube.GetStatefulSet(owner)
	if err != nil {
		// §4.7 makes the StatefulSet the object of a rollout, so a missing one is the §1.3 not_found the
		// shared helper words ("no statefulset named cmux-web") — WriteAuthError would answer 500 for it,
		// which reports a server failure for a request that simply named something that is not there.
		if kube.IsNotFound(err) {
			notFound(w, req, "statefulset", owner)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	at := now()
	plan := dto.DryRunResponse{
		Action:    "session.rollout",
		SessionID: strPtrIfNotEmpty(pod.Name),
		Before:    map[string]any{"restartedAt": strPtrIfNotEmpty(ss.Annotations[restartAtAnnotation])},
		After:     map[string]any{"restartedAt": rfc3339(at)},
		SideEffects: []string{
			"statefulset " + owner + " patched",
			"the pod is replaced with a restarted spec",
		},
		Reversibility: "the annotation only moves forward — a rollout is redone, not undone",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	// The patched StatefulSet is the answer to a rollout's "after" side, which the plan already carries
	// (the annotation value the write stamped), so the returned object is not needed here.
	if _, err := r.deps.Kube.RolloutStatefulSet(req.Context(), owner, at); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.finishSessionAction(w, req, pod, plan)
}

// handleSessionScale is POST …/scale (api.md §4.7, member): kube.ScaleStatefulSet with
// dto.ScaleRequest's replicas — "replicas 0 or 1. This is hibernate: the PVC detaches and survives; the
// session returns as the same pod". It is the route the SPA's Pause/Resume button drives, and §4.7 names it
// one of the two v1 actions behind the confirmation gate, so a bare POST answers 428 dry_run_required and
// the write happens on the replay.
func (r *Router) handleSessionScale(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	var body dto.ScaleRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	if body.Replicas < 0 || body.Replicas > 1 {
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed",
			"replicas must be 0 or 1 (§4.7: scale is hibernate, not a replica count)")
		return
	}
	owner, ok := r.sessionOwner(w, req, pod)
	if !ok {
		return
	}
	ss, err := r.deps.Kube.GetStatefulSet(owner)
	if err != nil {
		// The same rule as the rollout: §4.7 makes the StatefulSet the object of a scale, so a missing one is
		// a not_found naming it, not a 500 from WriteAuthError.
		if kube.IsNotFound(err) {
			notFound(w, req, "statefulset", owner)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	plan := dto.DryRunResponse{
		Action:    "session.scale",
		SessionID: strPtrIfNotEmpty(pod.Name),
		Before:    map[string]any{"replicas": ss.Spec.Replicas},
		After:     map[string]any{"replicas": body.Replicas},
		SideEffects: []string{
			"statefulset " + owner + " scaled",
			"the workspace PVC detaches and survives",
		},
		Reversibility: "scale back to 1 to wake it; the pod returns on the same identity",
	}
	if !r.writeGate(w, req, plan, true) {
		return
	}
	if _, err := r.deps.Kube.ScaleStatefulSet(req.Context(), owner, int32(body.Replicas)); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.finishSessionAction(w, req, pod, plan)
}

// handleSessionKeys is GET …/keys (api.md §6.1): the authorized public keys parsed from the
// cmux-ssh-key Secret's `publicKey` entry.
//
// The stub comment promised "the session's authorized keys and its host key fingerprint", and
// dto.KeysResponse has no host-key field — §6.1's shape agrees with the dto ({"secret", "keys[]"}), so the
// host key's fingerprint ships on the regenerate response (§6.3), where the dto does carry one. The doc and
// the dto agree; only the comment overpromised.
func (r *Router) handleSessionKeys(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	name, secret := r.authorizedKeySecret(req.Context(), pod)
	_ = writeDTO(w, req, http.StatusOK, authorizedKeysBody(name, secret))
}

// authorizedKeysBody is the KeysResponse projection §6.1 answers — the keys parsed from the Secret's
// publicKey entry, sorted for a stable ETag. It is factored out of handleSessionKeys so the PUT can
// re-derive the same body and, through etagForBody, the ETag an If-Match precondition compares
// against: the precondition is exact against the representation the client last read, not against
// a cached validator.
func authorizedKeysBody(name string, secret *corev1.Secret) dto.KeysResponse {
	body := dto.KeysResponse{Secret: name, Keys: []dto.AuthorizedKey{}}
	if secret == nil {
		return body
	}
	for _, key := range sortedKeys(secret.Data) {
		if key != sshPublicKeyKey {
			continue
		}
		for _, line := range strings.Split(string(secret.Data[key]), "\n") {
			if ak := authorizedKey(key, line, secret); ak.Fingerprint != "" {
				body.Keys = append(body.Keys, ak)
			}
		}
	}
	return body
}

// handleSessionKeysAuthorized is PUT …/keys/authorized (api.md §6.2, member): "Replaces publicKey in
// cmux-ssh-key. restart: true deletes the pod so sshd re-reads the key — assumed cmuxd-remote/sshd does not
// pick it up live". §6.2's substance is that this turns today's hand-run `kubectl create secret` into an
// audited API call with If-Match protection against the deploy script: the audit half is r.auditAction,
// and the If-Match half (WP41 item 1) is ifMatchMatches against the ETag of the KeysResponse the GET
// carries — mismatch answers §1.3's conflict, the 409 the code table actually holds and the one both
// config PUTs already use; the package brief's "412" is a 409 by another number, because §1.3 has no
// 412 and inventing one here would be the fourth variant the brief says not to.
func (r *Router) handleSessionKeysAuthorized(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	var body dto.AuthorizedKeyRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	if strings.TrimSpace(body.PublicKey) == "" {
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed", "publicKey is required (§6.2)")
		return
	}
	fingerprint := sshFingerprint(body.PublicKey)
	if fingerprint == "" {
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed",
			"publicKey is not an OpenSSH public key (§6.2)")
		return
	}
	secretName, secret := r.authorizedKeySecret(req.Context(), pod)
	if secret == nil {
		notFound(w, req, "secret", sshKeySecretName)
		return
	}
	tag, err := etagForBody(authorizedKeysBody(secretName, secret))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	plan := dto.DryRunResponse{
		Action:        "session.keys.authorized",
		SessionID:     strPtrIfNotEmpty(pod.Name),
		Before:        map[string]any{"secret": secretName, "fingerprint": authorizedFingerprint(secret)},
		After:         map[string]any{"secret": secretName, "fingerprint": fingerprint},
		SideEffects:   []string{"secret " + secretName + " patched"},
		Reversibility: "the previous publicKey is gone unless the caller kept it (§6.2's If-Match exists for this)",
	}
	if body.Restart {
		plan.SideEffects = append(plan.SideEffects, "pod deleted so sshd re-reads the key")
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	// §6.2's If-Match half, checked after the gate so a dry-run probe never answers the precondition —
	// the same order the two config PUTs use. Absent means no precondition, which is how both config
	// PUTs read it; making the header mandatory here would be the fourth If-Match variant.
	if !ifMatchMatches(req, tag) {
		WriteErrorf(w, req, http.StatusConflict, "conflict",
			"If-Match does not match %s's current ETag (§1.3): the session's authorized keys changed since they were read",
			secretName)
		return
	}
	// SecretStringDataPatch returns (patch, error) and PatchSecret takes three arguments, so the patch is
	// built and checked before it is sent — a malformed patch must not be reported as a failed write.
	patch, err := kube.SecretStringDataPatch(secretDataWith(secret, sshPublicKeyKey, body.PublicKey))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	if _, err := r.deps.Kube.PatchSecret(req.Context(), secretName, patch); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	performed := false
	if body.Restart {
		if err := r.deps.Kube.DeletePod(req.Context(), pod.Name, pod.Spec.TerminationGracePeriodSeconds); err != nil {
			WriteAuthError(w, req, err)
			return
		}
		performed = true
	}
	r.auditAction(req, logx.AuditEvent{
		Action: "sessions.keys.authorized", Before: plan.Before, After: plan.After,
	})
	_ = writeDTO(w, req, http.StatusOK, dto.AuthorizedKeyResult{
		Replaced:    true,
		Fingerprint: fingerprint,
		Restart:     dto.AuthorizedKeyResultRestart{Performed: performed},
	})
}

// handleSessionHostKeyRegenerate is POST …/keys/host:regenerate (api.md §6.3, role A): "Regenerates the
// host key pair in cmux-ssh-host-key (host_ed25519_key, host_ed25519_key.pub) and restarts the pod — the
// remediation for the class of failure where every pod replacement rotates the host key". §6.3 names it the
// second v1 action that "should require the 428 confirmation path", so a bare POST answers 428 and the
// write happens on the confirmed replay.
//
// The pair is generated, not read: the private half is fresh ed25519 key material and the public half's
// fingerprint is what §6.3's response and the known_hosts footgun are both about. Generating it before the
// gate is deliberate — the plan a dry-run returns and the result the confirmed replay performs are then the
// same pair, which is §1.7's whole argument for the plan being the server's.
func (r *Router) handleSessionHostKeyRegenerate(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	secretName, secret := r.hostKeySecret(req.Context(), pod)
	if secret == nil {
		notFound(w, req, "secret", hostKeySecretName)
		return
	}
	private, publicKey, err := generateHostKey()
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	fingerprint := sshFingerprint(publicKey)
	clientAction := ""
	if ip, err := netip.ParseAddr(pod.Status.PodIP); err == nil && !ip.IsUnspecified() {
		clientAction = fmt.Sprintf("ssh-keygen -R '[%s]:%d'", pod.Status.PodIP, cmuxSSHPort)
	}
	plan := dto.DryRunResponse{
		Action:    "session.keys.host:regenerate",
		SessionID: strPtrIfNotEmpty(pod.Name),
		Before:    map[string]any{"secret": secretName, "fingerprint": existingHostKeyFingerprint(secret)},
		After:     map[string]any{"secret": secretName, "fingerprint": fingerprint},
		SideEffects: []string{
			"secret " + secretName + " patched",
			"pod restarted",
			"every client's known_hosts entry is invalidated",
		},
		Reversibility: "not reversible — the old host key is gone (§6.3's clientAction is the fix)",
	}
	if !r.writeGate(w, req, plan, true) {
		return
	}
	patch, err := hostKeyPatch(secret, private, publicKey)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	if _, err := r.deps.Kube.PatchSecret(req.Context(), secretName, patch); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	if err := r.deps.Kube.DeletePod(req.Context(), pod.Name, pod.Spec.TerminationGracePeriodSeconds); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: "sessions.keys.host:regenerate", Before: plan.Before, After: plan.After,
	})
	_ = writeDTO(w, req, http.StatusOK, dto.HostKeyRegenerateResult{
		Regenerated:  true,
		Fingerprint:  fingerprint,
		Restart:      dto.HostKeyRegenerateResultRestart{Performed: true},
		ClientAction: clientAction,
	})
}

// handleSessionSecretReveal is POST …/secrets/{key}:reveal (api.md §12.3, admin): the one endpoint allowed
// to return a Secret value, gated on a reason (§12.2: min 8 chars, recorded in the audit row), answered with
// Cache-Control: no-store and no ETag (§12.3's "never inside an ETag'd projection"), and never cached by the
// server itself ("the server treats every reveal as one-shot").
//
// The {key} slot is read two ways, because the spec and the SPA put different things in it: §12.2's example
// names a data key inside a Secret ("secrets/anthropic_api_key:reveal" → "key": "ANTHROPIC_API_KEY", the
// key name uppercased on its way out), while web/src/pages/Secrets.tsx sends the Secret's own name. A Secret
// attached to the session wins — the route's noun is a secret — and a data key on any attached Secret is the
// fallback, which answers both readings from one lookup.
func (r *Router) handleSessionSecretReveal(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	key := pathParam(req, "key") // ":reveal" is folded into the segment; pathParam strips it (response.go).
	var body dto.SecretRevealRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	if len(strings.TrimSpace(body.Reason)) < minRevealReason {
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed",
			"reason must be at least %d characters (§12.2)", minRevealReason)
		return
	}
	name, value, ok := r.revealSecret(req.Context(), pod, key)
	if !ok {
		notFound(w, req, "secret", key)
		return
	}
	// §12.2's audit row records "actor, key name, reason — no value". The action is `sessions.secrets.
	// reveal`, the plural form audit.go's auditActionForPath derives for this path: the singular
	// `secret.reveal` is the name e2e/journeys/09 pins as not existing in v1, and using it here would turn
	// a passing spec into a failing one for a naming preference.
	actor, mode := actorFrom(req)
	r.recordAction(req, logx.AuditEvent{
		Event:     "sessions.secrets.reveal",
		Action:    "sessions.secrets.reveal",
		Actor:     actor,
		ActorMode: mode,
		Session:   pod.Name,
		Target:    name,
		Result:    "ok",
		Extra:     map[string]any{"reason": body.Reason},
	})
	// writeJSON, not writeDTO: §12.3 forbids an ETag on a revealed value, and writeBody would mint one.
	w.Header().Set("Cache-Control", "no-store")
	_ = writeJSON(w, req, http.StatusOK, dto.SecretRevealResponse{
		Revealed:   true,
		Key:        name,
		Value:      value,
		RevealedAt: nowString(),
		ExpiresIn:  revealWindow,
	})
}

// ——— the projection ———

// sessionSummary projects a cached Pod onto dto.SessionSummary (api.md §4.1's list shape).
func (r *Router) sessionSummary(pod *corev1.Pod) dto.SessionSummary {
	out := dto.SessionSummary{
		ID:        pod.Name,
		Namespace: pod.Namespace,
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
func (r *Router) sessionDetail(ctx context.Context, pod *corev1.Pod) dto.SessionDetail {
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
			out.SecretRefs = append(out.SecretRefs, r.secretRef(ctx, pod.Namespace, v.Secret.SecretName))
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
				out.SecretRefs = append(out.SecretRefs, r.secretRef(ctx, pod.Namespace, ef.SecretRef.Name))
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

// needsInputCondition is the pod condition a runtime publishes when its agent is blocked on a
// prompt. This repo is specifying it: `kubectl get pods -n ade-sandbox` carries only the five
// standard Kubernetes conditions on every pod, so no runtime in the cluster publishes it yet.
// The condition ships specified ahead of the signal — the same position `drift` occupies in
// sessionSummary, a required field whose honest value is declared rather than observed.
const needsInputCondition = "cmux.io/NeedsInput"

// podState maps a pod onto the spec's lowercase state string (openapi's SessionSummary.state),
// from three sources in a fixed order: `terminating` for a pod carrying a deletion timestamp;
// `needs` when the runtime publishes the cmux.io/NeedsInput condition; and otherwise the
// lowercased phase. The deletion check comes first because a terminating pod needs input from
// nobody. The condition is checked before the phase, so a Failed pod whose agent was blocked on
// a prompt reads `needs` — the newer claim wins. A Running pod that is not ready is reported as
// running, and the `ready` boolean is what distinguishes the two; `needs` is deliberately not
// gated on readiness, because the intended case is a Running, Ready: True pod whose agent waits
// on a prompt — gating on readiness would collide with the web's `starting` state. And like the
// condition itself, `needs` is specified ahead of the signal: no runtime publishes it yet (see
// needsInputCondition), so today this returns `terminating` or the phase, every time.
func podState(pod *corev1.Pod) string {
	if pod.DeletionTimestamp != nil {
		return "terminating"
	}
	if podNeedsInput(pod) {
		return "needs"
	}
	return strings.ToLower(string(pod.Status.Phase))
}

// podNeedsInput reports whether the pod carries the NeedsInput condition with status True. The
// condition type is matched exactly — never by substring, so an `orca.io/NeedsInput` or a
// suffixed variant is a different condition — and the status must be the literal True: a False
// is the runtime saying it does *not* need input, the opposite signal, not a neutral one. The
// matcher lives here, in one place, because both the value on the wire and the web's attention
// list are only as honest as this test.
func podNeedsInput(pod *corev1.Pod) bool {
	for _, cond := range pod.Status.Conditions {
		if string(cond.Type) == needsInputCondition && cond.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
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
// requests/limits pair implies. It delegates to containerResources so the list, the detail and the
// per-container status entries all render a resource pair the same way — a second copy of the four-field
// projection is how one field ends up formatted differently on two endpoints.
func podResources(pod *corev1.Pod) dto.Resources {
	if len(pod.Spec.Containers) == 0 {
		return dto.Resources{}
	}
	return containerResources(pod.Spec.Containers[0])
}

// dnsNameish is the character set a pod name or namespace may put into a URL: F-12's gate on
// podConnect's ws branch. pod.Name lands inside `http://<name>.<namespace>.svc.cluster.local`,
// and the informer cache answers whatever the API server holds — a name forged with a `;`, a quote
// or a space would reshape the URL every caller renders. Deliberately a character set and not a
// full RFC 1123 grammar: the fix is against metacharacters that re-shape the host, not against
// every cosmetic name shape (an orca pod named `orca-` still gets its URL).
var dnsNameish = regexp.MustCompile(`^[a-z0-9.-]+$`)

// reservedSegments are the {id} values the route tree itself owns (F105): `new` is the
// provisioning wizard at /machines/new, and a machine named `new` would have its detail page
// permanently shadowed by it. The router ranks the segments correctly — the gap was that the
// name was validated nowhere, so the reservation was a comment. Any future reserved segment joins
// here, and handleSessionCreate rejects it with validation_failed.
var reservedSegments = map[string]bool{"new": true}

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
func (r *Router) secretRef(ctx context.Context, namespace, name string) dto.SecretRef {
	ref := dto.SecretRef{Name: name}
	if r.deps.Kube == nil || name == "" {
		return ref
	}
	secret, err := r.deps.Kube.GetSecret(ctx, name)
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

// ——— WP28's helpers ———
//
// Everything the fifteen handlers above call that is not a kube read, a collector call or a dto
// projection. They are grouped at the end of the file rather than beside their callers because several
// are shared — writeGate by the twelve writes that honour ?dryRun (the five session actions below, the
// two config PUTs, the three lease writes and the two token writes — WP40 added the last two groups),
// sshFingerprint by the two keys routes and the reveal,
// sortedKeys by every projection that walks a map — and interleaving them would break the §-ordered
// reading order the handlers are laid out in.

const (
	// statCPUQuery / statMemoryQuery are the two §11.2 allowlist names the detail page's Resources and
	// Trend cards are built from. openapi's SessionMetricsResponse example names a series
	// "container_cpu", which is the PromQL metric inside session_cpu's query rather than the allowlist
	// name the API speaks; the allowlist name is what these handlers echo back (the doc gap is in
	// FOLLOW-UPS).
	statCPUQuery    = "session_cpu"
	statMemoryQuery = "session_memory"

	// defaultMetricsRange is §4.6's `?range=1h`; defaultStepString is §11.1's 60s default in its wire
	// form (query.go's defaultStep is the same duration and parseStep is the same parser, so the two
	// routes cannot disagree about what an omitted step means).
	defaultMetricsRange = "1h"
	defaultStepString   = "60s"

	// defaultLogTail is §5's `?tail=200`; maxLogLines bounds a requested tail the way response.go's
	// limit() bounds a page, and maxLogBytes bounds the read itself so a container that printed 500 MB
	// cannot make one REST call allocate it.
	defaultLogTail int64 = 200
	maxLogLines    int64 = 10000
	maxLogBytes    int64 = 1 << 20

	// cmuxLeasePort is the 7777 in §4.4's inCluster.wsPort. It is internal/lease's port (§8.1's lease
	// document carries "port": 7777), referenced rather than restated so the two cannot drift.
	cmuxLeasePort = int64(lease.DefaultPort)

	// sshKeySecretName / sshPublicKeyKey are §6.1's storage location: the authorized keys live in the
	// per-session Secret's `publicKey` field. The route reads the Secret rather than
	// `kubectl exec … cat ~/.ssh/authorized_keys`, because a GET that went through pods/exec would spend
	// a write-equivalent verb (§9) to read a field the cache already holds.
	sshKeySecretName = "cmux-ssh-key"
	sshPublicKeyKey  = "publicKey"

	// hostKeySecretName and its two keys are §6.3's names. Deployed pods (and the e2e fixture) keep the
	// same material under the older single `host-key` key, so the lookup accepts either shape and the
	// regenerate writes the §6.3 pair.
	hostKeySecretName = "cmux-ssh-host-key"
	hostPrivateKeyKey = "host_ed25519_key"
	hostPublicKeyKey  = "host_ed25519_key.pub"
	legacyHostKeyKey  = "host-key"

	// minRevealReason is §12.2's "min 8 chars"; revealWindow is the 120s the §12.2 response carries as
	// expiresIn — after it the value is gone, and the only way to read it again is a new audited reveal.
	minRevealReason = 8
	revealWindow    = "120s"

	// restartAtAnnotation is the annotation a rollout stamps: §4.7's rollout mechanism is "patches the
	// kubectl.kubernetes.io/restartedAt annotation", and kube.RestartAnnotationPatch writes exactly this
	// key, so the plan's before/after pair and the patch agree on the field name by construction.
	restartAtAnnotation = "kubectl.kubernetes.io/restartedAt"

	// knownHostsNote is §4.4's own sentence about the ssh footgun, shipped as data because §4.4 says the
	// fix string "ships with the response because the ssh-keygen -R footgun should be delivered with the
	// symptom" — and the note is the half that explains why the fix exists.
	knownHostsNote = "host key changes on pod replacement unless restored"

	// secretAddedAtAnnotation / secretAddedByAnnotation are where a key's provenance lives. §6.1's
	// response carries addedAt and addedBy per key but names no field for them, and the Secret's only
	// documented field is the key material itself — so the pair rides as annotations, which is the
	// kubernetes convention for write metadata and the only place a write can put them without changing
	// the key. A Secret without them returns the fields empty (dto's Timestamp is "" and addedBy is
	// null), which is the honest answer for material the manifest created. Asking WP31 to name them in
	// §6.1 was in FOLLOW-UPS; WP65 named them there.
	secretAddedAtAnnotation = "cmux.io/added-at"
	secretAddedByAnnotation = "cmux.io/added-by"
)

// driftIgnored is §4.5's noise-field allowlist verbatim. It ships in the response body rather than in a
// comment because §4.5's argument is that the drift view is only reviewable if the fields it chose not
// to compare are visible next to the ones it did.
var driftIgnored = []string{"metadata.generation", "status.*"}

// strPtr takes the address of a string. The dto's optional strings are pointers and
// strPtrIfNotEmpty covers the "omit when empty" case; this is the case where the value is always known
// and only the pointer is needed.
func strPtr(s string) *string { return &s }

// derefString unwraps an optional string to "". The dto's fields are pointers and the audit record's are
// plain strings, so every projection that copies one to the other needs this.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// writeGate is §1.7's write contract in one place, shared by every write that honours ?dryRun — the
// five session actions and the two config PUTs in this file, (WP40) the three lease writes in
// leases.go and the two token writes in users.go, and (WP106) the provisioning pair in provision.go
// and the terminal writes in terminals.go. Three branches:
//
//   - ?dryRun=true → answer the plan as a dto.DryRunResponse through response.go's writeDryRun, so
//     X-DryRun: true rides and no ETag is minted for a body that describes work not done, and audit
//     it as a dry-run. The audit
//     half matters: router.go wraps every write-method route in auditWrite, which commits a generic
//     routerAuditEvent for any 2xx whose handler staged nothing — so a dry-run that only returned a body
//     would be recorded as though the action had executed. Staging the event here, with DryRun set, is
//     what keeps §1.7's "dry-runs are not audited [as executions]" true.
//   - a bare POST/PUT to a confirmation-gated action → 428 dry_run_required, with the plan in the error's
//     details.plan. That is the shape web/src/pages/MachineDetail.tsx's planFrom reads, and the reason
//     WriteError is used here rather than WriteErrorf, which passes nil details. The replay the 428's own
//     message asks for confirms the action by carrying ?confirm=true, which is the third arm below.
//   - otherwise → true: the caller performs the write.
//
// §4.7 names scale and host-key regeneration as v1's flagged set; restart, rollout, keys/authorized and
// the two config PUTs execute directly. The client's replay is worth stating out loud: client.ts's
// write() catches a 428 and replays the same call with ?dryRun=true, so a gated action's confirmed call
// lands on the plan arm instead of executing. That is the contract §4.7 defines — the plan is the
// server's, the confirmation is the client's — and it is why the gate answers from the plan rather than
// guessing at the caller's intent.
//
// The one hole in that reading is the plain replay: a caller that follows the 428's own instruction ("read
// the plan with ?dryRun=true, then replay to confirm") and replays the original POST gets another 428, so
// the executed half of every gated handler is unreachable and the action can never be performed. ?confirm=true
// closes it — the explicit marker the replay needs to mean what the message says, without making the gate
// guess. web/src/api/client.ts sends it (WP38): the confirmed half of a gated write replays under the
// probe's Idempotency-Key with ?confirm=true, so the SPA's confirm click on a gated action executes.
func (r *Router) writeGate(w http.ResponseWriter, req *http.Request, plan dto.DryRunResponse, confirmRequired bool) bool {
	if strings.EqualFold(req.URL.Query().Get("dryRun"), "true") {
		plan.DryRun = true
		actor, mode := actorFrom(req)
		r.recordAction(req, logx.AuditEvent{
			Event:     "dry_run",
			Action:    plan.Action,
			Actor:     actor,
			ActorMode: mode,
			Session:   derefString(plan.SessionID),
			Result:    "ok",
			DryRun:    true,
			Extra:     map[string]any{"plan": planLines(plan), "confirmRequired": confirmRequired},
		})
		// WP40: the header and the write moved to response.go's writeDryRun —
		// the declaration in docs/api.md now has one Go implementation behind it.
		_ = writeDryRun(w, req, plan)
		return false
	}
	if confirmRequired && !strings.EqualFold(req.URL.Query().Get("confirm"), "true") {
		// StatusPreconditionRequired is 428, the code §1.3's table and every openapi write row assign to
		// dry_run_required (web/src/api/client.test.ts pins the same number from the client side). 426 —
		// StatusUpgradeRequired — is the other constant whose name reads like this one.
		WriteError(w, req, http.StatusPreconditionRequired, "dry_run_required",
			"this action is confirmation-gated (§4.7): read the plan with ?dryRun=true, then replay to confirm",
			map[string]any{"plan": planLines(plan)})
		return false
	}
	return true
}

// planLines renders a plan the way the SPA's ConfirmDialog consumes it: one {field, before, after} object
// per key in the before/after pair, then one per side effect. It is the server-side twin of
// MachineDetail.tsx's planFromDryRun, and it is what the 428 body carries so the dialog can show a plan
// without a second round trip.
func planLines(plan dto.DryRunResponse) []any {
	keys := make([]string, 0, len(plan.Before)+len(plan.After))
	for k := range plan.Before {
		keys = append(keys, k)
	}
	for k := range plan.After {
		if _, ok := plan.Before[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys)+len(plan.SideEffects))
	for _, k := range keys {
		out = append(out, map[string]any{"field": k, "before": plan.Before[k], "after": plan.After[k]})
	}
	for _, s := range plan.SideEffects {
		out = append(out, map[string]any{"field": "side effect", "before": nil, "after": s})
	}
	return out
}

// auditAction fills the parts of a logx.AuditEvent a handler should not repeat at every call site — the
// event name, the actor, the actor mode, the session, the result — and hands the result to recordAction,
// which stages it into the per-request sink when router.go's auditWrite wrapper installed one and commits
// it otherwise. The handlers set Action, Before and After (and Target where there is one); the rest is
// derived from the request, which is how an action and the identity that performed it stay in one row.
func (r *Router) auditAction(req *http.Request, ev logx.AuditEvent) {
	actor, mode := actorFrom(req)
	if ev.Event == "" {
		ev.Event = ev.Action
	}
	if ev.Actor == "" {
		ev.Actor = actor
	}
	if ev.ActorMode == "" {
		ev.ActorMode = mode
	}
	if ev.Session == "" {
		ev.Session = pathParam(req, "id")
	}
	if ev.Result == "" {
		ev.Result = "ok"
	}
	r.recordAction(req, ev)
}

// sessionOwner names the StatefulSet a rollout patches or a scale sizes, and answers the request itself
// when there is none: 422 validation_failed, because §4.7 makes the StatefulSet the object of both
// actions and a session without one is a request that cannot be satisfied rather than a missing resource
// — the session exists, since the caller addressed it and got this far.
func (r *Router) sessionOwner(w http.ResponseWriter, req *http.Request, pod *corev1.Pod) (string, bool) {
	owner := ownerStatefulSet(pod)
	if owner == "" {
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed",
			"session %s has no owning StatefulSet, so it cannot be rolled out or scaled (§4.7)", pod.Name)
		return "", false
	}
	return owner, true
}

// finishSessionAction is the shared tail of the three session writes that answer with a
// dto.SessionActionResult: audit the executed plan, then answer with §4.7's result body — the action, its
// before/after pair, the PVC the action leaves behind, and what persists versus what resets. The three
// handlers build their own plans because the plans differ; everything after the write is the same, and
// §4.7's example result is one shape for all three.
func (r *Router) finishSessionAction(w http.ResponseWriter, req *http.Request, pod *corev1.Pod, plan dto.DryRunResponse) {
	r.auditAction(req, logx.AuditEvent{
		Action: auditActionForPath(req.URL.Path),
		Before: plan.Before,
		After:  plan.After,
	})
	_ = writeDTO(w, req, http.StatusOK, dto.SessionActionResult{
		SessionID:   pod.Name,
		Action:      plan.Action,
		Before:      plan.Before,
		After:       plan.After,
		PVC:         r.sessionPVC(pod),
		Persistence: sessionPersistenceFor(pod),
	})
}

// sessionSamples runs the named instant queries a stats response is built from and stops at the first
// error: §11.3's degrade rule is per-response, not per-query, so one failed query makes the whole body
// the degraded shape (writeStatsFailure) rather than a body with one field missing. The zero `at` is
// collector's "now" (named.go: "at == the zero time means now"), which is what a point-in-time read
// means; the range variant the metrics route uses is QueryNamedWindow, called there directly.
func (r *Router) sessionSamples(ctx context.Context, session string, names ...string) (map[string]*collector.Result, error) {
	out := make(map[string]*collector.Result, len(names))
	for _, name := range names {
		res, err := r.deps.Collector.QueryNamed(ctx, name, session, time.Time{})
		if err != nil {
			return nil, err
		}
		out[name] = res
	}
	return out, nil
}

// sampleValue is the single sample a named instant query returns, as the dto's string quantity. An empty
// result is "" — dto.Quantity's empty value — rather than "0": a query that returned nothing did not
// measure zero, and the SPA renders "" as "—" (web/src/lib/format.ts's displayValue).
func sampleValue(res *collector.Result) dto.Quantity {
	switch {
	case res == nil:
		return ""
	case res.Scalar != nil:
		return res.Scalar.Value
	case len(res.Samples) > 0:
		return res.Samples[0].Value.Value
	default:
		return ""
	}
}

// queryFailure is §11.3's asymmetry as a pure function, so the three routes that need it share one table.
// query.go's writeQueryError is the same switch, but it writes a dto.QueryResponse body — correct for
// /api/v1/query and wrong for /stats and /metrics, whose bodies are dto.SessionStats and
// dto.SessionMetricsResponse. Those two call this and write their own degraded body; the classification
// is one place and the projection is per-route. An empty code means "degraded 200", the one arm of the
// table that is not an error at all.
func queryFailure(err error) (status int, code, message string) {
	switch {
	case errors.Is(err, collector.ErrNotAllowlisted):
		// §11.3: a query the allowlist rejects is a client error, not a proxy failure — the proxy
		// answered, and what it said was "not allowed".
		return http.StatusUnprocessableEntity, "validation_failed", err.Error()
	case collector.IsUpstream(err):
		// §11.3: an unreachable Prometheus is a degraded 200, not a 5xx. The reason is the
		// UpstreamError's, with §11.3's own fallback string for a wrapper that carries none.
		reason := "prometheus unreachable"
		var upstream *collector.UpstreamError
		if errors.As(err, &upstream) && upstream.Reason() != "" {
			reason = upstream.Reason()
		}
		return http.StatusOK, "", reason
	default:
		return http.StatusServiceUnavailable, "metrics_unavailable", err.Error()
	}
}

// writeStatsFailure answers a failed /stats read: the degraded 200 in a dto.SessionStats body when the
// collector was unreachable — the body still carries sessionId and takenAt, with cpu/memory empty, because
// §11.3's rule is that a degraded read is still a read — and the §1.3 error envelope otherwise.
func (r *Router) writeStatsFailure(w http.ResponseWriter, req *http.Request, pod *corev1.Pod, err error) {
	status, code, message := queryFailure(err)
	if code == "" {
		_ = writeDTO(w, req, status, dto.SessionStats{
			SessionID: pod.Name,
			TakenAt:   nowString(),
			Degraded:  &dto.SessionStatsDegraded{Reason: message, CheckedAt: nowString()},
		})
		return
	}
	WriteErrorf(w, req, status, code, "%s", message)
}

// writeMetricsFailure is writeStatsFailure's twin for /metrics: the same classification, projected onto
// dto.SessionMetricsResponse (which carries range and step instead of takenAt) instead of SessionStats.
func (r *Router) writeMetricsFailure(w http.ResponseWriter, req *http.Request, pod *corev1.Pod, rangeStr, stepStr string, err error) {
	status, code, message := queryFailure(err)
	if code == "" {
		_ = writeDTO(w, req, status, dto.SessionMetricsResponse{
			SessionID: pod.Name,
			Range:     rangeStr,
			Step:      stepStr,
			Series:    []dto.SessionMetricsResponseSeries{},
			Degraded:  &dto.SessionMetricsResponseDegraded{Reason: message, CheckedAt: nowString()},
		})
		return
	}
	WriteErrorf(w, req, status, code, "%s", message)
}

// metricsSeries flattens one named range query into dto's series[]: one entry per stream, each with the
// container its labels name and its timestamped points. A scalar result has no stream, so it becomes one
// container-less series — the dto's shape for a value that is not per-container.
func metricsSeries(metric string, res *collector.Result) []dto.SessionMetricsResponseSeries {
	if res == nil {
		return nil
	}
	if res.Scalar != nil {
		value := res.Scalar.Value
		return []dto.SessionMetricsResponseSeries{{
			Metric: metric,
			Points: []dto.SessionMetricsResponseSeriesPoints{{Ts: rfc3339(res.Scalar.TS), Value: &value}},
		}}
	}
	out := make([]dto.SessionMetricsResponseSeries, 0, len(res.Streams))
	for _, s := range res.Streams {
		series := dto.SessionMetricsResponseSeries{
			Metric:    metric,
			Container: seriesContainer(s.Metric),
			Points:    make([]dto.SessionMetricsResponseSeriesPoints, 0, len(s.Values)),
		}
		for _, v := range s.Values {
			value := v.Value
			series.Points = append(series.Points, dto.SessionMetricsResponseSeriesPoints{Ts: rfc3339(v.TS), Value: &value})
		}
		out = append(out, series)
	}
	return out
}

// seriesContainer is the container a stream's labels name. The allowlist's session queries label their
// series by pod and, where the exporter provides one, by container; the dto's field is a plain string, so
// the first non-empty of those four label names is the answer and an unlabelled stream gets none.
func seriesContainer(metric map[string]string) string {
	for _, k := range []string{"container", "container_name", "pod", "pod_name"} {
		if v := metric[k]; v != "" {
			return v
		}
	}
	return ""
}

// containerStatus projects one status entry onto dto.ContainerStatus (§4.3's shape). The status half
// (state, restarts, digest) comes from the status entry; the spec half the dto also carries (resources,
// probes) lives in spec.containers and has to be matched by name, because status and spec are separate
// lists in a Pod and a status entry alone cannot answer "what were this container's limits".
func containerStatus(pod *corev1.Pod, cs corev1.ContainerStatus) dto.ContainerStatus {
	out := dto.ContainerStatus{
		Name:     cs.Name,
		Image:    cs.Image,
		Digest:   splitImage(cs.Image).Digest,
		Restarts: dto.ContainerStatusRestarts{Count: int64(cs.RestartCount)},
		State:    containerState(cs),
	}
	if spec := containerSpec(pod, cs.Name); spec != nil {
		out.Resources = containerResources(*spec)
		out.Probes = containerProbes(*spec)
	}
	return out
}

// containerState is the dto's state block: the phase the status's one-set union carries, plus the fields
// that only exist with it (a running container's startedAt, a terminated one's exit code and reason).
func containerState(cs corev1.ContainerStatus) dto.ContainerStatusState {
	out := dto.ContainerStatusState{}
	switch {
	case cs.State.Waiting != nil:
		out.Phase = strPtr("Waiting")
		out.Reason = strPtrIfNotEmpty(cs.State.Waiting.Reason)
	case cs.State.Running != nil:
		out.Phase = strPtr("Running")
		out.StartedAt = rfc3339(cs.State.Running.StartedAt.Time)
	case cs.State.Terminated != nil:
		code := int64(cs.State.Terminated.ExitCode)
		out.Phase = strPtr("Terminated")
		out.Reason = strPtrIfNotEmpty(cs.State.Terminated.Reason)
		out.ExitCode = &code
		out.FinishedAt = rfc3339(cs.State.Terminated.FinishedAt.Time)
	}
	return out
}

// containerSpec finds a pod spec's container by name. containerStatus uses it to pair a status entry with
// its spec half, and the drift comparison uses the same lookup on both specs.
func containerSpec(pod *corev1.Pod, name string) *corev1.Container {
	if pod == nil {
		return nil
	}
	return containerInSpec(&pod.Spec, name)
}

// containerInSpec is containerSpec without the Pod wrapper, so the drift comparison can search a
// StatefulSet's template spec with the same code.
func containerInSpec(spec *corev1.PodSpec, name string) *corev1.Container {
	if spec == nil || name == "" {
		return nil
	}
	for i := range spec.Containers {
		if spec.Containers[i].Name == name {
			return &spec.Containers[i]
		}
	}
	return nil
}

// containerResources is one container's requests and limits, the pair dto's resources field carries.
// podResources is the same function applied to the pod's first container.
func containerResources(c corev1.Container) dto.Resources {
	var out dto.Resources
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

// containerProbes renders the three probe slots dto's free-form probes map exposes. A probe the spec does
// not define is absent rather than null, and a defined one ships the handler and timing the spec gives it.
func containerProbes(c corev1.Container) map[string]any {
	out := map[string]any{}
	if p := probeSpec(c.LivenessProbe); p != nil {
		out["liveness"] = p
	}
	if p := probeSpec(c.ReadinessProbe); p != nil {
		out["readiness"] = p
	}
	if p := probeSpec(c.StartupProbe); p != nil {
		out["startup"] = p
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// probeSpec is one probe's projection: which handler runs, and the timing the dto's map[string]any allows.
// nil for a container that does not define it.
func probeSpec(p *corev1.Probe) map[string]any {
	if p == nil {
		return nil
	}
	out := map[string]any{}
	switch {
	case p.HTTPGet != nil:
		out["type"] = "httpGet"
		out["path"] = p.HTTPGet.Path
		out["port"] = p.HTTPGet.Port.String()
		if p.HTTPGet.Scheme != "" {
			out["scheme"] = string(p.HTTPGet.Scheme)
		}
	case p.Exec != nil:
		out["type"] = "exec"
		if len(p.Exec.Command) > 0 {
			out["command"] = strings.Join(p.Exec.Command, " ")
		}
	case p.TCPSocket != nil:
		out["type"] = "tcpSocket"
		out["port"] = p.TCPSocket.Port.String()
	default:
		out["type"] = "none"
	}
	if p.InitialDelaySeconds > 0 {
		out["initialDelaySeconds"] = p.InitialDelaySeconds
	}
	if p.PeriodSeconds > 0 {
		out["periodSeconds"] = p.PeriodSeconds
	}
	if p.TimeoutSeconds > 0 {
		out["timeoutSeconds"] = p.TimeoutSeconds
	}
	if p.FailureThreshold > 0 {
		out["failureThreshold"] = p.FailureThreshold
	}
	return out
}

// firstContainerName is the container a bare ?container= read targets: the spec's first one, which is also
// what web/src/pages/Logs.tsx selects first (its picker is built from the /containers response, whose
// first entry is the same container) — so the two never disagree about which log a bare call reads.
func firstContainerName(pod *corev1.Pod) string {
	if len(pod.Spec.Containers) > 0 {
		return pod.Spec.Containers[0].Name
	}
	if len(pod.Status.ContainerStatuses) > 0 {
		return pod.Status.ContainerStatuses[0].Name
	}
	return ""
}

// readLogLines turns the log stream into dto's lines and answers §5's truncated flag. The scanner is
// bounded by maxLogBytes per line, so a single enormous line cannot grow the response past the size the
// request asked kube for; past maxLogLines the newest lines are kept, because §5's truncation means "tail
// clipped older lines".
func readLogLines(stream io.Reader, tail int64) ([]dto.LogLine, bool, error) {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 0, 64*1024), int(maxLogBytes))
	lines := []dto.LogLine{}
	for scanner.Scan() {
		lines = append(lines, parseLogLine(bytes.TrimRight(scanner.Bytes(), "\r")))
		if int64(len(lines)) >= maxLogLines {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, false, err
	}
	truncated := int64(len(lines)) > tail
	if truncated {
		lines = lines[int64(len(lines))-tail:]
	}
	return lines, truncated, nil
}

// parseLogLineParts splits one kube log line — the "<RFC3339> <stream> <message>" shape the
// subresource emits with timestamps on — into the three parts dto.LogLine carries. ok is false for a
// line without a parseable prefix (a container whose log predates the flag, or a truncated first
// line), which is what lets a caller keep the whole line as the text instead of losing the message
// to a parse error.
//
// WP44: the cut lives once here, shared by both transports. parseLogLine (the REST tail) and
// wsParseLogLine (the WS stream) used to cut differently — this one dropped the "<stream> " token
// and that one did not — so the same pod's log rendered one way over REST and another over the
// WebSocket. §13.2's frame example carries "stream": "stderr", so the stream is read from the line
// rather than assumed; a line the cut cannot split simply fails.
func parseLogLineParts(line string) (ts time.Time, stream, text string, ok bool) {
	stamp, rest, found := strings.Cut(line, " ")
	if !found {
		return ts, "", "", false
	}
	parsed, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ts, "", "", false
	}
	stream, text, found = strings.Cut(rest, " ")
	if !found || (stream != "stdout" && stream != "stderr") {
		return ts, "", "", false
	}
	return parsed, stream, text, true
}

// parseLogLine splits one kube line into dto.LogLine. With Timestamps=true the subresource prefixes
// "<RFC3339> <stream> ", and that prefix is the only source for the ts and stream fields the dto requires
// beside the text; a line without a parseable prefix (a container whose log predates the flag, or a
// truncated first line) keeps its whole text and no metadata rather than losing the message to a parse
// error.
func parseLogLine(raw []byte) dto.LogLine {
	out := dto.LogLine{Text: string(raw)}
	if ts, stream, text, ok := parseLogLineParts(string(raw)); ok {
		out.Ts = rfc3339(ts)
		out.Stream = stream
		out.Text = text
	}
	return out
}

// parseTail reads ?tail= the way response.go's limit() reads ?limit=: the default when absent or zero, and
// an error only for a value that is not a number.
func parseTail(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return defaultLogTail, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("tail %q is not an integer", s)
	}
	if n < 0 {
		return 0, fmt.Errorf("tail must not be negative")
	}
	if n == 0 {
		return defaultLogTail, nil
	}
	return n, nil
}

// sinceDuration turns §5's ?since= (an RFC 3339 instant, openapi's LogSince format) into the
// sinceSeconds-equivalent kube's subresource takes: how long ago that instant was. A future timestamp is
// "everything", which kube spells as 0.
func sinceDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0, fmt.Errorf("since %q is not RFC 3339", s)
	}
	if d := now().Sub(t); d > 0 {
		return d, nil
	}
	return 0, nil
}

// connectResponse is §4.4's body, built from the same data podConnect inlines in the list (§4.1) so the two
// endpoints cannot disagree about a session's endpoints. The list carries the pair as strings
// ("cmux@10.10.111.139:2222"); §4.4's response splits that back into host/port/user plus the CLI command
// the same connection is written as, which is why the split happens here rather than in a second read of
// the pod. wsLease stays unset: §4.4 puts it in v1.1, and minting a lease the v1.1 issuer has not granted
// would be a worse answer than the absent field the spec describes.
func (r *Router) connectResponse(pod *corev1.Pod) dto.ConnectResponse {
	list := podConnect(pod)
	out := dto.ConnectResponse{SessionID: pod.Name}
	if list.SSH != nil && out.SSH == nil {
		user, hostport, ok := strings.Cut(*list.SSH, "@")
		if ok {
			host, portStr, _ := strings.Cut(hostport, ":")
			if port, err := strconv.ParseInt(portStr, 10, 64); err == nil {
				out.SSH = &dto.ConnectResponseSSH{
					Host:    host,
					Port:    port,
					User:    user,
					Command: fmt.Sprintf("cmux ssh -p %d %s@%s", port, user, host),
				}
			}
		}
	}
	if dns := inClusterDNS(pod); dns != "" {
		out.InCluster.DNS = dns
		if out.SSH != nil {
			out.InCluster.SSHPort = cmuxSSHPort
		}
		switch podRuntime(pod) {
		case "cmux":
			out.InCluster.WSPort = cmuxLeasePort
		case "orca":
			out.InCluster.WSPort = orcaWSPort
		}
	}
	// §4.4 ships the known_hosts note and fix with the ssh block: the footgun only exists for a session
	// you can ssh to, so an orca session (ssh null) gets no known_hosts block either.
	if out.SSH != nil {
		out.KnownHosts = dto.ConnectResponseKnownHosts{
			Note: knownHostsNote,
			Fix:  fmt.Sprintf("ssh-keygen -R '[%s]:%d'", out.SSH.Host, out.SSH.Port),
		}
	}
	return out
}

// inClusterDNS is §4.4's inCluster.dns, "<pod>.<namespace>.svc.cluster.local". It is gated on dnsNameish
// for the same reason podConnect's ws branch is (F-12): two cluster-controlled names are concatenated into
// a hostname, and a forged name would reshape the result.
func inClusterDNS(pod *corev1.Pod) string {
	if !dnsNameish.MatchString(pod.Name) || !dnsNameish.MatchString(pod.Namespace) {
		return ""
	}
	return pod.Name + "." + pod.Namespace + ".svc.cluster.local"
}

// statefulSetPod is ownerStatefulSet run backwards, and it lives beside it on purpose: the
// `<name>-<ordinal>` convention is this package's, it is already written out in ownerStatefulSet's
// suffix-stripping arm, and F109 needed the same convention in the other direction. Keeping the two
// in one pair is what stops a third spelling appearing — the reason the wizard could not be fixed by
// navigating to a hand-built `${id}-0` string.
//
// The ordinal is 0 because a machine is provisioned at one replica (kube.machineDefaults sets
// Replicas to 1, and no route here scales before the machine exists). A name that already carries a
// numeric suffix gets a suffix too — harmless, since the caller that asked for `foo-1` found it by
// exact name or not at all.
func statefulSetPod(name string) string {
	return name + "-0"
}

// ownerStatefulSet names the StatefulSet a pod belongs to: the controller ownerReference, and failing that
// the pod name with its trailing ordinal stripped (a StatefulSet pod is always <name>-<n>, and a fixture
// can hold a pod whose ownerReferences were dropped). A name with no numeric suffix yields "" — a bare pod
// is not a session with an owner.
func ownerStatefulSet(pod *corev1.Pod) string {
	for _, o := range pod.OwnerReferences {
		if o.Kind == "StatefulSet" && (o.Controller == nil || *o.Controller) {
			return o.Name
		}
	}
	i := strings.LastIndex(pod.Name, "-")
	if i < 0 {
		return ""
	}
	if _, err := strconv.Atoi(pod.Name[i+1:]); err != nil {
		return ""
	}
	return pod.Name[:i]
}

// controllerStatefulSet is ownerStatefulSet's strict sibling: it names the StatefulSet that
// CONTROLS this pod and trusts nothing else — only the pod's controller ownerReference, never the
// ordinal-strip fallback. The distinction is destructive. ownerStatefulSet's strip is safe for
// the read paths it came from — drift, rollout, scale — because a wrong name there answers
// 404/422 on an object nobody owns. The teardown is not a read path: kube.Client.DestroyMachine
// deletes the Services <name> and <name>-headless and every PVC prefixed <name>-data-, tolerating
// a missing StatefulSet throughout, so feeding it a strip-derived name lets
// DELETE /sessions/backup-1766553600 — a CronJob's Job pod — destroy an unrelated machine
// called `backup` (F115). The caller that tears down therefore takes this: a controller
// ownerReference means the machine goes down with its set; anything else is a pod, and the pod
// itself is what must be deleted. A bare pod with no owner never reaches DestroyMachine under
// its own name either — that call deletes no pod, so the bare-pod branch would stay a 204 that
// tears nothing down.
func controllerStatefulSet(pod *corev1.Pod) string {
	for _, o := range pod.OwnerReferences {
		if o.Kind == "StatefulSet" && (o.Controller == nil || *o.Controller) {
			return o.Name
		}
	}
	return ""
}

// comparePodToTemplate is §4.5's field-by-field comparison, and the reason handleSessionDrift is the
// hardest of the fifteen: §4.5's committed side is a pinned checkout of the ade-sandbox repo that does not
// ship in the image, so the manifest the pod was built from — its owning StatefulSet's pod template —
// stands in for it (the handler's comment explains the substitution). §4.5's rules are followed exactly:
// all compared fields are reported, not only the differing ones ("the grace period appears with equal
// values"), with driftedFields counting the differences; the paths are §4.5's own spelling; and the
// §12.3 secrets rule applies, so a Secret comparison is fingerprint-vs-fingerprint.
func (r *Router) comparePodToTemplate(ctx context.Context, pod *corev1.Pod, ss *appsv1.StatefulSet) ([]dto.DriftField, int64) {
	fields := []dto.DriftField{}
	var drifted int64
	report := func(path string, committed, live any) {
		fields = append(fields, dto.DriftField{Path: path, Committed: committed, Live: live})
		if !jsonEqual(committed, live) {
			drifted++
		}
	}

	// Containers, by index, on §4.5's path spelling. The template side is the committed one and the pod's
	// container of the same name is the live one; a container the template defines and the pod does not run
	// reports null on the live side of every field, which is the shape the fixture's metadata-only
	// templates produce and the reason every fixture machine reports drift.
	for i, tc := range ss.Spec.Template.Spec.Containers {
		base := fmt.Sprintf("spec.template.spec.containers[%d]", i)
		live := containerSpec(pod, tc.Name)
		report(base+".image", tc.Image, imageOf(live))
		report(base+".imagePullPolicy", string(tc.ImagePullPolicy), pullPolicyOf(live))
		report(base+".resources.requests.cpu", resourceValue(&tc, "requests", "cpu"), resourceValue(live, "requests", "cpu"))
		report(base+".resources.requests.memory", resourceValue(&tc, "requests", "memory"), resourceValue(live, "requests", "memory"))
		report(base+".resources.limits.cpu", resourceValue(&tc, "limits", "cpu"), resourceValue(live, "limits", "cpu"))
		report(base+".resources.limits.memory", resourceValue(&tc, "limits", "memory"), resourceValue(live, "limits", "memory"))
	}
	// A container the pod runs that the template does not define is drift the loop above cannot see, so it
	// is reported against the pod's own index.
	for i, pc := range pod.Spec.Containers {
		if containerInSpec(&ss.Spec.Template.Spec, pc.Name) != nil {
			continue
		}
		report(fmt.Sprintf("spec.template.spec.containers[%d].image", i), nil, pc.Image)
	}
	// The grace period and the volumes: reported even when equal, per §4.5's own example.
	report("spec.template.spec.terminationGracePeriodSeconds",
		graceOf(&ss.Spec.Template.Spec), graceOf(&pod.Spec))
	report("spec.template.spec.volumes", volumesOf(&ss.Spec.Template.Spec), volumesOf(&pod.Spec))
	// The secrets rule (§12.3), applied through the same projection §4.2's secretRefs use so the two
	// endpoints cannot disagree about a fingerprint. v1 has one copy of each Secret to read, so these
	// entries always report equal — their presence is what makes the rule visible in the body instead of
	// only in a comment.
	for _, ref := range r.sessionDetail(ctx, pod).SecretRefs {
		report("secrets."+ref.Name+".fingerprint", ref.Fingerprint, ref.Fingerprint)
	}
	return fields, drifted
}

// jsonString marshals a value for a drift comparison. DriftField carries `any` on both sides, so the
// comparison cannot be a Go == (a map and a struct with the same JSON are not equal), and the normalised
// form is the one the wire would carry anyway.
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

// jsonEqual compares two values by their normalised JSON, which is what makes a quantity rendered
// differently on the two sides compare equal rather than spuriously drift.
func jsonEqual(a, b any) bool { return jsonString(a) == jsonString(b) }

// imageOf/pullPolicyOf are the nil-safe readers the drift table needs: a missing container is null on that
// side rather than a Go zero value, which is the difference between "the pod does not run this container"
// and "it runs one with an empty image".
func imageOf(c *corev1.Container) any {
	if c == nil {
		return nil
	}
	return c.Image
}

func pullPolicyOf(c *corev1.Container) any {
	if c == nil {
		return nil
	}
	return string(c.ImagePullPolicy)
}

// resourceValue reads one resource field off a container as the canonical string podResources uses, null
// for a container that does not exist or a resource it does not request.
func resourceValue(c *corev1.Container, side, resource string) any {
	if c == nil {
		return nil
	}
	var list corev1.ResourceList
	switch side {
	case "requests":
		list = c.Resources.Requests
	case "limits":
		list = c.Resources.Limits
	default:
		return nil
	}
	var name corev1.ResourceName
	switch resource {
	case "cpu":
		name = corev1.ResourceCPU
	case "memory":
		name = corev1.ResourceMemory
	default:
		return nil
	}
	v, ok := list[name]
	if !ok {
		return nil
	}
	return v.String()
}

// graceOf is a pod spec's terminationGracePeriodSeconds, null when the spec does not set one — the pair
// §4.5's example reports with equal values.
func graceOf(spec *corev1.PodSpec) any {
	if spec == nil || spec.TerminationGracePeriodSeconds == nil {
		return nil
	}
	return *spec.TerminationGracePeriodSeconds
}

// volumesOf normalises a pod spec's volumes into the comparable form: a sorted list of "name=source"
// strings. A list rather than a struct because the two specs order their volumes independently, and a
// sorted string list is the shape whose JSON is stable.
func volumesOf(spec *corev1.PodSpec) any {
	if spec == nil {
		return nil
	}
	out := make([]string, 0, len(spec.Volumes))
	for _, v := range spec.Volumes {
		out = append(out, volumeOf(v))
	}
	sort.Strings(out)
	return out
}

// volumeOf names one volume by its source: "workspace=pvc:workspace-cmux-dev-0",
// "kube-api-access=x-secret:cmux-dev-auth", and so on.
func volumeOf(v corev1.Volume) string {
	switch {
	case v.PersistentVolumeClaim != nil:
		return v.Name + "=pvc:" + v.PersistentVolumeClaim.ClaimName
	case v.Secret != nil:
		return v.Name + "=secret:" + v.Secret.SecretName
	case v.ConfigMap != nil:
		return v.Name + "=configMap:" + v.ConfigMap.Name
	case v.EmptyDir != nil:
		return v.Name + "=emptyDir"
	default:
		return v.Name + "=other"
	}
}

// configMapNames lists the ConfigMaps a pod reads config from — the volume sources and the envFrom refs,
// deduped and sorted. sessionDetail collects the same set for §4.2's configMapRefs; this is that answer
// without building the whole detail body, because handleSessionConfig needs the names, not the projection.
func configMapNames(pod *corev1.Pod) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, v := range pod.Spec.Volumes {
		if v.ConfigMap != nil {
			add(v.ConfigMap.Name)
		}
	}
	for _, c := range pod.Spec.Containers {
		for _, ef := range c.EnvFrom {
			if ef.ConfigMapRef != nil {
				add(ef.ConfigMapRef.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// sortedKeys returns a map's keys in sorted order. Generic over the value type because the package walks
// two map shapes — a ConfigMap's map[string]string and a Secret's map[string][]byte — and a projection
// that iterated either in Go's random order would answer differently per request, which an ETag over the
// body would then turn into a different validator per request.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// isConfigFileKey says whether a ConfigMap data key is one of §7.1's file blobs rather than an env value.
// The test is the mount table, not a filename pattern: a key in ade-agent-files is a file because §7.1
// defines that ConfigMap as the file source, and a key the mount table names is a file wherever it appears
// — the older shape inlined the file blobs into ade-agent-env, so a session whose pod references only that
// ConfigMap still has to surface them as files. A key in ade-agent-env the table does not name is an env
// value even when its name ends in .json.
func isConfigFileKey(cmName, key string) bool {
	if cmName == configMapFiles {
		return true
	}
	_, ok := configFileMounts[key]
	return ok
}

// secretAttachments lists the Secrets a pod mounts or reads env from, deduped. The two key routes and the
// reveal all need "the Secrets this session has", and §4.2's projection already walks the same two sources
// for a different reason.
func secretAttachments(pod *corev1.Pod) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, v := range pod.Spec.Volumes {
		if v.Secret != nil {
			add(v.Secret.SecretName)
		}
	}
	for _, c := range pod.Spec.Containers {
		for _, ef := range c.EnvFrom {
			if ef.SecretRef != nil {
				add(ef.SecretRef.Name)
			}
		}
	}
	return out
}

// findSecret picks, from the Secrets attached to a pod, the one named want — falling back to the first one
// that carries any of keys. The named match is the documented location and always wins; the content match
// covers the older shapes clusters actually run, where the same material lives in a single <session>-auth
// Secret instead of the dedicated one §6.1 and §6.3 name.
func (r *Router) findSecret(ctx context.Context, pod *corev1.Pod, want string, keys ...string) (string, *corev1.Secret) {
	if r.deps.Kube == nil {
		return "", nil
	}
	names := secretAttachments(pod)
	for _, name := range names {
		if name != want {
			continue
		}
		if secret, err := r.deps.Kube.GetSecret(ctx, name); err == nil {
			return name, secret
		}
	}
	for _, name := range names {
		secret, err := r.deps.Kube.GetSecret(ctx, name)
		if err != nil {
			continue
		}
		for _, k := range keys {
			if _, ok := secret.Data[k]; ok {
				return name, secret
			}
		}
	}
	return "", nil
}

// authorizedKeySecret resolves §6.1's cmux-ssh-key for a session.
func (r *Router) authorizedKeySecret(ctx context.Context, pod *corev1.Pod) (string, *corev1.Secret) {
	return r.findSecret(ctx, pod, sshKeySecretName, sshPublicKeyKey)
}

// hostKeySecret resolves §6.3's cmux-ssh-host-key, including the legacy single-key shape.
func (r *Router) hostKeySecret(ctx context.Context, pod *corev1.Pod) (string, *corev1.Secret) {
	return r.findSecret(ctx, pod, hostKeySecretName, hostPublicKeyKey, hostPrivateKeyKey, legacyHostKeyKey)
}

// authorizedKey parses one authorized_keys line into dto.AuthorizedKey. An unparseable line returns the
// zero value, which the caller drops: a Secret holding a comment line or a truncated key must not turn the
// whole keys list into an error.
func authorizedKey(name, line string, secret *corev1.Secret) dto.AuthorizedKey {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return dto.AuthorizedKey{}
	}
	fingerprint := sshFingerprint(line)
	if fingerprint == "" {
		return dto.AuthorizedKey{}
	}
	out := dto.AuthorizedKey{Name: name, Fingerprint: fingerprint}
	if fields := strings.Fields(line); len(fields) > 0 {
		out.Type = fields[0]
		if len(fields) > 2 {
			out.Comment = strings.Join(fields[2:], " ")
		}
	}
	if secret != nil {
		out.AddedAt = secret.Annotations[secretAddedAtAnnotation]
		out.AddedBy = strPtrIfNotEmpty(secret.Annotations[secretAddedByAnnotation])
	}
	return out
}

// sshFingerprint is §6.1's "SHA256:…" fingerprint for one public key. The primary path is x/crypto's
// (ParseAuthorizedKey + FingerprintSHA256), which is the computation OpenSSH does and the value the SPA's
// Fingerprint component renders. The fallback covers the values clusters carry that are not authorized_keys
// lines at all — the fixture's host-key is 36 raw bytes — where the honest answer is the SHA-256 of the
// bytes in the same "SHA256:<unpadded base64>" form x/crypto produces, so the two paths agree on format and
// differ only in what they hash. An empty result means "not a key", which the callers turn into a 422 or a
// dropped line.
func sshFingerprint(publicKey string) string {
	line := strings.TrimSpace(publicKey)
	if line == "" {
		return ""
	}
	if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
		return ssh.FingerprintSHA256(key)
	}
	if _, err := base64.StdEncoding.DecodeString(line); err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(line))
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// authorizedFingerprint is the fingerprint of a Secret's current authorized key — the before side of a
// keys/authorized write. It reads the same publicKey field the GET reads, so the plan's before/after pair
// and the GET's body cannot disagree about what is being replaced.
func authorizedFingerprint(secret *corev1.Secret) string {
	if secret == nil {
		return ""
	}
	return sshFingerprint(string(secret.Data[sshPublicKeyKey]))
}

// existingHostKeyFingerprint is the before side of a host-key regenerate: the public half if the Secret
// carries one, the legacy single key if not, and "" for a Secret with no key material at all.
func existingHostKeyFingerprint(secret *corev1.Secret) string {
	if secret == nil {
		return ""
	}
	for _, key := range []string{hostPublicKeyKey, legacyHostKeyKey, hostPrivateKeyKey} {
		if v, ok := secret.Data[key]; ok && len(v) > 0 {
			return sshFingerprint(string(v))
		}
	}
	return ""
}

// secretDataWith returns a Secret's data with one key replaced, as kube.SecretStringDataPatch's input. The
// patch replaces the whole map (SecretStringDataPatch marshals {"stringData": data}), so a write that
// passed only its own key would delete the Secret's other entries — and every Secret a pod mounts carries
// more than the one key a route writes (the fixture's cmux-dev-auth holds both oidc-client-secret and
// host-key), so callers pass the full set.
func secretDataWith(secret *corev1.Secret, key, value string) map[string]string {
	out := make(map[string]string, len(secret.Data)+1)
	for k, v := range secret.Data {
		out[k] = string(v)
	}
	out[key] = value
	return out
}

// generateHostKey mints the §6.3 pair: a fresh ed25519 key, the private half as the OpenSSH PEM
// x/crypto/MarshalPrivateKey produces (not a PKCS#8 PEM — sshd reads the openssh-key-v1 format), and the
// public half as the one-line authorized_keys form. Generating it before the write gate is deliberate: the
// plan a dry-run returns and the result the confirmed replay performs then describe the same pair, which is
// §1.7's argument for the plan being the server's.
func generateHostKey() (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("api: generate host key: %w", err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", fmt.Errorf("api: encode host public key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, managerName)
	if err != nil {
		return "", "", fmt.Errorf("api: encode host private key: %w", err)
	}
	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}

// hostKeyPatch is the §6.3 write: the pair under the names §6.3 names, plus the legacy `host-key` key kept
// in step so a pod that still reads the older name does not come back from the regenerate with an empty
// key. The bytes come from kube.SecretStringDataPatch, the same helper the keys/authorized write uses, so
// both writes produce one patch shape.
func hostKeyPatch(secret *corev1.Secret, private, public string) ([]byte, error) {
	data := secretDataWith(secret, hostPrivateKeyKey, private)
	data[hostPublicKeyKey] = public
	if _, ok := secret.Data[legacyHostKeyKey]; ok {
		data[legacyHostKeyKey] = private
	}
	return kube.SecretStringDataPatch(data)
}

// revealSecret resolves the {key} slot of §12.3's reveal route. The spec puts a data key in it
// ("secrets/anthropic_api_key:reveal" → "key": "ANTHROPIC_API_KEY") and web/src/pages/Secrets.tsx puts a
// Secret name in it, so the lookup tries both, in the order the route's noun implies: a Secret attached to
// the session with that name first, then a data key of that name on any attached Secret.
func (r *Router) revealSecret(ctx context.Context, pod *corev1.Pod, key string) (name, value string, ok bool) {
	if r.deps.Kube == nil || key == "" {
		return "", "", false
	}
	names := secretAttachments(pod)
	for _, name := range names {
		if !strings.EqualFold(name, key) {
			continue
		}
		secret, err := r.deps.Kube.GetSecret(ctx, name)
		if err != nil {
			continue
		}
		if k, v, ok := firstSecretValue(secret); ok {
			return revealName(k), v, true
		}
	}
	for _, name := range names {
		secret, err := r.deps.Kube.GetSecret(ctx, name)
		if err != nil {
			continue
		}
		for _, k := range sortedKeys(secret.Data) {
			if !strings.EqualFold(k, key) {
				continue
			}
			return revealName(k), string(secret.Data[k]), true
		}
	}
	return "", "", false
}

// firstSecretValue is a Secret's first data key in sorted order, and its value. A reveal of a Secret with
// several keys needs a rule for which one the route answers with, and the sorted-first key is the one the
// GET's projection lists first, so the two endpoints agree about what a name resolves to.
func firstSecretValue(secret *corev1.Secret) (string, string, bool) {
	for _, k := range sortedKeys(secret.Data) {
		return k, string(secret.Data[k]), true
	}
	return "", "", false
}

// revealName is §12.2's rendering of a revealed key name: the response carries "ANTHROPIC_API_KEY" for a
// Secret whose data key is `anthropic_api_key`, the upper-case env-var form the spec's example uses. A name
// already upper-case is unchanged, so the rule is a no-op on the shape the manifest writes.
func revealName(key string) string { return strings.ToUpper(key) }

// sessionPVC is the §4.7 result's pvc block: the claim a session's workspace volume points at and that
// claim's phase, which is the field §4.7's example calls out ("pvc": {"claim": "workspace", "phase":
// "Retained"}) after a scale-to-zero. A session with no PVC volume — the fixture's cmux-api-2 — gets no
// block rather than an empty one.
func (r *Router) sessionPVC(pod *corev1.Pod) *dto.SessionActionResultPVC {
	if r.deps.Kube == nil {
		return nil
	}
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim == nil || v.PersistentVolumeClaim.ClaimName == "" {
			continue
		}
		claim := v.PersistentVolumeClaim.ClaimName
		pvc, err := r.deps.Kube.GetPersistentVolumeClaim(claim)
		if err != nil {
			return &dto.SessionActionResultPVC{Claim: claim}
		}
		return &dto.SessionActionResultPVC{Claim: claim, Phase: string(pvc.Status.Phase)}
	}
	return nil
}

// sessionPersistenceFor is §4.7's persistence block on an action result. The survives half is the mount list
// podPersistence already computes; resetsOnWake is the spec's own pair of strings from §4.7's example,
// shipped verbatim for the same reason podPersistence ships §4.2's "everything else in $HOME" rather than
// inventing a per-runtime phrasing.
func sessionPersistenceFor(pod *corev1.Pod) *dto.SessionActionResultPersistence {
	p := podPersistence(pod)
	return &dto.SessionActionResultPersistence{
		Survives:     p.Survives,
		ResetsOnWake: []string{"$HOME dotfiles", "tools outside ~/workspace"},
	}
}
