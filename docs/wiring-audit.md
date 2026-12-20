# Wiring audit — exported Go functions that exist but are never called

Added in Wave 4, alongside the test packages. It exists because the two bugs this project has already
shipped and fixed were both found by *reading*, not by testing: `POST /api/v1/login/local` was gated so
it was unreachable in every auth mode (`3ef5c9b`), and `auth.TokenStoreFromSecretData` existed with no
caller, which left `--auth=token` authenticating nobody in any deploy (`5142de1`). Both are the same
shape — **code that is correct, complete, and never invoked.** A test suite is the durable fix; this
audit is the immediate one, and it is the part of "ensure the codepaths are properly wired up" that a
test suite cannot answer on its own.

## Method

Every exported `func` in `internal/` and `cmd/` (190 unique names, test files excluded from the
definitions), counted for call sites — `.Name(`, `pkg.Name(` or bare `Name(` — across all production
sources, minus the definitions themselves. A name with no call site is then classified by reading its
doc comment, because that is where this codebase records an intentional deferral and stays silent about
an accident.

**46 exported functions have zero call sites.** Most are not bugs. The findings are the remainder.

> **Re-derived 2026-12-20** at `7d3a161`, by re-running the method above rather than editing the
> prose: 67 production `.go` files under `internal/` and `cmd/`, 190 unique exported func names
> (unchanged), and 46 with zero call sites — down from the 47 this section was written with. The one
> that closed is `metrics.IncAction`, now called from `internal/api/audit.go:91`; `internal/metrics`
> no longer appears in the per-package breakdown at all. Findings 2 and 3 are therefore both closed
> — the WP16 work they were marked "in progress with" has merged and the call sites exist
> (`audit.go:91` for `IncAction`, `internal/api/router.go:193` for `Sessions.Refresh`). The count
> moved by one because the two findings that were *open* here were both assigned to WP16 and both
> shipped; the remaining 46 are the not-findings categories below plus finding 1, which is still open
> for the reason given there.
>
> Method note, since the first re-derivation got this wrong and produced 0: counting bare
> identifiers inflates usage badly in this codebase, because the doc comments name each other —
> `// Foo is called by Bar` registers a use of both. The method above counts call *syntax*
> (`Name(`) and subtracts the definitions, which is the only way to separate a call site from a
> mention.

## Findings — spec'd behaviour whose implementation exists and is never invoked

Ranked by what they cost a user, not by how interesting they are.

**1. The three WebSocket endpoints answer 501, while the SPA ships a terminal and a live log view.**
`internal/api/ws.go:13` — "All three answer 501 in M2." The web side is built: `web/src/components/Terminal.tsx`
on `@xterm/xterm` + `@xterm/addon-fit`, a `TerminalPage`, and a `Logs` page. So the terminal and streaming
logs are **UI-complete and server-absent** — the largest single reason the console is not yet usable
end-to-end, and the reason `kube.Exec`, `kube.PodLogs`' streaming path and `lease.Issuer.ResolveToken`
(documented as answering the WS-PTY handshake's auth question) have no caller. Everything else in this
list is smaller than this.

**2. `metrics.IncAction` is never called — contract 4's per-action counter is unwired.**
*Closed — WP16 merged. Called at `internal/api/audit.go:91`, so a mutation now counts as well as
being written to the audit log. Verified by call-site grep, not by the commit message.*
`internal/metrics/registry.go` documents it as "counts a completed mutation; `action` matches the audit
event's action field exactly". `ObserveHTTP` is called from `api/middleware.go:161` and `IncAuthEvent`
from `auth/auth.go:477`, so requests and auth events are counted — but a mutation is written to the audit
log and never counted. Any dashboard or alert on the action series reads zero forever.

**3. `auth.SessionStore.Refresh` is never called — api.md §2.5's refresh-on-use does not happen.**
*Closed — WP16 merged. Called at `internal/api/router.go:193` on the authenticated path, which is
the call site the WP9 section argued was required (wiring it into the middleware, not just into
`api/login.go`, so every authenticated request slides the idle window rather than only logins).*
Documented as "applies refresh-on-use (api.md §2.5): the idle window slides forward on every accepted
[r request]". `api/login.go` calls `Sessions.Issue` (twice, the two login paths) and nothing calls
`Refresh`. So a session ends at its original idle deadline no matter how actively it is used — an
actively-used session still logs the user out on a fixed timer.

**4. `lease.Issuer.Expire` is never scheduled — so `StateExpired` is never reached in a running server.**
*Fixed by WP17 (`6806733`); see that package's section below for the wiring and a metrics bug it exposed.*
`lease/lease.go:76` is explicit: StateExpired is "Set by the expiry sweep, **not inferred at read time**".
`issuer.go:364` implements the sweep and nothing calls it — no goroutine, no ticker, no per-request
sweep. A state the model says is only ever set by a sweep that never runs is a state that never happens.
The doc comment at `issuer.go:369` names its own caller ("main.go runs it on a ticker") and main.go had one
`go func`, the listener serve loop — so reading the function said it was wired and only reading main.go said
it was not.

**5. `api/response.go:76` builds ETags from content only; api.md §1.5 requires generation + content.**
`response.go:22` quotes the spec — a weak ETag "built from the informer generation + content hash" — and
`kube/client.go:266` `Generation()` is documented as "the first half of an ETag (api.md §1.5)". The
implementation is `tag := weakETag(body)`: the content half only. The file's own comment says a handler
that computes its own ETag "gets that wrong" — and this is the one place it is computed differently from
the documented rule. Lower severity than 1–4 (304 caching still works) but it is a spec divergence in the
shared writer, not in a caller.

**6. `generate.py --check` exists and no gate runs it — `dto.go` can drift from the spec undetected.**
Found while verifying WP15. The Makefile gates freshness for seven generated or derived artefacts —
`openapi-check`, `sha-check`, `licenses-check`, `dist-check`, `palette-check`, `first-paint-check`,
`render-check` (plus `tidy-check`) — and `internal/api/dto/generate.py` implements exactly the matching
`--check` mode for the eighth, the 671-line generated `dto.go`. **Nothing invokes it**: not `make lint`
(`Makefile:135` = `fmt vet lint-go openapi-check sha-check licenses-check`), not `make verify`, not
`.github/workflows/ci.yml`. So `dto.go` is the one generated artefact in this repo with a checker that is
never run — the same shape as the `TokenStoreFromSecretData` bug at the top of this file. Hand-edit
`dto.go`, or edit `openapi.yaml` without re-running the generator, and CI stays green. Fix is one line in
`make lint`; it also would have caught finding 7 below without an agent finding it.

## Not findings — the three categories that account for the other 42

- **Interface satisfaction (3)** — `collector/prometheus.go`'s `MarshalJSON`, `UnmarshalJSON`, `Unwrap`.
  Called through `json.Marshaler`/`json.Unmarshaler`/`errors.Unwrap`, so there is no textual call site.
  A grep-based audit cannot see these; they are false positives by construction.
- **Documented future-milestone owners** — the `internal/kube/write.go` cluster (`PatchSecret`,
  `DeletePod`, `RolloutStatefulSet`, `PatchConfigMap`, `ConfigMapDataPatch`, `SecretStringDataPatch`,
  `StatefulSetReplicasPatch`) is named in `api/config.go:163` as the path "**M3 owns**", and
  `auth/oidc.go`'s `Client` says it exists "so M3's exchange and userinfo calls reuse the CA pin".
  `auth/local.go`'s `HashPassword`/`SetUsers` and `lease.NewWithToken` are provisioning/v1.1/test seams.
  These are built ahead of their callers on purpose, and say so — which is exactly what distinguishes
  them from the `TokenStoreFromSecretData` bug, which said nothing.
- **Accessors and single-word aliases** — `api/router.go:Deps()`, `kube/client.go:Clientset()`,
  `kube/client.go:Informers()`, `collector/prometheus.go:Config()`, `auth/routes.go:GroupFor()`,
  `auth/mode.go:MustParseMode()`, `auth/local.go:LoadSecret()`, `collector/allowlist.go:Names()`,
  `collector/prometheus.go:SetCacheTTL()`, `api/middleware.go:RequestID()`. Public surface kept for
  completeness. One is worth a second look: `MustParseMode` documents itself as "the flag-wiring form…
  which is what main.go wants", and `cmd/cmxweb/config.go` parses the flag a different way.

`SessionStore.Clear` is **not** a finding: `docs/api.md:189` states "a 401 is an error state, not a
logout", and the spec has no logout endpoint — so an uncalled cookie-clear is spec-consistent.

## What happens to this list

Findings 2–5 are small, well-scoped fixes and each one needs a test that would have failed before it —
which is the same requirement the Wave 4 test packages carry. They are Wave 5 work, sequenced after the
Wave 4 branches merge so the fixes land inside tests that can prove them. Finding 1 is not a fix; it is
the M2 WebSocket implementation, and it is the largest remaining piece of the milestone.

---

## Findings reported by the Wave 4 packages

The user's brief for the testing work was that the framework double as "a further litmus test to find
additional bugs and misconfigurations". This section collects what the packages report as they land —
each entry is a defect the package's own tests prove, with the fix's owner named.

**From WP13 (component tests, slice A — merged in `1e195d0`):**

- **Fixed:** `web/src/lib/format.ts:12` — `compact()`'s millions branch returned `$${trim1(n/1e6)}M`
  while the K and B branches return bare figures, contradicting the function's own doc comment
  (`1,284 / 12.9K / 4.2M`). So a stat tile showed `12.9K` for thousands and `$4.2M` for millions. The
  `$` is gone; `web/dist` rebuilt in the same commit. WP14 did ship the pin — but its branch predated
  `7e72621`, so `format.test.ts` asserted `'$2.5M'` and merging it broke main's suite one test.
  Corrected to the audit's wording (`'1M' / '2.5M' / '4.2M' / '-2.5M'`) in the WP14 merge follow-up.
- **Open, by-design candidates for review:** `SegmentedBar` sums `total` over *all* segments but renders
  only the first four, so a five-segment bar's visible flex shares do not fill the row. `ErrorPanel`
  prints the message twice for a plain `Error` (the div and the `.code` span both fall back to
  `errorName`'s rendering).
- **Doc drift — resolved:** `docs/design.md:236`'s StatTile example showed `$4.2M`, inconsistent with
  the code's documented contract. Corrected to `4.2M`.

**From WP10 (`internal/kube` + `internal/metrics` tests — merged in the same wave):**

- **Open:** `internal/metrics/registry.go:36` — the docstring says "304 is a 2xx for alerting purposes"
  and the switch below returns `"3xx"`. The test pins the shipped value (the §1.2 help text and §7's
  alerts query the label as served, so the comment is what drifted). One-line fix.
- **Open, doc bug:** `docs/observability.md` §7's alerts query `route_group="api"`, but §1.1's vocabulary
  is `open|metrics|app`. **No alert can match** — every alert rule in the doc targets a label value the
  binary never emits. `registry_test.go` now spells out the §1.1 set so the drift is visible in a test.
- **Open, real bug:** `internal/api`'s `podRuntime` discriminates session workloads with
  `strings.Contains(name, "cmux")` over `app.kubernetes.io/name`. The manager's **own** pod carries
  `app.kubernetes.io/name: cmux-manager-web`, so the manager matches the discriminator written to exclude
  it — the naive substring matches three pods where the documented `in (cmux-dev, orca-dev)` selector
  matches two. `cache_test.go`'s `TestHouseLabelsSayWhichObjectsAreMachines` pins the set.
- **Open, worth a decision:** a malformed kubeconfig does not always error — `clientcmd` tolerates
  `hello: world` and yields an empty `rest.Config` instead of an error. Decide whether a kubeconfig that
  names no cluster should be fatal; `TestRESTConfigNamesTheBrokenFile` needed genuinely unparseable
  content to reach the diagnostic.

**From WP15 (`internal/api/dto` + `internal/version` tests — merged in `5ca9712`):**

- **Fixed:** `internal/api/dto/generate.py:124` — `Generator.struct()` accepted a `required` parameter and
  never read it, so **every** generated field took `,omitempty` regardless of the spec. The case that
  proves the damage: `ScaleRequest{replicas: 0}` — the hibernate path, where 0 and 1 are the only legal
  values — marshalled to `{}`, dropping the single field the request exists to carry. Same class for
  `totalCount: 0`, `ready: false`, `dryRun: false`. Required fields now take the bare tag and only
  optional ones keep `,omitempty`; `dto.go` regenerated in the same commit.
  Verified independently of the agent's report: `python3 internal/api/dto/generate.py --check` (full parse
  layer, PyYAML present) reports `ok: internal/api/dto/dto.go matches api/openapi.yaml`, so the committed
  file is byte-identical to what the fixed generator derives from the spec — not merely plausible.
  Note for future sessions: run repo Python **without** `-I`. Isolated mode ignores the user
  site-packages where PyYAML lives, and `generate.py` hard-exits 1 there instead of degrading, which reads
  as "the generator is broken" when only the invocation is.
- **Open, spec-side:** five paginated schemas in `api/openapi.yaml` declare no `required` list —
  `LeaseListResponse`, `UserListResponse`, `TokenListResponse`, `AuditListResponse`,
  `ConfigHistoryResponse` — so their `nextCursor` and `totalCount` still take `,omitempty`.
  `docs/api.md:66` states flatly that "responses carry `nextCursor` (null when exhausted) and
  `totalCount`", with no per-endpoint exception, and `SessionList` and `EventList` do declare all three
  fields required. So the same contract is enforced on two list shapes and dropped on five: for those five,
  an exhausted page omits `nextCursor` entirely instead of sending `null`, and an empty list omits
  `totalCount` instead of sending `0`. This is not a generator bug — the generator now honours `required`
  faithfully — it is the spec not filling the list in. One-line-per-schema fix in `openapi.yaml`, then
  regenerate.
- **Observation, not yet a finding:** the first `go test ./... -count=1` after this merge reported
  `FAIL github.com/syst-m/cmux-manager-web/internal/kube`; the identical command passed on every
  subsequent run (a full-suite rerun, five consecutive single-package runs, and one under `-race`). The
  failure text was lost to the log flood before it could be captured, so it is recorded as an unreproduced
  flake rather than a defect. Worth a look if it recurs — CI runs `go test ./... -count=1` without
  `-race`, so a genuine race in the informer-backed fixtures would surface here first.

**From WP9 (`internal/auth` tests — merged in `89bccd5`, 110 test functions, 97.0% of the package):**

- **Open, real bug:** `internal/auth/oidc.go:359` — a single-string `aud` can never decode.
  `Claims.Audience` is `[]string` (oidc.go:246), so `json.Unmarshal(raw, &claims)` returns
  `cannot unmarshal string into Go struct field Claims.aud of type []string` for a token like
  `{"aud":"my-client"}`, and the function returns on that line. The string-or-array normalisation written
  *below* it (362-371, with its own comment: "aud is a string or an array (RFC 7519 §4.1.3); re-decode just
  that field to cover both") is therefore unreachable for the exact case it was written for. RFC 7519
  §4.1.3 permits both spellings and single-string is common, so **any IdP emitting a string audience fails
  `Verify`** — the array form works, which is why it passes in the environments that use array audiences.
  Fix is a `type Audience []string` with an `UnmarshalJSON` that accepts both, not a reordering of
  `decodeJWTPayload`. Pinned by `TestVerifyStringAudienceIsRejected`, which documents the current behaviour
  so the fix has to be made deliberately.
- **Fixed by WP16, extended here:** finding 3 (`SessionStore.Refresh` has no caller). WP9 adds the detail
  that the function is broken *independently* of its missing caller: `session.go:178` computes
  `exp := sess.issued.Add(s.cfg.Idle)`, and `issued` never changes after `Issue`, so the expression is a
  constant for the session's life. It can only pull `expiresAt` down from `issued + Absolute` (7d) to
  `issued + Idle` (12h) and freeze — it never moves forward, so "the idle window slides forward on every
  accepted request" is false as implemented. Calling it without fixing it makes sessions *shorter* rather
  than extending them. Correct form is `min(now + Idle, issued + Absolute)`, applied only when later than
  the current value. WP16's brief now covers the implementation as well as the call site.
- **Open:** `ValidateFor` asymmetry — `ModeNone` is rejected for the open group but accepted for the app
  group. `ModeNone` and `ModeOff` are distinct values and only `ParseMode` normalises them, so the two
  groups disagree about a mode the parser has already rewritten.
- **Open:** `Table.Register`'s "pattern registered twice with different handlers" error branch is
  unreachable — `handlers` is keyed by `MuxPattern`, so two rows that normalise to one pattern share a
  single map entry and `handlerPtr(h)` always compares equal to the stored value. The check cannot fire.
- **Open:** `New` never calls `OIDCConfig.Validate()`. `--auth=oidc` with an empty `--oidc-client-id`
  starts, then accepts any audience (because `Verify`'s guard is `ClientID != ""`), which contradicts the
  project's "an invalid flag is a startup error" rule. Related: `Config` has no `Sessions` field, so
  `NewSessionStoreConfig` — documented as the injectable form — can only be used by overwriting the exported
  field after `New`.
- **Also from WP9:** two of its eight mutations are the two previously-shipped regressions re-introduced
  (`3ef5c9b` and `5142de1`), so the regression pins in this file are proved to bite rather than asserted.
  Two further mutations failed as Go compile errors (`declared and not used`) rather than test failures and
  are recorded as such rather than counted as clean kills.

**From WP17 (`cmd/cmxweb` lease sweep wiring — merged in `6806733`, closes finding 4):**

- **Fixed:** finding 4 itself. `runLeaseSweep(ctx, issuer, interval, logger)` now starts from `serve()`
  beside the listener goroutines, with the interval derived as `TTL/12` on a one-minute floor — the interval
  *is* the staleness bound on `State: active`, since the sweep is the only thing that moves a lease there,
  so a twelfth caps it at 8.3% of the lease lifetime (1h at the 12h default). Errors are logged at `Warn`
  and deliberately kept off the `errCh` that terminates the server.
- **Open, real bug:** `internal/lease/issuer.go:441` — `observe` sets the active-lease gauge from a
  one-element slice. `observeSet(sessionID, leases)` is documented as setting `cmxweb_leases_active{session}`
  "from a session's lease set" and counts the `ActiveAt(now)` members of whatever slice it is handed, then
  `Set`s the gauge — but `observe` calls it as `i.observeSet(l.SessionID, []Lease{l})`. So the gauge is
  overwritten with **0 or 1** (whether that one lease is active) instead of the session's real active count:
  a session with three active leases that issues a fourth reads `LeasesActive{session} = 1`, not 4.
  Scope, corrected against the package's own report: **all four** `observe` callers are affected — `Issue`
  (204), `Revoke` (282), `Rotate` (334) and the sweep (402) — not three. Only `List` (238) is correct,
  because it is the one call site that passes the full slice it just read. The fix is a small design choice
  rather than a one-liner: either `observe` stops touching the gauge and each mutation path sets it from a
  set it has in hand, or `observe` fetches the session's lease set from the repo and passes it through.
  Severity is metrics-only — no auth or API behaviour depends on the gauge — which is why it is recorded
  rather than bundled into WP17, whose brief was wiring, not metrics correctness.
- **Verified, not just reported:** the pre-fix failure is real and of the right kind — the test file was
  committed before the implementation existed, so the suite failed with `undefined: runLeaseSweep` and
  `undefined: leaseSweepInterval` rather than with a weak assertion. Post-fix the package is clean under
  `-race` and at `-count=2`, which matters for a goroutine-lifecycle test.

**From WP16 (`internal/api` wiring + the stubs suite — merged in `a3c11a4`, closes findings 2 and 3):**

- **Fixed — finding 2.** `recordAction` in `internal/api/audit.go` is now the single audit write path: it
  increments `cmxweb_actions_total` with the event's own action/actor/session and appends the same event to
  `Store.Audit()`. The call site is the write path rather than the HTTP middleware, and the reasoning is the
  useful part: at middleware altitude the action string is the *route pattern* and the handler has not run
  yet, so a 404 on a bad session id or a 409 on an already-revoked lease would increment a counter under an
  action the audit log never carries — breaking the §6.2 "matches the audit event's action field exactly"
  contract that `registry.go:71` states. At the write path one event feeds both sinks, so they cannot drift.
- **Fixed — finding 3, and the fix was bigger than the finding.** WP16 wired `Refresh` in *and* fixed its
  body (see the WP9 section for why the wiring alone was insufficient). `sessionDeadline(now, issued, cfg) =
  min(now+Idle, issued+Absolute)` is now shared by `Issue` (which seeds with it instead of the absolute cap)
  and `Refresh` (which applies it extend-never-shorten). The `Issue` half is load-bearing: reverting it
  alone leaves the extend guard permanently inert, because a session seeded at the cap has nowhere to slide
  to. The call site is `refreshOnUse`, placed innermost — `instrumentRoute → Auth.Middleware →
  refreshOnUse → fn` — so it runs only after the gate has resolved a subject and while the response headers
  are still open. Above the gate it would re-set cookies for logged-out visitors; below the handler it would
  race `WriteHeader` and lose the `Set-Cookie`. Both directions are negative-tested.
- **Open, behavioural:** `auth.go:396` checks for a Bearer token *before* it switches on the mode, and
  `ModeOff.Accepts(KindToken)` is false (`mode.go:110` returns `k == KindNone`). So in `--auth=off`, a
  request carrying an `Authorization: Bearer …` header gets a **401** where the mode promises anonymous
  access — the `case ModeOff: return Anonymous()` at 409 is unreachable for any request that presents a
  token. A browser or proxy attaching a stale `Authorization` header to `/readyz` or `/version` would fail
  against the open group. No test pins the behaviour either way, so it is undocumented as well as
  unexamined. Arguably a stray header on a public endpoint should not break it; arguably a token the mode
  cannot use is correctly an error. Needs a decision, then a test.
- **Open, Makefile:** the `cover` target's comment says "the 70% gate on **internal/...**" but the recipe
  runs `go test ./...`, which also measures `cmd/cmxweb`, `api` and `web`. The comment and the recipe
  disagree about what is being gated. One-line fix to whichever the intent is — worth settling before the
  number is quoted as a project metric again.
- **Open, spec drift:** `observability.md` §6.2's action table uses bare verbs where `docs/api.md` §10 uses
  dotted names (`lease.issue`, `auth.token.create`). WP16 implemented the dotted form, so §6.2's table is
  now the stale one.
- **Open, owed work:** the 501-stub mutation families — restart/rollout/scale, key ops, config writes, role
  change, secret reveal — do not call `recordAction` yet, because their bodies are stubs. Each owes the call
  when M3 fills it in, and `stubs_test.go` pins ~26 `not_implemented` rows that M3 will break on purpose
  (the file header says so, so the breakage will be loud rather than silent). Separately, **login's
  `Sessions.Issue` still produces no audit event at all** — a login is a security-relevant mutation and
  §10's log does not contain one.
- **Coverage:** this package is what took the gate green — **61.6% → 79.7%**, with `internal/api` moving
  16.5% → 73.7%. The gate had been failing since before this wave; every earlier green claim about it was
  wrong, including the ones this file was written against.
