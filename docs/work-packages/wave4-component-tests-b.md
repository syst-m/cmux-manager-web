# WP14 — component tests, slice B: the eight interactive components, plus the untested app/state modules

Wave 4. The second half of the component-coverage work: the eight components a user *acts on*, plus the
five `web/src` modules that have no test file and are not components (`App.tsx`, `routes.ts`,
`lib/format.ts`, and the three `state/*.ts`). WP13 takes the twelve data-presenting components; together
the two packages close the "100% of every UI component that is either user-interactable or presents data"
bar with nothing left unassigned.

## You own

- `web/src/components/{CommandPalette,ConfirmDialog,Drawer,MachineCard,Tabs,Terminal,Toasts,TypeToConfirm}.test.tsx`
  — eight files, one per component.
- `web/src/lib/format.test.ts` — verified absent. WP13 tests formatting *through* the components that call
  it; this file tests the exported functions directly.
- `web/src/state/app.test.ts`, `web/src/state/live.test.ts`, `web/src/state/store.test.ts` — verified absent.
- `web/src/App.test.tsx` and `web/src/routes.test.ts` — verified absent.

(The full existing web suite is 11 page tests plus `api/client.test.ts` and `api/client.test-d.ts` — 20
files total. Everything else under `web/src` that WP12/13/14 don't own is already covered, so nothing in
this wave duplicates an existing test.)

## You do not touch

- The components and modules themselves. **Read-only on the implementation.** Report bugs in
  `FOLLOW-UPS`; only change a source file if your report names the exact lines and why the test could not
  pass without it.
- `web/package.json` / `web/package-lock.json` — WP12 owns those this wave. **Do not add
  `@testing-library/react`** or anything else; use the existing harness.
- `web/src/test/harness.tsx` — use it, don't edit it. Read it first: `render`, `renderAt`, `mount`, `res`,
  `textRes`, `installFetch`, `tableWith`, `withFetch`, `signInAs`, `resetStores`, `seedMachines`, `text`,
  `click`, `setValue`, `setSelect`, `submit`, `stubWebSocket`, `FakeSocket`.
- `web/src/components/*` owned by WP13, `web/src/pages/**` (all 11 have tests), `e2e/**`, all Go files,
  root files, `docs/**`.

## The bar for the eight interactive components

Interaction tests need more than a render assertion. For each: **what the user does, what the component
does back, and what it sends over the wire.**

1. **`CommandPalette`** — opens on its keybinding, filters as you type, keyboard navigation (arrow/enter/
   escape), and that selecting a command invokes exactly the action it names. Test the *closed* state too:
   a palette that renders while closed is a11y-broken and invisible in a screenshot.
2. **`ConfirmDialog`** and **`TypeToConfirm`** — the confirm-gate contract (`api.md` §1.7: `scale` and
   `host-key regenerate` need a confirmed dry-run first). Test that the confirm action is disabled until
   the exact string matches, that a near-miss does not enable it, and that the emitted action carries the
   `confirmed` flag the audit record depends on. These two are the UI half of a documented API contract —
   the highest-value tests in this package.
3. **`Drawer`** — opens, closes, and the focus/focus-return behaviour. Test that content rendered into a
   closed drawer is not reachable.
4. **`MachineCard`** — the buttons it renders per machine state, which ones are enabled for which role,
   and the request each fires (assert against the harness's fetch-call capture, not just that a click
   happened).
5. **`Tabs`** — switching changes the panel, the active tab is marked, and a disabled tab does not switch.
6. **`Terminal`** — the `@xterm/xterm` + `@xterm/addon-fit` mount path and the `stubWebSocket`/`FakeSocket`
   wiring: that an attached socket receives what was typed and that incoming frames reach the terminal.
   Also the detach/unmount path — a leaked socket on unmount is a real bug class. And the role gate:
   `pods/exec` is a write-equivalent permission and the terminal is role-gated (project rule 5), so test
   that a role without exec gets the disabled state rather than a live terminal.
7. **`Toasts`** — that a toast renders, auto-dismisses on its documented timer, and that the dismiss path
   works. Use fake timers rather than real sleeps.

## The five non-component modules

- **`lib/format.ts`** — every exported formatter, every unit boundary, zero/negative/NaN/undefined, and
  the durations/bytes/rates the spec names. This is the module every number on the dashboard flows
  through; a wrong suffix is a wrong dashboard.
- **`state/store.ts`, `state/app.ts`, `state/live.ts`** — the store's subscribe/notify contract, that a
  mutation notifies subscribers exactly once, that `live.ts`'s WebSocket lifecycle connects, reconnects
  and cleans up (an un-unsubscribed listener is a leak that shows up as duplicate renders), and that
  `resetStores` actually resets — the harness calls it between every test, so a store that does not reset
  makes the whole suite order-dependent.
- **`App.tsx` + `routes.ts`** — that every route in the router table renders a real element (not a
  placeholder), that an unknown path lands on the documented not-found, and that the shell renders nav for
  the signed-in role.

## Verification

```sh
cd <worktree>/web
npx vitest run src/components src/lib src/state src/App.test.tsx src/routes.test.ts
npm run test                                        # whole suite, nothing regressed
npm run typecheck                                   # must stay clean
```

Mutation-test at least three (one interactive component, one state module, one formatter): break the
implementation, confirm the test fails with a message naming the defect, restore byte-identical, and
confirm the mutation applied before reporting.
