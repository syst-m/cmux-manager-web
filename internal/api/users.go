package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// users.go — api.md §9 (v1.1): the user list, the role write, the namespace grant routes, and the
// API-token CRUD. §2.7's whoami read lives here too: it answers the same dto.User the list is made
// of, so the file owns the one user-shaped response in the API.
//
// M8 (WP101) moved the read and the role write off auth.LocalUsers and onto the store. The v1 read
// path was the local credential source (auth.LocalUsers) plus each account's token count — which is
// what v1 knew — and the table only existed so the v1.1 route had a route to answer through. Now
// store.Users() is the single user surface: buildDeps seeds the table from the auth Secret, login.go
// seeds it again at both mints (seedUser), and OIDC-only accounts — rows whose PasswordHash is the
// empty string LocalUsers structurally refuses to index — finally appear on the list. C1's
// consequence for this file: the `Auth.Local == nil → notImplemented` guard is gone, replaced by the
// guard the route always belonged behind (`Store == nil`), and source/sub come from the row instead
// of the credential that happened to authenticate.
//
// The grant routes are the same table's tenancy face: GET/POST /api/v1/users/{id}/namespaces and
// DELETE …/namespaces/{namespace} read and write store.Namespaces() — D2's bindings, keyed on the
// sub claim — the same rows auth.Config.Grants answers per request and login.go's default
// cmux-u-<username> seed creates. They are also what the session routes scope against: a member's
// session list is the intersection of the pod set with their grant set (sessions.go).
//
// The token routes are implemented against auth.MemoryTokenStore, the only v1 implementation: the
// Authenticator carries the TokenStore *interface* (Lookup only), and listing, minting or revoking
// needs the concrete store. The type assertion in tokenStore() is the honest version of that — when
// v1.1's Postgres-backed store lands, the interface grows the read methods and the assertion narrows.

// handleMe is GET /api/v1/me (api.md §2.7, index row 39): the whoami read — the authenticated
// subject projected onto dto.User, the same schema §9's list is built from, not a second user type.
//
// B1: the SPA called this URL before the spec declared it (WP7 closed the client half); WP8 gave
// it the spec entry, the doc row, and this handler in one commit. M8 added the one field the
// subject now carries that the table alone cannot answer: Namespaces — the grant set authenticate
// attached per request. C9 asserts it by value on the OIDC leg, which is what keeps §9.2's new
// User.namespaces field honest on this route.
func (r *Router) handleMe(w http.ResponseWriter, req *http.Request) {
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		// The app group's gate always stores a subject before the handler runs; a missing one is a
		// wiring bug, so it reports like every other handler-side failure (§1.3) instead of
		// answering an anonymous empty User.
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "no authenticated subject on the request")
		return
	}
	user := dto.User{
		ID:         sub.ID,
		Username:   sub.Username,
		Source:     userSource(sub, r.deps.Auth),
		Sub:        sub.ID,
		Groups:     sub.Groups,
		Role:       dto.Role(sub.Role),
		Namespaces: sub.Namespaces,
	}
	if tokens, hasTokens := r.tokenStore(); hasTokens {
		user.TokenCount = countTokens(tokens, sub.ID)
	}
	_ = writeDTO(w, req, http.StatusOK, user)
}

// userSource maps the subject's credential onto the spec's User.source enum (oidc | local | both).
// A Bearer token carries its owner, not its source: an owner in the local list reports the source
// that account has (§9.1's merge — the store's row decides "both"), and every other subject
// arrived via freeidp.
func userSource(sub auth.Subject, a *auth.Authenticator) string {
	switch sub.Credential {
	case auth.KindOIDC:
		return "oidc"
	case auth.KindLocal:
		return "local"
	default: // KindToken (and anonymous under --auth off)
		if a != nil && a.Local != nil {
			if _, found := a.Local.Get(sub.ID); found {
				return "local"
			}
		}
		return "oidc"
	}
}

// handleUsers is GET /api/v1/users (api.md §9.1, admin): the accounts the table holds, with their
// roles, token counts and grant sets. Store-driven since WP101 — the row's source and sub are the
// row's own, which is the only way an OIDC-only account (a row with the empty PasswordHash) is
// visible here at all: it was never in LocalUsers' index to begin with.
func (r *Router) handleUsers(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	tokens, hasTokens := r.tokenStore()
	users, total, err := r.deps.Store.Users().List(ctx, limit(req), req.URL.Query().Get("cursor"))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	// List is newest-first (the seq order); the route has always answered sorted by username, and
	// a page is sorted the same way so two pages of the same table read as one table.
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })

	// F88: the page's grant sets in one bulk read. namespacesOf used to run per row, so a
	// 100-row page was 1 list plus 100 index scans of the same table; ListForSubs answers the
	// whole sub set in one read on both drivers.
	subs := make([]string, len(users))
	for i, row := range users {
		subs[i] = grantSubKey(row)
	}
	grantsBySub, err := r.deps.Store.Namespaces().ListForSubs(ctx, subs)
	if err != nil {
		// The error policy F88 had to pick, and the pick is the read surface's own: the users
		// list does not 500 because one bulk lookup failed — namespaces degrade to empty exactly
		// as namespacesOf always degraded them, so one bad grant read cannot take the table down.
		// What changed is the silence: the failure is logged now, so a transient store fault is
		// visible instead of reading forever as "nothing granted".
		logx.Named(r.deps.Logger, logx.LoggerAPI).Warn("bulk namespace grant read failed; the page's namespaces answer empty",
			"error", err, "users", len(users))
		grantsBySub = map[string][]store.NamespaceGrant{}
	}
	body := dto.UserListResponse{TotalCount: int64(total)}
	for _, row := range users {
		u := store.UserDTO(row)
		if hasTokens {
			u.TokenCount = countTokens(tokens, row.Username)
		}
		u.Namespaces = grantNames(grantsBySub[grantSubKey(row)])
		body.Users = append(body.Users, u)
	}
	body.NextCursor = cursor(total, len(body.Users))
	_ = writeDTO(w, req, http.StatusOK, body)
}

// grantSubKey is the key a user's namespace grants are written and read under: the sub claim when
// the row carries one (every OIDC-minted row does — auth's grantSub names the same claim), and the
// row's id otherwise, which is the username for a local account. F64 pins the claim; this is the
// handler-side reader of the same convention.
func grantSubKey(u store.User) string {
	if u.Sub != "" {
		return u.Sub
	}
	return u.ID
}

// namespacesOf is one row's grant set — the per-row twin of the field /api/v1/me answers from the
// subject, used by the single-row reads (the role write's response). The users list does not go
// through it: F88 moved that page onto Namespaces().ListForSubs, one bulk read for every row.
// A failing read leaves it nil: the list is a read surface, and one bad grant lookup must not
// take the whole table down.
func namespacesOf(st store.Store, ctx context.Context, u store.User) []string {
	grants, err := st.Namespaces().ListForSub(ctx, grantSubKey(u))
	if err != nil {
		return nil
	}
	return grantNames(grants)
}

// grantNames projects a grant set onto the name list User.namespaces carries. An empty set is
// nil — the same null handleMe answers from a subject whose Namespaces authenticate left nil, so
// the two read surfaces share one empty shape.
func grantNames(grants []store.NamespaceGrant) []string {
	if len(grants) == 0 {
		return nil
	}
	out := make([]string, len(grants))
	for i, g := range grants {
		out[i] = g.Namespace
	}
	return out
}

// userByID resolves a {id} path parameter against the users table. Get is keyed on id; the route
// family has always accepted any casing of it (a write addressed as BOB resolved to bob), and
// rows carry the name as their id — so a miss retries once lowercased. Any other error propagates
// for the caller to map.
func userByID(ctx context.Context, repo store.UsersRepository, id string) (store.User, error) {
	u, err := repo.Get(ctx, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) || id == strings.ToLower(id) {
			return store.User{}, err
		}
		if lower, lerr := repo.Get(ctx, strings.ToLower(id)); lerr == nil {
			return lower, nil
		}
	}
	return u, err
}

// handleUserRole is PUT /api/v1/users/{id}/role (api.md §9.2, admin): set one account's role, with
// the body's message feeding the audit entry and §1.7's dry-run path alongside it.
//
// The write went through SetUsers(replaced) until M8: read the whole list, change one account's
// role, replace the list — lossless, but a rewrite of every row to move one field. The store now
// owns the row (WP99's UsersRepository), so the write is Users().SetRole: one row, no collateral
// by construction, and the response is the account re-read from the same table.
func (r *Router) handleUserRole(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	id := pathParam(req, "id")
	var body dto.RoleChangeRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	// auth.ParseRole is the same parser the credentials Secret is read with, so a role the config
	// rejects and a role this route rejects are the same set — and a typo cannot become "the most
	// permissive role" by way of an unvalidated string field.
	role, err := auth.ParseRole(string(body.Role))
	if err != nil {
		writeValidationFailed(w, req, []string{err.Error()})
		return
	}
	target, err := userByID(ctx, r.deps.Store.Users(), id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			WriteAuthError(w, req, err)
			return
		}
		notFound(w, req, "user", id)
		return
	}
	tokens, hasTokens := r.tokenStore()
	plan := dto.DryRunResponse{
		Action:        auditActionForPath(req.URL.Path),
		Before:        map[string]any{"role": string(target.Role)},
		After:         map[string]any{"role": string(role)},
		SideEffects:   []string{"the account's permissions change on its next request (roles resolve per request, §2.3)"},
		Reversibility: "the previous role is in the audit entry, so the change can be reverted by writing it back",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	// The write: one row's role, through the repository that owns the row.
	if err := r.deps.Store.Users().SetRole(ctx, target.ID, store.Role(role)); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: auditActionForPath(req.URL.Path),
		Target: target.Username,
		Before: plan.Before,
		After:  plan.After,
		Extra:  map[string]any{"message": body.Message},
	})
	// The response is the account as the store now holds it, re-read rather than echoed: openapi's
	// putUserRole answers "The user with the new role", and re-reading is what proves the write happened
	// instead of asserting it.
	updated, err := r.deps.Store.Users().Get(ctx, target.ID)
	if err != nil {
		// SetRole accepted the write, so the row exists; a miss here means the store changed
		// under the request, which is a wiring failure rather than a 404 about an account the caller
		// just successfully wrote.
		WriteErrorf(w, req, http.StatusInternalServerError, "internal",
			"user %s is not in the table after the role write", target.Username)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, rowUserDTO(r.deps.Store, ctx, updated, tokens, hasTokens))
}

// rowUserDTO projects a store row onto the wire user: the shared store.UserDTO plus the two fields
// the row does not carry — the token count, when the concrete token store is available, and the
// grant set. The list and the role write answer through it, so the two cannot describe the same
// account differently.
func rowUserDTO(st store.Store, ctx context.Context, u store.User, tokens *auth.MemoryTokenStore, hasTokens bool) dto.User {
	user := store.UserDTO(u)
	if hasTokens {
		user.TokenCount = countTokens(tokens, u.Username)
	}
	user.Namespaces = namespacesOf(st, ctx, u)
	return user
}

// pageSlice resolves the §1.4 limit/cursor pair for §9.2's two in-memory lists — the grant list
// and the token list, both of which have declared Limit/Cursor in openapi.yaml since M8 without
// applying them (F87). The cursor is the offset cursor() emits, the same encoding the store's
// page() reads, so a client pages these routes the way it pages the store-backed ones.
//
// The default stays backward-compatible: a request with no ?limit= answers the full set with a
// null nextCursor — exactly what both routes answered before F87, so no existing client changes
// behaviour. ?limit= gets a page: limit()'s clamped size skipping offset rows, with nextCursor
// pointing at the next page only while one remains (cursor() answers null when the page reaches
// the end). A cursor past the end is an empty page, like the store's page() answers it; a cursor
// that is not a non-negative integer is invalid_request, the caller's to fix.
func pageSlice(req *http.Request, total int) (offset, n int, err error) {
	if req.URL.Query().Get("limit") == "" {
		return 0, total, nil
	}
	offset = 0
	if c := req.URL.Query().Get("cursor"); c != "" {
		v, cerr := strconv.Atoi(c)
		if cerr != nil || v < 0 {
			return 0, 0, fmt.Errorf("cursor %q is not a page offset", c)
		}
		offset = v
	}
	if offset > total {
		offset = total
	}
	n = limit(req)
	if offset+n > total {
		n = total - offset
	}
	return offset, n, nil
}

// handleUserNamespaces is GET /api/v1/users/{id}/namespaces (api.md §9.2 / M8, admin): the user's
// namespace grants, row by row — the same set User.namespaces carries on the list, projected with
// the sub and the grant clock instead of as a bare name list. F87 gave it the limit/cursor
// parameters the spec row has always declared, through the same pageSlice both §9.2 lists share.
func (r *Router) handleUserNamespaces(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	target, err := userByID(ctx, r.deps.Store.Users(), pathParam(req, "id"))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			WriteAuthError(w, req, err)
			return
		}
		notFound(w, req, "user", pathParam(req, "id"))
		return
	}
	grants, err := r.deps.Store.Namespaces().ListForSub(ctx, grantSubKey(target))
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	total := len(grants)
	offset, n, err := pageSlice(req, total)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	body := dto.NamespaceListResponse{TotalCount: int64(total)}
	for _, g := range grants[offset : offset+n] {
		body.Namespaces = append(body.Namespaces, dto.NamespaceGrant{
			Namespace: g.Namespace,
			Sub:       g.Sub,
			Username:  g.Username,
			GrantedAt: rfc3339(g.GrantedAt),
		})
	}
	body.NextCursor = cursor(total, offset+n)
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleUserNamespacePut is POST /api/v1/users/{id}/namespaces (api.md §9.2 / M8, admin): grant the
// user one namespace. The namespace is trimmed once and every later use — the required-check, the
// re-assert lookup, the stored row, the response re-read — quotes that one value; the message
// feeds the audit entry the way §9.2's role write feeds its own, and an existing grant for the
// same namespace is re-asserted with its grantedAt preserved — the Upsert-shaped idempotency
// every store write in the wave shares, applied here through the one Put the repository has.
func (r *Router) handleUserNamespacePut(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	target, err := userByID(ctx, r.deps.Store.Users(), pathParam(req, "id"))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			WriteAuthError(w, req, err)
			return
		}
		notFound(w, req, "user", pathParam(req, "id"))
		return
	}
	var body dto.NamespaceGrantRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	// The namespace as it will be stored: the required-check validates the trimmed value, so the
	// stored value is the trimmed one — otherwise " cmux-u-bob " passes the check and lands as a
	// grant no ListForSub or sessions scope ever names.
	ns := strings.TrimSpace(body.Namespace)
	if ns == "" {
		writeValidationFailed(w, req, []string{"namespace: required (e.g. cmux-u-alice)"})
		return
	}
	subKey := grantSubKey(target)
	// A grant already held survives the write with its original clock: Put replaces the row, and
	// re-asserting a grant must not rewrite history the audit trail could quote. The read failure
	// propagates the way DELETE's does — a store that cannot answer the re-assertion check has no
	// re-assertion to give.
	grantedAt := time.Time{}
	existing, err := r.deps.Store.Namespaces().ListForSub(ctx, subKey)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	for _, g := range existing {
		if g.Namespace == ns {
			grantedAt = g.GrantedAt
		}
	}
	plan := dto.DryRunResponse{
		Action:        auditActionForPath(req.URL.Path),
		Before:        map[string]any{"sub": subKey, "namespace": ns, "granted": !grantedAt.IsZero()},
		After:         map[string]any{"sub": subKey, "namespace": ns, "granted": true},
		SideEffects:   []string{"the user's grant set gains the namespace; it takes effect on their next request — grants resolve per request (M8)"},
		Reversibility: "the grant is removed again by DELETE …/namespaces/{namespace}",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if err := r.deps.Store.Namespaces().Put(ctx, store.NamespaceGrant{
		Namespace: ns,
		Sub:       subKey,
		Username:  target.Username,
		GrantedAt: grantedAt,
	}); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: auditActionForPath(req.URL.Path),
		Target: target.Username,
		Before: plan.Before,
		After:  plan.After,
		Extra:  map[string]any{"message": body.Message},
	})
	// The response is the grant as the store now holds it — re-read, so grantedAt is the store's
	// stamp and not this handler's best guess at it.
	if grant, ok := grantByName(r.deps.Store, ctx, subKey, ns); ok {
		_ = writeDTO(w, req, http.StatusOK, grant)
		return
	}
	WriteErrorf(w, req, http.StatusInternalServerError, "internal",
		"grant %s/%s is not in the table after the write", subKey, ns)
}

// handleUserNamespaceDelete is DELETE /api/v1/users/{id}/namespaces/{namespace} (api.md §9.2 /
// M8, admin): revoke one namespace. A delete has no response body (§1.1), so the answer is a bare
// 204. This is the mirror of the session routes' denial: a member who does not hold a namespace
// is scoped out of it here, and a member the table still holds is taken off their list.
func (r *Router) handleUserNamespaceDelete(w http.ResponseWriter, req *http.Request) {
	if r.deps.Store == nil {
		notImplemented(w, req)
		return
	}
	ctx := req.Context()
	target, err := userByID(ctx, r.deps.Store.Users(), pathParam(req, "id"))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			WriteAuthError(w, req, err)
			return
		}
		notFound(w, req, "user", pathParam(req, "id"))
		return
	}
	ns := pathParam(req, "namespace")
	subKey := grantSubKey(target)
	// The trailing /{namespace} segment is the grant's identity, not part of the action — the
	// row and the dry-run plan both name the auditActionForPath of the grant family itself.
	action := auditActionForPath(strings.TrimSuffix(req.URL.Path, "/"+ns))
	// Existence is checked before the gate so the 404 does not depend on a dry run — and an
	// unknown grant answers 404 rather than staging a delete for nothing.
	grants, err := r.deps.Store.Namespaces().ListForSub(ctx, subKey)
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	if !containsGrant(grants, ns) {
		notFound(w, req, "namespace", ns)
		return
	}
	plan := dto.DryRunResponse{
		Action:        action,
		Before:        map[string]any{"sub": subKey, "namespace": ns, "granted": true},
		After:         map[string]any{"sub": subKey, "namespace": ns, "granted": false},
		SideEffects:   []string{"the user's grant set loses the namespace; it takes effect on their next request — grants resolve per request (M8)"},
		Reversibility: "the grant is written back by POST …/namespaces with the namespace in the body",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if err := r.deps.Store.Namespaces().Delete(ctx, subKey, ns); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	r.auditAction(req, logx.AuditEvent{
		Action: action,
		Target: target.Username,
		Before: plan.Before,
		After:  plan.After,
	})
	w.WriteHeader(http.StatusNoContent)
}

// grantByName re-reads one grant for the write response. A miss after a successful write is a
// wiring failure, so the caller treats it as such rather than as a 404.
func grantByName(st store.Store, ctx context.Context, sub, namespace string) (dto.NamespaceGrant, bool) {
	grants, err := st.Namespaces().ListForSub(ctx, sub)
	if err != nil {
		return dto.NamespaceGrant{}, false
	}
	for _, g := range grants {
		if g.Namespace == namespace {
			return dto.NamespaceGrant{
				Namespace: g.Namespace,
				Sub:       g.Sub,
				Username:  g.Username,
				GrantedAt: rfc3339(g.GrantedAt),
			}, true
		}
	}
	return dto.NamespaceGrant{}, false
}

// containsGrant reports whether the user holds the namespace.
func containsGrant(grants []store.NamespaceGrant, namespace string) bool {
	for _, g := range grants {
		if g.Namespace == namespace {
			return true
		}
	}
	return false
}

// handleUserTokensList is GET /api/v1/users/{id}/tokens (api.md §9.2, admin): the account's tokens —
// ids, names, roles, expiry, last use. Never the values (§2.4: the raw value is stored hashed and
// shown once, at creation). F87 gave it the limit/cursor parameters the spec row has always
// declared, through the same pageSlice the grant list shares.
func (r *Router) handleUserTokensList(w http.ResponseWriter, req *http.Request) {
	tokens, ok := r.tokenStore()
	if !ok {
		notImplemented(w, req)
		return
	}
	owner := pathParam(req, "id")
	// Filter first, page second: totalCount is the owner's whole set, the page a window of it —
	// Tokens() answers sorted by id, so the window is stable across pages.
	matched := make([]auth.TokenRecord, 0, len(tokens.Tokens()))
	for _, t := range tokens.Tokens() {
		if t.Owner == owner && !t.Revoked {
			matched = append(matched, t)
		}
	}
	total := len(matched)
	offset, n, err := pageSlice(req, total)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	body := dto.TokenListResponse{TotalCount: int64(total)}
	for _, t := range matched[offset : offset+n] {
		body.Tokens = append(body.Tokens, apiTokenDTO(t))
	}
	body.NextCursor = cursor(total, offset+n)
	_ = writeDTO(w, req, http.StatusOK, body)
}

// handleUserTokensCreate is POST /api/v1/users/{id}/tokens (api.md §9.2, admin): mint a token and
// return its value once — dto.TokenCreateResult carries both the record and the cleartext, the same
// one-shot rule §8.2 applies to a lease token.
func (r *Router) handleUserTokensCreate(w http.ResponseWriter, req *http.Request) {
	tokens, ok := r.tokenStore()
	if !ok {
		notImplemented(w, req)
		return
	}
	var body dto.TokenCreateRequest
	if err := decodeJSON(req, &body); err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "%v", err)
		return
	}
	owner := pathParam(req, "id")
	role := body.Role
	if role == "" {
		// An unset role inherits the account's — §9.2 allows a token to be narrower than its owner's
		// role, never wider, so the account is the default rather than admin.
		if r.deps.Auth != nil && r.deps.Auth.Local != nil {
			if u, found := r.deps.Auth.Local.Get(owner); found {
				role = dto.Role(u.Role)
			}
		}
	}
	if role == "" {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request",
			"role is required: no account %q to inherit one from", owner)
		return
	}
	expiresAt, err := parseTimestamp(body.ExpiresAt)
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "expiresAt: %v", err)
		return
	}
	// WP40: the gate §9.2's write group was missing. Both token writes declared ?dryRun in
	// openapi.yaml and then executed unconditionally. Plan built from what the write changes,
	// same shape as handleUserRole's; confirmRequired false (§4.7/OQ-3 gates only scale and host
	// keys). It sits after the 404/400 checks, so a plan is only promised for a write that would
	// otherwise proceed.
	plan := dto.DryRunResponse{
		Action:        "auth.token.create",
		Before:        map[string]any{"owner": owner},
		After:         map[string]any{"owner": owner, "role": string(role)},
		SideEffects:   []string{"the account gains an API-token credential; the value is returned exactly once and stored hashed (§2.4)"},
		Reversibility: "revoking the token removes it — a token is deleted, not deactivated (§9.2)",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	raw, err := auth.NewToken()
	if err != nil {
		WriteAuthError(w, req, err)
		return
	}
	rec := auth.TokenRecord{
		ID:          tokenID(raw),
		Owner:       owner,
		Role:        auth.Role(role),
		CreatedAt:   now(),
		ExpiresAt:   expiresAt,
		Description: body.Name,
	}
	if err := tokens.Add(raw, rec); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	actor, mode := actorFrom(req)
	r.recordAction(req, logx.AuditEvent{
		Event:     "auth.token.create",
		Action:    "auth.token.create",
		Actor:     actor,
		ActorMode: mode,
		Target:    rec.ID,
		Result:    "ok",
	})
	_ = writeDTO(w, req, http.StatusCreated, dto.TokenCreateResult{ApiToken: apiTokenDTO(rec), Token: raw})
}

// handleUserTokenDelete is DELETE /api/v1/users/{id}/tokens/{tokenId} (api.md §9.2, admin): revoke one
// token. A delete has no response body (§1.1), so the answer is a bare 204.
func (r *Router) handleUserTokenDelete(w http.ResponseWriter, req *http.Request) {
	tokens, ok := r.tokenStore()
	if !ok {
		notImplemented(w, req)
		return
	}
	id := pathParam(req, "tokenId")
	if _, found := tokenByID(tokens, id); !found {
		notFound(w, req, "token", id)
		return
	}
	plan := dto.DryRunResponse{
		Action:        "auth.token.delete",
		Before:        map[string]any{"tokenId": id, "state": "active"},
		After:         map[string]any{"tokenId": id, "state": "revoked"},
		SideEffects:   []string{"the token fails bearer auth on its next request (§2.4)"},
		Reversibility: "a revoked token cannot be un-revoked; the owner mints a new one",
	}
	if !r.writeGate(w, req, plan, false) {
		return
	}
	if err := tokens.Revoke(id); err != nil {
		WriteAuthError(w, req, err)
		return
	}
	actor, mode := actorFrom(req)
	r.recordAction(req, logx.AuditEvent{
		Event:     "auth.token.delete",
		Action:    "auth.token.delete",
		Actor:     actor,
		ActorMode: mode,
		Target:    id,
		Result:    "ok",
	})
	w.WriteHeader(http.StatusNoContent)
}

// ——— helpers ———

// tokenStore returns the concrete token store behind the Authenticator's interface field. The bool is
// false when the router has no token source at all, which is what turns the three token routes into
// 501 rather than a nil dereference.
func (r *Router) tokenStore() (*auth.MemoryTokenStore, bool) {
	if r.deps.Auth == nil {
		return nil, false
	}
	if ts, ok := r.deps.Auth.Tokens.(*auth.MemoryTokenStore); ok {
		return ts, true
	}
	return nil, false
}

// countTokens is the per-account count dto.User.TokenCount carries.
func countTokens(tokens *auth.MemoryTokenStore, owner string) int64 {
	var n int64
	for _, t := range tokens.Tokens() {
		if t.Owner == owner && !t.Revoked {
			n++
		}
	}
	return n
}

// tokenByID finds one stored record by id. auth.MemoryTokenStore keys by hash and has no Get, so the
// delete handler scans — the store is a map, and v1.1's table replaces the scan with a WHERE.
func tokenByID(tokens *auth.MemoryTokenStore, id string) (auth.TokenRecord, bool) {
	for _, t := range tokens.Tokens() {
		if t.ID == id {
			return t, true
		}
	}
	return auth.TokenRecord{}, false
}

// tokenID derives a record id from the token value: the prefix plus the first bytes of its hash. It is
// derived rather than random because the id identifies one value, and a caller that lost the value has
// also lost the id — which is what §9.2's list-plus-delete flow assumes.
func tokenID(raw string) string {
	sum := auth.HashToken(raw)
	if len(sum) > 8 {
		sum = sum[:8]
	}
	return "tok_" + sum
}

// apiTokenDTO projects a stored record onto dto.ApiToken — the hash-side view, with no value field
// that could leak (§2.4: shown once at creation, never again).
func apiTokenDTO(t auth.TokenRecord) dto.ApiToken {
	return dto.ApiToken{
		ID:         t.ID,
		Owner:      t.Owner,
		Role:       dto.Role(t.Role),
		Name:       strPtrIfNotEmpty(t.Description),
		ExpiresAt:  rfc3339(t.ExpiresAt),
		CreatedAt:  rfc3339(t.CreatedAt),
		LastUsedAt: rfc3339(t.LastUsedAt),
	}
}
