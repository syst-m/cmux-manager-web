# Wave 40 — M8: tenancy, namespace grants, and the server-side scope

M8 is requirement 1's identity half. M7 made the store real; M8 makes it *answer
something*, because `store.Users()` shipped in M7 with no reader and the deployed
app still builds its user list from `auth.LocalUsers`. The milestone's row in
[`../plan.md`](../plan.md) §9 is the contract; this file is the decomposition.

The plan for it came from the planner, and every factual claim in that plan was
then re-checked against the tree before this file was written — eleven claims,
eleven confirmed, listed below. That step is not ceremony: M7's row described a
`store.Open()` that could select a driver when `go.mod` had no pg driver, and the
milestone nearly shipped as a change to production that changed nothing.

## What the tree says, verified

| The claim | Confirmed at |
|---|---|
| `handleUsers` reads `auth.LocalUsers`, not the store | `internal/api/users.go:84` (`r.deps.Auth.Local.Users()`), with `localUserDTO` at `:97` hardcoding `Source: "local"` and `Sub: u.Username` |
| `auth.Subject` has no grant field | `internal/auth/auth.go:89-103` — `ID`, `Username`, `DisplayName`, `Email`, `Role`, `Groups`, then `Credential`/`SessionID`/`ExpiresAt`. No `Namespaces`. |
| `/api/v1/me` exists | `internal/auth/routes.go:97`, index row 39, `GroupApp`/`RoleReadOnly` |
| `dto.SessionSummary` has no `namespace` field | `internal/api/dto/dto.go:58-72` — 13 fields, none of them a namespace |
| No ClusterRole exists anywhere | `grep -rn "kind: ClusterRole" deploy/` → no matches |
| `web/src/api/` is exactly four files | `types.ts`, `client.ts`, `client.test.ts`, `client.test-d.ts` |
| `dto.go` is generated and ungated | header of `dto.go` names `generate.py` + `api/openapi.yaml`; `docs/wiring-audit.md:84` — "`generate.py --check` exists and no gate runs it" |
| `UsersRepository` has no upsert | `internal/store/memory.go:570-577` — `List`, `Get`, `SetRole` only |
| `NamespaceRepository` has no list-all | `memory.go:679-686` — `Put`, `ListForSub`, `Delete` |
| `namespace_grants` has no index on `sub` | `internal/store/schema.go:59-65` — `UNIQUE (namespace, sub)` is the only index, and it is namespace-leading |
| WP99 is the next free package number | `docs/work-packages/README.md` tops out at WP98 |

## Why four packages and not one

M8 touches `internal/store`, `internal/auth`, `internal/api`, `api/openapi.yaml`,
`deploy/`, `docs/` and `web/src`. The binding constraint is that **`web/src/**` has
one owner per wave** — two packages editing one `web/` file in a wave is this repo's
documented failure class — so the web half cannot ride along with the API half.
That single rule, plus the render triangle in `deploy/`, produces the shape: a Go
core, an independent deploy leaf, the API surface, and then the web and e2e halves as
two leaves behind it.

## The one ruling worth reading before the packages

**Grants resolve per request, not at login.** `SessionStore.Issue`
(`internal/auth/session.go`) *snapshots* the `Subject` into the session row. If M8
resolved grants at login and stored them in that snapshot, a grant added mid-session
would never take effect — and, worse, **a revoked grant would stay live until the
session expired**, which is a revocation that does not revoke. So `authenticate`
attaches `Subject.Namespaces` on every request and there is **no in-process grant
cache** in M8. The cost is stated rather than hidden: O(grants) per request on the
memory driver, one indexed query per request on Postgres once C2's index lands. If a
later wave adds a cache, its invalidation rule has to cover writes from *both* the UI
and any future OIDC group sync — that requirement is written here so it exists before
the cache does.

`internal/auth/session.go` is therefore **not owned by any package** in this wave.
The session snapshot gains no grant field.

---

## WP99 — Tenancy core: the store methods and the grant resolver

**Launches in message 1, with WP100.**

Owns (12 files):

| File | Change |
|---|---|
| `internal/store/store.go` | `UsersRepository` gains `Upsert(ctx, User) error`. Rewrite the `Users()` docblock bullet — M7 shipped it with no reader, M8 gives it one. `Namespaces()`'s bullet gains: M8 reads it per authenticated request. |
| `internal/store/memory.go` | `MemoryUsers.Upsert` — insert or replace on `id` **or** `username`, preserving `seq` insertion order. |
| `internal/store/postgres.go` | `PostgresUsers.Upsert` — `INSERT … ON CONFLICT (id) DO UPDATE`, same statement discipline as `PostgresNamespaceGrants.Put`. `last_seen_at` untouched unless the caller sets it. |
| `internal/store/schema.go` | Add `CREATE INDEX IF NOT EXISTS namespace_grants_sub_idx ON namespace_grants (sub);` — see C2. Idempotent, so no `schema_migrations` row, per the file's own rule. |
| `internal/store/memory_test.go` | Upsert semantics: insert-then-replace by `id`, by `username`, and the empty-`password_hash` OIDC-only row. |
| `internal/store/postgres_test.go` | The scan/arg contract for `Upsert` at the query-string level. |
| `internal/store/postgres_integration_test.go` | Assert `namespace_grants_sub_idx` exists in `pg_indexes` and that `ListForSub` is index-backed. Skips without a live PG, like its neighbours. |
| `internal/auth/auth.go` | `Subject.Namespaces []string`; `Config` gains the grant source (the `NamespaceRepository`, or a `func(ctx, sub) ([]string, error)`); `authenticate` (`:446`) attaches it after the credential check. |
| `internal/auth/auth_test.go` | The resolver attaches the grant set; a subject with no grants carries `nil`, not `[]string{}`; an admin is distinguishable from a one-grant member. |
| `internal/auth/local.go` | Docblock only — `LocalUsers` stays the bcrypt index plus the `attempts` map and stops being the user *read* path. |
| `internal/auth/oidc.go` | D2's claim seam: the grant key is `sub` (`OIDCRP.Subject` already carries it; `usernameFromClaims` stays for the display username). Name the helper `grantSub` so WP101 and WP103 reference one symbol. |
| `cmd/cmxweb/main.go` | `buildDeps` seeds `st.Users()` from the Secret data it already loads (`localCfg.Users`) — idempotent upsert, so every restart re-asserts the local accounts — and hands `st` to `auth.Config` so the resolver can read grants. |

**Verify:** `go test ./internal/store/... ./internal/auth/... -count=1` ·
`go build ./...` · `make -s lint` ·
`python3 -I internal/api/dto/generate.py --check` (must stay clean — WP99 changes no
wire type).

**Mutations.** (1) Delete `MemoryUsers.Upsert`'s replace branch, leaving insert-only →
the "upsert the same `username` twice" case fails with a duplicate instead of passing
silently. (2) Delete the `namespace_grants_sub_idx` line from `schema.go` → the
`pg_indexes` assertion fails. **This is the one mutation the default `go test ./...`
will not catch** — it needs `-tags integration` and a live database, and the package
report must say so rather than claim coverage it does not have. (3) Delete the
`sub.Namespaces = …` assignment from `authenticate` → `auth_test.go`'s grant-set test
fails. That is the mutation separating "the resolver attaches grants" from "the
resolver happens to be called".

## WP100 — Deploy: D3's ClusterRole, guarded

**Launches in message 1, with WP99.** The wave's only genuine parallel pair — its
three files are disjoint from WP99's and neither imports the other.

Owns (3 files):

| File | Change |
|---|---|
| `deploy/templates/00-rbac.yaml.tmpl` | Append a **ClusterRole** `cmux-manager-web` and a **ClusterRoleBinding** to the SA — two documents *inside this file*, not a new template. A separate `NN-rbac-cluster.yaml.tmpl` would drag the three `deploy/kustomize/*/kustomization.yaml` files, each of which lists the six plain-yaml files by name, into the package. |
| `deploy/plain-yaml/00-rbac.yaml` | Re-rendered by `make render`, committed, graded by `make render-check`. |
| `docs/deployment.md` | §6.2's embedded YAML block must carry both new documents — `check-doc-copies.py` grades every block by its `(kind, metadata.name)` set, so this is a triangle, not a two-file edit. |

**The guard.** One rule: `impersonate` on `users` and `groups` with `resourceNames`
pinned to `cmux-admin`, `cmux-member`, `cmux-read-only`. `system:serviceaccount:kube-system:*`
and every other service account are excluded *by absence from the list*, which is the
only way `resourceNames` can bite on an impersonation target. The comment must record
the residual: humans outside those three groups are impersonable only once added by
name, and the list is a static manifest value, not read from `namespace_grants`.

**Ruling, with the dissent recorded.** M8 ships the ClusterRole and does **not** ship
an impersonation handler — nothing in M8's scope impersonates anyone, so this is RBAC
that is dead until M9 or M10 lands the handler. The case for shipping now: the plan's
M8 row explicitly carries D3's ClusterRole, M7 established that this repo accepts a
manifest ahead of its consumer by one release (pgx shipped a release before the `db:`
block could reach it), and the cost here is dominated by guard design and documentation
rather than code. The dissent: the repo has a graveyard of exactly that shape —
`auth.NewMemoryTokenStore`, `generate.py --check` — and M7 paid for its version of the
pattern with a whole extra package and a documented contradiction. **Deferring WP100 to
M9 is a scope deletion, not a plan edit** — the plan survives either ruling, and this
paragraph is the record if it is overruled.

**Verify:** `make render` → `make render-check` · `python3 scripts/check-doc-copies.py`
· `make -s lint` · `kubectl --dry-run=server` if a cluster is at hand.

**Mutation:** widen the rendered ClusterRole's `resourceNames` to `["*"]` by hand,
without re-rendering → `make render-check` fails. That is the mutation that matters,
because the guard lives in a comment and a comment is the one thing a widened manifest
keeps.

## WP101 — The API surface

**Launches in message 2, alone.** It is the seam: it reads `Subject.Namespaces`,
calls `Users().Upsert`, and regenerates `dto/dto.go` from the `api/openapi.yaml` it
edits.

Owns (9 files):

| File | Change |
|---|---|
| `internal/api/users.go` | `handleUsers` reads `Store.Users().List(...)` and drops the `Auth.Local == nil → notImplemented` guard, so `source`/`sub` come from the row. `handleUserRole` writes through `Users().SetRole` instead of rewriting the whole list. `handleMe` answers the grant set. New `GET/POST/DELETE /api/v1/users/{id}/namespaces` over `Namespaces().ListForSub/Put/Delete`. |
| `internal/api/sessions.go` | `?namespace=` scoping. No param → intersect with `sub.Namespaces` for a non-admin. Explicit → 403 when outside the set. And `sessionPod` (`:108`), the choke point all seventeen session routes resolve `{id}` through, rejects a pod outside the set. |
| `internal/api/login.go` | First-login seeding at both mints: `Users().Upsert` plus a default `cmux-u-<username>` grant via `Namespaces().Put`, so a new member sees their own namespace before an admin acts. |
| `internal/api/router.go` | `rawHandlers()` entries for the three new routes. `NewRouter` fails at startup on a table row with no handler — this is the file that proves the route exists. |
| `api/openapi.yaml` | The three routes as index rows **41+**, appended per the WP8/WP61 convention; `namespace` on `SessionSummary`; `namespaces` on `User`; the counts comment at `:22-32` re-derived. |
| `internal/api/dto/dto.go` | **Regenerated** by `python3 internal/api/dto/generate.py` — never hand-edited. Plus a `dtoTypeTable` row in `spec_contract_test.go` for any new named schema. |
| `docs/api.md` | §3's index table and §9.1/§9.2's prose. No gate grades this file, so it is prose discipline. |
| `internal/api/users_test.go` | The new route family plus the store-driven read. |
| `internal/api/sessions_test.go` | The cross-namespace contract test. `sessionRouter` (`:302`) already takes a real `store.Store`, and `internal/kube/fixtures_test.go`'s `podWith(namespace, name, labels)` places pods in any namespace — so the fixture spans two namespaces without new plumbing. |

**Two rulings pinned rather than left to the implementer.** (a) The parameter is
`?namespace=` and the `filter=` family is **not** extended — `parseSessionFilter`
ignores unrecognised keys, so `?namespace=x` is silently ignored today and a test
written against it would pass before the feature exists. (b) The denial shape differs
by route: the explicit-param case returns **403** (the caller named the namespace, so
nothing leaks), the by-id case returns **404**, matching `sessionPod`'s existing
not-found path — a 403 there would confirm the machine exists in another namespace,
making the denial itself an enumeration oracle.

**Verify:** `go test ./internal/api/... ./internal/store/... -count=1` ·
`python3 scripts/check-openapi.py` ·
`python3 internal/api/dto/generate.py --check` — the gate that matters here and which
nothing runs automatically, so run it by hand and report it · `make -s lint` ·
`make dist-check`.

**Mutations.** (1) Drop the grant check in `sessionPod` → the cross-namespace `{id}`
case fails; this is the row's own verify clause, *enforced at the route, not by a
hidden list*. (2) Drop the default intersection in `handleSessions` → a one-grant
member's list returns machines from every namespace. (3) Swap `handleUsers` back to
`r.deps.Auth.Local.Users()` → the test seeding a store-only OIDC user (empty
`password_hash`) sees it vanish. That single mutation distinguishes "store-driven" from
"still LocalUsers with better comments". (4) Make `handleMe` omit `namespaces` → the
spec-contract or users test fails.

## WP102 — The web half

**Launches in message 3, with WP103.** Depends on WP101 only through
`api/openapi.yaml`, which is frozen by then.

Owns (9 files): `web/src/api/types.ts` (`User.namespaces?`, `SessionSummary.namespace?`,
new `NamespaceGrant`/`NamespaceGrantListResponse`) · `web/src/api/client.ts`
(`namespaces(id)`, `addNamespace(id, ns)`, `deleteNamespace(id, ns)` — and **re-derive
both** counts in its header docblock, which currently states "49 paths / 51 operations"
and "the §3 index's 39 rows") · `web/src/api/client.test.ts` · `web/src/api/client.test-d.ts`
· `web/src/state/app.ts` (`sessionStore.me` already carries a `User`; `:54-74` is where
the grant set lands and where the UI reads "what may I see" without re-fetching) ·
`web/src/pages/Settings.tsx` (103 lines today, shows `me?.role` at `:43-44`; hosts the
grant panel) · new `web/src/components/NamespaceGrantPanel.tsx` (grant list + add +
remove, `TypeToConfirm` on the destructive leg) · new `NamespaceGrantPanel.test.tsx` ·
`web/src/test/fixtures.ts` (the mock `User` gains `namespaces`).

**Verify:** `cd web && npm test` — baseline **38 files / 294 tests**, expected **39
files** and 294+N · `make typecheck` · `make dist-check` · **`make e2e`**, because a
Settings-page change can break an existing journey's locators even though WP102 owns no
`e2e/**` file. A package's gate list must include every gate its merge can break.

**Mutation:** delete `namespaces?: string[]` from `User` in `types.ts` →
`client.test-d.ts`'s `Equals<>` assertion stops compiling. The only kind of mutation a
`.test-d.ts` file can suffer, and the one the row asked for.

## WP103 — The e2e journey

**Launches in message 3, with WP102.** Graded as an API-first leg with one UI
assertion, which is what keeps it out of a serial chain behind WP102.

Owns (6 files): new `e2e/journeys/17-tenancy.spec.ts` (grant CRUD through the panel;
the member-with-one-grant journey — `GET /api/v1/sessions` lists only their namespace,
`?namespace=<other>` is 403, `/api/v1/sessions/{id}` for a foreign machine is 404, and
the OIDC leg reads `namespaces` off `/api/v1/me`) · `e2e/lib/session.ts` (`MeBody`
`:11-18` gains `namespaces?`; the file's header warns that reaching for the wrong body
type reads `undefined` and calls it a broken login) · `e2e/lib/fixtures.ts` (the TS
mirror of the Go projections gains the second fixture user and their grants) ·
`e2e/fixtures/kube.json` (**pods in two namespaces**, so "cannot enumerate a machine in
another namespace" is not satisfied by an empty fixture) · `e2e/COVERAGE.md` ·
`e2e/playwright.config.ts` only if the journey needs its own project.

**Verify:** `make e2e` — baseline **61 passed** (56 `[chromium]` + 5 `[chromium-oidc]`),
expected 61+N.

**Mutation:** assert `me.namespaces` is *truthy* instead of asserting its contents → the
test passes against a server returning `["ade-sandbox"]` **and** against one returning
the wrong namespaces. Contents, not presence. This is the F64-class trap, and it is why
the mutation is named in the spec.

---

## Launch groups

```
WP99 (store + auth) ──┐
                      ├──► WP101 (API surface) ──┬──► WP102 (web)
WP100 (deploy/RBAC) ──┘   [needs WP99]          └──► WP103 (e2e)
   independent leaf                                  [needs WP101 + WP102]
```

- **Message 1:** WP99 + WP100 together — disjoint file sets, neither imports the other.
- **Message 2:** WP101 alone. It is the seam.
- **Message 3:** WP102 + WP103 together — they share no file, and the merge order
  between them is free.
- `docs/plan.md`, `docs/FOLLOW-UPS.md` and this file are **orchestrator-owned**, not
  package-owned. `plan.md` §10 is *rewritten*, not appended to; if two packages edit it
  the wave dies on a conflict in a file nobody was designing.

## Contradictions

**C1 — the row says `handleUsers` "becomes store-driven"; today it reads
`auth.LocalUsers`.** M7's spec argued LocalUsers is "a credential source plus a rate
limiter, not a user store", and shipped `store.Users()` with no reader. **Resolution:
M8 makes that argument true rather than contradicting it.** LocalUsers keeps the bcrypt
index and the `attempts` map and loses the read path; `localUserDTO`'s hardcoded
`Source: "local"` / `Sub: u.Username` collapses into the store row's own fields.
`internal/auth/local.go`'s docblock, which already forecasts "v1.1 replaces the source
with internal/store's merged users table", becomes a statement of fact.

**C2 — the schema has no index on the column M8 queries per request.** `namespace_grants`
carries `UNIQUE (namespace, sub)` (`schema.go:59-65`) and nothing else; that implicit
index is namespace-leading, and M8's resolver makes `WHERE sub = $1` on **every
authenticated request** — a sequential scan on the Postgres driver. **Resolution:
`CREATE INDEX IF NOT EXISTS namespace_grants_sub_idx ON namespace_grants (sub)`**, added
by WP99. No `schema_migrations` row: every statement in the file is idempotent and
`OpenPostgres` re-applies the whole DDL on every start. A `(2,'m8-tenancy')` ledger row
is defensible; the bare statement is cheaper and the ledger's stated job is the future
`//go:embed migrations/*.sql` conversion.

**C3 — "the auth resolver attaches the subject's grant set" costs a store read per
request, or a stale set.** See the ruling above: per request, no cache.

**C4 — the row writes `?namespace=`; the codebase's session params are `filter=`.**
`parseSessionFilter` (`sessions.go:1255`) parses repeated `filter=<key>=<value>` and
**ignores unrecognised keys** — so `?namespace=x` is accepted and discarded today, and a
test written against it passes before the feature exists. **Resolution: `?namespace=`,
per the row and the OpenAPI document; the `filter=` family is not extended.**

**C5 — `dto.SessionSummary` has no namespace field.** The UI "never filters a fleet it
can see", but a summary with no namespace cannot show which fleet a machine is in, and
the filter has nothing to match against. **Resolution: add `namespace` to the
`SessionSummary` schema in `api/openapi.yaml` and regenerate.** This is the one wire
field crossing three packages — WP101 writes it, WP102 types it, WP103's fixture mirrors
it — which is why "plan from the merged schema" matters most here.

**C6 — the row carries D3's ClusterRole, but nothing in M8 impersonates.** See WP100's
ruling and dissent. **Resolution: ship the guarded ClusterRole in M8, no impersonation
route**, and file the handler under M9/M10.

**C7 — the by-id session routes are the enumeration path the verify clause is really
about.** Scoping only `handleSessions` leaves seventeen routes that resolve `{id}`
through `sessionPod` (`:108`) wide open, and `pods/exec` among them is write-equivalent.
**Resolution: the check lives in `sessionPod` and in `handleSessions`'s list — one choke
point, not seventeen handlers** — and the by-id denial is a **404**, not a 403, so the
denial is not itself an oracle.

**C8 — `UsersRepository` has no upsert, `NamespaceRepository` has no list-all.**
**Resolution: add `Upsert`** (WP99) for first-login seeding and the store migration;
**do not add List-all** — grant CRUD is per-user via `ListForSub`, and a cluster-wide
grant listing is a route M8's row never asks for. Adding it "while we're here" would be
the plan writing code it cannot verify.

**C9 — F64: planned-but-untested, not blocked.** D2's choice of `sub` as the grant key
is *made in code* by WP99 (`grantSub`, `internal/auth/oidc.go`); F64 blocks only the
*proof*, which needs a second freeidp fixture user whose `preferred_username` differs
from its `sub` and which carries an `email` — external infra no package can create. So
M8 implements `sub` keying, makes the OIDC leg assert `me.namespaces` **by value**, and
files the residual under F64 with the exact fixture requirement attached. No package
owns F64; `docs/FOLLOW-UPS.md` is orchestrator-owned.

**C10 — `dto.go` is generated and nothing gates it.** `docs/wiring-audit.md:84` records
that `generate.py --check` has no gate. WP101 edits the spec *and* regenerates the Go
types, so the drift this wave can produce is exactly the drift the audit predicted.
**Resolution: WP101 runs `generate.py --check` explicitly and reports it.** The plan
also recommends — orchestrator's call, not a WP101 deliverable — that `make lint` gain
the check as a FOLLOW-UP.

## Sequencing risks

1. **WP101 before messages 2 and 3.** `api/openapi.yaml` is the source of truth for
   `dto.go` and, by mirror, `web/src/api/types.ts`. Launching WP102 before WP101 merges
   means typing a contract that does not exist — the documented failure mode, one wave up.
2. **The dto regeneration is the quiet risk.** Nothing runs `generate.py --check`, so a
   WP101 that hand-edits `dto.go` produces a diff that reads fine and passes lint. Watch
   the merge diff for `dto.go` changing *by hand*.
3. **The RBAC triangle.** template → plain-yaml → `docs/deployment.md` §6.2, three-way,
   plus three kustomizations *if* a new template file appears. Keeping the ClusterRole as
   extra documents inside `00-rbac.yaml.tmpl` is what keeps the kustomizations out of the
   blast radius.
4. **Grant revocation versus session lifetime.** C3's ruling removes the stale-set
   failure but leaves M8 with no cache; the invalidation requirement for a future cache is
   written down now so it exists before the cache does.
5. **`make e2e`'s baseline moves twice** (61 today, WP103 adds cases) and **the Vitest
   baseline moves once** (38 files → 39). If WP102 reports 38 files, the new test file was
   never picked up by the vite config.
6. **Rollback order.** WP100 reverts alone. WP102 and WP103 revert independently.
   **WP101 reverts only with WP99** — removing `Users().Upsert` breaks WP101's compile, so
   WP99 is the last thing out, not the first.

## Status

| Package | Branch | State |
|---|---|---|
| WP99 | `wp99-tenancy-core` | **merged `5f4b98a`** (tip `8e4c427`) — 12 owned files, 1179 insertions / 44 deletions, seven commits (the briefed work plus the six review fixes, one commit each). Verified: build/vet/gofmt clean, store+auth suites pass, `go vet -tags integration` clean, `make -s lint` exit 0 on both the branch and the merged tree. Two mutations run by the orchestrator, both different from the author's — `grantSub`→`c.Email` failed two tests, dropping `seq DESC` from `ListBySession` failed one. The `namespace_grants_sub_idx` line is the one deliverable not mutation-tested here: no Postgres is reachable from this workspace, so the whole `-tags integration` suite skips |
| WP100 | `wp100-rbac-clusterrole` | **merged `c85c409`** (tip `1f34a26`) — verified: three owned files, `make render-check` exit 0, `check-doc-copies.py` exit 0 with 15 pairs embedded and 0 missing, ClusterRole rule read off the rendered manifest with `resourceNames` pinned to the three names. Both spec mutations reproduced (widened `resourceNames` fails render-check once committed; a doc block missing one name fails doc-copies) |
| WP101 | `wp101-api-tenancy` | **merged `3e7d67d`** (tip `5ec562c`) — 16 files, 1714 insertions / 167 deletions, three commits: the briefed surface (`handleUsers` off `Store.Users().List`, `handleUserRole` through `Users().SetRole`, `handleMe` answering `sub.Namespaces`, the `handleUserNamespaces` Put/Delete grant CRUD, `sessionScope(req)` in `sessions.go`, `seedUser` at both mints, openapi rows 41–43 re-derived to 52 paths / 55 operations, `dto.go` regenerated, three `dtoTypeTable` rows), then two commits of verification. Verified on the branch and again on the merged tree: `go build ./...` exit 0, `go test ./internal/api/... ./internal/store/... ./internal/auth/... -count=1` exit 0 (api 4.200s, dto 0.045s, store 0.082s, auth 3.288s), `make -s lint` exit 0 with `0 issues.` and every target behind `lint-go` passing in the same run.<br><br>Its four mutations covered `sessions.go` (two) and `users.go` (two) and left `login.go` untested, so `seedUser` shipped as dead code as far as the suite was concerned — `grep -rn 'seedUser' internal/api/*_test.go` returned nothing. `f23f347` adds a `seedFixture` (a fake IdP: an httptest server publishing the public half of a test-minted RSA key at `/jwks`, answering `/token` with a hand-signed RS256 id_token — auth's own `mustRP`/`testKeys` live in `_test.go` files and are unimportable from package api) plus four tests. **Verified with a mutation the author had not run**: their no-op-the-whole-function mutation was mine verbatim, so the second one removed only the grant `Put` and left the row intact — which compiles (so it is a test result, not a broken build) and fails all four tests. That is the sharper proof, because a whole-function no-op can be survived by a test that only checks the row. `5ec562c` then discards two `fmt.Fprintf` returns in that fake handler: `make -s lint` exits 2 on `f23f347` and 0 on `cbc720f`, and the test file is the only difference — `gofmt` and `go vet` grade the source, `lint-go` grades the style contract, and only `make -s lint` runs all three |
| WP102 | `wp102-web-tenancy` | **merged `75228e1`** (tip `ce12e59`) — 10 files, 463 insertions / 13 deletions: the tenancy mirror in the `web/src/api/` quartet, `setMyNamespaces()` in `state/app.ts`, the new `NamespaceGrantPanel` + its test, `Settings.tsx`, the mock fixtures. The `client.ts` header's three counts re-derived from their sources and verified independently: 52 paths / 55 operations computed from `api/openapi.yaml`, 43 rows counted in `docs/api.md` §3. Gates re-verified by the orchestrator after the agent finished: `npm test` exit 0 at 39 files / 298 tests, `make typecheck` and `make dist-check` exit 0, `make e2e E2E_PORT=8190` exit 0. The spec's mutation fired: deleting `namespaces?: string[]` from `User` breaks the typecheck at `client.test-d.ts:167` — TS2344 twice, once against the constraint and once against `keyof User` |
| WP103 | `wp103-e2e-tenancy` | **merged `94b7885`** (tip `4ecc301`) — 7 files, +896: the 493-line journey, the two-namespace fixture, the third Playwright project, the regenerated COVERAGE (which conflicted against WP106's and resolved to the later truth: the panel is now e2e-asserted). It **caught F89 from the browser** — the panel's writes 404'd on its own base — and its mutation is the spec's: `handleMe`'s namespaces pinned to one value, correct spec 4 failed / 64 passed, the weakened-to-truthy form 68 passed. **Wave 40 is closed** |