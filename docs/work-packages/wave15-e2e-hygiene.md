# WP47 — `e2e/server.sh` + `Makefile`: the processes and scratch directories no teardown ever reaps

**Owner:** deep-coder · **Wave:** 15 · **Base:** `main` @ `1958183`

## What this is

One operational item, and it is measurable on the box right now rather than in a diff.

Counted on `2026-12-21`, on the primary checkout, immediately after an `E2E_PORT=8121 make e2e` run
that passed 47/47 and exited 0:

- **6** `node …/e2e/fake-kube-api.mjs` processes still alive
- **3** `bin/cmxweb serve` processes still alive
- **68** `/tmp/cmxweb-e2e.*` scratch directories

WP43's report named the cause: *Playwright's teardown never runs `server.sh`'s EXIT trap.* The script
already documents why a trap cannot be the whole answer — `server.sh:40-46` explains that SIGKILL is not
deliverable to a handler, so a run whose parent is killed runs no cleanup however well the trap is
written, and the only fix that survives is one the **caller** can perform: signal the group. The
Makefile implements exactly that caller-side kill, but only for one of the three populations.

So this is not "the trap is buggy". It is that the repo has two cleanup mechanisms — `server.sh`'s
`PIDS_TO_KILL` + trap for its own children, and the Makefile's pattern kill for leftovers — and between
them they miss the fake-API processes and every scratch directory, which is where the accumulation
actually lives.

## You own

- `e2e/server.sh` — the harness script
- `Makefile` — the `e2e:` target's cleanup lines only (the target is ~40 lines of port check, Chromium
  resolution and server bring-up; do not restructure the rest of the file)
- `e2e/lib/**` if a helper belongs there — check what exists before adding a file

## You do not touch

**Contested — other live packages own these right now:** `internal/api/**` (WP44), `web/src/**` and
`web/dist/**` (WP45), `internal/collector/**` (WP46).
**Deferred — owned by the orchestrator:** `e2e/playwright.config.ts`, `e2e/fixtures/kube.json`,
`e2e/journeys/**`. Same rule as wave 14: quote lines from the config, do not change it.

## Counters you may claim

No shared sequence.

## Scope

1. **The Makefile's leftover kill covers one of three populations.** The `e2e:` target kills leftovers
   with `pgrep -f "$(CURDIR)/bin/cmxweb serve --config /tmp/cmxweb-e2e"` — path-scoped to this checkout,
   which is correct since `3f54d53`, but it matches **only** the `cmxweb serve` process. The
   `fake-kube-api.mjs` node processes the same run starts are never matched, so they orphan on every
   non-trap exit path. There are 6 alive right now and each run adds more. Extend the kill to the
   fake-API process the same way — by this checkout's path, not by a bare pattern — and keep the
   `self=$$$$` guard that stops the recipe killing its own shell.

2. **Nothing ever reaps `/tmp/cmxweb-e2e.*` scratch directories.** `server.sh:154` creates one per run
   (`mktemp -d "${TMPDIR:-/tmp}/cmxweb-e2e.XXXXXX"`) and `cleanup()` removes its own; a run whose parent
   was SIGKILLed leaves its directory forever. 68 have accumulated. Add a sweep — in `server.sh`, in the
   Makefile, or in a small helper — that removes stale scratch directories belonging to *dead* runs and
   leaves live ones alone. The design constraint is that it must not delete a directory a currently
   running e2e is using, so the liveness test has to be real (a recorded pid that no longer exists, or an
   age threshold), not "everything older than N seconds" alone. Say which you chose and why, and say what
   happens to a directory whose server is alive on a *different* checkout.

3. **Verify the fix by counting, not by exit code.** Before your change: the three numbers above. After:
   run `make e2e` twice in your worktree and report the three counts again, plus the run's own exit code
   and the `[WebServer] e2e/server: built …` line naming your tree. A cleanup that "runs" and leaves 6
   processes alive did not work; the count is the test.

   Do not kill processes belonging to other checkouts as part of testing — the box is shared with the
   other wave-15 packages, and `ss`/`lsof`/`fuser` are all absent on this machine, so `pgrep` is the only
   way to see what is running and a missing `ss` reads as "no sockets".

## Rules that bind this package

- **`make e2e` resolves Playwright from `web/`**, not `e2e/` — `cd web && npx playwright test --config
  ../e2e/playwright.config.ts`. Run it that way or not at all.
- **Run e2e on your own port.** The Makefile refuses a busy port rather than grading a server it did not
  build; pass `E2E_PORT=<a free port>` and report that you did.
- **Never run `npm ci` in a worktree** — `web/node_modules` is a symlink and `npm ci` follows it,
  emptying the primary checkout's install (`3f54d53`).
- **The `Makefile` uses `$$$$` for a shell `$`** in a recipe. `self=$$` in a make recipe expands to
  something other than the shell's PID, which is a bug this file has already paid for once.

## Tests

`make e2e` green in your worktree with the built-binary line naming your tree, `make lint` green, and
`go test ./... -count=1` green (the harness script is consumed by Go tests too).

## Definition of done

`e2e/server.sh` + `Makefile` changed, two clean e2e runs, and the three orphan counts reported before
and after — with the after-numbers actually lower.

## Hand forward

- The scratch-directory liveness rule, so no other package invents a second one.
- Whether `server.sh`'s `PIDS_TO_KILL` list should be persisted to disk so a later run can reap what an
  earlier killed run left, which is the general fix item 2 is circling.
