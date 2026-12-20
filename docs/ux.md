# User experience

Status: **draft for review** · Last updated: 2026-12-17 · Related: [plan](plan.md) · [design](design.md) · [architecture](architecture.md)

---

## 1. What the user is actually doing here

Not "managing Kubernetes." The user is someone running coding agents on remote machines and
wants to know: **which machines are up, which agents are waiting on me, and what's different
since yesterday.** Everything in the IA follows from that.

Three jobs, in priority order:

1. **Triage** — something is wrong or behind. Find it, fix it.
2. **Connect** — get into a machine's terminal or add it to the cmux app.
3. **Attend** — see which agents need input before they sit idle and burn budget.

## 2. Information architecture

```
                         ┌──────────────────────────────────────┐
                         │ Overview         (default landing)   │
                         ├──────────────────────────────────────┤
                         │ Machines                             │
                         │   └─ /machines/{name}                │
                         │        ├ Overview  Logs  Terminal    │
                         │        ├ Config     Secrets  Metrics  │
                         ├──────────────────────────────────────┤
                         │ Needs attention      (inbox, badge)   │
                         ├──────────────────────────────────────┤
                         │ Config & keys     (cluster-wide)      │
                         ├──────────────────────────────────────┤
                         │ Audit                                 │
                         ├──────────────────────────────────────┤
                         │ Settings                              │
                         └──────────────────────────────────────┘
```

Ten screens, plus login — the table below lists all eleven, and the prose used to say "nine",
counting Secrets as a v1.1-only screen and therefore not one of the v1 set. It is a screen; it is
versioned 1.1. **Needs attention** re-enters the table here: the prose has always called it a
first-class screen, and `docs/mockups/` renders it on its own
([`attention-mobile.html`](mockups/attention-mobile.html)) — the omission was the table's drift,
not the screen's. Of the eleven, the mockup set tabulated in
[design §8](design.md#8-the-mockups) covers Overview, Machine detail, Terminal + logs, Config &
keys, and Needs attention; **Login, Machines, Secrets, Audit, and Settings have no mockup** —
the gap is recorded here rather than invented away. Two of the screens below are unusual and
worth defending:

- **Needs attention** is a first-class screen, not a filter on Machines. Its job is the
  agent-status question — *which agents are waiting on me* — which has no other home and is the
  highest-frequency reason to open the app.
  **Two numbers live on this screen and the wireframes used to conflate them.** The *total* is what
  the heading and the mobile `All 4 →` link carry; the *unread* count is what the mobile tab-bar
  badge carries, and it is the smaller of the two because `[Mark all read]` exists. The mockups
  render four items — two needs-input, two drift — with badge `2` and `All 4 →`; the ASCII
  wireframes now match. A future reader who sees `(2)` next to `All 4` should read it as unread,
  not as a disagreement between the two files.
- **Config & keys** is cluster-wide and separate from per-machine config. The env vars and agent
  config files are shared ConfigMaps (`ade-agent-env`, `ade-agent-files`) applied to every
  machine; editing them once and seeing which machines pick it up is the whole feature.

### Navigation

**Desktop (≥1024px):** fixed left sidebar, 240px, collapsible to 64px icon rail. Breadcrumb in
the top bar. Content max-width 1440px, left-aligned with a right metrics rail on detail screens.

**Tablet (768–1023px):** sidebar collapses to the icon rail automatically.

**Mobile (<768px):** no sidebar. Top bar with a hamburger opening a full-height drawer, plus a
**bottom tab bar** of the four screens actually used on a phone: Overview · Machines · Attention
· You. Bottom tab bars are the honest answer on touch — top bars and hamburger menus fail the
"one-handed while holding the other device" case this app is most likely to be used in.

## 3. Screen inventory

```
Login · Overview · Machines · MachineDetail · Needs attention · Logs · Terminal ·
  Config & keys · Secrets · Audit · Settings
```

| Screen | Job | v |
|---|---|---|
| Login | get in, or fall back to local credentials when freeidp is down | 1 |
| Overview | fleet at a glance; the attention inbox; version drift | 1 |
| Machines | the full list, filterable and sortable | 1 |
| MachineDetail | one machine: overview, logs, terminal, config, secrets, metrics | 1 |
| Needs attention | the inbox: which agents are waiting on you; the heading carries the total, the badge the unread | 1 |
| Logs | follow logs, tail, filter | 1 |
| Terminal | xterm on the machine | 1 |
| Config & keys | shared env + config files across the fleet | 1 |
| Secrets | key inventory with fingerprints; audited reveal | 1.1 |
| Audit | who did what | 1.1 |
| Settings | auth mode, Prometheus/Grafana URLs, defaults | 1 |

### ASCII wireframes

#### Overview — desktop

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ ◧ cmx  ·  ade-sandbox            ⌘K  search…           ● live    ◐ sam  ⚙  │
├────────────┬─────────────────────────────────────────────────────────────────┤
│            │  Overview                                       [Helm] [Refresh]│
│ ◧ cmxweb   │  ─────────────────────────────────────────────────────────────  │
│            │                                                                 │
│ Overview   │  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌──────────────────┐  │
│ Machines   │  │  4       │ │  3       │ │  1       │ │  2 drifts        │  │
│  ──────    │  │ machines │ │ running  │ │ needs    │ │  ↑ see below     │  │
│  Attention │  │          │ │          │ │  input   │ │                  │  │
│   ②        │  │          │ │          │ │          │ │                  │  │
│  Config    │  └──────────┘ └──────────┘ └──────────┘ └──────────────────┘  │
│  Audit     │                                                                 │
│  Settings  │  Machines                              ▦ Grid   ☰ List        │
│            │  ┌──────────────────────┐  ┌──────────────────────┐           │
│            │  │ ● cmux-dev-0         │  │ ● orca-dev-0         │           │
│            │  │   cmux · v0.65.2     │  │   orca · v1.4.1      │           │
│            │  │   4/16Gi ▓▓▓░░ 31%   │  │   4/8Gi  ▓▓▓▓▓░ 62%  │           │
│            │  │   ⚡ Running  ⏱ 12d  │  │   ⚠ Needs input  2h  │           │
│            │  │   [Terminal] [⋯]     │  │   [Terminal] [⋯]     │           │
│            │  └──────────────────────┘  └──────────────────────┘           │
│            │  ┌──────────────────────┐  ┌──────────────────────┐           │
│            │  │ ● brave-otter-0      │  │ ◌ brave-otter-1      │           │
│            │  │   cmux · v0.65.2     │  │   cmux · v0.65.2     │           │
│            │  │   2/8Gi  ▓▓░░░░ 24%  │  │   Paused · 0 replicas│           │
│            │  │   ⟳ Idle  1d         │  │   [Resume]           │           │
│            │  └──────────────────────┘  └──────────────────────┘           │
│            │                                                                 │
│            │  Needs attention (4)                    [Mark all read] [→]    │
│            │  ┌────────────────────────────────────────────────────────┐    │
│            │  │ ⚠ orca-dev-0    agent idle 2h — waiting on approval   │    │
│            │  │ ⚡ brave-otter-0 claude — needs input since 14:02     │    │
│            │  │ ✖ orca-dev-0    image drift — v1.4.1 → v1.4.3 (3d)   │    │
│            │  │ ✖ cmux-dev-0   config drift — BUN_VERSION 1.4.1→1.4.2│    │
│            │  └────────────────────────────────────────────────────────┘    │
└────────────┴─────────────────────────────────────────────────────────────────┘
```

#### Overview — mobile

```
┌──────────────────────────┐
│ ◧ cmxweb          ⚙      │
├──────────────────────────┤
│ Overview                 │
│                          │
│ ┌────┐ ┌────┐ ┌────┐     │
│ │ 4  │ │ 3  │ │ 1  │     │
│ │all │ │run │ │ att│     │
│ └────┘ └────┘ └────┘     │
│ ┌────────────────────┐   │
│ │ 2 drifts ↑         │   │
│ └────────────────────┘   │
│                          │
│ Needs attention   All 4 →│
│ ┌────────────────────┐   │
│ │ orca-dev-0         │   │
│ │ idle 2h · approval │   │
│ ├────────────────────┤   │
│ │ brave-otter-0      │   │
│ │ needs input 14:02  │   │
│ └────────────────────┘   │
│                          │
│ Machines  ▦ ☰            │
│ ┌────────────────────┐   │
│ │● cmux-dev-0        │   │
│ │ cmux v0.65.2       │   │
│ │ ▓▓▓░ 31%  4/16Gi   │   │
│ └────────────────────┘   │
│ ┌────────────────────┐   │
│ │● orca-dev-0        │   │
│ │ orca v1.4.1  ⚠     │   │
│ │ ▓▓▓▓▓ 62% 4/8Gi    │   │
│ └────────────────────┘   │
├──────────────────────────┤
│  ◧      ▤      ⚠     ◐   │
│ Over  Mach  Attn  You    │
└──────────────────────────┘
```

#### Machine detail — desktop

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ ◧ cmx  ·  Machines  /  cmux-dev-0        ⌘K                ● live   ◐ sam  │
├────────────┬─────────────────────────────────────────────────────────────────┤
│            │  ● cmux-dev-0                                       [⋯ Actions]│
│  …         │  cmux runtime · StatefulSet 0 · 120Gi iscsi-ext4               │
│            │  ────────────────────────────────────────────────────────────  │
│            │  [Overview] [Logs] [Terminal] [Config] [Secrets] [Metrics]     │
│            │  ────────────────────────────────────────────────────────────  │
│            │  ┌────────────────────────────┐ ┌───────────────────────────┐  │
│            │  │ CPU   ▓▓▓▓▓░░░░░  31%       │ │ Memory                    │  │
│            │  │       4 cores · 12m avg 1h  │ │  4.9 / 16 Gi  ▓▓▓░░ 31%  │  │
│            │  │       ↗ open in Grafana     │ │  ↗ open in Grafana        │  │
│            │  └────────────────────────────┘ └───────────────────────────┘  │
│            │  ┌────────────────────────────┐ ┌───────────────────────────┐  │
│            │  │ Uptime  12d 4h              │ │ Image                     │  │
│            │  │ Restarts 3 (last 11d ago)   │ │ running v0.65.2.2         │  │
│            │  │                              │ │ desired v0.65.2.2 ✓       │  │
│            │  │                              │ │ latest v0.65.2.4 ↑        │  │
│            │  └────────────────────────────┘ └───────────────────────────┘  │
│            │                                                                 │
│            │  Workspaces (3)                                                │
│            │  ┌─────────────────────────────────────────────────────────┐   │
│            │  │ ~/workspace/ade-sandbox-containers   ⚡ 2 agents  4m    │   │
│            │  │ ~/workspace/cmux-manager-web         ⟳  idle       1h   │   │
│            │  │ ~/workspace/notes                     —  no agents  3d  │   │
│            │  └─────────────────────────────────────────────────────────┘   │
│            │                                                                 │
│            │  Events (last 24h)                                            │
│            │  14:02  BackOff   Container started, exit 137    [→ Logs]    │
│            │  09:41  Killing   Stopping container cmuxd                   │
│            │                                                                 │
│            │  Access                                                       │
│            │  SSH  cmux@10.10.111.139:2222          [Copy]                │
│            │  WS   10.10.111.139:7777               [Copy]                │
│            │  Lease  —  not enabled                   [Issue]  (v1.1)     │
└────────────┴─────────────────────────────────────────────────────────────────┘
```

#### Terminal — desktop

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ cmux-dev-0 · Terminal              ○ attached  ⧉ 80×24   ⟳  ↓  ✕           │
├──────────────────────────────────────────────────────────────────────────────┤
│ ┌────────────────────────────────────────────────────────────────────────┐  │
│ │ cmux@cmux-dev-0:~$ ls workspace/                                      │  │
│ │ ade-sandbox-containers  cmux-manager-web  notes                       │  │
│ │ cmux@cmux-dev-0:~$ go version                                         │  │
│ │ go version go1.26.8 linux/amd64                                       │  │
│ │ cmux@cmux-dev-0:~$ ▊                                                   │  │
│ └────────────────────────────────────────────────────────────────────────┘  │
├──────────────────────────────────────────────────────────────────────────────┤
│ font 14 ▾ │ encoding UTF-8 │ session: exec (SPDY)  │ ⌘K command palette    │
└──────────────────────────────────────────────────────────────────────────────┘
```

#### Config & keys — desktop

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ Config & keys                            [Export] [New change]  [Save all]  │
├──────────────────────────────────────────────────────────────────────────────┤
│ [ Environment ] [ Agent files ] [ Secrets ]                                │
├──────────────────────────────────────────────────────────────────────────────┤
│  ade-agent-env · ConfigMap · 18 keys · updated 3d ago                       │
│  Applying to: cmux-dev-0 ✓  orca-dev-0 ✓  brave-otter-0 ✓                   │
│  ────────────────────────────────────────────────────────────────────────  │
│  Key                    Value                          Source   Drift      │
│  ANTHROPIC_API_KEY      ••••••••••••  [👁] [⧉]         Secret   ✓ in sync  │
│  OPENAI_API_KEY         ••••••••••••  [👁] [⧉]         Secret   ⚠ on 1 pod │
│  GH_TOKEN               ••••••••••••  [👁] [⧉]         Secret   ✓          │
│  CMUX_SSH_PORT          2222                             Config   ✓         │
│  BUN_VERSION            1.4.2                            Config   ⚠ new     │
│  …                                                                          │
│  [+ Add key]                                                               │
├──────────────────────────────────────────────────────────────────────────────┤
│ Diff against last change (v3 → current)                    [Revert] [Close] │
│  - BUN_VERSION=1.4.1                                                       │
│  + BUN_VERSION=1.4.2                                                       │
└──────────────────────────────────────────────────────────────────────────────┘
```

## 4. Interaction patterns

### Tables → cards, without losing density

The desktop Machines view is a **grid of cards**; the mobile view is a **stack of compact
cards**; and above ~10 machines or on a wide screen with "List" selected, it becomes a real
**table**. All three are the same data with different density, and the user can switch. This is
the one screen where both layouts earn their keep, and forcing a single table on a phone is the
classic responsive failure.

### Drawers over new pages

Config editing, machine actions, and audit-detail open in a **right-side drawer** (640px desktop,
full-width sheet on mobile). Reason: the machine behind the drawer stays visible so context isn't
lost. Only Logs and Terminal get full pages — they're the two screens that need the whole
viewport.

### Command palette (⌘K)

Searches machines by name, jumps to any screen, and runs actions ("restart orca-dev-0"). On
mobile the trigger is a search field in the top bar. This is the single highest-leverage nav
feature once the fleet exceeds ~6 machines, because nobody wants to scan a list they already
know the name of.

### Confirmation, calibrated

A restart, resume, or key rotation is a **confirm dialog** — destructive but reversible. A
`kubectl delete` of a machine, or reverting a config change across the fleet, is a **type-to-confirm**
dialog where the machine name must be typed. Two tiers, not one; a confirm dialog on everything
gets clicked through without reading, which is worse than having none.

### Status as colour *and* shape

The status dot carries the colour **and** a distinct glyph per state (● running, ⚡ needs input,
⟳ idle, ◌ paused, ✕ failed). Colour-only status fails the ~1-in-12 male colour-vision case and
doesn't survive a grayscale screenshot in Slack. Same principle for the drift badge: it says
"2 drifts", not just red.

### Numbers link to their source

Every metric in the UI links to the Prometheus query that produced it; every machine row links
to Grafana. A number nobody can inspect stops being trusted, and this app's whole job is
"trust the fleet view."

### Copy-what-you-need

Connect strings (`ssh -p 2222 cmux@10.10.111.139`) appear as selectable text **with** a copy
button, never as a button alone. Someone on their laptop will want to select and paste into a
terminal directly.

## 5. States every screen must handle

| State | Rule |
|---|---|
| **First load** | skeleton rows, not spinners. A table of 5 shimmering placeholders beats a centred spinner for perceived speed. |
| **Empty — no machines** | an explanatory empty state with the actual next step ("no machines in `ade-sandbox` — apply the manifests"). Never a bare icon. |
| **Empty — no results** | "no machines match `orca`" + a Clear-filters button. Distinct from the above; conflating them is how filters get blamed for everything. |
| **Partial data** | per-panel degradation. Prometheus down ⇒ metrics panels show `—` with "metrics unavailable"; the rest of the page renders normally. A metrics outage must never blank the whole screen. |
| **Stale** | every timestamp is explicit ("checked 4h ago"). Nothing looks current unless it is. |
| **Error** | errors name the failing thing. A 403 says `pods/log — forbidden`, not "request failed". |
| **Reconnecting** | the WS status dot flips and says so, with the backoff countdown. |
| **Reveal in progress** | an audited reveal shows a spinner and writes an audit row even on failure — a *failed* reveal is the more interesting event. |

## 6. Accessibility

- Body text ≥ 15px; the terminal is 14px minimum with a size control.
- 44×44px minimum touch targets on the bottom bar and every tap target.
- Focus visible everywhere, including the card grid and the drawer.
- Status is colour + glyph + text, never colour alone.
- Charts carry an accessible data alternative and a `↗ open in Grafana` escape hatch.
- Contrast: 4.5:1 for body text, 3:1 for large text and UI borders — validated in the `palette-check` gate.
- The terminal is keyboard-first; palette and dialog traps return focus to the trigger.

## 7. Responsive strategy, stated plainly

One breakpoint system, three tiers, and a rule for each:

| Tier | Breakpoint | Layout rule |
|---|---|---|
| Mobile | <768px | single column, bottom tab bar, full-width sheets, 2-up stat tiles |
| Tablet | 768–1023px | icon rail, 2-up cards, no right metrics rail |
| Desktop | ≥1024px | full sidebar, card grid or table, right metrics rail on detail screens |

The hard cases and their answers: the **terminal** (fits mobile by rendering at the screen's
character width with a horizontal scroll rather than wrapping), the **log viewer** (monospace,
truncated lines with tap-to-expand, never overflow-scroll the whole page), the **config
table** (key/value/Source stack into a labeled block per key on mobile), and the **command
palette** (a sheet that slides up from the bottom rather than a centred dialog).

---

**Next:** [design](design.md) for the tokens those mockups are built from.
