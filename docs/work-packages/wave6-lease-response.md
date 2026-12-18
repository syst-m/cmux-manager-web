# WP20 — the lease `LeasesActive` gauge, the `weakETag` formula, and `recordAction`'s nil-Store ordering

Wave 6, sibling of WP19. Three findings, all reported by earlier waves and left unfixed because the reporting
package did not own the file. `internal/auth/**` is WP19's this wave; this package is the lease and response
half. All three are confirmed against `main`.

## You own

- `internal/lease/issuer.go`, `internal/lease/issuer_test.go` (and any other `internal/lease/*_test.go` your
  tests need to extend)
- `internal/api/response.go`, `internal/api/response_test.go`
- `internal/api/audit.go`, `internal/api/wiring_test.go`

## You do not touch

- `internal/auth/**` — **WP19's** this wave. Read-only.
- `internal/api/router.go`, `internal/api/leases.go`, `internal/api/users.go`, `internal/api/middleware.go`
  and every other `internal/api/*.go` not named above — **read-only.** You are changing two files in that
  package, not the package.
- `internal/metrics/**`, `internal/store/**`, `internal/kube/**`, `internal/collector/**`,
  `internal/logx/**`, `internal/version/**`, `cmd/**` — read-only.
- `web/**`, `e2e/**`, `Makefile`, `go.mod`, `go.sum`, root files, `docs/**`, `api/openapi.yaml`.

## Finding 1 — `LeasesActive` is set from a one-element slice

`issuer.go:429` `observe(l Lease, actor, reason string)` records the three lease families for **one** lease.
Its last line is:

```go
i.observeSet(l.SessionID, []Lease{l})
```

and `observeSet` (445) is documented as setting `cmxweb_leases_active{session}` **from a session's lease
set** — it counts the `ActiveAt(now)` members of the slice it is handed and `Set`s the gauge to that count.
Handed a one-element slice, it can only ever write **0 or 1**.

So every caller that routes through `observe` publishes a wrong gauge value: `Issue` (204), `Revoke` (282),
`Rotate` (334), and the expiry sweep (402). Only `List` (238) calls `observeSet` correctly, with the real
slice it just fetched. The effect: a session holding three active leases reports `1` after an issue and `0`
after revoking one of them, because the gauge is describing the lease that was just touched rather than the
set it is documented to describe.

Fix it so `observe` publishes the session's actual lease set rather than synthesising a one-element slice.
The shape is yours to choose — `observe` taking the set as a parameter, or `observe` fetching it — but note
the constraint: `Revoke` and `Rotate` have the post-mutation set available at the call site already, and the
sweep is inside `Expire`, which is iterating the set. Say which shape you chose and why, and check that the
fix does not turn every `Issue` into an extra store read on the hot path.

## Finding 2 — `weakETag` hashes content; api.md §1.5 specifies generation + content

`docs/api.md:71`:

> Cacheable GETs return a weak `ETag` (**informer generation + content hash**); `If-None-Match` with a match
> yields a bare **304**.

`internal/api/response.go:102` `weakETag(body)` hashes the body bytes only, and `writeBody` (77) uses it for
every non-streaming response. The doc comment at 68-75 argues the case for content-only well ("the rule is
one implementation rather than one per endpoint"), and it is a coherent design — but it is not the specified
one, and the spec's formula is what `internal/kube` already implements separately (`Client.ETag`, which the
sibling test `TestETagIsTheGenerationAndResourceVersion` pins as generation + resourceVersion).

So the repo has two ETag formulas with different inputs, and only one of them matches the spec. Decide which
the project wants and make the two agree — either `weakETag` takes the generation as well as the body, or the
spec's §1.5 wording is corrected to match the code. **Do not silently pick one**: state the decision and the
reasoning in the commit message, and if you change `weakETag`'s signature, update every caller and say how
many there were. A test that pins the chosen formula is required — the current suite does not pin it at all,
which is how the two drifted apart.

## Finding 3 — `recordAction` counts the metric before it checks for a store

WP16's `recordAction` in `internal/api/audit.go`:

```go
func (r *Router) recordAction(req *http.Request, ev logx.AuditEvent) {
    metrics.IncAction(ev.Action, ev.Actor, ev.Session)
    if r.deps.Store == nil {
        return
    }
    ...
}
```

The metric increments unconditionally; the audit append is gated on a non-nil store. In a nil-Store
configuration the counter therefore counts actions the audit log never carries — which is precisely the drift
`registry.go:71`'s "matches the audit event's action field exactly" contract exists to prevent. WP16
acknowledged this as their own nit rather than a bug.

Decide it deliberately rather than by reflex: either the metric should also be gated (so the two sinks agree
in every configuration), or the contract's wording should be read as applying only to configurations that have
a store. Whichever you choose, add the test that pins it — a nil-Store request must produce a provably
consistent pair of sinks.

## The bar

Finding 1 is directly provable: write a test that issues two leases for one session and asserts the gauge
reads 2 — it fails today with `1`. Capture that failure before the fix. Findings 2 and 3 are decisions with
tests attached; the deliverable is the stated decision plus the test that pins it, not the line count.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/lease internal/api
go test ./internal/lease/ ./internal/api/ -count=1
go test ./internal/lease/ -count=5 -race
go test ./... -count=1
golangci-lint run ./internal/lease/... ./internal/api/...   # not `make lint-go` — it can exit 0 silently
make cover
```

Report per-package coverage for `internal/lease` and `internal/api`, not just the total.
