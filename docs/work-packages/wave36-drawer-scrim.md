# WP91 — F74: `Drawer`'s scrim stacks over its own panel, so the sheet's Close button takes no clicks

**Owner:** deep-coder · **Wave:** 36 · **Base:** `main` @ `d476720`
**Worktree:** `/home/cmux/workspace/git/wp91-drawer-scrim` — `cd` to it on **every** command. The
primary checkout at `/home/cmux/workspace/git/cmux-manager-web` is off-limits while you run; it is on
`main` and other work lands there.
**Register:** you **close F74**. Read it first — it is the spec. `docs/FOLLOW-UPS.md` and
`CHANGELOG.md` are orchestrator-owned: put your register text in your report, do not edit either file.
**Do not create a new F-number.** If you find a second defect, describe it in your report; one number
already exists for this one and it is yours to close.

## What this is

F74, filed by WP90 (wave 35, merged `031d715`) and re-derived by the orchestrator at `d476720` before
this brief was written — the diagnosis is confirmed, not assumed:

`web/src/components/Drawer.tsx:43` renders its scrim as a **sibling** of the panel:

```tsx
<div className="dialog-scrim" onClick={onClose} aria-hidden="true" />
<div className="drawer" role="dialog" …>
```

and the stylesheet puts that scrim *above* the panel it is supposed to sit behind:

| selector | file:line | z-index |
|---|---|---|
| `.scrim` | `web/src/styles/app.css:326` | **40** |
| `.drawer` | `web/src/styles/app.css:340` | **41** |
| `.dialog-scrim` | `web/src/styles/app.css:349` | **50** |

`.dialog-scrim` is the *dialog* scrim — it also carries `display: grid; place-items: center`, because
`ConfirmDialog.tsx:58-59` nests its `.dialog` **inside** it and needs the centring. `Drawer` borrowed the
class without the nesting, so it inherited z-index 50 over its own z-index 41 panel: the scrim covers the
whole sheet, Close button included, and the ✕ at `Drawer.tsx:54` is unclickable. WP90's suite found it by
doing the one thing nobody had done — clicking it. It timed out after 60 seconds.

**The fix the CSS already anticipates.** `app.css` ships a `.scrim` at z-index 40, one below `.drawer`'s
41 — a pairing built for exactly this and used by **no component in the repo** (`grep -rn
'className="scrim"' web/src/` returns nothing on `d476720`). The intended shape is `.scrim` + `.drawer`
as a pair, and `Drawer.tsx` reached for `.dialog-scrim` instead. So the primary fix is one class name at
`Drawer.tsx:43`. Argue in your report whether that is the whole fix or whether the two classes should be
collapsed into one with a modifier — and if you decide `app.css` itself should change, say why the 40/41
pairing is the wrong shape rather than just unused.

**What unblocks.** `e2e/journeys/09-audit.spec.ts:181` currently closes the sheet by clicking the
scrim's corner (`{ x: 8, y: 8 }`) with a comment saying that is "the honest one to assert **until the
button starts taking clicks**". Restore the ✕-button assertion that comment defers — the button must now
be the thing the test clicks, and the deferred assertion is part of this package's deliverable, not an
optional extra. Keep the scrim-click assertion too: both are documented close paths (`Drawer.tsx:2-4`
names scrim-click and Escape) and F74's whole lesson is that an unasserted close path is an untested one.
Assert Escape as well if it is not already asserted — `Drawer.tsx:26-31` implements it and a keyboard-only
close path is the one a z-index bug like this survives unnoticed through.

## What to build

- `web/src/components/Drawer.tsx` — the fix.
- `web/src/styles/app.css` — only if you argue the class-collapsing case above; the one-class-name fix
  needs no CSS change and that is the default.
- `web/src/components/Drawer.test.tsx` — the Vitest side must still pass, and must be **updated** if it
  asserts on `.dialog-scrim`. A Vitest test that passes because it queries a class you deleted is a test
  that was never asserting anything; check what it queries and make it assert the new structure.
- `e2e/journeys/09-audit.spec.ts` — restore the ✕ assertion, keep the scrim assertion, add Escape.
- `e2e/COVERAGE.md` — regenerate. `make coverage-check` (added in `5f97e3d`) fails the lint umbrella if
  the committed matrix is stale relative to `web/src`, so a `web/**` change that changes a component's
  evidence **must** ship its regenerated matrix in the same commit. Run `python3 e2e/lib/coverage.py`
  then commit the result; do not hand-edit it.

## What you must not break

- **`ConfirmDialog.tsx`** and `13-confirm-dialog.spec.ts` — the dialog's scrim nesting is correct and is
  the model, not the target. `13-confirm-dialog.spec.ts:188` clicks `.dialog-scrim` for the *dialog*;
  your change must not affect it.
- **`e2e/lib/coverage.py`** — WP90's generator, merged `031d715`. Run it, don't edit it. If a
  `web/**` fix makes it classify something wrong (e.g. it now finds a component the matrix didn't list),
  name the lines in your report rather than editing the generator.
- **`Makefile`**, **`.github/workflows/**`**, **`docs/**`**, **`CHANGELOG.md`** — not yours.
- **`web/src/pages/Audit.tsx`** — it renders `Drawer`; don't edit it unless the fix genuinely needs it,
  and then quote the lines.
- **The other 15 specs' assertions** — you may not weaken or delete an existing test to get green.
- **Secrets.** The e2e freeidp password is at
  `/home/cmux/.secrets-cmux-manager-web-e2e-freeidp-password` (mode 0600) — read it with
  `grep -m1 '^password=' … | cut -d= -f2-` and print only its length. Never echo it.

## Gates

```
cd /home/cmux/workspace/git/wp91-drawer-scrim && go build ./... && go vet ./...
cd /home/cmux/workspace/git/wp91-drawer-scrim && go test ./... -count=1
cd /home/cmux/workspace/git/wp91-drawer-scrim && make -s lint
cd /home/cmux/workspace/git/wp91-drawer-scrim && make render-check
cd /home/cmux/workspace/git/wp91-drawer-scrim && make web
cd /home/cmux/workspace/git/wp91-drawer-scrim && make e2e E2E_PORT=8401
```

Read the output, not the exit code: `make -s lint` must print `0 issues.` **and** the
`coverage-check: e2e/COVERAGE.md is current (N components).` line. The canonical Playwright count on
`d476720` is **61 passed** (56 `[chromium]` + 5 `[chromium-oidc]`); with the OIDC secret absent it is
`5 skipped / 56 passed`. Report per project, not as a total — F72's lesson. Redirect the e2e output to a
file and grep the summary line; `make e2e | tail -8` hides it.

**A fresh worktree needs the `web/node_modules` symlink before `make e2e`** (`Makefile:246-251`: in a
worktree it is a symlink to the primary checkout's install and `npm ci` is skipped under `-L`; running
`npm ci` there follows the link and empties the primary checkout). Do not run `npm ci` and do not let
`web/package-lock.json` change.

**Port 8401 is yours** — wave 36's other package (WP92) runs on 8402. Do not use 8301/8302 (wave 35's)
or 8501.

Then mutate your own work before reporting, and name a mutation the orchestrator will not simply repeat.
For this package the obvious one is deleting the scrim entirely — pick something else: give `.scrim` a
z-index *above* `.drawer`'s (reproducing F74 from the CSS side instead of the JSX side), or move the
`onClick` off the scrim onto the panel so the scrim stops closing the sheet. Confirm it applied (grep for
the mutated text) before reporting the result, and restore it after.

## You own

- `web/src/components/Drawer.tsx`, `web/src/styles/app.css`
- `web/src/components/Drawer.test.tsx`
- `e2e/journeys/09-audit.spec.ts`, `e2e/COVERAGE.md`

## You do not touch

- `web/src/pages/Audit.tsx`, `web/src/components/ConfirmDialog.tsx`, every other `web/**` file,
  `e2e/lib/**`, `e2e/journeys/**` other than `09-audit.spec.ts`, `e2e/playwright.config.ts`,
  `e2e/fixtures/**`, `Makefile`, `.github/workflows/**`, `docs/**`, `CHANGELOG.md`, `internal/**`,
  `deploy/**`, `api/**`, `go.mod`, `go.sum`, `web/package-lock.json`

If you need one of those edited, name the file and the exact lines in your report instead of editing it.

## Report must contain

1. The SHA on the first line.
2. The `Drawer.tsx` diff and your argument for the class-name fix over collapsing `.scrim`/`.dialog-scrim`
   into one class (or the reverse, if you took that side).
3. What `Drawer.test.tsx` asserted before, what it asserts now, and why the new assertion is not
   decoration.
4. The `09-audit.spec.ts` diff — the restored ✕ assertion, the kept scrim assertion, the Escape assertion.
5. The per-project Playwright counts before (`d476720`: 56 + 5) and after, and the full gate outputs read
   in full.
6. The `e2e/COVERAGE.md` diff — if a `web/**` fix changed the matrix, show what moved and why.
7. The mutation you applied, proof it applied, and what died.
8. Your F74 closure text (the `**Status: Closed**, by …` line the register will carry).

If an instruction in this package is wrong, say so and explain why rather than implementing it.
