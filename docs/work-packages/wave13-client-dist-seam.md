# WP38 — `web/src/api/client.ts` + `web/dist`: the two client defects the merged API exposed, and the bundle that hides them

**Owner:** deep-coder · **Wave:** 13 · **Base:** `main` @ *(the merge commit that lands WP34–WP37 — this
package is deliberately last, see "When this runs")*

## What this is

The last seam of the wave, and the one that cannot be parallelised because it is a generated artifact
plus the specs that read it.

Two defects, both from WP28's follow-up queue, both only fixable once the handlers they talk to are
merged:

1. **`client.ts` never sends `?confirm=true`.** The API gained a confirm gate in WP27: a gated action
   returns a *plan* unless the caller sends `confirm=true`, in which case it executes. WP28 fixed the
   server half (`writeGate` checked `plan` and `confirmRequired` but never `confirm=true`, so a gated
   action could plan forever and never execute). The client half is still open — the SPA's confirm
   click on a gated action still ends at the plan even though the same click on the same endpoint now
   executes. The user presses Confirm and nothing happens, forever.
2. **Metric-name mismatch.** The machine page asks for `cpu` and `memory`; the endpoints expose
   `session_cpu` and `session_memory`, and no network or disk metric exists at all. The metrics panel is
   asking the API for names it will never serve. *(Corrected after the merge: the wrong literals were in
   `MachineDetail.tsx` and `web/src/test/fixtures.ts`, not in `client.ts` — `client.ts` takes the metric
   name as a parameter and never hardcodes one, so the fixture and the page agreeing on the wrong pair
   is the whole of it. The new test grades the page's names against `internal/collector/queries.go` so
   neither can vouch for the other.)*

## When this runs

**After WP34, WP35, WP36 and WP37 have merged.** Two reasons, both structural:

- Its `web/dist` rebuild has to bake in whatever those merges did to `web/src`, or the committed bundle
  it produces is stale the moment it lands.
- `api/openapi.yaml` is **WP36's** this wave. `client.ts` is the transcription of that schema — "one
  method per row of api/openapi.yaml's path catalog" — so it must be written against the settled schema,
  not a moving one.

## You own

- `web/src/api/client.ts` — hand-maintained (not tool-generated): every method spells its URL out in
  full, so this file *is* the endpoint index the SPA builds against
- `web/src/pages/MachineDetail.tsx` — the metric names it requests. *(Corrected after the merge: this
  file named `web/src/components/MachineDetail.tsx` here and in "What this is", and that path does not
  exist — `components/` has `MachineCard.tsx`, the page is in `pages/`. WP38 edited the real path and
  reported the discrepancy rather than creating a second file; see the branch record.)*
- `web/dist/**` — rebuild and commit. **Repo rule 7: `web/dist` is committed so the Dockerfile and CI
  need no Node toolchain.**
- The e2e specs your change breaks. Most likely `e2e/journeys/04-machine-detail.spec.ts`,
  `06-terminal.spec.ts`, `08-secrets.spec.ts`, `12-command-palette.spec.ts`,
  `13-confirm-dialog.spec.ts` — but claim only what your change actually moves, and list each one in
  your report.

**Amended after WP35 merged.** `web/dist/**` and `e2e/journeys/05-logs.spec.ts` are **WP39's** now
([wave13-ws-error-shape.md](wave13-ws-error-shape.md)), because making `/ws/*` reachable changed what the
logs page renders and that fix needs a bundle rebuild of its own. If WP39 merges before you, the bundle
you rebuild already contains its `Logs.tsx` change — take it as given and do not restate it. If you are
somehow live at the same time, `web/dist` is contested and the two of you need an order.

**Amended after WP36 merged — `web/src/api/types.ts` is now yours too.** WP36 added `none` to the
`AuditActor.via` enum in `api/openapi.yaml` (`enum: [oidc, local, token, none]`), and its report names
the TypeScript half as the hand-off this package owes: `web/src/api/types.ts:558` declares
`via?: 'oidc' | 'local' | 'token'` and needs `'none'` added. That is exactly the second-spelling risk the
WP36 package's hand-forward was written to prevent — the schema settles the spelling and the client has
to follow it rather than inventing `anonymous`. Verify the line yourself before editing; the file is
hand-maintained like `client.ts`.

## You do not touch

**Contested — nothing, if you are running when the rest of the wave has merged.** If any of WP34–WP37 is
still live, its files are contested and named in its own package file.
**Deferred — owned by WP36:** `api/openapi.yaml`, `docs/api.md`, `internal/api/dto/dto.go`. Read them,
do not edit them. If the schema is missing something `client.ts` needs, record it in your report.

Also not yours: `e2e/lib/**`, `e2e/playwright.config.ts`, `e2e/server.sh`, `e2e/fixtures/kube.json`.

## Counters you may claim

No shared sequence — no migration, no `D-n` interpretation, no enum member. Confirmed against the tree.

## Scope

1. **Send `confirm=true`.** The client's write methods return the `anyOf <Result> | DryRunResponse`
   union and callers narrow with `isDryRun()` (§1.7). The confirm path needs to make the *second* call
   the documented one: same `Idempotency-Key` as the dry-run probe — minted once with
   `newIdempotencyKey()`, per the file's own B4 note — plus `confirm=true`. Read the file's header
   comment before changing this; the idempotency-key rule exists because a double-clicked confirm dialog
   used to be two operations instead of one replay.
2. **Fix the metric names.** `client.ts` and `MachineDetail.tsx` must ask for the names the endpoints
   actually serve (`session_cpu`, `session_memory`). Cross-check the names against
   `internal/collector`'s allowlist rather than against the endpoints' prose — the allowlist is what the
   Go will accept, and WP37 is separately fixing the path between them.
3. **Rebuild the bundle.** `make web` in the primary checkout. In a worktree, `make web` runs `npm ci`
   and **`npm ci` destroys the `web/node_modules` symlink** a worktree depends on — use
   `npx vite build` instead, and say in your report which you ran.
4. **`make dist-check`** (`Makefile:237`) must pass. This is the check that the committed `web/dist`
   matches a build of `web/src`, and it is the reason a client change without a rebuild cannot hide.
5. **The e2e consequence.** `make e2e` serves the **committed bundle**, not `web/src`. So a `client.ts`
   edit that is not rebuilt into `web/dist` is invisible to every e2e run — which is how a client bug
   survives a green suite. Your gate must include `make e2e` *after* the dist commit, not before.

## Rules that bind this package

- **Repo rule 7:** `web/dist` is committed. A `web/src` change with no matching `web/dist` is an
  incomplete change, and `make dist-check` will say so.
- **The `X-Cmxweb: 1` header** on every cookie-authenticated non-GET write (§2.5) — including the
  bodiless DELETE. Adding a confirm call must not turn a write into a GET.
- **`Idempotency-Key` on every endpoint that declares one** (§1.7), minted per *logical operation*:
  the dry-run probe and the confirmed write are one operation and share a key. Minting one per HTTP
  request is the pre-WP7 behaviour that let a double-clicked confirm dialog execute twice.
- **Stack lock (plan.md §8 Q6):** React 19.3 + TypeScript + Vite 8 + hand-written CSS tokens. No
  Tailwind, no CSS-in-JS, no component library. Do not add a dependency to fix a query-string bug.

## Tests

The e2e suite is the test here, and it must be run against the rebuilt bundle. For the confirm path
specifically, the assertion that matters is that a confirmed gated write **stops returning a plan** — a
test that only checks the request was sent is decoration, because the request was always sent.

For the metric names, assert the names in the client against the names in the collector's allowlist.
A test that asserts `client.ts` says `session_cpu` because `MachineDetail.tsx` says `session_cpu` proves
nothing; the pair has to be graded against a third source.

## Definition of done

`make web`/`npx vite build` clean, `make dist-check` green, `make lint` green, `go test ./... -count=1`
green, `make e2e` green in your worktree with the `[WebServer] e2e/server: built …` line naming **your**
worktree's `bin/cmxweb`. Commit `web/src` and `web/dist` together, in one commit, so the bundle never
lags the source in history.

## Hand forward

The client surface wave 14's pages build against: the write methods' confirm signatures, and the metric
names the machine page is allowed to ask for. Both become the contract the M4 views are written against,
so spell them here.
