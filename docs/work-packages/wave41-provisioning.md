# Wave 41 — M9 provisioning and M10 the persistent terminal engine

**Base for the wave: `main` @ `086e2d3`.** The contract is [`../plan.md`](../plan.md) §9's rows for
**M9** (line 448) and **M10** (line 449), read against §8.1's D4, D5, D6, D8 and Q4. M8 is not a
premise of this wave: **WP101 is still in flight** on `wp101-api-tenancy`, and WP102/WP103 are
queued behind it — so every package below is specified twice: once against the tree as it stands,
and once against what wave 40 will have merged. Each package says, explicitly, **which wave-40
owned files it still collides with** and therefore what it must wait for. Wave 40's own rule
governs the whole shape: `web/src/**` has **one owner per wave**.

The line numbers below were re-verified against the tree before this file was written, and three of
the planner's citations did not survive that pass — C2, C3 and C9 are the corrections. Wave 40
taught us not to trust a plan's citations; this wave should not trust its own spec's either.

| The claim | Verified at |
|---|---|
| `var wsExecCommand = []string{"/bin/sh"}` | `internal/api/ws.go:135` — **exact** |
| `wsConn.write`'s write mutex | `internal/api/ws.go:176` — **exact** (`mu sync.Mutex` declared `:169`, taken `:177`) |
| `wsExecID()` mints `exec_<hex>` per socket | `internal/api/ws.go:504` — **exact** |
| `wsLiveRegistry` / `wsLiveResume` | `internal/api/ws.go:1245` / `:1252` — **exact** |
| `wsCloseResumeRejected = 4402` | `internal/api/ws.go:68` — exact |
| `wsExecLimit = 2` | `internal/api/ws.go:114` — the plan cites **`:113`**, which is the `const (` line. One-line drift → **C2** |
| `handleWSExec` | `internal/api/ws.go:338` — **exact** |
| `cache.go` lister block | `internal/kube/cache.go:214-236` — **six** accessors (pods 214, services 218, configMaps 222, events 226, pvcs 230, statefulSets 234). The plan's `:214-226` covers four → **C1** |
| `c.cfg.Namespace` coupling across the package | `cache.go` **8**, `write.go` **6** (lines 55, 77, 135, 149, 219, 326), `client.go` **1**, `informers.go` **0** → **C9** |
| `deploy/machine-templates/`, `internal/kube/machine.go` | neither exists; `internal/kube/` holds `cache.go client.go informers.go write.go` + four tests. Both are new |
| `POST`/`DELETE /api/v1/sessions/{id}` | `api/openapi.yaml:509` carries **`get:` only** — the routes are genuinely new. But see **C3** |
| The e2e fake's capabilities | `e2e/fake-kube-api.mjs` (499 lines) answers **LIST/GET/watch from `fixtures/kube.json` only** — no write verbs, no SPDY `pods/exec` → **C6**. (`:130`'s `verbs: [get list watch create update patch delete]` is the discovery document, not a handler.) |
| `web/src/api/client.ts` header counts | `:3-4` — "the spec's 49 paths / 51 operations … and the §3 index's 39 rows" — **exact** |
| The pause copy | `web/src/pages/MachineDetail.tsx:335` — `'Scaled to zero: the machine pauses until resumed.'` (the draft cited `:334-335`; the string is on 335 alone) |
| Highest existing WP number | `docs/work-packages/README.md` carries **WP103** as its highest id (the draft said WP98); wave 40 pre-allocated **WP99–WP103**; `WP104`+ appears nowhere in `docs/` |

**Numbering is pre-allocated: WP104–WP108.** No id at or above 104 is in use. Two agents must not
assign numbers by counting; the wave file and the README row are the only sources.

## Status

| Package | Branch | Base | State | Tip |
|---|---|---|---|---|
| WP104 — M9 cluster core | `wp104-provision-core` | `main` @ `1acd332` | **merged `5949179`** (tip `925cb43`) — 23 files, +2499/−284: the namespace set across cache/write/informers, the machine bundle, the RBAC triangle, `CMXW_KUBE_NAMESPACES` with the Q4 degenerate default, the `machinetemplates/` embed package and its justified Dockerfile COPY. Two defects the tests caught in inherited code (the `.tmpl`-only trim; the licenses harness's package set) and one spec prediction refuted — mutation 4's "render-check must still pass" dies, and the gate was right. C8 deferred to a cluster check | — |
| WP105 — M10 the exec hub | `wp105-exec-hub` | `main` @ `1acd332` | **merged `81cd845`** (tip `f2c09bf`) — four files, +821/−110, two commits (implementation, then fixture hygiene: hold-gate release + hub drain under `t.Cleanup`, without which a `t.Fatalf` left a zombie session in the global hub answering later resolves). `pid` is the `ts_` row id, the argv is `tmux -L cmux-<appuser> new-session -A -s <name>` with `history-limit 20000` set via a `-f` config guarded on `[ -r ]`, and the limit counts sessions, not sockets. Verified on the branch and re-verified on the merged tree: build 0, api+dto suites 0, `make -s lint` exit 0 `0 issues.`. All four spec mutations run, each compiled, each failing the named test |
| WP106 — the API surface | `wp106-provisioning-api` | after WP101 + WP105 merge | **merged `fc8bad0`** (tip `7b9fc84`) — 13 files, +1669. The merge also settled the seam: the API side took WP104's `kube.MachineSpec`/`kube.MachineResult`, `machine.go` gained `DestroyMachine`, and the compile-time assertion holds the three signatures | — |

| WP107 — the web half | `wp107-web-m9m10` | after WP102 + WP106 merge | **merged `e01dbce`** (tip `48932b9`) — 21 files, +1175. Header counts derived (54 / 61 / 49) and cross-checked against the spec file's own header comment. `state/app.ts` deliberately untouched. Its report's 4402 note is what produced **F97** | — |

| WP108 — the two journeys | `wp108-e2e-provision-terminal` | after WP103 + WP107 merge | **merged `fd8eb9d`** (tip `3f00ebb`) — journeys 18 (provisioning) and 19 (terminal persistence), and the fake's growth: write verbs with protobuf-watch emission, an SPDY/3.1 `pods/exec` bridge to host tmux under a PTY, and pod-delete recreation under a StatefulSet owner. **Wave 41 complete.** Two Go fixes came out of walking the journeys rather than from the unit suites: `handleSessionDelete` handed `DestroyMachine` a *pod* name where a StatefulSet name was wanted, so every teardown answered 204 having torn nothing down (`ownerStatefulSet` is the resolver now); and the exec stream was created under the request context, so a session died when its socket did — `context.WithoutCancel` makes the stream's life the session's. The second is what finally makes requirement 2's persist-and-reattach work against a real cluster. Two findings the agent measured but did not own went to the register instead of the diff: **F109** (the wizard lands on the StatefulSet's name, which is not a pod, so the landing page is always an ErrorPanel — journey 18 documents it in its own header and grades the leg by URL) and **F110** (the image default is promised in three places and rejected by the validator). | — |


## The one ruling worth reading before the packages

**Ownership runs by layer, not by milestone.** The obvious cut is two milestone columns — WP_a..WP_c
for M9, WP_d..WP_f for M10 — and it dies on three files. M9's API package and M10's API package both
need `api/openapi.yaml`, `internal/api/dto/dto.go`, `internal/api/dto/spec_contract_test.go` and
`docs/api.md`; M9's web package and M10's web package both need the four `web/src/api/` files and
`web/src/test/fixtures.ts`; M9's journey and M10's journey both need `e2e/fake-kube-api.mjs`,
`e2e/COVERAGE.md` and `e2e/fixtures/kube.json`. A file may appear in **one** package per wave. The
alternative to merging those pairs is serialising them — M10's API behind M9's API behind WP101
behind…, a chain of hops this wave gains nothing from.

So this wave is cut into **five layer packages**, and milestone membership is recorded per package,
not per package set: two of the five are Go (`internal/kube` for M9, `internal/api/ws.go` for M10),
and the three seams — API, web, e2e — each carry **both** milestones. That is the price of the rule
and the reason it is the rule: wave 40 wrote it down in its own words ("two packages editing one
`web/` file in a wave is this repo's documented failure class"), and this wave is the first time it
binds across two milestones at once.

**Where M10 is parallel to M9, and where it is serial.** WP105 (the hub) owns only `internal/api/ws.go`,
`ws_test.go` and two new files — none of which wave 40 or M9 touches — so it **launches in message 1
alongside WP104** and merges whenever it is ready, before or after WP106. That is the genuine
parallelism the plan's own §10 line predicted ("parallelisable against M9 once M7's schema landed,
which it has" — `store.TerminalSessions()` landed in M7 at `d0cd1a4` and has waited two waves for a
reader). M10 is **serial** exactly where M9 is serial: its wire-contract prose rides WP106 (behind
WP101), its web half rides WP107 (behind WP102), and its journey rides WP108 (behind WP103). M9 is
serial where M10 is parallel and vice versa — the API/web/e2e seams are the chokepoints for both.

## WP104 — M9 cluster core: multi-namespace kube, the machine bundle, and the RBAC that admits it

**Launches in message 1.** The largest structural edit in the expansion.

Owns (18 files):

| File | Change |
|---|---|
| `internal/kube/cache.go` | The lister block — **`:214-236`, not the row's `:214-226`** (C1) — six accessors pinned to `.Pods(c.cfg.Namespace)` and its five siblings (8 `c.cfg.Namespace` uses). They take a namespace, and the sessions read path stops assuming one. This is the structural edit: multi-namespace is not a config value the lister happens to hold |
| `internal/kube/write.go` | **The other half of the same edit, and the one the draft missed (C9).** Six more `c.cfg.Namespace` uses — `DeletePod` `:55`, `patchStatefulSet` `:77`, ConfigMaps `:135`, Secrets `:149`, `GetLogs` `:219`, and the exec stream `:326`. Parameterising the read path alone leaves every write pinned to `ade-sandbox`: you could list a machine in namespace B and not restart, roll, scale, read the logs of, or exec into it. M9's own headline deliverable is a write, so this file cannot be left out |
| `internal/kube/informers.go` | `newFactory` (`:26-27`) is `WithNamespace(cfg.Namespace)` — the single box data-flow.md §2 drew. It watches the configured namespace **set**; `client.go`'s docblock already predicted the cost: "Multi-namespace management is v2 and needs a Role/RoleBinding per namespace" |
| `internal/kube/client.go` | `Config` gains the namespace set; `DefaultNamespace`'s comment gains the sentence M9 makes true |
| `internal/kube/machine.go` **(new)** | Renders and applies the machine bundle: StatefulSet + Services from the template, stamped `cmux.io/rendered-from: sha256:<hash>` and `cmux.io/owner: <user>` (D8). Plus an `EnsureNamespace` helper — Namespace object + RoleBinding — so a create can target a scratch namespace |
| `internal/kube/machine_test.go` **(new)** | The row's own gate: the bundle **rendered against fixtures** — both templates, both owners, the stamps, the substitution surface |
| `internal/kube/cache_test.go`, `internal/kube/client_test.go`, `internal/kube/fixtures_test.go`, `internal/kube/write_test.go` | Multi-namespace cases on both paths. `fixtures_test.go`'s `podWith(namespace, name, labels)` already places pods anywhere — a second namespace needs no new plumbing. `write_test.go` gains the second-namespace delete/patch/log case C9 exists to force |
| `cmd/cmxweb/config.go` | `CMXW_KUBE_NAMESPACES` (comma list). **Default: the value of `CMXW_KUBE_NAMESPACE`** — the Q4 degenerate case |
| `deploy/templates/00-rbac.yaml.tmpl` | Adds `create`/`delete` on `statefulsets` and `services`. The docblock at `:22-24` anticipates the wizard growing RBAC ("it will want *services*, *endpoints*, possibly *events.k8s.io*") but **does not name statefulsets** — see C3's neighbour in the corrections; the existing rules carry `statefulsets (patch)` and `statefulsets/scale` only, so `create`/`delete` is a genuine extension, not a predicted one. Plus the ClusterRole + per-namespace binding shape the informers now need |
| `deploy/templates/30-deployment.yaml.tmpl` | The `CMXW_KUBE_NAMESPACES` env |
| `deploy/plain-yaml/00-rbac.yaml`, `deploy/plain-yaml/30-deployment.yaml` | Re-rendered by `make render`, graded by `make render-check`. No new plain-yaml *file*, so the three kustomizations are untouched |
| `deploy/machine-templates/cmux.yaml.tmpl` **(new)** · `deploy/machine-templates/orca.yaml.tmpl` **(new)** | D8's path, exactly. `scripts/render-manifests.py:162` globs `deploy/templates` only and is **not** extended — this directory's gate is `machine_test.go`, the "gate of its own" D8 allowed |
| `machinetemplates/embed.go` **(new, root package)** | `go:embed` cannot cross `..`, so `internal/kube` cannot embed `deploy/machine-templates` directly. A root package mirroring the `api/embed.go` / `web/embed.go` pattern owns the embed; `internal/kube/machine.go` imports it. `go build ./...` walks it |
| `docs/deployment.md` | §6.2 (the RBAC triangle) + the config-key table. Both M9 edits to this file live here because no other package may open it |

**Collides with wave 40 in flight?** **No.** Its overlaps with wave 40 are WP100's three files —
merged at `c85c409`, released. `cmd/cmxweb/config.go` is not in WP99's set (WP99 owned `main.go`),
`30-deployment.yaml.tmpl` is in nobody's since WP100 merged, and WP101 owns nothing under
`internal/kube/` or `deploy/`. Launchable off `086e2d3` today.

**The rollback, stated exactly.** Unset `CMXW_KUBE_NAMESPACES`: the set degenerates to
`CMXW_KUBE_NAMESPACE`'s single value, every lister resolves to `ade-sandbox`, and the informers watch
exactly the one namespace they watch today — **byte-identical behaviour** to `086e2d3`. The
`cmux.io/*` stamps are additive annotations nothing reads. No data migration, no manifest rollback
required: the deployed env key is the whole lever.

**Verify:** `go build ./...` · `go test ./internal/kube/... ./cmd/cmxweb/... -count=1` · `make render`
→ `make render-check` · `python3 scripts/check-doc-copies.py` · `make -s lint`. The row's "a
hand-applied render reaching `Running`" needs a live cluster and is graded separately — see **C8**.

**Mutations.** (1) Restore `.Pods(c.cfg.Namespace)` inside the lister accessors, comments rewritten to
say "multi-namespace" → the second-namespace case in `cache_test.go` fails. That is the mutation
separating "the lister is namespace-parameterised" from "the lister was relabelled". (2) The C9
mutation: parameterise `cache.go` and leave `write.go:77`'s `StatefulSets(c.cfg.Namespace)` → the
second-namespace patch case in `write_test.go` fails. Without this mutation the wave can ship a read
path that lies about what the manager can actually manage. (3) Drop the `cmux.io/rendered-from` stamp
from `machine.go` → `machine_test.go`'s fixture assertion fails. (4) Edit only the 00-rbac *comment*
without re-rendering → `render-check` must still pass; if it fails, the gate is broken, and if a test
fails on it, a test is testing prose. **Resolution (measured at merge `5949179`):** the prediction
fails and the gate was right — template comments survive rendering, so the edit genuinely changes the
manifest. The two directions differ: a hand-edit to *plain-yaml* is repaired by the re-render and the
gate passes; a comment edit to the *template* flows through the render and fails. No Go test failed
on it — no test is testing prose.

## WP105 — M10 the exec hub: 1:N sessions, tmux argv, and the generalized resume token

**Launches in message 1, alongside WP104.** The wave's other genuine parallel leaf: four files, none
in any wave-40 set, none touched by M9.

Owns (4 files):

| File | Change |
|---|---|
| `internal/api/exechub.go` **(new)** | The hub. A session object — one `ExecStream`, keyed by (subject, machine) and addressable by a named terminal row — owns the tmux attach; a single Stdout pump **fans out to N attached `wsConn`s**, safe because `wsConn.write`'s mutex (`ws.go:176`, declared `:169`) serialises per socket and the fan writes each socket through it. Mints its identity through `store.TerminalSessions().Put` (M7's `ts_` rows, `internal/store/memory.go:808`) — the repository's first reader in two waves |
| `internal/api/exechub_test.go` **(new)** | The hub's own contract: two sockets on one session see the same output; the pid is the row id and survives a reconnect |
| `internal/api/ws.go` | `handleWSExec` (`:338`) goes 1:1 → 1:N. `wsExecCommand` (`:135`) becomes **`tmux -L cmux-<appuser> new-session -A -s <name>`** (C4) — the argv M4 filed as "a spec gap, not a defect" finally names itself, and `-A` attaches-or-creates in one argument. `wsExecID()` (`:504`) stops minting per socket: the `pid` in the `exec` frame **is the session object's id** — the wire-contract change, since §13.3 declares `pid` (C7). The resume protocol is **generalized, not reinvented**: `wsLiveRegistry`'s (`:1245`) token map, `wsValidResumeToken`'s shape check and close code `4402` (`:68`) serve exec alongside live; a reconnecting socket rejoins the fan with its token. `wsExecLimit` (`:114`) is re-read as a cap on **sessions**: sockets attaching to a counted session consume nothing; a *third session* per subject is the 4409 |
| `internal/api/ws_test.go` | The row's own verify clause: **disconnect mid-run, reconnect, assert output continuity**; plus pid stability across the reconnect, the argv the stub captured, and the sessions-not-sockets limit |

**`tmux -L cmux-<appuser>`** is in the same package because it is the same argv line: without the
socket flag, Alice attaches Bob's session on a shared machine. **D5's `history-limit` must be set
explicitly** — the row names the argv without it; the mechanism (detached create + `set-option` +
attach, or a `-f` config) is the package's, the requirement is not negotiable.

**Collides with wave 40 in flight?** **No.** `ws.go` and `ws_test.go` are in nobody's owned-file list —
WP101 owns `users.go`, `sessions.go`, `login.go`, `router.go` and their tests. Merges before or after
WP106 freely; **preferred before**, so WP106's prose documents merged code.

**Verify:** `go build ./...` · `go test ./internal/api/... -count=1` · `make -s lint`. (No openapi
gate: the wire *shape* does not change — `pid` stays a string — only its meaning; the prose lands in
WP106.)

**Mutations.** (1) Restore `pid := wsExecID()` at the frame site while the hub keeps its row → the
reconnect test asserting the **same** pid across two sockets fails. This is the mutation that says "the
session object supplies the id" and not "the id field was rewired". (2) Restore `wsExecCommand =
[]string{"/bin/sh"}` with the comment updated to match → the argv assertion (tmux present, `-L cmux-`,
`-A`, `-s`) fails; a comment-only revert that passes the suite would mean the test tests the comment.
(3) Count **sockets** instead of sessions in the limit → the three-sockets-on-two-sessions case
wrongly closes 4409. (4) Fan output to the first attached conn only → the second-socket continuity
test fails.

## WP106 — The API surface: `POST`/`DELETE /sessions/{id}`, the `/terminals` family, and the paper trail both milestones owe

**Launches in message 2 — after WP101 merges.** It is this wave's seam, exactly the shape WP101 was:
it regenerates `dto.go` from the `openapi.yaml` it edits, and it cannot launch while WP101 holds those
files.

Owns (9 files):

| File | Change |
|---|---|
| `internal/api/provision.go` **(new)** | `POST /api/v1/sessions/{id}` — render via `machine.go`, `EnsureNamespace` when the target namespace is granted but absent, `?confirm`/`dryRun`/`Idempotency-Key` per the §1.7/§4.7 conventions every other write obeys, audit row. `DELETE /api/v1/sessions/{id}` — the confirm-gated teardown. A new file rather than an edit inside `sessions.go`: cleaner diff, and `sessionPod`'s grant logic is *called*, not forked |
| `internal/api/terminals.go` **(new)** | D6's `/api/v1/terminals/*`: `POST` (machine + optional name), `GET` list (namespace-filtered), `GET` one, `DELETE` (**kill the tmux session, then the row** — a row without a session and a session without a row are both lies). The route family M10's row never names but D6 and `store.go:140`'s docblock both put in M10 (C5) |
| `internal/api/router.go` | `rawHandlers()` entries; the table that fails at startup on a row with no handler proves both families exist |
| `api/openapi.yaml` | Index rows appended **after WP101's 41+**; the `TerminalSession` schema; and the §13.3 `pid` description reworded from "minted per socket" to the session's id |
| `internal/api/dto/dto.go` | **Regenerated** — never hand-edited |
| `internal/api/dto/spec_contract_test.go` | `dtoTypeTable` row for `TerminalSession` |
| `docs/api.md` | §3's index + the §13.3 / §14 prose: the `pid` redefinition and the `wsExecLimit` re-read are the two of M10's three filed spec edits that live on paper (the third — the UI warning — is WP107's) |
| `internal/api/provision_test.go`, `internal/api/terminals_test.go` **(new)** | Provisioning's grant/namespace contract; terminals' CRUD incl. the kill argv |

**Collides with wave 40 in flight?** **Yes — five of its nine files are WP101's, still unmerged:**
`router.go`, `api/openapi.yaml`, `dto/dto.go`, `dto/spec_contract_test.go`, `docs/api.md`. This is the
wave's hard serial link: **WP106 merges only after WP101**, and after WP105 so the api.md prose
describes merged code, not intended code.

**Verify:** `go build ./...` · `go test ./internal/api/... ./internal/store/... -count=1` ·
`python3 scripts/check-openapi.py` · `python3 internal/api/dto/generate.py --check` — **no `-I`**:
PyYAML lives in this account's user site-packages and `-I` excludes it (wave 40's spec wrote `-I`;
that is the drift this wave corrects, and it is now also a real gate — `make lint` has run it as
`dto-check` since `f98748f`, so a hand-edited `dto.go` no longer passes lint by being hand-edited) ·
`make -s lint` · `make dist-check`.

**Mutations.** (1) Drop the grant-set check on `POST` — a create into a namespace `sub.Namespaces`
does not carry → the namespace-permission test fails. The write counterpart of WP101's mutation (2).
(2) `DELETE /terminals/{id}` removes the row and skips the `kill-session` argv → the captured-argv
assertion fails; this is the mutation that separates "delete kills the session" from "delete tidies
the index". (3) Drop the `recordAction` audit row from `DELETE /sessions/{id}` → the audit assertion
fails.

## WP107 — The web half: the wizard, the terminal client, and the pause warning

**Launches in message 3 — after WP102 and WP106 merge.** One package for both milestones' web work,
by the ruling above: the `web/src/api/` quartet and `fixtures.ts` are shared, and one-owner-per-wave
admits no split. *(If a single agent cannot hold it, the sanctioned split is M9-web first, merge, then
M10-web — same files, serialised, never concurrent.)*

Owns (17 files):

| File(s) | Change |
|---|---|
| `web/src/api/types.ts` · `client.ts` · `client.test.ts` · `client.test-d.ts` | `createMachine`, `deleteMachine`, the terminals CRUD methods. **Re-derive the header counts twice over** — `client.ts:3-4` currently reads "the spec's 49 paths / 51 operations … and the §3 index's 39 rows", already stale after WP101's three routes and stale again after this wave's six. Derive from the spec, do not increment the string |
| `web/src/test/fixtures.ts` | Mock `TerminalSession`; the machine body gains the wizard's fields |
| `web/src/state/app.ts` | Nothing wave 40 added may be undone; the wizard's local state lives in the page unless the store earns it |
| `web/src/pages/CreateMachine.tsx` + `.test.tsx` **(new)** | The v2 3.1 wizard: name, runtime (cmux/orca — the template choice), image, resources, storage size, owner, key |
| `web/src/pages/Machines.tsx` + `.test.tsx` | The "New machine" entry; the delete leg's `TypeToConfirm` |
| `web/src/routes.ts` + `routes.test.ts` · `web/src/App.tsx` | The `/machines/new` route — the palette must never navigate to a path the sidebar does not know |
| `web/src/components/Terminal.tsx` + `.test.tsx` | The reconnect half: the SPA re-attaches with its resume token instead of minting a fresh stream, and no longer prints a per-socket pid as if it were a process |
| `web/src/pages/TerminalPage.tsx` + `.test.tsx` | Resolves the machine's terminal session (list via `/api/v1/terminals`, create on first attach) and carries the token across reload |
| `web/src/pages/MachineDetail.tsx` + `.test.tsx` | **The third filed spec edit:** the line at `:335` — "Scaled to zero: the machine pauses until resumed." — gains the half it never said: **replicas 0 kills the machine's tmux sessions.** Filed, not absorbed |

**Collides with wave 40 in flight?** **Yes — six files are WP102's, still queued:** the `web/src/api/`
quartet, `state/app.ts`, `test/fixtures.ts`. **WP107 merges after WP102.** `Machines.tsx`,
`MachineDetail.tsx`, `TerminalPage.tsx`, `Terminal.tsx`, `App.tsx`, `routes.ts` are in no wave-40 set.
`web/dist` moves with it; `make dist-check` grades that.

**Verify:** `cd web && npm test` — baseline **39 files** after WP102 (38 before it); expect 40
(CreateMachine.test.tsx) and 294+N · `make typecheck` · `make dist-check` · **`make e2e`** — a
Machines/TerminalPage/MachineDetail change can break an existing journey's locators while owning no
`e2e/**` file; the gate list must include every gate the merge can break.

**Mutations.** (1) Strip the resume-token query from Terminal.tsx's reconnect URL → the TerminalPage
test asserting the reconnect carries the token fails; if the suite passes, the reconnect was cosmetic.
(2) Delete the `TerminalSession` interface from `types.ts` → `client.test-d.ts`'s `Equals<>` stops
compiling — the only mutation a `.test-d.ts` can suffer. (3) Flip the pause warning's guard from
`replicas === 0` to `replicas === 1` → `MachineDetail.test.tsx` fails; the warning's *condition*, not
its copy.

## WP108 — The two journeys, and the fake that grows write verbs and a PTY

**Launches in message 3's tail — after WP103 and WP107 merge.**

Owns (9 files):

| File | Change |
|---|---|
| `e2e/journeys/18-provisioning.spec.ts` **(new)** | The row's own clause: **create in a scratch namespace, see it in the list, delete it** — through the wizard, against the fake |
| `e2e/journeys/19-terminal-persistence.spec.ts` **(new)** | The row's other clause: **type, reload, and assert the same session with its prior output** — the marker typed before the reload must be visible after it, under the same pid |
| `e2e/fake-kube-api.mjs` | **The wave's biggest hidden dependency (C6).** Today it answers LIST/GET/watch from fixtures and nothing else. It gains (a) write verbs — POST/DELETE on StatefulSets with an in-memory overlay that the watch stream then emits, or journey 18's "sees it in the list" waits on a 10-minute resync; and (b) a `pods/exec` SPDY bridge to a **host tmux server** — tmux 3.4 verified on this box, where headless `send-keys`/`capture-pane` work but **attach-through-plain-pipes does not** (probed here: zero bytes through a piped attach), so the bridge must allocate a PTY; the `script -qec 'tmux …' /dev/null` wrapper is the named mechanism |
| `e2e/fixtures/kube.json` | Pods in the scratch namespace (WP103's two-namespace edit makes this cheaper, not free) and the tmux-capable fixture pods |
| `e2e/lib/fixtures.ts` · `e2e/lib/session.ts` | The TS mirror gains the terminal-session body and the wizard's fields |
| `e2e/server.sh` | `CMXW_KUBE_NAMESPACES` for the scratch namespace |
| `e2e/COVERAGE.md` · `e2e/README.md` | The two new legs; the fake's capability section stops saying "LIST/GET only" |

**Collides with wave 40 in flight?** **Yes — four files are WP103's, still queued:** `lib/session.ts`,
`lib/fixtures.ts`, `fixtures/kube.json`, `COVERAGE.md`. **WP108 merges after WP103** — and after
WP106/WP107, whose routes and UI it drives. `fake-kube-api.mjs` and `17-tenancy.spec.ts` are the safe
ones: the fake is in nobody's set, and the tenancy spec is never opened.

**Verify:** `make e2e` — the baseline is whatever `main` reports **after wave 40 lands** (61 before
WP103); expect baseline + N. Run it on the merged tree, not the branch: a fake that passes on WP108's
branch and dies beside WP103's fixture edits is the WP21/WP23 failure class with new files.

**Mutations.** (1) Drop the watch emission on overlay writes (writes persist, watches stay silent) →
journey 18's "sees it in the list" fails — the created machine is in the fake's memory and nowhere the
app can see. (2) Drop the exec bridge (a named 404 for `/exec`) → journey 19 fails loudly by name
rather than hanging. (3) The spec-level mutation, wave 40's F64 trap: rewrite journey 19 to assert the
pid is *defined* rather than **equal across the reload** → it passes against a hub that mints per
socket again. Contents and continuity, not presence.

## Contradictions

**C1 — the plan cites `internal/kube/cache.go:214-226`; the block is `:214-236`.** The cited range
holds four of the six listers; `pvcs()` (`:230`) and `statefulSets()` (`:234`) fall outside it, and a
package that took `:214-226` literally would leave two accessors single-namespace. **Resolution: the
block is 214–236; WP104 owns all six.**

**C2 — `wsExecLimit = 2` is at `ws.go:114`, not `:113`.** One-line drift; `:113` is the `const (`
line. Every other cited number (`:68`, `:135`, `:176`, `:338`, `:504`, `:1245`, `:1252`) verified
exact. **Resolution: cite `:114`; the drift is recorded here so the next reader does not re-litigate
it.**

**C3 — the plan's "the first create/delete routes the API has" is already false, and the draft's
evidence for it was wrong.** The draft cited `/api/v1/users/{id}/tokens` as carrying `post:` **and
`delete:`**; it carries `get:` (`:1458`, `operationId: listUserTokens` at `:1459`) and `post:` (`:1483`,
`operationId: createUserToken` at `:1484`) and **no `delete:`**. `/api/v1/config/env/{key}` does carry `put:` (`:1131`), and WP101 — in flight —
lands `POST`/`DELETE /users/{id}/namespaces`. **Resolution: read the row as the first create/delete
*of a machine*** — the first time the API provisions rather than mutates a read-path object. The
wording is orchestrator's to amend in §9; the packages are unaffected.

**C4 — the M10 row names the argv `tmux new-session -A -s <name>`, and the same row's next clause and
D5 both require things that argv does not carry:** `-L cmux-<appuser>` (two sentences later) and an
explicit `history-limit` (D5: the 2000-line default is too small for the actual use case).
**Resolution: the argv is `tmux -L cmux-<appuser> new-session -A -s <name>` with `history-limit` set
explicitly; the mechanism is WP105's, the requirement is the row's.**

**C5 — M10's row never names D6's `/api/v1/terminals/*` route family**, yet the row's own D5 ("the
store holds the metadata") and `store.go:140`'s docblock — "D6's `/api/v1/terminals/*` routes read it
in M10" — both place it in M10. Deferred, `TerminalSessions()` becomes the second `Users()`-shaped
graveyard: a repository shipped a milestone early with no reader. **Resolution: WP106 carries the
family.** The attach route itself is *not* new — D6 keeps `/ws/exec` and the named session flows
through it.

**C6 — both rows' verify clauses demand capabilities the e2e fake does not have.**
`fake-kube-api.mjs` (499 lines) answers LIST/GET/watch only: journey 18 needs writes, journey 19 needs
SPDY `pods/exec` bridged to real tmux. Neither row mentions the fake; M11's row half-admits it ("an
integration test against the e2e fake-kube harness"). **Resolution: WP108 owns the fake's growth** —
write overlay with watch emission, and a PTY-allocated exec bridge. The plain-pipe route is measured,
not guessed: a piped `tmux attach` produced zero bytes on this box.

**C7 — the `pid` wire contract straddles packages.** The code change lands in WP105 (message 1); the
prose that declares it — §13.3's `pid` description in `api/openapi.yaml`, §13.3/§14 in `docs/api.md` —
lives in WP106's file set, behind WP101. **Resolution: WP106 merges after WP105**, so api.md never
documents a pid semantic the tree does not implement. This is the one deliberate cross-package
hand-off in the wave and the reason the launch order says "after WP101 **and WP105**".

**C8 — "a hand-applied render reaching `Running`" cannot be graded by any gate a package runs here.**
The e2e fake runs no pods, and this workspace has `kubectl` but no `kind`/`k3s`. **Resolution:** the
render half is `machine_test.go`; the `Running` half is a live-cluster check in the tradition of WP74's
`auth can-i` verification — run by whoever has cluster access and reported as such, or filed under
FOLLOW-UPS with the exact command attached. Not silently downgraded to the fake.

**C9 — the draft gave WP104 `cache.go` but not `write.go`, which is half the same coupling.**
`internal/kube/write.go` carries six `c.cfg.Namespace` uses — `DeletePod` `:55`, `patchStatefulSet`
`:77`, ConfigMaps `:135`, Secrets `:149`, `GetLogs` `:219`, the exec stream `:326` — against
`cache.go`'s eight and `client.go`'s one (`informers.go` has none; it goes through `cfg.Namespace` at
`:26-27`). A package that parameterised the read path alone would ship a manager that can **list** a
machine in namespace B and cannot restart, roll, scale, read the logs of, or exec into it — and M9's
headline deliverable, `POST`/`DELETE /sessions/{id}`, is a write. **Resolution: `write.go` and
`write_test.go` join WP104's owned list** (16 files → 18), with mutation (2) above written
specifically to catch a read-only parameterisation. The general lesson is the one wave 40 already
states and this wave re-proves: an owned-file list derived from a plan row's *prose* misses the files
the prose never named.

## Sequencing risks

1. **WP106 is the only hard gate.** Everything downstream — wizard, terminal client, both journeys —
   waits on it, and it waits on WP101. If WP101's merge drags, WP104 and WP105 are the two packages
   that keep earning while it does; that is what the message-1 pair buys.
2. **WP107 must not launch off pre-WP102 `main`.** Branching `wp107-web-m9m10` before WP102 merges
   means re-typing `NamespaceGrant` types on a tree that does not have them — the documented WP26/F-72
   failure, one wave up.
3. **The e2e baseline moves again.** 61 today, plus WP103's additions, plus this wave's two journeys.
   The report states the baseline it measured and the delta it added; a bare "N passed" is the claim
   this repo has been burned by twice.
4. **`fake-kube-api.mjs` is load-bearing for both journeys and owned by one package.** If WP108's fake
   work slips, journey 19 slips with it — but the hub behind it (WP105) is already merged and provable
   by `go test` alone. The Go proof lands first; the browser proof lands when the fake can carry it.
5. **Rollback, per package.** WP104: unset `CMXW_KUBE_NAMESPACES` — byte-identical to `086e2d3` (Q4's
   lever, exact). WP105: reverts alone **only if** WP106 has not merged its prose; after WP106 merges,
   WP105 reverts only with WP106's api.md/openapi edit — the mirror of WP99/WP101's rule. WP107 and
   WP108 revert independently, `web/dist` and `e2e` counts included.

## Done when

`POST`/`DELETE /api/v1/sessions/{id}` and `/api/v1/terminals/*` are on the merged tree with
`check-openapi.py` and `generate.py --check` green; the kube listers **and the write path** answer a
namespace argument and degenerate to `ade-sandbox` byte-identically; `/ws/exec` carries a session-owned
`pid` that survives a reload with its output; `tmux -L cmux-<appuser>` is the argv; the pause warning
says so on the page; and two new journeys pass on the merged tree. Every item of plan lines 448–449
traces to a package above, and C1–C9 are resolved here or filed under FOLLOW-UPS by name.
