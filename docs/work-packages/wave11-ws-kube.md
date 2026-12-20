# WP29 — the three WebSocket endpoints, the streaming `kube` API behind them, and F-07's exec audit row

**Owner:** deep-coder (strong) · **Wave:** 11 · **Base:** `main` @ `9718174`
**Spec:** `docs/api.md` §13 (and its `x-asyncapi` blocks in `api/openapi.yaml`, which define the
frame schemas). This file routes you; §13 is the contract.

## Why `ws.go` and `internal/kube` are one package

`ws.go`'s three handlers are thin, and the reason they are still 501 is not the socket — it is that
the `kube` side is not shaped for them. `ws.go:44` says so itself: `/ws/live` awaits the frame
encoders and the resume ring buffer; `/ws/logs` awaits the batching pump, and *the read side already
exists* as `kube.Client.PodLogs` (`internal/kube/write.go:192`, returns a streaming `io.ReadCloser`);
`/ws/exec` awaits the two-way pump and the audit rows, and *the upstream side already exists* as
`kube.Client.Exec` (`write.go:258`).

But `kube.Client.Exec` has the signature `Exec(ctx, ExecRequest) error` — it dials the SPDY stream and
discards it. A terminal bridge needs the stream itself, not its error. So implementing `/ws/exec`
means changing `kube`'s exec API, and changing it is a `kube`-package change that the WS handler and
the kube file must agree on. Splitting them across two agents produces two designs for one call.
One owner, both files.

That also settles the third file this package owns: **`internal/kube/write.go:258` is F-07's
remaining half.** WP27's report recorded it as a follow-up it was not allowed to fix —
*"the `ws/exec` handler is a 501 today, so nothing is reachable through it yet"* (rule 5: every exec
is audited). Now the handler becomes real, so the audit row has to be written where the exec happens.
It belongs to whoever owns `write.go` this wave — you.

## You own

- `internal/api/ws.go` + `internal/api/ws_test.go` (new — there is no `ws_test.go` today)
- `internal/kube/**` — `write.go`, `client.go`, `cache.go`, `informers.go` and their `_test.go` files
- `go.mod` + `go.sum` — **you are this wave's dependency-manifest owner.** `gorilla/websocket
  v1.5.4-0.20250319132907-e064f32e3674` is currently `// indirect` (via client-go) and `ws.go:12-15`
  states that promoting it to a direct require is *"the kind of go.mod change the contract asks me to
  declare rather than slip in."* Declare it: promote it explicitly, in the commit message, not as a
  side effect of `go mod tidy`.
- `docs/licenses/go-dependencies.txt` — **you must regenerate this**, and the reason is a bug this
  repo has already paid for twice. `make lint` is broader than `make lint-go`: it also runs
  `scripts/check-openapi.py` and `scripts/gen-licenses.py --check`. WP27 passed the gate list its
  brief named (`golangci-lint run ./...`) and left the Go manifest stale, which `make lint` caught
  and `make lint-go` could not. You are changing `go.mod`, so the manifest goes stale under you.
  Regenerate it in the same commit and run `make lint`, not `make lint-go`.

## You do not touch

`internal/api/sessions.go`, `config.go`, `users.go`, `leases.go`, `login.go`, `query.go`, `audit.go`,
`response.go`, `routes.go`, `router.go`, `middleware.go`, `dto/**`, `stubs_test.go` — all WP28's this
wave. Also `internal/auth/**` (WP30), `api/openapi.yaml` and `docs/api.md` (WP31), `web/**`
including `web/dist/**`, `e2e/**`, `Makefile`, `.github/**`, `docs/**` other than the licenses file,
`pen/**`, root files.

If `ws.go` needs something from a file on that list, record it in `FOLLOW-UPS`.

## The work

1. **`/ws/logs`** (§13.2) — the `follow=true` bridge: read from `kube.PodLogs`, batch at max 200
   lines or 250 ms, emit the frame schema, support the mid-stream `WsSwitchFrame` container swap
   without re-dialling, and end with a stream-end frame carrying the reason.
2. **`/ws/exec`** (§13.3) — xterm.js over the pods/exec SPDY stream with `tty=true` (the load-bearing
   parameter — without it Kubernetes gives four multiplexed streams where xterm expects one merged
   byte stream). Binary frames are raw terminal bytes both ways; resizes queue until attach; inbound
   stdin is dropped server-side for read-only subjects (OQ-1). Requires the `kube` exec API change
   described above, plus the attach/detach audit rows §13.3 requires and F-07 names.
3. **`/ws/live`** (§13.1) — `hello → snapshot → deltas`, debounced at 2 s, protocol ping every 30 s,
   resume via `resumeToken` + `since` over a ring buffer of the last 500 frames or 5 minutes, stale
   buffer → snapshots flagged `resynced: true`, malformed token → close 4402. The snapshot source
   exists (kube's indexers are the read path); what is missing is the debounce-and-diff layer.
4. **F-07's exec audit row** at `internal/kube/write.go:258` — every exec writes an audit row, per
   rule 5. Decide and state in your report whether the row is written by `kube.Client.Exec` or by the
   handler: WP27 made auditing *structural* at the router (`auth.Default()` walk, one event per write
   row), so a handler-side write is the consistent choice, but `/ws/exec` is not a normal
   request/response handler and `routes.go`'s wrapper may not fit it. Say which you chose and why.

**Scope note you should read before starting.** Three WebSocket protocols plus a kube API change plus
an audit row is a wide package, and `/ws/live`'s resume ring buffer is the largest single piece. If
you cannot do all three well, take them in the order above (logs, exec, live) and record in
`FOLLOW-UPS` exactly which one you left as 501 and why. A correctly-implemented `/ws/logs` with an
honest 501 on `/ws/live` merges; three half-pumps do not.

## Definition of done

```sh
cd <your worktree>                      # absolute path, every command
go build ./... && go vet ./... && gofmt -s -l .
golangci-lint run ./...
go test ./... -count=1                  # all packages, incl. internal/kube's 5 existing test files
make lint                               # NOT make lint-go — see the licenses paragraph above
make cover                              # must stay >= 70%
make render-check                       # you touched no deploy template, so this should be free
make e2e                                # all specs; capture the real exit code
```

`make e2e` matters here for a reason beyond the general rule: `web/dist/` is committed and the e2e
server serves **the committed bundle, not `web/src`**, so the SPA's WebSocket calls hit your new
handlers through a bundle you did not rebuild. If a spec fails on a client-side shape you cannot
change (because `web/**` is not yours), record it rather than editing the bundle.

Commit on your branch ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

**You may refuse an instruction.** If promoting `gorilla/websocket` pulls a `go.sum` change that
breaks the build, if `kube.Client.Exec`'s signature can't be changed without breaking
`internal/api/leases.go` (which issues leases over the exec bridge and *is* on your do-not-touch
list), or if §13's frame schemas in `openapi.yaml` don't match what the SPA's client actually sends —
say so and cite the evidence instead of implementing your way around it.
