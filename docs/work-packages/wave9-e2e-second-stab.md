# WP23 — `e2e/**`, `Makefile`, CI: the second iteration of the e2e framework

**Owner:** deep-coder (strong) · **Wave:** 9 · **Base:** `main` @ `140462a`

## What this is

WP12's framework (`282025f`) works — `make e2e` runs 34 Playwright tests across 10 journeys against
a real `bin/cmxweb` in 10.4s. That was the *first* stab, and its value was proving the harness: real
binary, fake kube API, committed lockfile verified byte-identical. This package is the **second
stab**: it fixes the framework's own known defects, closes the coverage gaps the matrix still lists
as open, and produces artifacts a human can review without running anything.

The standing bar this is measured against, from the brief that started the work: *"UI/UX testing —
to 100% of every UI component that is either user interactable OR presents data to the user —
everything should be tested and validated — in the way of a day-in-the-life of an average user."*
The first stab covered 10 journeys and 20 components. This one has to close the gap between that and
the stated bar, and say plainly where the bar cannot be met while routes still answer 501.

What is **not** here: no `web/src/**` component code (the suite tests it, does not edit it), no
`internal/**` (WP21's), no `docs/**` other than `docs/testing/matrix.md`.

## You own

- `e2e/**` — the whole framework: `playwright.config.ts`, `server.sh`, `fake-kube-api.mjs`,
  `fixtures/kube.json`, `lib/fixtures.ts`, `lib/session.ts`, `journeys/*.spec.ts`, `README.md`,
  and the `e2e/node_modules` symlink
- `Makefile` — the `e2e` target and the `cover` target's gate-scope question (Finding 6 below)
- `.github/workflows/ci.yml` — the missing Playwright job
- `web/package.json`, `web/package-lock.json` — the dependency seam
- `docs/licenses/web-dependencies.txt` — regenerated whenever `package-lock.json` changes
- `docs/testing/matrix.md` — re-derived, not carried forward
- `.gitignore` — only the `e2e/**` lines and whatever new artifact directory you add

## You do not touch

**Contested — another live package owns these right now:** `api/openapi.yaml`,
`scripts/check-openapi.py`, `internal/api/sessions.go`, `internal/api/sessions_test.go`,
`internal/metrics/registry.go`, `internal/metrics/registry_test.go`, `web/src/api/types.ts`
(**WP21**); `docs/mockups/**`, `docs/design.md`, `scripts/palette-check.sh`,
`scripts/palette-search.mjs`, `scripts/validate_palette.js` (**WP24**); `docs/observability.md`,
`docs/deployment.md`, `docs/api.md`, `docs/ux.md` (**WP22**); `deploy/**` (**WP25**).

**Also off-limits:** `web/src/**` other than what is listed (you test components, you do not edit
them), `web/dist/**`, `cmd/**`, every other `internal/**`, `go.mod`, `go.sum`, `api/**`,
`deploy/**`, `scripts/**`, `docs/**` other than `docs/testing/matrix.md`, root files other than
`.gitignore`.

**If you need a file that is not yours:** work around it and record it in `FOLLOW-UPS`. The one
exception worth naming: `docs/deployment.md` §4 documents your `e2e` target and the CI gap — if your
work changes what §4 says, put the corrected paragraph in your report's `DEVIATIONS` for the
orchestrator to fold in. Do not edit it.

## Counters you may claim

| Counter | Your range | Already taken |
|---|---|---|
| e2e journey numbers | `11`–`25` | `01`–`10` (read at `140462a`) |
| matrix gap IDs | `G12`–`G30` | `G1`–`G11` |
| work-package number | `WP23` | through `WP20` |
| openapi `x-index-row`, migrations, interpretations, enum members | none — confirmed | n/a |

## Scope — six named defects, then the coverage bar

**1 — `server.sh` leaks its children when the parent is killed.**
`e2e/server.sh` documents that it "kills children on every exit path", and it does — on *normal*
exit. Four processes from WP12's now-deleted worktree were still running ~1 day after the merge:
`bash -c … E2E_REUSE_BIN=1 bash …/e2e/server.sh`, the `server.sh` itself,
`node …/fake-kube-api.mjs`, and `…/bin/cmxweb serve --config /tmp/cmxweb-e2e.4z9nzx/config.yaml`.
An `EXIT` trap does not fire on `SIGTERM`/`SIGKILL`, so removing a worktree underneath a running
server orphans the whole tree. Fix it properly: trap `TERM` and `INT` as well as `EXIT`, kill the
process **group** rather than the recorded child PIDs, and say in your report which mechanism you
used and why `trap … EXIT` alone cannot be the answer. Then add a check the suite itself can run
that detects a leaked server from a previous run, so the next agent finds it in the log rather than
in `ps`.

**2 — the matrix is stale and must be re-derived, not carried forward.**
`docs/testing/matrix.md` is WP12's 33-row matrix (20 components + 11 pages + `App.tsx` +
`routes.ts`) with 11 gaps. **G5, G6, G7 and G8 were closed by the WP13/WP14 merges** and are still
listed open — their own fix text says so ("WP13/WP14's component tests"). Re-derive all 33 rows
against the suite as it now stands (39 files / 287 tests on `140462a`) and mark each row from what
the tests actually assert, not from what the matrix claims. For the 7 that remain (G1, G2, G3, G4,
G9, G10, G11) state per gap whether it is closeable now or blocked on M3's 501 stubs.

**3 — G10: the Attention page has no journey leg.**
The matrix's own words: the page "is reachable and its data is fully served, so it would pass" —
which is exactly the finding, since nothing navigates it. Add the leg. Journey numbers 11+ are
yours.

**4 — the framework produces no artifact a human can look at.**
34 tests assert DOM state and leave `e2e/test-results/` and `e2e/playwright-report/` gitignored, so
reviewing the app's appearance means running it. Add **screenshot capture** per page and commit the
images under a tracked directory (`e2e/artifacts/` or similar — your call, and update `.gitignore`
accordingly, keeping `test-results/` and `playwright-report/` ignored). This is what lets the user
review the as-built UI against the mockups in `docs/mockups/` without a browser. Cover both the
desktop and mobile viewports the design specifies, and say in your report which pages you captured
and at which widths.

**5 — `workers: 1`, one browser project, and no CI job.**
Three framework limits, each needing a decision rather than a tweak:
- `workers: 1` — 34 tests take 10.4s, so serial is not the bottleneck today. Decide whether the
  second stab parallelises, and if not, say why in the config comment so the next reader does not
  "fix" it and break the shared-server assumption.
- **Chromium only** — one project. Decide whether firefox/webkit belong in scope for an internal
  console and record the decision in `e2e/README.md` rather than leaving it implicit.
- **No CI job** — `ci.yml` has build/lint/test/web/manifests/image and no Playwright job, and
  `docs/deployment.md` §4 documents that gap in prose. Wire it: a runner needs
  `npx playwright install --with-deps` first (the browser's system libraries are not on a stock
  runner image) and that install is not pinned. Pin it, add the job, and confirm the job's steps
  match what `make e2e` actually does — a CI job that runs a different command than the local
  target is a second framework nobody trusts.

**6 — the `Makefile` `cover` target's comment and recipe disagree.**
Audit line 265: the comment says *"the 70% gate on internal/..."* but the recipe runs
`go test ./...`, which also measures `cmd/cmxweb`, `api` and `web`. So the coverage number this
project has been quoting is the `./...` number, not the promised one. Settle it: either scope the
recipe to `./internal/...` (matching the comment) or correct the comment to match the recipe, and
**report the coverage number both ways** so the project knows what it has actually been measuring.
This is a one-line change with a real consequence — pick one and put the reasoning in the commit
message, not in a comment.

**7 — the `e2e/node_modules` committed symlink.**
`e2e/node_modules` is a committed symlink (mode `120000`) → `../web/node_modules`, and `.gitignore`
line 21-23 explicitly notes it is tracked on purpose so the specs resolve `@playwright/test`.
Confirm it still resolves on a fresh clone (not just on this machine's existing tree), and document
in `e2e/README.md` what a contributor does when `web/node_modules` does not exist yet — the failure
mode today is `make e2e`'s preflight naming it, which is good, but the *fix* has to be written down.

**8 — the coverage bar, stated honestly.**
Enumerate every component in `web/src/components/**` and every page in `web/src/pages/**`, and for
each say which of the three states it is in: asserted by a component test, asserted by an e2e
journey, both, or neither. The matrix's 33 rows may be complete as of WP12 and the tree may have
grown since. Where a component's data comes from a route that still answers 501, **assert the 501
and its envelope** rather than skipping the check — a skipped test that reads as a passed test is
worse than no test, and M3's job is to turn those assertions green one route at a time.

## Rules that bind this package

- **Verify, don't assert** (rule 10): `cmd | tail` and `cmd; echo EXIT=$?` both hide failures.
  Report `make e2e`'s real output — pass count and duration, not just an exit code.
- **`web/dist/**` is committed** (rule 7): if you change `web/package.json` you must not change
  `web/dist/**` (devDependencies do not affect the build output) and you must regenerate
  `docs/licenses/web-dependencies.txt` via `make licenses` and report the diff. The npm manifest is
  not purely a function of `web/package-lock.json` — it also prints the Go module count into its
  header, so a partial regeneration is stale twice over.
- **Dependency policy:** you may add devDependencies to `web/package.json`. Every addition needs a
  version and a one-line why in `DEPS`, and `web/package-lock.json` must be committed alongside it.

## Tests

The suite is its own test, so the standard is: **`make e2e` green, and every new spec must fail
before the thing it covers existed.** For the G10 leg, capture the run that proves the Attention page
was previously untraversed. For the `server.sh` fix, the test is a `ps` comparison before and after a
killed run — a leak fix with no before-state is a claim.

## Definition of done

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l .
make e2e                       # report the real pass count and duration
make openapi-check
bash -n e2e/server.sh          # the shell edit must at least parse
```

Committed on your branch, message ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`,
and `git status --porcelain` empty after a `make e2e` run (so the new artifact directory is
correctly tracked and the ignored ones stay ignored).

Report in the format in [README.md](README.md).

## Hand forward

- `make e2e` remains the single entry point; its contract is unchanged for callers.
- `e2e/artifacts/` (or your chosen path) becomes the tracked screenshot set that wave 10's UI review
  and `docs/mockups/` comparison consume.
- `docs/testing/matrix.md` becomes the authority on component coverage; wave 10 must not carry a
  gap this package marks closed.
- `.github/workflows/ci.yml` gains a Playwright job whose steps are the same command `make e2e` runs.
