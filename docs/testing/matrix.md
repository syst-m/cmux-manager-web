# Test coverage matrix — every UI surface, every layer, every gap named

WP12's answer to "is every UI component that is either user-interactable or presents data actually
tested?", **re-derived row by row by WP23 against the suite as it now stands**, and re-derived again on
`8832d76` — the first re-derivation in four waves, because four waves (M7 through M10) landed between
`bf5adf9` and here and moved every figure *and* five of the claims at once. The earlier re-derivation was not a
refresh of WP12's numbers either: WP13 and WP14 landed component tests for all 20 components and the
shell, which closes four of WP12's eleven gaps outright, and one row's claim turned out to be false
(the `restarts` cell, below). Every row was re-read against the files rather than copied. A **third
re-derivation** followed on `wp-g12-matrix` — the wizard-correctness (`da47efd`) and coverage
(`ed9be75`) merges moved every figure, both open gaps, and the rows that quoted them, again in the
direction of understatement.

**What moved on `wp-image-defaults` (2026-12-28, F110 closed the second time).** The wizard's image
field is no longer "required, no default" — it pre-fills the template's pinned newest registry tag
(`cmux:v1.0.2`, `orca:v1.0.0`, mirrored from `internal/kube/machine.go`'s `defaultMachineImages`),
follows the runtime toggle while it still holds that default, and a deliberate clear travels as a
blank the server defaults. `CreateMachine.test.tsx` holds at 11 tests: F110's old blank-image gate
test was replaced by the pre-fill/toggle/stays-typed/blank-body test, and the submit leg now grades
the pre-filled body with the registry references spelled out as literals. The Go side gained
`TestApplyMachineDefaultsTheImageToTheTemplateNewest` (the applied object on the fake cluster, both
templates, literals pinned) and `TestProvisionCreateRequiresAnImage` became
`TestProvisionCreateDefaultsTheBlankImage`; `openapi.yaml` declares `image` optional and
`types.ts`'s `MachineCreateRequest.image` is optional to match. Counts re-measured on this branch:
40 vitest files / **340** tests (the previous entry's 339 was already stale at this branch's base —
`e45eb7c` moved it), Playwright unchanged at the pending `make e2e` run's count.
**wp-users-rbac's delta (measured 2026-12-29, this branch):** 41 vitest files / **349** tests
(`npx vitest run` — the new file is `Users.test.tsx`, 6 tests; `MachineDetail.test.tsx` grew 7 → 10
for the owner stamp, the reachability derivation and its member guard), **88** Playwright tests
across **24** legs (`E2E_PORT=… make e2e` → "88 passed"; by project, 73 `[chromium]`, 7
`[chromium-tenancy]`, 5 `[chromium-oidc]`) — the delta is the three new legs, **22-users-admin**
(3), **23-machine-owner-reachability** (3) and **24-users-negative** (3). What they cover that no
earlier leg did: the role write driven to the store (`GET /users` read-back), a namespace grant
driven to the grantee's own next `/api/v1/me`, a token driven to bearer-200-then-401 across its
revoke, the reachability derivation moving with its input (grant `ade-sandbox`, the row appears),
the `cmux.io/owner` stamp's null → reassigned → cluster-observed round trip, and the two negatives
— 403 on the user list for member and read-only, 404-not-403 on the owner route outside the grant
set. The surface itself is a **section of Settings** (`UsersAdmin`, `web/src/pages/Users.tsx`),
mounted only for an admin and outside `.detail-grid` — 10-settings pins the grid's three card
headings and 12-command-palette pins the palette to the route table, and neither journey was in
this branch's ownership, so the route table did not grow; `COVERAGE.md` counts the section as
**driven** (48 components, 31 gaps after this branch). The Go side carries the new pair
(`GET/PUT /api/v1/sessions/{id}/owner`, index rows 50–51) with `internal/api/owners_test.go`
(4 tests) behind it.

**The counts, re-measured on the `wp-terminal-tabs` merge of `282ffe2` on 2026-12-29:** 41 vitest
files / **357** tests (`npx vitest run` — 41 files passed, no type errors), **92** Playwright tests
across **27** legs (`npx playwright test --list` → "Total: 92 tests in 27 files"; by project, 80
`[chromium]`, 7 `[chromium-tenancy]`, 5 `[chromium-oidc]`) — the delta over wp-users-rbac's own
measurement (349/88) is legs **25-terminal-tabs** (2 tests, WS1's tabs-per-machine leg) and
**26-session-patch-lands** (2 tests, the fake kube's PATCH now merges both shapes the app's
patcher sends and each is read back from the stored object), plus the tests the wp-users-rbac
merge's own files gained since its measurement was taken. The previous measurement — on `wp-login-reach` on 2026-12-28: 40 vitest files / **339**
tests, **76** Playwright tests across **21** legs (`make e2e` → "76 passed"; by project, 64
`[chromium]`, 7 `[chromium-tenancy]`, 5 `[chromium-oidc]`). The one before that — on
`wp-g12-matrix`, 2026-12-26: 40 vitest files / **339**
tests (`npx vitest run`, every file `passed`, `Type Errors  no errors`), **72** Playwright tests
across **20** legs (`npx playwright test --list` → "Total: 72 tests in 20 files"; by project, 60
`[chromium]`, 7 `[chromium-tenancy]`, 5 `[chromium-oidc]`), plus the Go suite (`make cover` →
**79.6%**, gate 70%). The one before that — 337 tests, 70 Playwright tests across 19 legs,
79.4% — was right for `8832d76`, its own base, and is the previous entry in the same aging curve.

**What moved since `8832d76`.** Two merges landed underneath the last re-derivation.
**`da47efd`** (wizard-correctness) closed **F109** and **F110**: the `{id}` spine now resolves a
StatefulSet's name to the pod its set owns (`statefulSetPod`, beside `ownerStatefulSet`), the image
is required with the promise made honest, and leg 18 was strengthened to grade the landing **page** —
the heading is the pod the set materialised and no `.error-panel` is on screen — instead of grading
the URL it navigated to. **`ed9be75`** (coverage) closed **F113** — `coverage.py`'s `ROUTE_PAGES` map
stops misrouting `/machines/new`, so `COVERAGE.md` now grades the wizard `both` rather than
`vitest-only` — and **F114**: `carol`/`read-only` joined the fixture's auth Secret and
`20-terminal-readonly.spec.ts` (2 tests) reached the read-only gate in a browser for the first time.
This branch closed **G12**'s in-flight half with the unit test the register itself named. The
vitest count went 337 → 339, all of it inside `CreateMachine.test.tsx` (9 → 11: F110's blank-image
test plus this branch's in-flight gate test); the Playwright count went 70 → 72 across 19 → 20 legs,
all of it leg 20. **Four claims the merges falsified, corrected where they sit**: the `MachineDetail`
row's "not reached by 18", the `CreateMachine` row's "the landing is always an ErrorPanel", §2's
"COVERAGE.md under-reports the wizard" paragraph, and **G12**/**G13**'s open statuses — plus §6's
F111/F112 "(Open)", which `3f3fb7a` closed in the merge underneath this file's own re-derivation.
None of the four was wrong when written; each is a figure with a commit attached, aging at the speed
the repo moves — the disease §0 has now documented catching four times.

**What moved since the `bf5adf9` paragraph.** The vitest count went 291 → 337 across 38 → 40 files. The
two new files are M9's wizard (`CreateMachine.test.tsx`, 9) and M8's grant panel
(`NamespaceGrantPanel.test.tsx`, 8); the growth inside the existing files is overwhelmingly M10's
terminal work — `Terminal.test.tsx` 13 → 24, `TerminalPage.test.tsx` 2 → 8, `Machines.test.tsx` 5 → 11,
`MachineDetail.test.tsx` 4 → 7 — with the WP107 review's eleven findings (F98–F108) landing a test each.
The Playwright count went 53 → 70 across 15 → 19 legs: `16-oidc-login` (5, the `chromium-oidc`
project), `17-tenancy` (7, `chromium-tenancy`), `18-provisioning` (1) and `19-terminal-persistence` (1).
Legs 18 and 19 arrived with two new *surface areas* rather than two new leg numbers, which is why §1
gained a row (`CreateMachine.tsx`) and §2 gained one (`NamespaceGrantPanel.tsx`) instead of only having
leg numbers appended to the rows that already existed.

**Five false claims this pass found, which is what a re-derivation is for.** Each was a sentence in this
file that a file on the tree now contradicts.

1. **The `Drawer` row and G5's residual both said no leg opens the drawer live.**
   `09-audit.spec.ts`'s third test — *"opening a row opens the audit drawer, and each close path closes
   it"*, landed by WP90 (`ec0c47e`) — does exactly that: it pins the card-head title, grades the
   `EntryDetail` `.del`/`.add` body inside the sheet, and closes it by the scrim, the ✕ and Escape.
   `Drawer` is no longer §5's `component only` row, and G5's residual is closed.
2. **G6's per-page half said nine pages render a skeleton their own page test does not assert.** All
   nine assert it now — `.skel-rows[aria-busy="true"]` present then absent, with `Machines` on
   `.skel-card`, `ConfigAndKeys` three times across its tabs, and `TerminalPage` on the lazy chunk's
   Suspense fallback.
3. **The same sentence in G6 said *every* assertion targets the `aria-busy` selector.**
   `Audit.test.tsx:33` still reads bare `.skel-rows`. It asserts presence, so it is not the absence bug
   G6 named, but the sentence overreaches and is corrected here rather than left to be believed.
4. **The `TypeToConfirm` row said it is rendered by `ConfigAndKeys` alone.** It has four call sites in
   three files — ConfigAndKeys twice (the file editor, the host-key regenerate), `Machines.tsx:161`'s
   tear-down, and `NamespaceGrantPanel.tsx:156`'s revoke.
5. **The same row said no journey types a full confirmation word into the control.** Four journeys do:
   07 fills the file's own name and `regenerate`, 17 the exact namespace, 18 the pod's name — each
   asserting the button lifts only on the exact word.

Two more claims are stale rather than false, and are corrected where they sit: §5's *"0 gaps remain fully
open"* (two are open now — see **G12** and **G13**), and §6's *"the two low numbers are glue"* (the
lowest real number is `internal/store` at 52.0%, and it is not glue).

Every figure above was re-run for this edit rather than copied from the paragraph it replaces, which is
the correction the file's own §1 lesson asks for. **The paragraph it replaces was not wrong when it was
written** — 38 files / 291 tests and 53 tests across 15 legs were both correct on `bf5adf9`, its own
base. It went stale the way WP48's did: five waves merged underneath it, and a figure with a commit
attached ages at the speed the repo moves. That is the second time the file has documented this disease
and caught it twice, which is the argument for re-deriving on a schedule rather than trusting the
paragraph. The numbers this paragraph has replaced before (39/287, 38 across 11 legs, 84.8%, then
38/288 across 14 legs, then 38/291 across 15 legs) are the tree of each earlier re-derivation, and in
each case gaps in §4's register had closed underneath them — four of them the first time, and this pass
finds two more (below).

**"Measured on this branch" is the phrase that ages fastest, and WP48 is the proof of it.** Its figures
were right for `505feaf`, its own base, and were stale on the commit they merged into: WP51 landed between
the measurement and the merge and moved the suite from 284 tests to 288. That is the same defect WP48
documents in WP23 one remove down — a number carried in from a package instead of re-measured on the
merged tree — so the figures above are re-run against `8832d76`, the tree this document ships on, rather
than copied from the `bf5adf9` paragraph, and §6's coverage is re-run too. Note what the paragraph above
does *not* claim: it does not claim these figures hold on whatever commit merges this one.

| Layer | Runs | What it can see | What it structurally cannot see |
|---|---|---|---|
| `go test ./internal/...` (`make test`, `make cover`) | Go only | handlers, auth, the kube projections, the DTOs | anything about rendering |
| vitest + jsdom (`cd web && npm test`) — 40 files, 339 tests | `web/src/**/*.test.ts(x)` | component logic, the fetch contract in `api/client.ts`, the DOM the components produce | the built bundle, CSS, asset paths, real fetch, real navigation |
| Playwright (`make e2e`) — `e2e/journeys/*.spec.ts`, 21 legs, 76 tests, across three browser projects | a real Chromium on the real `bin/cmxweb` | the embedded bundle, the CSS token system surviving a build, real HTTP against the fixture cluster, cross-checking rendered values against `e2e/fixtures/kube.json` | a state the fixture cluster cannot produce (see the gaps register) |

The matrix's core column is the **bug class only the third layer catches**: a page that renders fine but
shows the wrong number. A component test asserts a component against a fixture the test itself wrote; the
journey asserts the same page against the data the *server* derived from the same file the spec reads.

**The 21 legs are not one project, and the split is about TLS, not about auth.**
`e2e/playwright.config.ts` declares three projects. **`[chromium]`** — 64 tests over 19 files — is
everything except 16 and 17, which it `testIgnore`s. **`[chromium-oidc]`** — 5 tests, `16-oidc-login.spec.ts`
alone — carries its own `baseURL` (`OIDC_BASE_URL`) and `ignoreHTTPSErrors`, because mid-flow the
browser stops on the issuer's pages and the issuer's certificate is signed by the freeidp CA the
Chromium profile does not trust; `ignoreHTTPSErrors` is a *context* setting, so the file that visits
the issuer carries it and the nineteen that do not keep their TLS honestly. **`[chromium-tenancy]`** —
7 tests, `17-tenancy.spec.ts` alone — is the same trick for the same reason at lower cost: same engine,
same device, the top-level `baseURL` (the local server, which is 17's subject), plus `ignoreHTTPSErrors`
and `trace: 'off'`, because 17's seventh test walks the authorization-code flow and so visits the issuer.
The consequence for this matrix is that a leg number does not identify an environment: 76 tests across 21
files are not 76 tests against one server, and 16's five tests never load the app under the origin the
other legs use.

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

## 1. Pages (12 rows)

Twelve, not eleven: `web/src/pages/` carries twelve `*.tsx` files
(`ls web/src/pages/*.tsx | grep -v '\.test\.' | wc -l` → `12`), and the eleventh row this table had was
missing one. `CreateMachine.tsx` — M9's provisioning wizard, the page `/machines/new` renders — had no
row at all: no component test named, no leg named, no states graded, despite shipping with a 9-test
component file and a journey leg. It is the row below, added rather than retro-fitted, and its five
state cells are graded from the file and its test rather than assumed to be covered.

| Page | Component test | Journey leg | Coverage | default | loading | empty | error | populated |
|---|---|---|---|---|---|---|---|---|
| `web/src/pages/Login.tsx` | `Login.test.tsx` (4) | 01 (5), 14 (4), 15 (1 of 2), 21 (4) | **both** | ✓ | n/a — the form has no loading state; the in-flight state is the submit button's disabled gate, and `Login.test.tsx:36` asserts the skeleton is *absent* rather than leaving the absence unclaimed | ✓ (empty input gates submit) | ✓ (401 → the mapped "Invalid credentials" string, M7) | ✓ — **G4 reopened and closed for real by `wp-login-reach`**: leg 14 fills the form on the *off*-profile server, which never exercised the deployed configuration; leg **21** fills it on the **auth-on** local profile (gate on, local enabled, OIDC configured — the deployed shape) after the gate's content negotiation landed (`internal/api/spa.go`'s `spaGate`). 01 keeps the HTTP contract half and grades the negotiation pair: HTML navigation → shell, JSON caller → 401 envelope. 15 is the reach *from* the shell: sign out and `.login-card` is visible again (`15-logout.spec.ts:68`) |
| `web/src/pages/Overview.tsx` | `Overview.test.tsx` (2) | 02 (4) | **both** | ✓ | ✓ (`.skel-stat` asserted before the snapshot lands, `Overview.test.tsx:21`) | △ → **G6** (the fleet grid's own empty branch is asserted by neither layer, because the fixture cluster always has pods; the *inbox's* empty branch was 02's assertion until WP55's `needs` pod made the inbox render populated — 02 now grades the empty card's **absence**) | ✓ (the error panel on a failing sessions read) | ✓ (four tiles, the inbox — one row, the machine carrying `cmux.io/NeedsInput` — the fleet grid; 02 checks each tile's label, value **and** class against `e2e/lib/fixtures.ts`) |
| `web/src/pages/Machines.tsx` | `Machines.test.tsx` (11) | 03 (5), 18 (1) | **both** | ✓ | ✓ — **G6 closed**: `Machines.test.tsx:25` "skeletons while the store loads, then the fleet grid" asserts `.skel-card` present then absent. (This cell used to read `△ **G6**` with the note that the component test did not assert it; that is no longer true — see G6.) | ✓ ("No matches" + the query echoed back) | — **G6** (no failing-read case exists in the component test; the journey cannot produce one either — `/sessions` answers 200 in this harness) | ✓ (grid + list; 03 asserts **all eight columns** of every row against the fixture, including the restarts cell and the `title` timestamps — see the note below on what `77cd99d` changed here). 18 adds the page's M9 half: the created machine appears in the filtered grid as the pod `<sts>-0`, and the §4.7 tear-down — `.teardown-trigger` → `.teardown-panel` → `TypeToConfirm` → the 428 replay — empties it, with the pod 404ing at the API afterwards |
| `web/src/pages/MachineDetail.tsx` | `MachineDetail.test.tsx` (7) | 04 (5 — four fixture machines × one test each, plus the fixture-set pin), 18 (the wizard's landing renders here — see the `CreateMachine` row) | **both** | ✓ | ✓ — **G6 closed**: `MachineDetail.test.tsx:31` "skeletons while the detail read is pending, then renders the page", `.skel-rows[aria-busy="true"]` present then absent | n/a — the page has no empty state: an unknown id is a 404, not an empty render | ✓ ("keeps the page up when a secondary read fails"; the metrics test pins the names the collector allowlist serves — WP38. The other half moved with the handlers: 04 now grades the drift and events panels against the endpoint's body, the 501 text they carried is gone — **G2**/**G3**) | ✓ (all six sections per machine, plus the B4 plan/probe replay path and M10's two pause/resume dialogs — the tmux warning rides the pause and not the resume, because the guard is `replicas === 0`). **Reached by 18 now, and grading the page rather than the URL — this cell's old claim ("not reached by 18 … the page 404s … leg 18 grades its success by the URL it navigated to") is false on this tree.** F109 (closed by `da47efd`) taught the `{id}` spine to resolve the StatefulSet's name to the pod its set owns, so the wizard's landing renders: leg 18 asserts the detail heading is `cmux-wp108-1-0` and that no `.error-panel` is on screen, and reads the endpoint both ways to show the two spellings are one machine. See **G12** |
| `web/src/pages/Logs.tsx` | `Logs.test.tsx` (5) | 05 (2) | **both** | ✓ | ✓ (05 is the only test in the repo that asserts the *live* skeleton — `.skel-rows[aria-busy="true"]` with 14 rows — because the real server leaves the page in it; the component test renders rows directly) | ✓ ("silent container" state for an empty tail) | ✓ (the component test's two error cases — a failed tail read on a page with no content yet, and a §13.2 stream-error frame landing after the tail; the journey grades the other side: both transports answer, so 05 asserts the error panel does **not** render) | ✓ (tail + streamed lines) |
| `web/src/pages/TerminalPage.tsx` | `TerminalPage.test.tsx` (14) | 06 (2 — one loads the lazy chunk and reads the bar, one walks every fixture machine), 19 (1), **25** (2 — two tabs are two terminals, and a foreign tab id does not attach) | **both** | ✓ | ✓ — **G6 closed**: `TerminalPage.test.tsx:103` asserts the skeleton is the lazy chunk's Suspense fallback, present while the module resolves and gone after | n/a — the page renders a terminal, not a list | ✓ ("keeps the terminal up when the connect read fails") | ✓ (the bar's host/port/known-hosts guidance; 06 additionally loads the **real lazy xterm chunk**, which the component test mocks away — **G7**). 19 is M10's headline and the only layer that could carry F97: a typed marker survives a reload **under the same pid**, read off the exec frame on the wire rather than the buffer, on a reload that opened exactly one exec socket whose URL carried `resume=<pid>`. The page *heals* a rejected token — its 4402 handling drops it and re-dials bare, and the hub's key-join rejoins the same session — so a presence assertion would have passed against the bug; 19 grades the protocol instead. **25 (WS1) extends the row to tabs**: the persisted state is the per-tab {tab, pid} array, a reload re-opens every tab under its own label and pid (equality, not presence), and closing one DELETEs its row and leaves the other running — the persistence claim 19 makes for one terminal, now made for N |
| `web/src/pages/ConfigAndKeys.tsx` | `ConfigAndKeys.test.tsx` (6) | 07 (5 — one per tab, the tablist's own selection, and the confirm-word guard) | **both** | ✓ | ✓ — **G6 closed**: all three tabs assert their own skeleton, `ConfigAndKeys.test.tsx:46` (env), `:105` (files) and `:141` (keys), each `.skel-rows[aria-busy="true"]` present then absent | △ **G6** (the keys tab's error panel is asserted by 07; the env and file tabs have no empty-state test, and their fixtures are always non-empty) | △ (the keys tab's 501 panel is asserted by 07; the env/file tabs' error branches are untested) | ✓ (env table, mount table, editor, keys list; 07 compares the file table to the endpoint **byte for byte** — names, base64 bodies, sizes). 07's two later tests are WP90's: the tablist leg pins `.tabs`'s role and the moving `aria-selected`, and the guard leg drives both `TypeToConfirm` instances — the file editor's and the host-key regenerate — lifting Save/Regenerate only when both the word and the draft hold |
| `web/src/pages/CreateMachine.tsx` | `CreateMachine.test.tsx` (11) | 18 (1) | **both** | ✓ (`CreateMachine.test.tsx:51` — the eight field ids v2 3.1 names, the cmux/orca toggle, and the seeds: namespace from the grant set, owner from the username, the four `TEMPLATE_DEFAULTS` read-only) | ✓ — **G12's in-flight half closed on this branch**: `CreateMachine.test.tsx:241` wraps the fetch stub to hold the POST's answer on a gate and grades the button *while the write is pending* — `disabled` held true, the label is the `Provisioning…` string the component renders, and a click on the dead button leaves the ledger at one POST (a browser drops both user paths to a second submit — the click, and Enter's implicit submission, which skips a disabled default button). Mutation-tested both ways: `disabled={busy}` → `false` fails the gate assertion *and* the count (jsdom's click double-fires an enabled button); the label string fails the label assertion. The cleared form is still asserted at `:301` (a rejected create re-enables the button). No journey can do this — the fixture answers the create synchronously | ✓ (a nameless submit posts nothing and says "needs a name"; the DNS-label and reserved-name gates are the same gate with a message — F103, F105. F110's old blank-image gate is **gone, correctly**: the image field pre-fills the template's pinned default and a deliberate clear is a meaningful blank the server defaults — the replacement arm grades the pre-fill, the toggle-follow while the field holds the default, the typed-value-stays rule, and the blank body, with the registry references spelled out as literals so a silent `DEFAULT_IMAGES` edit fails) | ✓ (six arms, the strongest error column in this table: the three client-side `validation_failed` gates above, a server 403 read as its own sentence beside its code rather than the bare word `forbidden` — F103, a 409 that links the machine that already exists, and a 422 that leaves the form the form so the user can fix it) | ✓ — the *request* is fully graded (`:114`: the POST's URL, its four-field body, its `Idempotency-Key`, and the navigation to the detail route as a real route change with `MachineDetail` mounted alongside), and **so is the landing — this cell's old claim ("the landing is always an ErrorPanel, and leg 18 grades the leg by the URL it navigated to") is false on this tree**. F109 (closed by `da47efd`) made the `{id}` spine resolve the StatefulSet's name to the pod its set owns, so the wizard's success path lands on a rendered machine, and leg 18 grades the **page**: the detail heading is the pod `cmux-wp108-1-0` and no `.error-panel` is on screen — its header says a spec that graded the URL "would grade the navigation and not the render", which is exactly how the ErrorPanel went unnoticed. The component-side navigation is still to the set's name (`CreateMachine.tsx:147`); the spine is what makes it land |
| `web/src/pages/Secrets.tsx` | `Secrets.test.tsx` (3) | 08 (3) | **both** | ✓ | ✓ — **G6 closed**: `Secrets.test.tsx:27` "skeletons while the ledger builds, then the rows" | ✓ (empty ledger, asserted by the component test) | △ (the component test covers the success path; 08 covers the failure — the 501 body surfaced as a toast, and the reason persisting after cancel) | ✓ (08 **recomputes** the ledger from every machine's live detail endpoint and asserts it equals the fixture's, then checks each DOM row) |
| `web/src/pages/Audit.tsx` | `Audit.test.tsx` (5) | 09 (3) | **both** | ✓ | ✓ (`.skel-rows` before the read lands, `Audit.test.tsx:33` — the one assertion in the page tests that still reads the bare class rather than `.skel-rows[aria-busy="true"]`; it asserts presence, so G6's absence bug does not apply, but see the correction in G6) | ✓ (empty store, both layers) | ✓ ("names the failure instead of rendering a blank page") | ✓ (rows, the before/after in the side sheet when a row is opened — the `<Drawer>` WP45 put here replaced the expansion row — cursor paging; 09 additionally asserts the **query parameters** the filter inputs produce, by recording every response the page makes). 09's third test, landed by **WP90** (`ec0c47e`), is what makes the sheet live: it opens the first trail row, pins the card-head title, grades the `EntryDetail` `.del`/`.add` body, and closes the sheet by the scrim, the ✕ and Escape — which is also how the `Drawer` component lost its orphan status |
| `web/src/pages/Settings.tsx` | `Settings.test.tsx` (2) | 10 (3), 17 (1 of 7) | **both** | ✓ | n/a — the page renders no skeleton (it imports only `Card` and `EmptyState`), and `Settings.test.tsx:40` asserts the absence rather than leaving it unclaimed | n/a — same reason | ✓ (the unreachable metrics proxy renders as `DegradedPanel`; 10 takes the code and message from the live `/query` 422) | ✓ (You card, version card, proxy health; 10 checks all four identity fields against `/api/v1/me` and the 40-char commit against `/api/v1/version`). 17's `/settings` test drives the `NamespaceGrantPanel` card this page renders — see that component's row; the other six of 17's tests drive endpoints at the wire and never render the shell |
| `web/src/pages/Attention.tsx` | `Attention.test.tsx` (4) | **11 (4)** — WP23 closes **G10** | **both** | ✓ | ✓ — **G6 closed**: `Attention.test.tsx:17` "skeletons while the store loads, then the inbox rows" | ✓ (both layers; the component test asserts this page's own string, "Nothing needs you", which is *not* Overview's "Nothing is waiting on you"; 11 grades the empty card's **absence** — WP55's `needs` pod fills the inbox) | ✓ ("reports a failed read instead of rendering an empty inbox") | ✓ — the `pending.length > 0` table (Attention.tsx:57-95) is live: WP55's condition on cmux-web-1 (**G1** closed) makes 11 assert the row's Machine/State/What/Since cells and the `Open` link against the fixture mirror, and the empty card's absence alongside it |

**What `77cd99d` changed in the 03 row.** WP12's row claimed the "the `omitempty` restart cell". Through
`5e4d086` `dto.SessionSummary.Restarts` was `json:"restarts,omitempty"`, so a zero-restarts pod served no
field and `Machines.tsx:138` rendered an empty cell — which is why `e2e/lib/fixtures.ts` had a
`restartsCell()` helper instead of a typed `''`. `77cd99d` (WP15's dto suite) dropped the `omitempty`, the
cell became `"0"`, and 03 was the only test in the repo that noticed: it was the one spec reading the
helper, and it went red while the Go suite went green. WP23 re-derived the helper (`String(m.restarts)`)
and the row now says what the DTO says. The lesson is recorded in the matrix because it is the strongest
argument this layer has: a cross-package change with no test in the changed package, caught by a test in
a different one.

**The note's own line citation has since aged, and `e2e/lib/fixtures.ts` carries the same stale one.**
`Machines.tsx` grew M9's tear-down and the wizard's entry link, so the cell this note describes moved
from `:138` to `:250` (`<td className="num">{m.restarts}</td>`), and `e2e/lib/fixtures.ts:677`'s
docblock still cites `Machines.tsx:138` for the same purpose. The claim is unchanged and still true —
`dto.SessionSummary.Restarts` is a plain `json:"restarts"` with no `omitempty`, so the cell prints `"0"`
— but the pointer is three milestones old, which is the file's own lesson again at a smaller scale. It
is noted here rather than fixed in place because `e2e/lib/fixtures.ts` is the e2e package's file and
this pass owns documentation only.

## 2. Components (20 rows)

WP12's version of this table had to say "no component has its own test file yet — that is WP13/WP14's
package", and score the vitest column by naming the *page* test that rendered each component. WP13 and
WP14 landed the files, so the column now names each component's own test and its test count, and the
"Rendered by" column is what tells you whether a journey can reach it at all. WP48's re-derivation drops
one row: `SegmentedBar.tsx` was never an orphan for long — WP45 deleted it outright, test file and all,
which is the third answer G5's row offered.

This pass **adds** one: `NamespaceGrantPanel.tsx`, M8's web half (WP102), shipped with a component test
and a journey leg and was missing from the table entirely. `web/src/components/` now holds twenty
non-test `*.tsx` files (`ls web/src/components/*.tsx | grep -v '\.test\.' | wc -l` → `20`), and nineteen
rows is not twenty. The same defect as §1's missing page, in the same pass — which is the reason §1 and
§2 are both counted from the directory rather than from the previous table.

| Component (exports) | Own test | Rendered by | Journey legs | Coverage | States and gaps |
|---|---|---|---|---|---|
| `Card.tsx` (`Card`, `CardHead`) | `Card.test.tsx` (6) | Overview, MachineDetail, Settings, Attention, Audit, ConfigAndKeys, Secrets, **NamespaceGrantPanel** | 02, 04, 07, 08, 09, 10, 11, **17** | **both** | default/populated ✓ (02–11 and 17 assert headings and class names). loading/empty/error `n/a` — a card shell has no async state. The eighth importer is M8's: the grant panel is a `Card` with a `CardHead title="Namespaces"`, and 17 pins that heading by text |
| `Chip.tsx` (`Chip`, `ChipTone`) | `Chip.test.tsx` (4) | MachineCard | 02 (the foot chip's text), 03 (the grid cards) | **both** | **G5 (closed by WP13, wired by WP45)**: four tones (`ok`/`warn`/`serious`/`critical`) plus the tone-less default, all asserted by the component test. `MachineCard` imports it, so the reachability question answers itself — 02 asserts the chip's text (`.mcard-foot .chip`, `02-overview.spec.ts:79`; the row cited `:74`, which is where that line sat before the leg grew) and 03 renders it on every card |
| `CommandPalette.tsx` (`CommandPalette`) | `CommandPalette.test.tsx` (9) | `App.tsx` | 12 (5 tests) | **both** | Its command list is built from `routes.ts`, so a route added there without a palette entry is invisible to the palette's own test. No journey used to open it — **G11 (closed)**: leg 12 presses ⌘K and grades the list against the route table. **M9 tested that risk and the answer is deliberate**: the wizard's `/machines/new` is *not* in the `routes` table — `routes.test.ts` pins `routeByPath.has('/machines/new')` to `false`, with the comment "the wizard included, reachable from the Machines page rather than from the palette's page list" — so the palette offers no "New machine" command on purpose. It is reachable from `Machines.tsx`'s entry link, which `Machines.test.tsx:90` asserts; leg 18 opens the URL directly rather than clicking through, so no journey walks that path |
| `ConfirmDialog.tsx` (`ConfirmDialog`, `PlanLine`, `PlanState`) | `ConfirmDialog.test.tsx` (10) | MachineDetail, Secrets | 04, 08, 13 | **both** | `PlanState` has three arms — `loading`, `ready`, `failed` — all three asserted by the component test (WP12 could only reach `ready`/`failed` through the page tests). 08 also covers the reason field's 8-char gate and its persistence after cancel. 13 is the confirmation step's own leg: both call sites live, the reason gate filled and rejected short, the plan's two arms graded against the real endpoints. **Leg 18 is *not* a call site** — 18's `.btn-danger` is `Machines.tsx`'s own tear-down panel, and `ConfirmDialog` has exactly two importers. (`e2e/COVERAGE.md` used to credit `ConfirmDialog` to 18 via that `.btn-danger`; the regenerated file credits the class to `Machines` and leaves `ConfirmDialog` with 04/08/13 — see the note under this table.) |
| `Drawer.tsx` (`Drawer`) | `Drawer.test.tsx` (7) | Audit | 09 (3 — the third test opens the sheet and closes it three ways) | **both** | **This row's claim was false.** It read *"09 renders the page — but the drawer is unmounted unless a row is open, and 09 never opens one"*, and Coverage `component only`. `09-audit.spec.ts`'s third test — landed by **WP90** (`ec0c47e`, "the four vitest-only holdouts get e2e legs") — opens the first trail row, pins the card-head title, grades the `EntryDetail` `.del`/`.add` body, and closes the sheet by the **scrim**, the ✕ and Escape. The row is `both` now, and `Drawer` is no longer §5's `component only` row. WP90's own commit message records how the leg found F74 on the way: the ✕ took no clicks because `.dialog-scrim` (z-50) stacked over `.drawer` (z-41), so the leg had to close by the scrim instead — a 60-second timeout that became a filed defect. The component test grew to 7 with the focus cases (focus moves in on open, returns to the invoker on close) and the scrim-beside-the-panel case |
| `NamespaceGrantPanel.tsx` (`NamespaceGrantPanel`) | `NamespaceGrantPanel.test.tsx` (8) | Settings | 17 (1 of 7) | **both** | M8's web half, and the row this pass adds. Its truth is `sessionStore.me.namespaces`, not a fetch of its own — `NamespaceGrantPanel.test.tsx:56` asserts it renders the store's grant set by value **and fetches nothing on mount** — and every write is the §4.7/§1.7 pair, one key with the 428 replay under it. All five states are covered: default and populated by value, empty by the "no namespaces granted yet" hint (`:136`), the wire's `namespaces: null` shape collapsing the panel (`:152`, the Go struct has no `omitempty`), a dry-run answer replaying under the same key with a `(dry run)` toast (`:179`), and the two role/id guards — a member sees the rows read-only with no add form and no Remove buttons (`:212`), and a `me` with no id never shows a write button that looks live (`:229`). 17's seventh test drives it live against the real §9.2 routes: grant, reload, revoke behind the exact word, and the row set resyncing from the server rather than from the draft |
| `EmptyState.tsx` (`EmptyState`, `ErrorPanel`, `DegradedPanel`) | `EmptyState.test.tsx` (7) | every page + `App.tsx` | 02, 03, 05, 07, 08, 09, 10, 11, **17, 18** | **both** | All three exports covered by both layers. The `onRetry` affordance on `ErrorPanel` is `△` — asserted as present, never clicked (a retry would re-issue a request the journeys have no use for). `ErrorPanel` is now the panel M9 and M10 both render their failures through — and leg 18's relation to it inverted with F109: the wizard's landing **used to** be one (the F109 quirk), and 18 now asserts its **absence** on the success path (`.error-panel` count 0). F103's fix was to hand `CreateMachine` the grant panel's `ErrorPanel` so a 403 reads as a sentence rather than a code |
| `ErrorBoundary.tsx` (`ErrorBoundary`) | `ErrorBoundary.test.tsx` (8) | `App.tsx` | `△` — every leg renders it as the shell's root, no leg crashes a child | **both** | **G8 (closed)**: the fallback is asserted by its own test (a child that throws, the fallback's text, the reset path). A journey still cannot crash a child without a route that crashes |
| `Fingerprint.tsx` (`Fingerprint`) | `Fingerprint.test.tsx` (6) | MachineDetail, ConfigAndKeys, Secrets | 04, 07, 08 | **both** | The 16-char default (mounted secrets, 04/08) and the 24-char variant (the image digest, 04), the copy glyph, and the `title` carrying the full value. The absent-fingerprint branch is covered by 04 (the fixture images are tag-only, so the DTO has no digest and the page falls back to a dash) |
| `LogRow.tsx` (`LogRow`) | `LogRow.test.tsx` (8) | Logs | 05 (the table's rows are the lines `GET …/logs` returned, plus the rows the stream appends) | **both** | The stream-buffer append path is now asserted by both layers: the component test's `end`-frame case, and 05's settle-and-compare — which cannot settle on the tail alone, because the stream appends onto it. The `/containers` 501 that once froze this row is gone (**G3**, closed). The two tests added since WP23 are both about the stream the row exists to render: the row carries the line's own `stream` and the empty one is not defaulted away (WP72/F49), and the stream does **not** feed the level glyph — provenance stays out of severity. Plus the expand/collapse tap and the unparseable-timestamp em-dash |
| `MachineCard.tsx` (`MachineCard`) | `MachineCard.test.tsx` (9) | Overview, Machines | 02 (the first card in full, plus every card's name), 03 (the grid) | **both** | default/populated ✓. The card's resource cells are checked against the fixture's `humanQuantity` rendering in 02, which is the projection a stubbed render cannot get wrong |
| `Meter.tsx` (`Meter`, `MeterRow`, `MeterTone`) | `Meter.test.tsx` (8) | MachineDetail, **MachineCard** | 04 (three meters per machine) | **both** | **G9 (closed at this layer by WP13, live half closed with G3)**: the tone ladder is walked at its exact boundaries (`ok <70`, `warn <90`, `crit`), plus clamping at both ends and the `tone` override. `/sessions/{id}/stats` no longer 501s (`handleSessionStats`, `internal/api/sessions.go:238` — the row cited `:180`, which is `handleSessionEvents` now), and 04 asserts each meter's used side against the stats body — the live selection is graded in the app now. The second importer is M9's: `MachineCard` renders a meter, so the Overview and Machines cards carry one too |
| `Skeleton.tsx` (`SkelRows`, `SkelCards`, `SkelStats`) | `Skeleton.test.tsx` (7) | Overview, MachineDetail, Attention, Audit, ConfigAndKeys, Secrets, Logs, TerminalPage, **Machines** | 05 (`SkelRows`, 14 rows, with `aria-busy`) | **both** | **G6 (closed at this layer, and the per-page half is now closed too)**: all three exports have their own tests, and the `n` prop is asserted by counting nodes. **This row's second claim was false.** It read *"nine pages render a skeleton their own page test does not assert (only Overview and Audit do)"*. All nine pages that render a skeleton assert it now — `grep -ln 'Skel' web/src/pages/*.tsx` gives nine files, and each of their tests asserts the pre-fetch render present-then-absent. The three that render no skeleton say so positively instead: `Login.test.tsx:36` and `Settings.test.tsx:40` assert the skeleton is absent, and `CreateMachine` is a form with nothing to wait for |
| `Sparkline.tsx` (`Sparkline`, `SparkPoint`) | `Sparkline.test.tsx` (7) | MachineDetail, StatTile | 04 | **both** | **G9 (closed at this layer by WP13, live half closed with G3)**: the path geometry is now asserted — the `hist`/`cur` paths plot the exact values, `curFrac` moves the cut, a flat series pads min/max instead of dividing by zero, and the two-point case draws one stroke each. 04 asserts the SVG exists, not that its path is right; the live series no longer sits behind a 501 (**G3**, closed), though the fixture's usage readings are the collector's answer, not a stub's |
| `StatTile.tsx` (`StatTile`, `StatTone`) | `StatTile.test.tsx` (7) | Overview | 02 (all four tiles: label, value, **and** class list) | **both** | The tone comes from the class list 02 asserts (`tone-warning`/`tone-drift` appear only when their count is non-zero), so a tile that changed tone fails. The optional `delta`/`spark` arms are covered only where the fixtures produce them — the "Needs input" tile has read 1 since WP55 (**G1** closed), so its warning tone is covered in the live app now, not only in the component test |
| `StatusDot.tsx` (`StatusDot`, `uiState`, `MachineState`) | `StatusDot.test.tsx` (6) | MachineDetail, Machines, Attention, **MachineCard, CommandPalette** | 02, 03 (every row's label), 04 (the header dot), 11 (the inbox row's dot) | **both** | `uiState` has seven outputs; the fixture cluster produces three of them, so 03 asserts 3 of 7. **The count is now measured, not remembered**: `e2e/fixtures/kube.json` holds six pods, four in `ade-sandbox` and two in `cmux-u-alice`, and the informer factory is namespace-scoped (`internal/kube/cache.go` reads the lister through `Pods(cfg.Namespace)`), so the app's cache holds only the four the leg can enumerate, and their three states are read off `e2e/fixtures/kube.json` rather than remembered: `cmux-dev-0` and `cmux-api-2` are `Running` (the latter not `Ready`), `orca-ml-0` is `Failed`, and `cmux-web-1` is `Running` **and** carries `cmux.io/NeedsInput=True`, which is what makes it the `needs` state — `running` ×2, `failed` ×1, `needs` ×1, so 03 asserts 3 of 7. **G1** (closed by WP55) put the `cmux.io/NeedsInput` condition on cmux-web-1; the other four (`starting`, `paused`, `idle`, `unknown`) need pods in those phases — a wider `e2e/fixtures/kube.json`, not a code change. 11 renders the dot on the inbox row: the populated inbox shows the `Needs input` label next to the waiting machine. The two new importers are M8/M9's — `MachineCard` and `CommandPalette` both render one, so a palette row for a machine carries its state dot |
| `Tabs.tsx` (`Tabs`, `TabDef`) | `Tabs.test.tsx` (5) | ConfigAndKeys | 07 (three tabs, `aria-selected`, and clicking through all three) | **both** | **G9 (closed)**: `Tabs` takes two prop shapes and both are now tested — the **local** one ConfigAndKeys uses, and the **routed** one no page uses (`renders NavLinks and marks the current one`, plus the exact-path case). The routed variant is still rendered by no page, which is a wiring fact, not a coverage one |
| `Terminal.tsx` (`Terminal`) | `Terminal.test.tsx` (27) | TerminalPage (via `lazy()`) | 06 (the real chunk loads and mounts, for every fixture machine), **19** (the resume protocol against a real exec bridge), **25** (two tabs' dials carry their own labels, and a hostile label's 4400 stops the retry) | **both** | **G7 (closed)**: the component test exists and stubs xterm and the socket on purpose — its docblock says the surface under test is the frame protocol around the widget, not the widget. The journey loads the real chunk. The websocket itself was 501 (**G3**); WP29 gave the §13 protocols real bodies and `stubs_test.go` stopped pinning the three `/ws/*` 501s, so the connected state is reachable in the live app. **The test file nearly doubled, 13 → 24, and every addition is M10's**: the exec frame announcing the session rather than a per-socket pid (F98), the reconnect carrying the resume token the page handed it, `4402` dropping the token and re-dialling bare, the two "attached"/"rejoined" wordings that F107 says were never distinguished, a drop-and-rejoin re-announcing the same id, and F99's close-code ladder — `4403` and `4409`/`4401` as verdicts that do not retry, a `1006` that never opened saying the machine is gone instead of looping, and a `1006` after a successful open still reconnecting. The role gate is here too (`:425`), and leg **20** now asserts the page-level notice for the same gate in a browser — carol signs in read-only and the notice renders with no exec socket opened (**G13**, closed), so this is no longer the only place the gate is asserted |
| `Toasts.tsx` (`Toasts`) | `Toasts.test.tsx` (5) | `App.tsx` | **no leg renders it** — the claim here was false | **both** | **Corrected by the behaviour grader (F145).** This row read *"08 (the reveal failure toast: `.toasts[role=status] .toast-msg` reads `not_implemented`) — the only leg that produces a toast"*. 08 asserts the region is **empty**: `08-secrets.spec.ts:123` and `:149` are `expect(page.locator('.toasts[role="status"]')).toHaveCount(0)` — a 200 answer, and a cancel. So does 13 (`:301` "Cancel raises no toast", `:317` "a successful restart toasts nothing"). Across all 22 legs `.toasts` is named ten times and **every one of those assertions counts zero**: no test anywhere observes a toast rendering, so the component's only live path is unexercised and `e2e/COVERAGE.md` reports it as a gap (`Toasts` asserted only as absent). The success branch's excuse still stands — every write in this harness is a dry-run or a real write that toasts nothing — but "the only leg that produces a toast" was never true |
| `TypeToConfirm.tsx` (`TypeToConfirm`) | `TypeToConfirm.test.tsx` (7) | ConfigAndKeys ×2, **Machines, NamespaceGrantPanel** | 07 (5 — the guard leg drives both of the page's gates), 13 (the twin gate at `ConfirmDialog`), **17** (the revoke gate), **18** (the tear-down gate) | **both** | **This row's claim was false, twice over.** It read *"Rendered by: ConfigAndKeys"* and *"No journey types a full confirmation word into this control — 07 proves the gate blocks"*. The component has **four** call sites in three files (`grep -rn '<TypeToConfirm' web/src` — ConfigAndKeys' file editor and host-key regenerate, `Machines.tsx:161`'s tear-down, `NamespaceGrantPanel.tsx:156`'s revoke), and journeys **do** type the full word — but **two of the four call sites are never submitted**, which the previous version of this row did not say. 17 types the exact namespace to revoke and asserts a three-character prefix does not enable it, then clicks Revoke and watches the row collapse; 18 types the pod's name and clicks `.teardown-panel .btn-danger`, then asserts the panel unmounts. **07's two gates stop at `toBeEnabled()`** (`07-config-keys.spec.ts:145-150` and `:203-210`): the guard leg fills the file's own name and `regenerate`, rejects `regenera` one letter short, and asserts the Save/Regenerate button *lifts* — and no leg ever clicks either button, so the two writes ConfigAndKeys exists to perform are never executed. `e2e/COVERAGE.md`'s grader reports both call sites as **gate-only** and both controls (`Save`, `Regenerate host key`) as never clicked. **G11 (closed)** stands for the gate; the write half is an open gap |

**A note on `e2e/COVERAGE.md`, which this file does not duplicate and does not agree with everywhere.**
`e2e/COVERAGE.md` is generated (`python3 e2e/lib/coverage.py`, gated by `make lint`'s `coverage-check`
target) and is current on this tree — the check prints `e2e/COVERAGE.md is current (47 components)`.
It counts **47** components where this section counts **20 rows**, because it counts every top-level
JSX-bearing *declaration*, so one file contributes several (`Card.tsx` gives `Card` and `CardHead`;
`Audit.tsx` gives `Audit` and `EntryDetail`; `Skeleton.tsx` gives three). Its evidence rule is a
string match — a `.class-token` selector, an `aria-label`/`placeholder`/`title` literal, or a JSX text
node — matched against the spec's own literals, scoped to the components the spec's journey mounts.
That rule is deliberately generous, and the two credits it used to produce are worth re-checking
every time the generator runs. The `Drawer` one still holds: `.card-head` is `CardHead`'s class, not
the drawer's (the drawer really is opened in `09-audit.spec.ts`, but by a different assertion than
the one credited). The `ConfirmDialog` one is **gone** — the file regenerated after F113's fix
credits `ConfirmDialog` to 04/08/13 only, and 18's `.btn-danger` to `Machines`, which is the table's
own reading.

**It used to under-report the wizard — that defect is fixed, and the paragraph that named it is now
false.** On `8832d76` this note read that `COVERAGE.md`'s two `vitest-only` rows were `CreateMachine`
and `TEMPLATE_DEFAULTS`, because `coverage.py`'s `ROUTE_PAGES` map had no `/machines/new` entry and
`page_for_path` fell through to `MachineDetail`, scoring leg 18's evidence against the wrong page —
"the matrix reports *fewer* gaps than exist, which is the direction a coverage tool is not expected to
fail in." The matrix filed that as **F113**, the coverage package fixed it (`9b38dcc`, merged
`ed9be75`), and the current tree measures:

```
$ python3 -c "import sys; sys.path.insert(0,'lib'); import coverage as C; print(C.page_for_path('/machines/new'))"
CreateMachine
```

`COVERAGE.md` now grades both declarations `both`, with `18-provisioning.spec.ts` as the journey
evidence, and the two `vitest-only` rows are gone. The check still compares the file against its own
generator — freshness, not correctness — so the underlying lesson stands even though the instance is
closed: a wrong map produces a green gate, and only a re-read against the routes notices.

## 3. Shell, routing, state and the API client (7 rows)

WP12 had two rows here. The other five surfaces now have their own tests (WP13/WP14), so the section
covers every file in `web/src` that is not a page or a component — which is what makes the enumeration
complete rather than "the files someone thought to list".

**That last claim is true of the files with behaviour, and worth stating precisely because it is not
true of every file.** `find web/src -type f \( -name '*.ts' -o -name '*.tsx' -o -name '*.css' \) | grep
-v '/pages/' | grep -v '/components/' | grep -v '\.test\.'` returns eighteen files, and seven are rows
here. The other eleven are `api/types.ts` (DTO type declarations, no runtime), `main.tsx` (the
`createRoot` call, exercised by every leg and asserted by none), `vite-env.d.ts`, five `styles/*.css`
(the token system a leg grades indirectly through computed class names), and `test/fixtures.ts` +
`test/harness.tsx` — the vitest harness itself, which is the instrument the component layer measures
with rather than a surface it measures. The seven rows below are the complete set of non-page,
non-component files with logic.

| Surface | Test | Journey legs | Coverage | Notes |
|---|---|---|---|---|
| `web/src/App.tsx` | `App.test.tsx` (12) | every leg, 01–20 — with two caveats named below | **both** | The shell is exercised by all twenty legs, though not by all their tests: **17** renders it in two of its seven (the `/settings` panel test and the OIDC one, which `test.skip`s without the 0600 password file — five of 17's tests drive endpoints through `page.request` and never render), and **16**'s first test grades the 401 envelope and the `/login` redirect at the wire without rendering. 01 asserts the identity block the shell renders from `/api/v1/me` and that it survives a reload. **G8 (closed)**: the nav's rendering of `routes.ts`'s entries, the logout path and the `ErrorBoundary` fallback now have their own tests. 11 adds the mobile tab bar assertion at 390px, which is where M8's `slice(0, 4)` bug lived. 14 (WP55) renders the `anon` branch the same shell boots through: the off profile's login screen — and the reload that does not keep it. The three tests added since WP23 are the logout's error ladder — a failed logout that is not a 401 is a report and not a sign-out, a 401 on the logout itself still signs out because the session was already dead, and a `cmx-toast` event surfacing in the toast region |
| `web/src/routes.ts` (`routes`, `machineRoutes`, `crumbsFor`) | `routes.test.ts` (10) | 01–20 (every navigation is a route), 04 (the detail route), 05/06 (the logs/terminal sub-routes), **18** (the wizard route) | **both** | The route table is validated directly by `routes.test.ts` and indirectly by every leg navigating to a real path; the detail/logs/terminal URL builders are asserted verbatim in 03/04/05/06 (`href` checks). `crumbsFor`'s three branches (top-level, detail, sub-route) are tested by name. The tenth test is M9's: `/machines/new` is a reserved `{id}` segment, `crumbsFor` crumbles it to its own "New machine" title rather than to a machine, and `routeByPath.has('/machines/new')` is `false` — the wizard is a route of its own, not a machine's detail (F105) |
| `web/src/lib/format.ts` | `format.test.ts` (28) | 02, 03, 04, 05, 09, 10, 14 (every formatted cell) | **both** | The largest test file in `web/src`. The journeys re-derive the same strings from `e2e/lib/fixtures.ts`, so a formatter that changes fails both layers — which is the intended redundancy, not a duplicate |
| `web/src/state/app.ts` | `app.test.ts` (17) | 02, 03, 04, 08, 11, **17, 18** (every page reads through it) | **both** | Includes `attentionItems()` (`web/src/state/app.ts:133` — this row cited `:122`), the projection **G1** was about: the state it filters on was reachable in the store's own tests and unreachable through the API until **WP55** put the condition on a fixture pod. M8 and M9 both read through it — `setMyNamespaces()` is the grant panel's resync target, and `sessionStore.me` seeds the wizard's namespace and owner fields |
| `web/src/state/live.ts` | `live.test.ts` (14) | `△` — every leg connects, 02 asserts the top bar's status word | **component only** | The reconnect backoff is a timer surface; a journey would have to kill the socket to observe it. **Leg 19 does not change this**, and the distinction is worth keeping: 19 grades the *exec* socket's resume protocol (`/ws/exec`, M10's hub), which is `Terminal.tsx`'s surface, not `/api/v1/ws/live`. `live.ts`'s own backoff ladder — 3s → 6s → 12s → 60s with jitter, the resume token re-fetched once over REST then resumed, `4402` reconnecting without resume — is still observed only by `live.test.ts` |
| `web/src/state/store.ts` | `store.test.tsx` (9) | every leg (every page subscribes) | **both** | The subscription primitive |
| `web/src/api/client.ts` | `client.test.ts` (13) + `client.test-d.ts` (10, type-level) | 02–20 (every request the legs make through the app goes through it) | **both** | The type-level file is why the matrix counts 40 files, not 39: `client.test-d.ts` is a `vitest typecheck` file, and it is the only place the DTO shapes are asserted as *types* rather than as values. M8 and M9 added the calls the legs now make through it — `namespaces()`, `addNamespace()`, `deleteNamespace()` and `createMachine()` — each of which the component tests pin and 17/18 grade against the live route |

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

**This pass re-checks all eleven against the tree, and the register is not where it said it was.** Three
of the closed gaps carry claims that are now false, and two gaps arrived that the register has no entry
for. The corrections, each verified against a file rather than against the previous paragraph:

- **G5**'s residual — "no leg opens the drawer live yet" — is **closed by WP90** (`ec0c47e`), which added
  `09-audit.spec.ts`'s third test. The `Drawer` row is `both`, and §5's `component only` count drops
  from two to one.
- **G6**'s per-page half — "nine pages render a skeleton their own page test does not assert" — is
  **closed at all nine**. The claim that *every* assertion targets `.skel-rows[aria-busy="true"]` is not:
  `Audit.test.tsx:33` still reads the bare class. It asserts presence, so the absence bug G6 named does
  not apply to it, but the sentence is corrected rather than repeated.
- **G11**'s detail — "both gates are now asserted live", two legs — is understated: `TypeToConfirm` has
  four call sites and four legs type a full confirmation word into one of them.
- **G12** and **G13** are new and open. G12 is blocked by a named follow-up; **G13 is blocked by nothing
  and owned by nobody**, which is the kind this document exists to surface. *Both have since closed* —
  G12's in-flight half by this branch's unit test and its landing half by F109's spine fix plus leg 18's
  page assertion; G13 by F114's carol fixture row plus leg 20. The rows below carry the closures; the
  register now has **no open gaps at all**.

Two line citations in this register drifted with the code and are corrected in place: `attentionItems()`
moved from `app.ts:122` to `:133`, `podState()` from `sessions.go:983` to `:1067`, and `out.Drift = false`
from `sessions.go:843-845` to `:916`. The restarts-cell note below has the same problem — `Machines.tsx`
grew M9's tear-down and the cell it described moved from `:138` to `:250`.

| Gap | What is not covered, and why | Status | Closes when |
|---|---|---|---|
| **G1** | Overview's "Needs input" tile is always 0, and the `needs` StatusDot state is unreachable. `attentionItems()` (`web/src/state/app.ts:133`) counts state `needs`, which a pod-backed API never emits. **A projection gap, not a route gap** — `GET /api/v1/sessions` was never the problem, though this row filed it under M3's unimplemented endpoints until WP48 did: the single place the API mints a session's state, `podState()` (`internal/api/sessions.go:1067`), returns either `terminating` or the lowercased pod phase, so it cannot spell `needs` | **closed — WP52** (`5f969d1`, merged `204ef92`; cut at `daf237a` on base `192ad63`); **residual closed by WP55** (base `8805b83`) | WP52 closes it contract-first: the state enters `api/openapi.yaml`, `docs/api.md` §4.1 and `internal/api/sessions.go` with its test — the way `drift` entered, as a declared default specified ahead of its signal (`sessions.go:916` ships `out.Drift = false` with the same caveat). Until it landed, the `pending.length > 0` table on `/attention` was unreachable in the live app, and 11 asserted the empty branch and said so. `needs` was not reachable *then* by any reading of the fixtures: the namespace published only the five Kubernetes conditions, so no condition in it named input-needed. **The residual — a package, not a question — closed by WP55:**
`e2e/fixtures/kube.json` gained the condition on cmux-web-1, `stateOf()` in `e2e/lib/fixtures.ts` learned
to read it, and `11-attention.spec.ts:44`'s `expect(attentionCount).toBe(0)` became the populated
branch — in one commit, so no run between the two ever read as a regression. The package under-enumerated
the blast radius: the populated inbox also broke 02's inbox test (its empty-card assertion) and 12's
sidebar assertion — the badge renders *inside* the Machines anchor, so the route table's textContent
gained a count no spec knew about — plus G4's leg, all landing in the same commit |
| **G2** | MachineDetail's Events card always read "No events in the recent window." — `GET /api/v1/sessions/{id}/events` was the M2 scaffold (501), so the list was empty for every machine, in every run | **closed — the handler landed with WP28 and was never marked; re-derived by WP48** | Closed. `handleSessionEvents` is `internal/api/sessions.go:183`, and the route is a live entry in `router.go`'s map. The clause this row owed has happened: 04 grades the Events panel against the endpoint's body — one row per event with its reason, count and message, or the empty hint when the window carries none |
| **G3** | The Logs and Terminal pages were permanently in their pre-data state in the live app: `/containers`, `/logs`, `/connect`, `/stats`, `/drift` and all three websocket routes were 501. Consequences documented per row above — Logs never issued the tail request, so its error panel could not render; the terminal mounted xterm but had no stream; every meter showed zero usage | **closed — WP28 (the sessions family), WP29 (the three `/ws/*` protocols), through the M4-merge line; re-derived by WP48** | Closed. `internal/api/stubs_test.go` keeps exactly two rows — `GET /api/v1/query` and `GET /api/v1/query_range` — and neither is an unimplemented route left over from the build: `internal/api/query.go` implements both handlers fully and `cmd/cmxweb/main.go` wires the collector, so the routes are live in production. The 501 those two rows pin is the `deps.Collector == nil` branch on the lean test fixture — the file says so at its head — and `TestQueryRoutes` (`stubs_test.go:509`, assertions at `:541-586`) exercises both with a real collector attached. Watch the phrasing: "the two surviving stub rows" is not "the two routes still stubbed", and the register should not be where that misreading gets repeated. Every route this gap named has a handler, and the split is the one `merged-branches.md` records: **WP28** implemented 18 of the 21 stub rows — `/containers`, `/logs`, `/stats`, `/drift`, `/connect`, the events route and the writes, all of which live in `internal/api/sessions.go` (the bodies of `handleSessionEvents`, `handleSessionStats` and `handleSessionDrift` all landed in `26bdf61`, by line-log) — and **WP29** the three `/ws/*` protocols. The journeys now grade content where they once graded the 501 envelope, which is what the original "closes when" promised |
| **G4** | The login **form** is unreachable in a browser in every auth mode except `off`: `internal/auth` serves the OIDC redirect for a logged-out browser, so Playwright cannot fill the form. Leg 01 tests the endpoint contract (`POST /api/v1/login/local`, the cookie's attributes, the 401 envelope, the `/login` redirect) and the component test covers the form itself | **reopened and closed by `wp-login-reach`** — WP50's harness and WP55's leg closed the row by *re-scoping* it ("reachable" came to mean "reachable where there is no auth"), and the defect stayed open: a live deployment locked its user out. The fix is `internal/api/spa.go`'s `spaGate` — the shell rows' gate content-negotiates, so an anonymous HTML navigation reaches the form in every auth mode — and leg **21-login-form-auth-on** closes the row for real: it fills and submits the form against the **auth-on** local profile, the configuration the deployment runs | **The correction, first:** WP55's closure was a re-scope, not a fix — leg 14 runs on the `off` profile, where the gate is disabled, so no journey ever tested the local form against an auth-on server, and 01's first test *codified* the defect ("an anonymous GET / is the 401 envelope … not the SPA", with a header asserting the form "is not fillable here"). What actually closed it: `spaGate` serves the static shell to anonymous GET/HEAD HTML navigations (Accept: text/html on `/`; any Accept on `/assets/*`, whose script tags send `*/*`) while every API row keeps `auth.Middleware` verbatim and its 401 envelope — and 21 (4 tests) grades the browser-side consequence: navigation → form, XHR → envelope, a real fill-and-submit login that lands in the shell and survives a reload, and `/login` still 302-ing to the issuer. 01's first test was inverted to assert the negotiation pair, and its "the docs promise" framing corrected: the docs promise a login page, not a JSON error at the root. The second defect this row named — `authenticate()` answering `ModeOff` with `Anonymous()` before the session lookup — was closed by WP58, not here; 14's last test pins it as fixed | A second harness profile in `auth.mode: off` (the form renders only when there is no auth to redirect through). `e2e/server.sh` currently generates one config with `auth.mode: local`; adding a second profile is a harness change, not a spec change. That profile now exists: WP50 added an `E2E_AUTH` knob to `e2e/server.sh`, `e2e/lib/topology.ts` carrying both URLs, and a two-entry `webServer` array in `e2e/playwright.config.ts` so a local and an off server come up on one run — which also required `internal/auth` to stop refusing `GroupApp + ModeOff`, the `ValidateFor` check that was the actual reason the profile could not exist. **The leg was what was left:** a spec importing `OFF_BASE_URL`, navigating by absolute URL (relative navigations resolve against the local server via `baseURL`), asserting the form's fields, filling the seeded credential, and confirming the authenticated shell replaces the screen. **WP55 wrote it** as `14-login-form.spec.ts` — a new file rather than an extension of 01, because 01's own header grades the **local** profile's HTTP contract and says the form "is not fillable here"; the off profile is where the form reaches the screen, and the two profiles' legs would only muddy each other's subject. The leg found a defect the package can report but not fix: auth.go's `authenticate()` answers `ModeOff` with `Anonymous()` *before* the session lookup — the WP19 stray-bearer rule generalized one step too far — so the cookie POST /api/v1/login/local mints never authenticates again, `/api/v1/me` 401s even with it, and the shell lives only on the `authed` status the login response set client-side. Leg 14's last test pins the hole: the 401 read back at the wire, and the reload that returns the form. That is the assertion a future fix flips, and the fix is `internal/auth`'s to make |
| **G5** | Three components are rendered by **no page**: `Chip.tsx`, `Drawer.tsx`, `SegmentedBar.tsx`. No journey can reach them, so the e2e layer can never cover them; and no component test existed | **closed by WP13** (`Chip.test.tsx` 4, `Drawer.test.tsx` 7, `SegmentedBar.test.tsx` 7); **wired by WP45**; **residual closed by WP90** (`ec0c47e`) | Closed three times over. The residual fact — no page imports them — got the two answers this row's own text offered: `Chip` is wired into `MachineCard` and `Drawer` into `Audit.tsx` (`web/src/pages/Audit.tsx:15,118`), and `SegmentedBar` was deleted outright, test file and all. **The third answer arrived with WP90 and this row did not record it:** the residual as last written read *"No leg opens the drawer live yet, so `Drawer` remains §5's one `component only` row that is not a state module"*. `09-audit.spec.ts`'s third test — "opening a row opens the audit drawer, and each close path closes it" — opens the first trail row, pins the card-head title, grades the `EntryDetail` `.del`/`.add` body, and closes the sheet by the scrim, the ✕ and Escape. `Drawer` is `both`, and §5 has one `component only` row left, `live.ts` |
| **G6** | The **loading** state is asserted by only two of the eleven page tests (`Overview` `.skel-stat`, `Audit` `.skel-rows`) and by one journey leg (05, the only page the live server genuinely leaves in a skeleton) | **closed at both layers** — component by WP13 (`Skeleton.test.tsx` 7, all three exports), per-page wiring by WP51 (`752045d`, merged `d362aa7`); **the per-page half re-verified closed by this pass** | The component is now tested directly, which is what WP12 asked for. The remaining half — nine pages render a skeleton their own page test does not assert — is not closeable from the e2e side (the live server answers too fast to hold a page in `loading` except where a 501 parks it there), and would need each page test to assert its own pre-fetch render. **It does now, at all nine**, and this pass re-verified rather than assumed it: `grep -ln 'Skel' web/src/pages/*.tsx` returns nine files, and each of their tests asserts the pre-fetch render present-then-absent — Overview `.skel-stat`, Machines `.skel-card`, TerminalPage on the lazy chunk's Suspense fallback, ConfigAndKeys once per tab, and Logs/Attention/Audit/Secrets/MachineDetail on `.skel-rows[aria-busy="true"]`. The three that render no skeleton say so positively instead (`Login.test.tsx:36`, `Settings.test.tsx:40`), and `CreateMachine` is a form with nothing to wait for. The selector was the finding: `.skel-rows` alone is wrong for absence assertions, because `FilesTab` and `EventsList` reuse that class as a plain row container — so the assertions target `.skel-rows[aria-busy="true"]`, and the attribute is what separates a skeleton from a row list. The orchestrator's mutation set `aria-busy="false"` and 9 tests across 7 files failed, which is the proof that the attribute is load-bearing and not the render alone. **One correction to this row's own wording:** "every assertion now targets" the `aria-busy` selector overreaches — `Audit.test.tsx:33` still reads bare `.skel-rows`. It asserts *presence*, so the absence bug G6 named does not apply, but a register that says "every" and means "nearly every" is how the next stale figure gets written |
| **G7** | `Terminal.tsx` is `vi.mock`'ed by `TerminalPage.test.tsx`, so the component layer never executes xterm. The journey layer does (06 loads the real lazy chunk) | **closed by WP13** (`Terminal.test.tsx` 13, with its own deliberate xterm/socket stub); grown to 24 by M10 | Closed. The stub is documented in the test's docblock as deliberate — the surface under test is the frame protocol, not the widget — so this stays in the register as the division of labour, not as a hole |
| **G8** | `App.tsx` and `routes.ts` have no test file, and neither do the components only `App.tsx` renders (`CommandPalette`, `Toasts`, `ErrorBoundary`) | **closed by WP13** (`App.test.tsx` 9, `routes.test.ts` 9, `CommandPalette.test.tsx` 9, `Toasts.test.tsx` 5, `ErrorBoundary.test.tsx` 8 — now 12 and 10 respectively) | Closed — the shell's owner turned out to be WP13, not a separate package |
| **G9** | `Sparkline`'s path geometry, `Meter`'s tone selection from a non-zero used value, and `Tabs`' routed prop variant | **closed at the component layer by WP13** (`Sparkline.test.tsx` 7, `Meter.test.tsx` 8, `Tabs.test.tsx` 5 — all three now asserted, incl. the tone ladder's exact boundaries and the routed `Tabs` flavour); **live half closed with G3**, re-derived by WP48 | Closed for the component tests. The live-app half closed with **G3**: `/stats` is no longer 501 (`handleSessionStats`, `internal/api/sessions.go:238`), and 04 asserts each meter's used side against the stats body — a meter above zero is now graded in the live app, which is the half that was left |
| **G10** | `Attention.tsx` had no journey leg. WP12's ten legs followed the brief's list, which had no Attention leg, so the page was covered only by its component test | **closed by WP23** — `e2e/journeys/11-attention.spec.ts` (4 tests) | Closed. The leg covers the head's count (derived from the endpoint, not typed), the inbox, the sidebar badge, and the mobile tab bar at 390px. The row table stayed unreachable with these fixtures until **WP55** put the condition on cmux-web-1; the leg now grades the populated table and the badge that rides with it, the empty branch surviving only as the absence the populated one implies — see **G1** |
| **G11** | Two interactions no journey performed: opening the **command palette** (a keyboard shortcut) and typing into **TypeToConfirm** in a live dialog | **closed** — legs 12 and 13, landed by the `wp33-e2e-components` merge (`e2d0f7c`) and un-staled by `775367d`; re-derived by WP48; **widened by WP90, WP103 and WP108** | Closed, and the detail has grown since WP48 recorded it. 12 (5 tests) presses ⌘K and grades the palette against the route table — the part the row said was closeable today. 13 (4 tests) exercises the twin gate at `ConfirmDialog`: filled, rejected short, then passed — and the writes 13 needs no longer 501, so the G3-rooted half unblocked with **G3**. The `TypeToConfirm` half is no longer confined to 13: **07**'s guard leg (WP90) fills the file's own name and `regenerate` and asserts each button lifts, after rejecting `regenera` one letter short; **17** types the exact namespace to revoke and asserts a three-character prefix does not enable it; **18** types the pod's name to tear the machine down. Four call sites, **two** legs that submit: 17 and 18 drive their guards to completion, while 07's two gates stop at `toBeEnabled()` and no leg clicks Save or Regenerate — see the corrected `TypeToConfirm` row and `e2e/COVERAGE.md`'s gap list |
| **G12** | Filed against `8832d76`: M9's wizard had two cells no layer graded — the in-flight submit gate (the `busy` state was asserted only in its *cleared* form, so the `Provisioning…` label and the disabled gate during the POST were unasserted at either layer, and no journey could grade them: the fixture answers the create synchronously) and its success landing (`CreateMachine.tsx` navigated with the **StatefulSet's** name, a machine materializes as `<name>-0`, and every read route addressed pods — so the success path ended on an ErrorPanel immediately after the toast said "Provisioned"). **Both halves have closed since**; the cells are `✓` in §1's row | **closed** — in-flight half by this branch (`242eea1`), landing half by **F109** (closed by `da47efd`) plus leg 18's strengthened assertion | Both "closes when" clauses happened as written. **In flight:** `CreateMachine.test.tsx:241` holds the POST's answer on a wrapped-fetch gate and asserts the button is disabled and labelled `Provisioning…` while pending, and that a click on the dead button cannot double-fire the write — mutation-tested in both directions (the gate and the label each fail a named mutation). **Landing:** F109 took the read-spine fix — `statefulSetPod` resolves a StatefulSet name to the pod its set owns — and leg 18 now asserts the landing **page**: the detail heading is `cmux-wp108-1-0` and no `.error-panel` is on screen, with its own header recording that grading the URL "would grade the navigation and not the render" |
| **G13** | Filed against `8832d76`, as the gap no package owned: M10's read-only exec gate had no live reach. `TerminalPage.tsx:167` renders a notice instead of a terminal when `me?.role === 'read-only'`, and `Terminal.test.tsx:425` asserts it — but no journey could produce a read-only subject: `e2e/fixtures/kube.json`'s auth Secret carried a base64 `users.json` holding exactly two entries — `admin`/`admin` and `alice`/`member` — and `read-only` is a real role in the wire type (`web/src/api/types.ts:32`, whose union is `read-only` / `member` / `admin`) and the floor `internal/auth/routes.go` resolves every credential to, so no seeded user ever landed on it. The gate was a `✓` at the component layer and **was** unreachable in a browser — that "unreachable" claim is false on this tree | **closed — F114**, filed from this entry and closed by `wp-coverage-f113f114` (`ed9be75`) | The "closes when" landed as written, with one honest addition: the fixture gained a **third** seeded user — `carol`/`read-only`, bcrypt-hashed the way `auth.HashPassword` hashes, in the Secret's `users.json` key (the entry's own note about where the fixture lives stands — there is no `e2e/fixtures/users.json`; F114's status carries that correction) — and leg **20** (`20-terminal-readonly.spec.ts`, 2 tests) opens a terminal as carol and grades all four halves: the notice renders (`.empty h3`), **no exec socket opens** (ordered after the notice, so the claim is non-vacuous), the **server refuses the dial anyway** (403 from `auth/routes.go:173`'s `RoleMember`), and the **contrast** — the admin on the same URL gets a mounted xterm, so the first assertion is not "the page never renders for anyone". F104 closed the gate; F114 closed its reach |

---

## 5. Counts

- **39 rows**: 20 components + 12 pages + `App.tsx` + `routes.ts` + `lib/format.ts` + the three
  `state/*.ts` modules + `api/client.ts`. Both tables are counted from their directories
  (`ls web/src/components/*.tsx | grep -v '\.test\.' | wc -l` → `20`;
  `ls web/src/pages/*.tsx | grep -v '\.test\.' | wc -l` → `12`) rather than from the previous table,
  which is how the two missing rows got found. (WP12's version had 33; the five rows WP13 added stayed,
  WP48 drops one — `SegmentedBar.tsx`, deleted outright by WP45 — and this pass adds two:
  `CreateMachine.tsx` and `NamespaceGrantPanel.tsx`, both of which shipped a component test and a
  journey leg and were missing from the table.)
- **Coverage, by the three states WP23 asked for**: **38 rows are `both`** (a component test and a
  journey), **1 is `component only`** — `live.ts`, whose reconnect-backoff timer surface no browser leg
  needs — and **0 are `journey only`, 0 are `neither`**. The count fell from two to one: `Drawer` was
  the second, on the claim that no leg opened it live, and WP90's `09-audit.spec.ts` third test does
  (see **G5**). Every surface in `web/src` with logic has a component test; the one without a journey is
  the residue, not the rule.
- **32 gaps are open** — and this bullet used to read *"0 gaps are open"*, which is the claim F145
  is about. The count is `python3 e2e/lib/coverage.py --gaps` on this tree, and each entry names its
  evidence in `e2e/COVERAGE.md`. The register's own G-numbers are not the same axis: those were
  *interactions no layer performed*, and all of them did close. What the grader reports is the other
  question — which components a leg mounts, drives and observes — and the answer is not "all of
  them": four navigation containers no leg clicks through, three mutating controls no leg acts on
  (Pause, Resume, Rollout) plus two more exercised without a consequence, three `TypeToConfirm`
  call sites that are gate-only and one `ConfirmDialog` write whose consequence is a value the leg
  already asserted, six visual encodings whose value is never checked (`chip-*`, `lv-*`, `dot-*`,
  `delta-*`, `aria-valuenow`/`max`, a path `d`, an inline width), one component asserted only as
  absent (`.toasts` — ten assertions, every one counting zero), one arm the fixtures cannot produce
  (Logs' container picker), two arms no leg forces or renders as that subject (App's session-error
  arm, the panel's member arm), three profiles no webServer starts, and one leg file whose every
  test skips. The two this register grew — **G12** (the wizard's in-flight submit gate and its
  success landing) and **G13** (M10's read-only exec gate unreachable in a browser) — have both closed
  since they were filed: G12's in-flight half by this branch's unit test (`242eea1`) and its landing
  half by **F109**'s spine fix (`da47efd`) plus leg 18's page assertion; G13 by **F114**'s carol
  fixture row plus leg 20 (`ed9be75`). The bullet one revision ago read *"2 gaps are open, and one of
  them is owned by nobody"* — a full cycle of the disease in one merge window: filed open, closed by the
  packages the register pointed at, and stale in the file that filed them before anyone marked it.
  **Closed since WP12: G12, G13** (this branch / `ed9be75`), **G5** (WP13's tests, WP45's wiring, **WP90's leg**), **G7, G8** (WP13/WP14's
  merges), **G10** (WP23), **G6**'s per-page half (WP51, re-verified here at all nine pages), **G1**
  (WP52, residual by WP55), **G4** (harness by WP50, leg by WP55), and — re-derived by WP48 at
  `505feaf` — **G2, G3, G9's live half and G11**. The previous version of this bullet read *"0 gaps
  remain fully open and 0 residuals are named"*; that was true of the eleven gaps as they stood and says
  nothing about the two the tree grew since.
- **76 journey tests** across **21 legs** in **3 browser projects** (72 across 20 before
  `wp-login-reach` added leg 21-login-form-auth-on, the auth-on login-form leg G4's re-scoped
  closure could never have had), **339 vitest tests** across **40
  files**, plus the Go suite at **79.6%** against a 70% gate.

---

## 6. The Go side, and the coverage gate

`make cover` gates at 70%. WP12's target documented the gate as applying to `internal/...` but ran
`go test ./...`; WP23 scoped the recipe to what the comment says. Measured on this branch, both ways:

| Scope | Command | Total |
|---|---|---|
| `./internal/...` | `make cover` (the gate's own scope) → `go test ./internal/... -count=1 -coverprofile=dist/coverage.out` | **79.6%** |
| `./...` | `go test ./... -count=1 -coverprofile=dist/coverage-all.out` | **78.8%** |

Both clear the gate. The per-package spread is why the number is quoted with its scope, and it moved
underneath the previous paragraph — `go test ./... -count=1 -cover`, re-run on this branch (the last
move was `internal/api` 82.4% → 82.7%, the F109/F115-F118 handler work; everything else held):

| Package | Coverage | Note |
|---|---|---|
| `internal/metrics` | 100.0% | |
| `internal/version` | 100.0% | |
| `internal/logx` | 96.4% | |
| `internal/auth` | 95.4% | |
| `internal/collector` | 91.3% | |
| `internal/lease` | 82.9% | |
| `internal/api` | 82.7% | |
| `internal/api/dto` | — | no statements — the DTOs are struct tags and field projections covered via `internal/api` |
| `cmd/cmxweb` | 71.6% | was 48.6% at `bf5adf9`; the wiring grew, it did not get tested |
| `internal/kube` | 66.1% | was 52.9%; M9's bundle, namespace set and RBAC triangle landed here |
| **`internal/store`** | **52.0%** | **was 93.8%** — see the note below |
| `machinetemplates` | 0.0% | no test files; `internal/kube/machine_test.go` gates its mirror of `deploy/machine-templates/` |
| `pen/2026-12-20-cmux-manager-web/proofs` | — | has test files, no statements — proof artefacts. The previous table omitted it although it was on the tree at `8832d76` — a row counted from `go test ./...`'s own output, not from memory |
| `web` | 0.0% | a `//go:embed` declaration with no functions |
| `api` | — | no test files — `openapi.yaml` plus its embed declaration |

**The gate is now measuring less than its number claims, and the number moved for a reason the gate
cannot see.** `internal/store` fell 93.8% → 52.0%, and that is not a regression: M7 landed the Postgres
driver, and its round-trip suite lives in `internal/store/postgres_integration_test.go` behind
`//go:build integration` and a `$CMXW_TEST_DSN` gate. With no DSN in the environment the file is not
compiled at all, so the package's 52.0% is the memory driver alone. Two consequences worth writing down,
because both cut against the paragraph this replaces:

1. **"The two low numbers are glue" is no longer true.** `cmd/cmxweb` rose to 71.6% and `internal/kube`
   to 66.1%; the lowest real number is now `internal/store`, which is the store package the driver landed
   in, not glue. The argument for gating `internal/...` and reporting the rest still holds — a `main.go`
   edit should not move the gate — but the reason it holds is no longer "the remainder is trivial".
2. **A 79.6% gate on a tree with two drivers means 52% of one of them.** The integration suite is the
   thing that would notice a driver divergence — and FOLLOW-UPS carried **F111** ("the postgres
   bulk read's ordering is pinned by nothing, so the two drivers can diverge silently") and
   **F112** (the default cap is smaller than any test set), both of which are exactly the class
   that file would catch. **Both are Closed now** — `wp-teststrength` (`3f3fb7a`, merged underneath
   this file's own re-derivation, which is why the paragraph still read "Open") landed F111's
   ordering contract as `TestPostgresNamespaceGrantsListForSubsContract` and gave F112 the seed it
   could fail on (`TestUserNamespacesPagination`). Running `make cover` without `$CMXW_TEST_DSN` is
   the honest default for CI, but this document should not report the resulting number as coverage of
   the store package. It is coverage of one of its two implementations.

   The follow-ups made the asymmetry concrete, and it is worth being precise about which one the
   integration suite would catch. **F111** is exactly the class `postgres_integration_test.go` exists
   for — it is the file that would notice, and the contract test landed in that class. **F112** was the
   *opposite* case and the more uncomfortable one: the guard was missing because the seed held three
   rows and any plausible cap exceeded three, so the integration suite would not catch it either — it
   would seed the same three rows against a real server and pass. The closure answered precisely that:
   the seed grew past any cap, so the test can now fail where it once could not. A coverage number
   cannot see either gap, which is the honest limit of quoting one.
