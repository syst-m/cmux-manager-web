package api

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// provision.go — M9's API surface: POST /api/v1/sessions/{id} and DELETE /api/v1/sessions/{id}.
//
// The first time this API provisions rather than mutates a read-path object (C3's corrected
// reading of the M9 row). A POST renders the machine bundle through the WP104 seam —
// internal/kube/machine.go — into a target namespace the caller's grant set names, and a DELETE
// tears the machine down again. It is a new file rather than two rows appended to sessions.go
// because sessionPod's grant logic is *called*, not forked: the delete resolves {id} through the
// same spine the fifteen §4 routes share, and the create shares sessionScope's ruling with the
// list.
//
// The write conventions are the ones §1.7 and §4.7 give every other write: ?dryRun=true answers
// the server-computed plan (X-DryRun: true, audited as a dry-run, never as an execution), the
// Idempotency-Key header is declared on the spec row like every sibling's, and the delete is
// delete-adjacent — the second of OQ-3's flagged set beside scale and host-key regeneration — so
// a bare DELETE answers 428 dry_run_required and the teardown happens on the ?confirm=true
// replay. The create executes directly, the way restart and rollout do: provisioning is not
// delete-adjacent even though it can be undone by one.

// machineRenderer is WP104's seam, declared on the API side: the machine-bundle render and apply
// that internal/kube/machine.go provides (StatefulSet + Services from the named template,
// stamped cmux.io/rendered-from: sha256:<hash> and cmux.io/owner: <user> per D8), plus the
// EnsureNamespace helper its spec names, and the DestroyMachine the teardown needs. It is an
// interface rather than a Deps field because internal/kube was written concurrently by WP104 in
// another worktree; the signatures settled at the merge take WP104's shapes — kube.MachineSpec
// and kube.MachineResult are the types both sides share — and DestroyMachine is the inverse of
// ApplyMachine, not a fourth bespoke verb.
type machineRenderer interface {
	// ApplyMachine renders and applies the machine bundle into the spec's namespace, creating or
	// replacing the StatefulSet and its Services.
	ApplyMachine(ctx context.Context, spec kube.MachineSpec) (*kube.MachineResult, error)
	// EnsureNamespace creates the namespace when absent — the Namespace object plus the per-
	// namespace binding the informers need — and keeps it when present. Create-or-noop: the
	// absence half of "granted but absent" is decided cluster-side, here.
	EnsureNamespace(ctx context.Context, namespace string) (*kube.MachineResult, error)
	// DestroyMachine tears the machine down: the StatefulSet (cascading its pods, and the tmux
	// sessions inside them), the two Services the template names, and the workspace PVCs.
	DestroyMachine(ctx context.Context, namespace, name string) (*kube.MachineResult, error)
}

// The seam's load-bearing assertion: Deps.Kube is *kube.Client, so on every production router the
// default resolver below finds a real machineRenderer as long as both packages agree on the
// three signatures. Drift on either side fails this line at compile time — the merge-settled
// contract, pinned against a silent 501 in production that nothing else can see.
var _ machineRenderer = (*kube.Client)(nil)

// provisionApplier resolves the seam for a request. The default is the type assertion the merged
// tree makes real: Deps.Kube is *kube.Client, and once WP104's machine.go lands its methods on
// the Client the assertion succeeds on every production router. It is a variable for the same
// reason kube's defaultExecutorFactory is a field — the test fixture must hand the handler an
// applier a fake clientset does not have, and a package-level default is the one seam that
// needs no Deps field outside this package.
var provisionApplier = func(r *Router) machineRenderer {
	if m, ok := any(r.deps.Kube).(machineRenderer); ok {
		return m
	}
	return nil
}

// F2's boundary gates. Both values are substituted into the machine bundle's YAML by
// internal/kube/machine.go, so both are gated here at the door in §1.3's voice — and again by
// kube.validateMachine, because the seam is a contract, not a favor.
var (
	// ociImageRef is the character set a legitimate image reference carries: the registry host
	// (which may be an IP:port), the repository path, an optional :tag and an optional @digest.
	// Whitespace, control characters and YAML structural characters are all outside it — a value
	// matching it cannot restructure a manifest even if it reached the template as text. The
	// render itself no longer puts the image in the text at all (F2's structural half lives in
	// machine.go's sentinel + typed field-set); this is the honest 422 for a caller whose image
	// is garbage rather than a kube error about a rendered machine.
	ociImageRef = regexp.MustCompile(`^[A-Za-z0-9._:@/-]+$`)
	// dnsLabel is what a Kubernetes namespace is by construction (DNS-1123 label). __NAMESPACE__
	// is substituted into every document's metadata the same way __IMAGE__ was, and the grant-set
	// check does not constrain an admin at all — so the namespace is the one substitution channel
	// that was unvalidated for the role that can write anywhere. A namespace outside this grammar
	// cannot exist in the cluster the manifest is applied to; the 422 says so before the render.
	dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

// handleSessionCreate is POST /api/v1/sessions/{id} (index row 44, M9): provision the machine
// the {id} names.
//
// The order of the checks is the order a 403 and a 409 must not trade places in: the body and
// its validation first (a malformed create must not answer conflict against a pod it never
// named), then the grant-set check — the write counterpart of the list's scoping rule: a
// member's target namespace is one their grant set carries, and an admin is unscoped, so the
// same check passes every namespace they can see — and only then the conflict probe, which is
// scoped the same way: a session that already exists *outside* the caller's grant set is not a
// conflict they can see, and saying so would be the enumeration oracle the by-id ruling closes.
//
// EnsureNamespace runs on every create: it is create-or-noop, which is what makes "when the
// target namespace is granted but absent" one sentence without a cluster read to decide the
// "absent" half.
func (r *Router) handleSessionCreate(w http.ResponseWriter, req *http.Request) {
	applier := provisionApplier(r)
	if applier == nil {
		// The machine bundle does not exist in this build — WP104's package has not merged. The
		// route declares itself, so an unwired seam answers like every other unwired dependency.
		notImplemented(w, req)
		return
	}
	var body dto.MachineCreateRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	name := pathParam(req, "id")
	if !dnsNameish.MatchString(name) {
		writeValidationFailed(w, req, []string{"id: the session name must be a DNS label"})
		return
	}
	// F105: the route tree reserves `new` — `/machines/new` is the wizard, and a
	// machine named `new` would have its detail page permanently shadowed by it.
	// The router ranks the segments correctly, but the name itself was validated
	// nowhere, so the reservation lived only in a comment.
	if reservedSegments[name] {
		writeValidationFailed(w, req, []string{"id: " + strconv.Quote(name) + " is a reserved segment — it names a route of the manager, not a machine"})
		return
	}
	template := strings.TrimSpace(body.Template)
	if template == "" {
		template = "cmux"
	}
	if template != "cmux" && template != "orca" {
		writeValidationFailed(w, req, []string{"template: must be cmux or orca (D8's two machine templates)"})
		return
	}
	ns := strings.TrimSpace(body.Namespace)
	if ns == "" {
		writeValidationFailed(w, req, []string{"namespace: required (a namespace the caller's grant set carries)"})
		return
	}
	// F2: the namespace is substituted into the bundle's metadata as text, and an admin is
	// unscoped — the grant check below constrains no one here — so the grammar is enforced at the
	// door. A namespace is a DNS-1123 label; anything else cannot be one the manifest lands in.
	if !dnsLabel.MatchString(ns) {
		writeValidationFailed(w, req, []string{"namespace: must be a DNS label (lowercase letters, digits, hyphens, not starting or ending with a hyphen) — it names a Kubernetes namespace, not a template fragment"})
		return
	}
	// F110, closed the second time and the opposite way: the image is *optional*, and a blank one
	// takes the template's default — kube.defaultMachineImages' pinned newest registry tag,
	// resolved through the exported DefaultMachineImage so the boundary applies the same value
	// the apply will land and the plan's After["image"] below carries the real image, not "".
	// F110's first resolution (this field required, the promise retracted) was the honest reading
	// of a repo that named no image anywhere; the registry has since acquired real machine
	// repositories, so the default the wizard and the spec always promised now exists — pinned,
	// in one place, in the kube layer. The template is validated cmux-or-orca above, so the
	// lookup cannot miss; the ociImageRef gate below still runs over the defaulted value as a
	// backstop, and kube.machineDefaults applies the same default independently for Go callers.
	image := strings.TrimSpace(body.Image)
	if image == "" {
		image, _ = kube.DefaultMachineImage(template)
	}
	// F2: the image must be a bare reference — no whitespace, no control characters, no YAML
	// structure. The render no longer substitutes it as text at all (machine.go's sentinel), so
	// this is the field's honest shape check rather than the injection firewall; the firewall is
	// that the value only ever lands as a typed field on the StatefulSet.
	if !ociImageRef.MatchString(image) {
		writeValidationFailed(w, req, []string{"image: must be a bare image reference (letters, digits, and . _ : @ / - only — no whitespace or control characters)"})
		return
	}
	scope := r.sessionScope(req)
	if scope != nil && !scope[ns] {
		WriteErrorf(w, req, http.StatusForbidden, "forbidden",
			"namespace %q is outside the caller's grant set — provisioning writes into a namespace the caller holds (M9)", ns)
		return
	}
	owner := strings.TrimSpace(body.Owner)
	if owner == "" {
		if sub, ok := auth.SubjectFrom(req); ok {
			owner = sub.Username
		}
	}
	// F118: the probe resolves both spellings, the same two steps resolvePod walks — the bare name,
	// then the ordinal-0 pod a StatefulSet of that name materialises. Reading {id} accepts the set's
	// name (F109), so "a create is idempotent at the URL" is only true if the write's probe sees
	// what the reads resolve: POST /sessions/cmux-wp108-1 against an existing pod
	// cmux-wp108-1-0 is a conflict, not a silent re-apply. The scope check below runs against
	// whichever pod answered, exactly as it did against the bare name. F120 turned this into the
	// shared helper the rest of the family now calls, rather than a second copy of the two steps.
	existing, err := r.resolvePod(name)
	if err != nil && !kube.IsNotFound(err) {
		WriteAuthError(w, req, err)
		return
	}
	if existing != nil && (scope == nil || scope[existing.Namespace]) {
		WriteErrorf(w, req, http.StatusConflict, "conflict",
			"a session named %q already exists in %s (§1.3): a create is idempotent at the URL, not at the cluster",
			existing.Name, existing.Namespace)
		return
	}
	plan := dto.DryRunResponse{
		Action:    "sessions.create",
		SessionID: strPtrIfNotEmpty(name),
		Before:    map[string]any{"state": "absent"},
		After:     map[string]any{"namespace": ns, "template": template, "image": image, "owner": owner},
		SideEffects: []string{
			"the machine bundle (StatefulSet + Services) is applied in " + ns,
			"the namespace is ensured — created when absent, kept when present",
		},
		Reversibility: "DELETE /api/v1/sessions/" + name + " tears the machine down again",
	}
	// confirmRequired false: provisioning is not delete-adjacent. The flagged set is OQ-3's —
	// scale and host-key regeneration — and this write joins the teardown, not that pair.
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if _, err := applier.EnsureNamespace(req.Context(), ns); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	if _, err := applier.ApplyMachine(req.Context(), kube.MachineSpec{
		Name: name, Namespace: ns, Template: template, Image: image, Owner: owner,
	}); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: "sessions.create", Target: name,
		Before: plan.Before, After: plan.After,
	})
	_ = writeDTO(w, req, http.StatusCreated, dto.SessionActionResult{
		SessionID: name,
		Action:    plan.Action,
		Before:    plan.Before,
		After:     plan.After,
	})
}

// handleSessionDelete is DELETE /api/v1/sessions/{id} (index row 45, M9): the confirm-gated
// teardown. {id} resolves through sessionPod — the shared spine whose 404 covers both "no such
// session" and the scoped member's "not yours" — so the teardown's authorization is the same
// answer the fifteen read routes give for the same id. The gate is OQ-3's flagged half: a bare
// DELETE answers 428 until the replay carries ?confirm=true, and the audit row is written on the
// executed teardown alone (the dry-run arm audits itself inside writeGate).
func (r *Router) handleSessionDelete(w http.ResponseWriter, req *http.Request) {
	applier := provisionApplier(r)
	if applier == nil {
		notImplemented(w, req)
		return
	}
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	// F115: only the pod's controller ownerReference earns the machine teardown. The
	// StatefulSet's name is not the session's name — {id} addresses the POD — but the
	// ordinal-strip fallback is not a safe substitute here, because DestroyMachine deletes by
	// prefix (Services <name>, <name>-headless and every <name>-data-* PVC) and tolerates a
	// missing StatefulSet: a CronJob's Job pod named backup-1766553600 would destroy an
	// unrelated machine called `backup` and leave the addressed pod running. So the reference
	// is trusted or the pod is deleted — nothing else is handed to DestroyMachine.
	machine := controllerStatefulSet(pod)
	plan := dto.DryRunResponse{
		Action:    "sessions.delete",
		SessionID: strPtrIfNotEmpty(pod.Name),
		Before: map[string]any{
			"state":     podState(pod),
			"namespace": pod.Namespace,
			"startedAt": strPtrIfNotEmpty(podStartTime(pod)),
		},
		After: map[string]any{"state": "absent"},
	}
	// F117: the plan and the audit row name the machine that is actually torn down, not the pod
	// that was addressed. A machine is its StatefulSet, and POST restores *it* — re-provisioning
	// under the pod's name would mint a different set (<pod>-0) and a different machine.
	if machine != "" {
		plan.SideEffects = []string{
			"the StatefulSet " + machine + " and its Services are deleted (its pod cascades)",
			"the workspace PVC " + machine + "-data-* is reclaimed unless the reclaim policy retains it",
			"the machine's tmux sessions die with the pod",
		}
		plan.Reversibility = "provisioned again by POST /api/v1/sessions/" + machine +
			" — the same machine returns when its PVC " + machine + "-data-0 survived; " +
			"re-provisioning under the pod's name would mint a different machine"
	} else {
		plan.SideEffects = []string{
			"the pod is deleted — it has no owning StatefulSet, so no machine bundle is torn down",
			"the pod's tmux sessions die with it",
		}
		plan.Reversibility = "POST /api/v1/sessions/" + pod.Name +
			" creates a NEW machine (StatefulSet " + pod.Name + ", pod " + pod.Name +
			"-0) — this pod itself is not restored"
	}
	if !r.writeGate(w, req, plan, true) {
		return
	}
	if machine != "" {
		if _, err := applier.DestroyMachine(req.Context(), pod.Namespace, machine); err != nil {
			WriteAuthError(w, req, err)
			return
		}
	} else {
		// The addressed object is the pod, so the pod is what goes down — same call, same grace
		// period as restart (§4.1). A NotFound here is a concurrent teardown, which this delete
		// already wanted.
		if err := r.deps.Kube.DeletePod(req.Context(), pod.Name, pod.Spec.TerminationGracePeriodSeconds); err != nil && !kube.IsNotFound(err) {
			WriteAuthError(w, req, err)
			return
		}
	}
	target := pod.Name
	if machine != "" {
		// F117: the audit trail is the only record of what a teardown destroyed, so it names the
		// StatefulSet that went down — not a pod that was never the machine.
		target = machine
	}
	r.auditAction(req, logx.AuditEvent{
		Action: "sessions.delete", Target: target,
		Before: plan.Before, After: plan.After,
	})
	w.WriteHeader(http.StatusNoContent)
}
