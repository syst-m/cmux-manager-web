# WP66 — the two `/ws/live` residuals: the log-line fallback the two parsers disagree on, and the `drift` resource `hello` never advertises

**Owner:** deep-coder · **Wave:** 23 · **Base:** `main` @ `2c45525`

## What this is

Two findings in one file, both left open by earlier waves that owned `internal/api/ws.go` and neither
of which owned the thing the finding needed.

### F18 — the log line's `stream` field exists because the REST projection declares it

`wsParseLogLine` (`internal/api/ws.go:803`) has a fallback its own docblock names as
**"the one real difference left between the two parsers"**: an unparseable line is stamped with the
server's clock here (`Ts: nowString(), Stream: "stdout", Text: text`, `:810`) where the REST half leaves
`ts` empty. The docblock also says *"When no prefix can be read the stream is unknown, and `"stdout"` is
the documented stand-in — the field exists because the REST projection declares it."*

So there are two divergences between the REST and WS log projections, not one, and the docblock names
only the first:
1. **`ts` on an unparseable line** — REST leaves it empty, WS stamps the server clock.
2. **`stream` when no prefix can be read** — WS answers `"stdout"` for a line whose stream is genuinely
   unknown, because the DTO has a `Stream` field and it must be filled with something.

**The judgement this package owns, and the recommendation.** The two halves are reading different
things and the divergence is partly legitimate: a REST tail read gets its timestamps from the API
server, so a line with no parseable prefix genuinely has no timestamp, while a streaming socket knows
when a line *arrived* even when the line itself is unlabelled. So **do not unify the two `ts`
behaviours** — the WS clock stamp is right for a stream and the REST empty value is right for a read
whose source failed to label the line. What is *not* right is that the spec describes one log-line
shape and the two implementations produce two, with the difference recorded only in a Go docblock.
**Fix: make api.md §13 say what the two implementations do and why they differ** — one paragraph naming
both divergences — and keep the code as measured. If you disagree and want to unify instead, argue it
in the report; do not implement the unification silently, because changing the WS `ts` to empty would
break every consumer that sorts a live stream by timestamp.

The `"stdout"` stand-in is the weaker half and you may fix it in code: a line whose stream is unknown
is better served by an empty `Stream` (or by whatever the REST half uses for the same case — go and
look at what the REST projection puts there before choosing) than by a confident `"stdout"` that is a
guess. Whichever you choose, name what the REST half does as the reason.

### F19 — `/ws/live`'s `hello` does not advertise `drift`

`ws.go:1040`'s comment says it plainly: *"`drift` is absent: its projection is config.go's per-session
drift computation (api.md §4.5), **which this wave does not own**, and a resource the server cannot
project is better left out of `hello` than advertised empty. The spec's own example lists it."*

**That excuse has expired.** The projection now exists: `internal/api/sessions.go:272`
`handleSessionDrift` and `internal/api/sessions.go:2035` `comparePodToTemplate` are both merged and
both reachable from `*Router`, which is exactly what `wsLiveResource.items` receives
(`ws.go:1035`: `items func(*Router, context.Context) ([]map[string]any, error)`). So `wsLiveResources`
(`ws.go:1043`) can gain a `drift` entry, and the spec's example is no longer advertising something the
server cannot serve.

**The shape problem you have to solve, and it is the real work here.** `wsLiveResources` entries are
*list-all* projections — one `items` function returning every object of a type — and drift is
*per-session*: `handleSessionDrift` takes a session id and compares one pod to its StatefulSet. So
adding `drift` means deciding what "all drift" means as a projection: one entry per pod carrying that
pod's drift fields, or one aggregate. Read `handleSessionDrift` and `comparePodToTemplate` before
choosing, and read what the REST `/api/v1/sessions/{id}/drift` DTO returns, because the `items` shape
should be the REST projection's shape per session — the same rule the `sessions` entry follows when it
projects pods into `[]map[string]any`. Say which shape you chose and why.

Note the cost honestly: `comparePodToTemplate` per pod is O(pods) work per `/ws/live` snapshot, and
`/ws/live` exists to avoid per-object polling. Say in the report whether that is acceptable at the
fixture's scale and what it costs at a larger one.

## You own

- `internal/api/ws.go`, `internal/api/ws_test.go` — both fixes and their tests
- `docs/FOLLOW-UPS.md` — co-owner, see the allocation below. **You may close F18 and F19** and you may
  create **F37, F38, F39**.

## You do not touch

- **`docs/api.md`** — WP65 owns it this wave. F18's spec paragraph is *your* wording applied to *their*
  file, so put it in your report and let the merge place it; do not edit the doc.
- **`api/openapi.yaml`, `Makefile`, `scripts/**`, `deploy/**`, `cmd/**`, `internal/kube/**`** — other
  packages own them this wave.
- **`web/src/**`, `web/dist/**`, `e2e/**`** — no package owns `web/src` this wave and `web/dist` is a
  committed artefact. If the `drift` addition needs a SPA change, report it.

## Rules that bind this package

- **The full Go gate, real exit codes**: `go build ./...`, `go vet ./...`, `go test ./... -count=1`,
  `make -s lint`.
- **`make e2e`, and you are allocated `E2E_PORT=8184`** — which since WP50 also claims **8185**
  (`Makefile:311` derives the off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free.
  `ss`/`lsof`/`fuser` do not exist on this box and `pgrep -f` self-matches the invoking shell's argv.
  **Baseline is 53 tests across 15 legs.** Capture to a file and read it — `make e2e | tail` reports
  success on a failed run.
- **Run `make e2e` twice, not once.** The `/ws/live` legs exercise `hello`, so an `items` addition is
  exactly the kind of change that passes `go test` and breaks a journey.
- **Mutation-test both fixes and confirm each mutation applied (grep afterwards).** For F18: revert the
  `Stream` choice and confirm the failing test names the stream, not just the line. For F19: remove the
  `drift` entry from `wsLiveResources` and confirm a test fails naming `drift` as missing from `hello` —
  a test that asserts `hello`'s resource list must be the thing that dies. If no test asserts the
  resource list at all, say so: that is a finding, and it means the `hello` frame is untested.
- **Make your mutation different from the one the report describes**, and if you are the one writing
  the report, do not mutate by deleting the line you just added — soften or mislabel it instead.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `2c45525`.

## Definition of done

F18 resolved with the two `ts`/`stream` divergences named and the code's choice justified against the
REST half, with the api.md §13 wording in the report for WP65's file; F19 resolved by adding a `drift`
entry to `wsLiveResources` whose `items` shape is argued against the REST drift DTO, with the per-pod
cost stated; `go test ./...` and `make -s lint` at exit 0 with real exit codes; `make e2e` green twice
on `E2E_PORT=8184` with the count reported against the 53 baseline; two mutations confirmed applied by
grep and confirmed failing with messages naming the defect; F18/F19 closure wording in the report.
