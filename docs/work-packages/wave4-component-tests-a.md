# WP13 — component tests, slice A: the twelve data-presenting components

Wave 4. `web/src/components/` has 20 components and **none of them has a test file** — all 11 pages do,
the components they compose do not. The user's bar is that every component that is *user-interactable* or
*presented data to the user* must be tested and validated. This package takes twelve of the
data-presenting twelve; WP14 takes the eight interactive ones.

## You own

- `web/src/components/{Card,Chip,EmptyState,ErrorBoundary,Fingerprint,LogRow,Meter,SegmentedBar,Skeleton,Sparkline,StatTile,StatusDot}.test.tsx`
  — twelve files, one per component. Nothing else.

## You do not touch

- The components themselves. **Read-only on `web/src/components/*.tsx`.** If a component has a bug, write
  the test that proves it and report it in `FOLLOW-UPS`; only change the component if your report names
  the exact lines and why the test could not pass without it.
- `web/package.json` and `web/package-lock.json` — WP12 is the sole owner this wave. **Do not add
  `@testing-library/react`** or any other dependency. Use the existing harness.
- `web/src/test/harness.tsx` — use it, don't edit it. It exports `render`, `renderAt`, `mount`, `res`,
  `textRes`, `installFetch`, `tableWith`, `withFetch`, `signInAs`, `resetStores`, `seedMachines`, `text`,
  `click`, `setValue`, `setSelect`, `submit`, `stubWebSocket`, `FakeSocket`. Read it first; it is 345
  lines and it is the API all 11 existing page tests are written against.
- `web/src/pages/**` (all 11 already have tests), `web/src/lib/**`, `web/src/state/**`, `web/src/App.tsx`,
  `web/src/routes.ts`, `e2e/**`, all Go files, root files, `docs/**`.

## The bar for each of the twelve

A component test is not "it rendered without throwing". For each component cover, as applicable:

1. **Every prop it accepts**, including the ones pages rarely pass. A prop no page uses is a prop no one
   maintains, and it is where the crashes are.
2. **Every state it can be in** — default / loading / empty / error / populated. `EmptyState` and
   `Skeleton` exist *only* to be states, so test the states that render them at their call sites.
3. **The data it presents is the data it was given.** This is the substantive one for `Meter`,
   `SegmentedBar`, `Sparkline`, `StatTile`, `Fingerprint`: assert the rendered value, the formatted string,
   the scaling, and the thresholds. A `Meter` that renders 100% for a 12% input renders fine and lies —
   which is the failure mode a dashboard can have.
4. **Formatting edge cases** — zero, negative, very large, missing/undefined, and the boundary values
   where a formatter switches unit. Cross-check against `web/src/lib/format.ts`'s documented contract.
5. **`ErrorBoundary`** specifically: that a child that throws is caught, that the fallback renders, and
   that the boundary's reset path works. A boundary that swallows without showing anything is
   indistinguishable from a blank page.
6. **`StatusDot` / `Chip`** — every status in the enum renders, with the colour class the token system
   assigns it, and an unknown status does not render an unstyled dot.

## Verification

```sh
cd <worktree>/web
npx vitest run src/components                     # your twelve, all green
npm run test                                        # the whole web suite, nothing regressed
npm run typecheck                                   # must stay clean
```

Then mutation-test at least three of your twelve (the skill's rule — a passing test is evidence only if it
would have failed): break the component each guards (change a threshold, drop a prop branch, swap a
format call), confirm the test fails *with a message naming the defect*, and restore byte-identical.
Confirm each mutation applied before believing the result, and report which three and what each said.
