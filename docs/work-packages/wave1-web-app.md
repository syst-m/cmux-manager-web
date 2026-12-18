# WP5 — web-app: the SPA scaffold and its committed `dist/`

## Goal

Build `web/` — the React SPA that `go:embed` ships inside the `cmxweb` binary. It must be a real,
building app, not a directory of stubs: `npm run build` has to succeed and the resulting `dist/`
has to be committed, because that directory is what the Dockerfile copies and what the CI image job
consumes without a Node toolchain (rule 7).

## You own

Everything under `web/`:

- `web/package.json`, `web/package-lock.json` — **you are this wave's owner of the npm lockfile.**
  No other package may add a dependency; if you need one, add it here and say so in your report.
- `web/vite.config.ts`, `web/tsconfig.json` (+ `web/tsconfig.node.json` if your Vite setup wants it)
- `web/index.html`, `web/embed.go`
- `web/src/App.tsx`, `web/src/main.tsx`, `web/src/routes.ts`
- `web/src/pages/**`, `web/src/components/**`, `web/src/lib/**`, `web/src/state/**`,
  `web/src/api/**`, `web/src/styles/**`
- `web/dist/**` — the committed build output

## You do not touch

- `go.mod` (WP4 owns it this wave). **Your worktree will not have a `go.mod`** — WP4 is writing it
  in a different worktree right now. So `go build ./web/` cannot run in your worktree; verify
  `web/embed.go` with `gofmt -l` and leave the compile check to the post-merge gate. Do not create
  a `go.mod` to work around this — that is exactly the seam collision this wave is structured to avoid.
- `api/**` (WP4), `docs/**` (WP1 + the docs set), `deploy/**` (WP3), and root files —
  `Dockerfile`/`Makefile`/.github/scripts belong to WP2. If the Makefile's `dist-check` or
  `first-paint-check` targets need changing to match your output, put it in FOLLOW-UPS.

## Read first

1. `docs/design.md` — the whole design system. §2 colour (every hex, including the validated
   categorical ramp in §2.4 and the fixed status palette in §2.5), §3 type, §4 space/radius/
   elevation, §5 motion, **§6 Components** (the component set you must provide), §7 the
   `palette-check` gate and the fact that it reads `web/src/styles/tokens.css`.
2. `docs/ux.md` — §3 screen inventory (the pages `src/pages/` mirrors) and §7 responsive rules
   (the three breakpoints and the rule for each).
3. `docs/deployment.md` §2's `web/` lines and **§5.2 The web job and the Dockerfile** — this
   explains the committed-`dist` loop you are the source of.
4. `docs/mockups/mockups.css` — the working implementation of the design tokens. `tokens.css` must
   agree with it; where the two sources differ, `design.md` is the spec and `mockups.css` is the
   evidence. Report any disagreement you find rather than silently picking one.
5. `docs/plan.md` §8 **Q6** — the fixed stack.

## Stack (fixed by plan.md Q6 — not a preference)

React 19.3 + TypeScript + Vite 8, `@visx` + `d3-scale` for charts, `react-router-dom` 7.
**No Tailwind. No CSS-in-JS. No component library.** Hand-written CSS with design tokens, matching
what `pgsql-insights` and `freeidp` both ship. If you are tempted to add MUI, Chakra, or Tailwind,
stop — read Q6 again.

## Deliverables

- **`web/src/styles/tokens.css`** — every token from `design.md` §2–§5 as CSS custom properties,
  with the theme switched via `data-theme` exactly as `mockups.css` does it. This file is what
  `scripts/palette-check.sh` parses, so the format must be plain `--name: #rrggbb;` declarations
  it can extract by regex. Light and dark are the same markup with different token values.
- **`web/src/styles/`** — the rest of the stylesheets, mirroring the class vocabulary in
  `mockups.css` (`.card`, `.dot`/`.dot-running`/`.dot-needs`/…, `.meter`, `.stat`, `.mcard`,
  `.tabs`, `.chip`, `.table`, `.term`, `.drawer`, `.inbox-row`, `.topbar`, `.sidebar`, `.tabbar`).
- **`web/src/components/`** — one file per component in `design.md` §6: StatusDot, StatTile,
  Sparkline, Meter, SegmentedBar, Card, Drawer, Toast, ConfirmDialog, TypeToConfirm,
  CommandPalette, Tabs, Chip, Terminal, LogRow, Fingerprint. Implement them for real against the
  tokens; they are the whole component vocabulary and wave 2's pages are built from them.
- **`web/src/pages/`** — the ux.md §3 inventory: Login, Overview, Machines, MachineDetail, Logs,
  Terminal, ConfigAndKeys, Secrets, Audit, Settings. Each renders from the typed API client with
  loading/empty/error states per ux.md §5 (skeletons not spinners; the three empty states kept
  distinct; per-panel degradation when metrics are unavailable).
- **`web/src/api/`** — a typed client generated or hand-written against `api/openapi.yaml`'s
  shapes (WP4). Where WP4's file isn't visible in your worktree, code against `docs/api.md` §4–§12
  and note it in FOLLOW-UPS.
- **`web/src/state/`** — client state, and the WebSocket client for `/api/v1/ws/live` per
  `docs/data-flow.md` §4.3 (one connection, debounced, with the reconnecting state from ux.md §5).
- **`web/src/routes.ts`** — the route table. **You own it**; wave 2 does not get to have two
  opinions about it.
- **`web/embed.go`** — the exact contract from deployment.md:124: `//go:embed all:dist`, exposing
  `Assets()` and `Index`. Use `all:dist` (not `dist`) so dotfiles aren't dropped, and quote the
  declaration in your report so `internal/api` imports the real names.
- **`web/dist/`** — commit the real `npm run build` output. Do not hand-write it and do not
  generate a placeholder.

## Verification

```sh
cd <worktree>/web
npm install            # report the real tail, including any peer-dependency warnings
npm run build          # must succeed; report the real vite output, not just the exit status
npx tsc --noEmit       # must be clean
ls -la dist/ && du -sh dist/
grep -o 'assets/[^"]*' dist/index.html | head    # dist/index.html must reference the built assets
gofmt -l .            # web/embed.go must be gofmt-clean (no go.mod in your worktree — see above)
```

Report the bundle size honestly. If `npm install` or the build fails, report the failure with its
output — a package that reports "build passes" without pasting the build output has not built.

## Hand forward

The exported names from `web/embed.go` (`Assets()`, `Index`) and the route table contents —
`internal/api`'s server imports `web/` and the SPA's router defines what the server must serve.
Quote both verbatim in your report.
