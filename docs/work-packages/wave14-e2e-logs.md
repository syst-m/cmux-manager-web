# WP43 — `e2e/server.sh` + `e2e/fake-kube-api.mjs` + `web/src/pages/Logs.tsx` + `web/dist`: a leak pattern that names other people's processes, a fake API with no log subresource, and a logs page that hides its own errors

**Owner:** deep-coder · **Wave:** 14 · **Base:** `main` @ `7d34be4`

## What this is

Four items from three different queues that are one package because they are one *artifact*: the e2e
harness and the bundle it serves. `e2e/server.sh` builds the binary the suite runs,
`e2e/fake-kube-api.mjs` is the cluster it pretends to be, and `web/dist` is the bundle it serves — so
fixing the logs page and fixing the fixture that under-tests it in the same commit is the honest
version of both.

The reason these travel together: `make e2e` serves the **committed bundle**, not `web/src` (repo
rule 7). A `Logs.tsx` fix without a `web/dist` rebuild is invisible to every e2e run, and the fixture
gap (item 2) is why the logs journey never noticed the page bug (item 3) in the first place.

## You own

- `e2e/server.sh` — the harness script (not `e2e/playwright.config.ts`, see below)
- `e2e/fake-kube-api.mjs` — the fake cluster
- `e2e/journeys/**` — claim only the specs your change actually moves, and list each one
- `web/src/pages/Logs.tsx`, `web/src/pages/Logs.test.tsx`
- `web/dist/**` — rebuild and commit, with the `web/src` change in the same commit (repo rule 7)

## You do not touch

**Contested — another live package owns these right now:** `api/openapi.yaml`, `docs/api.md`,
`internal/api/dto/dto.go`, `internal/api/response.go` (WP40); `internal/api/sessions.go`,
`config.go`, `metrics.go`, `audit.go`, `router.go`, `cmd/cmxweb/**`, `internal/store/**` (WP41);
`internal/collector/**` (WP42).
**Deferred — owned by the orchestrator:** `e2e/playwright.config.ts`, `e2e/lib/**`,
`e2e/fixtures/kube.json`. The config's `E2E_REUSE` knob and the Makefile's port check landed in
`3f54d53` and are the orchestrator's this wave. If you need a knob there, **quote the exact line** in
your report and change nothing — a config edit that silently re-enables server reuse turns your whole
run into a grade of someone else's binary, which is the failure `3f54d53` exists to stop.

`web/src/api/client.ts` and `web/src/api/types.ts` are also not yours this wave: WP40 is changing the
schema they transcribe, and a second `web/src` editor means two competing `web/dist` rebuilds. You are
this wave's only `web/src` owner besides those two files.

## Counters you may claim

No shared sequence. If you add a journey spec, number it after `13-confirm-dialog.spec.ts` — that is
the highest existing number and nothing else this wave adds one.

## Scope

1. **`leaked_pids()` reports processes that are not leaks.** `e2e/server.sh:82-83`:

   ```sh
   leaked_pids() {
     pgrep -a -f '[b]in/cmxweb serve|[f]ake-kube-api\.mjs' 2>/dev/null || true
   }
   ```

   The pattern is not path-scoped, so it matches **every checkout's** e2e servers and the recipe
   shell whose argv contains the pattern — a sibling worktree's server, or the main checkout's, shows
   up as a leak in your run. Since `3f54d53` the Makefile kills this checkout's own leftovers by
   absolute binary path, so the script's own check is now both redundant and noisy. Scope the pattern
   to the script's own repo root (`$(cd "$(dirname "$0")/.." && pwd)` or equivalent) and pair it with
   `E2E_KILL_LEAKED=1` as the default now that `make e2e` always builds its own server — a server
   from this checkout that survived a finished run is a leak worth killing; one from another checkout
   is not yours to kill. Keep report-only available for the other case.

2. **`fake-kube-api.mjs` has no `pods/{name}/log` subresource** (WP28 item 2). The file serves
   discovery, list/watch for core and apps, and the cluster-scoped spellings `/api/v1/pods` and
   `/api/v1/pods/<name>` (its own header at `:21` lists what it serves) — but not
   `/api/v1/namespaces/{ns}/pods/{name}/log`. Consequence: `GET /api/v1/sessions/{id}/logs` has no
   fixture behind it in e2e, so `e2e/journeys/05-logs.spec.ts` grades the WebSocket half of the logs
   page and the REST half silently 404s into an error the page then swallows (item 3). Add the
   subresource, serving the fixture's log lines for a named pod, and make the journey assert the REST
   path's content — not just that the page rendered.

3. **`Logs.tsx` has one `err` slot for two transports.** `web/src/pages/Logs.tsx:29` declares
   `const [err, setErr] = useState<Error | null>(null)` and both transports write it: the REST tail's
   `.catch` at `:55` and the WebSocket error frame at `:97`. A stream failure overwrites the tail's
   error and then, with the stream retrying, rewrites it every 3 s forever. Worse, `:142` renders the
   panel as `{err && !lines && <ErrorPanel …/>}` — so once `lines` exists, **no error is displayable at
   all**: a page with content and a dead transport reports nothing. Split the state so each transport
   reports its own failure, and make the panel reachable when content exists but a transport is broken.
   The file's own header comment (`:7-9`) describes the intended shape — "an error panel's two slots" —
   so the code already disagrees with its documented design; read that comment before choosing the fix.

4. **`Logs.test.tsx` has no error-frame case** (WP39's hand-forward). Add one, and it should fail for
   the right reason: a test that renders an error and asserts the panel appears passes today when the
   error came from the *tail*; the case that doesn't pass today is an error arriving **while `lines` is
   populated**. Write that one.

5. **Rebuild `web/dist` and commit it with the `web/src` change.** In a worktree `make web` now skips
   `npm ci` when `web/node_modules` is a symlink (`3f54d53`) — say in your report whether you ran
   `make web` or `npx vite build`, because the two are not equivalent and `make dist-check` is what
   notices.

## Rules that bind this package

- **Repo rule 7:** `web/dist` is committed so the Dockerfile and CI need no Node toolchain. A
  `web/src` change with no matching `web/dist` is an incomplete change and `make dist-check` says so.
- **The stack lock (plan.md §8 Q6):** React 19.3 + TypeScript + Vite 8 + hand-written CSS tokens. No
  Tailwind, no CSS-in-JS, no component library, and no new dependency to fix an error-state bug.
- **`make e2e` resolves Playwright from `web/`**, not `e2e/` — `cd web && npx playwright test --config
  ../e2e/playwright.config.ts`. Run it that way or not at all.
- **Run e2e on your own port.** The Makefile now refuses a busy port instead of grading a server it
  did not build; pass `E2E_PORT=<a free port>` and report that you did.

## Tests

`cd web && npx vitest run` green, `make dist-check` green, `make e2e` green in your worktree with the
`[WebServer] e2e/server: built …` line naming **your** worktree's `bin/cmxweb`, and
`go test ./... -count=1` green (the fake API is consumed by Go tests too).

The load-bearing assertions are item 2's — the journey must assert the REST logs path's **content**,
because "the page rendered" is what passed while the endpoint 404ed — and item 4's, which must fail
before the `Logs.tsx` fix and pass after. Land them in that order and say in your report which commit
made each pass.

## Definition of done

`web/src/pages/Logs.tsx` + `Logs.test.tsx` + `web/dist/**` in one commit; `e2e/server.sh` +
`e2e/fake-kube-api.mjs` + the specs they move in another. `make dist-check`, `make lint`,
`go test ./... -count=1` and `make e2e` all green, with the built-binary line naming your tree.

## Hand forward

- The fake API's `pods/{name}/log` response shape, so the next package that touches logs knows what the
  fixture promises.
- The two-slot error shape `Logs.tsx` ends up with — it becomes the pattern every other page with two
  transports copies.
