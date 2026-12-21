# WP49 — `e2e/journeys/`: the command-palette leg G11 has been waiting on since WP12

**Owner:** deep-coder · **Wave:** 16 · **Base:** `main` @ `28c8e22`

## What this is

G11's closeable half, named in the matrix two waves ago and still not done. The register says it in
so many words: *"The palette leg is closeable today (a leg can press ⌘K and assert the palette
opens over the shell — no server behaviour needed) and WP23 did not add it."* WP24 through WP47 did
not add it either.

`web/src/components/CommandPalette.tsx` has 9 component tests and no journey reaches it, which is
why §5 lists it among the five components with no journey. The component test covers rendering;
what it structurally cannot cover is the **keyboard path** — the shortcut binding that lives in the
shell, not in the component — and the navigation side-effect when you pick a result. That is the
leg's whole job.

## You own

- `e2e/journeys/**` — you are the only journeys owner this wave. Add `e2e/journeys/12-palette.spec.ts`
  and touch any existing leg that genuinely needs it.

## You do not touch

**Contested — other live packages own these right now:** `e2e/server.sh`, `e2e/playwright.config.ts`,
`Makefile` (WP50); `web/src/**` and `web/dist/**` (WP51); `docs/**` (WP48).
**Deferred — owned by the orchestrator:** `e2e/fixtures/kube.json`. Quote lines from it, don't edit it.

The `playwright.config.ts` boundary matters: if your leg needs a config change (a new project, a
different `testDir` pattern), **quote the lines you need changed in your report rather than editing
the file.** WP50 owns it this wave.

## Counters you may claim

No shared sequence. Your leg is `12-` because `01…11` exist — confirm that by listing the directory
before you name the file.

## Scope

1. **Add `e2e/journeys/12-palette.spec.ts`.** Open the palette by the shortcut, assert it renders
   over the shell, type a query, assert the result list filters to the matching entries, select one,
   assert the route changed. Every one of those five is something no existing test does.
2. **Say whether the shortcut in the live bundle is the shortcut the docs name.** Read
   `web/src/components/CommandPalette.tsx` (and wherever the keybinding is registered) and compare
   against what the design docs and the component's own test use. If the documented shortcut and the
   implemented one differ, **that is a finding — report it, don't quietly test whichever one happens
   to work.** A leg that tests the implementation while the docs promise something else is a green
   test over an unmet contract.
3. **Report the run honestly.** `make e2e` in your worktree, green, with the built-binary line
   naming your tree and the port you used. Say the port.

## Rules that bind this package

- **`make e2e` resolves Playwright from `web/`** — `cd web && npx playwright test --config
  ../e2e/playwright.config.ts`. Run it that way or not at all.
- **Run on `E2E_PORT=8131`.** The box is shared with WP50 (8133) and WP51 (8132) this wave, and
  `make e2e` refuses a busy port rather than grading a server it did not build. A run that reused
  someone else's server is not a run of your code.
- **Never run `npm ci` in a worktree** — `web/node_modules` is a symlink and `npm ci` follows it,
  emptying the primary checkout's install (`3f54d53`).
- **`workers: 1`, `retries: 0`** are decisions, not defaults (the config header says so). Do not
  change them to make a flake go away; a leg that only passes with retries is a leg you have not
  diagnosed yet.

## Definition of done

`12-palette.spec.ts` exists and passes in a real `make e2e` run on your own port, the shortcut
question in item 2 is answered with a file and a line, and no file outside `e2e/journeys/**` was
edited.
