# WP21 — `internal/api` + `internal/metrics` + `api/openapi.yaml`: close the four open audit findings that are Go/spec work

**Owner:** deep-coder (strong) · **Wave:** 9 · **Base:** `main` @ `140462a`

## What this is

`docs/wiring-audit.md` still carries four Open findings that are code or spec changes rather than
prose. Three are one-file fixes and one is a five-schema spec fix; all four are confirmed against
`140462a` and none of them is owned by any other package this wave. This package is the Go-and-spec
half of wave 9: the `podRuntime` discriminator bug, the `StatusClass` docstring lie, the
`make cover` gate-scope question, and the five list-response schemas that declare no `required`
list.

What is **not** here: the doc-prose findings (`docs/observability.md` §7's dead alert query, §6.2's
bare verbs, `docs/deployment.md`, `docs/api.md`, `docs/ux.md`) are **WP22's**. The e2e framework is
**WP23's**. `docs/mockups/**` and `docs/design.md` are **WP24's**. `docs/wiring-audit.md` and
`docs/plan.md` are the orchestrator's and are not to be edited by anyone this wave.

## You own

- `internal/api/sessions.go`, `internal/api/sessions_test.go` — Finding 1
- `internal/metrics/registry.go`, `internal/metrics/registry_test.go` — Finding 2
- `api/openapi.yaml` — Finding 3 (the five list envelopes)
- `scripts/check-openapi.py` — Finding 3's gate half
- `web/src/api/types.ts` — Finding 3's TypeScript mirror (see below for why it is in scope)

## You do not touch

**Contested — another live package owns these right now:** `e2e/**`, `Makefile`,
`web/package.json`, `web/package-lock.json`, `docs/testing/matrix.md`, `.gitignore`,
`.github/workflows/ci.yml`, `docs/licenses/**` (**WP23**); `docs/mockups/**`, `docs/design.md`,
`scripts/palette-check.sh`, `scripts/palette-search.mjs`, `scripts/validate_palette.js`
(**WP24**); `docs/observability.md`, `docs/deployment.md`, `docs/api.md`, `docs/ux.md` (**WP22**).

**Also off-limits, and not contested — just not yours:** every `internal/api/*.go` other than the
two named above (`router.go`, `response.go`, `audit.go`, `leases.go`, `users.go`, `middleware.go`,
`wiring_test.go`, and the rest) — you are changing two files in that package, not the package.
`internal/auth/**`, `internal/kube/**`, `internal/collector/**`, `internal/lease/**`,
`internal/store/**`, `internal/logx/**`, `internal/version/**`, `cmd/**`, `go.mod`, `go.sum`,
`web/src/**` other than `web/src/api/types.ts`, `web/dist/**`, `deploy/**`, root files,
`docs/**` other than what is listed above, `scripts/gen-licenses.py`, `scripts/render-manifests.py`,
`scripts/kaniko-build.sh`.

If a file you need is on that list, work around it and record it in `FOLLOW-UPS`. Do not reach
across the boundary.

## Counters you may claim

| Counter | Your range | Already taken |
|---|---|---|
| openapi `x-index-row` | **none** — you are editing 5 existing schemas, adding no new index rows | through 39 (read at `140462a`) |
| work-package number | `WP21` | through `WP20` |
| migrations / interpretations / enum members | none — confirmed: this package writes no migration, no `D-n` interpretation, and no enum member | n/a |

## Scope

**Finding 1 — `podRuntime` discriminates on a substring of the pod name (a real bug).**
`internal/api/sessions.go:265` `func podRuntime(pod *corev1.Pod) string` decides a pod's runtime by
`strings.Contains(name, "cmux")` (and siblings) instead of reading
`app.kubernetes.io/name`. The manager's *own* pod carries `app.kubernetes.io/name:
cmux-manager-web`, so the substring matches **three** pods where the documented selector matches
**two** — the console lists itself as a dev machine. Called from `:174` (`Runtime: podRuntime(pod)`)
and `:342` (`switch podRuntime(pod)`).

Fix it to discriminate on the label the deployment docs specify (`docs/deployment.md` §6.1's house
label set), not on the name. The hard part is not the fix, it is the fallout: the projection tests
in `sessions_test.go` build pods whose *names* carry the signal, so moving to labels will break
them and you must update the fixtures rather than weaken the assertion. Name in your report which
label the fix reads and what the two call sites now return for a pod that carries no runtime label
at all — that arm needs a test, because "the manager's own pod" is exactly a pod that carries no
*runtime* label.

**Finding 2 — `StatusClass`'s docstring contradicts its switch.**
`internal/metrics/registry.go:35-36` says *"304 is a 2xx for alerting purposes (the request
succeeded)"*, and the switch below returns `"3xx"` for anything `< 400`, 304 included. Either the
comment is the intent and the switch is wrong, or the switch is the intent and the comment is
drift. `docs/observability.md` §1.2 is the vocabulary of record — read it and make the two agree
with the *doc*, then say in the commit message which side you moved and quote the §1.2 line. Note
that changing the switch changes a metric label value, which `registry_test.go` pins; a docstring
fix is one line, a switch fix is a label migration, and the two are not interchangeable.

**Finding 3 — five list-response schemas declare no `required` list.**
`api/openapi.yaml` has seven list envelopes. Two declare `required` and five do not:

| schema | array property | declares `required`? |
|---|---|---|
| `SessionList` | `items` | yes — `[items, nextCursor, totalCount]` |
| `EventList` | `items` | yes — `[items, nextCursor, totalCount]` |
| `AuditListResponse` | `items` | **no** |
| `LeaseListResponse` | `items` | **no** |
| `TokenListResponse` | `tokens` | **no** |
| `UserListResponse` | `users` | **no** |
| `ConfigHistoryResponse` | `revisions` | **no** |

The two that do declare it are the house style; put the same three-entry list on the five that lack
it, using each schema's *own* array property name (`tokens`, `users`, `revisions` — not a
normalised `items`). Do not rename the array properties; the spec names them per-resource on
purpose and `web/src/api/types.ts` mirrors those names.

`web/src/api/types.ts` documents itself as mirroring "the field names, their **required/optional
status** and their nullability are the spec's, not invented" — and today it does exactly that,
declaring `items?: AuditEntry[]` etc. with every field optional *because the spec says so*. So
adding `required` to the spec obliges you to drop the `?` on those five interfaces. Before you do,
**check that the Go handler for each of the five actually emits all three fields** — a type that
claims `items: AuditEntry[]` while the handler can omit it is a lie that downstream code will
dereference. If a handler omits one, say so in your report and leave that interface alone rather
than shipping a type the runtime contradicts.

**Finding 3's gate half — `scripts/check-openapi.py` has no `required` check at all.**
`grep -n required scripts/check-openapi.py` returns nothing on `140462a`. That is why five schemas
could sit un-required with `make lint` green: the checker validates duplicate keys, dangling
`$refs` and missing `operationIds`, and says nothing about `required`. Add a check so this cannot
regress: every object schema with a cursor shape (has `nextCursor`) must declare a `required` list
naming its array property, `nextCursor` and `totalCount`. Require the check to **fail loudly on the
pre-fix spec** — run it before your schema edits, capture the failure, then make it pass. A check
that is green on the broken tree is decoration.

## Rules that bind this package

- **Verify, don't assert** (README rule 10): every claim in your report needs the command you ran
  and its real output. `cmd | tail` and `cmd; echo EXIT=$?` both hide failures.
- **`api/` and `web/` are Go packages** (rule 8): `go build ./...` walks both. You are not adding
  files to either, but a syntax error in `api/openapi.yaml` breaks `make openapi-check`, not just
  the runtime.
- **The house label set** (rule 9) is `docs/deployment.md` §6.1, exactly as written — Finding 1
  must read a label from that set, not invent one.
- **`web/dist/**` is committed** (rule 7): you are not changing it and must not. `web/src/api/types.ts`
  is a source file, not part of `dist/`.

## Tests

Go: extend `sessions_test.go` and `registry_test.go` rather than adding new files, and require each
new assertion to **fail before the fix** — capture that failure in your report. A test that passes
on the unfixed tree is not testing the fix.

The `podRuntime` test must cover the arm that the bug is about: a pod labelled
`app.kubernetes.io/name: cmux-manager-web` (the manager itself) and a real session pod, asserted to
return *different* runtimes. A test that only checks a correctly-named session pod would pass with
the substring version and is vacuous for this finding.

`check-openapi.py`: the check is its own test, but require the before/after run. If you add a unit
test for the checker itself, it needs a fixture spec that fails and one that passes — a checker
tested only against a valid spec proves nothing.

## Definition of done

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l internal/api internal/metrics
golangci-lint run ./internal/api/... ./internal/metrics/...   # NOT `make lint-go` — a nested $(shell) wrapper can exit 0 silently
python3 scripts/check-openapi.py
go test ./internal/api/ ./internal/metrics/ -count=1
go test ./... -count=1
make cover
```

Report per-package coverage for `internal/api` and `internal/metrics`, not just the total, and the
`make cover` total before and after — the `cover` target's comment and its recipe disagree (see
WP23's brief on why) so quote the number with the command that produced it.

Committed on your branch with a message stating what the package guarantees, ending with
`Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

Report in the format in [README.md](README.md).

## Hand forward

```go
// internal/api/sessions.go
func podRuntime(pod *corev1.Pod) string   // signature unchanged; behaviour now label-derived

// internal/metrics/registry.go
func StatusClass(status int) string       // signature unchanged
```

```ts
// web/src/api/types.ts — these five lose their optional markers
export interface AuditListResponse  { items: AuditEntry[];      nextCursor: string | null; totalCount: number }
export interface LeaseListResponse  { items: Lease[];           nextCursor: string | null; totalCount: number }
export interface TokenListResponse  { tokens: ApiToken[];       nextCursor: string | null; totalCount: number }
export interface UserListResponse   { users: User[];            nextCursor: string | null; totalCount: number }
export interface ConfigHistoryResponse { revisions: ConfigRevision[]; nextCursor: string | null; totalCount: number }
```

Wave 10's packages must treat those five as required and must not re-optional them.
