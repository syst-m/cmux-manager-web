# WP45 — `web/src/**` + `web/dist/**`: the client catch-up WP40 handed forward, and three components whose only importer is their own test

**Owner:** deep-coder · **Wave:** 15 · **Base:** `main` @ `1958183`

## What this is

Two items that are one package because `web/dist` is a seam: the bundle is committed (repo rule 7), so
every `web/src` change this wave — from either item — has to land in exactly one rebuild, and two
packages editing `web/src` produces two competing bundles. Wave 14 proved the cost rather than only
asserting it: WP41 edited `web/src/api/types.ts` against this rule and the merge needed a byte-for-byte
rebuild comparison to show the bundle was unaffected.

Item 1 is transcription, not design — WP40 wrote the exact TypeScript in its report and this package
applies it. Item 2 is a decision the repo has been carrying since WP24.

## You own

- `web/src/api/types.ts`, `web/src/api/client.ts`, `web/src/api/client.test.ts`, `web/src/api/client-d.ts`
  if present
- `web/src/components/Chip.tsx`, `Drawer.tsx`, `SegmentedBar.tsx` and their `.test.tsx` files — plus
  whichever page file each one gets wired into, or all of them if they get deleted
- `web/dist/**` — rebuild and commit, with each `web/src` change in the same commit (repo rule 7)
- `web/src/**` generally, this wave: you are its only owner. If you need a file that is not yours, say
  so in the report rather than editing it.

## You do not touch

**Contested — other live packages own these right now:** `internal/api/**` (WP44),
`internal/collector/**` (WP46), `e2e/server.sh` and the `Makefile` (WP47).
**Deferred — nobody:** `e2e/playwright.config.ts` and `e2e/journeys/**` stay with the orchestrator this
wave, same as wave 14. If a journey needs updating for a component change, quote the spec and the lines
in your report; do not edit it.

## Counters you may claim

No shared sequence. If you add a component test file, it does not take a number.

## Scope

1. **Apply WP40's hand-forward exactly.** Three parts, all of them already written for you in
   `docs/work-packages/wave14-api-contract.md`'s Hand forward section — read that file, do not re-derive
   the shape:
   *(Corrected after merge: that section never contained the TypeScript this package says it did. Its
   line 103 reads only "The exact `confirm` parameter declaration, quoted…" and nothing in the repo or
   in docs/ holds a snippet — so "read that file, do not re-derive the shape" pointed at nothing, and
   the package's own prose was in fact the only specification. The fix was specified exactly enough to
   apply; the citation was the defect, not the instruction.)*
   - `web/src/api/client.ts:3` — the comment says "the spec's 46 paths / 48 operations"; the spec now
     declares 49 paths / 51 operations. Correct it.
   - `web/src/api/client.test.ts` — add `confirm: boolean` to the `Expectation` interface and the
     `hasParam(e.specPath, e.verb, 'confirm')` assertion beside the existing `dryRun` one, then set
     `confirm: true` on the 13 write rows and `false` on every other row. The exact snippet is in the
     hand-forward. *(13 true / 32 false across a 45-row table, confirmed after merge against the 13
     `#/components/parameters/Confirm` references api/openapi.yaml declares.)*
   - `web/src/api/types.ts` — WP40 says it needs nothing for `confirm` (it already types
     `confirm?: boolean` and `client.ts` already sends it). Verify that claim rather than trusting it:
     check the 13 named methods really do send `?confirm=true`, and if any does not, that is a finding
     to report, not a thing to silently patch.
     *(Corrected after merge: the claim holds — types.ts needs nothing — but the parenthetical mislocates
     the reason. `confirm?: boolean` is not in `types.ts` at all; it is `WriteBodyOptions.confirm` at
     `client.ts:252`, and all 13 write methods spread `...opts` into `write()`, which is the only place
     `confirm` reaches the query string. So types.ts needs nothing because the field was never there,
     not because it is already typed there.)*

   The grading here is the test's: once `confirm` is in the `Expectation` interface, every row that
   claims `confirm: true` is checked against the spec, so a row that lies about its own operation fails.
   That is the point — say in your report whether any row failed for the wrong reason before you fixed
   the row.

2. **`Chip`, `Drawer`, `SegmentedBar` — wire them in, or delete them.** Counted on the current tree,
   each has exactly one importer and it is its own `.test.tsx`. So all three are built, tested, and
   unreachable from any page: they render in CI and nowhere a user looks. This has been queued since
   WP24 as "wire them in or delete them" and every wave since has deferred it, which is the failure mode
   worth naming — a component with a green test is invisible, so nothing forces the decision.

   Make the decision and take the cheaper branch that is *correct*: for each of the three, either find
   the page where it belongs and use it there (WP24's mockups in `docs/ui-options/` are the reference for
   what it was built for), or delete the component and its test.
   *(Corrected after merge: `docs/ui-options/` does not exist — the mockups are in `docs/mockups/`, and
   design.md:363 confirms `docs/mockups/components.html` is the variant sheet this sentence means.)*
   Keep-or-delete per component is yours,
   and it is legitimate to keep one and delete two — say which and why, per component, in the report.
   Do not leave a fourth wave's queue holding this.

3. **Rebuild `web/dist` and commit it with each change.** Say in your report whether you ran `make web`
   or `npx vite build` — they are not equivalent and `make dist-check` is what notices. In a worktree
   `make web` skips `npm ci` when `web/node_modules` is a symlink; never run `npm ci` in a worktree,
   because it follows the symlink and empties the primary checkout's install.

## Rules that bind this package

- **The stack lock (plan.md §8 Q6):** React 19.3 + TypeScript + Vite 8 + hand-written CSS tokens +
  `@visx` + `d3-scale` + `react-router-dom` 7. No Tailwind, no CSS-in-JS, no component library, and no
  new dependency to fix a wiring gap.
- **Repo rule 7:** `web/dist` is committed so the Dockerfile and CI need no Node toolchain. A `web/src`
  change with no matching `web/dist` is an incomplete change.
- **`make e2e` resolves Playwright from `web/`** — `cd web && npx playwright test --config
  ../e2e/playwright.config.ts`. Run it that way or not at all.

## Tests

`cd web && npx vitest run` green, `make dist-check` green, `make lint` green.

`make dist-check` has to run on a **committed** tree — it grades `git status`, so an uncommitted merge
reads as drift even when the rebuild is byte-identical. Commit, then check.

## Definition of done

Every `web/src` edit and its `web/dist` rebuild in the same commit; item 1's three parts applied and the
`confirm` grading column live; item 2 decided per component with the reasoning in the report.

## Hand forward

- The final `client.test.ts` `Expectation` shape, since wave 16's contract work extends that table.
- Which of the three components survived, so no future wave re-queues the question.
