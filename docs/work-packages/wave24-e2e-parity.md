# WP70 — two stale docblocks, and the e2e leg that grades less than it thinks it does

**Owner:** deep-coder · **Wave:** 24 · **Base:** `main` @ `4892d47`

## What this is

Four findings in one package, and they are one theme: **the comments and the tests describe a codebase
that has moved.** Two Go docblocks recite spec states their own waves already corrected (F34, F35), and
the logs journey's own explanatory comment is stale in a way that is costing it an assertion it could
now make (F39, F48). The two docblock fixes are small; the fixture and journey work is the substance,
and it is what justifies running the package at all.

### F34 — `sessions.go`'s secret-metadata docblock still says the asking "is in FOLLOW-UPS"

The register cites `internal/api/sessions.go:1388` for *"Asking WP31 to name them in §6.1 is in
FOLLOW-UPS."* **The citation is stale and the finding is not.** The sentence is now at
**`internal/api/sessions.go:1394-1400`** (the `secretAddedAtAnnotation` / `secretAddedByAnnotation`
docblock). `:1388` was correct when the entry was written — at `f65a1da` the sentence sits on line 1388
— and WP66's `driftReport` extraction added eleven lines above it. Use `:1394`, not `:1388`, and note
the shift in your report; this is the register's own F40 defect class (a citation that was right and
went stale) rather than a new instance of a wrong citation.

WP65 closed F14 by naming the annotation source in `docs/api.md` §6.1, so the sentence now points the
reader at the register for a question the doc it cites answers. **Suggested wording, pre-written by the
register and to be applied verbatim** — past tense, kept as the record, per F33's precedent:

> Asking WP31 to name them in §6.1 was in FOLLOW-UPS; WP65 named them there.

### F35 — `ws.go`'s exec docblock still recites §13.3's old table

`internal/api/ws.go:516-521` explains why `wsExecInbound` accepts both frame types and says *"§13.3's
table puts keystrokes on binary frames and Terminal.tsx sends them as text … so the handler accepts both
and the FOLLOW-UPS records which side should change."* WP65 closed F17 by changing the table: it now
says keystrokes ride **either** frame type. So the docblock cites the pre-fix table for its whole
premise, and the FOLLOW-UPS question it names is answered — in one sentence.

**Suggested wording, pre-written by WP65's report:** the table now records that keystrokes ride either
frame type (WP65 closed FOLLOW-UPS F17), and the handler accepts both because the SPA's xterm.js binding
sends text.

**These two are wording-only and you should not invent a mutation for them.** A docblock has no
behaviour to break; the verification is that the build and `go vet` still accept the file and that the
quoted register wording is now accurate against the current `docs/api.md`. Say in the report that no
mutation applies to a comment, rather than manufacturing one.

### F39 — `wsParseLogLine`'s fallback never fires under e2e

Every journey's log lines come from `e2e/fake-kube-api.mjs`, and `logRecords` (`e2e/fake-kube-api.mjs:198`)
always answers the prefixed form when `timestamps` is not `false`:

```js
return records.map((r) => (stamps ? `${r.ts} stdout ${r.text}` : r.text));
```

So every line the WS log socket parses under Playwright has a parseable prefix, and the unparseable
fallback (`dto.LogLine{Ts: nowString(), Text: text}` — the branch WP66 fixed for F18) is exercised only
by Go unit tests. A regression of either divergence — the `"stdout"` guess returning, or the clock stamp
being dropped — would pass every e2e journey untouched.

F39's own text hedges: *"The fixture cannot serve unprefixed lines without also weakening the
prefixed-path journeys it exists to grade; a go-level table test is the current cover and may be the
only cover."* **That hedge is wrong, and the package's job is to show it.** Adding unprefixed records
does not weaken the prefixed path, because for an unprefixed record the fixture's string *is* `r.text`
and both parsers' fallback also yields `Text: text` — so the existing content equality at
`05-logs.spec.ts:129` still holds line for line. Prove that rather than asserting it: run the suite with
the fixture changed and show the existing 53 tests still pass.

**The design the brief prescribes.** Add records with no parseable prefix to `syntheticLog`
(`e2e/fake-kube-api.mjs:158`) rather than changing `logRecords`' prefixing rule, so the two paths stay
independent:

- `syntheticLog` gains a few records with an empty `ts` alongside the stamped ones.
- `logRecords` emits a record **unprefixed whenever its `ts` is empty**, regardless of the `timestamps`
  query — a record with no timestamp cannot be stamped, which is exactly the real-world case the
  fallback exists for.
- Keep the majority of records stamped, so the parseable path keeps being the one the journey grades.
- Check the `sinceSeconds` interaction and say what you find: a record with `ts: ''` makes
  `Date.parse(r.ts)` NaN and so is filtered out whenever `sinceSeconds` is set. That is defensible (a
  line with no timestamp cannot be placed in a time window) but it must be a **decision you state**, not
  a side effect you inherit.

### F48 — new, pre-named by the orchestrator: `05-logs.spec.ts` documents a divergence WP44 already fixed

`e2e/journeys/05-logs.spec.ts:139-146` explains why the journey asserts only the *count* of the stream's
rows and not their text:

> *"Only the count is asserted, not those rows' text: they arrive through a different parser. The REST
> arm's parseLogLine (internal/api/sessions.go) cuts the `<RFC3339> <stream> ` prefix the subresource
> emits and puts the message in `text`; ws.go's wsParseLogLine cuts only the timestamp, so its `text`
> still carries the `stdout ` token."*

**That is no longer true and the file's own sibling says so.** `internal/api/ws.go:795-797` opens with
*"Before WP44 this half cut only the timestamp, so its `text` still carried a leading `stdout ` while the
REST half's did not"*, and the code confirms it: `wsParseLogLine`'s parseable branch returns
`dto.LogLine{Ts: rfc3339(ts), Stream: stream, Text: msg}` (`ws.go:812`) — `msg`, the message without the
token — and the REST arm's `parseLogLine` (`sessions.go:1915`) sets `out.Text = text` from the same
`parseLogLineParts` call. The two parsers now agree on `text`.

The cost of the stale comment is measurable: it is the stated reason the journey leaves the stream rows'
content ungraded. **So F48's fix is an upgrade, not just a correction** — replace the paragraph with the
current state and strengthen the assertion to compare the stream rows' text as well as their count
(`messages.slice(lines.length, 2 * lines.length)` against the same `lines.map((l) => l.text ?? '')`).
That makes the two parsers' agreement e2e-graded instead of only Go-graded, which is the property F39
says has no e2e cover.

**Two things to verify before you write that assertion, and to report either way:**

1. **The two arms must be serving the same records.** The SPA requests `tail=500` over REST and the WS
   connect uses `wsLogDefaultTail = 200` (`ws.go:86`); the fixture's `LOG_LINES = 24`. Both exceed 24,
   so both arms get all 24 records and the sets are identical — confirm that, and if you change
   `LOG_LINES`, confirm it again.
2. **Whether to tighten `>=` to `===`.** The existing assertion is
   `toBeGreaterThanOrEqual(2 * lines.length)` and its comment explains why: a table of exactly
   `lines.length` rows means the stream appended nothing. Exact equality is a stronger claim and would
   also catch a duplicated frame, but the server's 250 ms pump batching is a real reason the count can
   overshoot. Choose one, and argue the choice in the report rather than inheriting the existing
   operator by default.

**What the e2e layer still cannot grade, and say so.** Post-F18, the WS fallback answers `Stream: ""`.
Grep `web/src/pages/Logs.tsx` for whether the DOM renders a line's `stream` at all — if it does not,
Playwright cannot observe the field and F18's `stream` half stays covered only by the Go table test.
**Verify that by reading the component, then state in the report exactly what the e2e layer can and
cannot attest to after your change.** Do not claim F39 is fully closed if only the `text` half moved.

## You own

- `internal/api/sessions.go`, `internal/api/ws.go` — the two docblocks, nothing else in them
- `e2e/fake-kube-api.mjs`, `e2e/journeys/05-logs.spec.ts` — F39's fixture change and F48's assertion
- **`docs/FOLLOW-UPS.md` is WP69's this wave — you may not edit it.** Put your F34/F35/F39 closure
  wording and your F48 entry text in your report and the orchestrator applies them at merge. This is the
  pattern wave 23 used for `6aa0feb` and wave 23's four-way conflict is why it is now strict: last wave
  three packages edited the register and one merge conflicted.

## You do not touch

- **`docs/deployment.md`, `scripts/check-doc-copies.py`** — WP69 owns both this wave.
- **`docs/api.md`, `api/openapi.yaml`, `Makefile`, `deploy/**`** — not yours this wave.
- **`web/src/**`, `web/dist/**`** — no package owns `web/src` this wave and `web/dist` is a committed
  artefact. If F48's assertion needs a `Logs.tsx` change to render `stream`, report the diff; do not
  make it.

## Finding-number allocation

**F48 is yours and is already named** (the `05-logs.spec.ts` stale-divergence finding above — do not
rename it or renumber it). **You may also create F49 and F50** for anything you find. `docs/FOLLOW-UPS.md`
has sections 1–8 and all of yours belong in existing ones: F34 and F48's subject matter is the web SPA
(section 6) and the WebSocket (section 4), F39 is section 4. **Do not create a new section.**

## Rules that bind this package

- **The full Go gate, real exit codes**: `go build ./...`, `go vet ./...`, `go test ./... -count=1`,
  `make -s lint`.
- **`make e2e`, and you are allocated `E2E_PORT=8186`** — which since WP50 also claims **8187**
  (`Makefile:311` derives the off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free (exit 7).
  `ss`/`lsof`/`fuser`/`bc` do not exist on this box and `pgrep -f` self-matches the invoking shell's
  argv. **Baseline is 53 tests across 15 legs.** Capture to a file and read it — `make e2e | tail`
  reports success on a failed run, and `$?` after a pipe is the pipe's status, not the command's.
- **Run `make e2e` twice, not once.** The fixture change alters bytes every journey's log assertions
  read; one green run can be a fluke and this suite runs `workers: 1` precisely so it is deterministic.
- **`cd web && npm test`** — report the real exit code and the pass count against the baseline of
  **291 passed / 38 files**. Your change should not move it; if it does, say why.
- **No `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle. **In a fresh
  worktree `web/node_modules` does not exist** (it is gitignored) while `e2e/node_modules` is a tracked
  symlink pointing at it, so `npx playwright` will fail. Fix it with
  `ln -s /home/cmux/workspace/git/cmux-manager-web/web/node_modules <worktree>/web/node_modules` and
  **never run `npm ci` in a worktree** — it has previously wiped the main checkout's `node_modules`
  through that symlink.
- **Mutation-test the fixture/journey work, and make your mutation different from WP66's and WP44's.**
  The strongest single mutation is `wsParseLogLine`'s parseable branch changed from `Text: msg` to
  `Text: text` — the pre-WP44 behaviour. It should kill **both** the Go test and your new journey
  assertion, which is the two-parser agreement being graded from two layers at once. Second mutation:
  revert `logRecords` to always-prefix and confirm the new F39 test dies naming the missing unprefixed
  record. **Grep to confirm each mutation applied before you read the result** — a patch that silently
  fails to match leaves the file untouched, the suite passes, and you record a clean mutation that never
  happened.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `4892d47` by the orchestrator, not carried forward — including the F34 line-number
  correction, which is itself the finding's correction. If `ws.go:812` does not read as quoted, or the
  fixture's `LOG_LINES` is not 24, that is the thing to report.

## Definition of done

`internal/api/sessions.go:1394-1400` and `internal/api/ws.go:516-521` carry the register's pre-written
wording (with the report noting the `:1388`→`:1394` shift rather than repeating the stale citation);
`e2e/fake-kube-api.mjs` serves at least one unprefixed log record per pod without changing the prefixed
records the existing journeys grade; `e2e/journeys/05-logs.spec.ts` replaces the stale
"only the count is asserted" paragraph with the current state and asserts the stream rows' text as well
as their count, with the `>=`-vs-`===` choice argued; `go build`, `go vet`, `go test ./... -count=1`, and
`make -s lint` at real exit 0; `make e2e E2E_PORT=8186` green **twice** with the count reported against
the 53 baseline; `npm test` run with its real exit code and pass count; two mutations each grep-confirmed
applied and each confirmed failing with a message naming the defect; a report stating what the e2e layer
can and cannot now attest to about F18's two divergences; F34/F35/F39 closure wording and the F48 entry
text in the report for the orchestrator to apply to the register.
