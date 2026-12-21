# WP51 — `web/src/pages/*.test.tsx`: the per-page skeleton assertion G6 has been carrying since WP12

**Owner:** deep-coder · **Wave:** 16 · **Base:** `main` @ `28c8e22`

## What this is

G6's remaining half, and the only open gap that is pure web-side work. The matrix says the
component half is closed (`Skeleton.test.tsx`, 7 tests, all three exports) and then names what is
left: *"The remaining half — nine pages render a skeleton their own page test does not assert — is
not closeable from the e2e side (the live server answers too fast to hold a page in `loading` except
where a 501 parks it there), and would need each page test to assert its own pre-fetch render."*

Two pages do it today — `Overview` asserts `.skel-stat`, `Audit` asserts `.skel-rows` — and the
other nine don't. That asymmetry is the whole gap: a page whose fetch resolves is tested, a page
whose fetch is *pending* is tested only on two of eleven routes, so a page that renders nothing at
all while loading passes its own test.

This is also the item that most directly serves the standing requirement that every UI component
which presents data to the user be tested in both of its data states, not one.

## You own

- `web/src/**` and `web/dist/**` — you are the only web owner this wave (repo rule 7 makes `web/dist`
  a seam: one rebuild per wave, one owner)
- specifically `web/src/pages/*.test.tsx`, which is where nearly all your work lands

## You do not touch

**Contested — other live packages own these right now:** `e2e/journeys/**` (WP49), `e2e/server.sh`,
`e2e/playwright.config.ts`, `Makefile` (WP50), `docs/**` (WP48).
**Deferred — nobody:** `web/src/api/client.ts` and `web/src/api/types.ts` are hand-maintained and
were just settled by WP45; if a page test needs a signature change in either, **quote it in your
report rather than editing it.**

## Counters you may claim

No shared sequence. Page test files do not take numbers.

## Scope

1. **For every page under `web/src/pages/` that has a loading state, assert it in that page's own
   test**: render with the fetch pending, assert the skeleton, resolve the fetch, assert the content.
   `Overview.test.tsx` and `Audit.test.tsx` are the existing pattern — match their shape rather than
   inventing a second idiom for the same thing.
2. **For pages with no loading state, say so rather than adding one.** A page that renders
   synchronously has no skeleton to assert, and adding a loading branch purely to satisfy a gap row
   is the wrong fix — it ships UI to pass a test. The report must distinguish "asserted", "has no
   loading state", and "has a loading state and I did not get to it", per page.
3. **Count the pages from the directory, not from the matrix.** The matrix says eleven pages and nine
   lack the assertion; WP45 changed the component set since. List `web/src/pages/`, count, and report
   the real denominator.
4. **`web/dist`: rebuild and commit with each `web/src` change** (repo rule 7). If a change is
   test-only, say whether the bundle changed anyway and run `make dist-check` **on the committed
   tree** — it grades `git status`, so an uncommitted change reads as drift even when the rebuild is
   byte-identical.

## Rules that bind this package

- **The stack lock (plan.md §8 Q6):** React 19.3 + TypeScript + Vite 8 + hand-written CSS tokens +
  `@visx` + `d3-scale` + `react-router-dom` 7. No Tailwind, no CSS-in-JS, no component library, and
  **no new dependency to make a skeleton easier to assert** — if the existing test helpers can hold a
  promise pending, use those.
- **`make dist-check` has to run on a committed tree.** Commit, then check.
- **Never run `npm ci` in a worktree** — `web/node_modules` is a symlink and `npm ci` follows it,
  emptying the primary checkout's install (`3f54d53`).
- **Run on `E2E_PORT=8132`** if you run e2e at all; your work is vitest-side, so you may not need to.

## Tests

`cd web && npx vitest run` green, `make dist-check` green, `make lint` green.

The load-bearing tests are the new per-page assertions. The orchestrator's mutation will be to
remove one page's skeleton render (not the assertion) and confirm that page's test fails naming the
missing skeleton — so keep each page's loading branch in one place a one-line mutation can remove,
rather than spreading it across the render.

## Definition of done

Every page accounted for in the report as asserted / no-loading-state / not-reached, `web/dist`
rebuilt with the changes, and the three gates green.
