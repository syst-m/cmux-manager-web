# WP18 — two flaky tests in the merged tree: both assert on async state without waiting for it

Wave 5 cleanup. The Go coverage gate is green at 79.7%, and the remaining defect in the merged tree is not a
coverage gap — it is two tests that fail intermittently. Both were captured with their failure text, so this
package is fixing known failures, not chasing a rumour.

| Test | File | Captured failure |
|---|---|---|
| `TestGenerationCountsDeltas` | `internal/kube/client_test.go:361` | `Generation() is 0 after Start synced one object; the initial LIST must be counted` |
| `TestLeaseSweepErrorDoesNotStopTheSweep` | `cmd/cmxweb/sweep_test.go:252` | `sweep success lines = 0, want 1` |

Observed frequency, from six full-suite runs: the kube test failed in 2 of 6, the sweep test in 1 of 6. Both
pass when their package is run alone, which is what makes them flaky rather than broken.

## You own

- `internal/kube/client_test.go`
- `cmd/cmxweb/sweep_test.go`

## You do not touch

- **Any non-test file.** `internal/kube/client.go`, `cmd/cmxweb/main.go`, `internal/auth/**`,
  `internal/api/**`, `internal/lease/**` and every other implementation file are **read-only.** These are
  test bugs; if either turns out to be a product bug instead, stop and report it rather than changing
  production code.
- `web/**`, `e2e/**`, `Makefile`, `go.mod`, `go.sum`, root files, `docs/**`, `api/openapi.yaml`.

## Flake 1 — `TestGenerationCountsDeltas`

The test's own comment shows the author knew the constraint:

```go
// The counter is sampled before the write and then polled: watch delivery is asynchronous, so
// the delta lands after the API call returns rather than inside it.
before := client.Generation()
...
await(t, "a create delta to reach the informer", func() bool { return client.Generation() > before })
```

Every assertion from line 370 onward is correctly wrapped in `await(...)`. **The first one is not:**

```go
client, cs := startedTestClient(t, Config{}, podWith(DefaultNamespace, "sess-one", nil))
if gen := client.Generation(); gen == 0 {
    t.Error("Generation() is 0 after Start synced one object; the initial LIST must be counted")
}
```

Line 364 reads `Generation()` immediately after `startedTestClient` returns. Read
`internal/kube/client.go`'s `Start`/`Generation` pair and establish which of the two it is, then fix it
accordingly — the two candidate causes need opposite fixes and picking the wrong one produces a test that
passes for the wrong reason:

1. **The test is at fault** — `startedTestClient` returns before the informer's initial LIST has been
   counted, so the assertion races the very thing it checks. Fix: wrap the first assertion in the same
   `await(...)` the rest of the test uses.
2. **`startedTestClient` is at fault** — it does not actually wait for `HasSynced` before returning, so
   every test in the file inherits the race and line 364 is just the one place that happens to notice.
   Fix: make the helper sync properly. This is the better fix if it is true, because it repairs the whole
   file rather than one line — but it is a helper change, so say which you found and why.

Do not "fix" it by raising a timeout or adding a `time.Sleep`. An `await` with a poll is the fix; a sleep is
a slower version of the same bug.

## Flake 2 — `TestLeaseSweepErrorDoesNotStopTheSweep`

The test sets `flaky.putsFailing = 3`, starts the sweep, waits for the lease to expire, then counts log
lines:

```go
waitForSweep(t, logs, "...", func() bool {
    got, err := iss.Get(context.Background(), l.ID)
    return err == nil && got.State == lease.StateExpired
})
if got, want := countLines(logs, `msg="lease sweep failed"`), 3; got != want { ... }
if got, want := countLines(logs, `msg="lease sweep"`), 1; got != want { ... }
```

The race is in what the wait condition watches versus what the assertions count. `runLeaseSweep` does:

```go
n, err := issuer.Expire(ctx)
switch {
case err != nil:  logger.Warn("lease sweep failed", ...)
case n > 0:       logger.Info("lease sweep", ...)
}
```

`Expire` commits the state change to the store **before it returns**, and the log line is written **after**
it returns. So there is a window where `iss.Get()` already reports `StateExpired` — releasing `waitForSweep` —
while the `logger.Info` call has not executed yet. The test then counts 0 success lines and fails.

Fix: make the wait condition the thing actually being asserted. The test's real proposition is "the log
contains one success line and three failure lines", so the poll should watch the log content, not the store
state — e.g. wait until `countLines(logs, `msg="lease sweep"`) == 1`, then assert the failure count. That
removes the window instead of narrowing it.

While you are in the file, check the sibling tests for the same pattern rather than fixing only the one that
happened to fail: `TestLeaseSweepExpiresLeasePastDeadline` and `TestLeaseSweepStopsOnContextCancel` may share
it, and a flaky test usually has siblings.

## The bar: prove the fix, not just the pass

A flaky test cannot be verified by running it once and seeing green. So:

1. Reproduce first — run each package repeatedly (`-count=20`, or a loop) **before** changing anything and
   report the failure rate you actually observe. If you cannot reproduce a failure in 20 runs, say so rather
   than assuming your edit fixed something.
2. Apply the fix.
3. Run each package `-count=20` again, plus `-race`, and report the result. Zero failures is the requirement.
4. Confirm the tests still assert what they claimed to. For the kube test the proposition is "the initial
   LIST is counted"; for the sweep test it is "three failures then one success". A fix that weakens the
   assertion to make it pass is not a fix — say explicitly what each test asserts after your change.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/kube cmd
go test ./internal/kube/ -count=20
go test ./cmd/cmxweb/ -count=20
go test ./cmd/cmxweb/ -count=5 -race
go test ./... -count=1
golangci-lint run ./internal/kube/... ./cmd/...
make cover
```

Report the pre-fix and post-fix failure counts side by side — that table is the whole deliverable.
