package api

// owners.go — wp-users-rbac's machine-owner pair (api.md §3 index rows 50–51):
// the `cmux.io/owner` stamp as a read/write surface.
//
// The user ask this package answers: "No multi-user management or permission
// assignments of machines or access to namespaces once a new user is created."
// The ruling it works under (agreed with the user, not relitigated here): the
// namespace-grant set stays the single permission model — `sessionScope` is the
// access ruling and it fails closed — so this file adds **no second ACL**. What
// it adds is the legibility and reassignment half: who the D8 stamp names, and
// an administrative write that moves the stamp.
//
// The stamp itself is `kube`'s business: `stamp()` writes it onto the rendered
// StatefulSet at create time (D8, internal/kube/machine.go), and the constant
// there is unexported. This file re-spells the string rather than exporting the
// constant, because the two sides must not be edited independently: kube owns the
// write-at-create, this file owns the read and the reassignment. The one place
// the two must agree is the value — "cmux.io/owner" — and a rename on either
// side breaks the e2e journey 23 leg that reads the stamp back through both.
//
// Both routes sit behind sessionPod, which is the enumeration-oracle ruling
// (§4.1): a pod is resolved by either spelling (bare name, ordinal-0 pod), and
// a scoped caller whose grant set does not name the pod's namespace answers
// **404 "no such session"** — never 403, never a body that distinguishes
// "exists but not yours" from "does not exist". The read is a read (R):
// whoever may read the machine may read who its stamp names. The write is
// administrative (A): reassignment belongs to the users surface — the role and
// grant writes in users.go — not to the machine's own lifecycle.

import (
	"encoding/json"
	"net/http"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// ownerAnnotation is the D8 stamp — the same value internal/kube's stamp()
// writes at create time. See the package comment for why it is re-spelled here.
const ownerAnnotation = "cmux.io/owner"

// handleSessionOwner is GET …/owner (index row 50, read-only): the stamp off the
// machine's StatefulSet. A machine whose set carries no stamp — a fixture
// machine, or one created before the stamp existed — answers `{"owner": null}`:
// the field is nullable because the absence is a real state, not a failure.
func (r *Router) handleSessionOwner(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	sts, ok := r.machineStatefulSet(w, req, pod)
	if !ok {
		return
	}
	_ = writeDTO(w, req, http.StatusOK, ownerResponse(sts))
}

// handleSessionOwnerSet is PUT …/owner (index row 51, admin): reassign the stamp.
// The write is a strategic-merge patch of one annotation — metadata only, nothing
// restarts, and the annotation is the same one the provision's ApplyMachine
// stamped, so `kubectl get sts -o yaml` and this route always agree about who
// owns the machine. §1.7's probe works like every other write's: ?dryRun=true
// answers the plan, the confirmed replay executes under the same key.
//
// The response carries the stamp as written — from the patched object the API
// server returned, not a re-read of the informer cache, which may not have
// observed the patch yet.
func (r *Router) handleSessionOwnerSet(w http.ResponseWriter, req *http.Request) {
	pod, ok := r.sessionPod(w, req)
	if !ok {
		return
	}
	var body dto.MachineOwnerChangeRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	// The stamp is trimmed once and every later use — the required-check, the
	// plan, the patch, the response — quotes that one value, the convention
	// handleUserNamespacePut set for the grant family. A whitespace-only owner
	// is a body problem: 422 validation_failed, §1.3's shape.
	owner := strings.TrimSpace(body.Owner)
	if owner == "" {
		writeValidationFailed(w, req, []string{"owner: required (e.g. alice)"})
		return
	}
	sts, ok := r.machineStatefulSet(w, req, pod)
	if !ok {
		return
	}
	before := sts.Annotations[ownerAnnotation]
	plan := dto.DryRunResponse{
		Action:    auditActionForPath(req.URL.Path),
		SessionID: strPtrIfNotEmpty(pod.Name),
		Before:    map[string]any{"owner": before},
		After:     map[string]any{"owner": owner},
		SideEffects: []string{
			"the cmux.io/owner annotation on statefulset " + sts.Name + " is rewritten",
			"nothing restarts — the stamp is metadata, and the grant set (§9.2) is unchanged: reassignment moves the label, not the access ruling",
		},
		Reversibility: "the previous value is in the audit entry and the plan, so the stamp can be written back",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{ownerAnnotation: owner},
		},
	})
	if err != nil {
		// A map[string]string marshals; the branch exists so the compiler sees
		// no unchecked path rather than because it can fire.
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "owner patch: %v", err)
		return
	}
	patched, err := r.deps.Kube.PatchStatefulSet(req.Context(), sts.Name, patch)
	if err != nil {
		if kube.IsNotFound(err) {
			// The pod existed a moment ago (sessionPod resolved it); a set that
			// vanished underneath is the same not_found the rollout spine words.
			notFound(w, req, "statefulset", sts.Name)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: auditActionForPath(req.URL.Path),
		Target: pod.Name,
		Before: map[string]any{"owner": strPtrIfNotEmpty(before)},
		After:  map[string]any{"owner": owner},
		Extra:  extraOwnerAudit(body.Message, sts.Name),
	})
	_ = writeDTO(w, req, http.StatusOK, ownerResponse(patched))
}

// extraOwnerAudit is the audit row's Extra map: the message the body carried and
// the set the stamp lives on, both of which a log reader wants and neither of
// which belongs in the before/after pair.
func extraOwnerAudit(message, stsName string) map[string]any {
	extra := map[string]any{"statefulset": stsName}
	if message != "" {
		extra["message"] = message
	}
	return extra
}

// machineStatefulSet resolves the StatefulSet the stamp lives on: the pod's
// controller ownerReference, failing that the convention's other direction
// (ownerStatefulSet), and the cache read behind it. Like sessionOwner, it
// answers the request itself on failure — 422 for a session with no owning set,
// the §1.3 not_found for a set the cache does not hold — and the bool is the
// only signal a caller needs: false means the response is already on the wire.
func (r *Router) machineStatefulSet(w http.ResponseWriter, req *http.Request, pod *corev1.Pod) (*appsv1.StatefulSet, bool) {
	name := ownerStatefulSet(pod)
	if name == "" {
		// sessionOwner's ruling, borrowed: §4.7's actions and this one both take
		// the StatefulSet as their object, and a session without one is a request
		// that cannot be satisfied — the machine exists, the caller addressed it.
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed",
			"session %s has no owning StatefulSet, so it carries no owner stamp", pod.Name)
		return nil, false
	}
	sts, err := r.deps.Kube.GetStatefulSet(name)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "statefulset", name)
			return nil, false
		}
		WriteAuthError(w, req, err)
		return nil, false
	}
	return sts, true
}

// ownerResponse projects a StatefulSet's stamp onto the wire shape. A missing
// annotation answers a nil Owner — the spec's `"owner": {type: ["string","null"]}`
// is nullable because a fixture machine carries no stamp, and the null is the
// honest answer, not an error.
func ownerResponse(sts *appsv1.StatefulSet) dto.MachineOwnerResponse {
	out := dto.MachineOwnerResponse{}
	if v, ok := sts.Annotations[ownerAnnotation]; ok && v != "" {
		out.Owner = &v
	}
	return out
}
