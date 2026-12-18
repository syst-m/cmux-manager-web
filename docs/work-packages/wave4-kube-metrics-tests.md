# WP10 — `internal/kube` and `internal/metrics` tests

Wave 4. Two packages, 997 and 462 lines, both with **zero test files**. Grouped because both are small
enough for one owner and neither shares a file with the other.

## You own

- `internal/kube/*_test.go`
- `internal/metrics/*_test.go`

## You do not touch

- Any non-test `.go` file in either package — **read-only on the implementation**. Report bugs; do not
  fix them silently. If a test cannot pass without a source change, name the exact lines in
  `FOLLOW-UPS` and ask.
- `internal/api/**`, `cmd/**`, `web/**`, root files, `go.mod`, `go.sum`, `docs/**`.
- `internal/auth/**`, `internal/collector/**`, `internal/lease/**`, `internal/store/**`,
  `internal/logx/**` — WP9 and WP11 own those in this wave.

## What to test — properties, not line count

**`internal/kube`** (the informer cache every read path is built on):
- `NewWithClientset` over a fake clientset — the documented seam for building a Client without a
  cluster. `Start` syncing, and what a read does *before* sync (this is what makes `/readyz` answer
  503, so it is load-bearing for the Deployment's readiness gate).
- The list/get surface: sessions from the labelled objects, and specifically the **label selector** —
  which labels make an object visible as a cmux/orca machine, and that an unlabelled pod is not.
- The `Config` validation (`Namespace`, `Resync` defaults) and the error paths.
- Anything the `docs/deployment.md` §6.1 house-label contract implies about what the client filters on.

**`internal/metrics`** (the `/metrics` exposition, contract 4):
- The `cmxweb_` family names and their label sets, exactly as `docs/observability.md` §1 documents them.
  Assert the *names and labels*, not just that a body is non-empty — a renamed metric silently breaks
  every dashboard and alert rule.
- The `route_group` label on `cmxweb_http_requests_total` coming from the route table's group (the
  table is documented as the single source for both "which gate" and "which series").
- Counter/gauge/histogram behaviour through the registry, and the middleware's recording on 200/401/404.
- That a request's cardinality is bounded — an unbounded label (a raw path, a token value) is a
  production-class bug, so assert the label set is closed.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/kube internal/metrics
go test ./internal/kube/ ./internal/metrics/ -count=1 -v
go test ./... -count=1
golangci-lint run ./internal/kube/... ./internal/metrics/...
go test ./internal/kube/ ./internal/metrics/ -count=1 -cover
```

Mutation-test at least two properties (one per package): break the thing, confirm the test fails with a
message naming the defect, restore byte-identical, and confirm the mutation applied before reporting it.
