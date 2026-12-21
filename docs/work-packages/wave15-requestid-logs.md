# WP44 — `internal/api/**`: the RequestID sweep at its real size, and two log-line parsers that disagree

**Owner:** deep-coder · **Wave:** 15 · **Base:** `main` @ `1958183`

## What this is

Two items from WP31's and WP43's queues, both inside `internal/api`, which this package owns whole.
They travel together because item 1 forces a signature change on `writeJSON` and item 2's file
(`ws.go`) is where 18 of item 1's 19 `writeJSON` call sites live — you cannot fix one there without
touching the other's caller.

**Item 1's size is not what the queue says, and the package says so before you start.** WP31's
hand-forward describes "threading the RequestID through ~224 responses". Counted on the current tree,
excluding `response.go` itself and every `_test.go`:

| writer | call sites outside `response.go` | takes the request today? |
|---|---|---|
| `WriteErrorf(w, r, …)` | 50 | **yes** — the id is already in the body |
| `writeJSON(w, status, v)` | 19 (18 of them in `ws.go`) | **no** |
| `writeBody(w, …)` | 3 | **no** |

So the real work is **22 call sites**, not 224, and the 50 that matter most for error responses are
already correct. `router_test.go:514` already states the defect in its own comment — "writes its own
body and §1.3's requestId is missing on exactly the responses that need it" — so read that test before
choosing the fix; it tells you which half the repo already grades.

## You own

- `internal/api/**` — every file and every test in the package: `sessions.go`, `config.go`,
  `metrics.go`, `audit.go`, `leases.go`, `users.go`, `login.go`, `query.go`, `ws.go`, `version.go`,
  `router.go`, `response.go`, `openapi.go`, `stubs_test.go`, `wiring_test.go` and the rest.
- Nothing else. `cmd/cmxweb/**`, `internal/auth/**`, `internal/kube/**`, `internal/store/**` and
  `internal/collector/**` are all outside this package.

## You do not touch

**Contested — other live packages own these right now:** `web/src/**` and `web/dist/**` (WP45);
`internal/collector/**` (WP46); `e2e/server.sh` and the `Makefile` (WP47).
**Nothing is deferred** — the whole `internal/api` tree is this package's, including `query.go`, which
wave 14 deferred to wave 15 and which is now free.

If item 1 needs a signature change in `response.go`, that file is yours this wave, so make it. Note
what wave 14 established: `response.go` was under an additive-only rule while WP40 owned it, and that
rule is now expired — WP40 has merged, so `writeJSON`'s signature is yours to change.

## Counters you may claim

No shared sequence — no migration, no `D-n`, no enum member. Confirmed against the tree.

## Scope

1. **Make success responses carry the request id.** `writeJSON(w, status, v)` takes no request, so
   the 19 `writeJSON` and 3 `writeBody` call sites that answer a 2xx emit a body with no `requestId`
   and no `X-Request-ID` header, while every one of the 50 `WriteErrorf` sites does. Decide the shape
   once and apply it uniformly — the obvious candidate is passing the id (or the request) to
   `writeJSON`/`writeBody` so the header is set by the writer rather than by each caller, which is the
   same move WP40 made for `X-DryRun` in `writeDryRun`. Read `response_test.go:141`'s existing
   position first — "body's requestId simply stays empty, which is fine — this pins the message, not
   the id" — because that comment is a claim that a test will have to change its mind about, and your
   change should make it possible to pin the id there too.

   Prove it with a test that hits a **success** response through the router and asserts the header is
   present — not one that calls `writeJSON` directly with a hand-built recorder. The defect is that the
   routing path drops it, and a direct-call test passes either way.

   Correct the `~224` figure wherever it is still quoted (WP31's package file and the README's wave-15
   queue line both carry it) — put the corrected count in your report, and say which files you
   corrected.

2. **`parseLogLine` and `wsParseLogLine` cut the same line differently.** `sessions.go:1845`'s
   `parseLogLine(raw []byte)` cuts `<RFC3339> <stream> `, so it returns the message without the stream
   prefix. `ws.go:793`'s `wsParseLogLine(text string, timestamps bool)` cuts only the timestamp, so
   its `Text` still carries a leading `stdout `. The same pod's log therefore renders one way over REST
   and another over the WebSocket. WP43 reported this and correctly declined to fix it outside its own
   files.

   Decide which spelling is right — the DTO's `dto.LogLine` and `docs/api.md`'s §13 framing are the
   arbiters, not the two implementations — and converge on one. The natural fix is one parser with two
   entry points rather than two parsers, since the `timestamps bool` branch in the ws half is the only
   real difference. Say in your report which spelling the spec wants and quote the line that says so.

## Rules that bind this package

- **Repo rule 6:** secrets are never returned raw — names, `sha256:` fingerprints, last-modified, and
  the value only from the audited reveal endpoint. `config.go` and the reveal path are yours this wave,
  so read the rule before touching a response body.
- **Repo rule 5:** `pods/exec` is write-equivalent — role-gated, every exec audited. `ws.go` is yours;
  do not move an exec's audit staging while restructuring its writers.
- **The stubs table is the route-coverage record.** Its two remaining rows are the query pair and they
  are the `deps.Collector == nil` branch, not unimplemented routes. If your change touches `query.go`,
  do not delete those rows to make a test pass.
- **`make lint` = `fmt vet lint-go openapi-check sha-check licenses-check`.** Run the whole thing, not
  `make lint-go`.

## Tests

`go test ./... -count=1` green and `make lint` green. `make e2e` is WP47's file this wave — if you run
it, run it with `E2E_PORT=<a free port>` and say that you did.

The load-bearing test is item 1's router-level header assertion. The orchestrator's mutation will be to
delete the header set inside the writer and confirm that test fails naming the missing header — so keep
the set in one place that a one-line mutation can remove, not duplicated at each call site.

## Definition of done

`internal/api` green, full `go test ./...` green, `make lint` green, item 1's corrected call-site count
reported, and item 2 resolved to one spelling with the spec line quoted.

## Hand forward

- The final `writeJSON` / `writeBody` signatures, since wave 16's handler work has to call them.
- Which log-line spelling won, so the next package that renders a log line knows the contract.
