# WP72 — F49 and F50: `LogRow` never renders `stream`, and the SPA's type admits one value fewer than the wire does

**Owner:** deep-coder · **Wave:** 25 · **Base:** `main` @ `94dd8ec`
**Register:** closes **F49** and **F50**. You may also create **F53** for anything you find.

## What this is

Two entries the register says are fixed together or not at all, and they are one file apart.

**F49 — `web/src/components/LogRow.tsx` renders no `stream`.** The component renders exactly three
spans — `.ts` (`clockTime(line.ts)`), `.lv` (the level glyph), `.msg` (`line.text`) — and never reads
`line.stream`. So F18's `stream` half is unobservable at e2e however rich the fixture gets: Playwright
cannot assert a field the DOM does not contain. WP70's F39 closure moved the `text` and `ts` halves
and named this as the residue.

**F50 — `web/src/api/types.ts:352` types `stream: 'stdout' | 'stderr'`.** The server answers
`stream: ""` for a line the prefix cut cannot read — `internal/api/dto/dto.go:280-284` declares the
field with no `omitempty`, so it is always on the wire and the empty string is a real answer — which
makes the declared union one value narrower than the contract. Latent for the same reason F49 went
unnoticed: nothing reads the field. It becomes live the moment F49's rendering lands, which is why the
two are one package.

The register's own framing is worth quoting because it is the constraint: *"a one-line diff in
`LogRow` would expose it, but `web/src/**` was unowned in wave 24, so WP70 reported the diff rather
than making it."* This package is that diff, made.

## The judgement the brief makes you make

**Is a stream label UI, or is it DOM added to satisfy a test?** Adding markup purely so a Playwright
assertion can read a field is the tail wagging the dog, and this package is the place that gets
decided. Consider and argue, in this order:

1. **A visible label.** `stdout` / `stderr` rendered as text. Honest, observable, and it answers a
   question a user reading a merged log actually has — but it costs horizontal space in a row that
   already carries a timestamp, a level glyph, and the message, and `design.md`'s token set is what the
   row is built from.
2. **A `data-stream` attribute on the row.** Observable via `getAttribute('data-stream')` without
   changing the visual layout at all. Cheapest, and defensible as "the DOM carries the fact even where
   the design does not paint it" — but a data attribute added only for a test is a weak claim, and the
   report should say whether it would be there at all if the test were not.
3. **Folded into the existing `.lv` glyph.** `logLevelOf(line.text)` currently derives the level from
   the *text*; the `stream` field is the real provenance for stderr lines. Argue whether the glyph
   should consult `stream` at all, and whether that is F49's fix or a different finding.

Pick one, implement it, and say in the report why the other two lose. Do not implement two of the
three "for coverage" — that is a design with no opinion.

**Then close the loop in the e2e layer.** `e2e/journeys/05-logs.spec.ts`'s `readRows` helper reads
`.msg` and `.ts` per row, and its F18 attestation asserts the two stamps. Once `stream` is in the DOM,
extend `readRows` to read it and assert the pair the Go side already asserts: a stamped row's stream
matches its transport's answer, and the unlabelled record's stream is empty on the REST arm. That is
the assertion WP70 said could not be written, and writing it is the point.

## The type change and what it can break

Widening `stream` to `'stdout' | 'stderr' | ''` is a one-token change at `types.ts:352` and a
whole-repo type check. Grep every consumer of `LogLine` (`web/src/pages/Logs.tsx`,
`web/src/api/client.ts`, `web/src/components/LogRow.test.tsx`, and anything else `grep -rn 'LogLine'
web/src` finds) and confirm `tsc` is clean — a union gaining a member breaks any exhaustive `switch`
or `Record<LogLine['stream'], …>` map, and the report should name what it found even if the answer is
"nothing, because F49 means nothing reads it".

`web/src/components/LogRow.test.tsx` (3474 bytes) is the component's own test and must gain the
coverage the new markup implies. Its baseline is part of **291 passed / 38 files**; the count should go
*up*, and say by how much rather than reporting only green.

## You own

- `web/src/components/LogRow.tsx`, `web/src/components/LogRow.test.tsx` — the render and its test
- `web/src/api/types.ts` — the `LogLine.stream` union, nothing else in the file
- `web/dist/**` — the committed bundle. Run `make web` and commit the result.
- `e2e/journeys/05-logs.spec.ts` — extend `readRows` and the F18 attestation as above
- **`docs/FOLLOW-UPS.md` is the orchestrator's this wave.** Put your F49 and F50 closure wording in
  your report; the orchestrator applies it at merge.

## You do not touch

- **`internal/**`, `cmd/**`, `api/openapi.yaml`, `docs/api.md`, `docs/deployment.md`,
  `deploy/**`, `Makefile`** — owned by other packages this wave or not yours.
- **Any other file under `web/src/`** — you may *read* every one of them for the type-check sweep;
  you may edit only the three named above. If a fourth `web/src` file must change for `tsc` to pass,
  report it rather than editing it, and say which.
- **`e2e/fake-kube-api.mjs`** — WP70's fixture, merged at `634ebfb`. Read it; do not edit it. Your
  assertions read what it already serves.

## Rules that bind this package

- **`cd web && npm test`** — report the real exit code and the pass count against the baseline of
  **291 passed / 38 files**. Your change should raise it; report the new number.
- **`make web` then `make dist-check`, both real exit codes.** `web/dist` is committed (repo rule 7)
  so the Dockerfile and CI need no Node toolchain, which means an uncommitted render is reported as
  *stale* — build, commit, then run `dist-check`. **In a fresh worktree `web/node_modules` does not
  exist** (it is gitignored) while `e2e/node_modules` is a tracked symlink pointing at it. Fix it with
  `ln -s /home/cmux/workspace/git/cmux-manager-web/web/node_modules <worktree>/web/node_modules`.
  Both `web:` and `dist-check:` skip `npm ci` when that path is a symlink, so the link also protects
  the main checkout — **never run `npm ci` in a worktree** (it has previously emptied the primary
  checkout's `node_modules` through the symlink).
- **`make e2e`, allocated `E2E_PORT=8188`** (which also claims 8189 — `Makefile:311` derives the
  off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free (exit 7).
  **Baseline is 53 tests across 15 legs.** Run it **twice** and report both counts. `make e2e` serves
  the *committed* bundle, so the e2e run only reflects your `web/src` change once `web/dist` is
  committed — commit before running, and say so in the report.
- **The Go gate too**: `go build ./...`, `go vet ./...`, `go test ./... -count=1`, `make -s lint` at
  real exit 0. Nothing here changes Go code, which is exactly why the gate must be run rather than
  assumed — a `web/dist` that does not match `web/src` fails `lint`'s `sha-check`/`dist-check` chain.
- **Mutation-test your own work, and make your mutation different from WP70's.** WP70 mutated
  `wsParseLogLine`'s `Text` field, the fixture's prefixing rule, and (by the orchestrator) the
  `readRows` `.ts` selector. Yours is the `stream` half. The load-bearing property is *the DOM carries
  the field the assertion reads*: mutate the render so `stream` is present but constant
  (always `"stdout"`, whatever the data says) and confirm the new e2e assertion dies naming the
  unlabelled row's expected empty stream. A mutation that deletes the attribute entirely is the
  obvious one and proves less. **Grep to confirm the mutation applied before you read the result.**
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `94dd8ec` by the orchestrator. One correction to carry forward: WP70's report says
  `grep -n stream web/src/components/LogRow.tsx` *"hits only three prose lines"*; the current file has
  **two** occurrences of the word (line 2, *"one line of the log stream"*, and line 4, *"the live
  WebSocket stream"*), both prose about the two transports and neither a read of the field. Report what
  you actually count.

## Definition of done

`web/src/components/LogRow.tsx` renders `line.stream` in the chosen form with the other two options
argued away in the report; `web/src/api/types.ts:352` widens the union to include `''` and the
whole-`web/src` consumer sweep is reported with `tsc` clean; `web/src/components/LogRow.test.tsx`
covers the new markup and `npm test`'s new pass count is reported against 291; `make web` and
`make dist-check` at real exit 0 with `web/dist` committed; `e2e/journeys/05-logs.spec.ts`'s
`readRows` reads `stream` and the F18 attestation asserts it on both arms; `go build`, `go vet`,
`go test ./... -count=1`, `make -s lint` at real exit 0; `make e2e E2E_PORT=8188` green twice with
counts against the 53 baseline; one mutation grep-confirmed applied and confirmed failing with a
message naming the defect; F49 and F50 closure wording in the report.
