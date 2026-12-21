# WP48 — `docs/testing/matrix.md` + `docs/plan.md`: re-derive the coverage record against the tree that exists

**Owner:** deep-coder · **Wave:** 16 · **Base:** `main` @ `28c8e22`

## What this is

The matrix's headline numbers are wrong and two of its four remaining gaps are closed. Both halves
are the failure mode the file itself describes in §4 — *"four of WP12's eleven gaps were closed by
the WP13/WP14 merges and never marked"* — which it then proceeds to reproduce.

Measured on `main` at `28c8e22` today, not copied from the previous §5:

- `cd web && npx vitest run` → **38 files, 284 tests**. The matrix's §5 says *"287 vitest tests
  across 39 files"*. The delta is WP45 deleting `SegmentedBar.test.tsx` (7 tests) plus 4 tests
  WP45's `client.test.ts` work added; the file has not been re-derived since (`mtime` 2026-12-20).
- **G2 is closed.** `handleSessionEvents` exists at `internal/api/sessions.go:125`. The gap's own
  "closes when" clause reads *"`internal/api/sessions.go` implements the route"* — it does, and the
  row still says `open — blocked on M3`.
- **G3 is closed.** `internal/api/stubs_test.go` keeps exactly two rows, `GET /api/v1/query` and
  `GET /api/v1/query_range`. Every route G3 names as 501 — `/containers`, `/logs`, `/connect`,
  `/stats`, `/drift` and the three websocket routes — has had a handler since WP43 and the M4 merge.
- **G9's live half closes with G3.** It was blocked on "G3's 501 `/stats`", which is no longer 501.
- `docs/plan.md`'s M3 row contains a self-contradiction: it says *"the read path half is 29 of 50
  routes"* and, in the same cell, *"All 50 route patterns have handlers as of `4f0909f`"*. The
  29/50 figure is the stale one.

So the honest gap list is four, not seven: **G1** (needs a session status the API never emits),
**G4** (the auth-mode harness constraint — WP50's package this wave), **G6's per-page half**
(WP51's package this wave), **G11's palette half** (WP49's package this wave).

## You own

- `docs/testing/matrix.md`
- `docs/plan.md` — the M3 row's route count and the re-check stamp, and nothing else in it

## You do not touch

**Contested — other live packages own these right now:** `e2e/journeys/**` (WP49), `e2e/server.sh`,
`e2e/playwright.config.ts`, `Makefile` (WP50), `web/src/**` and `web/dist/**` (WP51).
**Deferred — nobody:** `docs/work-packages/**` is the orchestrator's, including `merged-branches.md`.

## Counters you may claim

No shared sequence. No migration, no `D-n`, no enum member.

## Scope

1. **Re-derive every number in §5 from the tree.** The vitest count is already measured for you
   (38 files / 284 tests — re-run it yourself to confirm, don't take this paragraph's word). The
   journey count (*"38 journey tests across 11 legs"*) has to be re-counted from
   `e2e/journeys/*.spec.ts` — read the files and count the `test(...)` calls per leg. If WP49's
   palette leg lands while you work, count it or say you counted the pre-WP49 tree; do not count a
   file you did not read.
2. **Close G2, G3 and G9's live half with the evidence quoted** — `sessions.go:125` for G2, the two
   surviving `stubs_test.go` rows for G3. Keep the rows in the register; change their Status and say
   what closed them. The file's convention is that a closed gap keeps its row and names the closing
   package (see G5, G7, G8, G10), so follow it rather than deleting.
3. **Update the §5 "component only" list for WP45's decision.** WP45 wired `Chip` and `Drawer` into
   pages and deleted `SegmentedBar` outright, so the list of five (`Chip`, `CommandPalette`,
   `Drawer`, `SegmentedBar`, `LogRow`) is wrong on two counts. Check which pages now import `Chip`
   and `Drawer` and whether an existing journey leg therefore reaches them.
4. **Fix the M3 row's route count** and stamp the re-check the way the M4 row is stamped.

## Rules that bind this package

- **Every number you write needs a command behind it**, and your report lists the commands. A count
  with no command is a number you inherited, which is how this file went stale.
- **Do not improve prose that is already correct.** This is a re-derivation, not a rewrite. The
  file's voice carries decisions (why a stub is deliberate, why a mock is a division of labour) and
  rewriting it loses them.
- `make lint` green. It is broader than `lint-go` and includes `gen-licenses.py --check`, which a
  docs-only change can still break.

## Definition of done

Both files describe the tree at `28c8e22`; every §5 number is one you ran; G2/G3/G9 carry the
closure evidence rather than a stale `open`; the M3 row says one consistent thing about route
coverage. In your report, separate what you verified by opening a file from what you could not
verify — that distinction is the deliverable, not an admission.
