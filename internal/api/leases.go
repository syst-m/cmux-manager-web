package api

import (
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// leases.go — api.md §8.2's four lease endpoints, the v1.1 surface (plan.md puts leases in v1.1 while
// the routes themselves are declared now, which is why they are rows in the table and not a comment).
//
// The one rule the whole group turns on is §8.2's "issue and rotate return the cleartext token exactly
// once": every later read shows the hash. That is why internal/lease has its own Lease type with a
// cleartext field and two projections — DTO() for the hash-only reads and DTOWithToken() for the two
// responses allowed to carry it — and why the handlers pick between them instead of serialising a
// struct that cannot express the difference.
//
// The write path the spec describes (the token landing at ~/.cmux/lease.json over the pods/exec
// bridge) is internal/lease's and M3's problem, not this file's: the handlers call the issuer and
// render what it returns.

// handleLeaseIssue is POST /api/v1/sessions/{id}/leases with {"ttl": "12h"} → the lease object
// **including the cleartext token** (api.md §8.2 row 1).
func (r *Router) handleLeaseIssue(w http.ResponseWriter, req *http.Request) {
	if r.deps.Issuer == nil {
		notImplemented(w, req)
		return
	}
	sessionID := pathParam(req, "id")
	// The issuer issues against a session it can see, and the pod's UID is what a later validation
	// compares against (§8.1's lease is bound to a pod, not to a name). resolvePod reads either of
	// the two spellings the API accepts, so the lease can be issued against the name the wizard gave
	// the machine and not only against the ordinal the controller materialised (F120). The miss
	// branch is untouched and still names the caller's own {id}; this is deliberately not sessionPod,
	// which would add a by-id scope check this route never had.
	pod, err := r.resolvePod(sessionID)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "session", sessionID)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	var body dto.LeaseTTLRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	ttl, err := parseDuration(body.TTL)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "ttl: %v", err)
		return
	}
	// WP40: the gate §8.2's write group was missing. These three handlers declared ?dryRun (and the
	// X-DryRun header) in openapi.yaml and then executed unconditionally — a declared parameter no
	// code read. Same shape as handleUserRole's gate: plan built from what the write changes,
	// confirmRequired false because §4.7/OQ-3 gates only scale and host-key regeneration.
	plan := dto.DryRunResponse{
		Action:        "lease.issue",
		Before:        map[string]any{"session": sessionID},
		After:         map[string]any{"session": sessionID, "ttl": ttl.String()},
		SideEffects:   []string{"the pod's ~/.cmux/lease.json is written with a new token, and the cleartext is returned exactly once (§8.2)"},
		Reversibility: "the new lease can be revoked (§8.2); the file dies with the pod's $HOME on replacement",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	actor, mode := actorFrom(req)
	doc, err := r.deps.Issuer.Issue(req.Context(), lease.IssueRequest{
		// pod.Name, not the {id} the caller typed. internal/lease's own comment pins the field:
		// "SessionID is the pod name the lease was issued for", and ListBySession is keyed on it —
		// so a lease issued under the set's name would be stored under a name no read of the pod
		// spelling ever looks up, and the token would be unreachable from the machine it binds to.
		// The lease is bound to a pod (§8.1); the {id} is how the caller found it. The dry-run plan
		// above still shows the caller's own name, which is the name they will look the row up under.
		SessionID:  pod.Name,
		SessionUID: string(pod.UID),
		TTL:        ttl,
		Actor:      actor,
		ActorMode:  mode,
	})
	if err != nil {
		writeLeaseError(w, req, sessionID, err)
		return
	}
	r.recordAction(req, logx.AuditEvent{
		Event:     "lease.issue",
		Action:    "lease.issue",
		Actor:     actor,
		ActorMode: mode,
		Session:   doc.SessionID,
		Target:    doc.ID,
		Result:    "ok",
	})
	// DTOWithToken, not DTO: this is one of the two responses allowed to show the cleartext.
	_ = writeDTO(w, req, http.StatusCreated, doc.DTOWithToken())
}

// handleLeaseList is GET /api/v1/sessions/{id}/leases — the list, with the token as hash plus
// fingerprint and never cleartext (§8.2 row 2).
func (r *Router) handleLeaseList(w http.ResponseWriter, req *http.Request) {
	if r.deps.Issuer == nil {
		notImplemented(w, req)
		return
	}
	sessionID := pathParam(req, "id")
	// F125: list under the identity the *issue* path stores the row under. F120 taught
	// handleLeaseIssue to resolve the set's name to its pod and store the lease under
	// pod.Name, so a lease issued as `cmux-wp108-1` lives under `cmux-wp108-1-0` — and a
	// list that reads by whatever string the caller typed finds nothing from the spelling
	// the wizard handed the machine. resolvePod is the same helper both lease routes now
	// walk, and it reads both spellings the API accepts (the pod name resolves as itself).
	//
	// Not sessionPod: this route never had a by-id scope check, and adding one here is a
	// behaviour change this finding is not about — the same argument the issue handler's
	// miss branch makes.
	//
	// The absent machine answers an *empty list*, not a 404, and that is the decision the
	// finding asked to make deliberately. A 404 would turn the list into an existence
	// check: it conflates "no leases" with "no such machine", and it would be a regression
	// for every caller that lists a stale or just-deleted id and gets an empty collection
	// today. A lease row can only exist for a machine that resolved when the lease was
	// issued, and a machine that resolves to no pod now answers an empty collection —
	// so the list skips the issuer entirely rather than ask a repository keyed on a
	// machine that resolved to nothing. A non-not-found error from the resolution (a
	// cache that is down, not a name that is absent) is still the caller's to hear
	// about, through the same envelope the issue path writes.
	var docs []lease.Lease
	pod, err := r.resolvePod(sessionID)
	if err != nil && !kube.IsNotFound(err) {
		writeLeaseError(w, req, sessionID, err)
		return
	}
	if err == nil {
		// The machine resolved: the rows live under the pod, whichever spelling the
		// caller typed. An absent machine (the IsNotFound arm above) leaves docs nil —
		// an empty collection, which is a list's honest answer and not a verdict on
		// the id.
		if docs, err = r.deps.Issuer.List(req.Context(), pod.Name); err != nil {
			writeLeaseError(w, req, sessionID, err)
			return
		}
		// F131: and also under the *set's* spelling, because F120 only moved the write
		// from that point forward. A row issued before F120 was stored under whatever the
		// caller typed, and a caller who typed the set's name left a row under the set's
		// name — a row the pod-only list above cannot see, silently. The set name comes
		// from the resolved pod (ownerStatefulSet: the controller ownerReference, failing
		// that the ordinal stripped), never from the caller's input, so the two reads are
		// over two different keys and neither can repeat the other. A pod with no
		// derivable set (a bare pod: no ownerReference, no numeric suffix) has only the
		// one spelling and skips the second read.
		//
		// One metric footnote: Issuer.List observes cmxweb_leases_active per spelling,
		// so the second read also publishes the set's own series. It is a distinct label
		// on the same gauge, not a conflicting write, and the series it describes is the
		// legacy rows' truth.
		if legacyName := ownerStatefulSet(pod); legacyName != "" && legacyName != pod.Name {
			legacy, lerr := r.deps.Issuer.List(req.Context(), legacyName)
			if lerr != nil {
				// F133 item 3: this failure is on a key the server derived, not one the
				// caller asked about, and the pod rows are already in hand — the review
				// asked whether to log and serve them. The decision is to keep failing,
				// for three reasons, the first of which the index changed:
				//   1. Pre-F132 the plausible failure was a context deadline on the
				//      second of two sequential scans. With leases_session_id_idx in
				//      place both reads are indexed probes; a failure now means real
				//      infrastructure trouble (a dropped connection, an exhausted
				//      request budget), which usually dooms more than this one read.
				//   2. Degrading needs a signal the response cannot carry: the DTO and
				//      openapi.yaml have no "partial" field, so a 200 would silently
				//      hide the legacy rows — F131's exact defect (rows a list cannot
				//      see) reintroduced, this time by our own hand.
				//   3. The failure is not lost: writeLeaseError's 500 branch keeps the
				//      full error in the F-10 sink under the request id the envelope
				//      quotes, and the caller can retry.
				writeLeaseError(w, req, sessionID, lerr)
				return
			}
			docs = mergeLeaseSpellings(docs, legacy)
		}
	}
	body := dto.LeaseListResponse{TotalCount: int64(len(docs))}
	for _, doc := range docs {
		body.Items = append(body.Items, doc.DTO())
	}
	_ = writeDTO(w, req, http.StatusOK, body)
}

// mergeLeaseSpellings merges handleLeaseList's two reads for one machine — the rows under the
// pod's name (every row F120+ writes) and the rows under the set's name (what a pre-F120 caller
// stored under the name they typed, F131) — into one newest-first list, deduplicating on the
// lease id with the pod row winning.
//
// The dedup is a tiebreak that the stores make nearly unreachable, and the reason matters: the id
// is a random per-lease handle (lease.NewID), not a function of the machine, and both stores key
// rows on it alone (MemoryLeases.byID, Postgres' primary key) — a row's spelling is its session_id
// field, and one id lives under exactly one spelling. A Put of an existing id replaces the row, it
// does not fork it, so the two lists can never share an id through the repository, and two rows
// for the same machine under the two spellings are two *different* leases — a legacy one and a
// current one, each with its own token — which the merged list must show both of, not choose
// between. Each DTO carries its stored sessionId, so the response says which spelling each row is
// under. The rule is still stated, and F133 made it executed: TestMergeLeaseSpellings-
// DeduplicatesOnIDWithThePodRowWinning feeds the merge one id in both lists directly — the input
// no store can produce — and asserts the pod row is the one that survives, so the tiebreak below
// runs on every test run instead of resting on this paragraph.
//
// The re-sort below is pinned the same way: TestMergeLeaseSpellingsSortsAcrossTheTwoInputs gives
// the merge a legacy row newer than the pod row, the one input shape the handler tests cannot
// construct, so removing the sort fails a test rather than passing silently.
func mergeLeaseSpellings(pod, legacy []lease.Lease) []lease.Lease {
	seen := make(map[string]bool, len(pod)+len(legacy))
	out := make([]lease.Lease, 0, len(pod)+len(legacy))
	for _, docs := range [][]lease.Lease{pod, legacy} {
		for _, doc := range docs {
			if seen[doc.ID] {
				continue
			}
			seen[doc.ID] = true
			out = append(out, doc)
		}
	}
	// Both inputs arrive newest-first (Issuer.List sorts); the merge re-sorts so the
	// combined list keeps §8.2's list contract across the two spellings, not within each.
	sort.SliceStable(out, func(i, j int) bool { return out[i].IssuedAt.After(out[j].IssuedAt) })
	return out
}

// handleLeaseAction is the mux handler for POST /api/v1/leases/{leaseId} — the single pattern that
// §8.2's :revoke and :rotate operations share, because Go's pattern grammar cannot attach a suffix to a
// wildcard and so auth.MuxPattern ends the pattern at the colon and the verb arrives inside the captured
// value. It reads that verb and calls the endpoint the request addressed; an unrecognised verb is a 400
// naming the two the spec defines, which is also what M3 gets if it adds a lease operation to the spec
// without adding a case here.
func (r *Router) handleLeaseAction(w http.ResponseWriter, req *http.Request) {
	switch action := pathValueAction(req, "leaseId"); action {
	case ":revoke":
		r.handleLeaseRevoke(w, req)
	case ":rotate":
		r.handleLeaseRotate(w, req)
	default:
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request",
			"unknown lease action %q (api.md §8.2 defines :revoke and :rotate)", action)
	}
}

// handleLeaseRevoke is POST /api/v1/leases/{leaseId}:revoke with {"reason": "pod replaced"} → the
// lease with state "revoked" (§8.2 row 3). Reached through handleLeaseAction, which owns the routing.
func (r *Router) handleLeaseRevoke(w http.ResponseWriter, req *http.Request) {
	if r.deps.Issuer == nil {
		notImplemented(w, req)
		return
	}
	// api.md's table shows the body inline but openapi.yaml declares no schema for it — the gap is in
	// the WP6 FOLLOW-UPS. The shape is read from the spec's example, {"reason": "…"}.
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	plan := dto.DryRunResponse{
		Action:        "lease.revoke",
		Before:        map[string]any{"leaseId": pathParam(req, "leaseId"), "state": "active"},
		After:         map[string]any{"leaseId": pathParam(req, "leaseId"), "state": "revoked"},
		SideEffects:   []string{"the token stops validating at the WS-PTY handshake (§8.2); the file left in the pod keeps the revoked token until it is replaced"},
		Reversibility: "a revoked lease cannot be un-revoked; a new issue replaces it",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	actor, mode := actorFrom(req)
	doc, err := r.deps.Issuer.Revoke(req.Context(), lease.RevokeRequest{
		LeaseID:   pathParam(req, "leaseId"),
		Reason:    lease.RevokeExplicit,
		Detail:    body.Reason,
		Actor:     actor,
		ActorMode: mode,
	})
	if err != nil {
		writeLeaseError(w, req, pathParam(req, "leaseId"), err)
		return
	}
	r.recordAction(req, logx.AuditEvent{
		Event:     "lease.revoke",
		Action:    "lease.revoke",
		Actor:     actor,
		ActorMode: mode,
		Session:   doc.SessionID,
		Target:    doc.ID,
		Result:    "ok",
	})
	_ = writeDTO(w, req, http.StatusOK, doc.DTO())
}

// handleLeaseRotate is POST /api/v1/leases/{leaseId}:rotate with {"ttl": "24h"} → the new lease with
// its cleartext token, the previous one staying valid until previousExpiresAt (§8.2 row 4 and the
// rotation-grace rule that keeps a mid-serve session from hard-401ing).
func (r *Router) handleLeaseRotate(w http.ResponseWriter, req *http.Request) {
	if r.deps.Issuer == nil {
		notImplemented(w, req)
		return
	}
	var body dto.LeaseTTLRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	ttl, err := parseDuration(body.TTL)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "ttl: %v", err)
		return
	}
	plan := dto.DryRunResponse{
		Action:        "lease.rotate",
		Before:        map[string]any{"leaseId": pathParam(req, "leaseId"), "state": "active"},
		After:         map[string]any{"leaseId": pathParam(req, "leaseId"), "ttl": ttl.String(), "previousToken": "valid until previousExpiresAt = rotation + --lease-rotation-grace (§8.2)"},
		SideEffects:   []string{"a new lease with a new cleartext token is issued; a session mid-serve picks up the rotated file without a hard 401 window"},
		Reversibility: "the previous token stays valid through the grace period, so the rotation can be undone by rotating back",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	actor, mode := actorFrom(req)
	doc, err := r.deps.Issuer.Rotate(req.Context(), pathParam(req, "leaseId"), ttl, actor)
	if err != nil {
		writeLeaseError(w, req, pathParam(req, "leaseId"), err)
		return
	}
	r.recordAction(req, logx.AuditEvent{
		Event:     "lease.rotate",
		Action:    "lease.rotate",
		Actor:     actor,
		ActorMode: mode,
		Session:   doc.SessionID,
		Target:    doc.ID,
		Result:    "ok",
	})
	_ = writeDTO(w, req, http.StatusOK, doc.DTOWithToken())
}

// ——— shared helpers ———

// actorFrom names who is making the call, for the issuer's audit and metric labels. It reads the
// subject the auth middleware put on the request, which is the only honest source: a handler that
// took the actor from a body field could be told anything (§6.2's "the authenticated principal, never
// the pod name").
//
// It never returns an empty mode (WP36). Two ways a request carries no subject: the gate never saw it
// (a direct handler call in a unit test), and the gate authenticated it to auth.Anonymous — the open
// group's ModeOff answer. Both are the same fact — no credential named the caller — and both now say
// so with the enum member openapi.yaml declares for exactly that case: via: none. Before WP36 the
// !ok arm returned "" and the anonymous arm carried KindNone verbatim, so the same request could be
// audited as via "none" or as via "" — and "" is not a member of the declared enum.
func actorFrom(req *http.Request) (actor, mode string) {
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		sub = auth.Anonymous()
	}
	return actorOf(sub)
}

// actorOf is the explicit-subject form of actorFrom: the subject comes from an argument rather than
// from the request, for the writes whose subject is established by the handler's outcome instead of by
// a credential the request already carried. POST /api/v1/login/local is the case in evidence — the
// request that logs in passes the gate anonymously, and the subject only exists once
// Local.Authenticate succeeds. actorOf is the derivation both forms share, so a resolved subject and
// a request-carried one are named by one rule: the actor is the subject's ID, the mode is its
// credential kind, and an empty kind is the anonymous case — auth.KindNone.
func actorOf(sub auth.Subject) (actor, mode string) {
	actor = sub.ID
	mode = string(sub.Credential)
	if mode == "" {
		mode = string(auth.KindNone)
	}
	return actor, mode
}

// parseDuration reads a dto.Duration ("12h", "30m") off the wire. time.ParseDuration covers the
// spec's own examples; a value it cannot express is a client bug, reported as invalid_request rather
// than silently defaulted to 12h.
func parseDuration(d string) (time.Duration, error) {
	if d == "" {
		return 0, nil // empty means "the issuer's configured default"
	}
	parsed, err := time.ParseDuration(d)
	if err != nil {
		return 0, err
	}
	if parsed < 0 {
		return 0, errNegativeDuration
	}
	return parsed, nil
}

// errNegativeDuration is the one duration error worth naming: time.ParseDuration accepts "-5m", and a
// negative TTL would mint a lease that is already expired.
var errNegativeDuration = errors.New("duration must not be negative")

// writeLeaseError renders an issuer error through the envelope, naming the lease the call addressed.
// The issuer's sentinels all map onto api.md §1.3's codes — a missing lease is a 404, a bad reason, an
// already-revoked lease or an over-long TTL is a 409 — so the handler does not re-derive them per
// endpoint and a caller gets the same code from the same failure on all four routes.
func writeLeaseError(w http.ResponseWriter, req *http.Request, id string, err error) {
	if errors.Is(err, lease.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
		notFound(w, req, "lease", id)
		return
	}
	WriteAuthError(w, req, err)
}
