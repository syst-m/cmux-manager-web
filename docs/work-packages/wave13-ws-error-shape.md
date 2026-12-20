# WP39 — a `/ws/*` error frame renders a `code: message` compound into the slot that holds a bare code

**Owner:** deep-coder · **Wave:** 13 · **Base:** `main` @ `f64ce38` (the merge of WP35)

## What this is

WP35 merged `responseRecorder.Unwrap()`, which made all three `/ws/*` routes reachable through the
Router for the first time. That immediately broke `e2e/journeys/05-logs.spec.ts` on merged main —
46 passed, 1 failed — and the failure is not a stale spec. It is a rendering defect that the 500 had
been hiding.

The failure, verbatim:

```
Locator:  locator('.error-panel[role="alert"]').locator('.code')
Expected: "internal"
Received: "log_unavailable: kube: logs for pod cmux-api-2: kube: not found"
```

The chain that produces it:

- `web/src/api/client.ts:468` — `errorName(err)` returns `err.code` for an `ApiError`, and falls back
  to **`err.message`** at `:478` for any other `Error`.
- `web/src/components/EmptyState.tsx:27-30` — `ErrorPanel` renders the `div` from `err.message` and the
  `.code` span from `errorName(err)`. So for an `ApiError` the two slots hold the message and the code,
  which is the documented shape; for a plain `Error` both slots hold the same message.
- `web/src/pages/Logs.tsx:86` — the WebSocket arm builds **`new Error(\`${frame.code}: ${frame.message}\`)`**,
  a plain `Error`, not an `ApiError`.

So the REST tail's failure renders correctly (`.code` = `internal`) and the live stream's failure does
not (`.code` = `log_unavailable: kube: …`). Before WP35 the socket never opened, so only the REST arm
ever ran and the suite only ever saw the correct one.

The defect is therefore: **the code slot's contents depend on which transport reported the failure.**
Fix the shape, not the assertion.

## You own

- `web/src/pages/Logs.tsx` — the error construction at `:86` (and the `error`/`err` state around it)
- `web/src/components/EmptyState.tsx` — only if you decide the fix belongs in `ErrorPanel`/`errorName`
  rather than at the call site; if you change `errorName`, enumerate every other caller and say what
  each one now renders
- `web/dist/**` — rebuild and commit. **Repo rule 7:** `web/dist` is committed so the Dockerfile and CI
  need no Node toolchain, and `make dist-check` (`Makefile:237`) fails if `web/src` moves without it.
- `e2e/journeys/05-logs.spec.ts` — the spec whose assertion moved. It is yours now; nobody else owns it.

## You do not touch

**Contested — live packages own these right now:** `internal/api/leases.go`, `internal/api/audit.go`,
`api/openapi.yaml`, `internal/api/dto/dto.go` (**WP36**); `internal/collector/allowlist.go`,
`named.go`, `prometheus.go` (**WP37**).
**Deferred — owned by WP38:** `web/src/api/client.ts`, `web/src/components/MachineDetail.tsx`. You may
**read** `client.ts` (you must — `ApiError` and `errorName` live there) but do not edit it. If the fix
needs an `ApiError` change, quote the lines in your report and leave it to WP38.

`internal/api/ws.go` is not yours either — the server's `wsErrorFrame("log_unavailable", …)` at
`ws.go:618` is correct and this package does not change it.

## Counters you may claim

No shared sequence — no migration, no `D-n` interpretation, no enum member. Confirmed against the tree
at `f64ce38`.

## Scope

1. **Make the WS arm produce an error that carries its code as a code.** The options, and argue the one
   you take:
   - construct an `ApiError` at `Logs.tsx:86` from `{ code: frame.code, message: frame.message }` —
     but `ApiError`'s constructor (`client.ts:75`) requires a `status: number`, and a WebSocket frame
     has no HTTP status, so decide what you pass and whether a fabricated status is acceptable;
   - widen `errorName`'s contract to a shared error type that both the REST and WS paths build (an
     interface with `code`, or a small `WsError` class in `web/src/lib`), so the code slot stops
     depending on the transport;
   - change `ErrorPanel` to take `{ code, message }` explicitly instead of inferring both from one
     `unknown`, which is the honest shape but touches every `ErrorPanel` call site.
   The one thing that is *not* a fix: making `05-logs.spec.ts` assert the compound string. That
   records the defect as intended behaviour, and the spec's own comment (`:19-20`) already says the
   panel's two lines are "the envelope's message and its code".
2. **Keep the REST arm's rendering byte-identical.** `.code` must still be `internal` for the fixture
   cluster's 500. Prove it in the same test run — the spec has both arms available and the assertion
   that matters is that the two arms now agree on what a code slot is.
3. **The second defect — record it, do not fix it.** `Logs.tsx:131` renders `err && !lines` from a
   single `err` state that both the REST tail and the live stream write to, so a live-stream failure
   *replaces* the tail's error on screen and the page can no longer say which of its two sources failed.
   That is a design question about the page's error model, bigger than this package. Write it into your
   report's FOLLOW-UPS with the line numbers and leave the decision to the wave that owns the page.
4. **Rebuild the bundle.** `npx vite build` in a worktree (`make web` runs `npm ci`, which **destroys
   the `web/node_modules` symlink** a worktree depends on); `make web` in the primary checkout. Say
   which you ran. Then `make dist-check` must pass.
5. **`make e2e` must run *after* the dist commit** — e2e serves the committed bundle, so a `web/src`
   fix that is not rebuilt is invisible to the suite. This is the same trap that let the client bug
   survive a green suite once already.

## Rules that bind this package

- **Repo rule 7:** `web/dist` is committed. Commit `web/src` and `web/dist` in one commit so the bundle
  never lags the source in history.
- **Stack lock (plan.md §8 Q6):** React 19.3 + TypeScript + Vite 8 + hand-written CSS tokens. No
  Tailwind, no CSS-in-JS, no component library, and no new dependency to fix an error-shape bug.
- **§13.2** — the WebSocket's error frame is a defined shape (`code`, `message`). The client must render
  it as a code and a message, which is the whole content of this package.

## Tests

`e2e/journeys/05-logs.spec.ts` is the test. Its failed-read arm must assert, for the **same** rendered
panel, that `.code` holds a code and the `div` holds a message — and the passing version of the test is
the one that would have failed before this change (it did: that is the failure quoted above).

Do not weaken it to `toContain` or a regex that matches both the compound and the bare code. The
assertion has to distinguish "the code slot holds a code" from "the code slot holds the message again".

## Definition of done

`make lint` green, `go test ./... -count=1` green, `make dist-check` green, `make e2e` **47/47** in your
worktree with the `[WebServer] e2e/server: built …` line naming **your** worktree's `bin/cmxweb`.

Use **`E2E_PORT=8095`** — 8090 is main's, and 8092/8093/8094 belong to the other live packages.
Before starting a run, check the port with `curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8095/healthz`
rather than `ss` (which reports nothing for listening sockets on this box): `playwright.config.ts:60`
sets `reuseExistingServer: !process.env.CI`, so a stale server on your port means you grade someone
else's binary and report an unearned green.

**Do not run `npm install` or `npm ci`** — `web/node_modules` in your worktree is a symlink to the main
checkout's copy.

## Hand forward

The shape of an error the page can render from either transport: what the code slot is populated from,
and therefore what `client.ts`'s `ApiError`/`errorName` pair has to keep providing. WP38 owns
`client.ts` next and will build its confirm-path and metric-name changes on top of whatever this
settles, so spell the resulting contract here.
