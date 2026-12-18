# WP15 — `internal/api/dto` and `internal/version` tests: the last two Go packages with no test file

Wave 4 addendum. WP9/10/11 cover auth, kube, metrics, collector, lease, store and logx, but `go test ./...`
lists eleven Go packages and two of them have no owner in any package: **`internal/api/dto` (671 lines) and
`internal/version` (49 lines)**. Without them, Wave 4 ends with two packages still at zero. Small enough to
be one owner, and it is the last leaf in the wave.

## You own

- `internal/api/dto/*_test.go`
- `internal/version/*_test.go`

## You do not touch

- Any non-test `.go` file in either package — **read-only on the implementation.** Report bugs in
  `FOLLOW-UPS`; a source change is allowed only when your report names the exact lines and why the test
  could not pass without it.
- Every other package (`cmd/**`, `internal/api/**`, `internal/auth/**`, `internal/collector/**`,
  `internal/kube/**`, `internal/lease/**`, `internal/logx/**`, `internal/metrics/**`, `internal/store/**`),
  `web/**`, `e2e/**`, root files, `go.mod`, `go.sum`, `docs/**`.

## What to test — properties, not line count

**`internal/version`** — 49 lines, and contract 3's runtime proof. `docs/architecture.md`'s bar is that
"an unstamped binary that prints an empty version is a passing build that ships a broken artefact", and
`version.String()` exists specifically to make a *partially* stamped build visible (`"cmxweb unset
(unknown)"`) instead of printing a blank line. So test the stamping matrix, not just the happy path:
both set, version set / commit empty, version empty / commit set, both empty — and that each renders the
documented form rather than a blank or a half-string. These are the values the Makefile injects via
ldflags, so a regression here ships a silently-unversioned binary.

**`internal/api/dto`** — the response shapes for every endpoint in the spec. The valuable properties:
- **Field-level contract.** Every DTO's JSON shape as the spec documents it — field names, which are
  optional, which are omitted when empty (`omitempty` on a field the spec says is always present is a
  wire-breaking change a type-check cannot catch, only a marshalling test can).
- **The secret-redaction rule** (project rule 6: "Secrets are never returned raw. Only names, `sha256:`
  fingerprints, and last-modified"). Any Secret-bearing DTO must marshal the fingerprint and never the
  value. Assert that a value cannot leak through a DTO's JSON — this is the one property in this package
  worth being strictest about.
- **Validation and normalisation** on any request DTO: what it rejects, what it rewrites, and the
  pagination defaults (`docs/api.md` §1.4's limits) — a wrong default page size or an unbounded page is a
  production-class bug.
- **The `dry_run` / `confirmed` flags** the confirm-gate contract (`api.md` §1.7) depends on surviving a
  round-trip on the write-result DTOs.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/api/dto internal/version
go test ./internal/api/dto/ ./internal/version/ -count=1 -v
go test ./... -count=1
golangci-lint run ./internal/api/dto/... ./internal/version/...
go test ./internal/api/dto/ ./internal/version/ -count=1 -cover
```

Mutation-test at least two (one per package): break the implementation, confirm the test fails with a
message naming the defect, restore byte-identical (report the sha256 or the empty `git diff` proving it),
and confirm the mutation applied before reporting the result.
