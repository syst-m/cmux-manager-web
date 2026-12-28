package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// terminals.go — D6's /api/v1/terminals/* family: the index over store.TerminalSessions()'s ts_
// rows, and the route family C5 puts in M10. M7 shipped the repository with no reader for two
// waves; M10's exec hub (WP105) became its first reader by minting a row per exec session, and
// this family is the surface those rows were built for: POST registers one (machine plus an
// optional name), GET reads the index back, and DELETE *kills the tmux session and then the row*
// — a row without a session and a session without a row are both lies, so the delete commits in
// that order and a failed kill keeps the row.
//
// The rows are keyed like every M7 row: the id is the ts_ id store.NewID mints, the name is the
// tmux session's -s value (the UNIQUE column), and the socket is cmux-<appuser> — the same argv
// line wsExecCommand names, which is what keeps Alice and Bob off each other's servers on a
// shared machine. POST derives the name from the row id the same way wsExecResolve does when no
// name is offered, so the two minters cannot collide by construction.
//
// Scoping follows the sessions ruling: a member's ?namespace= outside their grant set answers 403
// on the list and 404 by id — the enumeration-oracle rule, restated for the terminal family —
// and an admin is unscoped. On top of the namespace grant, F3 made the by-id routes owner-checked
// (terminalRow): a terminal names its owner's tmux server, so a member reaches only their own rows
// within their granted namespaces, while the list is the intersection of the index with the grant
// set. POST checks the grant set on the target namespace like the create in provision.go does.

// handleTerminalsCreate is POST /api/v1/terminals (index row 46, M10): register a named terminal
// on a machine. The body carries the machine and — optionally — the tmux session name and the
// namespace; both optional fields have a derivation instead of a rejection: the name derives
// from the minted row id (wsExecResolve's own convention), and the namespace resolves from the
// machine's pod in the informer cache, so a wizard that knows only the machine names one
// terminal without restating what the cache already holds.
func (r *Router) handleTerminalsCreate(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	var body dto.TerminalSessionRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	machine := strings.TrimSpace(body.Machine)
	if machine == "" {
		writeValidationFailed(w, req, []string{"machine: required (the session's machine, e.g. cmux-dev-0)"})
		return
	}
	sub, _ := auth.SubjectFrom(req)
	// resolvePod reads either spelling the API accepts — the machine's name or the ordinal-0 pod its
	// StatefulSet materialises (F120) — so a wizard that knows only the name it posted can register a
	// terminal. The resolved *pod* is what the row records, not the name the caller typed: `machine` is
	// not a label here, DELETE /terminals/{id} execs the tmux kill with Pod: row.Machine, and an exec
	// against a StatefulSet name reaches no pod at all. The namespace resolves from the same pod.
	resolved, resolveErr := r.resolvePod(machine)
	ns := strings.TrimSpace(body.Namespace)
	if ns == "" {
		// The namespace has nowhere else to come from, so a miss here is the answer: a validation
		// failure naming the field the caller can supply, exactly as it always was.
		switch {
		case resolveErr == nil:
			ns, machine = resolved.Namespace, resolved.Name
		case !kube.IsNotFound(resolveErr):
			WriteAuthError(w, req, resolveErr)
			return
		default:
			writeValidationFailed(w, req, []string{
				"namespace: required — machine " + machine + " names no namespace the cache knows"})
			return
		}
	} else if resolveErr == nil {
		// The namespace was supplied, so a miss or a failure is not this request's to judge — the
		// pre-F120 behaviour, kept: only the name is normalised, to the pod the cache knows.
		machine = resolved.Name
	}
	if scope := r.sessionScope(req); scope != nil && !scope[ns] {
		WriteErrorf(w, req, http.StatusForbidden, "forbidden",
			"namespace %q is outside the caller's grant set — a terminal is registered on a machine in a namespace the caller holds (M10)", ns)
		return
	}
	id := store.NewID("ts")
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "term-" + id[len("ts_"):]
	}
	plan := dto.DryRunResponse{
		Action: "terminals.create",
		Before: map[string]any{"machine": machine},
		After:  map[string]any{"id": id, "name": name, "namespace": ns, "owner": sub.Username},
		SideEffects: []string{
			"a ts_ row is written; the tmux session starts on the machine's next attach",
		},
		Reversibility: "DELETE /api/v1/terminals/" + id + " kills the session and removes the row",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if err := r.deps.Store.TerminalSessions().Put(ctx, store.TerminalSession{
		ID:         id,
		Name:       name,
		Socket:     "cmux-" + wsAppUser(sub),
		Machine:    machine,
		Namespace:  ns,
		Owner:      sub.Username,
		LastSeenAt: now(),
	}); err != nil {
		if errors.Is(err, store.ErrInvalidConfig) {
			// The UNIQUE (name) column refusing the write: both drivers map the conflict out of
			// ErrInvalidConfig. A taken name is a conflict, not a server failure.
			WriteErrorf(w, req, http.StatusConflict, "conflict",
				"a terminal session named %q already exists — names are the ts_ table's UNIQUE column (§1.3)", name)
			return
		}
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: "terminals.create", Target: id,
		Before: plan.Before, After: plan.After,
	})
	_ = writeDTO(w, req, http.StatusCreated, terminalDTO(store.TerminalSession{
		ID: id, Name: name,
		Socket: "cmux-" + wsAppUser(sub), Machine: machine, Namespace: ns,
		Owner: sub.Username, CreatedAt: now(), LastSeenAt: now(),
	}))
}

// handleTerminalsList is GET /api/v1/terminals (index row 47, M10): the index, page by page.
// ?namespace= narrows it and carries the list's 403 rule for a member; §1.4's limit/cursor pair
// pages what remains.
func (r *Router) handleTerminalsList(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	nsParam := req.URL.Query().Get("namespace")
	scope := r.sessionScope(req)
	if scope != nil && nsParam != "" && !scope[nsParam] {
		WriteErrorf(w, req, http.StatusForbidden, "forbidden",
			"namespace %q is outside the caller's grant set (§9.2's ?namespace scoping)", nsParam)
		return
	}
	// F3(a): the grant set binds the ROWS, not only the parameter. TerminalSessions().List has no
	// grant or owner argument, so the scoped member's unparameterised read is filtered here —
	// handleSessions' own rule restated for the index: a member's list is the intersection of the
	// rows with their grant set. Before this, a member asking the index with no query parameters
	// received every ts_ row in the cluster: machine, namespace, owner username, tmux session
	// name and socket, across every tenant. ?namespace= inside the set needs no further work —
	// the store's own filter already isolates the rows to that namespace — so only the
	// unparameterised scoped read takes the intersection path.
	var (
		rows  []store.TerminalSession
		total int
		err   error
	)
	if scope != nil && nsParam == "" {
		rows, total, err = r.listTerminalsScoped(ctx, scope, limit(req), req.URL.Query().Get("cursor"))
	} else {
		rows, total, err = r.deps.Store.TerminalSessions().List(ctx, nsParam, limit(req), req.URL.Query().Get("cursor"))
	}
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	body := dto.TerminalSessionList{
		Items:      make([]dto.TerminalSession, 0, len(rows)),
		TotalCount: int64(total),
		NextCursor: cursor(total, len(rows)),
	}
	for _, row := range rows {
		body.Items = append(body.Items, terminalDTO(row))
	}
	_ = writeDTO(w, req, http.StatusOK, body)
}

// listTerminalsScoped is the scoped member's list read (F3(a)). TerminalSessions().List takes no
// grant or owner argument, so the intersection happens here: collect the whole index through the
// store's own cursor, drop the rows outside the caller's grant set, and page what remains in
// memory — the collect-then-page shape handleSessions runs over the pod cache, for the same
// reason.
//
// WS1 made the cursor load-bearing: with tabs the index answers N rows per user per machine, and
// the in-memory page used to answer the first `limit` rows and IGNORE the request's cursor — a
// member paging past the first page got the first page again, forever. The cursor (an offset,
// the store's own encoding) is now honoured: rows[offset:offset+n]. Two honesty caveats, both
// stated rather than papered over:
//
//   - totalCount is the store's unfiltered count (a LOWER BOUND on the granted total, never an
//     overcount). The granted rows were paged through anyway; knowing the granted total would mean
//     walking the whole index on every page. cursor() derives nextCursor from the requested limit
//     and the number returned, so the lower bound only ever ends pagination EARLY at worst —
//     a page whose rows ran out because the filtered set did, not because the bound said so.
//   - the walk is bounded by maxLimit-page steps over the store, unchanged from before.
func (r *Router) listTerminalsScoped(ctx context.Context, scope map[string]bool, n int, cursorParam string) ([]store.TerminalSession, int, error) {
	var matching []store.TerminalSession
	walk := ""
	for {
		page, tot, err := r.deps.Store.TerminalSessions().List(ctx, "", maxLimit, walk)
		if err != nil {
			return nil, 0, err
		}
		for _, row := range page {
			if scope[row.Namespace] {
				matching = append(matching, row)
			}
		}
		next := cursor(tot, len(page))
		if next == nil {
			break
		}
		walk = *next
	}
	total := len(matching)
	skip := 0
	if cursorParam != "" {
		// The store encodes the cursor as an offset; a malformed one is the caller's error and
		// answers as an empty page rather than a store failure — same shape page() answers it.
		if parsed, perr := strconv.Atoi(cursorParam); perr == nil && parsed > 0 {
			skip = parsed
		}
	}
	offset := skip
	if offset >= total {
		return nil, total, nil
	}
	if end := offset + n; end < total {
		matching = matching[offset:end]
	} else {
		matching = matching[offset:]
	}
	return matching, total, nil
}

// handleTerminalGet is GET /api/v1/terminals/{id} (index row 48, M10): one row by id. The
// by-id denial is the session spine's rule restated, and extended (F3(b)): 404 for a missing
// row, and 404 for a member whose grant set does not name the row's namespace or who does not
// own it — one 404 shape for both, so a probe cannot tell "not yours to see" from "does not
// exist".
func (r *Router) handleTerminalGet(w http.ResponseWriter, req *http.Request) {
	row, ok := r.terminalRow(w, req)
	if !ok {
		return
	}
	_ = writeDTO(w, req, http.StatusOK, terminalDTO(row))
}

// handleTerminalDelete is DELETE /api/v1/terminals/{id} (index row 49, M10): the teardown, in
// the order that keeps the index honest — kill the tmux session on the machine first, then
// remove the row. The kill is a one-shot pods/exec of `tmux -L <socket> kill-session -t
// <name>`: the same argv line wsExecCommand names for the attach, cut to the verb that ends a
// session. A failed kill answers before the delete, so the row outlives a teardown the machine
// refused rather than dying beside a session that still runs.
func (r *Router) handleTerminalDelete(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	row, ok := r.terminalRow(w, req)
	if !ok {
		return
	}
	ctx := req.Context()
	plan := dto.DryRunResponse{
		Action: "terminals.delete",
		Before: map[string]any{
			"id": row.ID, "name": row.Name, "machine": row.Machine,
			"namespace": row.Namespace, "socket": row.Socket,
		},
		After: map[string]any{"state": "gone"},
		SideEffects: []string{
			"the tmux session is killed on " + row.Machine,
			"the ts_ row is removed",
		},
		Reversibility: "the machine's next attach mints a fresh session and a fresh row",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	actor, _ := actorFrom(req)
	if err := r.deps.Kube.Exec(ctx, kube.ExecRequest{
		Pod:     row.Machine,
		Command: terminalKillCommand(row),
		Actor:   actor,
	}); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	if err := r.deps.Store.TerminalSessions().Delete(ctx, row.ID); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: "terminals.delete", Target: row.ID,
		Before: plan.Before, After: plan.After,
	})
	w.WriteHeader(http.StatusNoContent)
}

// terminalRow resolves the {id} a terminal route addresses and answers its error branches: 404
// for a missing row (the store's ErrNotFound), and the by-id denial for a member — which is
// two conditions behind one 404 (F3(b)). The grant set is the tenancy boundary: a member may
// address a row only in a namespace they hold. Ownership is the object boundary inside it: a row
// names a tmux server (cmux-<owner>) and the delete execs `kill-session` on it, so the row's
// capability belongs to its owner alone — a member granted team-a could otherwise read and delete
// another tenant's terminal in team-a, killing the victim's shell and taking the one handle for
// naming it in a delete of their own. This settles the exec hub's own contradiction: the exec
// path isolates per USER (the -L cmux-<appuser> socket keeps Alice and Bob off each other's
// servers), so a terminal is a per-user object; the namespace grant decides which namespaces a
// member may address at all, and ownership decides which rows within them. Both 404 as "no such
// terminal" — the enumeration-oracle rule — and admins bind neither: an admin may read and kill
// any row, on any socket.
func (r *Router) terminalRow(w http.ResponseWriter, req *http.Request) (store.TerminalSession, bool) {
	id := pathParam(req, "id")
	row, err := r.deps.Store.TerminalSessions().Get(req.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			notFound(w, req, "terminal session", id)
			return store.TerminalSession{}, false
		}
		WriteAuthError(w, req, err)
		return store.TerminalSession{}, false
	}
	if scope := r.sessionScope(req); scope != nil {
		sub, _ := auth.SubjectFrom(req)
		if !scope[row.Namespace] || (sub.Role != auth.RoleAdmin && row.Owner != sub.Username) {
			notFound(w, req, "terminal session", id)
			return store.TerminalSession{}, false
		}
	}
	return row, true
}

// terminalKillCommand is the argv DELETE /terminals/{id} execs on the machine: the kill half of
// the line wsExecCommand writes the attach with. The socket is the row's own — cmux-<appuser>
// as Put stamped it — so the kill lands on the server the session was born on even when the
// deleter is an admin and the owner someone else.
func terminalKillCommand(row store.TerminalSession) []string {
	return []string{"tmux", "-L", row.Socket, "kill-session", "-t", row.Name}
}

// terminalDTO projects a store row onto the wire shape the family answers with.
//
// WS1: Label is the ?tab= identity the row's session was created under — the first segment of a
// ts_<label>_<mint> row id (wsExecLabelSuffix), empty on every other row (a bare dial's, a
// POST-minted one's). It is rendered for the UI's benefit: the list intersects the grant set
// and now answers N rows per user per machine, so a row the SPA renders has to be able to say
// which tab it belongs to. Purely derivable, so no schema change (the id already carries it).
func terminalDTO(row store.TerminalSession) dto.TerminalSession {
	return dto.TerminalSession{
		ID:         row.ID,
		Name:       row.Name,
		Socket:     strPtrIfNotEmpty(row.Socket),
		Machine:    row.Machine,
		Namespace:  row.Namespace,
		Owner:      row.Owner,
		CreatedAt:  rfc3339(row.CreatedAt),
		LastSeenAt: rfc3339(row.LastSeenAt),
		Label:      wsExecLabelSuffix(row.ID),
	}
}
