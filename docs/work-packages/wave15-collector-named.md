# WP46 — `internal/collector/named.go`: the range cache that WP42's fix left reachable but unusable

**Owner:** deep-coder · **Wave:** 15 · **Base:** `main` @ `1958183`

## What this is

One item, in one file, and it is the item WP42 reported and deliberately did not fix.

WP42 fixed the instant cache (`prometheus.go`) so an un-timestamped instant query stops keying on the
wall clock. Its merge message then named a second defect and queued it instead of fixing it, because
fixing it is visible to a user:

> `named.go:62`'s `QueryNamedWindow` derives `end` from `time.Now()` and passes it to the range path as
> caller-supplied, which reintroduces the instant defect through the range door — every
> `?range=1h&step=60s` mints a unique key and never hits its 60s entry. Fixing it means aligning `end`
> to a boundary coarser than the TTL, which moves every sparkline's last datapoint by up to 59s. That is
> a visible product decision, not a cache fix, so it goes to the queue rather than into this merge.

Verified on the current tree: `named.go:62` is `end := time.Now().UTC()`, passed straight to
`QueryNamedRange`; `rangeQuery` (`prometheus.go`) passes `nil` for `stamped`, so unlike the instant path
*every* parameter is in the cache key — including a nanosecond-resolution `end`. `DefaultRangeTTL` is
60s (`prometheus.go:53`), so the entry is written, correct, and never read again.

**This package is where the product decision gets made, and it is yours to make.** The orchestrator's
position, for what it is worth: align `end` to the `step` boundary (floor to a multiple of `step`), which
is coarser than or equal to the 60s TTL in every named query the allowlist serves, costs at most one
`step` of staleness on the newest point, and is what Prometheus' own range semantics assume. But the
package says decide, not implement — if you think the visible cost is wrong, refusing the fix and
recording why is a legitimate outcome, exactly as WP42's item 2 refusal was.

## You own

- `internal/collector/**` — every file and every test in the package.

## You do not touch

**Contested — other live packages own these right now:** `internal/api/**` (WP44), `web/src/**` and
`web/dist/**` (WP45), `e2e/server.sh` and the `Makefile` (WP47).
**Deferred — nobody:** the package is the whole boundary.

If the fix needs a sentence in `docs/api.md` or `docs/plan.md` — the M4 row cites this file's cache
behaviour — **write the sentence in your report's Hand forward.** `docs/` is not yours this wave.

## Counters you may claim

No shared sequence — no migration, no `D-n`, no enum member. Confirmed against the tree.

## Scope

1. **Make `QueryNamedWindow`'s cache key stable within the TTL.** Align `end` to a boundary — the
   candidate is flooring to a multiple of `step`, and the constraint is that the boundary must be coarser
   than `RangeTTL` (60s) or the entry still dies before it can be reused. Think out loud in the report
   about the two failure directions: too fine and the key is still unique per call (the current bug), too
   coarse and you serve a stale window from a cache entry the caller cannot tell apart from a fresh one.

   Prove it with a **fetch-count test**, the same shape WP42 used for the instant path: two
   `QueryNamedWindow` calls for the same `(name, session, window, step)` inside the TTL must produce **one**
   upstream request. A test that asserts the cache map has one entry proves the map was written; the
   defect is that it was never read.

2. **Say what the user sees.** The report must state, in one sentence a designer could read, what changes
   on screen — the expected answer is that a sparkline's last datapoint can move back by up to one `step`
   between two polls, and that the alternative (today's behaviour) is that every poll costs an upstream
   query. If you refuse the fix, say what keeps the defect open instead.

3. **Check whether the same defect exists on the other named entry points** before you finish.
   `named.go` has more than `QueryNamedWindow`; if another function also synthesises a timestamp and
   hands it to a path that puts it in the key, fix it in the same commit and say so.

## Rules that bind this package

- **The allowlist is the only source of servable queries.** `internal/collector/queries.go` decides what
  the Go will accept. Do not widen the allowlist to make a test pass.
- **`make lint` = `fmt vet lint-go openapi-check sha-check licenses-check`.** `golangci-lint` is what
  will complain about a `time.Now()` in a test helper, and it is right to — inject the clock the way
  WP42's tests do rather than calling `time.Now()` in a new test.

## Tests

`go test ./internal/collector -count=1` green, then `go test ./... -count=1` and `make lint` green.

The load-bearing test is item 1's fetch-count test. The orchestrator's mutation will be to restore
`end := time.Now().UTC()` and confirm that test fails naming the duplicate fetch — so keep the alignment
in one expression a one-line mutation can remove.

## Definition of done

`internal/collector` green, full `go test ./...` green, `make lint` green, and item 1 either fixed or
refused with its reasoning — not left open.

## Hand forward

- The alignment rule in one line (what `end` becomes), because `docs/plan.md`'s M4 row cites this file and
  will need updating.
- Any `docs/api.md` sentence the cache contract now needs.
