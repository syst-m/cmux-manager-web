# WP37 — `internal/collector`: a rendered query is validated against the unrendered index, so `/stats` and `/metrics` answer 422

**Owner:** deep-coder · **Wave:** 13 · **Base:** `main` @ `c8479f0`

## What this is

WP28's follow-up queue, and it is a live production defect rather than a test-only one.

`Allowlist.Validate(query)` (`internal/collector/allowlist.go:149`) tests membership with
`a.LookupExpr(query)`, and `LookupExpr` (`:97-100`) reads `a.byExpr[normalizeExpr(expr)]` — an index
built at `:78-83` from `normalizeExpr(q.Expr)`, which is the **unrendered template**. The call path is
`internal/collector/named.go:24` → `Allowlist.Render(name, namespace, session)`, which substitutes the
namespace and session into that template and returns a *different string*, and then
`internal/collector/prometheus.go:173` and `:185` call `Allowlist.Validate(query)` on that rendered
string. It is never on the index, so it never validates.

So every templated named query returns `ErrNotAllowlisted`, and `queryFailure` maps that to **422
`validation_failed`** — which means `/api/v1/sessions/{name}/stats` and `/metrics` answer 422 in the
e2e run *and in production*, where §11.3 says a metrics problem should be a degraded 200.

The reason it is a design call and not a one-liner: **a query produced by `Render` is allowlisted by
construction** — its *name* is on the list — so re-checking its rendered text against a template-keyed
index is a category error, not a missing entry. Pick the fix that says so.

## You own

- `internal/collector/allowlist.go` — `Validate` (`:149`), `LookupExpr` (`:97`), and the index built at `:76-86`
- `internal/collector/named.go` — the `Render` call path at `:24`
- `internal/collector/prometheus.go` — the two `Validate` call sites at `:173` and `:185`
- `internal/collector/allowlist_test.go`, `internal/collector/named_test.go`, `internal/collector/prometheus_test.go`

## You do not touch

**Contested — another live package owns these right now:** `internal/api/middleware.go`,
`internal/api/ws_test.go` (**WP35**); `internal/api/leases.go`, `internal/api/audit.go`,
`api/openapi.yaml`, `internal/api/dto/dto.go` (**WP36**); `e2e/journeys/13-confirm-dialog.spec.ts`
(**WP34**).
**Deferred — a seam, owned by a later package this wave:** `web/src/api/client.ts`, `web/dist/**`
(**WP38**).

`internal/api/sessions.go` and `internal/api/query.go` are **not** yours this wave. If the fix needs a
change there — most likely in `queryFailure`'s error-to-status mapping — **quote the exact lines in
your report and change nothing.** The package is deliberately scoped so the fix lands in
`internal/collector` alone; if it cannot, say so rather than reaching into a file you do not own.

## Counters you may claim

No shared sequence — no migration, no `D-n` interpretation, no enum member. Confirmed against the tree
at `c8479f0`.

## Scope

1. **Reproduce it first, in a test, and show it failing.** A named query that is unambiguously on the
   allowlist, rendered through `Render`, then passed to `Validate` — assert it currently returns
   `ErrNotAllowlisted`. Quote that failing test's output in your report before you change the code.
   Without that, the fix is an assertion about a bug nobody demonstrated in this session.
2. **Fix the category error.** The options, and argue your choice rather than picking silently:
   - validate by *name* where the caller knows the name (`ValidateNamed(name, rendered)`), so
     `prometheus.go` validates the identity of the query rather than re-deriving it from text;
   - have `Render` return a typed value the collector can pass forward, making "was this rendered by
     the allowlist" a property rather than a lookup;
   - stop calling `Validate` on the `Render` path entirely (`prometheus.go:173`/`:185`), since `Render`
     already validated its arguments at `:114-118`, and keep `Validate` for the arbitrary-query path
     (`/api/v1/query`) where the caller really does supply raw text.
   The third is the smallest and the second is the most honest; whichever you take, the
   arbitrary-query path must keep rejecting non-allowlisted text exactly as it does now — that is
   api.md §11.2's first half and it is a security property, not a convenience.
3. **The §11.3 half.** Confirm what `/stats` and `/metrics` answer when the collector genuinely fails,
   and whether that matches §11.3's degraded-200 shape. If a real collector failure still surfaces as
   422, that is a second defect — record it in FOLLOW-UPS rather than silently expanding scope.
4. **Do not weaken the argument validation** at `named.go`/`allowlist.go:114-118`. Its comment names
   the attack it prevents (`{"} OR rate(x[5m])` turning a parameter into a query). Preserve it.

## Rules that bind this package

- **api.md §11.2** — the request carries a query string and *membership in the allowlist is what makes
  it legal*. Any fix that makes validation pass more often must still fail for text that is not on the
  list. Say in your report how you kept that assertion, with the test that proves it.
- **§11.3** — a broken metrics source is a degraded 200, not a 4xx. A validation error and a
  collection failure are different states and the status codes must keep distinguishing them.

## Tests

Table-driven over the allowlist: for every named query, `Render` then validate → must succeed; and a
set of non-allowlisted strings (including a rendered-looking query whose name is not on the list) →
must fail with `ErrNotAllowlisted`.

A vacuous version of this test calls `Validate` with the *template* string, which is the one form that
always passed. Require the test to go through `Render`.

## Definition of done

`make lint-go` and `go test ./... -count=1` green, `make cover` ≥ 70%, `make e2e` green in your
worktree with the `[WebServer] e2e/server: built …` line naming **your** worktree's `bin/cmxweb`.
Commit on your branch.

**Do not run `npm install` or `npm ci`** — `web/node_modules` in your worktree is a symlink to the main
checkout's copy.

## Hand forward

Whatever `Validate`'s signature becomes, `internal/collector`'s contract to `internal/api` is: *a
query the collector returns was validated by the allowlist, and a failure to validate is distinguishable
from a failure to collect.* Wave 14's contract seam will pin the status codes for both cases, so the
distinction has to exist in code before it can exist in the schema.
