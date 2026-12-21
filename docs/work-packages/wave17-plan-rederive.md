# WP53 — `docs/plan.md`: re-derive the M4, M5 and M6 open queues, which are carrying eight closed items as open

**Owner:** deep-coder · **Wave:** 17 · **Base:** `main` @ `51d6fe2`

## What this is

WP48 re-derived the matrix and `docs/plan.md`'s **M3** row, and its stated finding was that a
number carried forward instead of re-measured is how a status doc goes stale — it replaced
`39/287` with `38/284` and named both. It did not touch the M4, M5 or M6 rows, and those three
rows are where the same disease now sits worst: between them they list **nine open queue items,
eight of which are closed**, and the ninth is not a defect at all.

This is the same class of error the M4 row already documents against itself — *"WP42 (`736e305`),
which postdates this row's own re-derive — the row carried a fixed defect as open for eight
commits before anyone re-derived it"* — except that it is not one item this time, and it is not
in a row that has been re-read since.

**The orchestrator has already verified each item below by opening the file that closes it.** That
is given as a starting point, not as a substitute for the work: every claim here was checked with
a grep or a read, and several of this session's reported premises have been wrong, so re-derive
each one against the tree and say so per item. Where your reading disagrees with the note below,
**say which is right and show the line** — do not implement a note you have not confirmed.

## The nine items, and what the tree says

### M5's queue — five items listed, five closed

1. **`X-DryRun` declared in api.md but never set by the Go** — **closed by WP40.**
   `internal/api/response.go:77` is `const HeaderDryRun = "X-DryRun"` and `:85`'s `writeDryRun`
   does `w.Header().Set(HeaderDryRun, "true")`. The docblock at `:71-74` names WP40 as the fix and
   states the point directly: the header is *"a property of `response.go` rather than of whichever
   handler"*. Check the **production** setter, not the tests — `internal/api/audit_test.go:197`
   sets the header by hand on a fixture response, so a test-side grep looks like a fix and proves
   nothing on its own.
2. **`Retry-After` on 429** — **closed by WP40.** `docs/api.md:960` says it in its own words:
   *"**Contract vs code, recorded by WP31, closed by WP40.**"* The implementation is
   `writeRateLimited` in `internal/api/response.go`, tested by `TestWriteRateLimitedRoundsUpAndNeverSaysZero`
   (`response_test.go:227`, assertion at `:249`). The plan row and the api.md row disagree with
   each other, and api.md is the one that has been maintained.
3. **`Error.error.required` vs Go's `,omitempty`** — **closed by WP40.** `internal/api/dto/dto.go:31`
   is `Error ErrorDetail \`json:"error"\`` — no `omitempty`, so the member is always emitted, which
   is what the contract's `required` needs. Covered by the same `response_test.go:187` block
   (*"the dry-run header, the 429's `Retry-After`, and the envelope's required members"*).
4. **`session_not_found` vs `not_found`** — verify and close. `api/openapi.yaml:101` declares
   `session_not_found: {http: 404, meaning: "Unknown session"}` and `internal/kube/cache.go:23`
   carries a sentinel whose comment says a sentinel *"rather than a `fmt.Errorf` string is what lets
   `errors.Is` tell a"* missing session apart. Trace the two call sites and state in the row whether
   the 404 now carries the specific code everywhere the spec says it must, or name the route that
   still answers the generic one.
5. **The RequestID sweep** — the row already carries this as corrected in wave 15 (*"95 writer call
   sites on the tree, 4 of them taking no request"*), so it is not open; it is open *wording* on a
   closed item. Fold it into the closed list rather than leaving it in an open queue.

### M4's queue — three items listed, two closed and one that was never a defect

6. **`Terminal.tsx` sends stdin as text where §13.3 says client→server text means `resize` and
   stdin is binary** — **closed.** `web/src/components/Terminal.tsx:55` sets
   `socket.binaryType = 'arraybuffer'`, `:60` and `:110` send the structured frame
   `{v:1, type:'resize', cols, rows}` as JSON text, and `:68` documents that *"raw PTY bytes arrive
   as binary"*. That is the §13.3 split implemented on both directions.
7. **No WebSocket metric in `internal/metrics`** — **closed.** `internal/metrics/exec_sessions.go:11`
   registers a gauge whose Help is *"In-flight pods/exec WebSockets."*
8. **No exec shell/command is specified anywhere (`wsExecCommand = []string{"/bin/sh"}` is WP29's
   invention)** — **this is the only genuinely open item in all three rows, and it is a spec gap,
   not a code defect.** `internal/api/ws.go:135` is `var wsExecCommand = []string{"/bin/sh"}` and
   its docblock at `:130` already says so: *"§13.3 is a terminal, not a command runner, and neither
   [specifies one]"*. Do not "fix" this by picking a different shell in Go — the row should say the
   spec has to name it, and that the Go carries a documented default in the meantime. Say which
   section would have to change (`docs/api.md` §13.3 / the openapi `ws/exec` parameters) and stop
   there.

### M6's queue — three items listed, three closed

9. **`GetSecret`'s missing `ctx` parameter** — **closed.** `internal/kube/cache.go:111` is
   `func (c *Client) GetSecret(ctx context.Context, name string) (*corev1.Secret, error)`. It takes
   ctx. `cache_test.go:312` and `:355` exercise it.
10. **Config PUT bodies are not dto shapes** — **closed.** `internal/api/config.go:176`
    `configEnvWriteRequest` and `:188` `configFileWriteRequest` are named request bodies, and `:176`
    cites the openapi operation (`putConfigEnv`) they mirror. Confirm each PUT route in
    `api/openapi.yaml` has a named schema the Go matches, and say which one still does not if any
    does.
11. **The TOML parser dependency** — verify against the manifests and close or name it. If it is
    still an unvendored dependency, that is a real open item and belongs in the row as one.

(Count is nine items across three rows; the numbering above exceeds it because item 5 and item 8 are
split from items the rows also mention. Re-count from the rows themselves and report the real
denominator rather than trusting this one — that is the package's own method.)

## You own

- `docs/plan.md` — the **M4, M5 and M6 rows only.** The M3 row was re-derived by WP48 and merged at
  `8c05306`; the M0/M1/M2 rows are closed and historical.

## You do not touch

- **`docs/testing/matrix.md`** — re-measured on the merged tree at `262b9fb`. If a figure there
  disagrees with your reading of `plan.md`, quote it in your report; do not edit it.
- **`docs/work-packages/**`** — the wave-17 package files and `merged-branches.md` are the
  orchestrator's.
- **`e2e/journeys/**`** — live branch `wp49-palette-leg` owns it right now. Quote, do not edit.
- **Any `.go`, `.ts`, `.tsx`, `.yaml` file** — this package is documentation-only. If an item's
  closure claim turns out to be false, that is a finding to report, not a licence to fix the code.

## Rules that bind this package

- **Re-derive, don't re-word.** The deliverable is a row whose open queue reflects the tree, with
  each closure citing the file and line that closed it. A row that just deletes the words is not a
  re-derivation.
- **Match the existing row style.** M3's row (re-derived by WP48) is the model: it names the figure
  it replaced rather than overwriting it silently. Do the same — *"the five items this cell carried
  as open were closed by WP40 and WP44"* is the shape, with the citations.
- **Keep the row's wrap width.** The existing rows re-flow at roughly 104 characters; match it
  rather than producing one 4,000-character line.
- **`make lint` must stay green.** It parses `api/openapi.yaml`, the license manifest and the Go —
  not markdown — so a `docs/plan.md`-only change cannot break it, but run it anyway and say the
  exit code, because the last three packages that "couldn't" break it were how earlier gates got
  skipped.

## Definition of done

All three rows re-derived with per-item citations, the genuinely-open items separated from the
closed ones and named as spec gaps rather than defects where that is what they are, the replaced
wording named rather than silently dropped, `make lint` green, and nothing outside `docs/plan.md`
touched.
