# WP81 — F61's secret half: a failing OIDC run's `trace.zip` carries the freeidp password in plaintext, nine times

**Owner:** deep-coder · **Wave:** 29 · **Base:** `main` @ `0d18576`
**Worktree:** `/home/cmux/workspace/git/wp81-e2e-trace-secret` (branch `wp81-e2e-trace-secret`)
**Register:** you may create **F65** for anything you find — see the numbering note below before you
take any number. The entry you are closing is
[F61](../FOLLOW-UPS.md), specifically its last paragraph; the CSP half of F61 stays open and is not
yours.

## Numbering, before anything else

F61 is one entry with two halves: the Chromium deferred form-action block (the body of the entry)
and the trace-embedded password (its last paragraph). You are closing the second half; the CSP half
stays open. **Your register number is F65** — F64 is pre-allocated to WP80, which is running against
the same base right now, and taking a number off the end of a listing you have not opened is how two
branches end up both creating F64.

## What this is, measured

Project rule 6 says secrets are never returned raw and a warning about one must name the field and
the file, never echo the value. The e2e harness obeys that in its source — `16-oidc-login.spec.ts:102`
comments `/** Parse the fixture password out of the 0600 file. Never echo the result. */` and the
function prints only `${#PW}` — and then Playwright writes the value into the failure artifacts
anyway.

Measured on the trace the last failing run left in
`e2e/test-results/16-oidc-login-16-oidc-logi-262b9--on-screen-and-at-api-v1-me-chromium-oidc/`
(the `me.username` failure, 309 KB `trace.zip`, 30 entries):

| where | plaintext occurrences |
|---|---|
| `test.trace` | 2 |
| `1-trace.trace` | 4 |
| `0-trace.trace` | 1 |
| `0-trace.network` | 1 |
| `resources/01d3486803f0032d7379ef9b7198a8769aee40f4.dat` | 1 |
| **total** | **9, across 5 of the 30 entries** |
| `error-context.md` | 0 |

Three things follow from that table and they are the reason this is a package and not a one-liner.

**The leak is not only the filled field.** WP78's report says the trace "embeds the filled password
field", which is true and is the smaller half. `1-trace.trace` carries four copies and `test.trace`
two — the DOM snapshots and the action log — and separately `0-trace.network` plus a `resources/*.dat`
carry it as the **request body** of the `POST /signin` the spec makes at `:199` with
`form: { csrf_token, auth_request, username, password }`. So a fix that masks the input element leaves
the body in the trace, and a fix that removes the `.fill()` at `:192` leaves four copies in the DOM
snapshots of the pages visited afterwards. You have to close both surfaces or say which one you left
and why.

**`test-results/` is gitignored (`.gitignore:29`) so nothing is committed — and that is exactly why
it still matters.** The artifact's whole purpose is to be shared: opened locally to debug a red test,
or uploaded to a PR, or attached to a report. `e2e/playwright-report/` is gitignored on the same line
for the same reason. Anyone who follows the natural instinct — "here's the trace from the failing
run" — ships the contents of a 0600 file to whoever they send it to. The 0600 mode protects the file
on disk and nothing else.

**The leak only exists on failure, which is exactly when the artifact is kept.** `use.trace` is
`'retain-on-failure'` (`e2e/playwright.config.ts:126`) and `video` is the same at `:130`. A green OIDC
run writes nothing; a red one writes the password. So the failure path — the one you actually read
artifacts for — is the one that leaks, and turning tracing off for the project removes the artifact
from precisely the runs that need it. That tradeoff is the design decision and you have to make it
explicitly rather than inheriting `trace: 'off'`.

## The options, and the one this brief prefers

1. **`trace: 'off'` in the `chromium-oidc` project's `use` block** (`playwright.config.ts:153-159`).
   Complete — no DOM snapshot, no network record, no resource — and it costs the debugging artifact
   for the one leg in this suite that has produced the two most valuable findings in the repo's
   history (F58's ES256 defect and F63's empty username both surfaced there).
2. **Keep the trace, stop routing the secret through a traced surface.** The spec's `.fill()` at
   `:192` is redundant — the leg fills the on-screen form and then submits through
   `page.request.post(...)` at `:198` instead of clicking, per F61 — so the fill exists only to make
   the DOM carry the value. Dropping it removes the action-log and post-fill snapshot copies. The
   `form:` POST's body copy survives, because Playwright traces APIRequestContext calls too.
3. **Both**: drop the redundant `.fill()` *and* scope the project's trace to
   `{ snapshots: 'off' }`-equivalent settings so the action/network record survives without the body.
   Investigate what `trace` actually accepts in the installed Playwright version before proposing
   this — `trace` is a string union plus an object form and which keys exist is version-dependent;
   check `web/node_modules/@playwright/test/types/types.d.ts` rather than the docs you remember.

The brief prefers **3 if it is achievable in the installed version, 1 if it is not**, and rejects 2
alone as half a fix. Say which you picked and why, and if you pick 1, say what you lost — the report
is where the next reader learns that the OIDC leg has no trace, so it has to say so on purpose.

## Constraints

- **Never put the password in a commit, a report, or a log line.** Report occurrence *counts* and
  file names, the way the table above does. If you need to prove a value is gone, prove it by
  absence-of-a-known-string computed at runtime (hash, length, or a read from the file), not by
  pasting it.
- **`e2e/lib/session.ts` is not yours** — it is the local-login path and its password comes from
  `e2e/lib/fixtures.ts`, a checked-in fixture, not from the 0600 file. Do not extend this fix there
  on the theory that it is the same problem; it is not.
- You own **`e2e/playwright.config.ts`** and **`e2e/journeys/16-oidc-login.spec.ts`**. Nothing else.
  `internal/**`, `web/**`, `Makefile`, `deploy/**`, `docs/**` are not yours, and `docs/FOLLOW-UPS.md`
  is orchestrator-owned — register text goes in your report.
- **Do not change what the leg asserts.** The spec's assertions are WP78's and one of them is
  currently red pending WP80; your changes must not touch the assertion set, only how the run is
  recorded. If a change of yours forces an assertion to change, stop and say so in the report.

## Gates

```
cd /home/cmux/workspace/git/wp81-e2e-trace-secret && npx playwright test --list
cd /home/cmux/workspace/git/wp81-e2e-trace-secret && make e2e E2E_PORT=8140
```

`E2E_PORT=8140` — wave 27's packages held 8110/8111/8112 and 8120, and WP80 has 8130.

`--list` must still report **58 tests in 16 files** — a config edit that silently drops a project or
a spec shows up there first, and it is cheaper to find there than in a run. The `make e2e` run will be
**57 passed / 1 failed** while WP80 has not merged: that failure is F63 and it is not yours to fix.
Say so in the report rather than "fixing" it.

If you can produce a trace from your own run, verify the fix the same way it was measured: build the
password string from the file at runtime and count its occurrences in each trace entry, before and
after. A fix you have not measured is a guess.

## Report must contain

1. The SHA on the first line.
2. Which option you took, and what it cost.
3. The before/after occurrence counts per trace entry, in the table shape above.
4. The `--list` output and the playwright summary line, read in full.
5. Whether the `.fill()` at `:192` was load-bearing for anything besides the trace — check this
   rather than assuming, the leg's F61 shape is subtle and the comment at `:194-197` explains why the
   POST goes through the request context.
6. Anything you found beyond F61's last paragraph, as an **F65** entry in your report.
