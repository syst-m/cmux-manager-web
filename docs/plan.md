# Plan — scope, problem, and roadmap

Status: **draft for review** · Owner: cmux-manager-web · Last updated: 2026-12-17

---

## 1. Problem statement

The `ade-sandbox` project provisions remote development environments on Kubernetes and
exposes them to the macOS **cmux** app through `cmuxd-remote`. Today those environments are
created, upgraded, and diagnosed almost entirely by hand: a pile of YAML in a git repo, two
shell scripts that assemble Secrets out of `~/.zshrc`, three Claude skills that encode the
procedure, and a great deal of tribal knowledge about ordering and cleanup.

That works for one developer and one pod. It stops working the moment you want **many**
sessions — per project, per agent, per teammate — because every additional session costs
another LoadBalancer IP, another Secret pair, another hand-edited pairing address, and
another `ssh-keygen -R` after the next rollout. There is no place to answer, in one screen:

- *What sessions exist, and which are healthy?*
- *What version is this session running, and what is the latest available?*
- *What config does it have, and does it match what's in git?*
- *What is it doing right now, and what did it do five minutes ago?*
- *How do I open it — and how do I open it without a Mac?*

**cmux-manager-web** is a web application, deployed into the `ade-sandbox` namespace, that
answers those questions and performs the surrounding lifecycle operations — with basic
authentication, a responsive UI for phone and desktop, and the cluster's existing
observability (Prometheus, Grafana) reused rather than reimplemented.

### 1.1 The structural gap this project closes

The reference repo documents **two** transports for `cmuxd-remote`:

| Mode | Trigger | Status in the repo |
|---|---|---|
| **SSH** (`sshd` on `:2222`) | default | what `cmux-dev-0` actually runs |
| **WebSocket PTY** (`cmuxd-remote serve --ws` on `:7777`) | `CMUX_WS_LEASE_FILE` set to a *backend-written* lease file | **wired but never used** |

`CMUX_WS_LEASE_FILE` is set **nowhere** in `k8s/`. The repo describes the file only as
"backend-written" and never gives it a schema, a producer, or a lifetime. The cloud-image
path was designed and then left without a backend to drive it.

**This project is that backend.** Defining the lease — its schema, issuance, revocation, and
rotation — turns the dormant WS-PTY mode into a real provisioning path, and it is what makes
N sessions per user possible without N LoadBalancer IPs and N hand-edited pairing addresses.
Everything else in the product is a dashboard; the lease service is the part that changes what
the sandbox architecture can do.

### 1.2 Evidence gathered (verified, not assumed)

| Fact | Source |
|---|---|
| Cluster is k3s; `ade-sandbox` holds exactly `cmux-dev-0` + `orca-dev-0`, both `Running`, 68d-old PVCs | `kubectl get pods/pvc -n ade-sandbox` |
| Build context is **inside** `cmux-dev-0`; kubectl identity is `system:serviceaccount:ade-sandbox:cmux-dev` | `/var/run/secrets/kubernetes.io/serviceaccount/`, `kubectl auth can-i --list` |
| **Config drift:** live `cmux-dev` requests/limits are `4 CPU / 16Gi` (grace 30); the committed `k8s/cmux-statefulset.yaml` says `500m / 512Mi` → `2 / 2Gi` | live `kubectl get sts -o jsonpath` vs. repo manifest |
| **Config drift:** live `orca-dev` is `1 CPU / 2Gi` → `4 / 8Gi` (grace 60) — a *different* envelope from cmux, so the two runtimes are not even internally consistent | live vs. repo |
| `ade-sandbox` has **3 Secrets + 6 ConfigMaps** — Secrets `ade-agent-keys`, `cmux-ssh-key`, `cmux-ssh-host-key`; ConfigMaps `ade-agent-env`, `ade-agent-files`, `claude-user-config`, `claude-agents`, `claude-skills`, `sandbox-sessionctl` (excl. `kube-root-ca.crt`). The previous row said 5 + 5 while naming only three unique Secret names, so the count was never derived from the list; the four `claude-*`/`sandbox-sessionctl` ConfigMaps postdate the doc. See `work-packages/wave0-ground-truth.md`. | `kubectl get secrets,cm -n ade-sandbox` |
| Cluster already runs **freeidp** (identity, `10.10.111.140:443`), **Prometheus + Grafana** (`10.10.111.132`), **cert-manager**, **MetalLB**, **CloudNativePG** | `kubectl get svc -A`, `kubectl get crd` |
| House pattern for web apps in this workspace: Go backend, `Dockerfile`, `Makefile`, `.golangci.yml`, `.github/`, `k8s/` — seen identically in `apikey-mgr`, `freeidp`, `pgsql-insights` | sibling repos |
| Registry is `10.10.111.134:5000`, plain HTTP; `docker` is **not** installed in this pod, `go 1.26.8` is | `command -v`, `go version` |

The drift row is not a trivia item — it is the argument for the product. A UI that renders
*"deployed spec ≠ committed spec"* turns a class of silent failure into a visible one.

---

## 2. Domain model — the words the product already uses

The brief says "manage remote cmux **sessions**". In cmux itself that word covers three
different things, and collapsing them is the easiest way to build a UI that is wrong at the
edges. Verified against the upstream app, its docs, and the `cmuxd-remote` binary on this host:

cmux is **not** an IDE — it is *"the open-source multiplexer for agentic work"*, a
Ghostty-based macOS terminal (Swift on a Rust core) for running several AI coding agents in
parallel. Its containment hierarchy on the v0.6x line — the line our `v0.65.0` pin belongs to
— is:

```
window ── workspace(s) ── surface(s) [tabs] ── pane(s) [splits] ── terminal(s)
              └── workspace groups (sidebar grouping: pin, colour, collapse, anchor)
```

| Term | What it is in cmux | What it is on our cluster |
|---|---|---|
| **Machine** | *"a persistent cloud computer that belongs to you or to your team"*, given a generated name such as `brave-otter` which *"is its ID in the app and in the CLI"*; *"One machine can hold many workspaces."* | **one StatefulSet pod in `ade-sandbox`** — `cmux-dev-0`, `orca-dev-0`. This is the unit the app manages. |
| **Workspace** | a top-level unit mapping to a working directory (a project); `new-workspace --name --cwd --description --env --command` | a directory under `~/workspace` on that machine |
| **Surface** | the word for a **tab** inside a workspace (`list-panels` lists surfaces) | a PTY/terminal served by `cmuxd-remote` |
| **Pane** | a split view (`new-pane`, `swap-pane`, `equalize-splits`) | rendered client-side; not a cluster object |
| **Agent session** | a saved agent conversation; 0.65.1 added global search over agent sessions by conversation text | a `claude` / `codex` / `opencode` run inside a workspace |

**Canonical vocabulary for this project** (used throughout these docs):

- **Machine** — a managed runtime environment; one StatefulSet pod. *The* primary object.
- **Workspace** — a project directory inside a machine.
- **Agent session** — a running agent conversation inside a workspace.
- **Runtime** — which ADE layer a machine runs: `cmux` (`cmuxd-remote`) or `orca`.

"Session" is kept only where cmux keeps it (agent session, ssh session). The project is named
`cmux-manager-web`, so *session* will appear colloquially as an umbrella — but the data model
distinguishes the three, because a UI that conflates a machine with a workspace cannot express
"one machine, many workspaces", which is exactly what cmux does.

**Machine states are specified, not invented.** cmux's own machine states are
`Starting / Running / Failed / Paused / Deleted` (API forms `provisioning/running/failed/paused/destroyed`).
These map cleanly onto Kubernetes and give the UI a vocabulary users already know:

| cmux state | Our derivation from pod/StatefulSet state |
|---|---|
| `Starting` | pod `Pending`, or `Running` with `ready=false` (cmux's 60–90s Orca boot fits here) |
| `Running` | pod `Running` and all containers ready |
| `Failed` | `CrashLoopBackOff`, `ImagePullBackOff`, `Error`, or a failed rollout |
| `Paused` | **replicas 0** — hibernated; the PVC and `~/workspace` survive, `$HOME` does not |
| `Deleted` | StatefulSet gone |

`Paused` is the state that makes **hibernate** legible: scaling to 0 keeps the 120Gi volume, so
"pause this machine" is a real, reversible operation with a documented caveat (ephemeral
`$HOME` resets — Orca's pairing and the sshd host key are regenerated).

**Per-workspace metadata is also specified.** cmux renders, per workspace row: **title, machine,
git branch, linked PR status, working directory, listening ports**, and — for agents on SSH
hosts since 0.65.0 — agent status **`Running` / `Needs input` / `Idle`**. With `showAgentUsage`
on, it appends **model, context window used, and an estimated API cost** at published
Anthropic list prices. Our v1 shows what the cluster can actually supply (title, machine,
directory, ports, status) and defers cost/context to v1.1, where it becomes cheap because
`~/.claude` state is readable — see §4.

## 3. Who it's for

| Persona | What they need from it | Priority |
|---|---|---|
| **Sandbox owner** (the person who ran `ade-sandbox-deploy`) | lifecycle without re-reading the skill: restart, roll, bump versions, edit config, rotate keys | **P0** |
| **Developer with a session** | my session's health, logs, a terminal, my SSH connect string, my quota | **P0** |
| **macOS cmux user** | the exact `cmux ssh …` invocation, copyable; a QR/URL for pairing where one exists | **P0** |
| **Occasional approver on a phone** | read status, read logs, approve/restart something from a small screen | **P0** (responsive is not a nice-to-have) |
| **Cluster admin** | RBAC scoped to `ade-sandbox`, TLS via cert-manager, metrics scraped by the existing Prometheus, no new cluster-admin | **P1** |
| **Future: multi-tenant users** | per-user sessions, per-user keys, per-user visibility | **P2** (drives the schema now, the UI later) |

Single-tenant today, multi-tenant by schema. The data model must be built for owners and
leases from day one even though the only user today is one person — retrofitting tenancy onto
a single-user app is the classic mistake here.

## 4. What it is / is not

**Is** — a management console for `ade-sandbox` workloads: inventory, health, config,
logs, terminal, lifecycle actions, and the lease/credential service that makes WS-PTY
sessions provisionable.

**Is not** —
- *Not a replacement for the cmux macOS app.* cmux renders the agent TUI; this app manages
  the environments cmux connects to. A browser terminal is a convenience and a fallback, not
  a competing terminal emulator.
- *Not a general Kubernetes dashboard.* Headlamp/k9s already exist. Scope is `ade-sandbox`
  (and later, namespaces opted in via label), not the whole cluster.
- *Not a CI/CD system.* It triggers rollouts of already-built images; it does not build them
  (that stays with `ade-sandbox-deploy` / kaniko).
- *Not a new auth system.* It delegates identity to the cluster's existing IdP where possible
  (§ auth in [architecture](architecture.md)) instead of becoming a second source of truth.

## 5. Feature inventory and phasing

Cut line: **v1 must be useful on the day it deploys and must not need a database.** Everything
that needs persistence goes to v1.1+, and the one thing that needs a *design* rather than a
build — the lease — is specified in v1 and implemented in v1.1.

### v1 — Console (read-mostly, no DB, ships first)

| # | Feature | Notes |
|---|---|---|
| 1.1 | **Auth** — OIDC against **freeidp** (PKCE S256) with a **local-credential** fallback from a Secret, plus a bearer API-token path | freeidp's discovery doc is verified; see Q1 |
| 1.2 | **Overview** — namespace summary: machine count by state, ready/total, node spread, aggregate CPU/mem, recent events | single screen, the landing page |
| 1.3 | **Machine list** — every `cmux`/`orca` runtime with its cmux state, node, age, ready containers, restarts, resource envelope, LB endpoint | table on desktop, cards on mobile |
| 1.4 | **Machine detail** — pod conditions, containers, env (secret values masked), mounted configmaps, events, owner refs | the deepest page in v1 |
| 1.5 | **Live logs** — follow/tail/previous, container switcher, wrap + search | via `pods/log` streaming |
| 1.6 | **Web terminal** — xterm.js over WebSocket, bridged to `pods/exec` | desktop-first; mobile gets a read-only log view |
| 1.7 | **Connect panel** — `cmux ssh -p <port> cmux@<ip>`, **port per runtime** (cmux 2222, orca 6768 — verified on the live Services; a single hardcoded 2222 cannot address orca) + in-cluster DNS + LB endpoint, copy buttons, QR for pairing-style URLs | the thing people come to copy |
| 1.8 | **Config viewer** — render `ade-agent-env` / `ade-agent-files` / `ade-agent-keys` (masked) with the **git-vs-cluster drift** flag | turns the §1.2 drift visible |
| 1.9 | **Metrics** — per-pod CPU/mem/net from the existing Prometheus API; inline sparklines + Grafana deep links | no new dashboard needed to be useful |
| 1.10 | **Lifecycle actions** — restart pod, roll the StatefulSet, scale 0↔1 (**`Paused`**), replace an authorized SSH key | writes gated by role |
| 1.11 | **Needs-attention inbox** — machines needing input or failed, with jump-to-unread and mark-read | mirrors cmux's own attention model (§2) |
| 1.12 | **Workspace list per machine** — directories under `~/workspace` with last activity | the workspace layer of §2, made visible |
| 1.13 | **Deploy** — manifests + Dockerfile + CI so it actually runs on the cluster | the build itself |

### v1.1 — Leases & config writes

| # | Feature | Notes |
|---|---|---|
| 2.1 | **Lease schema + issuer** — the `CMUX_WS_LEASE_FILE` contract: issue, revoke, rotate, expire | the §1.1 keystone |
| 2.2 | **WS-PTY enablement** — run `cmuxd-remote serve --ws` with an issued lease; one endpoint fronts N machines | unlocks scale-out |
| 2.3 | **Config editor** — edit `ade-agent-env` values and `claude-settings.json` / `codex-config.toml`, with validation + history | needs the DB |
| 2.4 | **Version surface** — installed vs. available per machine, with a diff and a bump action | sources differ per tool: see §5.1 |
| 2.5 | **Audit log** — who did what, when, to which machine | needs the DB |
| 2.6 | **Agent usage** — model, context window used, estimated API cost per workspace | cheap once `~/.claude` state is readable; cmux surfaces the same data via `showAgentUsage` |

### v2 — Multi-machine & polish

| # | Feature | Notes |
|---|---|---|
| 3.1 | **Create machine wizard** — name, runtime, image, resources, storage size, owner, key → generated StatefulSet + Services + SA | replaces hand-copying YAML **Promoted → M9.** |
| 3.2 | **Multi-user** — users, roles (admin/member/read-only), per-user machines and keys | DB-backed **Promoted → M8.** |
| 3.3 | **Grafana dashboard** — an *official* dashboard JSON (machines, uptime, versions, action counts) + embedded panels | see [observability](observability.md) |
| 3.4 | **Outbound notifications** — machine failed / image updated / lease expiring → webhook, matrix or Slack | distinct from the in-app inbox (1.11) |
| 3.5 | **Terminal history & recording** — persist and replay | **Promoted → M10** (the attach half; permanent recording stays deferred, see §8.1 D5). |
| 3.6 | **Namespaces beyond `ade-sandbox`** — opt-in by label | **Promoted → M8/M9.** |
| 3.7 | **Native WS-PTY terminal** — speak cmux's own `pty.input` / `pty.resize` frame protocol instead of raw `pods/exec` | the terminal stops being a k8s curiosity and becomes the product's transport **Promoted → M11, conditionally** — it rides M10's transport rather than replacing it (§8.1 D4). |

### Explicit non-goals for v1
Multi-cluster. Image building from the UI. Billing/chargeback on agent spend. Editing the
Dockerfile version pins from the UI (that is a git change, not a runtime one). Mobile terminal.

### 5.1 Where the version facts come from (v1.1)

Two different distribution channels, and picking the wrong one silently gives a wrong answer:

| Tool | Source of truth | Note |
|---|---|---|
| `cmuxd-remote` | **`cmuxd-remote-manifest.json`** published alongside each GitHub release (`{schemaVersion, appVersion, releaseTag, checksumsAssetName, checksumsURL, entries[{assetName, goOS, goArch, sha256, downloadURL}]}`) | **not on npm** — `registry.npmjs.org/cmuxd-remote` and `@manaflow-ai/cmuxd-remote` both 404. Releases also carry `cmuxd-remote-checksums.txt` (sha256sum format). |
| `claude-code`, `codex`, `opencode` | `npm view @anthropic-ai/claude-code version` etc. | plain version strings, no checksum pair — npm resolves them |
| go / JDK / kubectl / gh / node | checksum-paired `ARG` pins in the Dockerfile, resolved against go.dev/dl JSON, the Adoptium API, and `dl.k8s.io/release/<ver>/bin/linux/<arch>/kubectl.sha256` | version-string-only pins and `*_SHA*`-paired ones coexist |

Upstream cmux tags in **three- or four-part** form: the app ships as `0.65.2` under release
tag `v0.65.2.2`, and the manifest's `appVersion` carries only the three-part version. A naive
"installed vs. latest" diff that compares `0.65.0` against `v0.65.2.2` compares two different
shapes. **As of 2026-12-17 the cluster's pin `v0.65.0` is two patch-steps behind latest
(`v0.65.2.2`, published 2026-10-27)** — so the version view has a real, non-hypothetical
thing to say on day one.

### 5.2 The lease contract (v1.1)

`cmuxd-remote serve --help` documents `-auth-lease-file` as *"required lease JSON path for
--ws"*, and the binary's own strings expose an **`/admin/leases`** endpoint, the states
`lease expired` / `lease install disabled` / `write pty lease failed` / `auth lease file is
required`, and a struct carrying `{protocol, version, relay_id, nonce}`. Signed installation
uses `-admin-ed25519-public-key` and `-admin-token-sha256` (env `CMUXD_WS_ADMIN_TOKEN_SHA256`).
`serve` also accepts `-listen` (default `127.0.0.1:7777`), `-shell`, `-stdio`, `-rpc-auth-lease-file`,
and the persistent per-slot daemon flags (`-persistent`, `-persistent-server`, `-persistent-lease-port`, `-persistent-stop`, `-slot`).

That field set is **observed but unpublished** — it is not in the public docs. So v1.1 ships
an RFC that (a) fixes the shape our issuer writes, (b) states explicitly which fields came from
the binary's strings rather than from a spec, and (c) pins the authority for `protocol` and
`version`. This is the one place where the design *must* be allowed to disagree with an
undocumented upstream detail, and say so in the open.

**The M11 spec walk found this condition unkept, and this section now records the reconciliation.**
The divergence, with each side attributed:

- **Observed** (the binary's strings, plus a live probe — [F119](FOLLOW-UPS.md)): the struct
  above, and two runtime facts — the daemon does **not** validate the lease at startup (it boots
  fine with the file missing and answers `1008 invalid auth` on the first WebSocket frame when
  none is presented, so write-after-boot is viable), and its auth is a **nonce challenge in that
  first frame**, not a file read and not an HTTP header; the exchange's grammar is not
  recoverable from strings and is undocumented. The same walk found **no revocation notion
  anywhere in the binary's lease vocabulary**: `lease expired`, `attach lease missing`,
  `superseded` and the `/admin/leases` admin endpoint are present; `revoked` is not.
- **Chosen** (this repo): `internal/lease` implements a *different* schema — the one
  [api.md §8.1](api.md#81-lease-schema) specifies: `{v, leaseId, sessionId, sessionUid, token,
  tokenHash, port, issuedAt, expiresAt, previousTokenHash, previousExpiresAt, state}` — with
  **zero field overlap** with `{protocol, version, relay_id, nonce}`. The divergence went
  undeclared: api.md §8.1 presented the chosen schema as *the* contract and asserted a consumer
  behaviour — the daemon verifying a token from the file — that the observed struct cannot
  support. "The design may disagree with an undocumented upstream detail, in the open" is not
  satisfied by a disagreement nobody noticed.

The declaration this section asked for is now made in the open, in three places at once:
[api.md §8.1](api.md#81-lease-schema) labels every field **observed** or **chosen** and withdraws
the token-verification claim; [architecture §7](architecture.md) qualifies the lease service's
revocation claim to what the file contract can actually carry; and the evidence is checkable
rather than editorial — the deliberately-red probe test
`TestMarshalFileMatchesObservedConsumerStruct` (`internal/lease/observed_test.go`, held branch
`wp-lease-probe`) asserts the document this package marshals carries exactly the observed fields,
and fails loudly against the real binary until the schema decision lands. **The direction is
contract first, milestone deferred** (F119): which schema ships, and what pins the authority for
`protocol` and `version`, is a pending design decision — not a documentation one — and until it
is made, no document here may read as though the daemon agrees with the chosen schema.

Its terminal frame vocabulary — `pty.input`, `pty.resize`, `pty.session.token`,
`session_attached`, `proxy.stream.*`, `scrollback_bytes` — is what 3.7 speaks.

## 6. Success criteria

V1 is done when **all** of these are true on the running deployment:

1. Opening the URL on a phone and a desktop both render a usable overview without horizontal scroll.
2. Every session in `ade-sandbox` appears within ~2s of load, and a newly created pod appears **without a page refresh** (watch, not polling).
3. A user can open a working shell in `cmux-dev-0` from the browser.
4. The Connect panel's cmux command, pasted on a Mac, connects.
5. The config view flags the `4 CPU/16Gi` vs `500m/2Gi` drift from §1.2 as a diff, not as a mystery.
6. An unauthenticated request to any page or API path cannot read a single pod name.
7. The app's own `/metrics` is up in the cluster Prometheus, and its dashboards exist in the existing Grafana.
8. `ade-sandbox-deploy`'s manual-step list (20 items) shrinks: the UI covers restart, key rotation, config read, and endpoint lookup without a terminal.

## 7. Risks

| Risk | Why it's real | Mitigation |
|---|---|---|
| **RBAC looks sufficient and quietly isn't** | `kubectl auth can-i --list` shows the build identity holding `*.* [*]` namespaced in `ade-sandbox` — which *is* enough to build the app. But `k8s/rbac.yaml` in the reference repo defines a deliberately narrow `cmux-dev` Role (read + `pods/exec` create), so the identity is over-provisioned relative to the design, and `ai-api-gateway` / `metallb-system` / `kube-system` are the three namespaces it cannot reach | the app gets **its own** ServiceAccount + Role + RoleBinding rather than borrowing the pod's identity: least privilege, separate blast radius, and the audit log can attribute actions to the manager instead of to a sandbox; see [deployment](deployment.md#rbac) |
| **`pods/exec` is a write-equivalent permission** | exec runs arbitrary commands in a peer pod; a web terminal hands that to any authenticated user | role-gate the terminal; audit every exec; read-only role gets logs only |
| **Secret exposure through the UI** | `ade-agent-keys` holds Anthropic/OpenAI/GitHub credentials; masking is easy to get wrong (logs, ETag, error pages) | never return secret *values* to the client — return key names + fingerprints; fetch a value only on explicit, audited reveal |
| **Watch fan-out / API server load** | a naive per-pod poll loop on a namespace with many pods is the usual way these dashboards get slow | one shared informer per resource type, debounced push over WebSocket |
| **Terminal over WebSocket on flaky mobile** | xterm.js + resize + binary frames over a lossy link is where these UIs usually break | v1 mobile = log viewer, not terminal; revisit with a tested resize protocol |
| **Over-building before use** | a console for one pod can easily become a 6-month project | v1 is read-mostly and DB-free; the DB waits for v1.1 |
| **Registry is plain HTTP + mutable `:latest`** | pulls can silently resolve to the wrong image; the repo already documents a lying-blob-cache failure | pin by digest in the app's own manifest; document the registry caveat |
| **Single replica = the manager is a SPOF for itself** | if the manager is down you can't manage | acceptable at v1; note HA (2 replicas) as a v2 item |

## 8. Open questions to settle before code

| ID | Question | Leaning |
|---|---|---|
| **Q1** | Auth: local credentials, OIDC via freeidp, or both? | **Resolved → both.** freeidp's OIDC discovery is verified live (`issuer: https://10.10.111.140`, `response_types_supported: [code]`, `code_challenge_methods_supported: [S256]`), so OIDC is buildable now; local credentials stay as the floor for when freeidp is down. The catch to settle: the issuer string is the **LB IP**, not the in-cluster DNS name, and TLS is self-signed — see [architecture](architecture.md#auth). |
| **Q2** | One image (Go embeds the SPA) or two (separate frontend image)? | **One** — `go:embed` the built assets; single artifact, single rollout, matches the house pattern. |
| **Q3** | Does v1 write to the cluster, or read only? | **Read + a small allowlist of writes** (restart, scale, authorized-key patch). Everything else is v1.1. |
| **Q4** | Scope: `ade-sandbox` only, or any labelled namespace? | `ade-sandbox` in v1, with the label selector designed so v2 can widen it. |
| **Q5** | Ship the lease schema in v1 (design) or v1.1 (design+build)? | **Design in v1's docs, build in v1.1** — it changes the sandbox architecture and deserves its own RFC. See §5.2 for the observed field set. |
| **Q6** | Frontend framework — React/Vite/TS or match a sibling exactly? | **Resolved → React 19.3 + TypeScript + Vite 8**, `web/` embedded via `go:embed` with `dist/` committed, `@visx` + `d3-scale` for charts, `react-router-dom` 7. This is exactly what `pgsql-insights` and `freeidp` both use. **Neither sibling uses Tailwind** — both ship hand-written CSS with design tokens (`web/src/styles/`, plus a `palette-check` CI gate in pgsql-insights), so the new app follows suit rather than introducing a framework. See [design](design.md). |

### 8.1 Expansion register — the design questions the three new requirements opened

The 2026-12-23 requirements (multi-tenancy, persistent terminal sessions, the manager as
proxy/broker) opened eight design questions. Two independent planning passes — one on
inventory and sequencing, one on the design axes — produced answers that agree on seven of
the eight; where they diverged, the divergence and its resolution are recorded rather than
smoothed over. These are settled decisions, in the same register form as Q1–Q6 above, and
M7–M11 in §9 are built on them.

| ID | Question | Resolution |
|---|---|---|
| **D1** | State store engine — database, or "intelligent/creative use of k8s resources"? | **Resolved → per-data, not one answer for everything.** Both passes independently landed on Postgres for the durable half — `docs/architecture.md` §6 already specifies CloudNativePG and `store.go:43` already declares `DriverPostgres` as "v1.1's (cnpg, deployment.md §6.3)", so this is a promise being kept, not a new choice. The shape that survives is the table, not the single pick: **machines** → k8s objects are the store (a `machines` table would be a second truth in the app whose headline feature is *detecting drift*); **terminal sessions** → a new `TerminalSessions()` repository in `internal/store` (the name is forced, not stylistic: "session" already means *machine* throughout this codebase — `sessions.go:108`'s `sessionPod()`, the `{id}` → pod-name contract, `lease.Lease.SessionID`, M9's `POST /api/v1/sessions/{id}` — so `Sessions()` reads as "give me the machines", which is the one repository this row forbids two sentences earlier; `TerminalSessions()` matches §9's M7 row, which is the newer of the two passes); **scrollback bytes** → tmux, not the store; **audit + config history + leases** → Postgres via cnpg; **users/tokens** → moved out of `auth.LocalUsers` and `MemoryTokenStore` into the store, which their own docblock already forecasts ("moving them here is v1.1's migration, not a v1 signature to freeze now"). The user's k8s-native alternative is honoured where k8s is the better store (machines) and declined where it is not — a terminal log in etcd hits the ~1.5 MB per-object cap and emits a watch event per write. Cost stated, not hidden: a new cluster dependency (cnpg `Cluster`, the `-pg-app` Secret, `MigrationsDir` run at startup) and a **second gate on `/readyz`** — which already gates on informer sync, so an app that cannot reach its DB stops being Ready. |
| **D2** | Namespace ↔ user mapping | **Resolved → one namespace per user**, not per machine: `cmux-u-<name>`, labelled `cmux.io/tenant: <name>`. `ade-sandbox` stays the admin namespace holding the manager and the two existing machines. Binding rows live in the store, seeded from the freeidp `groups` claim at first login, **keyed on `sub`** — the pin is forced by F64 (e2e cannot yet distinguish `preferred_username` from `sub`), and a binding keyed on the wrong claim moves a user's entire namespace set the day freeidp renames them. One user with three machines in one namespace is the normal case, per §2's "One machine can hold many workspaces". |
| **D3** | End-user RBAC mechanism — the biggest call in the expansion | **Resolved → impersonation**, and this is the one question the two passes split. The inventory pass leaned per-namespace ServiceAccounts + TokenRequest; the design pass recommended impersonation; the resolution takes impersonation *and* keeps the per-namespace Role/RoleBinding the first pass wanted. The reason is a contradiction inside the requirements themselves: requirement 1 asks for per-user ServiceAccounts and RoleBindings while requirement 3 says end users have "no expectation of direct k8s access" — **and a ServiceAccount *is* a credential, so handing Alice one hands her exactly the direct access requirement 3 says she doesn't have.** Impersonation is the only shape that satisfies both sentences at once: the app holds the only credential and *asserts* her identity, so real API-server-side authorization exists without a per-user token to issue, expire, revoke and rotate (a second `internal/lease`-shaped problem avoided). The mapping is one line — `auth.Subject{ID, Role, Credential}` (`internal/auth/session.go`) → `Impersonate-User` / `Impersonate-Group: cmux-{admin,member,read-only}` — and `Role.AtLeast()` (`routes.go`) stays the in-app gate, so one role has two enforcement points and no second table. **The cost the recommendation called "nearly free":** `users` is a cluster-scoped resource, so `impersonate` cannot be granted by the namespaced Role the app has today — it needs the repo's first **ClusterRole**, trading away the "One Role in one namespace" property `architecture.md` §1 states as fact. Mitigated by `resourceNames` on the impersonate verb, restricted to subjects the app provisioned; without that guard, impersonating `system:serviceaccount:kube-system:*` from a dashboard is an escalation path. Roles: `cmux-user` gets get/list/watch on pods, pods/log, services, events, PVCs, configmaps, statefulsets plus `create` on `pods/exec` — and **no** `pods delete`, no secret patch, no pvc delete, mirroring `deployment.md` §12.3's "no path to `delete pvc`… Not gated by role — absent". `cmux-admin` adds pods delete, statefulsets patch/update + scale, secrets patch. **Still open:** whether `pods/exec` over the SPDY upgrade carries impersonation headers on this k3s. Probed 2026-12-23 with `kubectl --as=… exec` and it answered `Forbidden … cannot impersonate resource "users" … at the cluster scope` — which is the probing SA lacking the verb, not a verdict on capability; it settles once the ClusterRole exists and the probe is re-run against it. |
| **D4** | Persistent-terminal transport | **Resolved → tmux in the target container**, with a store row as the index and `/ws/live`'s existing resume-token pattern generalized to exec. Both passes reached this independently. **Verified 2026-12-23:** `tmux 3.4` is present at `/usr/bin/tmux` in *both* `cmux-dev-0` and `orca-dev-0` — so the one cost this option carried ("tmux must exist in the machine image", a cross-repo ask against `ade-sandbox-containers`) does not exist, and M10 has no dependency outside this repo. `dtach` and `abduco` are absent, `script` is present; tmux is the stronger answer regardless. What choosing it buys: the session's lifetime belongs to **neither the browser tab nor the app pod**, which is the requirement's literal ask; multi-client geometry comes free and matches the rule `data-flow.md` §4.5 already documents (smallest-screen-wins), so the resize contract is inherited rather than invented; and the app stays a Deployment — `deployment.md` §1.1 names persisted terminal recordings as the one thing that would force Deployment→StatefulSet. **Both halves of that are now stale** (see [F121](FOLLOW-UPS.md)): M10 persisted a registry *row* in Postgres (`store.TerminalSessions()`), not a recording on a manager volume, and the app still owns no volume — `30-deployment.yaml.tmpl` is `readOnlyRootFilesystem` with an emptyDir `/tmp` at `replicas: 1`. And workload kind is irrelevant to the two-replica problem: two replicas of a StatefulSet are still two processes with two hub maps. The answer is sticky routing or external state, and neither is a manifest kind. cmux's own WS-PTY frame protocol (v2 3.7) is the better transport *later* and rides M11 rather than replacing this. |
| **D5** | Scrollback durability | **Resolved → tmux holds the bytes, the store holds the metadata.** `history-limit` must be set explicitly — the 2000-line default is too small for an agent run, which is the actual use case. Postgres-mirrored scrollback (append-only chunk rows behind a `bigserial` cursor) is the expensive option and only pays for replay-after-pod-restart, while turning every keystroke echo into a row. SQLite is not available here at all: the app runs `readOnlyRootFilesystem` with an emptyDir `/tmp`, and an emptyDir database is deleted on every restart — the precise failure being solved. Permanent recording/replay stays where §5 already put it (3.5, via `tmux pipe-pane`). |
| **D6** | Port topology — does the manager need "multiple ports exposed"? | **Resolved → one port, paths not ports**, and the plan should argue against the expectation rather than implement it. `architecture.md` §1's argument — SPA and API share an origin, which removes the entire CORS/cookie-SameSite class and means the app needs exactly one LoadBalancer IP — extends to the terminal: `wsSameOrigin` (`ws.go:153`) enforces same-origin *because* of the shared origin, so a second terminal port breaks the check and reintroduces the problem class the design deliberately eliminated. The instinct is aimed at the wrong object: it is the **machines** that gain ports (2222 cmux / 6768 orca / 7777 WS-PTY), and the lease is what stops that costing one LB IP per machine (`architecture.md` §7, "N machines, one endpoint"). New paths, not new ports: `/api/v1/terminals/*` for session CRUD and `/api/v1/ws/terminal?session=…` for attach-to-named-session, with `/ws/exec` kept beside them so the migration is additive and the `openapi-check` gate does not break. |
| **D7** | Lifecycle closure — create only, or create *and* delete? | **Resolved → create and delete.** A tenancy model with no way to reclaim a namespace is a leak, and `Deleted` in §2 currently has no API behind it at all. Delete sits behind the existing two-tier confirm and, for the first wave, behind the admin role, so a bad wizard cannot spray namespaces. |
| **D8** | What is a "machine", in Kubernetes terms? | **Resolved → one StatefulSet per machine; no CRD yet.** This matches §2's own definition ("a managed runtime environment; one StatefulSet pod. The primary object"), the API's `{id}` → pod-name contract (`sessions.go:108` `sessionPod()`), and v2 3.1. A bare Pod is rejected outright — it kills three features that exist today: drift needs a template to diff against, `handleSessionRestart` works by `pods delete` *because* a controller recreates the pod, and `Paused` **is** replicas-0, which a bare pod cannot express. A Deployment's random pod suffix breaks the session-id contract and `deployments` is deliberately absent from the app's Role (`00-rbac.yaml:65`). A CRD is the tempting answer and the wrong one at this stage: without a controller it is a lie (you write a `Machine` object nothing acts on), and with one the dashboard becomes an operator — reconcile loops, status subresource, leader election — colliding head-on with `deployment.md` §1.2's "One replica in v1… it gets a `leaderElect` decision then, not now". Revisit at 5+ object kinds per machine, not 3. **The move that keeps a CRD's value without its cost:** generate the manifest from a template in git and stamp the result — `deploy/machine-templates/{cmux,orca}.yaml.tmpl`, rendered on create, carrying `cmux.io/rendered-from: sha256:<hash>` and `cmux.io/owner: <user>` on every child. Three payoffs at once: the app stays out of the second-source-of-truth business (§4), the drift feature generalizes from 2 machines to N, and the owner question D2 needs is answered with a field Kubernetes already has. **Two hard constraints this exposes:** the app's Role has no `create` on `statefulsets` or `services` (`00-rbac.yaml:148-150` grants get,list,watch,patch,update — and the docblock at `:21-25` already predicts this exact list as "the v1.1 wizard will create"), and `secrets` is scoped by `resourceNames: [cmux-ssh-key, cmux-ssh-host-key]`, a set of exactly two names that cannot express N machines because RBAC has no label selectors. The second is what *forces* per-user namespaces — an RBAC argument, not an aesthetic one. `scripts/render-manifests.py:162` globs one directory, so a second template dir needs the glob extended or a gate of its own. |

## 9. Milestones

| M | Deliverable | State |
|---|---|---|
| **M0** | This docs set: plan, architecture, data flow, UX, design system, observability, deployment, API + HTML mockups | **done** — committed `ece5703`; the mockup set was completed to the 8 files §design.md §8 lists (`6e54925`, `142a7c3`) |
| **M1** | Review pass — settle Q1–Q6, approve look and feel from the mockups | Q1–Q6 settled in §8; mockups complete 8/8. **Approved 2026-12-20** — given in session ("let's close out m1"), not inferred from silence, and it is the user's gate alone to close. What is approved is the mockup set at [mockups/index.html](mockups/index.html); WP24's options index (`work-packages/wave9-ui-options.md`) is the record of the style/component alternatives that were put up for review in case the current guide wasn't the one wanted, and [design.md §1.4](design.md) now ranks the three (Vellum, then Foundry, then Ledger) and says where the answer is actually kept — which is not the mockups' radios, whose state lives in one browser for one page load. M2 had been started ahead of this gate by explicit choice — see the decision-log row "M2 started before the M1 gate closed" — so the gate closes after the fact rather than releasing the work that followed it. |
| **M2** | Scaffold: repo skeleton, Go module, SPA scaffold, Dockerfile, CI, `k8s/` manifests | **done** — re-derived 2026-12-20 at `7d3a161`. Every deliverable in the row exists and every gate passes on the merged tree: `make lint` exit 0, `go test ./... -count=1` green across 11 packages, `make cover` 84.8% against the 70% gate, `make e2e` 38 passed, `make render-check` passing on pure defaults. The row's old text ("wave 1 … root scaffold and `web/` in flight") was nine waves stale; waves 1–9 are all merged and the branch record is in [work-packages/merged-branches.md](work-packages/merged-branches.md). |
| **M3** | Read path end-to-end: auth → list sessions → detail → logs, deployed to `ade-sandbox` behind TLS | **done** — closed 2026-12-22 at v0.1.4; first re-derived 2026-12-21 at `5e7b997`; the *deployed behind TLS* half is done and the *read path* half is 50 of 50 routes. The 29 this cell carried was the stale figure, contradicting the same cell's own "all 50 route patterns have handlers" sentence below; this is a re-derivation, not a re-opening — the row was closed on coverage long ago and carried open on login. WP25 put the binary in `ade-sandbox` at `https://10.10.111.144/` (`docs/deploy-log.md` is the runbook record): pod Running 1/1 on the distroless image, `/healthz` and `/readyz` both 200, and an unauthenticated `GET /api/v1/version` correctly answering 401 — so rule 4's open-probe-only carve-out is enforced in the deployed binary, not just in the route table. Auth works for local credentials at both admin and member roles, and `POST /api/v1/logout` (WP61, `docs/api.md` row 40) plus the SPA's sign-out control (WP62) close the session half. **OIDC login is the one thing still keeping the row open** — and two of the three reasons it has carried are now gone, which the cell's own text had not noticed.
The first reason, `invalid_client` blamed on the `REPLACE-ME` secret, was superseded by the previous re-derivation: the only client freeidp's migrations had ever seeded was `freeidp-console`, so `invalid_client` was correct behaviour for a client that did not exist. The second reason, carried as "the one that actually matters", is **fixed and the row never said so.** The cell asserted that `internal/auth/oidc.go:301-308`'s `Exchange` "posts `client_id` in the form body and sends **no client secret whatsoever**, so the app behaves as a public client and the configured `client_secret_file` is never read during the exchange", and that replacing the secret alone would therefore not have fixed login. WP60 (merged `82040fb`, tip `07b1925`) replaced that shape: `Exchange` at `internal/auth/oidc.go:430` now sets `client_id` in the form body *only when* `hasClientSecret()` is false (`:436-438`) and sends `SetBasicAuth(ClientID, ClientSecret)` when it is true (`:447-449`), with `hasClientSecret()` (`:118-120`) treating both the empty string and the `REPLACE-ME` placeholder (`:110`) as "no credential". The app is therefore a confidential client whenever a real secret is configured and a public client otherwise — the F22 resolution, reached a re-derivation after the code that implements it. The third reason, "the `redirect_base` fix is held until it can be", is also gone: `deploy/templates/10-config.yaml.tmpl:68` and `deploy/plain-yaml/10-config.yaml:68` both carry `redirect_base: https://10.10.111.144`, the address the app is actually served on and the one agreed with the freeidp session; only `docs/deployment.md:562` still shows the old in-cluster DNS name, which is F32's doc-drift class and is WP68's fix this wave.
What is left is verification, not code. Freeidp's `cmux-manager-web` client row is **confirmed as of 2026-12-21**, and the confirmation superseded the registration this cell and the [work-packages/README.md](work-packages/README.md) decision log both recorded. The row sits at `version: 2`: `client_type: confidential` and `token_endpoint_auth_method: client_secret_basic`, replacing the `public` + `none` pairing the decision log describes and the ordering constraint it created; `scope: openid profile email`; `grant_types: [authorization_code, refresh_token]`; `response_types: [code]`; `id_token_signed_response_alg: ES256`; `pkce_required: true`; `consent_mode: auto`; and `redirect_uris` carrying both `https://10.10.111.144/login/callback` and the `https://cmux-manager-web.ade-sandbox.svc/login/callback` that was already there. The secret fingerprint the freeidp session returned at creation matches the out-of-cluster copy at `/home/cmux/.secrets-cmux-manager-web-oidc-client-secret`, so the value WP60's `hasClientSecret()` now sends via `SetBasicAuth` is the one freeidp has on record — which is the pairing that has to agree for `/token` to accept the exchange.
The app's side was then probed rather than assumed. `GET https://10.10.111.144/login` answers `302` with `Location: https://10.10.111.140/authorize?client_id=cmux-manager-web&code_challenge=…&code_challenge_method=S256&redirect_uri=https%3A%2F%2F10.10.111.144%2Flogin%2Fcallback&response_type=code&scope=openid+profile+email&state=…` — every parameter matching a registered value: the `redirect_uri` an exact member of the registered list, the `scope` the registered scope rather than a default, `response_type=code` the registered response type, and `code_challenge_method=S256` satisfying `pkce_required`. The same request through the in-cluster `.svc` address emits the same `redirect_uri`, because `cmd/cmxweb/config.go:381` derives it from `redirect_base` rather than from the Host header. **What remains is the second half of the flow** — the callback arriving with a real code, the `/token` exchange, and the session being minted from the resulting id_token — which needs a browser holding a freeidp session and cannot be produced by a probe. Until that completes the row stays open, and the remaining work is not delegatable feature work, which is why wave 23 spent its four packages on the open register findings rather than on M3. All 50 route patterns have handlers as of `4f0909f`. `internal/api/stubs_test.go` keeps exactly two rows — `GET /api/v1/query` and `GET /api/v1/query_range` — and those two are not unimplemented routes: their 501 is the `deps.Collector == nil` branch on the lean test fixture, and `query.go`'s wired behaviour (the 200, the degraded 200, the 422 allowlist refusal, the six parameter-layer 400s) is asserted in the same file at `:541-586`. The row's earlier counts of 21 — and then of 29 — were both carry-forwards: logs and the three `/ws/*` endpoints, named as "finding 1", merged as WP29 and WP35, and `/stats` and `/drift` after them on the M4 line. None was ever re-counted against the tree until WP48 did it.

**Closed 2026-12-22 at v0.1.4** (tip `5e5b3b7`, merged `d2b4216`, image `sha256:4c198d6b`). The half this
cell kept calling missing — the callback arriving with a real code, the `/token` exchange, the session
minted from the id_token — is now driven end to end against the deployed app instead of probed around, and
the thing that had actually been blocking it since the cell's first draft was **F58**, which no earlier
re-derivation had found: the ES256 verifier checked the DER encoding RFC 7518 §4.1.4 forbids and so
rejected every token a conformant issuer signed, making `/login/callback` answer 500 for every OIDC login
while `go test ./...` and `make e2e` were both green. WP77 fixed it strictly and the app was rebuilt and
rolled. The verification, through the real authorization-code flow with a live freeidp session: `GET /login`
→ 302 to the issuer → `POST /signin` (form-encoded) → 303 → `/authorize` approved → 302 back to
`/login/callback?code=ac_…` → **302**, where the pre-fix answer was
`auth: oidc: id_token signature does not verify (ES256, kid "aCRH0cdcyk3fK5oV")`. The session that callback
minted then authenticates the read path the row asks for: `/api/v1/me` → 200
`{"id":"cmxweb-e2e","source":"oidc","sub":"cmxweb-e2e","role":"read-only"}` — `source: "oidc"` is the
assertion that matters, because a local-mode session answers the same route with a different source — then
`/api/v1/sessions` 200, `/api/v1/sessions/cmux-dev-0` 200, `/containers` 200, `/stats` 200, `/logs` 200.
`/api/v1/audit` answers 403 `role "read-only"`, which is the RBAC table enforced on an OIDC-minted identity
rather than a defect. `/api/v1/version` reports `{"version":"v0.1.4","commit":"9ab05a6353ed59bc58c00a90a4e8aa114423fe1a"}`,
so the binary answering is current `main` and not a stale rollout — the `COMMIT` the kaniko Job was handed is
the commit the deployment serves. M6 is the last row in this table and M4, M5 and M6 are all built, so
closing M3 here closes the plan. |
| **M4** | Terminal + metrics + drift view | **built** — re-derived 2026-12-20 at `4f0909f`,
re-checked 2026-12-21 at `05be9dc`, re-derived again 2026-12-21 at `98b90b8` (WP53); the row
said "not started". Terminal: `internal/api/ws.go` (WP29, `GET /api/v1/ws/exec`) with
`web/src/components/Terminal.tsx` + `pages/TerminalPage.tsx`, graded by
`e2e/journeys/06-terminal.spec.ts`. Metrics: `internal/api/metrics.go` (the `/metrics`
exposition) and `handleSessionMetrics` (`GET /api/v1/sessions/{id}/metrics`), rendered as the
machine page's sparklines — WP38 replaced the two names the page asked for (`cpu`, `memory`)
with the pair the collector allowlist serves (`session_cpu`, `session_memory`) and pinned the
pair against `internal/collector/queries.go`, so page and fixture can no longer vouch for each
other. Drift: `handleSessionDrift` (`GET /api/v1/sessions/{id}/drift`), its DTO, and its
rendering in `MachineDetail.tsx`, `MachineCard.tsx`, `Overview.tsx`, `StatTile.tsx`. The queue
this row carried open came from WP29, and WP53 re-derived all three: one is still open. The
WebSocket metric was closed and never really open: `internal/metrics/exec_sessions.go:7-16`
registers `cmxweb_exec_sessions` ("In-flight pods/exec WebSockets.") and
`internal/kube/write.go:377`/`:386` Inc and Delete it around every exec pump — the file was
generated from the observability §1.2 family table in the WP6 skeleton (`74ba483`) and no
commit has touched it since, so the row listed the gauge as missing from the day the row was
written. The stdin item is closed on the server side: `Terminal.tsx:55` sets
`socket.binaryType = 'arraybuffer'`, `:60` and `:110` send the structured
`{v:1,type:'resize',cols,rows}` frame as JSON text, and `wsExecInbound` (`ws.go:512-523`)
counts non-envelope text as stdin — its own docblock names `Terminal.tsx:107`, which never
changed and still sends keystrokes as text. What survives of the item is the decision its
docblock filed, which side should change; a terminal no one can type into is gone either way.
Still open — the only one of the three: no exec shell/command is specified anywhere. `ws.go:135`
is `var wsExecCommand = []string{"/bin/sh"}`, the docblock at `:130` saying §13.3 is a
terminal, not a command runner, and neither document names an argv. It is a spec gap, not a
defect: `docs/api.md` §13.3 and the openapi `ws/exec` parameters must name the command, and
the Go carries a documented default in the meantime. The wording replaced: "Open, from WP29's
queue: `Terminal.tsx` sends stdin as text where §13.3 says …; no exec shell/command is
specified anywhere …; no WebSocket metric in `internal/metrics`" — three items listed, one
open. From WP37's, **closed by WP42** (`736e305`, which postdates this row's own re-derive —
the row carried a fixed defect as open for eight commits before anyone re-derived it):
`instantQuery` no longer stamps `time=RFC3339Nano` on an un-timestamped read, so the 15 s
instant TTL is reachable. WP46 (`9a364d0`) closed the range half of the same defect:
`named.go`'s `QueryNamedWindow` derives `end` as `time.Now().UTC().Truncate(max(step,
c.cfg.RangeTTL))` instead of a raw `time.Now()`, so a named range read reuses its entry
inside the TTL rather than minting a nanosecond-unique key per call. The visible cost — the
reason WP42 queued it instead of fixing it — is that a sparkline's newest datapoint can sit
up to one `step` behind the present. |
| **M5** | Write path (restart/scale/keys) + audit | **built** — re-derived at `4f0909f`,
re-derived again 2026-12-21 at `98b90b8` (WP53); the row said "not started". Server:
`handleSessionRestart`, `handleSessionRollout`, `handleSessionScale`, `handleSessionKeys`,
`handleSessionKeysAuthorized` (PUT), `handleSessionHostKeyRegenerate` (sessions.go),
`handleSessionSecretReveal`, `handleAudit` (audit.go), `handleUsers` / `handleUserRole` / the
three token routes (users.go). SPA: `web/src/api/client.ts` exposes 45 methods and **all 45
have call sites** in `pages/` + `components/` — which retires WP38's hand-forward claim that
the users, token, lease and config-history writes "have no SPA call sites yet". The confirm
gate is closed on both halves: WP27's server-side `confirm=true` check and WP38's `write()`
replaying the confirmed call under the dry-run probe's idempotency key. The audit actor is
settled by WP36 (`via: [oidc, local, token, none]` in `api/openapi.yaml` and mirrored in
`web/src/api/types.ts`). The queue this row carried open came from WP31, and it is not the
five items the wave-17 package counted: the row itself lists six, and WP53 re-derived all
six — five close outright, and the sixth closes on the Go side only. `X-DryRun` declared in
api.md but never set: closed by WP40, the
setter now the writer's — `internal/api/response.go:77`'s `const HeaderDryRun` and `:85`'s
`writeDryRun` doing `w.Header().Set(HeaderDryRun, "true")`; the production setter, not the
`audit_test.go:197` fixture that sets the header by hand. `Retry-After` on 429: closed by
WP40 — `writeRateLimited` (`response.go:99`) is the one place a 429 is written and it sends
the header rounded up and never zero (`response_test.go:232`), and `docs/api.md:960` says it
in its own words: "*Contract vs code, recorded by WP31, closed by WP40.*"
`Error.error.required` vs Go's `,omitempty`: closed by WP40 — `internal/api/dto/dto.go:31`
is `Error ErrorDetail json:"error"`, the member always emitted, pinned by the same
`response_test.go:187` block that covers the other two. Three routes the spec omits: closed
by WP40 — the header comment at `api/openapi.yaml:22-30` names them (`/`, `/assets/*`,
`/api/openapi.yaml`) and records the count going 46→49 paths carrying 51 operations. The
RequestID sweep: open wording on a closed item — *(corrected in wave 15: 95 writer call sites
on the tree, 4 of them taking no request — see
`docs/work-packages/wave15-requestid-logs.md`)* — folded out of the queue and into the
record. `session_not_found` vs `not_found`: closed on the Go side, one wording decision still
open on the spec side — every 404 in the tree goes through the shared `notFound` helper
(`response.go:331`), which emits `not_found` on every session route too (`sessions.go:112`,
`ws.go:349`, `ws.go:561`, `leases.go:41`), while the spec's per-path 404s say
`session_not_found`; `docs/api.md` §1.3 has carried the divergence — recorded, narrowing
filed as a follow-up — since wave 11 (`d5ed751`). Five of the six close as defects or
carry-forwards; the sixth is a wording decision on the spec, not a defect. The wording
replaced: "Still open, from WP31's queue: the RequestID sweep … and three routes the spec
omits." |
| **M6** | v1.1: leases, config editor, version surface | **built** — re-derived at `4f0909f`,
re-derived again 2026-12-21 at `98b90b8` (WP53); the row said "not started". Leases:
`internal/api/leases.go` (`POST` + `GET /api/v1/sessions/{id}/leases`, and
`POST /api/v1/leases/{leaseId}`, one handler dispatching issue/action/revoke/rotate) with
`issueSessionLease` / `revokeLease` / `rotateLease` / `sessionLeases` all called from the
SPA. Config editor: `internal/api/config.go` (env read + PUT, files read + PUT, history,
per-revision diff) rendered by `ConfigAndKeys.tsx` — the inline env input PUTs with the
`If-Match` taken from `resourceVersion`, the file textarea base64s its content and PUTs with
`cfg.etag` — plus `configHistory` and `configHistoryDiff` call sites. Version surface:
`internal/api/version.go` and `Settings.tsx`, which also probes
`api.query('prometheus_build_info')` — one of M3's two remaining stub rows, whose 501 there
is the no-collector branch, so the deployed binary answers it and the test fixture does not.
The queue this row carried open came from WP28, and WP53 re-derived all three: all three are
closed. `GetSecret`'s missing `ctx` parameter: `internal/kube/cache.go:111` is
`func (c *Client) GetSecret(ctx context.Context, name string)` — the docblock at `:105-110`
recording the `context.Background()` under the old nolint as gone, the request context and
the signal context each supplied by its caller — and `cache_test.go:312` and `:355` exercise
it. Config PUT bodies not dto shapes: all four PUT routes the spec declares now carry a named
request shape the Go matches — `putAuthorizedKey` → `AuthorizedKeyRequest`
(`api/openapi.yaml:2442`) and `dto.AuthorizedKeyRequest` (`sessions.go:616`);
`putUserRole` → `RoleChangeRequest` (`:2661`) and `dto.RoleChangeRequest` (`users.go:138`);
`putConfigEnv` → `ConfigEnvWriteRequest` (`:2499`) and the named local `configEnvWriteRequest`
(`config.go:183`, whose docblock at `:176` cites the operation it mirrors); `putConfigFile` →
`ConfigFileWriteRequest` (`:2512`) and `configFileWriteRequest` (`config.go:190`) — none of
the four still answers with a hand-typed body. The TOML parser dependency: resolved by never
adding one — `go.mod` carries no TOML module (the direct list is client_golang, x/crypto,
x/net, yaml.v3 and the three k8s modules) because WP28 itself shipped `validateTOMLContent`
(`config.go:526`), whose docblock at `:518` states the arrangement: a structural check rather
than a full grammar, the full TOML implementation left in FOLLOW-UPS as a dependency question.
The dependency is closed; the full-grammar follow-up remains, named as a follow-up rather
than a defect. The wording replaced: "Open from WP28's queue: config PUT bodies are not dto
shapes (item 5), the TOML parser dependency (item 11), and `GetSecret`'s missing `ctx`
parameter." |
| **M7** | The store becomes real — Postgres behind the existing `DriverPostgres` seam | **built 2026-12-23** — added by the 2026-12-23 expansion, and sequenced first because it is requirement 3's prerequisite half (§8.1 D1). **This row also records a contradiction it resolves:** M6 is marked **built** while `store.Open()` (`store.go:134`) still returns `ErrUnsupportedDriver` for `postgres` and `go.mod` carries no pg driver — so the deployed app runs an in-memory audit log that resets on every pod restart while the plan calls v1.1 complete. The honest reading is that M6 shipped its API surface and not its persistence, and the three new requirements are the forcing function to write `internal/store/postgres.go` rather than a reason to re-open M6. Scope is per-data per D1: `Users()`, `Namespaces()` and `TerminalSessions()` join the `Store` interface; `MigrationsDir` — a field that has existed and been unused since wave 1 — **does not get a schema, and this row's original wording was wrong about how**: it names a filesystem path, while the container runs `readOnlyRootFilesystem: true` with only an emptyDir `/tmp` (`30-deployment.yaml.tmpl:109`), so a migrations directory needs a volume the app does not have. M7 ships `internal/store/schema.go` consts instead and the field stays unused, with `//go:embed migrations/*.sql` — the repo already embeds twice, `api/embed.go` and `web/embed.go` — as the route when the first column change lands; `deploy/templates/50-store.yaml.tmpl` adds the cnpg `Cluster`. **Verify:** `go test -tags integration ./internal/store/...` with a `CMXW_TEST_DSN`-gated table test — the tag is load-bearing, because `make test` (`Makefile:203`) runs plain `go test ./...` with no `-tags` and would otherwise compile zero of `postgres_test.go` — plus `/readyz` passing the store `Ping`, and `make render-check` green on the new template. **Rollback:** the memory branch is untouched — but "config selects, so reverting is one config line" was false as written, and the row has been carrying it since the expansion: `cmd/cmxweb/config.go:486` hardcodes `store.Config{Driver: store.DriverMemory}` and the parsed config has no `db:` section at all, so there is no line to flip until one exists. Adding it is WP97's, and without it M7 merges green and the deployed binary still runs memory. **Closed** by WP95 `19d8bf6` (the cnpg `Cluster`), WP96 `d0cd1a4` (the driver: `postgres.go` 862 lines, the schema consts, the three memory mirrors, and `ErrUnsupportedDriver` deleted) and WP97 `b968844` (the `db:` key, shipping `driver: memory` so the flip the row always promised is now a real one-line change). Every Verify clause is met on the merged tree: `go test -tags integration ./internal/store/...` ran **21/21 against a live scratch database** on the cnpg pod — which is the clause's whole point, since the untagged suite grades the fake's behaviour rather than the server's, and the live run duly found four defects no fake could surface (`OFFSET $0` in `PostgresUsers.List`, ns-vs-µs timestamp pinning, a `Sessions()` ordering assertion, a missing empty-slice guard in `seedUser`); `/readyz` now pings the store; `make render-check` and `make -s lint` exit 0; `make e2e` 61 passed. |
| **M8** | Tenancy — users, namespace grants, server-scoped surfaces | **not started** — requirement 1's identity half, and the row v2 3.2 promoted into. Carries D2 (one namespace per user, keyed on `sub`) and D3 (impersonation, and the ClusterRole it costs). `handleUsers` becomes store-driven, the auth resolver attaches the subject's grant set, `/api/v1/me` answers the namespaces, and `GET /api/v1/sessions` gains `?namespace=` defaulting to the subject's grants for non-admins — the server-side half of scope, so the UI never filters a fleet it can see. **Verify:** a contract test that a member holding one grant cannot enumerate a machine in another namespace, enforced at the route, not by a hidden list; `web/src/api/client.test-d.ts` for the new types; a new Playwright journey for grant CRUD. |
| **M9** | Provisioning — the create/delete machine wizard and the end-user namespaces | **not started** — requirement 1's machine half; promotes v2 3.1 (wizard) and 3.6 (namespaces beyond `ade-sandbox`) together, since D8 makes them one change. The largest structural edit in the expansion is `internal/kube/cache.go:214-226`: every lister is `.Pods(c.cfg.Namespace)` against a single `CMXW_KUBE_NAMESPACE`, so multi-namespace is a structural change, not a config edit — and Q4's escape hatch ("the label selector designed so v2 can widen it") is what makes the rollback exact: the selector degenerates to `ade-sandbox` only, which is byte-identical to today. New `deploy/machine-templates/` + `internal/kube/machine.go` render and apply the bundle; `POST`/`DELETE /api/v1/sessions/{id}` become the first create/delete routes the API has. **Verify:** bundle rendered against fixtures, a hand-applied render reaching `Running`, and a Playwright journey that creates in a scratch namespace, sees it in the list, and deletes it. |
| **M10** | The persistent terminal engine | **not started** — requirement 2, the one the user marked ESSENTIAL; promotes v2 3.5 and, conditionally, 3.7. Built on D4 (tmux in the target container — **verified present, `tmux 3.4` in both machine images, 2026-12-23**) and D5 (tmux holds the bytes, the store holds the metadata). `handleWSExec` goes from 1:1 socket↔stream to a 1:N hub — the session object owns the `ExecStream` and fans `Stdout` to N attached `wsConn`s, which `wsConn.write`'s mutex (`ws.go:176`) already makes safe — and `/ws/live`'s resume-token protocol (`wsLiveRegistry` `:1245`, `wsLiveResume` `:1252`, close code `4402`) is generalized to exec rather than a second resume protocol being invented. **It closes M4's last open item as a side effect:** `ws.go:135`'s `var wsExecCommand = []string{"/bin/sh"}` — filed as "a spec gap, not a defect" because no document named an argv — becomes `tmux new-session -A -s <name>`, which names the argv and attaches-or-creates in one argument. Three spec edits ride along, each filed rather than absorbed silently: `wsExecID()` (`:504`) mints a fresh `exec_<hex>` per socket where a session object must supply the id (a wire-contract change, since §13.3 declares `pid`); `wsExecLimit = 2` (`:113`) must be re-read as a cap on *sessions*, not sockets, once multi-tab attach exists; and the UI must warn that **pausing a machine (replicas 0) kills its tmux sessions**. `tmux -L cmux-<appuser>` scopes sessions per app-user, without which Alice can attach Bob's session on a shared machine. **Verify:** `ws_test.go` extended to disconnect mid-run, reconnect, and assert output continuity; the e2e journey types, reloads, and asserts the same session with its prior output. |
| **M11** | The manager as broker/gateway | **not started, and conditional in size** — requirement 3's exposure half, promoting v1.1 2.2 (WS-PTY enablement). **Corrected by the M11 spec walk:** the machine side has not run `serve --ws`, but it does not need an image change to — the deployed image's entrypoint already gates the mode on `CMUX_WS_LEASE_FILE`, `CMUX_WS_PORT=7777` is already in `cmux-dev-0`'s env, and the lever is a machine template in *this* repo. The only genuinely cross-repo ask is an entrypoint that runs both modes, and that is optional. What blocks M11 is not the other repo: it is [F119](FOLLOW-UPS.md) — `internal/lease` implements a schema the daemon cannot read, and the lease file has never been written by anything. Its size is a function of D4 and D6, and both are now answered in the cheap direction — tmux for transport, one port for topology — so **M11 collapses to the lease enablement plus the exposure documentation, and the expansion is four milestones, not five.** It re-expands only if D6's rejected option returns (users demanding native SSH through the manager) or if the app moves to two replicas. **The stated reason was false and is corrected in [F121](FOLLOW-UPS.md):** `wsValidResumeToken` is a prefix *shape* check, replica-independent, and 4402 fires only on malformed tokens. An unknown-but-well-formed token resyncs to a fresh state on `/ws/live` and *creates a new session* on `/ws/exec` — so the real two-replica failure is a **silently lost terminal**, not a loud close, which is a worse tripwire. The row also names `wsLiveRegistry` as the process-level map; there are three — `wsExecHub` is the one that matters for terminals, and `wsStreams` holds §14's per-subject counters. **Verify — corrected by the spec walk, all three original clauses:** "lease issued" *is* expressible today (the fake runs the real `cmxweb`); "PTY streams" is already proven by journey 19 and proves nothing about WS-PTY, which is the daemon's frame protocol, not `pods/exec`; and "daemon authenticates" is **not expressible** — there is no daemon in the harness, and a fake one's auth grammar would be reverse-engineered from the same binary strings, grading a guess against a guess (the F64 class). `make render-check` is struck entirely: it diffs `deploy/plain-yaml` against `deploy/templates/`, M11 changes neither, and `deploy/machine-templates/*.yaml.tmpl` is explicitly not rendered by it. The right gate for machine-template work is `internal/kube/machine_test.go`. |


**M1 is the gate.** *(Superseded for M2 on 2026-12-18, by your instruction: M2's scaffold was
started with M1's approval still outstanding, deliberately, accepting that wave 2 may have to
rework Go code if the review changes the mockups. Nothing in M2+ should start before the architecture and the mockups are
approved, because Q1 (auth) and Q6 (framework) are both expensive to change later.


## 10. In flight

The live handoff: what is being worked right now, and what is queued behind it. **This section
is rewritten, not appended to,** by whatever commit changes in-flight state — a handoff that
accumulates becomes a second changelog, and the changelog already exists in git. Everything
here is derived from the tree and the cluster at the moment of writing, not carried forward.

**As of 2026-12-27, `main` at `7b907c9` — the login form is reachable in a browser again and deployed (`c7b3ef38…`), and the coverage grader now grades behaviour and reports 32 gaps instead of 47/47:**

| Item | State | Owner / next action |
|---|---|---|
| **v0.1.6 release** | **shipped.** Cut from `ef3716a`, built in-cluster by kaniko as `10.10.111.134:5000/ade-sandbox/cmux-manager-web@sha256:8c7a9a61358130a7e2566c1e11544e58393d2e90c3fa6be5359a6a76437af807`, pinned at `Makefile:103`, rendered into `deploy/plain-yaml/`, committed `a70205f`, tagged, pushed, and rolled to the live `ade-sandbox` Deployment. Verified on the running pod: `/healthz` 200, `/readyz` 200, `/api/v1/version` 401 unauthenticated, `/` 401, `/login` → 302 to the issuer with a live PKCE challenge and the registered `redirect_uri`. CI on `a70205f`: 8/8 checks `success`. The build needed an explicit `NODE=k8s-ctrl` — see [F77](FOLLOW-UPS.md). | The release row itself is closed, and so is every milestone it gated: M7 and M8 closed, M9 and M10 delivered, reviewed and e2e-proven, wave 41 complete at `fd8eb9d`. `Makefile:103` still pins this digest, which is the point — a release pins what it shipped. The live pod still runs the v0.1.6 image, and the hold that kept it there has expired: the cluster was deliberately behind the tree *until the milestone closes*, and the milestone has closed. The rebuild and dogfood roll are now eligible. What is still deliberately not rolled is the work in flight on branches, because a dogfood roll should carry a tree whose verification has landed, not one mid-flight. |
| **M7–M11** | **M7 closed; M8 closed; M9 and M10 delivered, reviewed, and e2e-proven; M11 nearly nothing.** All five wave-41 packages merged, the last at `fd8eb9d`. WP108's two journeys (18 provisioning, 19 terminal persistence) and the fake's write verbs and PTY bridge landed, and the merge carried two Go fixes WP108 found by walking its own journeys: `handleSessionDelete` passed a pod name to `DestroyMachine` where a StatefulSet name was wanted, so **every teardown had 204'd having torn nothing down**, and the exec stream was created under the request context, so **sessions died with their sockets** — requirement 2's persist-and-reattach had never worked against a real cluster. Both are now fixed and the resume protocol is proven end to end. | **Wave 41 is done.** The wizard-correctness package (F109, F110) merged too: the `{id}` spine now resolves a StatefulSet name to its pod, so the wizard lands on the machine instead of an ErrorPanel, and the image field is required at four sites that now agree. The matrix re-derivation merged at `800fb21`. The test-strength package (F111, F112) merged at `86e095b`. The exec stack has since had two further passes: the reaper (F116 — the hub owns and reaps its own idle sessions, so two abandoned terminals no longer block a subject's exec slots forever) and the ordering fix (F123 — the exec frame now leads every socket by gate not by luck, verified 1-failure-in-20 on `main` against 0-in-20 on the branch). **The post-merge review of `fd8eb9d` returned two major findings against the wave's own Go fixes**, and they outrank everything else in flight: **F115** — the teardown's ordinal-strip fallback can name a *different* machine and destroy it, a regression that makes `main` worse than before the merge and must be fixed before any dogfood roll — and **F116** — `context.WithoutCancel` made the sessions persist *and* immortal, so a subject's two exec slots never come back and every later dial answers 4409 forever. F116's fix is in flight; F115 is serialised behind the wizard package because both touch `internal/api/provision.go`. The wizard package (F109, F110) and the M11 spec are in flight alongside them. After them: the live rebuild and the dogfood roll, held until milestone close and now eligible, then M11 — still the only unstarted milestone, and the one that collapses to near-nothing given D4/D6, the machine-side `cmuxd-remote serve --ws` being cross-repo in `ade-sandbox-containers`. |
| **Open register residue** | **138 headings / 138 statuses — 122 Closed, 11 Open, 5 Recorded** as of `7b907c9`. The open set: **F3** (TOML grammar, open by designation), **F61** and **F64** (external — a real browser and a second IdP user respectively), **F119** and **F122** (the lease-schema either/or, held together deliberately), **F134** (CI never runs the nine Postgres round-trip tests), **F136** (the audit list's three filter columns — a write-tradeoff judgment, on the fastest-growing table in the schema), **F140** (the security review's residue, narrowed: F5's residual dial window, no PSA label on managed namespaces, two accumulation notes), **F144** (the login form was unreachable in every gated profile and the suite pinned that as the contract — fixed and deployed, the durable half is the profile axis), **F145** (the coverage grader graded selector presence, not behaviour) and **F146** (the reachability record carries no provenance, so `--reach` can grade a tree that has since changed). **F135**, the `make deploy` exit-code split, closed on merge. Two of this wave's merges also renumbered: `wp-deploy-sa` and `wp-store-indexes` both branched from `bbc497d`, one commit before `b037130` filed a *different* F134, so each independently invented an F134 of its own — they landed as **F135** and **F136**. The WP107 review's eleven findings — **F98–F108** — are all closed by `70d4276`, one commit each on `wp107-web-fixes`. F98 is the entry that indicts the round's own work: F97 fixed the resume *grammar* while the page persisted a row the hub never minted, so the resume protocol still never engaged — the fix makes the hub the sole minter and F97's registration load-bearing. F99 stops the 3s retry loop against permanent close codes; F100 keeps the tear-down's result; F102 checks the machine on both sides of a resume token. Open set: F3, F61, F64 (external) plus **F87 and F88**, unassigned since M8's review. | The register's detection record now spans three methods: a number that moved (F95's 3.7x), a gate nobody ran (F96's `go test ./...`), and a review that read the diff against the Go side (F98's two minters). Each of the three found something the green suite could not. F87 and F88 closed at `1f5cc17` — the last two in-repo opens from M8's review — and the open set is now F3, F61, F64 (external or by design) plus two this wave's own verifications produced: **F109 and F110**, the wizard landing on a non-pod name and the image default promised in three places and enforced nowhere, both from WP108's e2e work. **F111 and F112** — the two surviving mutations from the `wp8788-pagination` merge verification — closed at `86e095b`. The detection record now spans four methods: a number that moved (F95), a gate nobody ran (F96), a review that read the diff against the Go side (F98), and **a mutation that survived** (F111, F112) — the first two entries in the register whose defect is a missing assertion rather than wrong code, and the first two closed by adding the assertion the mutation proved absent. F112's own entry records the limit of its fix: the 60-row seed defeats every default cap this repo has used, and a cap of 100 would still ship — an independently re-run mutation confirmed exactly that, and the entry says so instead of claiming a proof it did not earn. |
| **Mockups serving** | Served at `http://10.10.111.145/` via the `cmux-mockups-lb` LoadBalancer, after the previous URL (`10.42.2.73:8080`) died — a pod rollout rotated the pod IP the old address pointed at. All 16 HTML pages and all 5 assets verified 200 through the LB. | The manifest is now committed at [`deploy/mockups-lb.yaml`](deploy/mockups-lb.yaml) — byte-identical to the live object, with the address documented as MetalLB-assigned rather than declared. The durable variant (a small Deployment serving the `workspace-cmux-dev-0` PVC, so the server stops dying with the dev pod) is offered and not yet accepted. |

---

**Next:** [architecture](architecture.md) → [data-flow](data-flow.md) → [ux](ux.md) →
[mockups](mockups/)
