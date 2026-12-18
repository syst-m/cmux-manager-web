# WP17 — wire the lease expiry sweep: `lease.Issuer.Expire` is documented as running on a ticker that does not exist

Wave 5, the sibling of WP16. Small, single-file, and the most clear-cut of the audit's findings: the
implementation, the doc comment and the state machine all agree the sweep runs, and nothing runs it.

## You own

- `cmd/cmxweb/main.go` — add the ticker that runs the sweep.
- `internal/lease/*_test.go` — only if an existing test needs extending to cover the wiring.

## You do not touch

- `internal/lease/issuer.go` and every other non-test file in `internal/lease` — **read-only.** The sweep is
  already implemented at `issuer.go:369`; this package gives it a caller, it does not rewrite it. If you find
  a bug in `Expire` itself, report it in `FOLLOW-UPS`.
- `internal/api/**` (WP16 owns it this wave), `internal/auth/**`, `internal/metrics/**`,
  `internal/store/**`, `internal/kube/**`, `internal/collector/**`, `internal/logx/**`,
  `internal/version/**`, `web/**`, `e2e/**`, `Makefile`, root files, `docs/**`, `api/openapi.yaml`.

## The finding

`internal/lease/lease.go:76` — StateExpired is "Set by the expiry sweep, **not inferred at read time**".
`internal/lease/issuer.go:367-370` —

> Expire is the sweep: it revokes every lease past its expiresAt and returns how many it changed. api.md
> §8.2 makes expiry a state transition ("Expiry sets `state: \"expired\"`") rather than something inferred
> at read time, **which is why it needs a caller — main.go runs it on a ticker** and tests call it directly.

`cmd/cmxweb/main.go` contains exactly one `go func` today, at line 320, and it is the listener serve loop:

```go
go func(l listener) { errCh <- l.serve() }(l)
```

So the doc comment names its own caller — "main.go runs it on a ticker" — and main.go does not. This is a
sharper sub-class than a plain uncalled function: the code documents a wiring that is absent, so reading the
function tells you it is fine and only reading `main.go` tells you it is not. (WP16's `SessionStore.Refresh`
is the same shape — `session.go:164` says "The router calls it" and the router does not.)

The consequence is a state the model says exists and a running server never reaches. `ActiveAt()` and
`PreviousActiveAt()` do the time comparison at read time, so authentication still rejects an expired token
correctly — which is exactly why the gap is invisible in normal use. What never happens is the documented
*transition*: a lease past `expiresAt` keeps `State: active` forever, so `store.ListBySession` reports
active leases that are gone, the `LeasesActive` gauge never comes down, and any query for expired leases
answers empty on a server that has been up longer than one TTL.

## What to build

Start the sweep in `main.go` alongside the existing goroutines, with all four of these:

1. **A ticker**, at an interval derived from the lease config rather than a magic number — the sweep
   interval should relate to the TTL/rotation-grace the config already carries, and say in a comment how the
   interval was chosen.
2. **Context cancellation.** The goroutine must exit when the server shuts down, not just when the process
   dies. Read how the existing goroutines get their context and `errCh` and follow that pattern; a sweep
   goroutine that outlives shutdown is the same leak class as an un-unsubscribed informer handler.
3. **Error handling that does not kill the server.** A failed sweep is logged at the level the file's other
   background work uses, and the loop continues. A sweep error must not go into the `errCh` that terminates
   the server — one transient store error should not take the process down.
4. **A way to stop it in tests.** If `main.go`'s wiring is testable as-is, test it as-is. If the ticker is
   buried in a function that cannot be started and stopped independently, prefer extracting a small
   `runLeaseSweep(ctx, issuer, interval)`-shaped function in `main.go` (still `package main`, still your file
   to change) so the wiring is testable rather than shipping an untestable `go func` in a goroutine nobody can
   reach. Say which you chose and why.

## The bar

A test that would have failed before the change. Concretely: with a fixture clock, create a lease, advance
the clock past its `expiresAt`, run the sweep the way `main.go` now runs it, and assert the lease's `State`
is now `expired` — the assertion that the pre-fix code cannot make because nothing ever set it. Plus:

- the goroutine stops when its context is cancelled (no goroutine leak — assert it, don't assume it),
- a sweep that returns an error does not terminate the server,
- running the sweep twice in a row is idempotent (the second run changes 0 leases).

If `cmd/cmxweb` has an existing test file pattern to follow, follow it; check what `cmd/cmxweb/*_test.go`
already does before inventing a new harness.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l cmd
go test ./cmd/... ./internal/lease/ -count=1
go test ./... -count=1
golangci-lint run ./cmd/... ./internal/lease/...
go test ./internal/lease/ -count=1 -cover
```

Report the pre-fix and post-fix test output — the pre-fix failure is the whole proof that the test tests
something.
