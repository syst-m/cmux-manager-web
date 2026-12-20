# Test coverage matrix — every UI surface, every layer, every gap named

WP12's answer to "is every UI component that is either user-interactable or presents data actually
tested?", **re-derived row by row by WP23 against the suite as it now stands**. The re-derivation is not
a refresh of WP12's numbers: WP13 and WP14 landed component tests for all 20 components and the shell,
which closes four of WP12's eleven gaps outright, and one row's claim turned out to be false (the
`restarts` cell, below). Every row was re-read against the files rather than copied.

**The counts, measured on this branch:** 39 vitest files / 287 tests (`npx vitest run --reporter=json`,
every file `passed`), 38 Playwright tests across 11 legs (`playwright test --list`, 12.0s warm), plus the
Go suite (`go test ./internal/...`, 84.8% — see §6).

| Layer | Runs | What it can see | What it structurally cannot see |
|---|---|---|---|
| `go test ./internal/...` (`make test`, `make cover`) | Go only | handlers, auth, the kube projections, the DTOs | anything about rendering |
| vitest + jsdom (`cd web && npm test`) — 39 files, 287 tests | `web/src/**/*.test.ts(x)` | component logic, the fetch contract in `api/client.ts`, the DOM the components produce | the built bundle, CSS, asset paths, real fetch, real navigation |
| Playwright (`make e2e`) — `e2e/journeys/*.spec.ts`, 11 legs, 38 tests | a real Chromium on the real `bin/cmxweb` | the embedded bundle, the CSS token system surviving a build, real HTTP against the fixture cluster, cross-checking rendered values against `e2e/fixtures/kube.json` | a state the fixture cluster cannot produce (see the gaps register) |

The matrix's core column is the **bug class only the third layer catches**: a page that renders fine but
shows the wrong number. A component test asserts a component against a fixture the test itself wrote; the
journey asserts the same page against the data the *server* derived from the same file the spec reads.

### Legend for the state columns

| Mark | Meaning |
|---|---|
| `✓` | asserted by the named test |
| `△` | exercised but not the subject of an assertion (rendered by a covering test, or produced by a journey that asserts something else) — always paired with the gap that explains it |
| `—` | gap: not covered, see the numbered entry in the gaps register |
| `n/a` | the surface has no such state (a static shell has no loading state), with the reason inline |

The **Coverage** column answers WP23's question directly for each row: `both` (a component test *and* a
journey), `component only`, `journey only`, or `neither`.

---

## 1. Pages (11 rows)

| Page | Component test | Journey leg | Coverage | default | loading | empty | error | populated |
|---|---|---|---|---|---|---|---|---|
| `web/src/pages/Login.tsx` | `Login.test.tsx` (4) | 01 (5) | **both** | ✓ | n/a — the form has no loading state; the in-flight state is the submit button's disabled gate | ✓ (empty input gates submit) | ✓ (401 → the mapped "Invalid credentials" string, M7) | n/a — a login form renders no data. **G4**: the journey drives `POST /api/v1/login/local`, not the form, because the form is unreachable in a browser in every auth mode but `off` |
| `web/src/pages/Overview.tsx` | `Overview.test.tsx` (2) | 02 (4) | **both** | ✓ | ✓ (`.skel-stat` asserted before the snapshot lands, `Overview.test.tsx:21`) | △ → **G6** (the *inbox's* empty branch is asserted, by 02; the fleet grid's own empty branch is asserted by neither layer, because the fixture cluster always has pods) | ✓ (the error panel on a failing sessions read) | ✓ (four tiles, the inbox, the fleet grid — 02 checks each tile's label, value **and** class against `e2e/lib/fixtures.ts`) |
| `web/src/pages/Machines.tsx` | `Machines.test.tsx` (5) | 03 (5) | **both** | ✓ | △ **G6** (renders `SkelRows`; the component test does not assert it, `Skeleton.test.tsx` does) | ✓ ("No matches" + the query echoed back) | — **G6** (no failing-read case exists in the component test; the journey cannot produce one either — `/sessions` answers 200 in this harness) | ✓ (grid + list; 03 asserts **all eight columns** of every row against the fixture, including the restarts cell and the `title` timestamps — see the note below on what `77cd99d` changed here) |
| `web/src/pages/MachineDetail.tsx` | `MachineDetail.test.tsx` (3) | 04 (one test per fixture machine, 5) | **both** | ✓ | △ **G6** | n/a — the page has no empty state: an unknown id is a 404, not an empty render | ✓ ("keeps the page up when a secondary read fails"; 04 asserts the drift/events panels' 501 text) | ✓ (all six sections per machine, plus the B4 plan/probe replay path) |
| `web/src/pages/Logs.tsx` | `Logs.test.tsx` (3) | 05 (2) | **both** | ✓ | ✓ (05 is the only test in the repo that asserts the *live* skeleton — `.skel-rows[aria-busy="true"]` with 14 rows — because the real server leaves the page in it; the component test renders rows directly, **G3**) | ✓ ("silent container" state for an empty tail) | — **G6**/**G3** (the component test has no error case, and the journey can't reach one: `Logs.tsx:38` bails before the tail request when the container list fails, so the error panel never renders) | ✓ (tail + streamed lines) |
| `web/src/pages/TerminalPage.tsx` | `TerminalPage.test.tsx` (2) | 06 (2, incl. every fixture machine) | **both** | ✓ | △ **G6** | n/a — the page renders a terminal, not a list | ✓ ("keeps the terminal up when the connect read fails") | ✓ (the bar's host/port/known-hosts guidance; 06 additionally loads the **real lazy xterm chunk**, which the component test mocks away — **G7**) |
| `web/src/pages/ConfigAndKeys.tsx` | `ConfigAndKeys.test.tsx` (6) | 07 (3, one per tab) | **both** | ✓ | △ **G6** | △ **G6** (the keys tab's error panel is asserted by 07; the env and file tabs have no empty-state test, and their fixtures are always non-empty) | △ (the keys tab's 501 panel is asserted by 07; the env/file tabs' error branches are untested) | ✓ (env table, mount table, editor, keys list; 07 compares the file table to the endpoint **byte for byte** — names, base64 bodies, sizes) |
| `web/src/pages/Secrets.tsx` | `Secrets.test.tsx` (2) | 08 (3) | **both** | ✓ | △ **G6** | ✓ (empty ledger, asserted by the component test) | △ (the component test covers the success path; 08 covers the failure — the 501 body surfaced as a toast, and the reason persisting after cancel) | ✓ (08 **recomputes** the ledger from every machine's live detail endpoint and asserts it equals the fixture's, then checks each DOM row) |
| `web/src/pages/Audit.tsx` | `Audit.test.tsx` (5) | 09 (2) | **both** | ✓ | ✓ (`.skel-rows` before the read lands, `Audit.test.tsx:29`) | ✓ (empty store, both layers) | ✓ ("names the failure instead of rendering a blank page") | ✓ (rows, expanded before/after, cursor paging; 09 additionally asserts the **query parameters** the filter inputs produce, by recording every response the page makes) |
| `web/src/pages/Settings.tsx` | `Settings.test.tsx` (2) | 10 (3) | **both** | ✓ | n/a — the page renders no skeleton (it imports only `Card` and `EmptyState`) | n/a — same reason | ✓ (the unreachable metrics proxy renders as `DegradedPanel`; 10 takes the code and message from the live `/query` 422) | ✓ (You card, version card, proxy health; 10 checks all four identity fields against `/api/v1/me` and the 40-char commit against `/api/v1/version`) |
| `web/src/pages/Attention.tsx` | `Attention.test.tsx` (3) | **11 (4)** — WP23 closes **G10** | **both** | ✓ | △ **G6** | ✓ (both layers; 11 asserts this page's own string, "Nothing needs you", which is *not* Overview's "Nothing is waiting on you") | ✓ ("reports a failed read instead of rendering an empty inbox") | △ — the `pending.length > 0` table (Attention.tsx:57-95) is unreachable with these fixtures (**G1**), so the row rendering — the `What` copy and the `Open` link — is component-test-only. 11 says so in its docblock instead of screenshotting an inbox it never renders |

**What `77cd99d` changed in the 03 row.** WP12's row claimed the "the `omitempty` restart cell". Through
`5e4d086` `dto.SessionSummary.Restarts` was `json:"restarts,omitempty"`, so a zero-restarts pod served no
field and `Machines.tsx:138` rendered an empty cell — which is why `e2e/lib/fixtures.ts` had a
`restartsCell()` helper instead of a typed `''`. `77cd99d` (WP15's dto suite) dropped the `omitempty`, the
cell became `"0"`, and 03 was the only test in the repo that noticed: it was the one spec reading the
helper, and it went red while the Go suite went green. WP23 re-derived the helper (`String(m.restarts)`)
and the row now says what the DTO says. The lesson is recorded in the matrix because it is the strongest
argument this layer has: a cross-package change with no test in the changed package, caught by a test in
a different one.

## 2. Components (20 rows)

WP12's version of this table had to say "no component has its own test file yet — that is WP13/WP14's
package", and score the vitest column by naming the *page* test that rendered each component. WP13 and
WP14 landed the files, so the column now names each component's own test and its test count, and the
"Rendered by" column is what tells you whether a journey can reach it at all.

| Component (exports) | Own test | Rendered by | Journey legs | Coverage | States and gaps |
|---|---|---|---|---|---|
| `Card.tsx` (`Card`, `CardHead`) | `Card.test.tsx` (6) | Overview, MachineDetail, Settings, Attention, Audit, ConfigAndKeys, Secrets | 02, 04, 07, 08, 09, 10, 11 | **both** | default/populated ✓ (02–11 assert headings and class names). loading/empty/error `n/a` — a card shell has no async state |
| `Chip.tsx` (`Chip`, `ChipTone`) | `Chip.test.tsx` (4) | **no file imports it** | — | **component only** | **G5 (closed)**: four tones (`ok`/`warn`/`serious`/`critical`) plus the tone-less default, all four now asserted by the component test. No page renders a Chip, so no journey ever can — the e2e column is `—` for reachability, not for coverage |
| `CommandPalette.tsx` (`CommandPalette`) | `CommandPalette.test.tsx` (9) | `App.tsx` | — **G11** | **component only** | Its command list is built from `routes.ts`, so a route added there without a palette entry is invisible to the palette's own test. No journey opens it (it needs a keyboard shortcut) — **G11**, closeable now |
| `ConfirmDialog.tsx` (`ConfirmDialog`, `PlanLine`, `PlanState`) | `ConfirmDialog.test.tsx` (10) | MachineDetail, Secrets | 04, 08 | **both** | `PlanState` has three arms — `loading`, `ready`, `failed` — all three asserted by the component test (WP12 could only reach `ready`/`failed` through the page tests). 08 also covers the reason field's 8-char gate and its persistence after cancel |
| `Drawer.tsx` (`Drawer`) | `Drawer.test.tsx` (6) | **no file imports it** | — | **component only** | **G5 (closed)**: `open`/closed and the close affordance, asserted. Unreachable from any route — same class as Chip |
| `EmptyState.tsx` (`EmptyState`, `ErrorPanel`, `DegradedPanel`) | `EmptyState.test.tsx` (7) | every page + `App.tsx` | 02, 03, 05, 07, 08, 09, 10, 11 | **both** | All three exports covered by both layers. The `onRetry` affordance on `ErrorPanel` is `△` — asserted as present, never clicked (a retry would re-issue a request the journeys have no use for) |
| `ErrorBoundary.tsx` (`ErrorBoundary`) | `ErrorBoundary.test.tsx` (8) | `App.tsx` | `△` — every leg renders it as the shell's root, no leg crashes a child | **both** | **G8 (closed)**: the fallback is asserted by its own test (a child that throws, the fallback's text, the reset path). A journey still cannot crash a child without a route that crashes |
| `Fingerprint.tsx` (`Fingerprint`) | `Fingerprint.test.tsx` (6) | MachineDetail, ConfigAndKeys, Secrets | 04, 07, 08 | **both** | The 16-char default (mounted secrets, 04/08) and the 24-char variant (the image digest, 04), the copy glyph, and the `title` carrying the full value. The absent-fingerprint branch is covered by 04 (the fixture images are tag-only, so the DTO has no digest and the page falls back to a dash) |
| `LogRow.tsx` (`LogRow`) | `LogRow.test.tsx` (6) | Logs | `△` **G3** — 05 cannot reach a rendered row, because `/containers` is 501 and the page never fetches a tail | **component only** | The stream-buffer append path exists only in the component test. A journey cannot see one until `/logs` is implemented |
| `MachineCard.tsx` (`MachineCard`) | `MachineCard.test.tsx` (9) | Overview, Machines | 02 (the first card in full, plus every card's name), 03 (the grid) | **both** | default/populated ✓. The card's resource cells are checked against the fixture's `humanQuantity` rendering in 02, which is the projection a stubbed render cannot get wrong |
| `Meter.tsx` (`Meter`, `MeterRow`, `MeterTone`) | `Meter.test.tsx` (8) | MachineDetail | 04 (three meters per machine) | **both** | **G9 (closed at this layer)**: the tone ladder is now walked at its exact boundaries (`ok <70`, `warn <90`, `crit`), plus clamping at both ends and the `tone` override. The app only ever renders the zero-usage side today (`/sessions/{id}/stats` is 501, **G3**), so the live selection stays untested in the app |
| `SegmentedBar.tsx` (`SegmentedBar`) | `SegmentedBar.test.tsx` (7) | **no file imports it** | — | **component only** | **G5 (closed)**: `segs` + the `tall` variant, asserted. Unreachable from any route |
| `Skeleton.tsx` (`SkelRows`, `SkelCards`, `SkelStats`) | `Skeleton.test.tsx` (7) | Overview, MachineDetail, Attention, Audit, ConfigAndKeys, Secrets, Logs, TerminalPage | 05 (`SkelRows`, 14 rows, with `aria-busy`) | **both** | **G6 (closed at this layer)**: all three exports have their own tests, and the `n` prop (row/card counts) is asserted by counting nodes. What remains is per-page wiring — nine pages render a skeleton their own page test does not assert (only Overview and Audit do), documented per row above |
| `Sparkline.tsx` (`Sparkline`, `SparkPoint`) | `Sparkline.test.tsx` (7) | MachineDetail, StatTile | 04 | **both** | **G9 (closed at this layer)**: the path geometry is now asserted — the `hist`/`cur` paths plot the exact values, `curFrac` moves the cut, a flat series pads min/max instead of dividing by zero, and the two-point case draws one stroke each. 04 asserts the SVG exists, not that its path is right, and the live series is empty until `/stats` lands (**G3**) |
| `StatTile.tsx` (`StatTile`, `StatTone`) | `StatTile.test.tsx` (7) | Overview | 02 (all four tiles: label, value, **and** class list) | **both** | The tone comes from the class list 02 asserts (`tone-warning`/`tone-drift` appear only when their count is non-zero), so a tile that changed tone fails. The optional `delta`/`spark` arms are covered only where the fixtures produce them — **G1** makes the "Needs input" tile permanently 0 |
| `StatusDot.tsx` (`StatusDot`, `uiState`, `MachineState`) | `StatusDot.test.tsx` (6) | MachineDetail, Machines, Attention | 02, 03 (every row's label), 04 (the header dot) | **both** | `uiState` has seven outputs; the fixture cluster produces two of them (`running` ×3, `failed` ×1), so 03 asserts 2 of 7. **G1** covers the unreachable `needs`; the other four (`starting`, `paused`, `idle`, `unknown`) need pods in those phases — a wider `e2e/fixtures/kube.json`, not a code change. 11 renders no dot: with an empty inbox the page shows the empty state, not a row per machine |
| `Tabs.tsx` (`Tabs`, `TabDef`) | `Tabs.test.tsx` (5) | ConfigAndKeys | 07 (three tabs, `aria-selected`, and clicking through all three) | **both** | **G9 (closed)**: `Tabs` takes two prop shapes and both are now tested — the **local** one ConfigAndKeys uses, and the **routed** one no page uses (`renders NavLinks and marks the current one`, plus the exact-path case). The routed variant is still rendered by no page, which is a wiring fact, not a coverage one |
| `Terminal.tsx` (`Terminal`) | `Terminal.test.tsx` (13) | TerminalPage (via `lazy()`) | 06 (the real chunk loads and mounts, for every fixture machine) | **both** | **G7 (closed)**: the component test exists and stubs xterm and the socket on purpose — its docblock says the surface under test is the frame protocol around the widget, not the widget (M3's `session`/`container` upgrade URL, the resize frame, the exit-frame reconnect rule, the unmount socket leak, the role gate). The journey loads the real chunk. The websocket itself is 501 (**G3**), so the connected state is untested in both layers |
| `Toasts.tsx` (`Toasts`) | `Toasts.test.tsx` (5) | `App.tsx` | 08 (the reveal failure toast: `.toasts[role=status] .toast-msg` reads `not_implemented`) | **both** | The only leg that produces a toast. The success-toast branch is unexercised in the live app because every write in this harness is a 501 or a dry-run |
| `TypeToConfirm.tsx` (`TypeToConfirm`) | `TypeToConfirm.test.tsx` (7) | ConfigAndKeys | — **G11** | **component only** | The word-match gate is covered by the component test. No journey types a confirmation word: 08's dialog gates on a free-text reason field, which lives in `ConfirmDialog`, not here |

## 3. Shell, routing, state and the API client (7 rows)

WP12 had two rows here. The other five surfaces now have their own tests (WP13/WP14), so the section
covers every file in `web/src` that is not a page or a component — which is what makes the enumeration
complete rather than "the files someone thought to list".

| Surface | Test | Journey legs | Coverage | Notes |
|---|---|---|---|---|
| `web/src/App.tsx` | `App.test.tsx` (9) | every leg (01–11 render through it) | **both** | The shell is exercised by all 38 journey tests — 01 asserts the identity block it renders from `/api/v1/me` and that it survives a reload. **G8 (closed)**: the nav's rendering of `routes.ts`'s entries, the logout path and the `ErrorBoundary` fallback now have their own tests. 11 adds the mobile tab bar assertion at 390px, which is where M8's `slice(0, 4)` bug lived |
| `web/src/routes.ts` (`routes`, `machineRoutes`, `crumbsFor`) | `routes.test.ts` (9) | 01–11 (every navigation is a route), 04 (the detail route), 05/06 (the logs/terminal sub-routes) | **both** | The route table is validated directly by `routes.test.ts` and indirectly by every leg navigating to a real path; the detail/logs/terminal URL builders are asserted verbatim in 03/04/05/06 (`href` checks). `crumbsFor`'s three branches (top-level, detail, sub-route) are tested by name |
| `web/src/lib/format.ts` | `format.test.ts` (28) | 02, 03, 04, 05, 09, 10 (every formatted cell) | **both** | The largest test file in `web/src`. The journeys re-derive the same strings from `e2e/lib/fixtures.ts`, so a formatter that changes fails both layers — which is the intended redundancy, not a duplicate |
| `web/src/state/app.ts` | `app.test.ts` (17) | 02, 03, 04, 08, 11 (every page reads through it) | **both** | Includes `attentionItems()`, the projection **G1** is about: the state it filters on is reachable in the store's own tests and unreachable through the API |
| `web/src/state/live.ts` | `live.test.ts` (14) | `△` — every leg connects, 02 asserts the top bar's status word | **component only** | The reconnect backoff is a timer surface; a journey would have to kill the socket to observe it |
| `web/src/state/store.ts` | `store.test.tsx` (9) | every leg (every page subscribes) | **both** | The subscription primitive |
| `web/src/api/client.ts` | `client.test.ts` (12) + `client.test-d.ts` (9, type-level) | 02–11 (every request the legs make goes through it) | **both** | The type-level file is why the matrix counts 39 files, not 38: `client.test-d.ts` is a `vitest typecheck` file, and it is the only place the DTO shapes are asserted as *types* rather than as values |

---

## 4. Gaps register

Every `—` and `△` above resolves to one of these. WP23's re-derivation adds a **Status** column: four of
WP12's eleven gaps were closed by the WP13/WP14 merges and never marked, one more closed by WP23 itself,
and the rest are now labelled with the thing that actually blocks them — an M3 501 stub, or nothing.

| Gap | What is not covered, and why | Status | Closes when |
|---|---|---|---|
| **G1** | Overview's "Needs input" tile is always 0, and the `needs` StatusDot state is unreachable. `attentionItems()` counts state `needs`, which a pod-backed API never emits — the value exists in the design system's vocabulary but not in `dto.SessionSummary`'s mapping from a pod phase | **open — blocked on M3** | The API gains the state (a session-level status the fixtures can set), or the app derives it from a condition the fixtures can set. Until then the `pending.length > 0` table on `/attention` is unreachable in the live app, and 11 asserts the empty branch and says so |
| **G2** | MachineDetail's Events card always reads "No events in the recent window." — `GET /api/v1/sessions/{id}/events` is the M2 scaffold (501), so the list is empty for every machine, in every run | **open — blocked on M3** | `internal/api/sessions.go` implements the route; 04 then asserts the rendered events against the fixture's event list instead of the empty string |
| **G3** | The Logs and Terminal pages are permanently in their pre-data state in the live app: `/containers`, `/logs`, `/connect`, `/stats`, `/drift` and all three websocket routes are 501. Consequences documented per row above — Logs never issues the tail request, so its error panel cannot render; the terminal mounts xterm but has no stream; every meter shows zero usage | **open — blocked on M3** | Each route is implemented. The journeys already assert the contract (status, `code`, message) so they will start failing the moment a handler changes, which is the point |
| **G4** | The login **form** is unreachable in a browser in every auth mode except `off`: `internal/auth` serves the OIDC redirect for a logged-out browser, so Playwright cannot fill the form. Leg 01 tests the endpoint contract (`POST /api/v1/login/local`, the cookie's attributes, the 401 envelope, the `/login` redirect) and the component test covers the form itself | **open — blocked on the harness, not on M3** | A second harness profile in `auth.mode: off` (the form renders only when there is no auth to redirect through). `e2e/server.sh` currently generates one config with `auth.mode: local`; adding a second profile is a harness change, not a spec change |
| **G5** | Three components are rendered by **no page**: `Chip.tsx`, `Drawer.tsx`, `SegmentedBar.tsx`. No journey can reach them, so the e2e layer can never cover them; and no component test existed | **closed by WP13** (`Chip.test.tsx` 4, `Drawer.test.tsx` 6, `SegmentedBar.test.tsx` 7) | Closed. The residual fact — no page imports them — is recorded per row: the honest follow-up is to wire them into a page or delete them, not to keep testing them |
| **G6** | The **loading** state is asserted by only two of the eleven page tests (`Overview` `.skel-stat`, `Audit` `.skel-rows`) and by one journey leg (05, the only page the live server genuinely leaves in a skeleton) | **closed at the component layer by WP13** (`Skeleton.test.tsx` 7, all three exports); **open as per-page wiring** | The component is now tested directly, which is what WP12 asked for. The remaining half — nine pages render a skeleton their own page test does not assert — is not closeable from the e2e side (the live server answers too fast to hold a page in `loading` except where a 501 parks it there), and would need each page test to assert its own pre-fetch render |
| **G7** | `Terminal.tsx` is `vi.mock`'ed by `TerminalPage.test.tsx`, so the component layer never executes xterm. The journey layer does (06 loads the real lazy chunk) | **closed by WP13** (`Terminal.test.tsx` 13, with its own deliberate xterm/socket stub) | Closed. The stub is documented in the test's docblock as deliberate — the surface under test is the frame protocol, not the widget — so this stays in the register as the division of labour, not as a hole |
| **G8** | `App.tsx` and `routes.ts` have no test file, and neither do the components only `App.tsx` renders (`CommandPalette`, `Toasts`, `ErrorBoundary`) | **closed by WP13** (`App.test.tsx` 9, `routes.test.ts` 9, `CommandPalette.test.tsx` 9, `Toasts.test.tsx` 5, `ErrorBoundary.test.tsx` 8) | Closed — the shell's owner turned out to be WP13, not a separate package |
| **G9** | `Sparkline`'s path geometry, `Meter`'s tone selection from a non-zero used value, and `Tabs`' routed prop variant | **closed at the component layer by WP13** (`Sparkline.test.tsx` 7, `Meter.test.tsx` 8, `Tabs.test.tsx` 5 — all three now asserted, incl. the tone ladder's exact boundaries and the routed `Tabs` flavour) | Closed for the component tests. The live-app halves (a sparkline with points, a meter above zero) stay blocked on **G3**'s 501 `/stats` |
| **G10** | `Attention.tsx` had no journey leg. WP12's ten legs followed the brief's list, which had no Attention leg, so the page was covered only by its component test | **closed by WP23** — `e2e/journeys/11-attention.spec.ts` (4 tests) | Closed. The leg covers the head's count (derived from the endpoint, not typed), the empty inbox, the sidebar badge's absence, and the mobile tab bar at 390px. The row table stays unreachable with these fixtures — see **G1** |
| **G11** | Two interactions no journey performs: opening the **command palette** (a keyboard shortcut) and typing into **TypeToConfirm** in a live dialog | **open — half closeable now** | The palette leg is closeable today (a leg can press ⌘K and assert the palette opens over the shell — no server behaviour needed) and WP23 did not add it. The live TypeToConfirm write is blocked on the writes being 501, the same root cause as **G3** |

---

## 5. Counts

- **38 rows**: 20 components + 11 pages + `App.tsx` + `routes.ts` + `lib/format.ts` + the three
  `state/*.ts` modules + `api/client.ts`. (WP12's version had 33; the five added rows are the files
  WP13 tested that WP12's list did not name.)
- **Coverage, by the three states WP23 asked for**: 33 rows are `both` (a component test and a journey),
  5 are `component only` (`Chip`, `CommandPalette`, `Drawer`, `SegmentedBar`, `LogRow` — four because no
  page renders them, one because `/logs` is 501), **0 are `journey only`, 0 are `neither`**. Every surface
  in `web/src` now has a component test; the five without a journey are the four orphaned components plus
  the palette, and `live.ts`'s timer surface.
- **7 gaps remain open** (G1, G2, G3, G4, G9's live half, G11's palette half, G6's per-page half). Root
  causes, grouped: **4** are M3's unimplemented endpoints (G1, G2, G3, G9's live half), **1** is an
  auth-mode constraint (G4), **2** are test-layer wiring that no longer has an owner (G6's per-page half,
  G11's palette half). **Closed since WP12: G5, G7, G8** (WP13/WP14's merges) and **G10** (WP23).
- **38 journey tests** across 11 legs, **287 vitest tests** across 39 files, plus the Go suite.

---

## 6. The Go side, and the coverage gate

`make cover` gates at 70%. WP12's target documented the gate as applying to `internal/...` but ran
`go test ./...`; WP23 scoped the recipe to what the comment says. Measured on this branch, both ways:

| Scope | Command | Total |
|---|---|---|
| `./internal/...` | `go test ./internal/... -count=1 -coverprofile=dist/coverage.out` | **84.8%** |
| `./...` | `go test ./... -count=1 -coverprofile=dist/coverage.out` | **79.9%** |

Both clear the gate. The per-package spread is why the number is quoted with its scope: `internal/auth`
97.6%, `internal/metrics` 100%, `internal/version` 100%, `internal/logx` 96.4%, `internal/store` 93.4%,
`internal/collector` 89.0%, `internal/lease` 82.4%, `internal/kube` 77.0%, `internal/api` 74.0%,
`internal/api/dto` (no statements — the DTOs are struct tags and field projections covered via
`internal/api`), `cmd/cmxweb` 35.6%, `web` 0.0% (a `//go:embed` declaration with no functions). The two
low numbers are glue, and they are what the `./...` figure is mostly made of — which is the argument for
gating `internal/...` and reporting the rest, rather than gating a number that a `main.go` edit moves.
