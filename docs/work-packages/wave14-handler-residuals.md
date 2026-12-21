# WP41 — `internal/api` handlers + `cmd/cmxweb`: the five handler-level residuals from WP28 and WP27, and the `TrustedProxies` field nothing reads

**Owner:** deep-coder · **Wave:** 14 · **Base:** `main` @ `7d34be4`

## What this is

Eight fixes, each one left open by a merged package and each one living in a handler file rather
than in the contract. They are one package because they are one file set: `sessions.go`,
`config.go`, `metrics.go`, `audit.go`, `router.go` and `cmd/cmxweb/` — the handlers, as opposed to
the schema (WP40) and the collector (WP42).

Nothing here is a new route. All 50 route patterns have handlers as of `7d34be4`; `internal/api/stubs_test.go`
has two rows left and both are the query pair, which is not yours. **If you implement something that
makes a stub row false, you must delete the row — and the table is a seam, so quote the row in your
report rather than editing it** (the two survivors belong to the query proxy, so nothing you do here
should make them false).

## You own

- `internal/api/sessions.go` (+ `sessions_test.go`)
- `internal/api/config.go` (+ `config_test.go`)
- `internal/api/metrics.go` (+ `metrics_test.go`)
- `internal/api/audit.go` (+ `audit_test.go`)
- `internal/api/router.go` (+ `router_test.go`)
- `cmd/cmxweb/**` — `main.go`, `config.go`, and the config template they ship
  *(the template is `deploy/templates/10-config.yaml.tmpl` and `deploy/plain-yaml/10-config.yaml`,
  not under `cmd/` — WP41 edited both, and the RBAC pair came with them via item 6)*
- `internal/store/**` (+ its tests) — the store these handlers call
  *(item 8's `GetSecret` is in `internal/kube/cache.go`, not here — see the correction on that item)*

## You do not touch

**Contested — another live package owns these right now:** `api/openapi.yaml`, `docs/api.md`,
`internal/api/dto/dto.go`, `internal/api/response.go` (WP40); `internal/collector/**` (WP42);
`e2e/**`, `web/src/pages/Logs.tsx`, `web/dist/**` (WP43).
**Deferred — wave 15:** `internal/api/query.go`. Its two stub rows are the last two in the table and
they are the query proxy's own work, not a residual.

The `response.go` boundary matters more than it looks. WP40 is adding to it this wave under an
explicit additive-only rule, so a call site you change in `sessions.go` will still compile against
either version. Do not change a helper's signature to make your fix easier — that is WP40's file to
change, and it has said it won't.

## Counters you may claim

No shared sequence. If item 4 needs a new audit field, it is a field, not a counter — and see the
rule in that item about where the schema half goes.

## Scope

1. **`handleSessionKeysAuthorized` takes no `If-Match`** (WP28 item 10). Every other PUT in the
   package requires the etag the DTO carries; this one accepts a body and overwrites. Add the
   requirement and the failure path, matching the wording the sibling handlers use rather than
   inventing a fourth variant.
   *(Corrected after merge: this package said "the 412 path". §1.3 has no 412 — a failed `If-Match` is
   **409 `conflict`** everywhere in this repo, and that is what the fix returns. The helper the fix
   routes through is `ifMatchMatches`, which is at `internal/api/config.go:421`, not in
   `sessions.go`; the package's own file list names `config.go`, so the file was right and the prose
   was not.)*
2. **Config PUT bodies are not dto shapes** (WP28 item 5). The handlers accept a looser body than
   `internal/api/dto/dto.go` declares for the same operation. Decide per direction which side is
   wrong — read the schema, don't guess from the handler — and if the schema is the wrong side, record
   it in your report as WP40's problem rather than editing `dto.go` under them.
3. **`container_cpu` in the metrics example** (WP28 item 8). An example names a metric the collector
   allowlist does not serve. The allowlist (`internal/collector/queries.go`) is the only source of
   what is servable; WP37 made `ValidateNamed` grade rendered queries against it, so an example that
   names a non-existent metric is now provably wrong rather than probably wrong.
4. **`routerAuditEvent` doesn't distinguish plan from execution** (WP28 item 9). Since WP38 the SPA
   makes two calls per gated action — the dry-run probe and the confirmed replay — and the audit log
   records both identically, so the log can no longer answer "did this actually happen or was it
   priced?". Prefer distinguishing it through data the event already carries (the dry-run flag) over
   a new field; if a new field is genuinely required, **record it in your report as WP40's schema
   question and implement the half that needs no schema change.**
5. **F-02 — SPA deep-link fallback.** A deep link to `/machines/x` must serve the SPA and let the
   client route, and it must do that without opening a gated path through an unauthenticated route.
   `/` and `/assets/*` are in `GroupApp` (`internal/auth/routes.go`), so check the route group before
   you add a pattern; a fallback registered in the wrong group is an auth bypass with a routing fix
   committed over it.
6. **`TrustedProxies` is plumbed nowhere** (WP27). Wire it, and make the template ship the value the
   deployed `ade-sandbox` ingress actually needs rather than a placeholder.
   *(Corrected after merge: this package stated the existence claim backwards. The field existed in
   `auth.Config` and in `api.Deps`, with the F-03 resolution already implemented in `NewRouter`, and
   was missing from `cmd/cmxweb`'s config struct and the shipped template — so the value could never
   reach the code that read it. The fix is therefore additive in `cmd/cmxweb` and
   `deploy/templates/10-config.yaml.tmpl`, not a change to `internal/auth`.)*
7. **F-11 — cross-namespace `auth can-i` verification** (WP27). The `AccessReview` the app makes is
   scoped to one namespace; verify what happens for a session in a second namespace and fix the
   scoping, or record why single-namespace is the intended v1 behaviour.
8. **`GetSecret` takes no `ctx`** and carries `// nolint:contextcheck`. Give it the parameter, drop
   the nolint, and update its callers. Small, mechanical, and it is the last `contextcheck` suppression
   where it lives.
   *(Corrected after merge: this package put `GetSecret` in `internal/store`. It is in
   `internal/kube/cache.go` — so the file the fix touches is not on the owned list at all, and the
   "last suppression in `internal/store`" framing graded the wrong package.)*

## Rules that bind this package

- **Repo rule 5:** `pods/exec` is a write-equivalent permission — role-gated, every exec audited.
- **Repo rule 6:** secrets are never returned raw. Names, `sha256:` fingerprints, last-modified; the
  value comes only from the explicit, audited reveal endpoint. Item 1 touches the keys PUT, so read
  that rule before you touch the response.
- **The stubs table is the route-coverage record.** Implementing a route means deleting its row;
  adding a route means adding one. Quote, don't silently edit (see "What this is").
- **`make lint` = `fmt vet lint-go openapi-check sha-check licenses-check`.** Run the whole thing.

## Tests

`go test ./... -count=1` green and `make lint` green.

`make e2e` is WP43's file set this wave and the Makefile now **refuses to run on a busy port**
(`3f54d53`) rather than grading a server it didn't build. If you run e2e, run it with
`E2E_PORT=<a free port>` and say in your report that you did — a run that reused a server is not a
run of your code, and three greens have been retracted here for exactly that.

For item 1 the test that matters is the **409 conflict** (this package said 412 — see item 1), not the
200: a PUT that accepts anything passes the 200 test today. For item 6 the test is that a proxy
address *not* in `TrustedProxies` stops being
trusted — a test that only checks a listed proxy works proves the config field is read, not that it is
enforced.

## Definition of done

`go test ./... -count=1` green, `make lint` green, one commit per item (not one for all eight) so a
single wrong decision is revertable on its own. `cmd/cmxweb` changes and `internal/api` changes go in
separate commits — they are different packages and the e2e config is generated from the former.

## Hand forward

- The `If-Match` requirement wording for the keys PUT, verbatim, for the api.md row that documents it.
- Whether `routerAuditEvent` needs a schema field (item 4) — that becomes WP40's next-wave question.
- The `TrustedProxies` value the deployed ingress needs, for `docs/deploy-log.md`.
