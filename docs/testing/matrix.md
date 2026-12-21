# Test coverage matrix — every UI surface, every layer, every gap named

WP12's answer to "is every UI component that is either user-interactable or presents data actually
tested?", **re-derived row by row by WP23 against the suite as it now stands**. The re-derivation is not
a refresh of WP12's numbers: WP13 and WP14 landed component tests for all 20 components and the shell,
which closes four of WP12's eleven gaps outright, and one row's claim turned out to be false (the
`restarts` cell, below). Every row was re-read against the files rather than copied.

**The counts, measured on `bf5adf9` on 2026-12-21:** 38 vitest files / **291** tests (`npm test`, every
file `passed`, `Type Errors  no errors`), **53** Playwright tests across **15** legs
(`npx playwright test --list` → "Total: 53 tests in 15 files"), plus the Go suite
(`make cover` → **82.5%**, gate 70%).

Every figure in that sentence was re-run for this edit rather than copied from the paragraph it
replaces, which is the correction the file's own §1 lesson asks for. The paragraph it replaces carried
**288** vitest tests and **51** Playwright tests across **14** legs, and both were stale on the commit
they sat in: the vitest count moved to 291 when WP62 added the sign-out rows and WP65's openapi change
forced the `client.test.ts` grading rewrite, and the Playwright count moved to 53 across 15 legs when
WP62 added leg 15. The file had already been warned about exactly this by its own history — WP48's
figures were right for `505feaf` and stale on the commit they merged into — and the warning did not
prevent the recurrence, because the paragraph was edited by hand rather than regenerated from the
commands it names. The numbers this paragraph has replaced before (39/287, 38 across 11 legs, 84.8%,
then 38/288 across 14 legs) are the tree of each earlier re-derivation, and four of the gaps in §4's
register had closed underneath them.

**"Measured on this branch" is the phrase that ages fastest, and WP48 is the proof of it.** Its figures
were right for `505feaf`, its own base, and were stale on the commit they merged into: WP51 landed between
the measurement and the merge and moved the suite from 284 tests to 288. That is the same defect WP48
documents in WP23 one remove down — a number carried in from a package instead of re-measured on the
merged tree — so the figures above are re-run against `204ef92` rather than copied from the package, and
§6's coverage is re-run too.

| Layer | Runs | What it can see | What it structurally cannot see |
|---|---|---|---|
| `go test ./internal/...` (`make test`, `make cover`) | Go only | handlers, auth, the kube projections, the DTOs | anything about rendering |
| vitest + jsdom (`cd web && npm test`) — 38 files, 291 tests | `web/src/**/*.test.ts(x)` | component logic, the fetch contract in `api/client.ts`, the DOM the components produce | the built bundle, CSS, asset paths, real fetch, real navigation |
| Playwright (`make e2e`) — `e2e/journeys/*.spec.ts`, 15 legs, 53 tests | a real Chromium on the real `bin/cmxweb` | the embedded bundle, the CSS token system surviving a build, real HTTP against the fixture cluster, cross-checking rendered values against `e2e/fixtures/kube.json` | a state the fixture cluster cannot produce (see the gaps register) |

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
| `web/src/pages/Login.tsx` | `Login.test.tsx` (4) | 01 (5), 14 (4) | **both** | ✓ | n/a — the form has no loading state; the in-flight state is the submit button's disabled gate | ✓ (empty input gates submit) | ✓ (401 → the mapped "Invalid credentials" string, M7) | ✓ — **G4 closed by WP55**: leg 14 fills the form on the off-profile server by absolute URL and the authenticated shell replaces the screen. 01 keeps the local profile's half: the HTTP contract behind the form, the cookie's shape, the 401 envelope |
| `web/src/pages/Overview.tsx` | `Overview.test.tsx` (2) | 02 (4) | **both** | ✓ | ✓ (`.skel-stat` asserted before the snapshot lands, `Overview.test.tsx:21`) | △ → **G6** (the fleet grid's own empty branch is asserted by neither layer, because the fixture cluster always has pods; the *inbox's* empty branch was 02's assertion until WP55's `needs` pod made the inbox render populated — 02 now grades the empty card's **absence**) | ✓ (the error panel on a failing sessions read) | ✓ (four tiles, the inbox — one row, the machine carrying `cmux.io/NeedsInput` — the fleet grid; 02 checks each tile's label, value **and** class against `e2e/lib/fixtures.ts`) |
| `web/src/pages/Machines.tsx` | `Machines.test.tsx` (5) | 03 (5) | **both** | ✓ | △ **G6** (renders `SkelRows`; the component test does not assert it, `Skeleton.test.tsx` does) | ✓ ("No matches" + the query echoed back) | — **G6** (no failing-read case exists in the component test; the journey cannot produce one either — `/sessions` answers 200 in this harness) | ✓ (grid + list; 03 asserts **all eight columns** of every row against the fixture, including the restarts cell and the `title` timestamps — see the note below on what `77cd99d` changed here) |
| `web/src/pages/MachineDetail.tsx` | `MachineDetail.test.tsx` (4) | 04 (one test per fixture machine, 5) | **both** | ✓ | △ **G6** | n/a — the page has no empty state: an unknown id is a 404, not an empty render | ✓ ("keeps the page up when a secondary read fails"; the fourth test pins the metrics names the collector allowlist serves — WP38. The other half moved with the handlers: 04 now grades the drift and events panels against the endpoint's body, the 501 text they carried is gone — **G2**/**G3**) | ✓ (all six sections per machine, plus the B4 plan/probe replay path) |
| `web/src/pages/Logs.tsx` | `Logs.test.tsx` (5) | 05 (2) | **both** | ✓ | ✓ (05 is the only test in the repo that asserts the *live* skeleton — `.skel-rows[aria-busy="true"]` with 14 rows — because the real server leaves the page in it; the component test renders rows directly) | ✓ ("silent container" state for an empty tail) | ✓ (the component test's two error cases — a failed tail read on a page with no content yet, and a §13.2 stream-error frame landing after the tail; the journey grades the other side: both transports answer, so 05 asserts the error panel does **not** render) | ✓ (tail + streamed lines) |
| `web/src/pages/TerminalPage.tsx` | `TerminalPage.test.tsx` (2) | 06 (2, incl. every fixture machine) | **both** | ✓ | △ **G6** | n/a — the page renders a terminal, not a list | ✓ ("keeps the terminal up when the connect read fails") | ✓ (the bar's host/port/known-hosts guidance; 06 additionally loads the **real lazy xterm chunk**, which the component test mocks away — **G7**) |
| `web/src/pages/ConfigAndKeys.tsx` | `ConfigAndKeys.test.tsx` (6) | 07 (3, one per tab) | **both** | ✓ | △ **G6** | △ **G6** (the keys tab's error panel is asserted by 07; the env and file tabs have no empty-state test, and their fixtures are always non-empty) | △ (the keys tab's 501 panel is asserted by 07; the env/file tabs' error branches are untested) | ✓ (env table, mount table, editor, keys list; 07 compares the file table to the endpoint **byte for byte** — names, base64 bodies, sizes) |
| `web/src/pages/Secrets.tsx` | `Secrets.test.tsx` (2) | 08 (3) | **both** | ✓ | △ **G6** | ✓ (empty ledger, asserted by the component test) | △ (the component test covers the success path; 08 covers the failure — the 501 body surfaced as a toast, and the reason persisting after cancel) | ✓ (08 **recomputes** the ledger from every machine's live detail endpoint and asserts it equals the fixture's, then checks each DOM row) |
| `web/src/pages/Audit.tsx` | `Audit.test.tsx` (5) | 09 (2) | **both** | ✓ | ✓ (`.skel-rows` before the read lands, `Audit.test.tsx:33`) | ✓ (empty store, both layers) | ✓ ("names the failure instead of rendering a blank page") | ✓ (rows, the before/after in the side sheet when a row is opened — the `<Drawer>` WP45 put here replaced the expansion row — cursor paging; 09 additionally asserts the **query parameters** the filter inputs produce, by recording every response the page makes) |
| `web/src/pages/Settings.tsx` | `Settings.test.tsx` (2) | 10 (3) | **both** | ✓ | n/a — the page renders no skeleton (it imports only `Card` and `EmptyState`) | n/a — same reason | ✓ (the unreachable metrics proxy renders as `DegradedPanel`; 10 takes the code and message from the live `/query` 422) | ✓ (You card, version card, proxy health; 10 checks all four identity fields against `/api/v1/me` and the 40-char commit against `/api/v1/version`) |
| `web/src/pages/Attention.tsx` | `Attention.test.tsx` (3) | **11 (4)** — WP23 closes **G10** | **both** | ✓ | △ **G6** | ✓ (both layers; the component test asserts this page's own string, "Nothing needs you", which is *not* Overview's "Nothing is waiting on you"; 11 grades the empty card's **absence** — WP55's `needs` pod fills the inbox) | ✓ ("reports a failed read instead of rendering an empty inbox") | ✓ — the `pending.length > 0` table (Attention.tsx:57-95) is live: WP55's condition on cmux-web-1 (**G1** closed) makes 11 assert the row's Machine/State/What/Since cells and the `Open` link against the fixture mirror, and the empty card's absence alongside it |

**What `77cd99d` changed in the 03 row.** WP12's row claimed the "the `omitempty` restart cell". Through
`5e4d086` `dto.SessionSummary.Restarts` was `json:"restarts,omitempty"`, so a zero-restarts pod served no
field and `Machines.tsx:138` rendered an empty cell — which is why `e2e/lib/fixtures.ts` had a
`restartsCell()` helper instead of a typed `''`. `77cd99d` (WP15's dto suite) dropped the `omitempty`, the
cell became `"0"`, and 03 was the only test in the repo that noticed: it was the one spec reading the
helper, and it went red while the Go suite went green. WP23 re-derived the helper (`String(m.restarts)`)
and the row now says what the DTO says. The lesson is recorded in the matrix because it is the strongest
argument this layer has: a cross-package change with no test in the changed package, caught by a test in
a different one.

## 2. Components (19 rows)

WP12's version of this table had to say "no component has its own test file yet — that is WP13/WP14's
package", and score the vitest column by naming the *page* test that rendered each component. WP13 and
WP14 landed the files, so the column now names each component's own test and its test count, and the
"Rendered by" column is what tells you whether a journey can reach it at all. WP48's re-derivation drops
one row: `SegmentedBar.tsx` was never an orphan for long — WP45 deleted it outright, test file and all,
which is the third answer G5's row offered.

| Component (exports) | Own test | Rendered by | Journey legs | Coverage | States and gaps |
|---|---|---|---|---|---|
| `Card.tsx` (`Card`, `CardHead`) | `Card.test.tsx` (6) | Overview, MachineDetail, Settings, Attention, Audit, ConfigAndKeys, Secrets | 02, 04, 07, 08, 09, 10, 11 | **both** | default/populated ✓ (02–11 assert headings and class names). loading/empty/error `n/a` — a card shell has no async state |
| `Chip.tsx` (`Chip`, `ChipTone`) | `Chip.test.tsx` (4) | MachineCard | 02 (the foot chip's text), 03 (the grid cards) | **both** | **G5 (closed by WP13, wired by WP45)**: four tones (`ok`/`warn`/`serious`/`critical`) plus the tone-less default, all asserted by the component test. `MachineCard` imports it, so the reachability question answers itself — 02 asserts the chip's text (`.mcard-foot .chip`, `02-overview.spec.ts:74`) and 03 renders it on every card |
| `CommandPalette.tsx` (`CommandPalette`) | `CommandPalette.test.tsx` (9) | `App.tsx` | 12 (5 tests) | **both** | Its command list is built from `routes.ts`, so a route added there without a palette entry is invisible to the palette's own test. No journey used to open it — **G11 (closed)**: leg 12 presses ⌘K and grades the list against the route table. |
| `ConfirmDialog.tsx` (`ConfirmDialog`, `PlanLine`, `PlanState`) | `ConfirmDialog.test.tsx` (10) | MachineDetail, Secrets | 04, 08, 13 | **both** | `PlanState` has three arms — `loading`, `ready`, `failed` — all three asserted by the component test (WP12 could only reach `ready`/`failed` through the page tests). 08 also covers the reason field's 8-char gate and its persistence after cancel. 13 is the confirmation step's own leg: both call sites live, the reason gate filled and rejected short, the plan's two arms graded against the real endpoints |
| `Drawer.tsx` (`Drawer`) | `Drawer.test.tsx` (6) | Audit | 09 renders the page — but the drawer is unmounted unless a row is open, and 09 never opens one | **component only** | **G5 (closed by WP13, wired by WP45)** into the audit page: `open`/closed and the close affordance asserted, and `Audit.test.tsx` opens a row and grades the before/after in the side sheet. The residual G5 left — wire it into a page or delete it — is resolved; what no leg does yet is open it live, so this is the one orphan the wiring left standing |
| `EmptyState.tsx` (`EmptyState`, `ErrorPanel`, `DegradedPanel`) | `EmptyState.test.tsx` (7) | every page + `App.tsx` | 02, 03, 05, 07, 08, 09, 10, 11 | **both** | All three exports covered by both layers. The `onRetry` affordance on `ErrorPanel` is `△` — asserted as present, never clicked (a retry would re-issue a request the journeys have no use for) |
| `ErrorBoundary.tsx` (`ErrorBoundary`) | `ErrorBoundary.test.tsx` (8) | `App.tsx` | `△` — every leg renders it as the shell's root, no leg crashes a child | **both** | **G8 (closed)**: the fallback is asserted by its own test (a child that throws, the fallback's text, the reset path). A journey still cannot crash a child without a route that crashes |
| `Fingerprint.tsx` (`Fingerprint`) | `Fingerprint.test.tsx` (6) | MachineDetail, ConfigAndKeys, Secrets | 04, 07, 08 | **both** | The 16-char default (mounted secrets, 04/08) and the 24-char variant (the image digest, 04), the copy glyph, and the `title` carrying the full value. The absent-fingerprint branch is covered by 04 (the fixture images are tag-only, so the DTO has no digest and the page falls back to a dash) |
| `LogRow.tsx` (`LogRow`) | `LogRow.test.tsx` (6) | Logs | 05 (the table's rows are the lines `GET …/logs` returned, plus the rows the stream appends) | **both** | The stream-buffer append path is now asserted by both layers: the component test's `end`-frame case, and 05's settle-and-compare — which cannot settle on the tail alone, because the stream appends onto it. The `/containers` 501 that once froze this row is gone (**G3**, closed) |
| `MachineCard.tsx` (`MachineCard`) | `MachineCard.test.tsx` (9) | Overview, Machines | 02 (the first card in full, plus every card's name), 03 (the grid) | **both** | default/populated ✓. The card's resource cells are checked against the fixture's `humanQuantity` rendering in 02, which is the projection a stubbed render cannot get wrong |
| `Meter.tsx` (`Meter`, `MeterRow`, `MeterTone`) | `Meter.test.tsx` (8) | MachineDetail | 04 (three meters per machine) | **both** | **G9 (closed at this layer by WP13, live half closed with G3)**: the tone ladder is walked at its exact boundaries (`ok <70`, `warn <90`, `crit`), plus clamping at both ends and the `tone` override. `/sessions/{id}/stats` no longer 501s (`handleSessionStats`, `internal/api/sessions.go:180`), and 04 asserts each meter's used side against the stats body — the live selection is graded in the app now |
| `Skeleton.tsx` (`SkelRows`, `SkelCards`, `SkelStats`) | `Skeleton.test.tsx` (7) | Overview, MachineDetail, Attention, Audit, ConfigAndKeys, Secrets, Logs, TerminalPage | 05 (`SkelRows`, 14 rows, with `aria-busy`) | **both** | **G6 (closed at this layer)**: all three exports have their own tests, and the `n` prop (row/card counts) is asserted by counting nodes. What remains is per-page wiring — nine pages render a skeleton their own page test does not assert (only Overview and Audit do), documented per row above |
| `Sparkline.tsx` (`Sparkline`, `SparkPoint`) | `Sparkline.test.tsx` (7) | MachineDetail, StatTile | 04 | **both** | **G9 (closed at this layer by WP13, live half closed with G3)**: the path geometry is now asserted — the `hist`/`cur` paths plot the exact values, `curFrac` moves the cut, a flat series pads min/max instead of dividing by zero, and the two-point case draws one stroke each. 04 asserts the SVG exists, not that its path is right; the live series no longer sits behind a 501 (**G3**, closed), though the fixture's usage readings are the collector's answer, not a stub's |
| `StatTile.tsx` (`StatTile`, `StatTone`) | `StatTile.test.tsx` (7) | Overview | 02 (all four tiles: label, value, **and** class list) | **both** | The tone comes from the class list 02 asserts (`tone-warning`/`tone-drift` appear only when their count is non-zero), so a tile that changed tone fails. The optional `delta`/`spark` arms are covered only where the fixtures produce them — the "Needs input" tile has read 1 since WP55 (**G1** closed), so its warning tone is covered in the live app now, not only in the component test |
| `StatusDot.tsx` (`StatusDot`, `uiState`, `MachineState`) | `StatusDot.test.tsx` (6) | MachineDetail, Machines, Attention | 02, 03 (every row's label), 04 (the header dot), 11 (the inbox row's dot) | **both** | `uiState` has seven outputs; the fixture cluster produces three of them (`running` ×2, `failed` ×1, `needs` ×1), so 03 asserts 3 of 7. **G1** (closed by WP55) put the `cmux.io/NeedsInput` condition on cmux-web-1; the other four (`starting`, `paused`, `idle`, `unknown`) need pods in those phases — a wider `e2e/fixtures/kube.json`, not a code change. 11 renders the dot on the inbox row: the populated inbox shows the `Needs input` label next to the waiting machine |
| `Tabs.tsx` (`Tabs`, `TabDef`) | `Tabs.test.tsx` (5) | ConfigAndKeys | 07 (three tabs, `aria-selected`, and clicking through all three) | **both** | **G9 (closed)**: `Tabs` takes two prop shapes and both are now tested — the **local** one ConfigAndKeys uses, and the **routed** one no page uses (`renders NavLinks and marks the current one`, plus the exact-path case). The routed variant is still rendered by no page, which is a wiring fact, not a coverage one |
| `Terminal.tsx` (`Terminal`) | `Terminal.test.tsx` (13) | TerminalPage (via `lazy()`) | 06 (the real chunk loads and mounts, for every fixture machine) | **both** | **G7 (closed)**: the component test exists and stubs xterm and the socket on purpose — its docblock says the surface under test is the frame protocol around the widget, not the widget (M3's `session`/`container` upgrade URL, the resize frame, the exit-frame reconnect rule, the unmount socket leak, the role gate). The journey loads the real chunk. The websocket itself was 501 (**G3**); WP29 gave the §13 protocols real bodies and `stubs_test.go` stopped pinning the three `/ws/*` 501s, so the connected state is reachable in the live app |
| `Toasts.tsx` (`Toasts`) | `Toasts.test.tsx` (5) | `App.tsx` | 08 (the reveal failure toast: `.toasts[role=status] .toast-msg` reads `not_implemented`) | **both** | The only leg that produces a toast. The success-toast branch is unexercised in the live app because every write in this harness is a 501 or a dry-run |
| `TypeToConfirm.tsx` (`TypeToConfirm`) | `TypeToConfirm.test.tsx` (7) | ConfigAndKeys | 07 (the regenerate gate: asserted disabled until the field holds the word), 13 (the twin gate at `ConfirmDialog`: filled, rejected short, then passed) | **both** | The word-match gate is covered by the component test. No journey types a full confirmation word into this control — 07 proves the gate blocks; the filled-and-passed gate lives at `ConfirmDialog`'s twin, which 13 exercises. **G11 (closed)**: both gates are now asserted live |

## 3. Shell, routing, state and the API client (7 rows)

WP12 had two rows here. The other five surfaces now have their own tests (WP13/WP14), so the section
covers every file in `web/src` that is not a page or a component — which is what makes the enumeration
complete rather than "the files someone thought to list".

| Surface | Test | Journey legs | Coverage | Notes |
|---|---|---|---|---|
| `web/src/App.tsx` | `App.test.tsx` (9) | every leg (01–14 render through it) | **both** | The shell is exercised by all 53 journey tests — 01 asserts the identity block it renders from `/api/v1/me` and that it survives a reload. **G8 (closed)**: the nav's rendering of `routes.ts`'s entries, the logout path and the `ErrorBoundary` fallback now have their own tests. 11 adds the mobile tab bar assertion at 390px, which is where M8's `slice(0, 4)` bug lived. 14 (WP55) renders the `anon` branch the same shell boots through: the off profile's login screen — and the reload that does not keep it |
| `web/src/routes.ts` (`routes`, `machineRoutes`, `crumbsFor`) | `routes.test.ts` (9) | 01–14 (every navigation is a route), 04 (the detail route), 05/06 (the logs/terminal sub-routes) | **both** | The route table is validated directly by `routes.test.ts` and indirectly by every leg navigating to a real path; the detail/logs/terminal URL builders are asserted verbatim in 03/04/05/06 (`href` checks). `crumbsFor`'s three branches (top-level, detail, sub-route) are tested by name |
| `web/src/lib/format.ts` | `format.test.ts` (28) | 02, 03, 04, 05, 09, 10, 14 (every formatted cell) | **both** | The largest test file in `web/src`. The journeys re-derive the same strings from `e2e/lib/fixtures.ts`, so a formatter that changes fails both layers — which is the intended redundancy, not a duplicate |
| `web/src/state/app.ts` | `app.test.ts` (17) | 02, 03, 04, 08, 11 (every page reads through it) | **both** | Includes `attentionItems()`, the projection **G1** was about: the state it filters on was reachable in the store's own tests and unreachable through the API until **WP55** put the condition on a fixture pod |
| `web/src/state/live.ts` | `live.test.ts` (14) | `△` — every leg connects, 02 asserts the top bar's status word | **component only** | The reconnect backoff is a timer surface; a journey would have to kill the socket to observe it |
| `web/src/state/store.ts` | `store.test.tsx` (9) | every leg (every page subscribes) | **both** | The subscription primitive |
| `web/src/api/client.ts` | `client.test.ts` (13) + `client.test-d.ts` (9, type-level) | 02–14 (every request the legs make goes through it) | **both** | The type-level file is why the matrix counts 38 files, not 37: `client.test-d.ts` is a `vitest typecheck` file, and it is the only place the DTO shapes are asserted as *types* rather than as values |

---

## 4. Gaps register

Every `—` and `△` above resolves to one of these. WP23's re-derivation adds a **Status** column: four of
WP12's eleven gaps were closed by the WP13/WP14 merges and never marked, one more closed by WP23 itself,
and the rest are now labelled with the thing that actually blocks them — an M3 501 stub, or nothing.
WP48 re-derives the register at `505feaf`, and it reproduces the disease at one remove: **G2** and **G3**
closed with the handler merges their own "closes when" clauses named (`internal/api/sessions.go`
implements the events route; `stubs_test.go` keeps only the two query rows), **G9**'s live half closed
with G3, and **G11** closed by legs 12 and 13 the `wp33-e2e-components` merge had already landed — four
gaps the merges closed and nobody marked. The three that remained have all moved since: **G1** closed by
WP52 (`5f969d1`, merged `204ef92`), **G6**'s per-page half closed by WP51 (`752045d`, merged `d362aa7`),
and **G4**'s named blocker removed by WP50 (`a18528f`, merged `edf5e95`). WP55 closed the two named
residuals in one commit — G1's fixture/mirror/assertion trio, and G4's login-form leg — so the register
now has **no fully-open gap and no named residual**. The one new fact WP55 left on the record is a named
defect in `internal/auth`: under `auth.mode: off` the session cookie the login form mints never
authenticates again — `authenticate()` answers ModeOff with `Anonymous()` *before* the session lookup —
so the off profile's shell survives until the first reload and not one second longer. Leg 14 pins it;
closing it belongs to `internal/auth`'s owner.

| Gap | What is not covered, and why | Status | Closes when |
|---|---|---|---|
| **G1** | Overview's "Needs input" tile is always 0, and the `needs` StatusDot state is unreachable. `attentionItems()` (`web/src/state/app.ts:122`) counts state `needs`, which a pod-backed API never emits. **A projection gap, not a route gap** — `GET /api/v1/sessions` was never the problem, though this row filed it under M3's unimplemented endpoints until WP48 did: the single place the API mints a session's state, `podState()` (`internal/api/sessions.go:983`), returns either `terminating` or the lowercased pod phase, so it cannot spell `needs` | **closed — WP52** (`5f969d1`, merged `204ef92`; cut at `daf237a` on base `192ad63`); **residual closed by WP55** (base `8805b83`) | WP52 closes it contract-first: the state enters `api/openapi.yaml`, `docs/api.md` §4.1 and `internal/api/sessions.go` with its test — the way `drift` entered, as a declared default specified ahead of its signal (`sessions.go:843-845` ships `out.Drift = false` with the same caveat). Until it landed, the `pending.length > 0` table on `/attention` was unreachable in the live app, and 11 asserted the empty branch and said so. `needs` was not reachable *then* by any reading of the fixtures: the namespace published only the five Kubernetes conditions, so no condition in it named input-needed. **The residual — a package, not a question — closed by WP55:**
`e2e/fixtures/kube.json` gained the condition on cmux-web-1, `stateOf()` in `e2e/lib/fixtures.ts` learned
to read it, and `11-attention.spec.ts:44`'s `expect(attentionCount).toBe(0)` became the populated
branch — in one commit, so no run between the two ever read as a regression. The package under-enumerated
the blast radius: the populated inbox also broke 02's inbox test (its empty-card assertion) and 12's
sidebar assertion — the badge renders *inside* the Machines anchor, so the route table's textContent
gained a count no spec knew about — plus G4's leg, all landing in the same commit |
| **G2** | MachineDetail's Events card always read "No events in the recent window." — `GET /api/v1/sessions/{id}/events` was the M2 scaffold (501), so the list was empty for every machine, in every run | **closed — the handler landed with WP28 and was never marked; re-derived by WP48** | Closed. `handleSessionEvents` is `internal/api/sessions.go:125`, and the route is a live entry in `router.go`'s map. The clause this row owed has happened: 04 grades the Events panel against the endpoint's body — one row per event with its reason, count and message, or the empty hint when the window carries none |
| **G3** | The Logs and Terminal pages were permanently in their pre-data state in the live app: `/containers`, `/logs`, `/connect`, `/stats`, `/drift` and all three websocket routes were 501. Consequences documented per row above — Logs never issued the tail request, so its error panel could not render; the terminal mounted xterm but had no stream; every meter showed zero usage | **closed — WP28 (the sessions family), WP29 (the three `/ws/*` protocols), through the M4-merge line; re-derived by WP48** | Closed. `internal/api/stubs_test.go` keeps exactly two rows — `GET /api/v1/query` and `GET /api/v1/query_range` — and neither is an unimplemented route left over from the build: `internal/api/query.go` implements both handlers fully and `cmd/cmxweb/main.go` wires the collector, so the routes are live in production. The 501 those two rows pin is the `deps.Collector == nil` branch on the lean test fixture — the file says so at its head — and `TestQueryRoutes` (`stubs_test.go:509`, assertions at `:541-586`) exercises both with a real collector attached. Watch the phrasing: "the two surviving stub rows" is not "the two routes still stubbed", and the register should not be where that misreading gets repeated. Every route this gap named has a handler, and the split is the one `merged-branches.md` records: **WP28** implemented 18 of the 21 stub rows — `/containers`, `/logs`, `/stats`, `/drift`, `/connect`, the events route and the writes, all of which live in `internal/api/sessions.go` (the bodies of `handleSessionEvents`, `handleSessionStats` and `handleSessionDrift` all landed in `26bdf61`, by line-log) — and **WP29** the three `/ws/*` protocols. The journeys now grade content where they once graded the 501 envelope, which is what the original "closes when" promised |
| **G4** | The login **form** is unreachable in a browser in every auth mode except `off`: `internal/auth` serves the OIDC redirect for a logged-out browser, so Playwright cannot fill the form. Leg 01 tests the endpoint contract (`POST /api/v1/login/local`, the cookie's attributes, the 401 envelope, the `/login` redirect) and the component test covers the form itself | **closed** — the harness landed with WP50 (`a18528f`, merged `edf5e95`), the leg with **WP55** (base `8805b83`) | A second harness profile in `auth.mode: off` (the form renders only when there is no auth to redirect through). `e2e/server.sh` currently generates one config with `auth.mode: local`; adding a second profile is a harness change, not a spec change. That profile now exists: WP50 added an `E2E_AUTH` knob to `e2e/server.sh`, `e2e/lib/topology.ts` carrying both URLs, and a two-entry `webServer` array in `e2e/playwright.config.ts` so a local and an off server come up on one run — which also required `internal/auth` to stop refusing `GroupApp + ModeOff`, the `ValidateFor` check that was the actual reason the profile could not exist. **The leg was what was left:** a spec importing `OFF_BASE_URL`, navigating by absolute URL (relative navigations resolve against the local server via `baseURL`), asserting the form's fields, filling the seeded credential, and confirming the authenticated shell replaces the screen. **WP55 wrote it** as `14-login-form.spec.ts` — a new file rather than an extension of 01, because 01's own header grades the **local** profile's HTTP contract and says the form "is not fillable here"; the off profile is where the form reaches the screen, and the two profiles' legs would only muddy each other's subject. The leg found a defect the package can report but not fix: auth.go's `authenticate()` answers `ModeOff` with `Anonymous()` *before* the session lookup — the WP19 stray-bearer rule generalized one step too far — so the cookie POST /api/v1/login/local mints never authenticates again, `/api/v1/me` 401s even with it, and the shell lives only on the `authed` status the login response set client-side. Leg 14's last test pins the hole: the 401 read back at the wire, and the reload that returns the form. That is the assertion a future fix flips, and the fix is `internal/auth`'s to make |
| **G5** | Three components are rendered by **no page**: `Chip.tsx`, `Drawer.tsx`, `SegmentedBar.tsx`. No journey can reach them, so the e2e layer can never cover them; and no component test existed | **closed by WP13** (`Chip.test.tsx` 4, `Drawer.test.tsx` 6, `SegmentedBar.test.tsx` 7); **wired by WP45** | Closed twice over. The residual fact — no page imports them — got the two answers this row's own text offered: `Chip` is wired into `MachineCard` and `Drawer` into `Audit.tsx` (`web/src/pages/Audit.tsx:15,118`), and `SegmentedBar` was deleted outright, test file and all. No leg opens the drawer live yet, so `Drawer` remains §5's one `component only` row that is not a state module |
| **G6** | The **loading** state is asserted by only two of the eleven page tests (`Overview` `.skel-stat`, `Audit` `.skel-rows`) and by one journey leg (05, the only page the live server genuinely leaves in a skeleton) | **closed at both layers** — component by WP13 (`Skeleton.test.tsx` 7, all three exports), per-page wiring by WP51 (`752045d`, merged `d362aa7`) | The component is now tested directly, which is what WP12 asked for. The remaining half — nine pages render a skeleton their own page test does not assert — is not closeable from the e2e side (the live server answers too fast to hold a page in `loading` except where a 501 parks it there), and would need each page test to assert its own pre-fetch render. It does now, and the selector was the finding: `.skel-rows` alone is wrong for absence assertions, because `FilesTab` and `EventsList` reuse that class as a plain row container — every assertion now targets `.skel-rows[aria-busy="true"]`, and the attribute is what separates a skeleton from a row list. The orchestrator's mutation set `aria-busy="false"` and 9 tests across 7 files failed, which is the proof that the attribute is load-bearing and not the render alone |
| **G7** | `Terminal.tsx` is `vi.mock`'ed by `TerminalPage.test.tsx`, so the component layer never executes xterm. The journey layer does (06 loads the real lazy chunk) | **closed by WP13** (`Terminal.test.tsx` 13, with its own deliberate xterm/socket stub) | Closed. The stub is documented in the test's docblock as deliberate — the surface under test is the frame protocol, not the widget — so this stays in the register as the division of labour, not as a hole |
| **G8** | `App.tsx` and `routes.ts` have no test file, and neither do the components only `App.tsx` renders (`CommandPalette`, `Toasts`, `ErrorBoundary`) | **closed by WP13** (`App.test.tsx` 9, `routes.test.ts` 9, `CommandPalette.test.tsx` 9, `Toasts.test.tsx` 5, `ErrorBoundary.test.tsx` 8) | Closed — the shell's owner turned out to be WP13, not a separate package |
| **G9** | `Sparkline`'s path geometry, `Meter`'s tone selection from a non-zero used value, and `Tabs`' routed prop variant | **closed at the component layer by WP13** (`Sparkline.test.tsx` 7, `Meter.test.tsx` 8, `Tabs.test.tsx` 5 — all three now asserted, incl. the tone ladder's exact boundaries and the routed `Tabs` flavour); **live half closed with G3**, re-derived by WP48 | Closed for the component tests. The live-app half closed with **G3**: `/stats` is no longer 501 (`handleSessionStats`, `internal/api/sessions.go:180`), and 04 asserts each meter's used side against the stats body — a meter above zero is now graded in the live app, which is the half that was left |
| **G10** | `Attention.tsx` had no journey leg. WP12's ten legs followed the brief's list, which had no Attention leg, so the page was covered only by its component test | **closed by WP23** — `e2e/journeys/11-attention.spec.ts` (4 tests) | Closed. The leg covers the head's count (derived from the endpoint, not typed), the inbox, the sidebar badge, and the mobile tab bar at 390px. The row table stayed unreachable with these fixtures until **WP55** put the condition on cmux-web-1; the leg now grades the populated table and the badge that rides with it, the empty branch surviving only as the absence the populated one implies — see **G1** |
| **G11** | Two interactions no journey performed: opening the **command palette** (a keyboard shortcut) and typing into **TypeToConfirm** in a live dialog | **closed** — legs 12 and 13, landed by the `wp33-e2e-components` merge (`e2d0f7c`) and un-staled by `775367d`; re-derived by WP48 | Closed. 12 (5 tests) presses ⌘K and grades the palette against the route table — the part the row said was closeable today. 13 (4 tests) exercises the twin gate at `ConfirmDialog`: filled, rejected short, then passed — and the writes 13 needs no longer 501, so the G3-rooted half unblocked with **G3**. WP49 audits leg 13's coverage this wave; that may amend the detail, not the status |

---

## 5. Counts

- **37 rows**: 19 components + 11 pages + `App.tsx` + `routes.ts` + `lib/format.ts` + the three
  `state/*.ts` modules + `api/client.ts`. (WP12's version had 33; the five rows WP13 added stayed, and
  WP48 drops one: `SegmentedBar.tsx`, deleted outright by WP45.)
- **Coverage, by the three states WP23 asked for**: 35 rows are `both` (a component test and a journey),
  2 are `component only` — `Drawer`, because no leg opens it live yet, and `live.ts`, whose timer
  surface no browser leg needs — **0 are `journey only`, 0 are `neither`**. Every surface in `web/src`
  has a component test, and the two without a journey are the residue, not the rule: the old §5's five
  `component only` rows shrank to one — `Chip`, `Drawer` and `SegmentedBar` answered G5 (two wired into
  pages, one deleted, all by WP45) while `CommandPalette` and `LogRow` found their legs (12, and 05
  once **G3** closed).
- **0 gaps remain fully open and 0 residuals are named** — WP55 closed the two that stood: G1's
  fixture + journey legs, and G4's login-form leg. **Closed since WP12: G5, G7, G8** (WP13/WP14's
  merges, the last wired by WP45), **G10** (WP23), **G6**'s per-page half (WP51), **G1** (WP52,
  residual closed by WP55), **G4** (harness by WP50, leg by WP55), and — re-derived by WP48 at
  `505feaf` — **G2, G3, G9's live half and G11**, four more gaps the merges closed and nobody marked.
- **53 journey tests** across **15 legs**, **291 vitest tests** across 38 files, plus the Go suite at 82.5%.

---

## 6. The Go side, and the coverage gate

`make cover` gates at 70%. WP12's target documented the gate as applying to `internal/...` but ran
`go test ./...`; WP23 scoped the recipe to what the comment says. Measured on this branch, both ways:

| Scope | Command | Total |
|---|---|---|
| `./internal/...` | `go test ./internal/... -count=1 -coverprofile=dist/coverage.out` | **82.4%** |
| `./...` | `go test ./... -count=1 -coverprofile=dist/coverage.out` | **80.4%** |

Both clear the gate. The per-package spread is why the number is quoted with its scope: `internal/auth`
95.2%, `internal/metrics` 100%, `internal/version` 100%, `internal/logx` 96.4%, `internal/store` 93.8%,
`internal/collector` 90.9%, `internal/lease` 82.4%, `internal/api` 80.1%, `internal/kube` 52.9%,
`internal/api/dto` (no statements — the DTOs are struct tags and field projections covered via
`internal/api`), `cmd/cmxweb` 48.6%, `web` 0.0% (a `//go:embed` declaration with no functions). The two
low numbers are glue, and they are what the `./...` figure is mostly made of — which is the argument for
gating `internal/...` and reporting the rest, rather than gating a number that a `main.go` edit moves.
