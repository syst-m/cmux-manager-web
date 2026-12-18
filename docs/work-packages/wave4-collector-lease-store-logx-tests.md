# WP11 — `internal/collector`, `internal/lease`, `internal/store`, `internal/logx` tests

Wave 4. Four packages, 1,101 + 786 + 654 + 168 lines, all with **zero test files**. Grouped as one
owner because they are the four remaining untested Go packages and share no files with WP9 (`internal/auth`)
or WP10 (`internal/kube`, `internal/metrics`).

## You own

- `internal/collector/*_test.go`
- `internal/lease/*_test.go`
- `internal/store/*_test.go`
- `internal/logx/*_test.go`

## You do not touch

- Any non-test `.go` file in those four packages — **read-only on the implementation**. Report bugs in
  `FOLLOW-UPS`; do not fix them silently. A source change is allowed only when your report names the
  exact lines and says why the test could not pass without it.
- `internal/auth/**` (WP9), `internal/kube/**` + `internal/metrics/**` (WP10), `internal/api/**`,
  `cmd/**`, `web/**`, root files, `go.mod`, `go.sum`, `docs/**`.

## What to test — properties, not line count

**`internal/lease`** (highest value here — it is the lease-token rotation path, and `cmd/cmxweb` already
proved that unwired auth code ships silently):
- `NewIssuer` config validation, including the `--lease-rotation-grace` parse (`api.md` §8.2, default
  `15m`) and its error on a malformed duration.
- Issue → validate → rotate → revoke on the memory store: a fresh token validates, a rotated-from token
  validates *within* the grace window and fails *outside* it (test both sides of the boundary — this is
  the documented double-validity window and the one most likely to be off by a comparison), and a revoked
  token fails immediately whatever the grace window says.
- Token expiry, and that the subject a validated token yields names the lease it was issued for.

**`internal/store`** (v1.1 is Postgres; v1 is memory — test the memory driver that actually runs today):
- `Open` with `DriverMemory` and the error for an unknown driver, and the documented "no Postgres dep in
  v1" boundary.
- The repository surfaces the router reads: leases, audit entries, and anything with a
  pagination/filter contract (a wrong default page size is a real bug class).
- Audit records: that a write records actor, action, target, and the `dry_run`/`confirmed` flags the
  confirm-gate contract depends on.

**`internal/collector`** (the metrics pipeline behind every number the dashboard shows):
- The scrape/normalise path over fixture input: that a raw Prometheus-style sample set becomes the typed
  series the API's DTOs expose, with the units the spec names. Assert the mapping, not just "no error".
- Malformed and partial input — a response with missing labels, a non-numeric value, an empty body. A
  collector that panics on a bad scrape takes the whole dashboard down.
- The staleness/last-scrape bookkeeping the `/readyz` and freshness indicators read.

**`internal/logx`** (small, 168 lines, and every log line in the binary goes through it):
- Level parsing and the redaction rules. **This is the one to be strictest on**: the project rule is
  "secrets are never returned raw", and a logger that logs a token or a password value verbatim leaks it
  to stdout in every deploy. Test that the redaction covers the field names it claims to, and that a
  redacted value keeps its shape (`sha256:`-style fingerprint) rather than disappearing.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/collector internal/lease internal/store internal/logx
go test ./internal/collector/ ./internal/lease/ ./internal/store/ ./internal/logx/ -count=1 -v
go test ./... -count=1
golangci-lint run ./internal/collector/... ./internal/lease/... ./internal/store/... ./internal/logx/...
go test ./internal/collector/ ./internal/lease/ ./internal/store/ ./internal/logx/ -count=1 -cover
```

Mutation-test at least three properties (one per package where you can, `internal/lease`'s grace-window
boundary included): break it, confirm the test fails with a message naming the defect, restore
byte-identical, and confirm the mutation applied before reporting the result.
