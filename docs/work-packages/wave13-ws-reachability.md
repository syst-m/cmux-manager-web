# WP35 — `internal/api/middleware.go`: give `responseRecorder` an `Unwrap` so the `/ws/*` routes are reachable

**Owner:** deep-coder · **Wave:** 13 · **Base:** `main` @ `c8479f0`

## What this is

WP29 shipped the three §13 WebSocket handlers and reported, correctly, that `/api/v1/ws/exec` is
unreachable through `Router`. `instrumentRoute` (`internal/api/middleware.go:172`) wraps **every**
registered route — `router.go:210` applies it unconditionally, not per method — in `responseRecorder`,
which embeds `http.ResponseWriter` and defines `WriteHeader`/`Write`/`Flush`/`statusOr`. Embedding
`http.ResponseWriter` does not supply `Hijack()`: `Hijack` is a separate interface, so gorilla v1.5.4's
`http.NewResponseController(w).Hijack()` (`server.go:175`) walks the chain via `Unwrap()
http.ResponseWriter`, finds none, and returns `http.ErrNotSupported` — the handler answers 500
`websocket: hijack: …`.

This package adds the one missing method and the test that would have caught its absence. It does not
touch the WebSocket protocol itself — `ws.go` is complete and is not in scope.

## You own

- `internal/api/middleware.go` — add `func (rr *responseRecorder) Unwrap() http.ResponseWriter { return rr.ResponseWriter }`
- `internal/api/ws_test.go` — add the router-level test described under Tests
- `e2e/journeys/06-terminal.spec.ts` — **conditionally.** If making the sockets reachable changes what
  the terminal page renders, this spec is yours to update; if it renders the same, leave it alone and
  say so in your report.

## You do not touch

**Contested — another live package owns these right now:** `internal/api/leases.go`,
`internal/api/audit.go` (**WP36**); `internal/collector/allowlist.go` (**WP37**);
`e2e/journeys/13-confirm-dialog.spec.ts` (**WP34**).
**Deferred — a seam, owned by a later package this wave:** `api/openapi.yaml`, `docs/api.md`,
`web/src/api/client.ts`, `web/dist/**` (**WP38** — the contract/client/dist seam). Do not regenerate
the client or rebuild the bundle even though `web/` looks adjacent.

If one of these is missing something you need, work around it locally and record it in FOLLOW-UPS.

## Counters you may claim

No shared sequence. This package writes no migration (v1 is stateless — Postgres is v1.1), adds no
`D-n` interpretation, and adds no enum member. Confirmed against the tree at `c8479f0`.

## Scope

1. Add `Unwrap()` to `responseRecorder`. One method, returning the embedded `ResponseWriter`. Comment
   it with *why*: the gorilla upgrade path is `http.NewResponseController(w).Hijack()`
   (`server.go:175`), and the controller reaches the real writer only by walking `Unwrap()`. Without
   the method, every route the recorder wraps is unhijackable.
2. Add a test that reaches a `/ws/*` route **through the router**, not by calling the handler
   directly. This is the general defect worth naming: `ws_test.go`'s existing fixture invokes
   `router.handleWSExec` directly and never traverses the middleware chain, which proves the handler
   and not that the router can reach it. A test that constructs an upgrade request against
   `http.Server` via the router's `ServeHTTP` and asserts the upgrade completes is the test that
   fails before your change and passes after it.
3. Confirm the mutation yourself: revert your `Unwrap()` addition, run the new test, and quote the
   failure (`http.ErrNotSupported` / `websocket: hijack`) in your report before restoring it. A test
   you never saw fail is not evidence.

## Rules that bind this package

- **Rule 5 (project):** `pods/exec` is a write-equivalent permission. The terminal is role-gated and
  every exec is audited. Making the route reachable must not bypass the auth group the route sits in —
  `/api/v1/ws/exec` is in `GroupApp` (`internal/auth/routes.go`) and stays there.
- The recorder must keep recording. `Unwrap()` must not change what `WriteHeader`/`Write`/`Flush`
  capture for the metrics middleware; a route that hijacks stops producing a byte count, and saying so
  in a comment is better than silently reporting `bytes: 0` as if it were measured.

## Tests

`go test ./internal/api/ -count=1` plus the router-level upgrade test. A vacuous version of this test
calls `handleWSExec` directly — that is the version that already exists and already passed while the
route was broken. Require the test to go through `ServeHTTP`.

## Definition of done

`make lint-go` and `go test ./... -count=1` green, `make cover` ≥ 70%, and `make e2e` green in your
worktree with the `[WebServer] e2e/server: built …` line naming **your** worktree's `bin/cmxweb`
(`webServer.reuseExistingServer` is `!process.env.CI`, so a server already on `E2E_PORT` 8090 is
reused and you can grade a stale binary). Commit on your branch with a message stating what the
package guarantees.

**Do not run `npm install` or `npm ci`** — your worktree's `web/node_modules` is a symlink to the main
checkout's copy and `npm ci` would destroy it. Use `npx vite build` if you need to rebuild the bundle,
and you should not need to.

## Hand forward

```go
// internal/api/middleware.go
func (rr *responseRecorder) Unwrap() http.ResponseWriter
```

Satisfies `http.ResponseController`'s unwrap contract, which is what makes every wrapped route
hijackable — and therefore what makes `ws.go`'s three handlers reachable through `Router` rather than
only from tests.
