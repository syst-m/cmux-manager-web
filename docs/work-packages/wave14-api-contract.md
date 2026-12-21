# WP40 — `api/openapi.yaml` + `internal/api/response.go`: the contract's seven open deviations, both halves in one package

**Owner:** deep-coder · **Wave:** 14 · **Base:** `main` @ `7d34be4`

## What this is

WP31 merged the contract package and left nine items open; six of them are still open and this
package closes all six. They are one package and not three because the schema and the Go that
implements it are one contract, and every one of these items has a spec side and a code side that
have to agree before either can be called fixed — splitting them is how `dryRun` ended up declared
in one place and implemented in another.

The seventh item on WP31's list — the RequestID reference sweep across ~224 responses *(corrected in
wave 15: the figure was derived, not counted; on the tree there are 95 writer call sites outside
`response.go` and its tests, of which only 4 take no request — see the correction in
[wave15-requestid-logs](wave15-requestid-logs.md))* — is **deliberately not here.** It is mechanical work spread over every handler file, and every handler
file belongs to WP41 this wave. Doing it here would mean editing files another live agent owns;
doing it in WP41 would mean the shape it writes is decided by a package that can't see this one. It
is wave 15's, once both halves of the contract have merged.

## You own

- `api/openapi.yaml` — the schema. You are this wave's only owner of it.
- `docs/api.md` — the prose contract.
- `internal/api/dto/dto.go` — **generated**, never hand-edited (see Rules).
- `internal/api/dto/generate.py` — the generator. If a shape needs a generator change, the
  generator changes, and `dto.go` is what the generator then produces.
- `internal/api/response.go` and `internal/api/response_test.go` — the response envelope helpers.

## You do not touch

**Contested — another live package owns these right now:** `internal/api/sessions.go`,
`internal/api/config.go`, `internal/api/metrics.go`, `internal/api/audit.go`, `internal/api/router.go`
(WP41); `internal/collector/**` (WP42); `e2e/**`, `web/src/pages/Logs.tsx`, `web/dist/**` (WP43).
**Deferred — owned by wave 15:** `web/src/api/types.ts` and `web/src/api/client.ts`. They are the
hand-maintained transcription of your schema, and this wave's `web/dist` rebuild belongs to WP43, so
a second `web/src` editor would produce two competing bundles. If your schema change needs a
`types.ts` change, **write the exact TypeScript in your report's Hand forward** and change nothing.

## Counters you may claim

No shared sequence — no migration, no `D-n` interpretation, no enum member you are adding. If item 4
(`Error.error.required`) makes you add a schema field, it is a field, not a counter. The decision-log
row for that decision is the orchestrator's to write in `README.md`; ask, don't invent.

## Scope

1. **The three routes the spec omits.** `internal/api/router.go` registers 50 route patterns;
   `api/openapi.yaml` declares 46 paths (`grep -cE '^  /' api/openapi.yaml` → 46). WP31's report
   named three routes the spec omits. Declare them. Verify against `router.go`'s table, not against
   `docs/api.md`'s prose — the router is what answers.
2. **The path-count comment.** The file's own header says "45 paths" while the file has 46 and the
   router has 50 patterns. Fix the number to whatever the file actually contains *after* your change,
   and say in your report which of the three counts each number refers to — path, method, and route
   pattern are three different counts and the comment conflates two of them.
3. **Declare `confirm` as a query parameter.** WP38's hand-forward: `web/src/api/client.ts` now
   sends `confirm=true` on the confirmed half of a gated write, and `api/openapi.yaml` still never
   declares it — the parameter exists only in prose, at lines 95, 659, 735 and 852. Consequence:
   `web/src/api/client.test.ts`'s spec-coverage table can pin `dryRun` because the schema declares it
   and cannot pin `confirm` because it doesn't. Declare it on every operation that honours it, with
   the same `in: query` / `schema: {type: boolean}` shape `dryRun` uses.
4. **`Error.error.required` vs Go's `,omitempty`.** Decide which side moves and write the reason
   into the commit message, not only the report. The test is which spelling an SDK generated from the
   schema would produce, and whether the Go currently produces that.
5. **`X-DryRun` — declared in `docs/api.md`, never set by the Go.** Either set it in
   `internal/api/response.go` where the dry-run response is written, or delete the declaration. An
   undocumented header is a bug; a documented header that is never sent is a lie, which is worse.
6. **`Retry-After` on 429.** Same shape of problem — check what the rate limiter actually returns and
   make the two agree.
7. **Citation integrity in `docs/api.md`.** Every `§n.m` reference in the file should point at a
   section that exists. Find the ones that don't (sections get renumbered when docs merge) and fix the
   reference or the heading, whichever is actually wrong. List every one you change in your report.

## Rules that bind this package

- **`internal/api/dto/dto.go` is generated.** Edit `api/openapi.yaml`, then run
  `python3 internal/api/dto/generate.py`. A hand-edit to `dto.go` is overwritten by the next
  regeneration and invisible to `make lint`, which checks it.
- **Additive-only rule for `response.go`.** No existing helper's signature may change this wave.
  WP41 owns the ~224 call sites *(corrected in wave 15: 95 writer call sites on the tree, 4 of them
  taking no request — see [wave15-requestid-logs](wave15-requestid-logs.md))*; a signature change here and a handler edit there merge into a
  compile error neither of us caused and both of us have to bisect. Add new helpers, add fields, add
  headers — don't retype existing ones. If an item above *requires* a signature change, stop and say
  so in your report instead of doing it.
- **`make lint` is broader than `make lint-go`.** It runs `scripts/check-openapi.py` and
  `scripts/gen-licenses.py --check` too. Both have caught work here before.
- **Repo rule 6** (secrets are never returned raw — names, `sha256:` fingerprints, mtime only) and
  **rule 5** (`pods/exec` is write-equivalent, role-gated and audited) bind anything you add to the
  schema's descriptions.

## Tests

`make lint` green (this is the package where `check-openapi.py` is the real test — it is the one that
grades whether the schema and the router agree) and `go test ./... -count=1` green.

For item 3, the assertion that matters is that the coverage table in `client.test.ts` **can** now
grade `confirm`. A schema declaration the client doesn't send and a test that doesn't read it is
decoration; the point of declaring it is that it becomes checkable.

## Definition of done

`make lint` green, `go test ./... -count=1` green, `api/openapi.yaml` + `docs/api.md` +
`internal/api/dto/dto.go` in one commit (the schema and its generated output never land apart),
`internal/api/response.go` in its own commit so a revert of the code half doesn't revert the spec.

## Hand forward

- The exact `confirm` parameter declaration, quoted, for `web/src/api/types.ts` and `client.ts` to be
  checked against in wave 15.
- The `Error.error.required` decision and its reasoning, for the decision log.
- Whether `X-DryRun` was implemented or deleted — WP41's handlers are where it would be set, so if you
  implemented it, say which call sites need to pass the flag.
