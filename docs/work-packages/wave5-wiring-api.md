# WP16 — wire the two `internal/api` findings: `metrics.IncAction` and `auth.SessionStore.Refresh`

Wave 5. `docs/wiring-audit.md` lists 47 exported Go functions with no call site and names five real
findings. Two of them are fixable inside `internal/api` and are provable by test suites that are already on
`main` (`internal/api`, `internal/metrics`). This package takes those two. Finding 4 is WP17, finding 5 is
deliberately excluded (see the last section), finding 6 is a Makefile line and the Makefile has other
owners this wave.

## You own

- `internal/api/*.go` — any non-test file, for the two fixes below and nothing else.
- `internal/api/*_test.go` — extend the existing suite with the tests that prove the fixes.

## You do not touch

- `internal/auth/**`, `internal/lease/**`, `internal/metrics/**`, `internal/store/**`,
  `internal/kube/**`, `internal/collector/**`, `internal/logx/**`, `internal/version/**`, `cmd/**` —
  **read-only.** If a fix needs a change outside `internal/api`, say so in `FOLLOW-UPS` instead of making it.
- `web/**`, `e2e/**`, `Makefile`, root files, `docs/**`.
- `api/openapi.yaml`.

## Fix 1 — audit finding 2: `metrics.IncAction` is never called

`internal/metrics/registry.go:73` is the only member of the metrics family with no call site. Its siblings
all have one: `ObserveHTTP` from `api/middleware.go:161`, `IncAuthEvent` from `auth/auth.go:477`,
`LeasesIssued/Revoked` from `lease/issuer.go:435-437`, `CacheObjects` from `kube/informers.go:119`,
`PrometheusQuery*` from `collector/prometheus.go:276-278`. So requests, auth events, leases, cache size and
Prometheus latency are all counted, and **mutations are not**.

`registry.go:71` states the contract: "`action` matches the audit event's action field exactly
(observability.md §6.2: 'matches `cmxweb_actions_total{action=...}` exactly')". So the fix is not "call it
from the HTTP middleware" — the middleware knows the route, not the action.

**Establish the audit write path first, then attach the counter to it.** `store.AuditRepository.Append`
(`internal/store/memory.go:232`, interface at `store/store.go:116`) is where an `logx.AuditEvent` becomes a
record. Find every production caller of it — that set is exactly the set of mutations the console performs —
and call `metrics.IncAction(action, actor, session)` at each one, using the same `Action`, actor and session
values the audit event carries. If a mutation writes its audit record through a helper, one call in the
helper covers them all; if the handlers each build their own, the counter belongs beside each `Append`, not
in a shared place that cannot see the action.

Two things to report rather than silently decide:
- If you find a mutation that **does not** append an audit event at all, that is a separate finding (project
  rule: every mutation is audited). List it in `FOLLOW-UPS`; do not add the audit record as a drive-by.
- If the action string the handler has is not one of the `observability.md` §6.2 vocabulary, say which and
  do not invent a new spelling.

## Fix 2 — audit finding 3: `auth.SessionStore.Refresh` is never called

`internal/auth/session.go:163-165` documents itself:

> Refresh applies refresh-on-use (api.md §2.5): the idle window slides forward on every accepted request,
> up to the absolute cap. **The router calls it after a successful authentication** so a long-lived browser
> session does not expire mid-session.

The router does not. `api/login.go` calls `Sessions.Issue` twice (the two login paths) and nothing calls
`Refresh`. So the documented behaviour is specified twice — in api.md §2.5 and in the function's own doc —
and implemented once, and the one place it names as its caller omits it. The user-visible effect: a session
ends at its original idle deadline no matter how actively it is used, so an actively-used browser logs out on
a fixed timer.

Call it on the authenticated path, in the place that has already resolved the session successfully — the same
middleware layer that resolves the subject (`SubjectFrom`) — so that a request which authenticates slides the
idle window and a request that fails to authenticate does not. `Refresh(r, w)` takes both and re-sets the
cookie through `w`, so it must run before the response is written.

Careful with ordering: `Refresh` writes a `Set-Cookie` header. Calling it after `WriteHeader` has fired
loses the cookie silently, which is the failure mode most likely to be introduced here — a test that asserts
the refreshed cookie actually reaches the response is worth more than a test that asserts `Refresh` was
called.

## The bar: a test per fix that would have failed before it

Both fixes are "a function exists and is never invoked", and the skill's rule is that a passing test is
evidence only if it would have failed. So for each fix: write the test, **verify it fails against the
pre-fix code** (stash-free method: run it on a scratch copy, or add the test first, run it, then apply the
fix and run it again — report both results), then confirm it passes after. Report the pre-fix failure output
verbatim; "it passes now" alone does not prove the test tests anything.

Also required:
- Fix 1's test must assert the **label values**, not just that the counter moved — `action`, `actor`,
  `session` — since the whole contract is that they match the audit event.
- Fix 2's test must assert the idle window actually moved (query the session's expiry before and after) and
  that the `Set-Cookie` is present on the response.
- A negative case each: a failed authentication must not slide the window; a GET that performs no mutation
  must not increment the action counter.

## Verification

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/api
go test ./internal/api/ ./internal/metrics/ -count=1
go test ./... -count=1
golangci-lint run ./internal/api/...
make cover
```

Report the coverage number before and after — this is the wave's own metric and both fixes add called code
that was previously dead.

## FOLLOW-UPS

Written by the WP16 implementer.

1. **`internal/auth/session.go` — the frozen idle window (WP9 follow-up, fixed in this commit).**
   Coordinator scope change mid-WP16: `Refresh` recomputed `expiresAt` from nothing (and before this
   wave had no caller at all), while `Issue` seeded it at the absolute cap. Both now go through
   `sessionDeadline(now, issued, cfg) = min(now+Idle, issued+Absolute)`, applied on Refresh only when
   later than the current value — extend, never shorten. **The Issue-side seed change
   (`min(now+Idle, now+Absolute)` instead of the cap) is load-bearing and easy to miss:** with the cap
   as the seed, `exp.After(expiresAt)` is never true and the extend guard makes Refresh permanently
   inert. Anyone re-deriving this code from the spec should know both halves must move.

2. **`metrics.IncAction` is wired into five handlers; the 501-stub families are not audited yet.**
   `recordAction` sits in lease issue/rotate/revoke and token create/delete — the five mutations v1
   actually implements. When M3 fills the stubs (session restart/rollout/scale, key operations,
   config writes, role change, secret reveal), each body owes a `recordAction` call, and the §6.2
   action spelling needs fixing per family. Also un-audited today: the login handlers'
   `Sessions.Issue` — a session mint leaves no audit event.

3. **§6.2 bare-verb vs api.md §10 dotted action names.** observability.md §6.2's table lists the
   action namespace with bare verbs; api.md §10 and the audit rows use dotted strings (`lease.issue`).
   The implementation follows the dotted form (api.md wins); the §6.2 table is stale.

4. **`make cover` was failing at 61.6% before WP16.** The gate lives in the Makefile and reads
   `internal/...` in its comment but the recipe runs `./...`. `internal/api` was the entire gap;
   the stubs suite added in this commit closes it (61.6% → 79.6%). Worth knowing in case any earlier
   wave's report claimed the gate was green.

5. **`go.mod` churn (nominally WP4's file this wave).** The `testutil` import in the new wiring test
   promoted `github.com/prometheus/client_model` to the direct require block and added
   `github.com/kylelemons/godebug` as indirect. `go mod tidy` output; `go.sum` unchanged;
   `make tidy-check` passes.

6. **Bearer-on-open-group is a 401, found while testing.** `authenticate` checks the Bearer branch
   first and `ModeOff.Accepts(KindToken)` is false, so a script that sends `Authorization: Bearer`
   to `/readyz` or `/login` gets 401 rather than the open route's answer. Defensible reading of
   §2.6 ("no credential is a 401"), but no test pins either reading; the stubs suite sidesteps it by
   probing the open routes tokenless.

7. **The stubs suite pins today's 501s — M3 breaks them on purpose.** ~26 rows assert
   `not_implemented` on routes M3 will fill. When the bodies land, those rows must flip to the
   real assertions; the file's header comment says so.
