# Navigating the web UI

Status: **current against `main` @ `282ffe2`** · Written 2026-12-29 · Related: [api.md](api.md) (the wire contract) · [deployment.md](deployment.md) (auth modes) · [testing/matrix.md](testing/matrix.md) (what the suite asserts per screen) · [FOLLOW-UPS.md](FOLLOW-UPS.md) (the finding register this doc cites by number)

This is the operator-facing guide: what every screen is for, how to get around, and — the
part that takes the most explaining — **the behaviours that are correct but read as bugs**.
It is not [ux.md](ux.md), which is the design-time document (information architecture,
wireframes, interaction patterns) written before most of the app shipped; where the two
disagree, §9 lists the disagreements and the code wins.

**How this document was verified.** Every behavioural claim cites `file:line` in the tree
at `282ffe2`. Where a screen is described, it was looked at in a real browser: the repo's
own harness (`e2e/server.sh`, local profile, fixture cluster from `e2e/fixtures/kube.json`)
was started on `127.0.0.1:8123`, every page was walked in Chromium at 1440px and 390px, the
DOM text of each page was read, and the API was probed with `curl` against the same server.
Screenshots are not committed here because this tree's committed set under `e2e/artifacts/`
predates the current shell (last touched at `fa2b1cc`) — treat those images as stale.
Everything that could **not** be verified is marked *unverified* inline rather than written
as fact.

---

## 1. Getting in

The app serves one SPA from the Go binary (`web/embed.go`); there is no separate frontend
deployment. The auth mechanics live in [api.md §2](api.md) — this section is only "what do I
see and what do I do".

- **The login form** (`web/src/pages/Login.tsx`) is the practical path in. Username,
  password, `Sign in` — `POST /api/v1/login/local` (`client.ts:306`). Local users come from
  the auth Secret (`Secret/cmux-manager-web-auth`), so the form works when the IdP is down:
  that is its design purpose ("the always-working floor", api.md §2.3).
- **`Continue with SSO`** is a link, not a route: it points at `GET /login` (`client.ts:300`,
  `Login.tsx:73`), which answers **302 to freeidp** — observed on the local-profile server:
  `302 → https://10.10.111.140/authorize?client_id=…&code_challenge_method=S256…`.
  **F61 is Open**: a real Chromium cannot complete a sign-in through this issuer, so in a
  browser the SSO link dead-ends at the issuer and the form is the only path that completes.
  The e2e suite says the same in its own words (leg 21's header, `e2e/journeys/21-login-form-auth-on.spec.ts:34-37`).
- **The gate content-negotiates.** An anonymous *browser* navigation to `/` gets the shell
  (200, `text/html`) and therefore the form; an anonymous *XHR* to `/api/v1/*` gets the 401
  JSON envelope. Both observed on the same server. This is the F144 fix — before it, every
  anonymous navigation got raw JSON and the form was unreachable in a browser.
- **Intended-path memory.** A 401 on any API read remembers the path + query you were on and
  the login screen returns you there after signing in (`state/app.ts:78-83`, `Login.tsx:29-31`).
- **A failed identity read is not "signed out".** If `/api/v1/me` answers 500/503/offline, the
  shell shows an error panel with a retry instead of rendering the login form over a valid
  session (`App.tsx:105-116`, `state/app.ts:67-84`).
- **Session lifetime.** The fixture server issues `cmxweb_session` with `Max-Age=43200`
  (12 h — observed in the 428 response's `Set-Cookie`), `HttpOnly; Secure; SameSite=Lax`.

Cross-references: api.md §2 for the endpoints and error codes; deployment.md §6 for the
`auth.mode` knobs (`oidc | local | token | both | off | none`).

---

## 2. The shell

Described from the code and confirmed by DOM reads of every page (§"How verified" above).

- **Sidebar** (desktop ≥1024px, `App.tsx:226-259`): brand mark, then seven entries in the
  route table's order — Overview, Machines, Attention, Config & Keys, Secrets, Audit,
  Settings (`routes.ts:29-37`) — and a footer with your avatar initials, username and role.
  **The count badge is on Machines, not Attention** (`App.tsx:246`): it counts machines in
  the `needs` state, the same list the Attention page renders (`state/app.ts:133-141`).
  Observed: badge `1` next to Machines while `cmux-web-1` was in `needs`.
- **Topbar** (`App.tsx:263-292`): breadcrumbs on the left, a Search button in the middle
  (opens the palette; the `⌘K` kbd hint is hidden on mobile), and on the right the **live
  indicator**, the avatar, and **Sign out**. The indicator reads `live` / `connecting…` /
  `reconnecting…`; on reconnect the client backs off 3s→6s→12s→60s with jitter and re-fetches
  the session list once before resuming the stream (`state/live.ts:19`, `live.ts:131-150`).
  A 4403 (role denied on the live stream) stops it for good (`state/live.ts:126`); 4402 drops
  the resume token and reconnects cold (`state/live.ts:117-122`).
- **Breadcrumbs** (`routes.ts:50-66`): one crumb per section page; machine sub-pages chain —
  `Machines › <name> › Logs` / `› Terminal`; the wizard crumbles to its own title,
  `Machines › New machine`, never to a machine detail that was never provisioned.
  **Unknown top-level paths render no crumbs at all** (`crumbsFor` returns `[]`,
  `routes.ts:53-54`) — see quirk Q13.
- **Sign out** (`App.tsx:203-222`): `POST /api/v1/logout` ends the session server-side; a
  failed logout that is **not a 401** toasts the error and keeps you signed in, because the
  server never answered and the session may still be live. A 401 (session already gone) clears
  anyway. After signing out, the path you were on is remembered as the intended path.
- **Toasts** bottom-right (top-right on mobile, `styles/components.css:743`), auto-dismiss
  after 5 s (`state/app.ts:165`). Pages report write failures through them
  (`App.tsx:87-91`).
- **Error boundary** around the routed content (`App.tsx:144`, `components/ErrorBoundary.tsx`):
  a throwing page shows "This panel failed to render." plus its message and a Try again
  button; the shell and the live socket survive. Navigating to a different route resets it
  (`resetKey={location.pathname}`).
- **Theme**: light/dark, a segmented control on Settings (not in the topbar), persisted in
  `localStorage`, defaulting to the OS preference (`state/app.ts:18-37`, `Settings.tsx:104-115`).

### Command palette (⌘K / Ctrl+K)

`App.tsx:75-84` binds the global key; `CommandPalette.tsx` renders the sheet. It lists
**machines first (each with its state label), then the seven pages** — filtered by a
substring of the label, arrow keys + Enter, Escape or a scrim click closes
(`CommandPalette.tsx:32-50, 71-86`). The machine half reads the same live-patched store the
sidebar counts from, so a machine the table has lost never appears. Empty query state:
"No matches — the machine may still be starting."

Two limits worth knowing: the palette **cannot run actions** — ux.md promises
"restart orca-dev-0" from the palette; the shipped palette navigates only (Q18) — and it
carries **no machine-internal pages** (no Logs/Terminal items; `machineRoutes` is used only
for detail links, `CommandPalette.tsx:40-46`).

---

## 3. The pages, in navigation order

Twelve routed pages (the route table at `routes.ts:29-45` plus the machine sub-routes and the
wizard in `App.tsx:146-160`); `docs/testing/matrix.md` §1 carries the same twelve-row
inventory with per-state test coverage. `Users` (`pages/Users.tsx`) is a **section of
Settings, not a route** — deliberately, because two e2e pins own the route table and the
Settings grid (`Users.tsx:8-14`).

### Overview — `/overview` (the landing; also what any unknown path renders, `App.tsx:160`)

Four stat tiles — Machines / Needs input / Failed / Drifted specs — then the **Needs
attention** inbox and a **Fleet** grid (`pages/Overview.tsx:50-113`). The inbox lists
machines in the `needs` state with a relative time and a link to the machine; the Fleet grid
shows at most **12 cards**, with a `View all N machines →` link past that
(`Overview.tsx:99-109`). Loading: skeleton tiles and cards. Empty fleet: an explanatory
empty state ("the live stream patches this page without a refresh"). All data reads the
live-patched machines store; the initial REST fetch happens once
(`Overview.tsx:23-34`).

Note: the inbox row's timestamp is `m.startedAt` — when the machine started, not when it
entered the state (Q8).

### Machines — `/machines`

The fleet list, **grid or table** (`seg` toggle, default grid), a client-side text filter
(name/node/runtime), a state dropdown, and a sort dropdown (`pages/Machines.tsx:124-157`).
Observed state options: `all, running, needs, idle, paused, failed, starting`
(`Machines.tsx:32`). Every card and every row carries a **Tear down** button
(`Machines.tsx:206-213, 252-256`) — see §4 on destructive actions. `New machine` links to
the wizard. Filtering and sorting run locally so the list never re-sorts mid-scroll
(`Machines.tsx:56-68`). Empty states are distinct: "No machines yet" (fleet is empty) vs
"No matches" (filter matched nothing, `Machines.tsx:189-199`).

### New machine — `/machines/new` (the wizard)

One form, not a multi-step wizard (`pages/CreateMachine.tsx`): name, namespace (pre-filled
from your grant set), runtime toggle (cmux/orca), image (pre-filled with the template's
pinned default and following the toggle while it still holds that default), owner (pre-filled
with your username), and four read-only "Template spec" fields — cpu `500m`, memory `1Gi`,
storage `20Gi`, key `cmux-ssh-key` — shown because the spec names them, **traveling
read-only and not sent** (`CreateMachine.tsx:38-43, 251-270`). The name is checked
client-side against a DNS-label grammar and the reserved segment `new` before the round trip
(`CreateMachine.tsx:66, 113-145`); a 409 names the machine that already exists and links to
it (`CreateMachine.tsx:277-282`). Success navigates to the machine's detail page — which
resolves a StatefulSet name to the pod its set owns, so the wizard lands on `name-0`
(`CreateMachine.tsx:161-164`; server side, `internal/api/sessions.go:234-244`).

### Machine detail — `/machines/:name`

The deep view (`pages/MachineDetail.tsx`). Header: machine name + status dot + Logs/Terminal
buttons. Then six cards (`MachineDetail.tsx:233-354`):

| Card | What it shows |
|---|---|
| **Resources** | cpu and memory meters (used/limit), a net r/w row, the requests/limits line |
| **Trend · 1h** | cpu and memory sparklines over 1 h at 60 s step |
| **Image & spec drift** | image tag/digest, then the committed→live diff per drifted field |
| **Events** | the last 20 Kubernetes events, relative time + reason + message (`:548-571`) |
| **Access** | ssh, pod IP, node, owner refs, mounted secret fingerprints |
| **Lifecycle** | Restart / Rollout / Pause (or Resume when paused) — each through a confirm dialog showing the server-computed plan |

Below the grid: a **Machine access** card (admin-only surface — `MachineDetail.tsx:356-420`).
It shows the `cmux.io/owner` stamp with an admin-only **change…** form (type-to-confirm on
the machine name), and for an admin a **reachability** derivation: every admin (unscoped)
plus every account whose grant set names the machine's namespace, derived from the admin-only
user list (`MachineDetail.tsx:494-546`). The page says it plainly: reassignment moves the
stamp, **access is the grant set** and is managed in Settings.

Degradation is per-panel: stats/metrics/drift/owner reads that fail render `null` and their
card degrades on its own; only the session read itself takes the page to an error panel
(`MachineDetail.tsx:109-134`). A down Prometheus shows a `DegradedPanel` ("Metrics proxy
degraded: … Values below may be stale") on Resources/Trend — observed on the local harness,
which has no Prometheus at 127.0.0.1:9090.

### Logs — `/machines/:name/logs`

Tail-then-stream (`pages/Logs.tsx`). The REST tail (500 lines, `Logs.tsx:30`) paints first —
it works even with the stream down — then `/ws/logs` appends live lines while **Follow** is on
(`Logs.tsx:144-147`, on by default). The Follow button toggles `◉ Following` / `○ Paused`.
The stream reconnects every 3 s; an `end` frame (pod replaced / log truncated / idle) stops
following and stops reconnecting (`Logs.tsx:111-116`). The tail and the stream report their
failures in **separate slots** above the table, which stays up once content exists
(`Logs.tsx:170-176`). Empty: a "Silent container" state. **The container picker only exists
when a pod has more than one container** — Q5.

### Terminal — `/machines/:name/terminal`

xterm.js over the WebSocket exec bridge, lazy-loaded so the terminal stack stays out of the
initial bundle (`pages/TerminalPage.tsx:28-30`). The bar carries the machine and the
`ws/exec · host:port` hint plus known-hosts guidance when the connect read answers it.
A `read-only` role gets a notice instead of a keyboard (`TerminalPage.tsx:187-195` —
observed for the fixture's read-only account); the server drops that role's keystrokes
regardless, so the notice is UX, not the gate.

Sessions are **resumable**: the hub mints the session and the exec frame's `pid` *is* the
session's durable id; the page persists it in `sessionStorage` so a reload re-attaches
(`TerminalPage.tsx:8-17`, `components/Terminal.tsx:147-161`). The shell runs under tmux
server-side, so a closed tab drops a viewer, not the shell (api.md §13.3). Close codes are
verdicts, not blips: 4401/4403/**4409** print the reason once and **do not retry**; a 1006
whose dial never opened prints "the machine is gone or the exec route is closed" once;
anything else reconnects in 3 s (`Terminal.tsx:181-214`).

**There is no tab UI on `main`**: one machine has one terminal, addressed by the hub's
(subject, machine) key. A second concurrent terminal for the *same* subject — a second
machine, or a second browser identity — is a second session, and §14 caps a subject at
**2 in-flight exec sessions** (`internal/api/ws.go:113`, `internal/api/exechub.go:626-627`;
api.md §14's table). A third gets **4409**, printed once, no retry (Q2). Multi-terminal
tabs are mid-flight on `wp-terminal-tabs` — see Q2's "pending" note.

### Config & Keys — `/config`

Cluster-wide config, three tabs (`pages/ConfigAndKeys.tsx:25-46`):

- **Environment** — the shared `ade-agent-env` key/value table with per-row Edit
  (`ConfigAndKeys.tsx:48-152`). Writes carry `If-Match` on the resourceVersion, so a stale
  editor loses the race and gets "Conflict — someone else saved first. Re-read and retry."
  (`ConfigAndKeys.tsx:66`). A save whose result says `restartRequired` toasts
  "— restart required" (`ConfigAndKeys.tsx:84`).
- **Files** — the config-file mount (agents.md et al): a list, a textarea editor, and
  **type-to-confirm on the file name** before Save enables (`ConfigAndKeys.tsx:154-289`).
  The editor states the mount's path, whether it persists across replacement, and writability.
- **Machine keys** — per-machine SSH authorized keys (machine dropdown) and a
  **type-`regenerate`-to-confirm** host-key rotation, warned with "clients will see a
  host-key change on next connect" (`ConfigAndKeys.tsx:292-408`).

There is no per-machine config tab on this page and no per-machine config anywhere in the
shipped UI — the machine's own config is visible read-side on its detail page (drift card);
ux.md's per-machine Config/Secrets tabs did not ship (Q17).

### Secrets — `/secrets`

The audited key ledger (`pages/Secrets.tsx`). Rows are built client-side from every machine's
detail read (capped at **50 machines**, `Secrets.tsx:61` — Q14): machine, key name,
fingerprint (only ever a fingerprint — the value never lives in the store), and a **Reveal…**
button. Reveal opens a dialog requiring a **reason of at least 8 characters**
(`Secrets.tsx:34`, `226-228`); the reveal is audited with that reason. The value shows with
a **live countdown** ("blanks in Ns") and a draining meter, then blanks itself — the window
is the server's `expiresIn`, defaulting to 120 s when unparseable (`Secrets.tsx:98-108`).

### Audit — `/audit`

The append-only trail (`pages/Audit.tsx`). Filter inputs for actor and action; 50 entries per
page with a cursor (`Load older`), deduplicated across pages (`Audit.tsx:41-47`). A row's
`+` opens a **side drawer** with the entry's id, request id, idempotency key, the recorded
before/after, and the user agent (`Audit.tsx:117-149`). The drawer closes on Escape, the ✕,
or a scrim click, and returns focus to the trigger (`components/Drawer.tsx:21-37`). Machine
column links to the machine's detail page. Observed actions from a working session:
`login.local`, `session.scale`, `sessions.delete`, `exec.attach`, `exec.detach`.

### Settings — `/settings`

Three cards plus two sections (`pages/Settings.tsx:34-101`):

- **You** — username, role, source, token count.
- **Appearance** — the light/dark switch.
- **This deployment** — version + short commit, and the metrics-proxy health
  (`up` / `degraded` / `unreachable`). **On a healthy proxy this reads `unreachable` even
  though the proxy is up** — Q9.
- **Namespaces** (your own grants, `components/NamespaceGrantPanel.tsx`) — read-only rows for
  a member (the grant routes are `x-role: admin`); for an admin, a grant form and
  remove-with-type-to-confirm.
- **Administration** (admin only — `Settings.tsx:93`, `pages/Users.tsx:67`) — the account
  table (username/source/role/tokens/namespaces) with a **Manage** view per account: role
  change through a dry-run/confirm dialog, the same grant panel for that account, and API
  tokens — issuance shows the cleartext **exactly once** ("stored hashed, never re-revealed"),
  revocation is type-to-confirm on the token id. **There is no create-user here by design**:
  an identity exists only once it has authenticated or been listed in the auth Secret
  (`Users.tsx:16-18, 151-155`). A member never sees this section at all (verified: the
  member account's Settings has no Accounts table, and the member never issues the
  admin-only read).

---

## 4. Destructive actions and the confirm protocol

Two tiers, both deliberate:

1. **Confirm dialog** (`components/ConfirmDialog.tsx`) — Restart, Rollout, Pause, Resume,
   secret reveals, role changes. The dialog shows the **server-computed plan** (before/after
   per field plus `side effect` lines, `MachineDetail.tsx:63-72`) and its Confirm button is
   disabled only while the plan is still loading. Escape or a scrim click cancels.
2. **Type-to-confirm** (`components/TypeToConfirm.tsx`) — machine teardown (the machine's
   name), config-file save (the file name), host-key regeneration (the word `regenerate`),
   token revocation (the token id), namespace-grant removal (the namespace). The submit
   button stays disabled until the typed phrase matches exactly; the input and label turn
   green on match.

**The 428 is the protocol, not a failure.** A gated write — e.g. a bare `DELETE
/api/v1/sessions/{id}` — answers `428 dry_run_required` with the plan in the error details;
the client catches that one code and replays once with `?dryRun=true` under the **same
Idempotency-Key**, and the user's Confirm click replays again with `?confirm=true` under the
same key (`api/client.ts:231-249`; api.md §1.7/§4.7). Observed end-to-end on the harness:
bare DELETE → 428 with a plan whose side effects include "the machine's tmux sessions die
with the pod" → confirmed DELETE → 204. The key is minted once per logical operation, which
is what makes a double-clicked confirm one execution, not two (`client.ts:216-220`).

So a user watching the network panel, or reading an API doc, who sees a 428 has seen the
gate asking for the confirm replay — and a torn-down machine that **stays in the list for a
few seconds afterwards** is the pod lingering in Terminating; the UI filters the torn-down id
locally until the server's own delete lands (`Machines.tsx:94-111`).

---

## 5. Visual encoding

- **Status is colour + glyph + label, never colour alone** (`components/StatusDot.tsx`,
  `styles/components.css:232-264`): ● green Running · ◐ accent Starting · ⚡ amber Needs
  input · ⟳ grey Idle · ◌ grey Paused · ✕ red Failed · `?` grey Unknown. The state the API
  reports is mapped through `uiState()` (`StatusDot.tsx:26-57`): `CrashLoopBackOff` renders
  **Failed**, and so do `ImagePullBackOff`/`Pending`/`ContainerCreating` as **Starting**;
  `Suspended` is Paused; `Terminating`/`Succeeded`/`Completed` are **Idle**; anything
  unrecognised is Unknown.
- **The `needs` state is a pod condition, not a pod phase**: a machine is `needs` when its
  pod carries `cmux.io/NeedsInput: True` (`internal/api/sessions.go:1121-1150`). Nothing else
  in the UI produces attention items (Q8).
- **Meters** turn ok < 70%, warn < 90%, crit ≥ 90% (`components/Meter.tsx:19`) — but the
  machine **cards** pin their bars to the accent colour and draw **requests, not usage**
  (`MachineCard.tsx:20, 47, 52`: usage is not on the list wire). A full violet bar on a card
  is not an alarm; the alarm lives on the detail page's meters.
- **Sparklines** draw the older window in ink and the recent quarter in accent with a dot at
  the latest point (`components/Sparkline.tsx`); fewer than 2 points renders an empty svg.
- **Caveat — most of this is not asserted by the e2e suite.** `e2e/COVERAGE.md`'s Axis-3
  table grades 19 content encodings and only 9 are asserted: StatusDot's tone class, Meter's
  `aria-valuenow` and inline width, Sparkline's path `d`, Chip's tone class and UsersAdmin's
  role chip are all **unasserted** (the Meter/Sparkline rows say so plainly; LogRow's `lv`
  and StatTile's `delta` are CSS-only with no accessible surrogate). A rendering regression
  — a wrong tone, a flat sparkline — may ship green. Component tests (vitest) exercise the
  components, but "tests that don't drive a component aren't coverage" applies to the
  browser layer too.

---

## 6. Mobile and narrow behaviour

One breakpoint system, confirmed in CSS (`styles/app.css:374-402`,
`styles/components.css:137, 454, 743, 824`):

| Width | What changes |
|---|---|
| **768–1023px** (tablet) | the sidebar collapses to a 64px icon rail (labels, brand text, footer hidden); no other change |
| **<768px** (mobile) | the sidebar is **gone** — there is no hamburger and no drawer to open it (the `.sidebar.is-open` CSS has no writer in `web/src`; ux.md's drawer was designed and never wired); the **bottom tab bar** appears; breadcrumbs hidden; the palette becomes a bottom sheet; toasts move to the top; `.stacks` tables (Attention, Config, Secrets) reflow into labelled blocks per row |

The tab bar carries exactly four destinations (`routes.ts:20-36`, `App.tsx:301-315`):
**Over · Mach · Attn · You** — Overview, Machines, Attention, Settings. Verified at 390×844.
What is lost at 390px, by construction: **Config & Keys, Secrets and Audit are not reachable
from the tab bar** — they remain in the URL, and the command palette's machine entries still
work, but there is no navigation chrome to them on a phone. Also hidden: the breadcrumbs, the
`⌘K` hint in the search button, the sidebar's identity footer and the needs-count badge.

---

## 7. Keyboard and shortcuts

What exists on `main` (verified against the code; the palette leg was driven in a real browser):

| Keys | Where | What |
|---|---|---|
| `⌘K` / `Ctrl+K` | global, any signed-in page | open/close the command palette (`App.tsx:75-84`) |
| `↑` `↓` | palette | move the selection (`CommandPalette.tsx:71-86`) |
| `Enter` | palette | navigate to the selection |
| `Esc` | palette, confirm dialog, drawer | close (`CommandPalette.tsx:82`, `ConfirmDialog.tsx:42`, `Drawer.tsx:26-31`) |
| `Tab` | dialogs, drawer, palette | standard focus order; focus moves into the dialog on open and returns to the trigger on close (`Drawer.tsx:21-37`) |
| any keys | terminal | typed into the shell — but **only for member/admin**; a read-only subject's keystrokes are dropped server-side (OQ-1, api.md §13.3) |

What does **not** exist: no in-terminal keyboard shortcut for detaching or closing (the bar
shows no controls — ux.md's `⧉ ⟳ ↓ ✕` terminal toolbar did not ship), no copy shortcuts on
the connect rows, and no `g`-style vim navigation. The Machines page filter is a plain
textbox; the search button in the topbar is mouse/tap-only (it opens the palette, which
takes over from there).

---

## 8. The quirks — behaviours that are correct but read as bugs

The list the user actually asked for. Each item says what you will see, why it is the designed
behaviour, and how it was verified.

**Q1 — SSO dead-ends in a real browser (F61, Open).** `GET /login` 302s to freeidp
(verified: `302 → https://10.10.111.140/authorize?…`), and a real Chromium cannot complete
the sign-in through this issuer — the issuer's deferred form-action check aborts the
cross-origin final commit. The **local form is the path that works**, and it works in every
auth mode because the gate content-negotiates (F144). Register entry: FOLLOW-UPS F61;
e2e leg 21 exists precisely because of this. Do not read a failed SSO hop as an outage.

**Q2 — The terminal is one per machine, and the cap is 2 sessions per subject.** On `main`,
`?tab=` does not exist: a machine's terminal is a single resumable session keyed by
(subject, machine) (`TerminalPage.tsx:8-17`). §14 caps a subject at **2 in-flight exec
sessions** (`ws.go:113` `wsExecLimit = 2`; counted at session creation, not per socket,
`exechub.go:626-627`; api.md §14's table: "a third session per subject is the 4409"). A
third concurrent terminal — a third machine in another tab — closes with **4409**, and the
client prints `session closed (4409) — … — not retrying` **once** and stops
(`Terminal.tsx:198-201`); this is deliberate: retrying a permanent verdict runs overnight.
An empty-label dial is simply the bare dial — the hub's own key rejoins the machine's session.
Sessions are reaped by the hub after **5 minutes with no socket attached** (`exechub.go:707`)
— the tmux shell on the machine survives; the manager's stream and the slot go.
*Pending:* multiple named tabs per machine (`?tab=<label>`, label `[a-z0-9-]{1,16}`, refused
outside that shape with **4400**) are implemented on the `wp-terminal-tabs` branch
(`internal/api/ws.go:69` there; `web/src/pages/TerminalPage.tsx` WS1 header) but are **not
on `main`** at `282ffe2`. Verify the branch's merge status before trusting this paragraph
against a deployment.

**Q3 — 428 on a destructive action is the confirm protocol.** See §4. A raw `DELETE` answer
428 `dry_run_required` before the confirm replay; the client's write() swallows exactly that
code and replays the plan (`client.ts:231-249`). Observed: 428 → 204. A user who sees a 428
in devtools is seeing §1.7 working.

**Q4 — "Not yours" is a 404, never a 403.** An operator probing a machine that exists but
is outside their grant set reads `no session named "<id>"` / `not_found` — for a machine that
is right there. This is the **enumeration-oracle ruling**: a 403 on a `{id}` route would
confirm the machine exists and leak which namespaces hold sessions, so only the *list* route
may say "not yours" (`internal/api/sessions.go:59-64, 167-176`; api.md §4.1). Verified
end-to-end: the member account (grants: one namespace) got an **empty list** for the fixture
cluster and **404 `not_found`** on a machine in a foreign namespace, on both the pod spelling
and the StatefulSet spelling; the admin-only user list returned 403 (the list route's half
of the ruling). The same shape holds for the owner pair and the terminal rows
(api.md §4's owner rows, `client.ts:528`).

**Q5 — The container picker is absent on single-container pods.** The Logs page renders the
container dropdown only when the pod reports **more than one** container
(`Logs.tsx:155`). The e2e fixture's pods have one container each (observed:
`/containers` for `cmux-api-2` returns a single `cmux` entry), so on any single-container
machine the picker is not missing — it is suppressed, and `e2e/COVERAGE.md` gap G1 records
that the arm has never rendered in the suite. If you expect a picker and see none, the pod
has one container.

**Q6 — Pausing a machine (replicas 0) kills its tmux sessions.** The pod goes, and the pod
takes the tmux server with it. The UI says so in two places: the pause confirm dialog carries
"Replicas 0 kills the machine's tmux sessions — hibernate takes the pod, and the pod takes
the server." (`MachineDetail.tsx:462-464` — captured in the live dialog), and the teardown
panel hints "the tmux sessions die with the pod" (`Machines.tsx:165`). The server's dry-run
plan says the same as a side effect (observed in the 428 plan). The PVC and `~/workspace`
survive; `$HOME` and the running shells do not (README's machine-states table).

**Q7 — The tear-down leaves the machine visible for a few seconds.** DestroyMachine deletes
the StatefulSet while the pod lingers in Terminating; the UI removes the row locally and
keeps filtering the torn-down id out until the server's delete lands, because a live snapshot
during that window would bring the machine back with the toast gone
(`Machines.tsx:94-111`, F100/F101). If a torn-down machine reappears on a *later* reconnect,
that is the known residue: §13.1's live stream carries no delete delta.

**Q8 — "Needs attention" is one condition and one timestamp.** The inbox is exactly the
machines whose pod carries `cmux.io/NeedsInput: True` (`app.ts:133-141`,
`sessions.go:1121-1150`) — there is no drift or idle row in the shipped inbox, unlike ux.md's
wireframes, which show drift and idle items. And the row's time is `startedAt` — when the
machine started, not when it began waiting (`app.ts:139`; `Overview.tsx:81-83` renders it
with the full timestamp on hover). The badge on the sidebar, the Attention page's heading
count and the inbox can never disagree because all three read the same derived list
(`Attention.tsx:3-7`).

**Q9 — Settings says "metrics proxy: unreachable" on a healthy deployment.** The health
probe queries `prometheus_build_info` (`Settings.tsx:29`), but the metrics proxy's allowlist
matches the **exact query string** — `LookupExpr`/`Validate` (`collector/allowlist.go:97-100, 173-181`)
— and the allowlisted name is `build_info` with expression `cmxweb_build_info`
(`collector/queries.go:185-188`). Verified against the running server:
`/api/v1/query?query=prometheus_build_info` → **422 validation_failed** ("not on the
allowlist"), and the page's only catch is `e instanceof Error` (`Settings.tsx:31`), which
turns the 422 into the `unreachable` label and an error panel — regardless of the proxy's
actual health. A machine whose Prometheus *is* up still shows this. (Unverified against the
live deployment's own Prometheus; the 422 was observed on the local harness, where the
allowlist rejection precedes any upstream call.)

**Q10 — The machine cards' meters are requests, not usage.** Card bars are pinned to the
accent colour and drawn at a fixed fraction of the limit — cpu at 45% when a cpu limit
exists, 50% otherwise; memory at request/limit — because usage is not on the list wire
(`MachineCard.tsx:20, 44-55`, comment "usage not on the wire; limit bars only"). Actual
utilisation is the detail page's Resources card (real stats) and its Trend sparklines
(metrics). A "full" violet bar on a card is the limit, not the load.

**Q11 — The live indicator can stay on `reconnecting…` behind a working UI.** The topbar's
indicator reflects only the live WebSocket's status (`App.tsx:280-282`); when the stream is
denied (4403) the client stays put (`state/live.ts:126`), and when it simply cannot connect
it backs off indefinitely (`state/live.ts:131-150`) — while every REST-backed page keeps
rendering from the one snapshot it fetched. Observed on the harness: the indicator sat on
`reconnecting…` while the fleet grid was fully populated.
Restored data does not imply the stream is up, and the reverse.

**Q12 — The Machines filter is client-side; the API can filter server-side.** The dropdown
filters the *loaded* list locally (`Machines.tsx:56-68`) — and the bootstrap `listSessions()`
call passes no limit or cursor (`Overview.tsx:27`, `Machines.tsx:50`, `Attention.tsx:30`;
observed: the endpoint pages at `limit` with a `nextCursor`, so a fleet past the server's
default page is not in the store at all). On a large fleet: the filter, the counts and the
Attention badge see only what was loaded, and nothing paginates. Verified the pagination
shape by curl (`?limit=2` → 2 items + `nextCursor`); the server-side `?filter=state=needs`
works and is simply not used by the UI.

**Q13 — Any unknown URL renders the Overview with no breadcrumbs.** The router's catch-all is
`<Overview />` (`App.tsx:160`), so `/typo` looks exactly like the landing page — and
`crumbsFor` returns `[]` for a path that is not in the route table (`routes.ts:53-54`), so
the crumb trail is empty. A 404-style page does not exist; the route table is the only
source of truth for both.

**Q14 — Secrets only sees the first 50 machines.** The ledger is built from
`ids.slice(0, 50)` machine detail reads (`Secrets.tsx:61`), with no indicator that the fleet
is larger. Beyond 50 machines, keys mounted on later ones are silently absent from the
ledger (the machines' own detail pages still show their secret refs). Unverified above 50
machines — the fixture has 3 — but the cap is in the code path.

**Q15 — The wizard's "Template spec" fields are read-only decoration.** cpu `500m`, memory
`1Gi`, storage `20Gi`, key `cmux-ssh-key` render in disabled-looking inputs and are **not
part of the request body** (`CreateMachine.tsx:160` sends namespace/template/image/owner
only; the fields are marked read-only and hinted "they travel read-only",
`CreateMachine.tsx:251-270`). Editing them in devtools would change nothing — the wizard
names what v2 3.1's spec lists, and the wire carries what the server accepts today.

**Q16 — The terminal's "session" line is an identity, not a process.** After an attach the
terminal prints `attached · session <id>` (or `rejoined · session <id>` after a drop) — the
id is the hub's terminal-session row, stable across every reconnect and every tab
(`Terminal.tsx:147-161`; api.md §13.3 "pid is the session's id"). It is not a pid on the
machine and it is not something `ps` will show. This wording was itself a fix (M10): the old
build printed "pid …" as if it were a process.

**Q17 — Machine sub-pages are links, not tabs, and there is no per-machine Config/Secrets.**
The machine detail page's Logs and Terminal buttons are plain links to sibling routes
(`MachineDetail.tsx:215-223`); ux.md's tab strip (Overview · Logs · Terminal · Config ·
Secrets · Metrics) never shipped — the only `Tabs` component in the app is Config & Keys'
three local tabs (`ConfigAndKeys.tsx:32`), and "Metrics" exists only as the Trend card.
Per-machine secrets are visible as fingerprints on the detail page's Access card; per-machine
config editing does not exist in the UI at all.

**Q18 — The palette navigates; it does not act.** ux.md promises the palette runs actions
("restart orca-dev-0"); the shipped palette is navigation only — pages and machine detail
links, no machine-internal pages, no actions (`CommandPalette.tsx:32-50`). Actions live where
the machine lives: the detail page's Lifecycle card.

**Q19 — Access rows display; the copy affordances live elsewhere.** ux.md's
"copy-what-you-need" pattern is only partly shipped: the Access card's ssh/ip rows are
selectable text with no copy button (`MachineDetail.tsx:308-330`). The app's copy buttons
are the revealed secret's value (`Secrets.tsx:137-142`) and the fingerprint chip's `⧉`
(`components/Fingerprint.tsx:21-36`). The machine card's `⇥ open` chip links to the
terminal — and renders **only when the list's connect info carries an ssh string**
(`MachineCard.tsx:63-67`), so a machine without `connect.ssh` has no terminal link on its
card even though the terminal route itself would resolve it.

**Q20 — The terminal bar shows no size or attach controls.** ux.md's terminal wireframe has
`○ attached ⧉ 80×24 ⟳ ↓ ✕` and a font control; the shipped bar is machine name plus a
`ws/exec · host:port` hint with a known-hosts note (`TerminalPage.tsx:180-186`). Resizing
happens automatically (FitAddon + ResizeObserver, `Terminal.tsx:221-229`); there is no font
size control and no manual disconnect — closing the tab is the disconnect, and the tmux shell
keeps running for the next attach.

---

## 9. Where ux.md disagrees with what shipped

ux.md (its header says "Last updated: 2026-12-17", status "draft for review" — either way it
predates the shipped app and is **design-time**, not a usage guide). The shipped UI keeps the
spirit — colour+glyph+status, type-to-confirm for the destructive tier, skeletons not
spinners, per-panel degradation, distinct empty states, the palette — and departs in these
places. The code wins; this table is for the reader who has ux.md open.

| ux.md says | What shipped on `main` |
|---|---|
| Sidebar collapsible to a 64px icon rail you can toggle; hamburger + full-height drawer on mobile | The rail collapses automatically at 768–1023px with no toggle; on mobile the sidebar is simply absent — no hamburger, no drawer (§6) |
| Machine detail has a tab strip: Overview · Logs · Terminal · Config · Secrets · Metrics | Two link buttons (Logs, Terminal); no per-machine Config/Secrets/Metrics tabs (Q17) |
| Palette searches machines, jumps to screens, **and runs actions** | Navigation only (Q18) |
| Overview wireframes show drift and idle rows in the attention inbox, a "[Mark all read]" control, and a mobile `All 4 →` link | The inbox is `NeedsInput`-condition machines only; no read/unread concept exists in the code; the header link is "All machines" (`Overview.tsx:67`) |
| Every metric links to its Prometheus query; every machine row links to Grafana | No such links exist in `web/src/pages` (grep: no Grafana or Prometheus links in any page). Settings' hint text *mentions* Grafana links on the machine pages (`Settings.tsx:81-82`) — that sentence describes a feature that is not there |
| Connect strings shown with a copy button | Selectable text, no copy button on the Access card (Q19) |
| Terminal bar with attach state, size readout, download, close, font control | Bare bar: name + connect hint (Q20) |
| "Status as colour and shape": ● running, ⚡ needs input, ⟳ idle, ◌ paused, ✕ failed | Shipped — with ◐ starting and `?` unknown added, and the mapping is broader than ux.md assumes (§5: CrashLoopBackOff → Failed, Terminating → Idle) |
| Reconnecting indicator "says so, with the backoff countdown" | The indicator says "reconnecting…"; the backoff target is stored (`liveStore.nextRetryAt`, `live.ts:138`) but never rendered (`App.tsx:280-282` ignores it) |
| ux.md's screen inventory is 11 screens + login | 12 routed pages, with Users as a Settings section rather than a screen, and no Metrics screen |

ux.md is materially stale as a guide to using the app — but it remains an accurate record of
the intended design, which is why this doc cross-references it instead of replacing it.
Whether to mark it superseded is a call for the docs owner, not made here.

---

## 10. What this doc does not claim

- **Visual fidelity.** Layouts were confirmed by DOM reads and screenshots at 1440×900 and
  390×844 in a headless Chromium with a minimal font environment (no system fonts on this
  host — text rendered as blank glyph boxes in the captures, so read the *structure*, not
  the typography, from any screenshot).
- **The live deployment** at 10.10.111.144 was not touched; every observation is against the
  local harness server on the fixture cluster.
- **`wp-terminal-tabs` behaviour** is described from that branch's tree, not from `main`;
  Q2 says which is which.
- The e2e suite's own coverage claims are summarised from `e2e/COVERAGE.md` and
  `docs/testing/matrix.md` as they stand at `282ffe2`; both files re-derive their numbers
  per wave and may have moved since.