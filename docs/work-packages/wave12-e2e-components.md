# WP33 — e2e component-coverage closure (CommandPalette, ConfirmDialog)

Wave 12. Base commit `1f882b1`. Model: standard. Branch `wp33-e2e-components`.

## The finding this package exists for

The standing requirement is *"UI/UX testing to 100% of every UI component that is either user
interactable OR presents data to the user — everything should be tested and validated, in the way
of a day-in-the-life."* That requirement had never been measured, only asserted. Measured against
the current tree:

| | count |
|---|---|
| Components in `web/src/components/` | 20 |
| …that any page actually renders | 17 |
| …asserted by at least one Playwright spec in `e2e/journeys/` | 15 |
| Pages in `web/src/pages/` | 11 |
| Specs in `e2e/journeys/` | 11 (one per page, 01–11) |

Page-level coverage is therefore 11/11 and component-level coverage of the *rendering* set is
15/17. The two components that render, are user-interactable, and have no Playwright assertion at
all are:

- **`CommandPalette`** (`web/src/components/CommandPalette.tsx`, root class `palette-scrim`) —
  imported by `web/src/App.tsx`, present in the committed bundle, opened by ⌘K/Ctrl+K. It is the
  app's primary keyboard navigation surface and the only interactable component with zero e2e
  coverage on the shell itself rather than on a page.
- **`ConfirmDialog`** (`web/src/components/ConfirmDialog.tsx`, root class `dialog-scrim`) —
  imported by `web/src/pages/Secrets.tsx` and `web/src/pages/MachineDetail.tsx`. Its contract (the
  title, the body, the confirm/cancel pair, and where used the type-to-confirm gate) is asserted in
  `ConfirmDialog.test.tsx` against a stub, and in `08-secrets.spec.ts` only incidentally, as part of
  grading the reveal failure path — not as a test of the dialog.

Each has a `*.test.tsx` (vitest). Those cover render-shape; they cannot catch the class of bug
Playwright catches here, which is *"the component is mounted but the thing it acts on is wrong"* —
the palette offering a route that no longer exists, the dialog confirming an action whose endpoint
moved. That is the same division of labour `08-secrets.spec.ts` documents in its own header.

## Recorded separately — not this package's job

Three components are exported, unit-tested, and **imported by nothing**: `Chip`, `Drawer`,
`SegmentedBar`. All three are specified in `docs/design.md` (§297, §292, §290) and named in the
`components.html` variant sheet at `docs/design.md:363`, and all three have a passing
`*.test.tsx`. `SegmentedBar`'s class `seg-bar` does not appear in the committed `web/dist` bundle
at all — Vite tree-shook it out, which is the mechanical proof that nothing renders it.

These are not test gaps. A component that never renders is not "presented to the user", so the
100% requirement does not reach them; and a unit test on dead code is the case the
parallel-plan-execution skill calls a test that guards a contract no code implements. Deciding
whether to wire them into the pages the design names or delete them is a **design decision the
orchestrator owns**, recorded in the wave-12 README, and it is deliberately *not* handed to this
package — an agent that "fixes" it by rendering three unused components in three pages is making a
design change under a test-writing brief.

Do not touch `Chip.tsx`, `Drawer.tsx`, `SegmentedBar.tsx`, or their tests. Do not add specs for them.

## You own

- `e2e/journeys/12-command-palette.spec.ts` — new file
- `e2e/journeys/13-confirm-dialog.spec.ts` — new file

New files only. Two files, both new, nothing else.

## You do not touch

- **The existing 11 specs** (`e2e/journeys/01-*.spec.ts` … `11-*.spec.ts`). They are on the queue for
  the wave-12 contract/client/dist/e2e seam, which will edit them to stop asserting 501s on routes
  WP28 is making real. An edit here collides with that, for free.
- `e2e/lib/fixtures.ts`, `e2e/lib/session.ts`, `e2e/lib/screenshots.ts` — the harness. If a helper
  you want does not exist, write it *inside your spec file*, not in `lib/`.
- `e2e/playwright.config.ts` — the seam config. Do not add a project, change `workers`, change
  `testDir`, or touch `reuseExistingServer`.
- `e2e/server.sh`, `e2e/fake-kube-api.mjs`, `e2e/fixtures/kube.json` — the fixture cluster.
- **Everything under `web/`** — `web/src/**` and `web/dist/**`. `make e2e` serves the *committed*
  `web/dist` bundle (embedded by `api/embed.go`/`web/embed.go`), not `web/src`, so a `web/src` edit
  you do not rebuild would be invisible to your own tests, and a rebuild you do would dirty a
  generated artifact this package does not own. The components you are testing already exist in the
  committed bundle; assert on what is there.
- **Everything under `internal/` and `api/`** — `internal/api/**` is WP28's, still in flight at
  `a156c807cd676c561`. `api/openapi.yaml` is the contract seam.

## Tasks

1. **Establish the baseline before writing anything.** In your worktree run `make e2e` and record the
   result — all 11 existing specs, pass/fail, with the real output, not just the exit code. If the
   baseline is not green at `1f882b1`, stop and report that rather than writing specs on top of a
   red suite; a new spec failing against a pre-existing failure is unattributable.
2. **`12-command-palette.spec.ts`** — grade the palette against `App.tsx`'s own route list rather
   than against a hardcoded expectation: read the target set from the component, then assert the
   rendered palette offers exactly that set. Cover open-by-keypress, filter-by-typing,
   select-by-Enter (assert the navigation actually lands on the route), close-by-Escape, and
   close-by-scrim-click. Assert the empty-search state and the no-matches state separately.
3. **`13-confirm-dialog.spec.ts`** — cover the dialog at both call sites. For each: reach the state
   that raises it, assert title/body/confirm/cancel are the ones the component defines, take the
   **cancel** path and assert the underlying state is unchanged, then take the **confirm** path and
   assert the result the app reports (including the failure path — the underlying endpoints are
   largely `notImplemented` at `1f882b1`, so the honest assertion is the error the UI surfaces, the
   way `08-secrets.spec.ts` asserts the reveal failure rather than a stubbed success). Where the
   call site uses the type-to-confirm gate, assert the gate rejects a wrong string and accepts the
   right one.
4. **Prove the specs are not decoration.** For each new spec, mutate the component it grades in a
   throwaway copy — change the palette's route list, change the dialog's title, invert a
   confirm/cancel handler — confirm the spec fails *with a message naming that thing*, then restore.
   Make your mutation different from the obvious deletion, and grep to confirm the mutation actually
   applied before you record the result. Do this on a scratch copy of `web/src`, not in the repo:
   you do not own `web/src`, so restore it exactly and show `git status` clean apart from your two
   new files.
5. Report the baseline, the two new specs' results, and the two mutation results.

## Gate

- `make e2e` green, 13 specs, from a clean worktree at your branch tip.
- `git diff --name-only 1f882b1..HEAD` lists exactly the two new spec files.
- No `web/dist` change in the diff (you must not rebuild it).

## If an instruction here is wrong

Say so and explain why rather than implementing it. In particular: if you find that the palette or
the dialog cannot actually be driven through the browser at `1f882b1` — a handler that never fires,
a dialog that cannot be opened because its trigger is itself a stub — that is a finding about the
components, and reporting it is more valuable than writing a spec that works around it.
