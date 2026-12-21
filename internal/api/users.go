package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// users.go — api.md §9 (v1.1): the user list, the role write, and the API-token CRUD. §2.7's
// whoami read lives here too: it answers the same dto.User the list is made of, so the file owns
// the one user-shaped response in the API.
//
// v1 has no users table — plan.md puts it in v1.1 and api.md §2.3 says roles resolve per request from
// the Secret / freeidp group claim — so the "list" is the local credential source (auth.LocalUsers)
// plus each account's token count, which is exactly what v1 knows. The endpoint exists now so the
// v1.1 table has a route to answer through instead of a route to add.
//
// The token routes are implemented against auth.MemoryTokenStore, the only v1 implementation: the
// Authenticator carries the TokenStore *interface* (Lookup only), and listing, minting or revoking
// needs the concrete store. The type assertion in tokenStore() is the honest version of that — when
// v1.1's Postgres-backed store lands, the interface grows the read methods and the assertion narrows.

// handleMe is GET /api/v1/me (api.md §2.7, index row 39): the whoami read — the authenticated
// subject projected onto dto.User, the same schema §9's list is built from, not a second user type.
//
// B1: the SPA called this URL before the spec declared it (WP7 closed the client half); WP8 gave
// it the spec entry, the doc row, and this handler in one commit. M3 fills body detail against
// the signature below — web/src/api/types.ts's User is what the SPA keeps deserialising either way.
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
		ID:       sub.ID,
		Username: sub.Username,
		Source:   userSource(sub, r.deps.Auth),
		Sub:      sub.ID,
		Groups:   sub.Groups,
		Role:     dto.Role(sub.Role),
	}
	if tokens, hasTokens := r.tokenStore(); hasTokens {
		user.TokenCount = countTokens(tokens, sub.ID)
	}
	_ = writeDTO(w, req, http.StatusOK, user)
}

// userSource maps the subject's credential onto the spec's User.source enum (oidc | local | both).
// A Bearer token carries its owner, not its source: an owner in the local list reports the source
// that account has (§9.1's merge — the v1.1 users table decides "both"), and every other subject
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

// handleUsers is GET /api/v1/users (api.md §9.1, admin): the accounts v1 knows, with their roles and
// token counts.
func (r *Router) handleUsers(w http.ResponseWriter, req *http.Request) {
	if r.deps.Auth == nil || r.deps.Auth.Local == nil {
		notImplemented(w, req)
		return
	}
	tokens, hasTokens := r.tokenStore()
	users := r.deps.Auth.Local.Users()
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })

	body := dto.UserListResponse{TotalCount: int64(len(users))}
	for _, u := range users {
		body.Users = append(body.Users, localUserDTO(u, tokens, hasTokens))
	}
	_ = writeDTO(w, req, http.StatusOK, body)
}

// localUserDTO is one local account projected onto dto.User — the projection §9.1's list is built from
// and §9.2's role write answers with, so the two endpoints cannot describe the same account differently.
// The token count rides only when the concrete store is available (see tokenStore's note).
func localUserDTO(u auth.LocalUser, tokens *auth.MemoryTokenStore, hasTokens bool) dto.User {
	user := dto.User{
		ID:       u.Username,
		Username: u.Username,
		Source:   "local",
		Sub:      u.Username,
		Role:     dto.Role(u.Role),
	}
	if hasTokens {
		user.TokenCount = countTokens(tokens, u.Username)
	}
	return user
}

// handleUserRole is PUT /api/v1/users/{id}/role (api.md §9.2, admin): set one account's role, with the
// body's message feeding the audit entry and §1.7's dry-run path alongside it.
//
// The stub's objection to implementing this was that "v1's auth.LocalUsers has no per-user update — only
// SetUsers, which replaces the whole list", so a role write "would work today and be rewritten the day
// the table exists". The brief asks why that objection is wrong, and there are two answers, one provable
// and one about what a route contract is:
//
//   - SetUsers(Users()) is lossless, so the write is expressible rather than approximated.
//     auth.NewLocalUsers indexes only accounts with a non-empty PasswordHash, Users() returns exactly
//     that index, and SetUsers skips an account whose hash is empty and errors only on an empty username
//     or an unparseable role. Every account Users() can hand back is therefore one SetUsers re-indexes
//     unchanged, so replacing the list with itself and one role field changed cannot drop or mutate
//     another account. The "replaces the whole list" risk the comment named is empty for this call shape.
//   - "Rewritten when the table exists" describes where the role is stored, not what the route promises.
//     §9.2's contract is four things: set one account's role, feed the message to the audit entry, answer
//     the user with the new role, support ?dryRun=true. All four are satisfiable now, and v1.1 swaps the
//     storage behind this body rather than the body. A 501 on a route whose behaviour is fully specified
//     and fully implementable is the worse answer — openapi declares its response and web/src/pages/
//     Settings.tsx renders the control that calls it.
func (r *Router) handleUserRole(w http.ResponseWriter, req *http.Request) {
	if r.deps.Auth == nil || r.deps.Auth.Local == nil {
		notImplemented(w, req)
		return
	}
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
	target, found := r.deps.Auth.Local.Get(id)
	if !found {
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
	// The write: the whole list, with one account's role replaced. See the comment above for why that is
	// lossless here, and why the v1.1 users table changes this line and not the route.
	users := r.deps.Auth.Local.Users()
	replaced := make([]auth.LocalUser, 0, len(users))
	for _, u := range users {
		if strings.EqualFold(u.Username, target.Username) {
			u.Role = role
		}
		replaced = append(replaced, u)
	}
	if err := r.deps.Auth.Local.SetUsers(replaced); err != nil {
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
	updated, ok := r.deps.Auth.Local.Get(target.Username)
	if !ok {
		// SetUsers accepted the list, so the account is indexed; a miss here means the store changed
		// under the request, which is a wiring failure rather than a 404 about an account the caller
		// just successfully wrote.
		WriteErrorf(w, req, http.StatusInternalServerError, "internal",
			"user %s is not indexed after the role write", target.Username)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, localUserDTO(updated, tokens, hasTokens))
}

// handleUserTokensList is GET /api/v1/users/{id}/tokens (api.md §9.2, admin): the account's tokens —
// ids, names, roles, expiry, last use. Never the values (§2.4: the raw value is stored hashed and
// shown once, at creation).
func (r *Router) handleUserTokensList(w http.ResponseWriter, req *http.Request) {
	tokens, ok := r.tokenStore()
	if !ok {
		notImplemented(w, req)
		return
	}
	owner := pathParam(req, "id")
	all := tokens.Tokens()

	body := dto.TokenListResponse{}
	for _, t := range all {
		if t.Owner != owner || t.Revoked {
			continue
		}
		body.Tokens = append(body.Tokens, apiTokenDTO(t))
	}
	body.TotalCount = int64(len(body.Tokens))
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
