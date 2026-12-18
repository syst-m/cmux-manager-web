# WP7 — web-fixes: the reviewer's findings on `web/src`, and the missing test runner

Wave 2. The other half of it: WP6 owns `cmd/**` + `internal/**` + `go.mod`, you own `web/**`. Neither
of you can collide — WP6's brief forbids it from editing anything under `web/`.

This is not a rewrite. WP5's SPA is merged and its architecture survived review (`store.ts` came back
clean, the token/palette system is sound). A review of `web/src` came back **fix-then-ship** with seven
blockers, eight majors, ten minors and an eleven-row table of type deviations. Your job is to close
them, not to restructure what they were found in.

## Goal

Make `web/src` say the same thing about the API as `api/openapi.yaml` does, and make the app survive
the responses the spec actually allows. Most of the blockers are one failure wearing seven costumes:
**the client types a response as one shape when the spec allows two, then dereferences the shape it
guessed.** That renders a white screen with no error boundary, or a login page that never goes away, or
every meter on the page reading zero.

Fix the types first — several findings are downstream of `web/src/api/types.ts` alone.

## You own

- `web/**` — all of it. `web/src/**`, `web/package.json`, `web/package-lock.json`, `web/vite.config.ts`,
  `web/embed.go`, `web/dist/**`.
- `docs/licenses/web-dependencies.txt` — generated from `web/package-lock.json`. If you change the
  lockfile (you will, adding vitest), regenerate it and commit it. Do **not** touch
  `docs/licenses/go-dependencies.txt` or `go-licenses-report.csv`: WP6 owns those this wave, and
  `make licenses-check` will disagree with you about the go half until WP6 lands. That is expected;
  quote it rather than "fixing" it.

## You do not touch

- `cmd/**`, `internal/**`, `go.mod` — WP6's, in flight right now. Import them; do not edit them.
- `api/**` — WP4's, merged. `api/openapi.yaml` is the contract. **If a fix requires changing the spec,
  that is a FOLLOW-UPS item, not an edit** — the spec has one owner per wave and it is not you.
- Root files (`Makefile`, `Dockerfile`, `.golangci.yml`, `.github/**`, `scripts/**`) — scaffold-root's.
  `.github/workflows/ci.yml:153` runs `npm test -- --run`; see the test-runner section, the fix belongs
  in `web/package.json`, not in the workflow.
- `docs/**` — read, don't edit. Report doc-vs-code contradictions rather than fixing them; wave 1 found
  six in `deployment.md` alone and each was a real defect.

## The one contract you must not bend

`docs/plan.md` §8 **Q6** fixes the stack: React 19.3 + TypeScript + Vite 8 + **hand-written CSS
tokens**. No Tailwind, no CSS-in-JS, no component library. Every fix below is expressible in the
existing `styles/tokens.css` + `components/*` system. If a fix looks like it needs a library, it is
the wrong fix.

## Blockers (all seven; each one ships broken UI on its own)

| # | File | The defect | Why it ships broken |
|---|---|---|---|
| B1 | `src/api/client.ts`, `src/App.tsx` | `api.me()` calls `GET /api/v1/me`, which exists in neither the 43-path spec nor the 38-row index in `docs/api.md`. `loadSession()` catches *every* failure as `status:'anon'`. | The shell renders `<Login/>` forever for a logged-in user. A wrong URL and a catch-all handler compose into a permanent failure that looks like an auth bug. |
| B2 | `src/api/client.ts`, `src/pages/Config.tsx` | `putConfigEnv`/`putConfigFile` are typed `ConfigEnv`; the spec returns `anyOf: ConfigWriteResult \| DryRunResponse`. | A successful save replaces state with a shape that has no `.values`, so the next render throws `Object.entries(env.values)` on `undefined`. White screen, and there is no error boundary to catch it. |
| B3 | `src/api/client.ts`, `src/pages/MachineDetail.tsx` | `regenerateHostKey` takes no `dryRun` parameter. | The button always lands on `428 dry_run_required`. The spec's dry-run gate is the whole point of the write path and the call can never satisfy it. |
| B4 | `src/api/client.ts` | `Idempotency-Key` is minted per HTTP request (`crypto.randomUUID()` at call time), not per logical operation. | The documented 428→retry contract needs the *same* key on the replayed request. A fresh key per attempt means the retry is a second write, not a replay of the first. |
| B5 | `src/api/live.ts:96-97` | `ws.onclose` sets `this.ws = null` without checking that the closing socket is still the current one. | A stale socket's `onclose` nulls the live socket. Every reconnect leaks the previous socket, and the page silently stops being live. |
| B6 | `src/api/live.ts` | `liveClient.stop()` has zero call sites. | Leaks the WebSocket, its heartbeat timer, and the `online` listener. Under StrictMode the second mount registers a second listener on top of the first. |
| B7 | `src/components/ConfirmDialog.tsx` | An empty dry-run plan permanently disables Confirm, and the fetch path is `catch { return [] }`. | A failed plan fetch is indistinguishable from an empty one, so the dialog is stuck disabled and the error is swallowed. |

## Majors (M1–M8)

| # | File | The defect |
|---|---|---|
| M1 | `src/api/types.ts`, `src/pages/Overview.tsx` | `SessionStats`'s field names have **zero overlap** with the schema's. Every meter on Overview renders 0 while the response is fully populated. |
| M2 | `src/pages/Logs.tsx` | Parses a `lines: LogLine[]` frame as a single `LogLine`. |
| M3 | `src/pages/Terminal.tsx` | Never handles the `exit` frame → endless 3s reconnect loop; and invents `cols`/`rows` ws query params the spec doesn't define. |
| M4 | `src/components/Card.tsx:27` | Uses a raw `<a href>` where `<Link>` is required — a full document reload per navigation, which discards the store and the live socket. |
| M5 | `src/**` | Spec-optional fields dereferenced without guards, and **no `<ErrorBoundary>` anywhere** in the tree. Any single bad render takes down the app. |
| M6 | `src/pages/Login.tsx` | Clears `intendedPath` before reading it, so post-login redirect is lost. |
| M7 | `src/pages/Login.tsx` | Uses error code `invalid_credentials`, which is not in `docs/api.md` §1.3's table — the spec's code is `unauthenticated`. |
| M8 | `src/pages/Login.tsx`, `src/App.tsx:211`, `src/routes.ts` | Links `/login/oidc`, which is not a route. The mobile tab bar shows the wrong four destinations — `ux.md` specifies **Overview · Machines · Attention · You** — and `/attention` is absent from `routes.ts` even though `attentionItems()` is implemented with no consumer. |
| M9 | `src/pages/Secrets.tsx` | An impure state updater; an invented `'viewed via cmxweb'` reveal reason that isn't one of the spec's; and a `RevealResult.session` field the schema doesn't have. |

## Minors (m1–m10) and the type table

The review's ten minors and its eleven-row `web/src/api/types.ts` vs `openapi.yaml` deviation table are
the rest of the work. **Fix the type table before the components** — M1, B2 and most minors are
downstream symptoms of it. Work top-down: `api/types.ts` → `api/client.ts` → `store.ts` → pages →
components.

## The missing test runner (this is CI's red, not a nice-to-have)

`.github/workflows/ci.yml:153` runs `npm test -- --run`. `web/package.json` defines only
`dev`/`build`/`preview`/`typecheck` — there is no `test` script, so the web job cannot pass.
`docs/deployment.md:300` requires Vitest in the web job. The fix is in `web/package.json`, not the
workflow:

- add `vitest` as a devDependency,
- add `"test": "vitest run"`,
- and land real tests, not a placeholder. The ones that earn their place are the ones that would have
  caught a blocker above: a client test that asserts every method's URL and response type against
  `api/openapi.yaml`, and a render test per page that mounts it against a fixture response.

`make dist-check` must stay green: rebuild `web/dist` and commit the result in the same commit as the
`web/src` change. The committed `dist/` is a golden file (rule 7) and a stale one is its own failure.

## Verification

```sh
cd <worktree>
npm --prefix web ci --no-audit --no-fund
npm --prefix web run typecheck          # tsc --noEmit, must be silent
npm --prefix web test -- --run          # the script CI calls, must exist and pass
make typecheck                          # the Makefile's own path
make dist-check                         # web/dist must not drift after a rebuild
make first-paint-check                  # budget is 300 KB gzipped, measured at 279.8
make licenses-check                     # your half; the go half is WP6's and may differ mid-wave
```

Report which of these you actually ran, with the real output. `npm test -- --run` passing is the
specific claim CI will re-run verbatim, so it is the one not to round.

## Hand forward to M3

The exported surface of `web/src/api/` — every method's URL, params and response type — is what M3's
Go handlers must satisfy. Quote the final `client.ts` method list in your report, and list any place
where the spec forced you into a shape the Go side hasn't declared yet.
