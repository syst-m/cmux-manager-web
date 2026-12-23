# Work packages — rules every package inherits

Read this before your package file. It restates the binding rules verbatim so you do not have to
guess whether opening `docs/` was optional. It is not.

**Project:** `cmux-manager-web` · Go module `github.com/syst-m/cmux-manager-web` · binary `cmxweb`
**Base commit for wave 9:** `140462a` (wave 1 was cut at `ece5703`; every later wave records its own
base in its package file, and each wave-9 package repeats it in its own header)
**Authoritative layout:** `docs/deployment.md` §2 "Repo layout" — the tree there is the contract.

## Non-negotiables

Violating one of these is a failed package, not a style preference.

1. **One binary, one image, one port.** `cmxweb` embeds the built SPA via `go:embed`, so SPA and
   API share an origin and need exactly one LoadBalancer IP.
2. **v1 is stateless.** Everything on screen comes from Kubernetes informers and the Prometheus
   HTTP API. Postgres (via CloudNativePG) arrives in v1.1 and holds only audit log, config
   history, and leases. Do not add a database to v1 code.
3. **The stack is inherited, not chosen.** Go 1.26 + React 19.3 + TypeScript + Vite 8 +
   hand-written CSS tokens + `@visx` + `d3-scale` + `react-router-dom` 7 — exactly what the
   sibling repos `pgsql-insights` and `freeidp` use. **No Tailwind.** No CSS-in-JS. No UI kit.
4. **Auth is a table of route groups, not one middleware.** `/healthz` and `/readyz` are
   *unconditionally* open — distroless has no shell, so probes cannot carry a token. `/metrics` is
   gated separately for the scraper. Everything else requires a session.
5. **`pods/exec` is a write-equivalent permission.** The terminal is role-gated and every exec is
   audited.
6. **Secrets are never returned raw.** Only names, `sha256:` fingerprints, and last-modified. A
   value is fetched only through the explicit, audited reveal endpoint.
7. **`web/dist/` is committed** (with a `!/web/dist/` negation in `.gitignore`) precisely so that
   neither the Dockerfile nor the CI image job needs a Node toolchain.
8. **`api/` and `web/` are Go packages** (`api/embed.go`, `web/embed.go`). `go build ./...` walks
   them and `internal/api` imports both. Omit either directory and the *build* fails, not the runtime.
9. **The house label set** (`docs/deployment.md` §6.1) goes on every manifest, exactly as written.
10. **Verify, don't assert.** Every claim you make in your report must be backed by a command you
    actually ran, with its real output. `cmd; echo EXIT=$?` and `cmd | tail` both hide failures —
    run the command and read it.

## Working rules

- **Work only inside your assigned worktree.** Use absolute paths in every command; the shell's
  working directory resets between calls in some harnesses, and `go build ./...` run in the wrong
  tree describes someone else's code.
- **A fetched PR head is its base's tree, not `main`'s.** `git fetch origin refs/pull/N/head:br` gives
  you the PR's own checkout — base included — so gates run on that branch grade whatever the base was,
  not the merge. Either merge `main` into the fetched branch before gating (and say so, because the
  branch is then no longer the PR's commit) or run the gates on the orchestrator's test-merge. This is
  F72: WP85's brief said "Base: `main` @ `1a889f6`" while PR #2's base was `35d5b7f`, wave 21, and its
  `make e2e` reported 51 passed where the merged tree reports 58.
- **Do not use `git stash` — commit instead.** Stash refs live in the shared git *common* directory,
  so two agents stashing in parallel worktrees swap change sets: `wp36-audit-actor` and
  `wp37-allowlist-render` both reported finding the other's files in their own tree, and one pair of
  change sets had to be reconstructed from snapshots. A commit is per-worktree; a stash is not. The
  file-ownership rule does not cover git's shared state, and this is the one that bites.
- **Touch only the paths in your `You own` list.** If a file you need is owned by someone else and
  is missing, record it in `FOLLOW-UPS` — do not create it, and do not edit it.
- **You may refuse an instruction.** If something in your package is wrong — a path that doesn't
  exist, a spec that contradicts another doc, an instruction that would break rule 3 — say so in
  your report and explain why, rather than implementing it silently. Conceding a bad instruction
  costs more than reporting it.
- **Commit on your branch** with a message describing what you actually produced, ending with:
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`
- **Report** three things: files written, verifications run (command + real output), and
  `FOLLOW-UPS:` — the specific things you knew you were leaving out. Follow-ups are the highest
  signal thing you produce; the next wave is built from them.

## Wave 1 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave1-mockups](wave1-mockups.md) | 4 new files in `docs/mockups/` | fast |
| [wave1-scaffold-root](wave1-scaffold-root.md) | `README.md` `Dockerfile` `Makefile` `.golangci.yml` `.dockerignore` `LICENSE` `CHANGELOG.md` `.github/**` `scripts/**` | fast |
| [wave1-deploy](wave1-deploy.md) | `deploy/**` | fast |
| [wave1-apicontract](wave1-apicontract.md) | `api/openapi.yaml` `api/embed.go` | strong |
| [wave1-web-app](wave1-web-app.md) | `web/**` | strong |

All five own disjoint path sets. Two of them (`api/`, `web/`) are the Go packages that wave 2's
`internal/api` will import, which is why their file names and package clauses are fixed here and
not left to preference.

## Wave 2 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave2-go-skeleton](wave2-go-skeleton.md) | `cmd/cmxweb/main.go` `internal/**` `internal/api/dto/**` `go.mod` `go.sum` `test/**` `docs/licenses/go-dependencies.txt` `go-licenses-report.csv` | strong |
| [wave7-web-fixes](wave7-web-fixes.md) | `web/**` `docs/licenses/web-dependencies.txt` | strong |

Merged as `f7ef748` (WP6) and `5fb3e4c` + `66e650f` (WP7). The two briefs are disjoint by
construction — WP6's forbids it from editing anything under `web/`, WP7's forbids `cmd/**`,
`internal/**` and `go.mod` — with one exception worth knowing about: `docs/licenses/` holds three
generated files and each brief claimed one half, so `go-dependencies.txt` stayed stale after WP6
until `af00246`. It is stale **twice over** if you regenerate only one half, because
`render_web_manifest(lock_path, go_module_count)` prints the *Go* module count into the *npm*
manifest's header — the npm manifest is not purely a function of `web/package-lock.json`.

## Wave 3 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave8-me-endpoint](wave8-me-endpoint.md) | `api/openapi.yaml` `docs/api.md` `internal/auth/routes.go` `internal/api/**` `web/src/api/client.ts` `web/src/api/client.test.ts` `web/dist/**` | strong |

A **seam** wave, not a feature wave. `GET /api/v1/me` is declared by the SPA client and by nothing
else, so closing B1 means editing five files that four earlier packages own — which is exactly the
case the ownership rule exists for. One agent, all five files, one commit.

## Waves 4–6 packages

Briefs exist in this directory as `wave4-*.md` (7 files), `wave5-*.md` (3) and `wave6-*.md` (2), and
all of their branches are merged — `main` carries their work through `WP20`. The README tabulates
waves 1–3 by package because those were cut from a single plan; waves 4–6 were cut as follow-on
waves off the audit and each brief records its own base commit in its header, which is the more
durable record. The table above is not the index of everything that has merged; `git log` is.

## Wave 9 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave9-go-correctness](wave9-go-correctness.md) | `internal/api/sessions.go`+test, `internal/metrics/registry.go`+test, `api/openapi.yaml`, `scripts/check-openapi.py`, `web/src/api/types.ts` | strong |
| [wave9-docs-derivation](wave9-docs-derivation.md) | `docs/observability.md` `docs/deployment.md` `docs/api.md` `docs/ux.md` | fast |
| [wave9-e2e-second-stab](wave9-e2e-second-stab.md) | `e2e/**` `Makefile` `.github/workflows/ci.yml` `web/package.json` `web/package-lock.json` `docs/licenses/web-dependencies.txt` `docs/testing/matrix.md` `.gitignore` | strong |
| [wave9-ui-options](wave9-ui-options.md) | `docs/mockups/**` `docs/design.md` `scripts/palette-check.sh` `scripts/palette-search.mjs` `scripts/validate_palette.js` | strong |
| [wave9-deploy-ade-sandbox](wave9-deploy-ade-sandbox.md) | `deploy/**` `docs/deploy-log.md` (new) | strong |
| [wave9-followup-podruntime-vocabulary](wave9-followup-podruntime-vocabulary.md) | `internal/api/sessions.go` `internal/api/sessions_test.go` (+ `e2e/journeys/09-audit.spec.ts`, by permission) | strong |

All five own disjoint path sets, verified against `140462a`. **WP26 is a follow-on, not a sixth
member of that set** — it was cut at `6b7e1a0`, after the other five had merged, because merging
WP21 and WP23 into one tree produced failures neither branch could see alone. Its ownership is
disjoint from all five by construction (the two files are WP21's, and WP21 had already merged). See
the decision-log row "WP21 and WP23 were each green and their merge was not" for why that happened
and what it cost.

The seams and their single owners:
`Makefile`, `web/package.json`, `web/package-lock.json`, `.gitignore`, `.github/workflows/ci.yml`
and `docs/licenses/web-dependencies.txt` all go to **WP23**, because the e2e target and the CI job
are the things actually changing there and a second edit to any of them this wave would conflict.
`api/openapi.yaml` and `scripts/check-openapi.py` go to **WP21**. `scripts/palette-*` go to **WP24**.
`docs/wiring-audit.md`, `docs/plan.md` and `docs/work-packages/**` stay with the orchestrator — no
package this wave edits them, because every one of them is a status document that only the
orchestrator is allowed to re-derive.

`deploy/**` going to **WP25** is the one deliberate exception to the rule that deploying is
orchestrator work: a first-ever deploy means editing the manifests until they apply, and editing
`deploy/**` while an agent owns it produces a merge nobody understands. So the deploy is a package
this wave and the orchestrator reads its report instead of driving `kubectl`.

## Wave 10 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave10-pen-remediation](wave10-pen-remediation.md) | `internal/auth/**` `internal/api/**` `internal/collector/**` `internal/store/memory.go`+test, `deploy/templates/00-rbac.yaml.tmpl` `deploy/templates/10-config.yaml.tmpl` `deploy/templates/plain-yaml/10-config.yaml` + rendered `deploy/00-rbac.yaml` `deploy/10-config.yaml`, `pen/2026-12-20-cmux-manager-web/proofs/**`, `go.mod`+`go.sum` | strong |

One package rather than a wave of them, and deliberately so: the audit's proofs are themselves a
seam. Every proof asserts the *vulnerable* behaviour, so fixing a finding turns its own proof red —
which means the fixer must own the proof for whatever it fixes — and three files are each edited by
two findings (`internal/auth/oidc.go` by F-01 and F-05, `internal/auth/local.go` by F-03 and F-06,
`internal/api/response.go` by F-09 and F-10). Splitting that across agents splits one file three
ways over work that is mostly one-line changes, where the risk sits entirely in the merge.

Merged as a fast-forward to `b9361be`: the agent's `01fd25c`, then `3091529` and `b9361be`, both the
orchestrator's and both recorded in [merged-branches.md](merged-branches.md).

## Wave 11 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave11-api-readpath](wave11-api-readpath.md) | `internal/api/sessions.go`+test, `config.go`+test, `users.go`+test, `internal/api/stubs_test.go`, `e2e/journeys/04,05,06,07,08,10` | strong |
| [wave11-ws-kube](wave11-ws-kube.md) | `internal/api/ws.go`+test, `internal/kube/**`, `go.mod`+`go.sum`, `docs/licenses/go-dependencies.txt` | strong |
| [wave11-jwks](wave11-jwks.md) | `internal/auth/**`, `pen/2026-12-20-cmux-manager-web/proofs/f01_test.go`+`last-run.txt` | strong |
| [wave11-contract](wave11-contract.md) | `api/openapi.yaml` `api/embed.go` `docs/api.md` | strong |

Base `main` @ `9718174` (M1 closed the same session). This wave is the M3-and-beyond half of the
remaining stub surface: 18 of the 21 stub handlers go to WP28, the 3 WebSocket endpoints to WP29,
plus F-01's JWKS half and the contract deltas WP27 reported but never recorded.

**Merge status:** WP31 (`a16e1c1`, tip `d5ed751`), WP30 (`6b6a479`, tip `f76947a`) plus its
client-secret follow-on (`1476dbc`), and WP29 (`d613075`, tip `ca44a08`) are merged — each verified
on the branch and on the merged result, not off its report; see
[merged-branches](merged-branches.md). **WP28 (`6d7886e`, tip `26bdf61`) is the last to land, and wave
11 is closed.** Its merge is the one the wave's whole partition was arranged around: `stubs_test.go`
conflicted because WP28 and WP29 each deleted rows from the same table on opposite bases, and the
resolution is the union — two rows left, `query` and `query_range`. The merge also turned up the wave's
only cross-package break, recorded in the queued list below and fixed in the same session.

The seams and their single owners, and one that forced a merge:

- **`internal/api` is one seam, not three.** `stubs_test.go:43`'s `TestNotImplementedStubs` is a
  single table of `{method, path}` rows each asserting a 501, so *every* stub implemented this wave
  must have its row deleted there. Two agents editing one table is the collision the ownership rule
  exists for, so all of `internal/api` except `ws.go` goes to **WP28** — 18 handlers across three
  files, at the top of the size range, with a stated priority order and permission to stop early.
- **`ws.go` travels with `internal/kube`.** `kube.Client.Exec` is `Exec(ctx, ExecRequest) error` — it
  dials the SPDY stream and discards it — so `/ws/exec` cannot be built without changing the kube
  API, and that change is a co-design between the two files. **WP29** owns both, plus F-07's
  `write.go:258` exec-audit half that WP27 reported but was forbidden to fix.
- **`go.mod` goes to WP29** (promoting `gorilla/websocket` from indirect), and with it
  `docs/licenses/go-dependencies.txt` — the exact file WP27 left stale because its brief named
  `golangci-lint run ./...` and not `make lint`. WP29's brief names `make lint` and forbids
  `make lint-go`.
- **`api/openapi.yaml` goes to WP31**, scoped to *not* touch response schemas for the endpoints
  WP28/WP29 are implementing this wave, since those shapes are in flux in other worktrees and a
  snapshot of them is stale by merge time.

Every brief this wave carries `make e2e` in its Definition of Done, including the two that change no
e2e spec — which is the WP27 lesson applied deliberately rather than rediscovered: *a package's gate
list must include every gate its merge can break.* WP28 additionally owns the six spec files that
**assert the 501s it is removing**, because a handler implemented without updating its spec is the
WP27 failure mode repeated.

## Wave 12 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave12-secrets-informer](wave12-secrets-informer.md) | `internal/kube/informers.go` `client.go` `cache.go` + their tests, `deploy/templates/00-rbac.yaml.tmpl`, `deploy/plain-yaml/00-rbac.yaml`, `docs/data-flow.md` | standard |
| [wave12-e2e-components](wave12-e2e-components.md) | `e2e/journeys/12-command-palette.spec.ts`, `13-confirm-dialog.spec.ts` (new files only) | standard |

Opened while WP28 was still running, because the v0.1.1 deploy failed and the cause was in
`internal/kube`, which WP28 does not own — so it could run in parallel rather than queue behind
WP28. Merged as `8b9aeeb` (branch tip `6855581`); the finding and the rejected alternatives are in
the package file rather than restated here.

`wave12-e2e-components` is the package that finally *measures* the standing e2e requirement instead
of restating it: 20 components exist, 17 are rendered by a page, 15 had a Playwright assertion. It
added the two missing ones (`CommandPalette`, `ConfirmDialog`) and merged as `e2d0f7c` (branch tip
`e1c51f9`) after a fourth mutation the orchestrator ran on a property the author's three did not
touch. Its package file records why three components that have a test but no render are a design
question rather than a test gap; that question is now queued below.

Still queued for this wave, in dependency order:

- **`responseRecorder.Unwrap()`** — the `/ws/*` Hijack fix. `middleware.go` is WP28's file, so this
  waits for WP28's merge; see the decision-log row
  [above](#wave-11-packages) for why it is not WP29's to make.
- **The audit-row fix** — `leases.go`/`audit.go`, also WP28's, also waiting on it.
- **The contract/client/dist/e2e seam** for the endpoints WP28 and WP29 make real: `api/openapi.yaml`
  deltas, the generated client, the committed `web/dist/`, and the e2e journeys that currently assert
  501s for routes that no longer return them.
- **`stubs_test.go` union** — done at the merge. The base table had 23 rows; WP28 deleted 18 and
  WP29 deleted the three `/ws/*` rows from the same base, so the union leaves two (`query`,
  `query_range`). The resolution also corrects WP28's own header comment, which still listed the
  three ws streams as pending WP29 because its copy predates that merge.
- **Spec 13's three pinned 501s** — found by running `make e2e` on the merged tree, not on either
  branch. `13-confirm-dialog.spec.ts` (WP33) asserted that `sessions/{name}/restart` and
  `secrets/{key}:reveal` answer 501, and that the dialog therefore renders its `Plan unavailable —`
  arm; WP28 implemented both, so three of its tests failed with `Expected: 501, Received: 200` and a
  missing `.hint`. Spec 08 was in WP28's own rewrite list and moved with the code; spec 13 was
  WP33's, and WP28 had no brief reason to touch it. This is the class of break file ownership cannot
  prevent — two packages sharing no file, breaking each other through a response body one of them
  changed — and it is why the gate runs on the merge rather than on the branch.
- **`Chip` / `Drawer` / `SegmentedBar`: wire them in, or delete them.** All three are specified in
  `docs/design.md` (§290, §292, §297) and named in its `components.html` variant sheet at `:363`;
  all three are implemented and unit-tested; none is imported by any page. `SegmentedBar`'s class
  `seg-bar` is absent from the committed `web/dist`, so Vite tree-shook it — mechanical proof nothing
  renders it. A unit test on a component no page mounts is a test guarding a contract no code
  implements, so this is not a coverage gap and WP33 deliberately left it alone. Deciding is a design
  call, not a test task: rendering three unused components into three pages is a design change
  wearing a testing brief.

## Wave 13 packages

Four of the five are the wave-11 queue, unblocked the moment their files lost their owners. The fifth
is the fix the merge itself produced.

| Pkg | Owns | Model |
|---|---|---|
| [wave13-ws-reachability](wave13-ws-reachability.md) | `internal/api/middleware.go`, `internal/api/ws_test.go`, `e2e/journeys/06-terminal.spec.ts` (conditionally) | standard |
| [wave13-audit-actor](wave13-audit-actor.md) | `internal/api/leases.go` `audit.go` `dto/dto.go` (by regeneration), `api/openapi.yaml`, `docs/api.md`, their tests | standard |
| [wave13-allowlist-render](wave13-allowlist-render.md) | `internal/collector/allowlist.go` `named.go` `prometheus.go` + their tests | standard |
| [wave13-client-dist-seam](wave13-client-dist-seam.md) | `web/src/api/client.ts`, `web/src/components/MachineDetail.tsx`, `web/dist/**`, the specs those changes move | standard |
| [wave13-ws-error-shape](wave13-ws-error-shape.md) | `web/src/pages/Logs.tsx`, `web/dist/**`, `e2e/journeys/05-logs.spec.ts` | standard |

Plus the fix that was in flight when the wave was written, since merged as `775367d`: branch
`fix-spec13-post-merge`, owning `e2e/journeys/13-confirm-dialog.spec.ts` alone.

`wave13-ws-error-shape` is a **sixth** package, added after WP35 merged rather than partitioned up
front, and it is the second instance of the same failure mode. WP35's merge made `/ws/logs` reachable,
which changed what the logs page renders, and `e2e/journeys/05-logs.spec.ts` — owned by nobody in this
wave — went red on merged main. The spec was asserting the REST arm's error code and the page had
started rendering the WebSocket's instead, in a shape that duplicates the message into the slot meant for
the code. Two things follow from that and both are recorded in the package: the rendering is a real
defect and not a stale assertion, and **WP35's own report attributed the failure to the wrong package**
because its "identical failures at base" control run reused a server (`reuseExistingServer: !CI`) and so
graded its own patched binary twice. The control experiment was not a control. That is the same
`ss`-vs-curl class of mistake the wave had already been warned about, one tier up: a control run has to
be verified to be running the thing it claims to be running, too.

All four are verified disjoint — no file appears in two owned lists, and none of them needs
`internal/api/sessions.go`, which is where wave 11's largest file sits. The partition rule that
mattered here is the one about **files that stop being contested only when their package merges**:
`middleware.go` was WP28's, `dto/dto.go` and `api/openapi.yaml` were WP31's, `allowlist.go` was
WP29's. Each of the three queued fixes was written down as "waiting on wave 11" and each became
available at a different merge, which is why they are four packages now rather than one wave-11
package that never shipped.

`wave13-client-dist-seam` is deliberately **last and serial**. `web/dist` is a committed artifact (repo
rule 7), so rebuilding it before its sibling merges land produces a bundle that is stale on arrival —
and `make e2e` serves that committed bundle rather than `web/src`, which is how a client fix with no
rebuild passes the suite while changing nothing the browser sees.

## Wave 14 packages

The queue this wave draws from is the accumulated follow-ups of waves 10–13, and the first thing done
with it was to check which items were still true. Two were not: WP28's item 12 (the worktree
`node_modules` problem) was fixed in `3f54d53`, and WP38's hand-forward claim that the users, token,
lease and config-history writes "have no SPA call sites yet" is false — `web/src/api/client.ts`
exposes 45 methods and all 45 are called from `pages/` or `components/` (checked per method, and
recorded in the M5 row of `docs/plan.md`).

| Pkg | Owns | Model |
|---|---|---|
| [wave14-api-contract](wave14-api-contract.md) | `api/openapi.yaml`, `docs/api.md`, `internal/api/dto/dto.go` + `dto/generate.py`, `internal/api/response.go` + its test | standard |
| [wave14-handler-residuals](wave14-handler-residuals.md) | `internal/api/sessions.go` `config.go` `metrics.go` `audit.go` `router.go` (+ tests), `cmd/cmxweb/**`, `internal/store/**` | standard |
| [wave14-collector-cache](wave14-collector-cache.md) | `internal/collector/**` | standard |
| [wave14-e2e-logs](wave14-e2e-logs.md) | `e2e/server.sh`, `e2e/fake-kube-api.mjs`, the specs those move, `web/src/pages/Logs.tsx` + test, `web/dist/**` | standard |

Three structural decisions, all of them the partition rather than the work:

**The RequestID sweep is deferred to wave 15.** WP31's biggest open item is threading the request's
`RequestID` through ~224 responses *(corrected in wave 15: the figure was derived, not counted — the
tree carries 95 writer call sites outside `response.go` and its tests, of which only 4 take no
request; see [wave15-requestid-logs](wave15-requestid-logs.md))*
It is mechanical, and it is spread across every handler file —
which this wave gives to WP41. Doing it in the contract package means editing files a live agent owns;
doing it in the handler package means the envelope shape gets written by the package that doesn't own
the schema. So WP40 settles the shape this wave and the sweep follows, once both halves have merged and
there is one settled answer to copy.

**`web/dist` is a seam, so exactly one package may touch `web/src` this wave.** WP43 owns it. That
means WP40 — which is changing `api/openapi.yaml`, whose hand-maintained transcription is
`web/src/api/types.ts` — cannot edit `types.ts` this wave without producing a second competing bundle.
WP40's package therefore ends in the exact TypeScript the next wave must apply, and WP43 owns the
rebuild. This is the same rule that made `wave13-client-dist-seam` serial last wave, applied at
partition time instead of discovered at merge time.

**`e2e/playwright.config.ts` stays with the orchestrator.** `3f54d53` changed its reuse rule and the
Makefile's port check in the same breath; a package editing the config while its own run depends on
that rule is a package grading its own edit. WP43 may quote lines from it, not change it.

One finding from step 0 that is bigger than the item it came from: `internal/collector/allowlist.go:267`
cites **`api.md §1.4`** as the source of the label-value shape `validLabelValue` enforces, and
`api.md §1.4` is **Pagination**. Nothing in `docs/` specifies a label-value shape at all. So the
queued finding ("no leading-character check") rests on a citation to a section that does not contain the
rule, and the code enforces a grammar — alphanumerics plus `- . _`, max 63 — with no spec behind it.
WP42 owns that as a decide-which-side-is-wrong item, with refusing the finding listed as a legitimate
outcome, and the citation fix belongs to WP40's citation-integrity item.

**WP42 merged as `736e305` (`da24e84`) and refused the finding — correctly.** The rule the code
enforces is Kubernetes' own label-value character set, which has no leading-character rule; adding one
would import the DNS-1123 *name* rule into a *value* guard and reject `-a` and `.` that the cluster
accepts. The citation was the defect, in three places, not one. The sentence `docs/api.md` needs went
to WP40, which owns that file this wave, rather than being placed under it.

Two of its mutants were the author's; two were mine and deliberately different — stamping `time`
*unconditionally* kills `TestQueryCacheAtTheClient` (the caller-supplied half, which the author's
mutants leave green), and keying on the path alone kills three tests including
`TestNamedQueriesReachUpstream`. Four mutants, four distinct failures, each naming its defect. It also
reported a defect it chose not to fix — `named.go:62` derives `end` from `time.Now()` and hands it to
the range path as caller-supplied, reintroducing the instant problem through the range door — because
fixing it moves every sparkline's last datapoint by up to 59 s, which is a product decision and not a
cache fix. That is now queued rather than buried.

**The wave closed with all four packages merged: WP42 `736e305`, WP40 `f704ab8`, WP41 `7bf7f6e`,
WP43 `4cad0ab`.** Gate on the final tree: `make lint` exit 0, `go test ./... -count=1` exit 0
(12 packages), `make dist-check` exit 0, `E2E_PORT=8121 make e2e` exit 0.

Two things that only showed up at merge time are worth keeping, because both were predicted by the
partition and neither was avoided by it.

*The `web/dist` seam produced a real collision anyway.* The rule says one package owns `web/src`, and
WP41 edited `web/src/api/types.ts` anyway — a comment at `:273`. The collision it threatened was real
and is now measured rather than argued: WP43's committed bundle was built from a `web/src` that did
not have that comment, so the question was whether the merge leaves a bundle that matches its sources.
Rebuilding on the merged tree gives a byte-identical `web/dist/assets/index.js` (345339 bytes, empty
`git diff`), because a comment in a type-only file emits no JavaScript. `make dist-check` passes. The
rule still stands — it was this merge that showed what it costs to break it.

*`make dist-check` cannot be run on an uncommitted merge.* Run on the staged WP43 merge it exits 2
with `FAIL: web/dist drifted after a rebuild`, because it grades `git status` and an uncommitted merge
is, correctly, dirty. The first failure I looked at was that artefact and not a real drift; the check
has to come after the merge commit, which is the order the skill gives anyway.

**Merge order was chosen, not defaulted.** WP40's branch was based on the live `main`, so it could
have been a bare fast-forward; it was merged `--no-ff` instead so the verification record lands in
history rather than only in the branch file. Doing it first also made WP41's merge trivial — WP40 and
WP41 both edit `internal/api/sessions.go` and `internal/api/router.go`, and with WP40 already in
`main` the two auto-merged with no conflict, because their edits sit in different regions of both
files. Merging WP41 first would have left the same work as a conflict to resolve by hand.

**Wave 15 queue, as it now stands:** the RequestID sweep across ~224 responses *(corrected in wave 15,
twice: counted on the tree it is 95 writer call sites, not ~224 — and only **4** take no request, 1
`writeJSON` + 3 `writeBody`, because the 50 `WriteErrorf` and the 41 `writeDTO` sites already carry the
request. The package's first correction — "22, of which 19 `writeJSON`" — had itself miscounted: 18 of
those 19 were the `(c *wsConn).writeJSON` frame method in `ws.go`, a different function, and the
`writeDTO` row was missing from its table; see [wave15-requestid-logs](wave15-requestid-logs.md))*;
`web/src/api/types.ts` + `client.ts` catch-up (WP40 handed forward the exact `client.test.ts` grading
rows for `?confirm` and the `client.ts:3` count correction, so that half is transcription, not design);
`named.go:62`'s
`QueryNamedWindow` range-cache key (a visible product decision — aligning `end` moves every sparkline's
last datapoint by up to 59 s); `parseLogLine` vs `wsParseLogLine`, which cut the same log line
differently so the REST view drops the `stdout ` prefix and the WebSocket view keeps it; and the
`Chip` / `Drawer` / `SegmentedBar` decide-whether-to-wire-or-delete.

## Wave 16 packages

Five packages, built from the four gaps the matrix still owes and the two doc corrections wave 15
left behind. `main` @ `28c8e22`; the fifth (WP52) is based on `192ad63`, after WP51 merged.

| Pkg | Owns | Model |
|---|---|---|
| [wave16-matrix-rederive](wave16-matrix-rederive.md) | `docs/testing/matrix.md`, `docs/plan.md`'s M3 row | standard |
| [wave16-palette-leg](wave16-palette-leg.md) | `e2e/journeys/**` | standard |
| [wave16-auth-off-profile](wave16-auth-off-profile.md) | `e2e/server.sh`, `e2e/playwright.config.ts`, the `Makefile`'s `e2e:` bring-up, `e2e/lib/reap.sh` | standard |
| [wave16-page-skeletons](wave16-page-skeletons.md) | `web/src/**`, `web/dist/**` — every page test | standard |
| [wave16-needs-input](wave16-needs-input.md) | `api/openapi.yaml`, `docs/api.md` §4.1, `internal/api/sessions.go` + its test | standard |

Three structural decisions:

**The wave is four gaps, not a feature.** M0–M2 and M4–M6 all read `built`/`done`, and M3's only
remaining blocker is external (freeidp's client row, tracked in the M3 row and not movable from
this repo). So the work that is actually open is the matrix's own open list — G1, G4, G6's per-page
half, G11's palette half — plus the fact that the matrix's counts and two of its gap rows are
stale. A wave that invents a fifth feature to look busy is the thing this file keeps warning about.

**WP52 is not that fifth feature — it is the first package for a gap the wave already named.** The
four original packages covered G11's palette half, G4, G6's per-page half and the docs, and left G1
on the open list with nothing scheduled for it. The reason was that G1 looked blocked: the register
filed it under M3's unimplemented endpoints, so it read as waiting on the same external blocker as
the rest of M3. It is not. `GET /api/v1/sessions` is implemented and correct; the gap is that
`podState()` (`internal/api/sessions.go:983`) can only ever return `terminating` or a lowercased pod
phase, so it cannot spell `needs`. That is a projection gap, and it is fixable from this repo. The
layer question went to the architect, which ruled for the Go projection over an openapi enum or a
client-side inference; the cluster was then queried for the signal the fix needs, and no
`cmux.io/*` or `orca.io/*` condition exists on any pod in `ade-sandbox`. So the package ships the
contract as the deliverable and the Go branch as its first implementation, following the `drift`
precedent at `sessions.go:846` — which is the honest shape, and the package says so in its own words
rather than presenting a specified signal as an observed one.

**`e2e/` splits by file, not by directory.** WP49 takes `e2e/journeys/**` and WP50 takes
`e2e/server.sh` + `playwright.config.ts` + the `Makefile`. Both are "the e2e directory" to a
skimming reader and they are disjoint files; the packages say so in each other's do-not-touch lists
so neither can decide its small config edit is not really *the config*.

**Ports are pre-allocated, because a shared box is a seam that appears in no diff.** WP49 gets
8131, WP51 8132, WP50 8133, WP52 8134, and the orchestrator's own base-gate run took 8130. `make e2e` refuses
a busy port rather than grading a server it did not build, which is the only reason three concurrent
e2e runs are safe to schedule at all.

**Closed.** All five packages merged — WP48 `8c05306`, WP49 `46d35b2`, WP50 `edf5e95`, WP51
`d362aa7`, WP52 `204ef92`; tip SHAs in [merged-branches.md](merged-branches.md). Closing it turned
up two things the five merge messages do not carry.

The port table above allocates one port per package, and since WP50 that is no longer what a run
consumes: `Makefile:311` derives the off-profile server's port as `E2E_PORT + 1` — the same rule
`e2e/lib/topology.ts` implements, and `make e2e`'s preflight now probes both. So every run takes a
*pair*, and these five allocations overlap pairwise: 8131 and 8132 can no longer run concurrently,
because the 8131 run also claims 8132. Three usable slots, not five. The table is left as written —
it is what wave 16 allocated, and rewriting it would hide that WP50 changed the unit — but the next
wave's cut should allocate pairs, not ports.

`## Wave 15 packages` was deleted from this file by `505feaf`, the wave-16 cut: the header line
went, the section body under it stayed, and every docs commit since inherited the orphan — including
this file's own wave-18 cut. Restored below. Nothing in the gate reads markdown, which is the same
reason `docs/README.md`'s `Lines` column and the root README's status line were both stale for about
twenty waves: a fact that lives only in prose is a fact nobody checks.

## Wave 15 packages

Four packages, built from wave 14's queue plus the two items wave 14 explicitly deferred to itself.
`main` @ `1958183`, gate green on the base before launch (`make lint` 0, `go test ./...` 0,
`make dist-check` 0, `make e2e` 0 with 47 passed).

| Pkg | Owns | Model |
|---|---|---|
| [wave15-requestid-logs](wave15-requestid-logs.md) | `internal/api/**` — every file and test | standard |
| [wave15-web-client](wave15-web-client.md) | `web/src/**` (incl. `api/client.ts`, `api/types.ts`, `api/client.test.ts`), `web/dist/**`, and the `Chip`/`Drawer`/`SegmentedBar` trio | standard |
| [wave15-collector-named](wave15-collector-named.md) | `internal/collector/**` | standard |
| [wave15-e2e-hygiene](wave15-e2e-hygiene.md) | `e2e/server.sh`, the `Makefile`'s `e2e:` cleanup lines, `e2e/lib/**` | standard |

Three structural decisions:

**All of `internal/api` goes to one package, even though the sweep is mechanical.** The RequestID sweep
touches every handler file, and its fix is a signature change on `response.go`'s `writeJSON`/`writeBody`.
Splitting the tree across two packages means two packages changing the same two signatures from
different bases — which is wave 14's `stubs_test.go` lesson applied before the fact instead of after.
So WP44 takes the whole tree, and `parseLogLine`/`wsParseLogLine` comes with it because 18 of the 19
`writeJSON` call sites are in `ws.go`.

**`web/src` + `web/dist` stays one owner.** Wave 14 proved what breaking this costs — a byte-for-byte
rebuild comparison to establish that WP41's comment-only edit to `types.ts` left the bundle unchanged —
so wave 15 gives the whole front end to WP45, including the component trio whose fate has been queued
since WP24.

**The `Makefile` moves to a package this wave.** In wave 14 the `e2e:` target's port check was
orchestrator-owned because `3f54d53` had just changed it and a package editing the rule its own run
depends on grades its own edit. That change is merged and settled, so WP47 may edit the `e2e:` cleanup
lines; `e2e/playwright.config.ts` and `e2e/fixtures/kube.json` stay with the orchestrator.

Four queue premises checked before writing the packages, and two of them did not survive:

- **The RequestID sweep is 22 call sites, not ~224** *(corrected again in the wave 15 run: the "19
  `writeJSON`" counted 18 matches of the `(c *wsConn).writeJSON` frame method — a different function
  that writes WebSocket frames — and the table missed `writeDTO`'s 41 sites, which take the request.
  The true figure is **4**: 1 `writeJSON` + 3 `writeBody`.)*. `WriteErrorf` (50 sites) already takes the request
  and already emits the id; the gap is the 19 `writeJSON` and 3 `writeBody` sites that take no request at
  all. The queue's figure was an order of magnitude out, and `router_test.go:514` already documents the
  real defect in its own comment.
- **`Chip`, `Drawer` and `SegmentedBar` each have exactly one importer — their own `.test.tsx`.** So all
  three are built, green in CI, and unreachable from any page. The queue said "wire them in or delete
  them"; the count is what makes it a decision rather than a guess.
- `named.go:62` verified as described — `end := time.Now().UTC()` handed to a path that puts every
  parameter in the cache key, with a 60s TTL the entry can never be read under.
- The e2e orphan population verified live, not from the report: 6 `fake-kube-api.mjs`, 3 `cmxweb serve`,
  68 `/tmp/cmxweb-e2e.*` directories, counted on the box the morning the wave was cut.

**Not in this wave:** the `redirect_base` OIDC fix. It is blocked on freeidp having a
`cmux-manager-web` client row, which is another session's work and that session is idle — a blocked item
is queued, not parallelised.

## Wave 17 packages

One package. `main` @ `51d6fe2`, with wave 16's four merged packages in it and
`wp49-palette-leg` still live on `e2e/journeys/**`.

| Pkg | Owns | Model |
|---|---|---|
| [wave17-plan-rederive](wave17-plan-rederive.md) | `docs/plan.md` — the M4, M5 and M6 rows only | standard |

**Closed** in `b3dbca6`. The `wp49-palette-leg still live` clause describes the tree at this wave's
cut, not the tree now — WP49 merged afterwards in `46d35b2`, and wave 16's section carries that
closure. What it says is waiting on WP49 is therefore unblocked: G1's fixture + journey legs and
G4's login-form leg, both owned by `e2e/journeys/**`, are the open `e2e` work from here.

**Why one package and not four.** The wave-16 rule was that a wave is the open list, not a
feature invented to look busy, and the same test applies here. The internal work that is
actually left is: `wp49-palette-leg` (in flight), G1's fixture + journey legs and G4's
login-form leg (both owned by `e2e/journeys/**`, so both wait for WP49 to merge), and
`docs/plan.md`'s three un-re-derived rows. The `redirect_base` OIDC fix stays blocked on
freeidp's client row, as wave 16 left it.

**The finding that is this package's deliverable.** M4, M5 and M6 between them list nine open
queue items; eight are closed and the ninth is a spec gap, not a defect. Verified per item by
opening the file that closes each one — `internal/api/response.go:77`'s `const HeaderDryRun` and
`:85`'s `writeDryRun` for the `X-DryRun` item (the production setter, not the test that sets the
header by hand), `docs/api.md:960`'s own *"recorded by WP31, closed by WP40"* for `Retry-After`,
`internal/api/dto/dto.go:31`'s missing `omitempty` for the error-envelope item,
`web/src/components/Terminal.tsx:55,60,110` for the stdin-as-binary item,
`internal/metrics/exec_sessions.go:11` for the websocket metric, `internal/kube/cache.go:111`
taking the `ctx` M6 said it was missing. The one genuinely open item is `wsExecCommand` at
`internal/api/ws.go:135` — and its own docblock at `:130` already says §13.3 does not specify a
command, so the fix belongs in the spec, not in picking a different shell in Go.

This is the M4 row's own documented disease, reproduced at scale: that row already carries
*"the row carried a fixed defect as open for eight commits before anyone re-derived it"* about
one item WP42 had fixed. WP48 re-derived M3's row and the matrix and left these three behind.

## Wave 18 packages

One package. `main` @ `5ffec98`, with wave 17 merged and `wp49-palette-leg` still live on
`e2e/journeys/**`.

| Pkg | Owns | Model |
|---|---|---|
| [wave18-follow-ups-doc](wave18-follow-ups-doc.md) | `docs/FOLLOW-UPS.md` (new), `docs/README.md`, `README.md` | standard |

**What it is, and why it is not invented work.** Two defects the orchestrator found while closing
wave 17, both verified against the tree:

- **`FOLLOW-UPS` has never existed.** Twelve wave package files instruct their agent to record
  findings in `FOLLOW-UPS`, and four Go docblocks send a reader there
  (`cmd/cmxweb/config.go:115`, `:420`, `internal/api/login.go:36`, `internal/api/sessions.go:1332`)
  along with `docs/plan.md:405` and `merged-branches.md:71`. `git log --all --diff-filter=A --
  '*FOLLOW-UPS*'` is empty, and so is the matching `--diff-filter=D` — so it was never created and
  later deleted; it is a document the process referred to and never wrote. The package creates it
  and populates it from the citations rather than inventing entries.
- **`docs/README.md`'s `Lines` column is wrong on seven of eight rows.** Measured with `wc -l` on
  `5ffec98`: only `architecture.md`'s 287 is correct. `plan.md` reads 302 against an actual 419 —
  stale *because of* WP48 and WP53, which edited that file and not the index that counts its lines.
  That is the mechanism: nothing in the gate ties the column to the file, so the column moves only
  when someone remembers.

Both are docs-only and neither collides with `wp49-palette-leg`, so the package runs in parallel
with it. The `redirect_base` OIDC fix stays blocked on freeidp's client row, as waves 16 and 17
left it, and G1's fixture + journey legs and G4's login-form leg still wait on WP49's ownership of
`e2e/journeys/**` — which resolved on `46d35b2`, and both legs are WP55 below.

## Wave 19 packages

Two packages. `main` @ `8805b83`, with waves 16, 17 and 18 merged and no live branch — the first
wave this session has cut with a clean branch table, which is worth stating because every prior
wave's packages had to write around a live `e2e/journeys/**` owner.

| Pkg | Owns | Model |
|---|---|---|
| [wave19-e2e-legs](wave19-e2e-legs.md) | `e2e/fixtures/kube.json`, `e2e/lib/fixtures.ts`, `e2e/journeys/**`, `docs/testing/matrix.md`, `README.md`'s test-count sentence | standard |
| [wave19-oidc-placeholder](wave19-oidc-placeholder.md) | `internal/auth/oidc.go`, `internal/auth/oidc_test.go`, `docs/FOLLOW-UPS.md`'s F22 entry | standard |

Three structural decisions:

**The two e2e residuals are one package, not two.** G1's fixture + journey legs and G4's login-form
leg are separate gaps in the matrix and separate bodies of work, but both live in `e2e/journeys/**`
and both change the Playwright test count. Two agents in one directory from one base produce two
merges whose counts disagree with each other, and the count is the one number `matrix.md` and
`README.md:103` both publish — so it gets one owner per wave, which makes the wave two packages
rather than three.

**The auth fix is the second package because it is the only other known-open defect, and it is
disjoint by construction.** `internal/auth/oidc.go`'s `!= ""` guard at `:352` treats the
`REPLACE-ME` placeholder as a configured client secret, so the deployed app authenticates with
`Basic cmux-manager-web:REPLACE-ME` — a non-credential presented as a credential — and that is the
reason freeidp cannot register the client as `public` + `none`. The decision-log row above already
chose the shape (*"send the secret iff one is configured… it is why the change is not a one-line
`SetBasicAuth`"*), so this package implements a settled decision rather than opening an argument. It
shares no file with WP55, in either direction, and the packages name each other's trees in their
do-not-touch lists.

**F22 is pre-allocated, because the register's numbering is an append-only sequence.** `docs/FOLLOW-UPS.md`
runs F1–F21 and WP54 owns that numbering; WP56 is told its entry is F22 rather than told to "use the
next free number", which is the instruction two agents will each satisfy with the same number. The
`redirect_base` OIDC fix stays out of this wave for the reason waves 16, 17 and 18 gave: it is
blocked on freeidp having a `cmux-manager-web` client row, which is another session's work. A blocked
item is queued, not parallelised — and WP56 is the prerequisite that makes that row's `public`/`none`
option viable at all, so the two are sequenced rather than concurrent.

**Ports.** WP55 gets `E2E_PORT=8150`, which since WP50 also claims 8151; WP56 runs no e2e at all
(Go-only, and `make e2e` would grade a `web/dist` it does not change). Wave 16's single-port
allocation table is the reason this wave states the pair explicitly instead of the port.

**Closed.** Both packages merged: WP56 via `d8403e6` (tip `5bc1396`), then WP55 via `83930e3`
(tip `5605e3f`). The gate was run on the merged tree rather than inherited from the branches —
`go test ./...` exit 0 across the 12 packages that have tests, `make lint` exit 0 with
`0 issues.`, `E2E_PORT=8147 make e2e` exit 0 with `51 passed (25.4s)`, `make dist-check` exit 0
with the tree clean afterwards. The e2e count matters twice over here: it is WP55's own headline
claim and it is the first run of a bundle that also contains WP56's Go change, so one number
verifies both merges. WP56's mutation was a fourth one, not the author's three — dropping the
empty-string clause while keeping the placeholder clause — chosen because none of the author's
mutations tested the empty-secret half.

Two findings came out of the wave and both are wave 20's, neither owned by the packages that found
them. WP55 reports that `authenticate()` short-circuits `ModeOff` to `Anonymous()` *before* the
session lookup, so on the off profile the cookie `POST /api/v1/login/local` mints never
authenticates again and `/api/v1/me` 401s with it — its new spec pins that 401 as the assertion a
future fix flips, which is the honest way to record a defect you are not allowed to fix in the
package that found it. And the debugger's pass over `internal/kube` found that
`client.go:113-121` sets `cfg.BearerToken` (a string read once at `New()`) and never
`cfg.BearerTokenFile`, so the 3600-second projected service-account token the Deployment mounts at
`:148-150` goes stale an hour after every pod start while `/readyz` keeps answering 200 — the
`client_test.go:143` assertion pinning the untrimmed `"  sa-token\n"` is what has been protecting
it.

## Wave 20 packages

Two packages, and both of them are wave 19's hand-forward — the wave contains no invented work,
because the previous wave handed forward exactly two named defects and inventing a third to fill a
quota is how a wave ends up with two agents whose work gets discarded.

| Pkg | Owns | Model |
|---|---|---|
| [wave20-token-file](wave20-token-file.md) | `internal/kube/client.go`, `internal/kube/client_test.go`, `docs/deployment.md` | standard |
| [wave20-offgroup-session](wave20-offgroup-session.md) | `internal/auth/auth.go`, `internal/auth/auth_test.go`, `e2e/journeys/14-login-form.spec.ts` | standard |

**Both worktrees sit on `568c5c8`, the commit that cut the packages, not on the `2e9a45e` their
headers name.** The packages were authored against `2e9a45e` and committed in `568c5c8`; branching
a worktree from the commit that *contains* the brief is what makes the brief readable inside the
worktree, which wave 19 learned the hard way when WP55's agent had to `git show` its own package
file to read it.

**The `e2e/journeys/**` seam narrows rather than repeats.** Wave 19 gave one package the whole
directory because two agents in it produce two merges whose published test counts disagree. Here
WP58 owns exactly one spec — `14-login-form.spec.ts`, the file its own fix flips — and WP57 owns no
e2e at all, so the count stays single-owner without a package having to monopolise fourteen files.
The rest of `e2e/journeys/**` is on WP58's do-not-touch list by name, with the instruction that a
breakage there is a finding to report, not a licence to edit.

**Prioritisation between the two was settled with a fact, not a guess.** `deploy/plain-yaml/10-config.yaml:55`
sets `mode: both`, so the live deployment never exercises off-mode: the `ModeOff` defect is real but
confined to the e2e G4 profile, while the `BearerTokenFile` bug is live-production and is the reason
`https://10.10.111.144/` has been serving a frozen dashboard with a dead write path for eighteen
hours while reporting itself healthy. That ranks WP57 above WP58 on value, which is worth recording
because the two are otherwise indistinguishable in size and both are one-file fixes.

**Ports.** WP57 gets `E2E_PORT=8160` (also claiming 8161), WP58 gets `8162` (also 8163) — the pair
form is wave 16's rule, since `Makefile:311` derives the off-profile server's port as `E2E_PORT + 1`
and any run therefore needs two free ports, not one.

**Closed.** WP57 merged via `ecc6047` (tip `4c626cc`), WP58 via `2879679` (tip `6c4bc6c`), on top of
`47003c2`, which corrects WP57's own package file: it cited the stale `audience: api` as
`docs/deployment.md:719` when it is at `:720`, and the agent caught the off-by-one in its report
rather than implementing past it. The gate was run on the merged tree — `go test ./...` exit 0,
`make lint` exit 0 with `0 issues.`, `E2E_PORT=8170 make e2e` exit 0 with `51 passed (25.3s)`,
`make dist-check` exit 0 with the tree clean afterwards. The e2e run is the only proof of WP58's
spec flip: its worktree verification was Go-only, and a flipped assertion only proves itself against
a live off-profile server, where test 51 — *the minted session authenticates* — is what passes.

WP58's mutation set got a third mutation that its author had not tried. Its own two reverted the
session lookups; the third replaced the branch's fallback `Anonymous()` with the zero `Subject{}`,
which is a different property — that the fallback is the *anonymous subject* and not merely an
error-free one. It fails both WP58's new test and the pre-existing `TestOffModeAnonymousOnAGatedRoute`,
which is the corroboration that the new test's control case is load-bearing rather than decorative.
Each mutation was grep-confirmed applied before its result was believed, and the file restored
byte-identically (md5-verified) afterwards.

Two follow-ups came out of the wave, neither yet packaged. WP57 reports that the `__IMAGE__`
contract comment and the `CmuxManagerScrapeDown` comment exist in `docs/deployment.md` but not in
`deploy/templates/30-deployment.yaml.tmpl` — doc→template drift in the opposite direction from the
`audience:` fix — and separately that a byte-level gate on `docs/deployment.md`'s embedded manifests
should be its own package, because such a gate conflicts with the `*labels` anchor convention every
sibling block shares. And WP58 asks whether `TestOffModeAnonymousOnAGatedRoute`'s comment
("authenticate() ignores credentials entirely") deserves the same sentence-level treatment it gave
test 3's parenthetical; it left the file alone and flagged the call rather than deciding it inside a
package that owns the test but not its prose.

## Wave 21 packages

Three packages, all three cut from open rows of the register rather than from new feature work:
F21 (kube), F11 (auth), F10 (the logout endpoint). The partition is the reason the wave ran at
three and not four — after `internal/kube/` and `internal/auth/oidc.go` were claimed, the only
disjoint surface left was `internal/auth/routes.go` + `session.go` + `internal/api/` + the docs,
and a fourth package would have had to share one of those three files.

| Pkg | Owns | Model |
|---|---|---|
| [wave21-kubeconfig-validation](wave21-kubeconfig-validation.md) | `internal/kube/client.go`, `internal/kube/client_test.go` | standard |
| [wave21-oidc-validate](wave21-oidc-validate.md) | `internal/auth/oidc.go`, `internal/auth/oidc_test.go` | standard |
| [wave21-logout](wave21-logout.md) | `docs/api.md`, `api/openapi.yaml`, `internal/auth/routes.go`, `internal/auth/session.go` + test, `internal/api/`, `docs/FOLLOW-UPS.md` | standard |

**`docs/FOLLOW-UPS.md` had exactly one owner, and that was the design.** WP59 and WP60 both
needed status flips in it; both reported their closure wording instead of editing it, and WP61
applied it. That is the pre-allocation rule working as intended — and it caught a second thing
nobody pre-allocated: WP59 proposed a *new* finding numbered F22, which is taken by the closed
`oidc.go` `REPLACE-ME` entry. WP61 verified the highest existing number and renumbered it F23.
A shared append-only register with no allocated range turns out to collide on its numbers even
when the file ownership is perfectly disjoint.

**`e2e/journeys/**` narrowed to no package at all this wave.** WP61 ships a server endpoint with
no SPA caller — `web/**` and `web/dist/**` are excluded from every package, because `web/dist`
is a committed artefact and `make e2e` serves the bundle rather than `web/src`. The sign-out
button is wave 22's, and api.md §2.8 says the endpoint has no caller yet rather than implying one.

**Ports:** WP61 ran `E2E_PORT=8180`, which since WP50 also claims 8181 for the off-profile
server. WP59 and WP60 are Go-only and ran no e2e at all, so the pair was uncontended.

**Outcome: all three merges carry a correction to their own brief, not only a fix.** WP59 proved
the hostless `rest.Config` its package describes cannot be produced by the call it names (144
inputs enumerated, zero hostless; verified against client-go v0.37.1's source, not just the
agent's probe) and shipped the guard as an invariant with both mutations passing. WP60 measured
that the literal DoD — an unconditional `Validate()` — breaks 143 tests, gated the call instead,
and found the finding's cited grep was scoped to one file while `auth.go:311` had called
`Validate()` since WP19. WP61 found the app had no logout at all, one step worse than F10's
wording. Two of three single-file citations in the register turned out to describe reality
badly, which is now a fifth status label rather than a recurring surprise.

The wave also carries the v0.1.3 release commit `b31c134`: the kaniko build's own suggested
render command omitted `CMXW_VERSION`, so the render fell back to the Makefile's stale
`RELEASE_VERSION ?= v0.1.2`. The fix belongs in the Makefile's pins, not in a command-line
override, and `make render-check` with no overrides now reproduces all five manifests. The
merged tree is gated at `go test ./...` 12 packages ok, `make lint` 0 issues, `make e2e` 51
passed.

## Wave 22 packages

Three packages again, and the count was set by a file rather than by how much work was queued.
`web/dist` is a committed artefact and `make e2e` serves the bundle rather than `web/src`, so
`web/src` may have exactly one owner per wave; that gave WP62 the whole web surface, and left
`internal/kube/` to WP63 and `deploy/**` + `docs/**` to WP64. A fourth package would have had to
share one of those three areas.

| Pkg | Owns | Model |
|---|---|---|
| [wave22-web-logout](wave22-web-logout.md) | `web/src/api/client.ts` + test + `client.test-d.ts`, `web/src/App.tsx` + test, `web/src/test/harness.tsx`, `web/src/styles/components.css`, `web/dist/**`, `e2e/journeys/15-logout.spec.ts`, `docs/FOLLOW-UPS.md` | standard |
| [wave22-kube-incluster](wave22-kube-incluster.md) | `internal/kube/client.go`, `internal/kube/client_test.go` | standard |
| [wave22-doc-manifest-sync](wave22-doc-manifest-sync.md) | `deploy/templates/**`, `deploy/plain-yaml/**`, `docs/deployment.md`, `docs/api.md`, `cmd/cmxweb/config.go` + test | standard |

**Finding numbers were pre-allocated this wave; section numbers were not, and that cost a merge.**
Wave 21's collision was two packages both proposing a finding as F22, so wave 22 allocated ranges up
front — F25–F27 to WP62, F28–F30 to WP63, F24 plus F31+ to WP64. It worked: no number collided. But
`docs/FOLLOW-UPS.md` also has *section* headings, and WP64 created "6 · The docs/rendered-artefact
pair" while WP62 created a section 6 "Web SPA". Git merged the content union cleanly, so the
collision reached `main` as two headers numbered 6 and had to be settled after the fact. A wave that
allocates finding numbers without section numbers has allocated half a counter.

**Ports:** WP62 ran `E2E_PORT=8180`, which since WP50 also claims 8181 for the off-profile server.
WP63 and WP64 are Go-and-deploy only and ran no e2e, so the pair was uncontended — the same
arrangement as wave 21, and the reason two of three packages can be briefed without a port
conversation at all.

**Outcome: all three merges carry a finding as well as a fix.** WP63 closed F23 and then produced
F28 out of my own mutation — softening its new `len(cfg.Clusters) == 0` check to a never-true form
changed no test outcome, because whenever `Clusters` is empty one of the two checks after it fires
anyway. That is the second consecutive wave in which a package ships a check that cannot be the
discriminator, and the first one (WP59's `cfg.Host == ""` guard) is the check WP63 replaced. WP64
closed F1/F2/F8 and made one accepted deviation from its own do-not-touch list — `api/openapi.yaml:391`
carried the assumed Secret name verbatim and `check-openapi.py` validates structure only, so lint
would have stayed green over it. WP62 shipped the sign-out control WP61 left behind and found four
false premises in its own brief, two of them the premise table's own greps not reproducing at the
commit the brief vouches it was written against.

Gated at `4b4a576`: `go test ./...` exit 0, `make -s lint` exit 0 (0 issues), `make -s dist-check`
exit 0, `make -s e2e E2E_PORT=8182` exit 0 with **53 passed** across 15 legs, up from the 51/14
baseline. The register now holds 30 findings, 15 open and 15 closed.

## Wave 23 packages

| Pkg | Owns | Model |
|---|---|---|
| [WP65 — spec declarations + four stale register entries](wave23-spec-declarations.md) | `api/openapi.yaml`, `docs/api.md`, `docs/FOLLOW-UPS.md` | deep-coder |
| [WP66 — the two `/ws/live` residuals](wave23-ws-cluster.md) | `internal/api/ws.go`, `internal/api/ws_test.go`, `docs/FOLLOW-UPS.md` | deep-coder |
| [WP67 — F28, the unreachable kubeconfig predicate](wave23-kube-redundant-check.md) | `internal/kube/client.go`, `internal/kube/client_test.go`, `docs/FOLLOW-UPS.md` | deep-coder |
| [WP68 — F32, the missing templates→docs gate](wave23-doc-copy-gate.md) | `scripts/check-doc-copies.py`, `Makefile`, `docs/deployment.md`, `docs/FOLLOW-UPS.md` | deep-coder |

**The partition this wave is set by the register, not by the plan.** Wave 22 closed three packages and
left fifteen findings open; four of them are single-file work with an owner available, and those four
are this wave. The remaining eleven are either terminal (F3's TOML grammar — closed by never adding a
TOML parser; F20's ETag generation half — "no fix is owed"; F26 and F27, this session's own process
findings), explicitly want their own wave (F31's `prometheus.cache` schema split), or are not
delegatable feature work at all (F25's `web/src` half, which is a one-owner-per-wave seam with no
package owning `web/src` this wave).

**Step 0 found three stale register statuses and one stale milestone row.** Re-deriving the register
rather than reading it turned up F15 (fixed by WP31, still marked Open), F33 (fixed by `6aa0feb`, still
marked Open), and F4 (names `QueryNamed`, a function WP46 deleted and replaced with `ValidateNamed`).
All three are folded into WP65 as corrections with their wording pre-written, rather than briefed as
open work — briefing an agent against an already-fixed finding produces a branch that "fixes" it again.
`docs/plan.md:291`'s M3 row carries the same rot one level up: it still names "`Exchange` posts
`client_id` in the form body and sends no client secret whatsoever" as the thing keeping M3 open, which
WP60 shipped at `internal/auth/oidc.go:436-448`. The row is being re-derived as orchestrator work, not
delegated.

**Finding numbers and section numbers are both pre-allocated, all four packages.** Wave 22 allocated
numbers and forgot sections, so WP62 and WP64 both created a section 6 and the merge had to settle it
after the fact. Wave 23 allocates both: WP65 → F34–F36 and section 8; WP66 → F37–F39; WP67 → F40–F42;
WP68 → F43–F45. `docs/FOLLOW-UPS.md` has four co-owners this wave, which is the thing the co-ownership
rule exists for — WP65 is named the register owner and the other three's edits survive only if git's
three-way merge takes them cleanly.

**Ports: one pair, not four.** Only WP66's gate runs `make e2e`, because only WP66 changes the served
binary; the other three are spec, `internal/kube`, and a Makefile/script change, so they run no e2e and
need no port. WP66 is allocated `E2E_PORT=8184`, which since WP50 also claims 8185. The rest of the
wave has no live-environment contention at all — the case the shared-environment rule prefers over
serialising a resource.

**`web/src` has no owner this wave, deliberately.** `web/dist` is a committed artefact and `make e2e`
serves it rather than `web/src`, so a wave with no `web/src` change should not have a `web/src` owner.
Two packages still need `web/src` edits they may not make: WP65's F25 forces a change to
`web/src/api/client.test.ts` (its `noCsrf` flag asserts the *absence* of the parameter F25 declares),
and WP66's `drift` addition may need a SPA change. Both report the diff and the orchestrator applies it
as a separate commit — which is what made the report-only co-ownership rule non-decorative in wave 22
(`6aa0feb`) and is the pattern being reused on purpose.

Gated at `c8bbed7`: `go test ./... -count=1` exit 0 (12 packages), `make -s lint` exit 0 (0 issues,
and `lint` now runs `doc-copies-check` alongside `openapi-check`), `make render-check` exit 0,
`make e2e E2E_PORT=8184` exit 0 **twice**, 53 passed both times. All four branches merged and deleted
with their tips recorded in [merged-branches.md](merged-branches.md). The register now holds 40
findings — 26 closed, 11 open, and 3 in the non-open/non-closed state (F20 and F36 *Recorded, not
defective*, and F38 likewise). Wave 22's row said 30 findings, 15 open and 15 closed; the four
wave-23 packages closed five entries, corrected one, and opened twelve, which is how the total moved
from 30 to 40.

## Wave 24 packages

| Pkg | Owns | Model |
|---|---|---|
| [WP69 — F44 and F45, the copy gate's missing coverage direction](wave24-doc-copies-coverage.md) | `docs/deployment.md`, `scripts/check-doc-copies.py`, `docs/FOLLOW-UPS.md` | deep-coder |
| [WP70 — two stale docblocks and the e2e leg that grades less than it thinks](wave24-e2e-parity.md) | `internal/api/sessions.go`, `internal/api/ws.go`, `e2e/fake-kube-api.mjs`, `e2e/journeys/05-logs.spec.ts` | deep-coder |

**Two packages, not three, and the reason is the register's own shape.** Wave 23 closed five entries and
left eleven open. Of those eleven, three are terminal (F3's TOML grammar — closed by never adding a
parser; F26 and F27 — this session's own process findings), one explicitly wants its own wave (F31's
`prometheus.cache` schema split, a published-contract change larger than any drift package), and one is
not delegatable at all (M3's browser half — a callback arriving with a real code needs a browser holding
a freeidp session, which no agent can produce). That leaves five actionable findings across four files,
and pairing them by *gate* rather than by *feature* collapses three plausible packages into two: F34 and
F35 are one-sentence docblock fixes whose package would otherwise run the full Go gate to ship eight
lines of prose, so they ride with the e2e work that has to run that gate anyway.

**Step 0 found one stale citation and one unregistered defect.** `docs/FOLLOW-UPS.md` cites
`internal/api/sessions.go:1388` for F34's quoted sentence; the sentence is at `:1394-1400`. The citation
was *correct* when written — at `f65a1da` it sits on line 1388 — and WP66's `driftReport` extraction
added eleven lines above it. That is the register's own F40 defect class (a citation that was right and
went stale) rather than a new instance of a wrong citation, and the brief carries `:1394` with the shift
noted. Separately, `e2e/journeys/05-logs.spec.ts:139-146` documents a parser divergence WP44 already
fixed — it says `wsParseLogLine`'s `text` still carries the `stdout ` token, where `ws.go:812` now
returns `Text: msg` from the same `parseLogLineParts` the REST arm uses — and that stale claim is the
stated reason the journey leaves the stream rows' content ungraded. It is registered nowhere; it is
**F48**, and closing it upgrades the journey's assertion rather than only correcting its comment.

**Finding numbers pre-allocated; no new sections.** WP69 → F46, F47. WP70 → F48 (pre-named by the
orchestrator), F49, F50. Every finding this wave produces belongs in an existing section (1–8), so
unlike waves 22 and 23 there is no section-number contention to pre-empt — both briefs forbid a new
section outright.

**`docs/FOLLOW-UPS.md` has exactly one owner this wave.** Wave 23 gave it four co-owners and one merge
conflicted, which is the cost the co-ownership rule exists to pay; this wave removes the contention
instead. WP69 owns the register. WP70's closure wording and its F48 entry text go in its report and the
orchestrator applies them at merge — the same report-only pattern that made the rule non-decorative in
wave 22 (`6aa0feb`) and that wave 23 reused for WP66's `api.md` paragraph.

**Ports: one pair.** Only WP70 runs `make e2e`, because only WP70 changes bytes the served suite reads;
WP69 is a doc and a checking script. WP70 is allocated `E2E_PORT=8186`, which since WP50 also claims
8187. `web/src` has no owner this wave, so `make web` and `make dist-check` run nowhere and `npm ci` is
forbidden in both worktrees.

**Gated at `f2edebe`.** WP69 merged at `d328299` (branch tip `3229757`) and WP70 at `634ebfb` (tip
`b4fef51`); the register text WP70 could not commit itself went in at `f2edebe`. Both merges were
scope-checked against their own merge-base before merging — WP70's `main..branch` diff lists eight
files, four of them WP69's, purely because main had moved past its base, and the diff against
`6fbc198` is the four files it owns.

| Gate | WP69 (branch, then merged) | WP70 (branch, then merged) |
|---|---|---|
| `make -s lint` | 0 | 0 |
| `go test ./... -count=1` | 0, 12 packages | 0, 12 packages |
| `make render-check` | 0 | n/a (no bundle change) |
| `make e2e E2E_PORT=8186` | n/a | 53 passed ×3 on the branch, ×2 on merged main |
| `cd web && npm test` | n/a | 291 passed / 38 files, identical to the baseline captured first |

My two mutations were again not the authors'. For WP69 I neutered `equal_values`
(`bad = [value … if not equal_values(…)]` → `bad = []`) where the author had dropped the whole
`expect=` capture, which also removes the key-existence check and so proves more than the package
claims; the gate went green with `v0.1.0` still injected, isolating the value comparison as the
load-bearing half. For WP70 I mutated the `readRows` selector (`.ts` → `.msg`) where the author had
mutated `wsParseLogLine`'s `Text` field and the fixture's prefixing rule — neither of the two
prescribed mutations reaches the F18 `ts` attestation, because changing the parser's `Text` leaves the
stream arm's `ts` alone and changing the fixture's prefix leaves the tail's `ts` alone. It failed
naming the defect. A second Go-side mutation, `Stream: stream` → `Stream: ""` in the parseable branch,
failed to *build* (`declared and not used: stream`) — counted as a broken build, not a test result, and
replaced by the pre-F18 regression (`Stream: "stdout"` in the fallback), which fails
`TestLogLineParsersAgreeOnOneLine` on all four unparseable cases.

WP69's mutation B is recorded as not differentially provable, and the reason is in its merge message:
attribution pins every block contributing to `covered`, so `covered ⊆ manifest pairs` and each kind
lives in exactly one file, which makes the kind-only and full-pair comparisons agree on every reachable
injection here. The brief asked for a mutation the tree cannot isolate; the package said so rather than
manufacturing a pass.

## Wave 25 packages

| Pkg | Owns | Model |
|---|---|---|
| [WP71 — F51: the OIDC token exchange discards the error body](wave25-auth-error-body.md) | `internal/auth/oidc.go`, `internal/auth/oidc_test.go`, `docs/api.md` | deep-coder |
| [WP72 — F49 and F50: `LogRow` renders a `stream` it never shows](wave25-logrow-stream.md) | `web/src/components/LogRow.tsx`, `web/src/components/LogRow.test.tsx`, `web/src/api/types.ts`, `web/dist/**`, `e2e/journeys/05-logs.spec.ts` | deep-coder |
| [WP73 — F31: splitting `prometheus.cache` into two TTLs is the published-contract change wave 22 deferred](wave25-config-schema-split.md) | `cmd/cmxweb/config.go`, `cmd/cmxweb/config_test.go`, `internal/collector/prometheus.go`, `deploy/templates/10-config.yaml.tmpl`, `deploy/plain-yaml/10-config.yaml`, `docs/deployment.md`, `docs/data-flow.md` | deep-coder |

**Three packages, not four, and the fourth is deferred on purpose.** Wave 24 closed four entries (F34,
F35, F39, F48) and left nine open. Of those nine, three are terminal (F3's TOML grammar, closed by never
adding a parser; F26 and F27, this session's own process findings), one is not delegatable (M3's browser
half — a callback arriving with a real code needs a browser holding a freeidp session), and the
remaining actionable set is F51, F37, F49+F50, and F31 — four packages. **F37 is deferred to wave 26.**
It is a real cost (`ws.go:1054-1056` states it plainly: every snapshot and every 2 s poll re-runs the
secret comparison for every pod, one Secret read per secret reference, multiplied by connections) but
fixing it needs a design decision the brief cannot make for the agent — *where does the fingerprint
cache live* — and a package whose main output is an argument produces a branch the orchestrator has to
re-litigate. The skill's ceiling is the orchestrator's verification throughput, not the agent count, and
three verified merges beat four argued ones.

**Step 0 findings, all four verified against `94dd8ec` rather than carried forward.**

1. **F51's own register text cites `oidc.go:456-457` and the citation is right** — the token exchange
   returns `fmt.Errorf("auth: oidc: token exchange: unexpected status %d", …)` and drops the body. The
   finding that *isn't* right is the register's implication that §1.3 already covers it: `unauthenticated`
   at 401 exists at `docs/api.md:57`, so no new row is needed, and the brief says so rather than
   inventing one.
2. **WP72's premise corrects WP70's report.** WP70's report said `grep -n stream web/src/components/LogRow.tsx`
   "hits only three prose lines"; the file has **two** occurrences (lines 2 and 4), both prose about
   transports. The brief carries the corrected count and tells the agent to verify it.
3. **WP73's site list gains a sixth row the register's own five-site list omits.**
   `cmd/cmxweb/config_test.go:235`'s `TestPrometheusCacheSetsBothTTLs` is WP64's F1 test — the test that
   pins *one key, both TTLs* — and the split's whole point is that they are no longer one value. The
   brief forbids deleting it and requires the report to name which rows survive.
4. **`.github/workflows/ci.yml` is *not* a site.** It has `cache:` hits at lines 151 and 204, but they
   are `actions/setup-node` cache settings, not the prometheus key — so ci.yml is unaffected and WP73
   does not own it. That would have been a false ownership claim if the register's list had been taken
   at face value.

**Finding numbers pre-allocated; no new sections.** WP71 → F52. WP72 → F53. WP73 → F54. All belong in
existing sections (the register's numbered sections are 1, 2, 4, 5, 6, 7, 8 — there is no section 3,
which the briefs' "sections 1–8" phrasing obscures; noted in wave 24's close-out rather than corrected,
since inventing a section 3 is a larger claim than the gap).

**`docs/FOLLOW-UPS.md` has no owner this wave — the orchestrator owns it.** Wave 23 gave it four
co-owners and one merge conflicted; wave 24 gave it one. With three packages this wave the pattern that
actually removed the contention is the report-only one: every brief puts its register text in the report
and the orchestrator applies it at merge. That is also why WP71 owns `docs/api.md` and WP72 does not —
`docs/api.md` is a seam this wave and it gets exactly one of the three.

**Ports: three pairs, one per package.** WP71 → `E2E_PORT=8186` (claims 8187), WP72 → 8188 (8189),
WP73 → 8190 (8191). `Makefile:311` derives the off-profile server's port as `E2E_PORT + 1`, so each
allocation claims two. All three run `make e2e`: WP71 changes a Go path the login journey exercises,
WP72 changes the bundle the served app renders from, WP73 changes the config the e2e binary loads — an
e2e green is the only proof a shipped config still parses. `web/src` and `web/dist` have exactly one
owner (WP72), so `make web` and `make dist-check` run in WP72's worktree only and `npm ci` is forbidden
in all three.

**Gated at `87e9013`.** WP73 merged at `c1c69d4` (tip `4221e99`), WP71 at `c0a264c` (tip `cb41bff`),
WP72 at `c800f81` (tip `b5242c3`), in that order, and the register went in at `87e9013` with all three
packages' report-only text — 47 entries, 37 Closed, 7 Open, 3 Recorded, re-derived from the headings and
reconciling with wave 24's 44 / 32 / 9 / 3. Each branch was scope-checked against its own merge-base
(`d237cb1`) before merging, so the diffs are the owned files and nothing else; the full gate was then run
once on the merged tree rather than three times on the branches. WP71's work arrived uncommitted and had
to be committed on its branch before it could be merged — see its merge message and the
[merged-branch record](merged-branches.md) for what that cost and what it proved.

## Wave 26 packages

Three packages, and the queue is the register's whole actionable remainder — which is worth stating
plainly, because four of the seven Open entries are not code and the distinction is the wave's step 0.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP74 — the drift fingerprint cache](wave26-drift-fingerprint-cache.md) | **F37** | `internal/api/sessions.go`, `internal/api/ws.go`, `internal/kube/cache.go` + their tests | `a6d24a5` |
| [WP75 — bounding the token exchange's success read](wave26-oidc-success-bound.md) | **F52** | `internal/auth/oidc.go`, `internal/auth/oidc_test.go` | `a6d24a5` |
| [WP76 — type-checking `e2e/**`](wave26-e2e-typecheck.md) | **F53** | `e2e/tsconfig.json`, `web/package.json`, `web/package-lock.json`, `Makefile`, `e2e/**` | `a6d24a5` |

**Four of the seven Open entries are terminal, and calling them packages would be the wave's main
error.** F3 (the TOML grammar) closes by never adding a parser; F26 and F27 are this session's own
process findings, whose text is the artefact; and **F40** — a process entry in the class of F27 — says
so in its own body: *"no file owes a fix, and the only repair is to the register's own habit."* A brief
written against F40 would have produced an agent editing prose to satisfy a rule about prose. That
leaves F52, F37 and F53, and those three are the wave.

**The three ownership sets are disjoint with no seam left over.** `internal/auth` (WP75), `internal/api`
+ `internal/kube` (WP74), and `web/` + `Makefile` + `e2e/` (WP76) share no path. `docs/FOLLOW-UPS.md`
stays orchestrator-owned, so all three briefs put their register text in their reports — the pattern
that removed wave 23's four-way register conflict and has held for two waves since. The `Makefile` goes
to WP76 alone, which is why WP75's brief tells it to run `make typecheck`/`make e2e` only as a signal
rather than as a deliverable: it may run them, it may not edit them.

**WP76's risk was measured rather than assumed, and the measurement is in the brief.** F53's fix widens
a type-check gate, and the obvious objection is that widening a gate ships whatever it newly grades.
Running `tsc --noEmit` over `e2e/**` at `a6d24a5` returns **46 errors in 8 of the 20 files**, of which
**42 are the missing `@types/node`** (`process`, `Buffer`, `__dirname`, `node:fs`/`crypto`/`os`/`path`)
and **four are real** — three `noUnusedLocals` and one unused type alias, in four named specs. Four
deletions is the whole pre-existing surface. The brief carries the table so the agent's own run either
confirms it or becomes the finding.

**WP75's brief refuses to hand the agent WP71's number.** F52's fix shape is precedent-bound
(`io.ReadAll(io.LimitReader(...))`, as `jwks.go:353` does), so the only real decision is the cap, and
copying `maxTokenErrorBodyBytes`'s 64 KiB — sized for a two-field error envelope — onto a success body
that carries two or three JWTs is how an unexamined number turns a group-heavy `id_token` into a login
failure. The brief forces a defended number and a test whose body is *valid JSON only if read whole*,
so the test cannot pass on code that forgot the cap.

**Ports: three pairs.** WP74 → `E2E_PORT=8192` (claims 8193), WP75 → 8194 (8195), WP76 → 8196 (8197);
`Makefile:311` derives the off-profile server's port as `E2E_PORT + 1`, so each allocation claims two.
All three run `make e2e`: WP74 changes the kube read the drift projection runs on, WP75 changes the
exchange the login journey drives, WP76 edits five spec files and must show the suite still reports
**53 tests across 15 legs**.

**F37's brief is the one that argues with the register.** The register offers two fixes and the brief
demonstrates the first is unavailable — re-adding a Secrets informer needs a namespace-wide LIST, which
is the RBAC regression `00-rbac.yaml.tmpl:84-86` records as **F-11** — and then declines to pick the
second silently either, laying out three designs and recommending the one the register never named
(a fingerprint cache in `internal/kube`, serving five call sites instead of one). Full text in
[the brief](wave26-drift-fingerprint-cache.md).

**Gated at `f93acb5`.** WP76 merged at `75a0c17` (tip `abf73a9`), WP75 at `9bef042` (tip `1964473`),
WP74 at `f93acb5` (tip `6a40c72`), in that order, and the register went in with all three packages'
report-only text — **50 entries, 40 Closed, 7 Open, 3 Recorded**, re-derived from the headings and
reconciling with wave 25's 47 / 37 / 7 / 3: three closures (F37, F52, F53) and three filings (F55, F56,
F57), which is why the Open set is the same size as last wave's and a different seven. Each branch was
scope-checked against its own merge-base (`b0a564d`) before merging. The full gate was then run once on
the three-way merged tree rather than three times on the branches:

| Command | Result |
|---|---|
| `go build ./...`, `go vet ./...` | 0, 0 |
| `go test ./... -count=1` | 0 — 12 packages ok |
| `make -s lint`, `make typecheck`, `make dist-check` | 0, 0, 0 |
| `cd web && npx vitest run` | 0 — 293 passed / 38 files |
| `make e2e E2E_PORT=8090` | 0 — 53 passed (30.4s) |

**Three orchestrator mutations, each aimed at a property its author's mutation did not test.** WP76
required breaking an e2e spec (re-introducing the missing `await`), so the orchestrator broke the **web**
half instead — `const __mut: number = "s";` in `web/src/main.tsx`, TS2322, exit 2 — which is the only
mutation that tests the recipe's `;`→`&&` fix. WP75's two mutants *removed* the cap; the orchestrator
*narrowed* it (`1 << 20` → `1 << 19`), which only the pinned literals can catch, and both under-cap rows
failed naming `524288`. WP74's mutants gave counts of 3 (always-miss) and 0 (wrong name); dropping one
name from `watchedSecretNames` gave **2**, the predicted intermediate. All three were grep-confirmed
before the result was believed and reverted with a clean `git status` afterwards.

**Two things the wave found that are not in any diff.** WP74's headline premise contradicts a ruling the
register records as its own — see [F55](../FOLLOW-UPS.md), which is the register's RBAC reasoning rather
than a code site, verified against the apiserver source and the live cluster before it was accepted. And
WP74 found that the fake clientset's `ObjectTracker` ignores `ListOptions.FieldSelector`, so all three
informers' stores hold every seeded Secret: the literal "key the map on the constant" mutation made every
read return *correct* data and only the count died. The mutation was reshaped to produce six named
wrong-fingerprint failures, and the finding generalises — **any future watch-based test must count wire
actions, never trust the fake to filter.**

## Wave 27 packages

Two packages, and the wave's step 0 was a branch sweep rather than a plan read: the register's
actionable remainder was one entry, and the second package came from the e2e framework's own
roadmap. That is the honest size — a wave of two because there were two things, not two because the
ceiling said two.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP77 — the ES256 signature encoding](wave27-es256-encoding.md) | **F58** | `internal/auth/jwks.go`, `internal/auth/jwks_test.go` (+ `pen/2026-12-20-cmux-manager-web/proofs/f01_test.go`, see F60) | `f69c384` |
| [WP78 — the e2e OIDC login leg](wave27-e2e-oidc-leg.md) | **F61** | `e2e/journeys/16-oidc-login.spec.ts`, `e2e/playwright.config.ts`, `e2e/lib/session.ts`, `Makefile` | `f69c384` |

**WP77 is the wave's real finding and it was filed before it was fixed.** F58 said the ES256 verifier
checked the DER encoding RFC 7518 §4.1.4 forbids, so every token a conformant issuer signed was
rejected and `/login/callback` answered 500 for every OIDC login — while `go test ./...` and `make e2e`
were both green, because the app's only ES256 peers had been itself and a fixture suite minting the
same wrong form. The fix is strict with no fallback (`ecdsa.Verify(ecKey, sum[:], r, s)` on exactly
2 × 32 bytes), the docblock now cites §4.1.4 and says out loud that §3.4 — the citation it carried — is
the RSA section, and `ecSigner` mints the raw form while `ecSignerASN1` survives beside it so the table
can carry a DER row that pins the rejection instead of inheriting it. The captured live id_token became
a fixture (`realFreeIDPToken`, byte-identical to the token F58's measurement came from), which is what
let WP80 be written against a real token instead of an invented one three days later.

**Three mutants on WP77, not two, and the third is the orchestrator's.** The author's `VerifyASN1`
revert and an `r`/`s` swap each kill the raw-form rows; softening the length check from `!= 64` to
`< 64` kills the DER row with its wrong-length message. The fix guards two properties and each died
twice independently, which is the shape the skill asks for — one mutant per property is the minimum and
two properties is what made the third mutant necessary rather than decorative.

**WP77's owned-file list was wrong and the wave filed its own defect for it.** The fix had to touch a
third file — `pen/2026-12-20-cmux-manager-web/proofs/f01_test.go` carries its own `ecSigner`, also
minting `ecdsa.SignASN1` — so the first gate run went red in the proofs package before the omission was
noticed. [F60](../FOLLOW-UPS.md) is the entry and the general form is what it is for: *a hacker-man
proof file is a fixture site for the defect it proves*, so a package fixing an F-01-family defect has to
own the proof as well.

**WP78's leg had to stop driving the login by clicking, and the reason became F61.** A real Chromium
aborts the cross-origin final commit of a sign-in `POST` with `net::ERR_ABORTED` on the deferred
form-action check; the bisect is in the entry (relative same-origin → commits, absolute same-origin →
commits, absolute cross-origin → aborts), it reproduced on a byte-faithful node mirror so it is not
Go-specific, and **curl never hits it** — which is why two sessions of hand-driven curl proofs of the
login chain held while every browser walk died. The leg now drives the issuer hop through the context's
`APIRequestContext` and commits the app's callback response as the document exactly once, because
`state` is single-use.

**The wave's verification is a two-part proof, and it is worth reading as one.** WP78's branch, on a
pre-WP77 base, ran **54 passed / 4 failed** — the four failures being the new leg, with the F58
signature rejection breaking the flow it exists to test, which the brief declared in advance as the
proof rather than hoping for it. Merged onto a main that carries WP77's fix, the same 58 tests run
**57 passed / 1 failed**. Four of the five new tests flipped from red to green without being edited,
which is the confirmation the brief promised, and the fifth is the finding below.

**The remaining failure is the e2e framework's first real catch, and it is not a harness bug.**
`16-oidc-login.spec.ts:276` asserts `expect(me.username).toBe('cmxweb-e2e')` and receives `undefined`:
`OIDCRP.Subject` sets `Username: c.Email`, `dto.User.Username` is `omitempty` so an empty email drops
the key entirely, and freeidp sends no `email` claim for this user — the captured fixture carries
`preferred_username` and never had one to read. Every OIDC login this app completed had an empty
username, and the SPA renders `??` and an em-dash where a name belongs. The Go suite could not see it
(the unit tests mint their own claims and always populate `email`) and neither could the local-profile
legs (they never touch the OIDC mapping). Filed as [F63](../FOLLOW-UPS.md), fixed by WP80.

**The orchestrator's own work this wave was the documentation the two merges invalidated.**
`450dade` closed M3 in `docs/plan.md` and annotated two stale lines in `docs/deploy-log.md` §9 with
dated corrections (the LB IP default is `10.10.111.144` at `Makefile:86`, not the `.143` the item named;
the registry volume is 261 GB at 46%, so `Err:28` no longer holds). `5a04293` fixed the registry
`Accept`-header gap in `docs/deployment.md` §9.4 — four probes on a healthy tag had 404'd because
kaniko pushes an OCI *manifest* and this registry will not negotiate a wildcard, not even `*/*`.
`eabd9fb` added the two status lines F59 and F60 shipped without, which is the entry the register's own
counting rule exists to prevent, and re-deriving the file from its headings is what turned up that
`f69c384`'s commit message claimed 9 Open where the file derived 7.

Gated at `d5cf32b`: `go build ./...` and `go vet ./...` exit 0, `go test ./... -count=1` exit 0 (12
packages), `make -s lint` exit 0, `make typecheck` exit 0, `make e2e E2E_PORT=8090` **57 passed / 1
failed** — the one failure being F63, named as such rather than smoothed over. Both branches deleted
with their tips recorded.

## Wave 28 packages

One package. The register had one actionable entry left after wave 27 and the wave was sized to it.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP79 — the token exchange's truncated body](wave28-oidc-read-error-shape.md) | **F56** | `internal/auth/oidc.go`, `internal/auth/oidc_test.go` | `dba6644` |

**The brief's whole job was to force a decision the register had already framed.** F56's complaint is
not the behaviour — a body past the cap is not an answer, and `oidc.go:508-513`'s docblock says so — it
is that a 3 MiB response from a peer that lied about its size and a 200 whose connection died at 600 KiB
both produce `decode: unexpected end of JSON input`, and those two want different runbooks. The brief
forces the helper-signature choice (`([]byte, error)`, keeping `[]byte` plus a sentinel, or widening the
message only, which the entry rejects and the brief requires an argument about rather than an
inheritance), forces the at-cap-*with*-error case to be owned instead of left to whichever branch
happens to reach it, and requires six test rows — parse / cap / wire for each of the two call sites —
where the two truncation rows must produce **different** messages for the same input bytes.

**The orchestrator's mutant was on the shared helper; the author's was on one call site.** WP79's
mutation broke a call-site branch, so re-running it would have re-collected the same evidence. Narrowing
the helper instead — returning the cap-truncated bytes without the error in the at-cap-with-error case —
is the mutation that tests the *discrimination* the brief asked for. Both wire rows died, both cap rows
and all three BodyCap rows survived, exactly as predicted, and the mutation was grep-confirmed before
the result was believed.

**Closing F56 filed F62, which is the register's habit working rather than its exception.** The new
entry is the general form of what WP79 fixed: `encoding/json` decodes a struct member by member and
stops at the first error, so members decoded *before* a truncation stay populated — a §5.2 body cut
after the `error` member leaves `ter.Error == "invalid_grant"` intact and the rejection reports a code
with no word about the cut. `tokenRejectedError`'s `_ = json.Unmarshal(...)` discards exactly the error
that would have said so.

Gated at `4416373` and re-gated at `07cb343`: `go build ./...` and `go vet ./...` exit 0, `go test
./... -count=1` exit 0 (12 packages), `make -s lint` exit 0. The register went to **54 headings, 54
statuses, 44 Closed / 7 Open / 3 Recorded** — the first count this session where the parts sum to the
total, which is the point of re-deriving rather than carrying forward. Branch deleted, tip `101ba82`
recorded.


## Wave 29 packages

Two packages, sized to the two entries wave 28 left, and disjoint by construction: one owns
`internal/auth/oidc.go` + its test, the other owns `e2e/playwright.config.ts` + one spec. Neither had
to wait on the other, and the ports were split (8130 / 8140) so neither e2e run contended.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP80 — the OIDC subject's username](wave29-oidc-username-mapping.md) | **F63** | `internal/auth/oidc.go`, `internal/auth/oidc_test.go` | `0d18576` |
| [WP81 — the trace's secret half](wave29-e2e-trace-secret.md) | **F61** (secret half) | `e2e/playwright.config.ts`, `e2e/journeys/16-oidc-login.spec.ts` | `adec2e3` |

**WP80's brief forced a precedence the register had written down wrong, and the agent caught the
contradiction rather than implementing past it.** F63's body prescribed `email` → `preferred_username`
→ `sub`, which is the *bug's own order restated as the fix* — the entry had been written from the
mapping that caused the defect. The brief ruled the other way (`preferred_username` → `email` → `sub`,
per OIDC Core §5.1, where `preferred_username` is "Username or preferred identifier for the End-User"
and `email` is an address) and required the wrong sentence be corrected in place rather than patched
around. WP80 named the conflict in its report and noted the register is orchestrator-owned, so the
correction landed with the closure instead of being lost in the diff. The consistency argument that
settled it: `local.go:213` sets `Username: user.Username` and keeps `Email` separate, and `token.go:36`
sets `Username: t.Owner` — `Subject.Username` means the account's name in every other credential kind,
so the OIDC branch was the only one putting an address there.

**The acceptance criterion was the e2e suite, and it went green for the first time in the repo's
history.** WP80 ran `make e2e E2E_PORT=8130` at **58 passed** against a documented 57-passed baseline
on the same tree where `16-oidc-login.spec.ts:268` was the only failure. Merged main was re-gated the
same way at `88a562b`: `go build`/`go vet` exit 0, `go test ./... -count=1` exit 0 across 12 packages,
`make -s lint` exit 0, `make typecheck` exit 0, `make render-check` ok, `make e2e E2E_PORT=8150` →
**58 passed (30.4s)**.

**Two mutants, and the second is the one the author listed as untested.** WP80's own mutant removed the
`email` leg and killed exactly the two rows whose answer is an email. The orchestrator's removed the
`sub` leg — `c.Subject` → `""` on the candidate list, grep-confirmed before the result was believed —
killing exactly `sub_alone` and `both_human-facing_claims_blank` with six survivors, as predicted.
WP81's verification is an A/B rather than a mutation, because a config setting has no branch to break:
the same forced-red OIDC run (a wrong password via `E2E_OIDC_PASSWORD_FILE`) was driven once with the
project's trace `'off'` and once with `'retain-on-failure'`, giving **0 occurrences across 0 trace.zips**
and **12 occurrences across 4 trace.zips** with everything else on the branch identical. That is the
evidence the brief only asserted — that dropping the `.fill()` alone was half a fix — and it is why
F65 exists.

**WP81 argued its way out of the brief's preferred option by measuring it.** The brief preferred
option 3 (drop the fill *and* scope the trace) over option 1 (`trace: 'off'`) *if achievable in the
installed version*. It implemented 3 first, ran it, and counted: `{ mode: 'retain-on-failure',
snapshots: false }` collapses nine plaintext copies to one — the `page.request.post` call-entry, written
by `Tracing.onBeforeCall`, which no key in the object form gates. One copy is the same leak as nine, so
3 is not achievable in 1.66.1 and the setting tightened to the string. The escalation path was written
into the config comment *before* the run and the comment now records it. The cost is stated in the
comment rather than buried: the leg that produced F58 and F63 now writes no trace.zip on failure.

**Both packages filed findings the briefs did not ask for, and both were good ones.** F64 (WP80): the
fixture user's `preferred_username` and `sub` are the same string, so the e2e leg grades "non-empty" and
cannot tell the three claims apart — a `Subject()` returning `c.Subject` would have passed 58/58. F65
(WP81): `trace: 'off'` is now load-bearing and *quietly revertible*, the trace.zip entry split (0-trace
= API context, 1-trace = page) is undocumented, the bare root-level `npx playwright test --list` reports
`Total: 0 tests` because the root and `web/` copies of `@playwright/test` double-load, and a fresh
worktree needs `cd web && npm ci` before `make e2e` because the tracked `e2e/node_modules` symlink
dangles. Both went to the register; neither was edited into the packages' own diffs.

Branches deleted with tips `f420d80` and `ea065f1` recorded. The register stands at **58 headings, 58
statuses, 45 Closed / 9 Open / 4 Recorded**.

## Wave 30 packages

One package. Wave 28 and 29 between them left exactly one entry that was live code work — F62 — and the
rest of the Open set was blocked (F64 needs a second fixture user on a shared issuer), deferred (F61's
CSP quoting source), or declined scope (F3). A single-package wave is the honest size when the
disjoint-leaf count is one; there was no second package to run beside it without creating a seam.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP82 — the truncated §5.2 envelope](wave30-token-reject-truncation.md) | **F62** (and filed **F66**, **F67**) | `internal/auth/oidc.go`, `internal/auth/oidc_test.go` | `2e4625c` |

**The brief forced a three-way decision F62 left open, and the agent took the third door and argued the
other two shut.** The brief's options were: let the truncation note replace the code, keep the code and
append the note, or name something narrower. WP82 took the narrower rule — claim the code only when the
`error` member itself completed, claim the description only when it completed, and let the note ride the
claim as a parenthetical — and rejected option A because the walk knows from the bytes that the member
arrived, so A discards information the body legitimately delivered and collapses the two cut shapes
exactly where they differ. Unconditional B was rejected because a body that *did* decode would wear a
note it had not earned.

**The more useful half of the report was a finding the brief never asked for.** F62's premise — that
`encoding/json` leaves members before a truncation populated — describes pre-1.26 behaviour. go.mod's
floor `go 1.26.0` runs `checkValid` before it fills, so a cut body leaves the struct entirely zero and
the silent claim F62 predicted could never have fired on any toolchain this repo can build with. WP82
verified this across all three cached toolchains plus `/opt/go` by md5 rather than by assertion, and the
orchestrator re-checked the `decode.go:107` line, the `go.mod:3` floor, the `Dockerfile:22` pin and the
four-way md5 agreement independently before filing it as **F66** (Recorded). The fix was still required:
the rows fail without it on go1.26 *by restoring* the partial fill by hand, not because the old code
emitted a claim.

**Two mutants, deliberately different.** The author neutered the salvage (`return "", ""` at the top of
`salvagedErrorEnvelope`) and reported rows h/j/k dying. The orchestrator instead flipped the claim-note
gate (`decodeErr != nil` → `decodeErr == nil`), grep-confirmed it at `:627`, and got the same three rows
— plus the anti-collapse check at `oidc_test.go:1362` firing twice with *"F56's collapse is back"*, which
the report had not claimed. Two independent mutants dying the same way is corroboration; the extra
anti-collapse failure is the reason to prefer a mutant that touches the assertion's logic over one that
only touches the value it returns.

**The orchestrator found a defect in the merged code and filed it as F67 rather than fixing it under the
author.** The new walk's docblock claims nested members are skipped by a depth count; in fact a nested
object holding a non-string value ends the walk early, so
`{"meta":{"b":1},"error":"invalid_grant",…` salvages nothing while the string-valued and array nestings
both recover the code. Confirmed by running the helper over four bodies in a throwaway test file, then
deleting it. Narrow (RFC 6749 §5.2 bodies have two members) and left Open rather than patched, because
editing a package's file after its author's commit but before the merge produces a merge neither of you
understand.

Gate on merged `c36bb79`: `go test ./...` exit 0 (14 packages), `make -s lint` `0 issues.`,
`make render-check` ok, `make e2e E2E_PORT=8170` **58 passed (32.2s)**.


## Wave 31 packages

One package, and the last one the Open set offered as code work.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP83 — the salvage walk's early return](wave31-salvage-nested-walk.md) | **F67** | `internal/auth/oidc.go`, `internal/auth/oidc_test.go` | `ccf9c7f` |

**The finding being closed was the orchestrator's own, filed the wave before against code it had just
merged — and the agent widened it.** F67 named *a number inside `meta`*; WP83 established the class is
**any non-string inside any nested value** (booleans, nulls, and a two-element numeric array, since one
number flips `wantKey` back and a second does not), so the closure carries seven dead rows where the entry
described one. The brief had pre-emptively ruled out the two symptomatic fixes — special-casing "number in
key position", and widening `isOAuthErrorCode` (F62's contract) — and the branch took neither, making the
invariant structural instead: `if depth > 1 { continue }`, `wantKey = depth == 1`.

**Three mutants across two authors, and the third is the one that generalises.** The author ran the full
revert and the narrowed `depth > 2`, both killing six rows. The orchestrator over-broadened the skip to
`depth > 0`, killing 13 of 14 — only `a_body_that_was_never_an_object` survives, correctly, because it
expects an empty salvage. Together the three show the *threshold* is load-bearing, not merely the clause's
presence. The orchestrator also reproduced the report's pre-fix claim directly — branch test file against
base-commit code in a throwaway worktree, 6 FAIL / 8 PASS exactly as reported — instead of accepting it.

Gate on merged `8e6d0ee`: `go test ./...` exit 0 (14 packages), `make -s lint` `0 issues.`,
`make render-check` ok, `make e2e E2E_PORT=8190` **58 passed (32.2s)**.


## Wave 32 packages

One package. It came out of the tag push, not out of the register: cutting the five missing release
tags made `gh run list` readable enough to notice that CI had never been green on `main`.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP84 — CI's three red jobs](wave32-ci-red-jobs.md) | **F68** | `.github/workflows/ci.yml`, `.github/workflows/release.yml` | `7ff3211` |

**The brief's premises were checked before it was written and two of them were still wrong.** The
brief claimed `actionlint` sits in the repo's lint path (it does not — `grep -i actionlint Makefile` is
empty) and that a fresh worktree needs `npm ci` (it does not — `Makefile:246-251` documents the
`web/node_modules` symlink convention and skips the install under `-L`). Both were verified against the
tree once the agent reported them, and both are recorded in F68 rather than quietly absorbed: this is now
the fifth register entry whose whole content is a defect in a work-package file, alongside F26, F27, F40
and F55.

**The verification the report earned.** Branch tip matched the reported SHA exactly; the diff was the two
files the package owns and nothing else; the worktree was clean; and the branch's two CI runs
(`50985200884`, `50987077157`) were confirmed 7/7 green per job rather than accepted as "CI passed". The
merge commit's own run is the stronger proof for the `web` fix, because the commit-back step is gated
`if: github.ref == 'refs/heads/main'` and had therefore never executed on a branch run.

Gate on merged `b0496f1`: `go build ./...` and `go vet ./...` exit 0, `go test ./... -count=1` exit 0
(12 `ok`, 0 `FAIL`), `make -s lint` `0 issues.`, `make render-check` ok, `make e2e E2E_PORT=8196`
**58 passed**.


## Wave 33 packages

Two packages, disjoint by construction — one owned the Go manifests and the licence audit, the other
owned one workflow file. The wave came out of the now-readable CI rather than out of the register:
making `main` green on `main` (WP84) exposed the dependabot queue, and the dependabot queue exposed the
licence audit. Sized at two because the orchestrator's verification throughput, not the file
partition, was the ceiling.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP85 — the dependabot Go-deps bump and its audit](wave33-dependabot-queue.md) | **F70**, **F71**, **F72** | `go.mod`, `go.sum`, `docs/licenses/**` | `1a889f6` (actually `35d5b7f` — F72) |
| [WP86 — the `image` job's push](wave33-image-job-push.md) | **F69** | `.github/workflows/ci.yml` | `1a889f6` |

**WP86** shipped a registry-reachability probe in front of the main-push, so the push is skipped with a
loud job-summary line when `10.10.111.134:5000` does not answer instead of failing on a `dial tcp …
i/o timeout` from a GitHub-hosted runner that has never been able to reach it. Verified beyond the
report: exact tip SHA, single-file diff scope, clean worktree, PR #5's run green on all seven jobs, the
workflow-level `env:` that makes `$IMAGE_REPO` resolve in the new `run:` blocks, and the probe script's
output against four `IMAGE_REPO` shapes (down registry → `no`, live HTTP → `yes`, dead port → `no`,
port-less → `no`). PR #5's run exercises only the PR path, so the push half was proven by running the
extracted script directly rather than by trusting the green.

**WP85** landed PR #2's dependency set with its regenerated audit — `git diff de8c4b5 -- go.mod go.sum`
empty, so the bump ships exactly as dependabot wrote it — and its `lint` job going green is the direct
proof that the stale audit was PR #2's only failure. The merge had one conflict, in
`docs/licenses/web-dependencies.txt`: main had regenerated it for its current lockfile at 60 Go modules
and the branch for the same lockfile at 48, because `render_web_manifest(lock_path, go_module_count)`
cross-references the Go count in the file's header. The branch's copy is the one generated from the
merged inputs, and the resolution was proven with the generator itself —
`python3 -I scripts/gen-licenses.py --check` → `ok` on the merged tree, in both its 2-file and 3-file
modes. The branch also carried main's own `web/package-lock.json` byte-for-byte, which its brief
forbade but the merge required: PR #2's lockfile came from its wave-21 base and the only correct
resolution was main's.

**The merge exposed a finding the brief could not see.** PR #2 also moved the go directive
`1.26.0` → `1.27.0`, and four places in this repo name the Go version independently of `go.mod` —
`Makefile:42`, `Dockerfile:22`, `ci.yml:40`, `release.yml:97`. Merging the bump without them leaves
`main` red on the image job (`go.mod requires go >= 1.27.0 (running go 1.26.11; GOTOOLCHAIN=local)`)
and red on `make -s lint` (a golangci-lint built under go1.26 refuses a go.mod targeting 1.27.0). WP85
proved both halves and named them as not-its-files; the orchestrator moved all four to 1.27.0 in
`928a643`, which is **F71**. The proof is that `make -s lint` now prints `0 issues.` with no
`GO_VERSION=` override — WP85's own branch needed the override.

Gate on merged `928a643`: `go build ./...` and `go vet ./...` exit 0, `go test ./... -count=1` exit 0
(12 `ok`, 0 `FAIL`), `make -s lint` `0 issues.`, `make render-check` ok, `make e2e E2E_PORT=8199`
**58 passed** (53 `[chromium]` + 5 `[chromium-oidc]`). Pushed and verified against
`git ls-remote origin refs/heads/main` → `928a643`. Both branches deleted with their tips recorded
above; the `wp85-godeps` worktree removed.

## Wave 34 packages

Two packages again, both derived from closed findings rather than from new scope, and both chosen to sit
outside the release cut so the v0.1.5 work can proceed in parallel with them. The user asked for two
more lanes; two is what the disjoint set supports — `scripts/` and `release.yml` are the only remaining
files in this repo that nothing else is currently waiting on.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP87 — the licence generator's silent shrink](wave34-licenses-fail-loud.md) | none (closes F70's sub-defect) | `scripts/gen-licenses.py` | `928a643` |
| [WP88 — `release.yml`'s push and the release backfill](wave34-release-yml-push.md) | may create **F73** | `.github/workflows/release.yml` | `928a643` |

**WP87** is the half of F70 that is code rather than process, and it merged first — branch tip `330f113`, PR #8, merged `8efc58d`, gates green on the merged tree (`go test ./... -count=1` 12 packages ok, `make -s lint` `0 issues.` + `ok: docs/licenses matches the manifests (3 files)`, `make render-check` ok, `make e2e E2E_PORT=8199` **58 passed**). Its brief's Makefile citations were stale by one — `licenses:` is `:208` and `licenses-check:` is `:212`, not `:209`/`:211` — which it reported rather than working around, and the brief and F70's entry are corrected here. F70 stays **Open**: this closes the generator half, and the commit-back that closes the structural half still needs `ci.yml`.

**WP88** takes F69's named residue (c) — the `v0.1.0`–`v0.1.4` GitHub Release backfill — and the one
thing WP86 explicitly left out of scope: `release.yml` has the same unreachable-registry push that
`ci.yml` had, and the same fix cannot be ported unchanged because a release that goes green without
publishing is a different promise than a main push that does. The brief makes the agent argue that
difference instead of inheriting WP86's answer. It merged as `cda75ff` from PR #7 (branch tip `19fd7b2`,
`.github/workflows/release.yml` alone, +115 −8) and filed **F73**, which is now closed. Its position —
*a release may go green without publishing, provided the skip is disclosed* — differs from WP86's for the
reason the brief asked for: in `release.yml` the push is the first of three steps, so failing it also
suppresses the audit and the Release object. It also produced the one finding the orchestrator fixed by
hand rather than inheriting (`ci.yml:402` writes `value=` where its two readers want `reachable=`, fixed
in `11d0761`), and it corrected two premises of its own brief: the five older releases existed all along
as drafts, and a Release object needs the API rather than the runner. Its gates ran green on the merged
tree (`go build`/`go vet` ok, `make -s lint` exit 0 with `ok: docs/licenses matches the manifests (3
files)`, `make render-check` ok); the release path itself was proven separately by
`gh workflow run release.yml --ref wp88-release-push -f tag=v0.1.4` → run `51012239584`, `success`.


## Wave 35 packages

Two packages, and the partition is now the constraint rather than the budget: with `scripts/`,
`release.yml` and the docs all closed out in wave 34, the only two files/areas left that nothing else is
waiting on are `.github/workflows/ci.yml` and `e2e/**`. Both packages are derived from prior findings
rather than new scope.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP89 — the audit commit-back](wave35-ci-audit-commitback.md) | closes **F70** | `.github/workflows/ci.yml` | `d8a0b8e` |
| [WP90 — the e2e coverage audit](wave35-e2e-coverage-audit.md) | may create **F74** | `e2e/**` | `d8a0b8e` |

**WP89** is the half of F70 that WP87 explicitly left undone. WP87 made `--check` honest; it did not make
the audit *shippable*, which is what F70's title is actually about — a dependabot PR cannot commit its own
regenerated audit because nobody can push to dependabot's head branch. The package forces a position among
"commit back on `pull_request`", "commit back on `push` to `main`" (the `web/dist` precedent at
`ci.yml:173-180`), and "stop grading the audit on the PR path at all", and requires the argument against
the other two in the file, not just in the report.

It merged as `47d4d41` from PR #9 (branch tip `84513c5`, `.github/workflows/ci.yml` alone, +117 −8) and
**closes F70** — both halves now, with two named residues that are the edges the close leaves unglued
rather than the defect re-appearing. Its brief's two citations were stale (the base SHA and the
`ci.yml:173-180` range, now `:191-210`) and it reported both rather than working around them; the brief is
corrected alongside the merge.

**WP90** answers a question the repo has never answered and the user's instruction demands: which
components do the 16 journey specs actually assert on, out of the 65 `.tsx` files in `web/src`? It ships a
generated matrix (`e2e/lib/coverage.py` → `e2e/COVERAGE.md`), the tests that close the gaps it finds, and a
staleness check so the matrix cannot shrink silently — the same shape WP87 used for the licence artefacts.
It is scoped to `e2e/**` only: a component that is untestable because it exposes no accessible hook is
filed as F74, not patched under an audit.

It merged as `031d715` from PR #10 (head `ec0c47e`, four files under `e2e/`, +711 −1) and filed **F74**,
which stays Open because `web/**` was not its file: `Drawer` renders its scrim as a sibling of the panel
and the scrim's higher z-index stacks over the sheet, so the sheet's own ✕ Close button takes no clicks —
found by the suite's first-ever click on that button, which hung for 60 seconds. The matrix moved from 40
to 44 components asserted by e2e with the four vitest-only holdouts closed, and the Playwright count from
58 to 61 (53→56 `[chromium]`, 5 `[chromium-oidc]` unchanged). The brief's "12 pages under
`web/src/pages/`" was wrong — there are 11 — and the package said so rather than reconciling the number.
The Makefile wiring it asked for (`coverage-check` in the lint umbrella, the `.PHONY` list, and a
one-line target) was added by the orchestrator in `5f97e3d`, with the fail-not-warn argument inherited
from WP87 rather than re-litigated.

## Wave 36 packages

Two packages again, and again the partition is the constraint. With wave 35 closed, the only remaining
code work in the register is **F74** (the Drawer scrim) and **F70's residue (b)** (no test harness for
`EXPECTED_OUTPUTS`); F3 is declined scope, F64 needs a second freeidp fixture user, and F61's CSP
quoting-source question was deferred by WP78 as not separable from its origin-flip finding. The two
packages are disjoint by construction — one owns `web/src/components/Drawer.tsx` + `web/src/styles/app.css`
+ `09-audit.spec.ts` + `e2e/COVERAGE.md`, the other owns `scripts/**` + `Makefile` — and each gets its own
e2e port (8401 / 8402) so the shared live environment stays a non-contender.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP91 — the Drawer scrim](wave36-drawer-scrim.md) | closes **F74** | `web/src/components/Drawer.tsx`, `web/src/styles/app.css`, `web/src/components/Drawer.test.tsx`, `e2e/journeys/09-audit.spec.ts`, `e2e/COVERAGE.md` | `d476720` |
| [WP92 — the gen-licenses test harness](wave36-licenses-test-harness.md) | closes **F70's residue (b)** | `scripts/test_gen_licenses.py`, `scripts/gen-licenses.py`, `Makefile` | `d476720` |

**WP91** is the fix F74 names, and the brief carries the orchestrator's own re-derivation of the
diagnosis rather than only WP90's: `app.css:326/340/349` are z-index 40/41/50, and `app.css` ships a
`.scrim` at 40 that **no component in the repo uses** — a pairing built for `.drawer` at 41 that
`Drawer.tsx:43` bypassed by reaching for `.dialog-scrim` (50) instead. The brief makes the blast radius
explicit (`Drawer` is rendered only by `Audit.tsx`, and `13-confirm-dialog.spec.ts:188`'s
`.dialog-scrim` click is the *dialog's* and must not move), requires the deferred ✕-button assertion at
`09-audit.spec.ts:181` be restored rather than left as a comment, and requires the `e2e/COVERAGE.md`
regeneration ship in the same commit because `make coverage-check` — added in `5f97e3d` — grades the
matrix by diff.

It merged as `48c28e2` from PR #11 (head `0e75662`) and closed F74 with the one-class change plus the
argument against the brief's other option — collapsing `.scrim` and `.dialog-scrim` into one class with a
modifier — which fails because `.dialog-scrim` carries `place-items: center` *only* because ConfirmDialog
makes it the panel's parent. The Playwright count held at 61 (56 + 5) before and after, and
`e2e/COVERAGE.md` regenerated byte-identical: a class rename moves no matrix row, and the agent committed
the file anyway rather than claiming a regeneration it had nothing to change. Two things the brief got
wrong, both mine. It listed `web/**` as off-limits apart from three named files and never named
`web/dist/assets/index.js`, which is tracked and graded by diff on the PR path — so a `web/src` change that
omits the rebuilt bundle goes red on CI's `web` job; the agent shipped the rebuilt bundle and that job
passes on PR #11, which is the independent proof the bundle matches a fresh build. And it said the fix
might need `app.css`; it needed none, and the agent said so rather than editing the file to match the brief.
Verified with a second mutant, different from the author's: WP91 moved the z-index (stacking order), the
orchestrator stripped the scrim's `onClick` (the scrim as a live close path), and that killed exactly one
of 294 vitest tests with `expected "vi.fn()" to be called 1 times, but got 0 times`.

**WP92** is the half of F70 that WP89's closure text explicitly left named. WP87 proved
`EXPECTED_OUTPUTS` by hand with two mutants and then deleted the proofs, so the property that a missing
licence artefact is a failure rather than a shrink is now guarded by nothing reproducible. The package
writes the stdlib `unittest` suite that replaces them — four cases, including the mutation-proof one (the
expected set must not be derivable from the found set) and a byte-determinism proof that `gen-licenses.py`
has never had. Its hard constraint is that `docs/licenses/` is graded by diff downstream, so the brief
requires a byte-identity proof against `main` for any refactor of the generator.

It merged as `f9c5647` from PR #12 (head `e6bb13a`) and closes F70's residue (b). The refactor stayed
inside the constraint: `gen-licenses.py` gains one expression and a docstring line —
`GO_LICENSES = os.environ.get("CMX_GO_LICENSES") or shutil.which("go-licenses")` — and the byte-identity
proof was re-run here rather than trusted, because `--check` regenerates and compares against the
committed files, so `env -u GOROOT python3 scripts/gen-licenses.py --check` printing
`ok: docs/licenses matches the manifests (3 files)` *is* the proof that the seam generates main's bytes.
The branch also leaves `docs/licenses/` out of its diff entirely, which is the same claim from the other
side. Gates on the merged tree: `env -u GOROOT make -s lint` exits 0 with `0 issues.`,
`coverage-check: e2e/COVERAGE.md is current (44 components).`, and `Ran 4 tests … OK`; `make render-check`
exits 0; `make scripts-test` exits 0. `web/dist` was correctly not touched — the WP91 brief's one real gap
was forgetting the bundle is tracked, and this package owns no `web/src` file, so there was no bundle to
rebuild.

The mutation is deliberately not the author's. WP92's was `EXPECTED_OUTPUTS = tuple(files)` — the F70 bug
itself. The orchestrator's was `return 1` → `return 0` on the check-failure path, the *warn-instead-of-fail*
class, and it killed exactly the two check-mode cases with `AssertionError: 0 != 1` while the two write-mode
cases survived — correct discrimination, since the mutation sits in a path only `--check` walks. Three tree
contents in the harness were found by real failure and are load-bearing: `go.sum`, `web/embed.go` +
`web/dist` (`internal/api` imports the `web` package whose `go:embed` makes the tree unresolvable), and the
root `LICENSE` (go-licenses walks up to find it).

Wave 36 is closed with both packages merged. The register's Open set is now F3 (declined scope, open by
design), F64 (needs a second fixture user on the shared freeidp — external infra), and F61 (a deferred CSP
quoting-source question, deferred by WP78 as not separable from its origin-flip finding). Nothing else in
the register is code work, and the plan's M0–M6 are all closed.

## Wave 37 packages

One package, and it is the one the register keeps naming without owning.

| Package | Register | Owns | Base |
|---|---|---|---|
| [WP93 — the stale host `GOROOT`](wave37-goroot-makefile.md) | F66's class | `Makefile` | `6ee75a0` |

**WP93** is the fix three packages named and none of them could make. This shell exports
`GOROOT=/opt/go` (go1.26.8) while `GOTOOLCHAIN=auto` re-execs a pinned go1.27, and every recipe that
runs `go` inherits the mismatch through make's environment. WP87 turned the resulting silent
shrink into a loud FAIL, which fixed the *reporting* and left the *host* wrong — so a machine with a
stale profile variable now fails a gate it should pass. WP87 carried an `env -u GOROOT` footnote in
its merge, WP91 named it again, and WP92 wrote that the one-line fix sat outside its ownership at the
time it was written. It is now inside it: WP92 is merged and its branch deleted, so `Makefile` has no
in-flight owner and the orchestrator can hand the file over rather than edit under an agent.

The brief names both shapes — a single `unexport GOROOT` near the top versus `env -u GOROOT` prefixed
on all eight go-invoking recipes — and takes the first, because `unexport` covers variables that
arrived from the environment and therefore reaches the two Python recipes too, which inherit it and
pass it down to `go-licenses` in their own subprocesses. Its acceptance test is deliberately the
invocation nobody has been running: a bare `make -s lint` with no prefix, which is the case that
fails today, plus the same command under `env -u GOROOT` on base and branch to prove the healthy path
did not move.

It merged as `d070728` from PR #13 (head `7106893`) and closes [F75](../FOLLOW-UPS.md), with the
`env -u GOROOT` workaround F66's footnote prescribed now performed by the build itself. The diff is
`Makefile` alone, +25/−0 — one `unexport GOROOT` and its 24-line justification — and the brief's
preferred shape held: the alternative of prefixing all eight go-invoking recipes works and is what
everyone had been typing by hand, but it is eight places to maintain and eight for the next recipe to
forget. The agent probed the mechanism instead of inferring it from a green lint (`make -f probe.mk
probe` prints `GOROOT=[/opt/go]` to its recipe shell, `GOROOT=[]` with the `unexport` above it), which
is the evidence the brief asked for and not a restating of its own conclusion.

Two things worth carrying. The acceptance test was the invocation nobody had been running: base bare
`make -s lint` exits **2**, branch bare exits **0**, branch under `env -u GOROOT` exits **0**, and
`diff` of the branch's two logs is one line — the test-suite timing. A package that had merely
re-run the prefixed command would have reported green without proving anything, because the prefix is
what masked the defect for three waves. And the agent reported a second defect it found but correctly
did not fix — the `## licenses:` docblock claims the target "needs no toolchain", which the
`go-licenses` path contradicted first — filed as F76 rather than folded into a one-line diff.


## Wave 38 packages

No packages, and the reason is the carve-out F76's entry used rather than an oversight: with
nothing in flight there is no file ownership to violate, and a branch + PR + CI cycle is the wrong
instrument for a docs-only change. All three commits are orchestrator-direct.

| Commit | What |
|---|---|
| `ef3716a` | **Plan: expand to M7–M11.** The three post-M6 requirements (multi-tenancy with RBAC, persistent terminal sessions, the manager as proxy/broker with a state store) folded into `docs/plan.md` as §8.1 D1–D8, §9 rows M7–M11, and the new §10 "In flight" handoff, with §5's v2 rows 3.1/3.2/3.5/3.6/3.7 marked promoted. Content from two independent planning passes, both recorded — including the D3 disagreement and the correction to the architect's "nearly free" estimate on impersonation, which a probe showed needs the repo's first ClusterRole because `users` is cluster-scoped. |
| `a70205f` | **release v0.1.6.** Cut from `ef3716a` rather than rolling back to v0.1.5, which ships none of the wave-36/37 merges. Built by kaniko with `NODE=k8s-ctrl`, digest pinned, manifests rendered, `make -s lint` and `make render-check` both exit 0, tag pushed, live Deployment rolled and probed. The version bump and the digest are one commit on purpose — v0.1.4 shipped them separately and `doc-copies-check` caught the split, which is the gate doing its job at the cost of a follow-up commit. |
| `1d91ad2` | **F77 filed** in `FOLLOW-UPS.md`, `plan.md` §10 rewritten to mark v0.1.6 shipped, this section added, and the live `cmux-mockups-lb` Service committed as `deploy/mockups-lb.yaml` — closing the §10 row that had it applied-but-uncommitted. |
| `f9fca07` | **F78 and F79 filed**, both from reviewing WP94's F77 fix rather than from new code: `make lint` tests one of seven scripts, and `push-local` still prints no events for a *wrong* node. Also corrects F77's own census — the entry said the stale node value existed twice, the reviewer counted four, and `grep -rn um760-1` finds six files / nine occurrences once the entry's own quotation is excluded. The three counts differ because each was scoped to what its author thought the finding covered, which is the failure mode the file's own "a count nobody re-measures decays into a claim" rule names. |
| this commit | **WP94 merged** — `wp94-kaniko-node` at tip `2a29b20`, merged `7749d97`, closing F77. The branch carried the reviewer's three fix-then-ship edits: the whitespace-blind `[ -z "${NODE}" ]` guard, the unquoted `@NODE=$(NODE)` that word-splits under `SHELL := /bin/bash`, and a `2>/dev/null` that hid a real kubectl error behind a generic empty-value failure. Verified on the branch and again on the merged tree (`make -s lint` exit 0 both ways, `bash -n` clean, guard exercised in both states) rather than accepted on the report — which was itself worth reading, since the author corrected the brief's claim that `make push-local NODE=" "` was the hole: make strips trailing spaces from command-line assignments, so the whitespace route through make is an *env* override. |

## Wave 39 packages

Milestone M7 — the store becomes real. Spec: [`wave39-store.md`](wave39-store.md).

| Package | Branch | Owns | State |
|---|---|---|---|
| **WP95** | `wp95-store-manifest` | `deploy/templates/50-store.yaml.tmpl`, `deploy/plain-yaml/50-store.yaml`, the three `deploy/kustomize/*/kustomization.yaml`, `docs/deployment.md` §6.7 | **merged** — tip `0997bd1`, merged `19d8bf6` |
| **WP96** | `wp96-store-go` | `internal/store/` (`store.go`, `postgres.go`, `schema.go`, `memory.go`, `memory_test.go`, `postgres_test.go`), `go.mod`/`go.sum`, `docs/licenses/`, `internal/api/probes.go` | **merged** — tip `2cfee87`, merged `d0cd1a4` |
| **WP97** | `wp97-db-config` | `cmd/cmxweb/config.go`, `deploy/templates/10-config.yaml.tmpl`, `deploy/plain-yaml/10-config.yaml`, `docs/deployment.md` | **merged** — tip `b85e1bf`, merged `b968844` |
| **WP98** | `wp98-scripts-tests` | `Makefile`, new tests under `scripts/`, and the F78/F79 entries in `docs/FOLLOW-UPS.md` | **merged** — tip `f1da44b`, merged `67fbb35` |

WP96 was blocked on the architect rather than launched thin, and the design came back with more
than the three answers it was asked for. It resolved the naming conflict against `Sessions()` —
not on the §9-vs-§8.1 vote count but because "session" already means *machine* in this codebase,
so `Store.Sessions()` names the one repository D1 forbids — and it found six contradictions
beyond the three, the largest being that **the deployed binary cannot select a driver at all**:
`cmd/cmxweb/config.go:486` hardcodes `store.Config{Driver: store.DriverMemory}` and the parsed
config has no `db:` section, so the M7 row's "rollback is one config line" describes a key that
does not exist and M7 would have merged green while changing nothing in production. That fix is
its own package, WP97, because it needs `docs/deployment.md` — WP95's file this wave — and two
agents editing one doc that `check-doc-copies.py` grades whole is the wave-21 failure class.
Full text in the spec's `C1`–`C6`.

## Decision log

Things rejected or superseded from `docs/plan.md`, with the reason — so the reasoning outlives the
session that made it.

| Decision | Why |
|---|---|
| **M2 started before the M1 gate closed** | `plan.md:296`: "M1 is the gate. Nothing in M2+ should start before the architecture and the mockups are approved." Asked directly; the answer was *M1 artifacts + M2 scaffold*. Deliberate and recorded, with the M1 artifacts closed in the same session (`ux.md` at `2c631b4`). |
| **`make cover` left red at 5.2% against the 70% gate** | `ci.yml:128` applies M3's coverage gate to M2's tree. WP6's brief defines M2 as scaffold — "M3 is where handlers get real bodies" — and `internal/api` is the only package with a test file, so `kube`, `collector`, `auth`, `lease`, `store`, `logx` and `metrics` are uncovered by definition. Reaching 70% now means testing stub bodies M3 is about to rewrite. Deferred, not gamed. |
| **`make rules-check` not run** | Needs docker via the `PROMTOOL_IMAGE` fallback (`Makefile:275`); this box has no docker. An unrunnable gate, not a failing one — every other gate ran on the merged tree. |
| **`/api/v1/me` added as index row 39, no renumbering** | Inserting it in section order means renumbering 34 index rows *and* 48 `x-index-row:` back-pointers — an ~82-line diff whose only effect is ordering, which also strands every prose "row N" reference in `docs/`. `x-index-row` is a back-pointer, not an ordering constraint. |
| **`docs/mockups/attention-desktop.html` not created** | `ux.md:42` calls Needs attention a first-class screen, and `overview-desktop.html:207`'s `Open inbox →` links at the *mobile* mockup, so the screen has no desktop rendering. Adding a ninth mockup is a design call, not a mechanical fix — reported rather than invented. |
| **Nothing pushed** *(superseded — see the row below)* | No remote is configured. Committing was authorised; pushing was not. |
| **Pushing to `origin` authorised, and every commit since has been pushed** | The user named `https://github.com/syst-m/cmux-manager-web.git` as origin and authorised pushing, which supersedes the row above. Recorded rather than deleted because the earlier row is the reason the gate list looks the way it does: with no remote, gating a merge meant only the local tree, and that is how WP21 and WP23 each went green on a tree the other had already broken. Verified on each push since by comparing `git ls-remote origin refs/heads/main` against local `HEAD` rather than trusting the push's own exit code. |
| **WP21 and WP23 were each green and their merge was not** | `make e2e` on the merged `6b7e1a0` is **32 passed / 6 failed**, where WP23's own branch reported 38 and WP21 never ran it. The two reports were not in conflict — they described two different trees, and the merge was the first time they shared one. The verification gap was mine: I gated WP21 with build/vet/gofmt/lint/openapi/test/cover/tsc/npm-test but not `make e2e`, because `e2e/**` was WP23's in-flight file and touching it under a live agent is what the ownership rule forbids. **The lesson is that a package's gate list must include every gate its *merge* can break, not just the ones its own files implement** — `e2e/**` asserts on `internal/api` output, so an `internal/api` change owes an e2e run even when it doesn't edit a spec. Fixed by WP26 (`70b8ac9`), which took it from 32 to 38. |
| **WP26's brief was wrong about its own scope, and said so** | I wrote the brief claiming all six e2e failures traced to `podRuntime`. Five did. The sixth was WP21 dropping `,omitempty` from five DTO envelopes, which changed `nextCursor` from absent to `null` and broke `09-audit.spec.ts:41`'s `toBeUndefined()`. WP26 flagged it instead of implementing my version silently, and I confirmed it against git — `git show 140462a:internal/api/dto/dto.go` has `,omitempty` on lines 382/423/482/514/549 and not on 76/171; `main` has it on none of the seven, so exactly five envelopes changed, matching their account. The fix needed an edit to a file their own do-not-touch list named (`e2e/**`), which is the case the "say so rather than making it" instruction exists for. Granted, and recorded as an instructed deviation rather than a boundary violation. |
| **`docs/mockups/index.html`'s artifact tiles pointed one directory level too high** | All 33 refs read `../e2e/artifacts/…`; from `docs/mockups/` that resolves to `docs/e2e/artifacts/`, which has never existed. The real path is `../../e2e/artifacts/`. WP24 had read the 12 unresolvable refs as "files not landed yet" and marked them pending — they had landed, 32 PNGs across 16 routes × 2 viewports. My first audit of the same set reported 21 missing where WP24 reported 12, because my script didn't strip URL fragments and tested `config-desktop.html#agent-files` as a filename; WP24's number was exactly right and mine was wrong. Fixed in `20a980e`, which also brought the tile grid from 12 authored names to the real 32. |
| **`make render-check` could never pass with pure defaults** | Three `?=` defaults in the Makefile were wrong together, and fixing only the one WP25 named left it still red: `CMXW_IMAGE` carried a tag so the render came out `repo:v0.1.0@sha256:…` (valid syntax, but `scripts/render-manifests.py:14-17` documents `repo@sha256:…` when a digest is given, and that is what the golden holds), `CMXW_IMAGE_DIGEST` was empty, and `CMXW_LB_IP` said `.143` while the deployed service is on `.144`. Fixed in `e7fcc53`. The pre-existing failure was confirmed pre-existing by adding a throwaway worktree at `3783706` and running the check there rather than assuming my own commits caused it. |
| **M2 marked done, M3 marked in progress** | `plan.md`'s §9 table still read M2 "in progress — wave 1 … `web/` in flight" nine waves after wave 1 closed. Re-derived from the gates rather than from the row's own text: every M2 deliverable exists and every gate passes on `7d3a161`. M3's *deployed behind TLS* half is met by WP25 and its *read path* half is 29 of 50 routes, so it is marked in progress with the route count and the OIDC blocker stated, not rounded up. **M1 stays "Awaiting your approval"** — that cell is closable only by the user, and the WP24 options index is the mechanism for reviewing it. |
| **WP27 was green on every gate it owned and still broke `make e2e`** | The branch passed build/vet/gofmt/golangci-lint/go-test/proofs/cover/render-check and its report claimed `make e2e` at 38 passed. Main passed 38; the branch could not start the server at all. Three causes, each one a fix whose dependants sat on the do-not-touch list: F-05's error propagation exposed that `defaultConfig()` hardcoded a pod-only CA path as a global default (so every off-pod run inherited a file that cannot resolve); F-06's role default needed `admin-role` in `e2e/fixtures/kube.json`, which the brief forbade them to edit, so the fixture user authenticated read-only and 34 specs failed on one assertion; F-07's structural auditing made every login an audit event, invalidating `09-audit.spec.ts`'s empty-store premise. The brief *did* name `make e2e` in its DoD, and the reported number was the one claim I could not reproduce — which is the skill's point about reports being claims restated. The durable lesson is wider than the missing gate: **a fix that changes a default has to be chased to every file that reads that default, including the files the package is not allowed to touch**, and the merger's job is to re-run the list, not to read it. |
| **Branches deleted, tips recorded** | All five wave-9 branches were deleted after merging, with their tip SHAs and merge commits tabulated in [merged-branches.md](merged-branches.md). A branch whose content is demonstrably in `main` but which still reads as "ahead" is the thing the next reader mistakes for live work; the reflog keeps the SHA and the table keeps it findable. |
| **OIDC client registered `public` now, `confidential` next, and the order is the whole decision** | The freeidp session is registering `cmux-manager-web` as `client_type = 'public'` + `token_endpoint_auth_method = 'none'` on 2026-12-20, because that is what the code actually does today: `Exchange` (`internal/auth/oidc.go:301-308`) posts `client_id` in the form body and sends no secret, so the `client_secret_file` the manifest mounts is never read during the exchange. Our position is that the app is *confidential* — it is server-side, it can hold a secret, and the manifest already declares one — so the shipped behaviour is the bug. Registered public anyway, because it makes login work immediately and costs nothing to change. **No ordering avoids a window, and this row's first version got the ordering wrong.** I first wrote that freeidp's row must flip to `confidential` *before* the `Exchange` change ships, treating ship-first as the only breaking direction. The freeidp session corrected it, and `internal/oidc/endpoints.go:2591-2597` is the proof: a `none` client presenting a secret gets `ErrClientAuthFailed`, and the mirror at `:2640` rejects a `confidential` client presenting no secret. The two states that authenticate are (row `none`, sends nothing) and (row `confidential`, sends the secret) — so **both** orderings break and only the window's *length* is ours to set. The fix that shortens it permanently is to send the secret **iff one is configured**, which makes the app correct in both row states instead of correct-today; that is the shape we are building, and it is why the change is not a one-line `SetBasicAuth`. Also recorded because the original diagnosis was wrong for nine waves: `plan.md` blamed `invalid_client` on the `REPLACE-ME` secret when the real cause was that no such client had ever been registered. |
| **`client_secret_file` is dead config** | `cmd/cmxweb/config.go:95-96` declares `client_secret_file` and `client_secret_env`, `deploy/templates/10-config.yaml.tmpl` carries them, the Deployment mounts `/etc/cmxweb/auth/oidc-client-secret`, and **nothing consumes either key** — `grep -rn ClientSecret internal/auth/*.go` returns nothing, because `auth.OIDCConfig` has no such field. The manifest has been mounting a credential into a pod that never reads it. Found while answering the freeidp session's confidential-vs-public question, and it is the reason that question had to be settled before the freeidp row is written: the row's shape depends on whether we send a secret at all, and the code currently answers "no" while the manifest answers "yes". |
| **Audit rows on subject-less requests write a `via` the schema forbids** | Two reports, one root cause. WP31 found it from the spec side: `AuditActor.via` is `enum: [oidc, local, token]`, and `actorFrom` (`internal/api/leases.go:203-206`) returns `("", "")` whenever `auth.SubjectFrom(req)` is not ok — so a write on an open route produces `via: ""`, a value the declared enum has no member for. The e2e pass found the same defect from the Go side earlier and it was still open: login audit events carry `"actor": {}`, because the router-level `auditWrite` builds the row off the *request* while the subject of a login is only known from the login's *outcome*. The two are one bug — audit rows are written where the request is, and on these routes the subject isn't on the request yet. Fix direction for wave 12, not applied now because `leases.go` and `audit.go` are both WP28's this wave and editing under a running agent produces a merge neither of us understands: the handler that resolves a subject must hand it to the audit write rather than have the router re-derive it, and the enum needs a member for genuinely anonymous requests. Recorded here rather than only in WP31's report so it survives the wave. |
| **`/ws/*` is real in code and unreachable through the router, and the fix is not WP29's to make** | WP29 shipped the three §13 sockets and reported the route as unreachable through `Router`; the claim is correct and the mechanism is worth recording precisely, because my first pass at it was wrong. `instrumentRoute` (`internal/api/middleware.go:172`) wraps **every** registered route (`router.go:210` applies it unconditionally, not per-method) in `responseRecorder`, which embeds `http.ResponseWriter` and defines `WriteHeader`/`Write`/`Flush` — and embedding `http.ResponseWriter` does **not** supply `Hijack()`, because `Hijack` is a separate interface, not part of `ResponseWriter`. Gorilla v1.5.4 calls `http.NewResponseController(w).Hijack()` (`server.go:175`); the controller walks the chain via `Unwrap() http.ResponseWriter`, `responseRecorder` has none, so the walk ends at `http.ErrNotSupported` and the handler returns 500 `websocket: hijack: …`. (There is no `ErrUpgradeNotHijacker` in this gorilla version at all — that constant is from an older API and was the name I had been carrying.) The fix is one method, `func (rr *responseRecorder) Unwrap() http.ResponseWriter { return rr.ResponseWriter }`, which makes the controller see through the recorder to the real writer. It is **not** WP29's to add — `middleware.go` is WP28's file this wave, and patching it under a running agent is what the ownership rule forbids — so it queues as the first item of wave 12. The tests miss it because `ws_test.go`'s fixture invokes `router.handleWSExec` directly and never traverses the chain, which is the general shape worth remembering: **a handler-level test suite on a middleware-wrapped router proves the handler, not that the router can reach it.** |

## Wave 40 packages

Milestone M8 — tenancy: users, namespace grants, and the server-side scope. Spec:
[`wave40-tenancy.md`](wave40-tenancy.md).

| Package | Branch | Owns | State |
|---|---|---|---|
| **WP99** | `wp99-tenancy-core` | `internal/store/` (`store.go`, `memory.go`, `postgres.go`, `schema.go`, `memory_test.go`, `postgres_test.go`, `postgres_integration_test.go`), `internal/auth/` (`auth.go`, `auth_test.go`, `local.go`, `oidc.go`), `cmd/cmxweb/main.go` | **merged `5f4b98a`** (tip `8e4c427`) — the briefed tenancy core plus six of WP96's seven review findings (F80–F82, F84–F86), one commit each |
| **WP100** | `wp100-rbac-clusterrole` | `deploy/templates/00-rbac.yaml.tmpl`, `deploy/plain-yaml/00-rbac.yaml`, `docs/deployment.md` §6.2 | **merged `c85c409`** (tip `1f34a26`) |
| **WP101** | `wp101-api-tenancy` | `internal/api/` (`users.go`, `sessions.go`, `login.go`, `router.go`, `users_test.go`, `sessions_test.go`), `api/openapi.yaml`, `internal/api/dto/dto.go` + `spec_contract_test.go`, `docs/api.md` | **merged `3e7d67d`**, tip `5ec562c` — three commits: the surface, the `seedUser` test follow-up, the errcheck fix. See the wave file's Status row for what was measured |
| **WP102** | `wp102-web-tenancy` | `web/src/api/` (all four files), `web/src/state/app.ts`, `web/src/pages/Settings.tsx`, new `web/src/components/NamespaceGrantPanel.tsx` + its test, `web/src/test/fixtures.ts` | **merged `75228e1`**, tip `ce12e59` — 39 files / 298 tests, e2e 61; the header counts verified against their sources |
| **WP103** | `wp103-e2e-tenancy` | new `e2e/journeys/17-tenancy.spec.ts`, `e2e/lib/session.ts`, `e2e/lib/fixtures.ts`, `e2e/fixtures/kube.json`, `e2e/COVERAGE.md` | **merged `94b7885`**, tip `4ecc301` — caught F89 from the browser; 68 passed on the merged tree |

## Wave 41 packages

Milestones M9 (provisioning) and M10 (the persistent terminal engine), cut by layer rather than by
milestone. Spec: [`wave41-provisioning.md`](wave41-provisioning.md). Numbering pre-allocated
**WP104–WP108** — no id at or above 104 is in use, and agents must not assign numbers by counting.

| Package | Branch | Owns | State |
|---|---|---|---|
| **WP104** | `wp104-provision-core` | `internal/kube/` (`cache.go`, `write.go`, `informers.go`, `client.go`, `machine.go` + the four existing tests and `machine_test.go`), `cmd/cmxweb/config.go`, `deploy/templates/00-rbac.yaml.tmpl` + `30-deployment.yaml.tmpl`, `deploy/plain-yaml/00-rbac.yaml` + `30-deployment.yaml`, new `deploy/machine-templates/`, new `machinetemplates/embed.go`, `docs/deployment.md` | **ready** — launches in wave 41's message 1, off `main` once wave 40's WP101 merges (no file overlap with it, so it can branch earlier) — **merged `5949179`**, tip `925cb43`: 23 files, +2499/−284; the Dockerfile and the licenses-harness fix are the two justified out-of-list files |
| **WP105** | `wp105-exec-hub` | `internal/api/ws.go`, `internal/api/ws_test.go`, new `internal/api/exechub.go` + `exechub_test.go` | **merged `81cd845`**, tip `f2c09bf` — the hub: session-owned `pid`, the C4 argv, resume generalized from `wsLiveRegistry` |
| **WP106** | `wp106-provisioning-api` | `internal/api/provision.go`, `terminals.go`, `router.go`, `api/openapi.yaml`, `internal/api/dto/dto.go` + `spec_contract_test.go`, `docs/api.md`, `provision_test.go`, `terminals_test.go` | **merged `fc8bad0`**, tip `7b9fc84` — the merge settled the seam onto WP104's types and added `DestroyMachine` |
| **WP107** | `wp107-web-m9m10` | `web/src/api/` (all four), `web/src/test/fixtures.ts`, `web/src/state/app.ts`, new `web/src/pages/CreateMachine.tsx` + test, `Machines.tsx` + test, `MachineDetail.tsx` + test, `TerminalPage.tsx` + test, `web/src/components/Terminal.tsx` + test, `web/src/routes.ts` + test, `web/src/App.tsx` | **merged `e01dbce`**, tip `48932b9` — 40 files / 321 tests, e2e 68; its 4402 note produced **F97** |
| **WP108** | `wp108-e2e-provision-terminal` | new `e2e/journeys/18-provisioning.spec.ts` + `19-terminal-persistence.spec.ts`, `e2e/fake-kube-api.mjs`, `e2e/lib/session.ts`, `e2e/lib/fixtures.ts`, `e2e/fixtures/kube.json`, `e2e/server.sh`, `e2e/COVERAGE.md`, `e2e/README.md` | blocked on WP103 + WP107 |


The plan came from the planner and every one of its factual claims was re-checked
against the tree before the spec was written — eleven claims, eleven confirmed. The
one worth naming is C2: `namespace_grants` carries `UNIQUE (namespace, sub)` and no
other index, so its implicit index is namespace-leading and the query M8 makes on
**every authenticated request** (`WHERE sub = $1`) cannot use it. A plan that missed
that would add a per-request sequential scan to the Postgres driver and nobody would
notice until the table had rows in it.

Two structural notes. **`internal/auth/session.go` is owned by nobody this wave** —
`SessionStore.Issue` snapshots the `Subject`, so resolving grants at login would let a
revoked grant stay live until the session expires; grants resolve per request instead,
and the file that does the snapshotting deliberately takes no change. And **WP101
reverts only together with WP99**: removing `Users().Upsert` breaks WP101's compile, so
the rollback order is not the build order.
