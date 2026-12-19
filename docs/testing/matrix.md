# Test coverage matrix — every UI surface, every layer, every gap named

WP12's answer to "is every UI component that is either user-interactable or presents data actually
tested?" The claim is only checkable if the artifact listing it is exhaustive and honest about its holes,
so this file has one row per UI surface — all 20 `web/src/components/*`, all 11 `web/src/pages/*`, plus
`App.tsx` and `routes.ts` (33 rows) — and **every cell is either filled or a numbered gap with a
reason**. An empty cell here has to be a decision, never an oversight.

## The three layers this matrix scores

| Layer | Runs | What it can see | What it structurally cannot see |
|---|---|---|---|
| `go test ./...` (`make test`, `make cover`) | Go only | handlers, auth, the kube projections, the DTOs | anything about rendering |
| vitest + jsdom (`cd web && npm run test`) — 13 files, 58 tests | `web/src/**/*.test.ts(x)` | component logic, the fetch contract in `api/client.ts`, the DOM the components produce | the built bundle, CSS, asset paths, real fetch, real navigation |
| Playwright (`make e2e`) — `e2e/journeys/*.spec.ts`, 10 legs, 34 tests | a real Chromium on the real `bin/cmxweb` | the embedded bundle, the CSS token system surviving a build, real HTTP against the fixture cluster, cross-checking rendered values against `e2e/fixtures/kube.json` | a state the fixture cluster cannot produce (see the gaps register) |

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

---

## 1. Pages (11 rows)

| Page | Component test | Journey leg | default | loading | empty | error | populated |
|---|---|---|---|---|---|---|---|
| `web/src/pages/Login.tsx` | `Login.test.tsx` (4 tests) | 01 | ✓ | n/a — the form has no loading state; the in-flight state is the submit button's disabled gate | ✓ (empty input gates submit) | ✓ (401 → the mapped "Invalid credentials" string, M7) | n/a — a login form renders no data. **G4**: the journey drives `POST /api/v1/login/local`, not the form, because the form is unreachable in a browser in every auth mode but `off` |
| `web/src/pages/Overview.tsx` | `Overview.test.tsx` (2) | 02 | ✓ | ✓ (`SkelStats` asserted before the snapshot lands) | △ → **G6** (the *inbox's* empty branch is asserted, by 02; the fleet grid's own empty branch is asserted by neither layer, because the fixture cluster always has pods) | ✓ (the error panel on a failing sessions read) | ✓ (four tiles, the inbox, the fleet grid — 02 checks each tile's label, value **and** class against `e2e/lib/fixtures.ts`) |
| `web/src/pages/Machines.tsx` | `Machines.test.tsx` (5) | 03 | ✓ | — **G6** (renders `Skeleton`; no test asserts it) | ✓ ("No matches" + the query echoed back) | — **G6** (no failing-read case exists in the component test; the journey cannot produce one either — `/sessions` answers 200 in this harness) | ✓ (grid + list; 03 asserts **all eight columns** of every row against the fixture, including the `omitempty` restart cell and the `title` timestamps) |
| `web/src/pages/MachineDetail.tsx` | `MachineDetail.test.tsx` (3) | 04 (one test per fixture machine, 4) | ✓ | — **G6** | n/a — the page has no empty state: an unknown id is a 404, not an empty render | ✓ ("keeps the page up when a secondary read fails"; 04 asserts the drift/events panels' 501 text) | ✓ (all six sections per machine, plus the B4 plan/probe replay path) |
| `web/src/pages/Logs.tsx` | `Logs.test.tsx` (3) | 05 | ✓ | △ **G3** (the component test renders rows directly; 05 is the only test in the repo that asserts the skeleton, because the real server leaves the page in it) | ✓ ("silent container" state for an empty tail) | — **G6**/**G3** (the component test has no error case, and the journey can't reach one: `Logs.tsx:38` bails before the tail request when the container list fails, so the error panel never renders) | ✓ (tail + streamed lines) |
| `web/src/pages/TerminalPage.tsx` | `TerminalPage.test.tsx` (2) | 06 (2 tests, incl. every fixture machine) | ✓ | — **G6** | n/a — the page renders a terminal, not a list | ✓ ("keeps the terminal up when the connect read fails") | ✓ (the bar's host/port/known-hosts guidance; 06 additionally loads the **real lazy xterm chunk**, which the component test mocks away — **G7**) |
| `web/src/pages/ConfigAndKeys.tsx` | `ConfigAndKeys.test.tsx` (6) | 07 (3 tests, one per tab) | ✓ | — **G6** | △ **G6** (the keys tab's error panel is asserted by 07; the env and file tabs have no empty-state test, and their fixtures are always non-empty) | △ (the keys tab's 501 panel is asserted by 07; the env/file tabs' error branches are untested) | ✓ (env table, mount table, editor, keys list; 07 compares the file table to the endpoint **byte for byte** — names, base64 bodies, sizes) |
| `web/src/pages/Secrets.tsx` | `Secrets.test.tsx` (2) | 08 (3 tests) | ✓ | — **G6** | ✓ (empty ledger, asserted by the component test) | △ (the component test covers the success path; 08 covers the failure — the 501 body surfaced as a toast, and the reason persisting after cancel) | ✓ (08 **recomputes** the ledger from every machine's live detail endpoint and asserts it equals the fixture's, then checks each DOM row) |
| `web/src/pages/Audit.tsx` | `Audit.test.tsx` (5) | 09 (2 tests) | ✓ | ✓ | ✓ (empty store, both layers) | ✓ ("names the failure instead of rendering a blank page") | ✓ (rows, expanded before/after, cursor paging; 09 additionally asserts the **query parameters** the filter inputs produce, by recording every response the page makes) |
| `web/src/pages/Settings.tsx` | `Settings.test.tsx` (2) | 10 (3 tests) | ✓ | n/a — the page renders no skeleton (it imports only `Card` and `EmptyState`) | n/a — same reason | ✓ (the unreachable metrics proxy renders as `DegradedPanel`; 10 takes the code and message from the live `/query` 422) | ✓ (You card, version card, proxy health; 10 checks all four identity fields against `/api/v1/me` and the 40-char commit against `/api/v1/version`) |
| `web/src/pages/Attention.tsx` | `Attention.test.tsx` (3) | — **G10** (WP12's ten legs follow the brief's list, which has no Attention leg) | ✓ | — **G6** | ✓ | ✓ ("reports a failed read instead of rendering an empty inbox") | ✓ |

## 2. Components (20 rows)

No component has its own test file yet — that is WP13/WP14's package, and they are forbidden from adding
dependencies (they build on the existing `web/src/test/harness.tsx`). So the "vitest" column names the
**page test that renders the component**, which is what covers it today, and the journey column names the
legs that exercise it. Every row's states column says what those two cover and what nothing covers.

| Component (exports) | Rendered by | Vitest coverage today | Journey legs | States and gaps |
|---|---|---|---|---|
| `Card.tsx` (`Card`, `CardHead`) | Overview, MachineDetail, Settings, Attention, Audit, ConfigAndKeys, Secrets | every page test renders it | 02, 04, 07, 08, 09, 10 | default/populated ✓ (02–10 assert headings and class names). loading/empty/error `n/a` — a card shell has no async state. Its own test: WP13 |
| `Chip.tsx` (`Chip`, `ChipTone`) | **no file imports it** | — **G5** | — **G5** | Four tones (`ok`/`warn`/`serious`/`critical`) plus the tone-less default, none reachable: no page renders a Chip, so no journey can. Only a component test can close this |
| `CommandPalette.tsx` (`CommandPalette`) | `App.tsx` | — **G8** (`App.tsx` has no test) | — **G11** | Needs a keyboard-driven leg (the palette opens on a shortcut, which no current journey presses). Its command list is built from `routes.ts`, so a route added there without a palette entry is invisible today |
| `ConfirmDialog.tsx` (`ConfirmDialog`, `PlanLine`, `PlanState`) | MachineDetail, Secrets | `MachineDetail.test.tsx` (the B4 plan replay), `Secrets.test.tsx` (the reveal dialog) | 04, 08 | `PlanState` has three arms — `loading`, `ready`, `failed`. `ready` and `failed` are covered (MachineDetail's B4 test, and 08's 501); `loading` is `△` — the component test resolves the plan synchronously, so the pending arm is never rendered. 08 also covers the reason field's 8-char gate and its persistence after cancel |
| `Drawer.tsx` (`Drawer`) | **no file imports it** | — **G5** | — **G5** | `open`/closed, and the close affordance. Unreachable from any route — same class as Chip |
| `EmptyState.tsx` (`EmptyState`, `ErrorPanel`, `DegradedPanel`) | every page + `App.tsx` | Overview, Machines, Audit, Attention, Secrets, ConfigAndKeys all assert the empty branch; Overview, MachineDetail, Attention, Audit assert `ErrorPanel`; Settings asserts `DegradedPanel` | 02, 03, 05, 07, 08, 09, 10 | All three exports covered by both layers. The `onRetry` affordance on `ErrorPanel` is `△` — asserted as present, never clicked (a retry would re-issue a request the journeys have no use for) |
| `ErrorBoundary.tsx` (`ErrorBoundary`) | `App.tsx` | — **G8** | `△` — every leg renders it as the shell's root, no leg crashes a child | Needs a test that throws in a child and asserts the fallback. Not reachable by a journey without a route that crashes |
| `Fingerprint.tsx` (`Fingerprint`) | MachineDetail, ConfigAndKeys, Secrets | all three page tests render it | 04, 07, 08 | The 16-char default (mounted secrets, 04/08) and the 24-char variant (the image digest, 04), the copy glyph, and the `title` carrying the full value. The absent-fingerprint branch is covered by 04 (the fixture images are tag-only, so the DTO has no digest and the page falls back to a dash) |
| `LogRow.tsx` (`LogRow`) | Logs | `Logs.test.tsx` (3 tests) | `△` **G3** — 05 cannot reach a rendered row, because `/containers` is 501 and the page never fetches a tail | The stream-buffer append path exists only in the component test. A journey cannot see one until `/logs` is implemented |
| `MachineCard.tsx` (`MachineCard`) | Overview, Machines | `Overview.test.tsx`, `Machines.test.tsx` | 02 (the first card in full, plus every card's name), 03 (the grid) | default/populated ✓. The card's resource cells are checked against the fixture's `humanQuantity` rendering in 02, which is the projection a stubbed render cannot get wrong |
| `Meter.tsx` (`Meter`, `MeterRow`, `MeterTone`) | MachineDetail | `MachineDetail.test.tsx` | 04 (three meters per machine) | Four tones (`ok`/`warn`/`crit`/`accent`) with an auto-tone fallback. The app only ever renders the zero-usage side today (`/sessions/{id}/stats` is 501, **G3**), so the tone the *used* value selects is untested in the live app; the component test covers it via the fixture |
| `SegmentedBar.tsx` (`SegmentedBar`) | **no file imports it** | — **G5** | — **G5** | `segs` + the `tall` variant. Unreachable from any route |
| `Skeleton.tsx` (`SkelRows`, `SkelCards`, `SkelStats`) | Overview, MachineDetail, Attention, Audit, ConfigAndKeys, Secrets, Logs, TerminalPage | `Overview.test.tsx` (`SkelStats`) and `Audit.test.tsx` only | 05 (`SkelRows`, 14 rows, with `aria-busy`) | **G6**: eight renderers, three of them asserted. The `n` prop (row/card counts) is only ever checked where a test counts the nodes |
| `Sparkline.tsx` (`Sparkline`, `SparkPoint`) | MachineDetail, StatTile | `MachineDetail.test.tsx` (the Trend card); `StatTile.test.tsx` does not exist (**G8**) | 04 | The `curFrac`/`width`/`height` props and the empty-points branch are untested; the Trend card's SVG is asserted to exist in 04, not to have the right path |
| `StatTile.tsx` (`StatTile`, `StatTone`) | Overview | `Overview.test.tsx` | 02 (all four tiles: label, value, **and** class list) | The tone comes from the class list 02 asserts (`tone-warning`/`tone-drift` appear only when their count is non-zero), so a tile that changed tone fails. The optional `delta`/`spark` arms are covered only where the fixtures produce them — **G1** makes the "Needs input" tile permanently 0 |
| `StatusDot.tsx` (`StatusDot`, `uiState`, `MachineState`) | MachineDetail, Machines, Attention | `Machines.test.tsx` (the M5 mapping), `MachineDetail.test.tsx`, `Attention.test.tsx` | 02, 03 (every row's label), 04 (the header dot) | `uiState` has seven outputs; the fixture cluster produces two of them (`running` ×3, `failed` ×1), so 03 asserts 2 of 7. **G1** covers the unreachable `needs`; the other four (`starting`, `paused`, `idle`, `unknown`) need pods in those phases — a wider `e2e/fixtures/kube.json`, not a code change |
| `Tabs.tsx` (`Tabs`, `TabDef`) | ConfigAndKeys | `ConfigAndKeys.test.tsx` (6 tests, incl. switching tabs and switching machine) | 07 (three tabs, `aria-selected`, and clicking through all three) | `Tabs` takes two prop shapes — `RoutedProps` and `LocalProps`. ConfigAndKeys uses the **local** one, which both layers cover; the **routed** variant is rendered by no page, so it is untested (a gap of the same family as **G5**) |
| `Terminal.tsx` (`Terminal`) | TerminalPage (via `lazy()`) | — **G7** (`TerminalPage.test.tsx` does `vi.mock('../components/Terminal')`, so the component layer never runs xterm) | 06 (the real chunk loads and mounts, for every fixture machine) | The xterm instance is exercised only by the journey. The websocket it would attach to is 501 (**G3**), so the connected state is untested in both layers |
| `Toasts.tsx` (`Toasts`) | `App.tsx` | — **G8** | 08 (the reveal failure toast: `.toasts[role=status] .toast-msg` reads `not_implemented`) | The only leg that produces a toast. The success-toast branch is unexercised because every write in this harness is a 501 or a dry-run |
| `TypeToConfirm.tsx` (`TypeToConfirm`) | ConfigAndKeys | `ConfigAndKeys.test.tsx` (the B2 env-write arm and the B3 regenerate arm both drive it) | — **G11** | The word-match gate is covered by the component test. No journey types a confirmation word: 08's dialog gates on a free-text reason field, which lives in `ConfirmDialog`, not here |

## 3. Shell and routing (2 rows)

| Surface | Test | Journey legs | Notes |
|---|---|---|---|
| `web/src/App.tsx` | — **G8** (no `App.test.tsx` exists in the 13 vitest files) | every leg (01–10 render through it) | The shell is exercised by all 34 journey tests — 01 asserts the identity block it renders from `/api/v1/me` and that it survives a reload. What nothing tests: the nav's rendering of `routes.ts`'s entries, the logout path, and the `ErrorBoundary` fallback (**G8** groups these) |
| `web/src/routes.ts` (`routes`, `machineRoutes`, `crumbsFor`) | — **G8** | 01–10 (every navigation is a route), 04 (the detail route), 05/06 (the logs/terminal sub-routes) | The route table is validated indirectly by every leg navigating to a real path, and the detail/logs/terminal URL builders are asserted verbatim in 03/04/05/06 (`href` checks). `crumbsFor` has no test at all — its three branches (top-level, detail, sub-route) are each exercised by a leg that never asserts the breadcrumb output |

---

## 4. Gaps register

Every `—` and `△` above resolves to one of these. Each names the cause and what would close it.

| Gap | What is not covered, and why | Closes when |
|---|---|---|
| **G1** | Overview's "Needs input" tile is always 0, and the `needs` StatusDot state is unreachable. `attentionItems()` counts state `needs`, which a pod-backed API never emits — the value exists in the design system's vocabulary but not in `dto.SessionSummary`'s mapping from a pod phase | The API gains the state (WP9/10's Go fixtures can add a pod that projects to it), or the app derives it from a condition the fixtures can set |
| **G2** | MachineDetail's Events card always reads "No events in the recent window." — `GET /api/v1/sessions/{id}/events` is the M2 scaffold (501), so the list is empty for every machine, in every run | `internal/api/sessions.go` implements the route; 04 then asserts the rendered events against the fixture's event list instead of the empty string |
| **G3** | The Logs and Terminal pages are permanently in their pre-data state in the live app: `/containers`, `/logs`, `/connect`, `/stats`, `/drift` and all three websocket routes are 501. Consequences documented per row above — Logs never issues the tail request, so its error panel cannot render; the terminal mounts xterm but has no stream; every meter shows zero usage | Each route is implemented. The journeys already assert the contract (status, `code`, message) so they will start failing the moment a handler changes, which is the point |
| **G4** | The login **form** is unreachable in a browser in every auth mode except `off`: `internal/auth` serves the OIDC redirect for a logged-out browser, so Playwright cannot fill the form. Leg 01 tests the endpoint contract (`POST /api/v1/login/local`, the cookie's attributes, the 401 envelope, the `/login` redirect) and the component test covers the form itself | An `auth.mode: off` deployment, or a mode that renders the form. Until then the form is covered by `Login.test.tsx` only, and 01 documents why |
| **G5** | Three components are rendered by **no page**: `Chip.tsx`, `Drawer.tsx`, `SegmentedBar.tsx`. No journey can reach them, so the e2e layer can never cover them; and no component test exists yet | WP13/WP14's component tests. If they stay unrendered, the honest fix is to delete them, not to test them |
| **G6** | The **loading** state is asserted by only two of the eleven page tests (`Overview`, `Audit`) and by one journey leg (05, which is the only page the live server genuinely leaves in a skeleton). The other nine pages render `Skeleton` without any test asserting it; `Machines` additionally has no failing-read test at all | WP13/WP14 add per-component skeleton tests; a page-level error case for Machines needs a route that can fail in the harness |
| **G7** | `Terminal.tsx` is `vi.mock`'ed by `TerminalPage.test.tsx`, so the component layer never executes xterm. The journey layer does (06 loads the real lazy chunk), which is the strongest argument for the layer: a chunk that fails to build or to load is invisible to vitest | Nothing to close — this is the division of labour, recorded so nobody counts the mock as coverage of the component |
| **G8** | `App.tsx` and `routes.ts` have no test file, and neither do the components only `App.tsx` renders (`CommandPalette`, `Toasts`, `ErrorBoundary`). The 13 vitest files cover `api/client` (2 files) and the 11 pages, and stop at the shell | WP13/WP14 (the brief scopes them to components, so the shell may need its own owner — noted in the report) |
| **G9** | `Sparkline`'s path geometry, `Meter`'s tone selection from a non-zero used value, and `Tabs`' routed prop variant are all untested in the live app: the first two need data the 501 endpoints don't serve, the third is rendered by no page | Endpoints landing (G3) and the component tests (WP13/14) |
| **G10** | `Attention.tsx` has no journey leg. The brief enumerates ten legs and Attention is not among them, so the page is covered only by its component test | A leg 11, if the wave wants one — the page is reachable and its data is fully served, so it would pass |
| **G11** | Two interactions no journey performs: opening the **command palette** (a keyboard shortcut) and typing into **TypeToConfirm** in a live dialog | A keyboard-driven leg, and a leg that completes a write (blocked on the writes being 501 — the same root cause as G3) |

---

## 5. Counts

- **33 rows**: 20 components + 11 pages + `App.tsx` + `routes.ts`.
- **11 gaps** (G1–G11). Root causes, grouped: **5** are the M2 scaffold's unimplemented endpoints (G1, G2, G3, G9's first two, G11's second), **4** are the component-test layer not existing yet (G5, G6, G8, G7-as-division-of-labour), **1** is an auth-mode constraint (G4), **1** is a leg the brief didn't list (G10).
- **34 journey tests** across 10 legs, plus **58 vitest tests** across 13 files, plus the Go suite.
- Every cell in sections 1–3 is filled with a mark, and every `—`/`△` resolves to a numbered gap above.
