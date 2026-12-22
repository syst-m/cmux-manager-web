# Design system

Status: **approved — Vellum is the implemented direction; Foundry and Ledger stay proposed, now ranked (§1.4)** · Last updated: 2026-12-22 · Related: [mockups](mockups/) · [ux](ux.md) · [architecture](architecture.md) · [plan](plan.md)

The look-and-feel layer: colour, type, spacing, components, and the rules the mockups in
[mockups/](mockups/) are built from. Hand-written CSS with tokens — no Tailwind, matching both
sibling repos. [mockups/](mockups/) is the review surface: the implemented direction and both
proposed alternatives, rendered per screen, with a place to record the answer.

---

## 1. Direction

**Implemented: Vellum.** Everything in §2–§6 documents one direction — the warm neutral surfaces
and violet accent that `web/src/styles/tokens.css` ships today, and the eight original mockups.
**Proposed: Foundry and Ledger** (§1.2), added in WP24 and rendered on the three
highest-traffic screens in [mockups/](mockups/), and ranked in §1.4.

This section exists because the M1 gate — `plan.md:289`, *"mockups complete 8/8. `Awaiting your
approval`"* — has been open since before M2 started. It could not close while there was exactly one
design to approve: approving it meant approving the only option on the table. A review needs a
comparison to be a review, so §1.2 puts two more there and §1.3 says what picking one costs.

### 1.1 Vellum — implemented

An operations console that should feel **quiet, dense and confident** — closer to a well-set
instrument panel than to a marketing dashboard. Warm-to-cool neutral surfaces, one violet accent
that is the only decorative colour in the product, status carried by a small set of reserved
severity colours that never double as series colours, and monospace reserved for anything a
machine emitted (logs, terminals, fingerprints, config diffs). Type does the work; colour only
means something. Every number on screen can be traced back to its source.

Three principles that decide most arguments:

1. **Colour must mean something.** Violet is brand and focus only. Severity colours mean state.
   Categorical colours mean *identity of a data series* — never a fourth decoration.
2. **Status is never colour alone.** Every dot carries a glyph and a text label. Same for the
   drift badge and the delta figures.
3. **Density is a feature.** Body text at 15px, tables at 13–14px, terminal at 14px minimum.
   A console you have to scroll to see the fleet isn't a console.

### 1.2 Foundry and Ledger — proposed

Neither is a reskin of Vellum: each changes the *layout system* (shell width, control sizes,
radius, elevation model) as well as the tokens, and each states in its own header what it
optimises for and what it gives up. Both are expressed the way rule 3 requires — hand-written
custom properties, no Tailwind, no CSS-in-JS, no UI kit — and both pass the §7 gate in both modes.

| | **Foundry** ([css](mockups/mockups-foundry.css)) | **Ledger** ([css](mockups/mockups-ledger.css)) |
|---|---|---|
| Optimises | Density and scanning: 72px icon rail, 2px spacing root, 30px controls, flat bordered cells instead of shadows | Reading: white sheet on a cool grey desk, 1360px measure, 8px spacing root, serif figures, tabular numerals in every column |
| Gives up | The 40px hero figure (largest number 30px → 24px), whitespace-led hierarchy, and both webfonts — ships on system-ui + system mono, a flagged departure from §3 | The violet accent (Ledger's is blue), the compact rhythm that packs four tiles per row, and §3's "no display or serif face anywhere" |
| Palette | Inherits Vellum's validated hexes verbatim — the proof a direction can rebuild the layout without touching a gate-validated colour | The only re-stepped ramp: all eight light slots clear 3:1, so light mode needs no contrast relief (§2.4); costs the pastel end of Vellum's set |
| Tokens | 31 of 67 shared tokens differ from Vellum's | 49 of 67 differ, plus one new token kind (`--font-display`) |

### 1.3 What changing direction costs

Rule 3 bans Tailwind, CSS-in-JS and a UI kit, so every value in §2–§5 exists as a hand-written
custom property in **one file**: `web/src/styles/tokens.css` (183 lines, 72 tokens), consumed by
the component rules in `web/src/styles/`. That makes a direction change cheaper to *evaluate* than
in any stack where styling is spread across components — and more expensive to *adopt* than a
theme switch, which is what this document has to say out loud:

- **It is a rewrite of that file, not a switch.** Vellum and Foundry share 67 token names and
  differ on 31 of them; Vellum and Ledger share 67 and differ on 49, and Ledger adds a token kind
  Vellum has no slot for. There is no subset small enough to change "just the accent".
- **No component is theme-independent.** Every component rule reads these tokens, so a direction
  change restyles the whole app at once — including the screens nobody argued about. That is the
  mechanism, not a risk to mitigate: it is why the alternatives are rendered on three screens and
  the other five ship as drawn.
- **The gate moves with it.** §7 checks `--surface` against §2.1; a new direction changes §2.1, so
  the palette manifest (§7) is where the new values get recorded, and `make palette-check` grades
  them before the tokens do.
- **The mockups and the token file must stay in step.** Today they do: all 69 token names shared by
  `mockups.css` and `tokens.css` have identical values. Wave 10's job is to keep that true after the
  rewrite — a direction approved in the mockups and not carried into `tokens.css` is the failure
  mode this package exists to prevent.

### 1.4 The ranking, and where the answer is actually recorded

Added 2026-12-22. Two things this section had never had: a ranking of the three directions, and a
statement of *where the review's answer lives*.

**The ranking.**

| Rank | Direction | Why it sits here |
|---|---|---|
| **1** | **Vellum** — implemented | Approved at the M1 gate on 2026-12-20 and shipped in `web/src/styles/tokens.css`. Everything below is the alternative, not a live contest. |
| **2** | **Foundry** | The cheapest and most reversible alternative in the set. It changes the layout system — 72px rail, 2px spacing root, 30px controls, flat bordered cells — while inheriting Vellum's validated hexes **verbatim**, so §7's palette manifest needs no re-validation and reverting is restoring one file with no colour churn. Its cost is real and flagged: both webfonts go, and the 40px hero figure shrinks to 24px. |
| **3** | **Ledger** | The most expensive, and the only one that changes a *rule* rather than a value. 49 of 67 tokens differ, it adds a token kind Vellum has no slot for (`--font-display`), and it breaks §3's "no display or serif face anywhere" — so adopting it edits §3 as well as §2.1 and §7. |

**The one substantive quality argument in the set belongs to the lowest-ranked direction, and it is
separable.** Ledger's re-stepped ramp clears 3:1 on all eight light slots, which is what lets it drop
the contrast relief §2.4 needs for Vellum's light mode. That is a colour-system win, not a layout win,
and nothing about it requires Ledger's serif figures, its blue accent, or its 1360px measure. If light
mode is ever made a first-class target, the move is to take **Ledger's ramp without Ledger's layout** —
which the current document makes awkward because §1.2 bundles the two. Worth splitting §1.2's table into
palette and layout columns if that ever gets taken up.

**Where the answer is recorded.** [mockups/index.html](mockups/index.html) says *"the radios above are
the record"*. That is not true and it is why this review has read as still-open for two days after the
gate closed: static radio state on a page served over HTTP lives in one browser's DOM for one page load
and never reaches the repository. The radios are an **input device**, not a record. The record is this
section — a direction is adopted when it is named here, in a commit, and the mockups' radio state is
incidental to it. Recorded as part of closing the M1 record rather than as a new approval: the gate is
the user's alone, it closed on 2026-12-20 for the mockup set as drawn, and nothing in this section
reopens it or adopts Foundry or Ledger on their own.

## 2. Colour

### 2.1 Neutral scale

Two surfaces per mode, plus a plane behind them and a raised variant. The light grays lean very
slightly warm, the dark grays very slightly cool — deliberate, and it keeps dark mode from
reading as an inverted light mode.

| Token | Light | Dark | Use |
|---|---|---|---|
| `--plane` | `#f4f4f2` | `#101113` | page background behind cards |
| `--surface` | `#fbfbf9` | `#16181a` | cards, panels, the chart surface |
| `--surface-2` | `#eeefec` | `#1d2024` | headers, table zebra, sunken wells |
| `--surface-3` | `#e4e5e1` | `#262a2f` | hover wash on rows |
| `--border` | `rgba(15,17,21,.10)` | `rgba(255,255,255,.10)` | hairline rings |
| `--border-strong` | `rgba(15,17,21,.18)` | `rgba(255,255,255,.16)` | inputs, dividers between cards |

### 2.2 Ink

| Token | Light | Dark | Use |
|---|---|---|---|
| `--ink` | `#0f1115` | `#eceef1` | primary text, hero figures |
| `--ink-2` | `#4a4f57` | `#a8adb5` | secondary text, descriptions |
| `--ink-3` | `#7a8089` | `#6f7681` | muted, axis labels, timestamps |
| `--ink-on-accent` | `#ffffff` | `#12111f` | text on a filled accent chip |

**Text never wears a data colour.** Values, labels and legends use these four tokens; a coloured
mark *beside* the text carries identity. The one exception is a label set inside a colored fill
(filled chips, meter segments), which takes white or near-black by that fill's luminance.

### 2.3 Accent — violet

| Token | Light | Dark |
|---|---|---|
| `--accent` | `#6250d6` | `#9085e9` |
| `--accent-strong` (hover / active) | `#4f3dbd` | `#a89ef0` |
| `--accent-subtle` (wash behind the selected nav item) | `#ece9fb` | `#241f45` |
| `--accent-ring` (focus ring, 2px) | `rgba(98,80,214,.45)` | `rgba(144,133,233,.45)` |

The accent does four jobs and no others: the logo mark, the selected nav item, the focus ring,
and the *current period* in a sparkline. It is never a status colour and never a chart series —
when a chart needs a series, it draws from the categorical ramp below.

### 2.4 Categorical ramp — the chart palette

Eight hues, **two independently selected steps each** (one for the light surface, one for the
dark surface — not an inversion), in a fixed order that is never cycled.

| Slot | Hue | Light | Dark |
|---|---|---|---|
| 1 | violet | `#6250d6` | `#9085e9` |
| 2 | orange | `#eb6834` | `#d95926` |
| 3 | aqua | `#1baf7a` | `#199e70` |
| 4 | yellow | `#eda100` | `#c98500` |
| 5 | magenta | `#e87ba4` | `#d55181` |
| 6 | green | `#008300` | `#0ca30c` |
| 7 | blue | `#2a78d6` | `#3987e5` |
| 8 | red | `#e34948` | `#e66767` |

**How the order was chosen.** The ordering is the CVD-safety mechanism, so it was enumerated,
not picked by eye: `scripts/palette-search.mjs` runs the validator over **all 5,040 orderings**
of these eight hues with violet pinned to slot 1 (the brand accent), against this project's own
surfaces. **Four pass both modes**, all with identical margins — worst adjacent-pair CVD ΔE
**9.1 light / 8.4 dark** (target ≥ 8) and normal-vision ΔE **19.6 / 19.3** (floor ≥ 15). The
first of those four is adopted: `violet > orange > aqua > yellow > magenta > green > blue > red`.

**The all-pairs cap.** Scatter, bubble and small-multiples charts are scored on *all* pairs, and
no ordering of all eight clears that bar — the method forbids re-stepping a documented palette
to fix it. So those forms carry an explicit three-slot cap. Of the 56 possible triples, **8 pass
all-pairs in both modes**, and the first three slots happen to be one of them: `violet > orange
> aqua` clears all-pairs at three in both modes. Past three series, fold to "Other" or facet.

**The contrast relief rule.** Three light-mode slots sit below 3:1 on `#fbfbf9` — aqua `#1baf7a`
(2.72:1), yellow `#eda100` (2.09:1), magenta `#e87ba4` (2.6:1). That is a documented conditional
relax, and it obligates **visible direct labels or a table view**. Both ship in this app, so the
relief is satisfied structurally rather than per-chart.

### 2.5 Status palette — fixed, never themed

| Role | Token | Hex | On `--surface` | Machine meaning |
|---|---|---|---|---|
| good | `--status-good` | `#0ca30c` | 3.27:1 light / 5.19:1 dark | **Running** |
| warning | `--status-warning` | `#fab219` | 1.79:1 / 9.49:1 | **Needs input** |
| serious | `--status-serious` | `#ec835a` | 2.57:1 / 6.60:1 | **Config / image drift** |
| critical | `--status-critical` | `#d03b3b` | 4.68:1 / 3.62:1 | **Failed** |

Four steps, one pair of values for both modes — a fixed palette in the method's sense. On the
light surface warning and serious are deliberately sub-3:1; the **glyph + label pairing is the
mitigation**, which is why §2.2's rule is load-bearing. Status colours are reserved: a chart may
never use one as "series 4."

**Neutral states are not severities.** `Idle` and `Paused` are not failures and must not borrow a
severity colour — they render in `--ink-3` with their own glyphs (`⟳` and `◌`). `Starting` uses
`--accent`, because a machine coming up is transitional, not broken. That leaves the severity set
for the four things that genuinely need attention.

### 2.6 Meter fills

A meter's fill carries **severity**; the unfilled track is a step of the same ramp so state reads
across the whole bar.

| Token | Light | Dark |
|---|---|---|
| `--meter-ok` / `--meter-ok-track` | `#0ca30c` / `#cfeacb` | `#0ca30c` / `#17331a` |
| `--meter-warn` / `--meter-warn-track` | `#fab219` / `#fbe8bd` | `#fab219` / `#3a2f11` |
| `--meter-danger` / `--meter-danger-track` | `#d03b3b` / `#f4d2d2` | `#d03b3b` / `#3a1c1c` |
| `--meter-accent` / `--meter-accent-track` | `#6250d6` / `#ddd7f6` | `#9085e9` / `#26234a` |

In dark mode the track steps *toward the surface* rather than away from it — the same ramp, but
recessed, so the filled portion stays the loud end. Documented here because it's the one place
the generic rule reads differently in the two modes.

### 2.7 Sequential and diverging

- **Sequential**: one hue, light→dark, for continuous magnitude. Uses the categorical ramp's
  blue as the default single hue (`#cde2fb → #0d366b` in 8 steps). Never a rainbow.
- **Diverging**: blue↔red with a neutral gray midpoint (`--surface` in light, `#26292e` in dark).
  Equal steps per arm, and the midpoint is never a hue.

### 2.8 Chart chrome

| Token | Light | Dark |
|---|---|---|
| `--chart-surface` | `#fbfbf9` | `#16181a` |
| `--grid` | `#e6e7e3` | `#26292e` |
| `--axis` | `#c9cbc5` | `#383c41` |
| `--mark` ring | `--surface`, 2px | same |

## 3. Type

One UI sans, one mono. **No display or serif face anywhere** — including the hero figure, which
stays in the same sans as everything else (a display face on a hero number reads as off-brand
decoration). This is Vellum's rule and the one §1.2's alternatives break on purpose: Ledger adds
`--font-display` for numerals and titles only, and Foundry drops both webfonts for system stacks.

| Role | Stack |
|---|---|
| UI | `'Inter', system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif` |
| Mono | `'JetBrains Mono', ui-monospace, 'SF Mono', Menlo, Consolas, monospace` |

Inter is self-hosted (variable font, latin subset) from `web/public/fonts`, never a CDN — the
app ships behind a self-signed certificate on an internal network and must not make a third-party
request at boot.

| Token | Size | Weight | Line | Use |
|---|---|---|---|---|
| `--fs-xs` | 12px | 500 | 1.4 | table meta, timestamps, captions |
| `--fs-sm` | 13px | 400/500 | 1.45 | table body, dense labels |
| `--fs-base` | **15px** | 400 | 1.55 | body — the floor, per the a11y rule in [ux §6](ux.md#6-accessibility) |
| `--fs-md` | 17px | 500 | 1.45 | card titles, section headings |
| `--fs-lg` | 20px | 600 | 1.3 | page titles |
| `--fs-xl` | 24px | 600 | 1.25 | detail-screen title |
| `--fs-2xl` | 30px | 600 | 1.15 | stat-tile value |
| `--fs-3xl` | 40px | 600 | 1.1 | hero figure — **exactly one per view** |

**Figures.** Large standalone numbers use the font's default **proportional** figures;
`font-variant-numeric: tabular-nums` is reserved for columns that must align vertically — table
rows, axis ticks, fingerprint columns. Applying it to a hero figure makes `121` look loose at
display sizes.

**Mono is a signal, not a style.** Monospace means the bytes came from a machine: log lines,
terminal output, config file contents, sha256 fingerprints, image tags, lease tokens. Prose never
wears it.

## 4. Space, radius, elevation

**Spacing** — 4px base, and only these values:

| Token | 1 | 2 | 3 | 4 | 5 | 6 | 8 | 10 | 12 | 16 |
|---|---|---|---|---|---|---|---|---|---|---|
| px | 4 | 8 | 12 | 16 | 20 | 24 | 32 | 40 | 48 | 64 |

Card padding is `--s-5`/`--s-6`; grid gap is `--s-4`; page gutter is `--s-6` mobile, `--s-10`
desktop.

**Radius.** `--r-xs 4px` (chart mark data-end, meter), `--r-sm 6px` (chips, inputs),
`--r-md 10px` (cards, buttons), `--r-lg 14px` (drawers, sheets), `--r-full 999px` (status dots,
pills). A bar mark is **square at the baseline and 4px rounded at the data end** — never fully
rounded on both ends unless it's a thin segmented bar.

**Elevation** — low-alpha and border-led, because dark mode cannot lean on a big shadow:

| Token | Light | Dark |
|---|---|---|
| `--shadow-1` | `0 1px 2px rgba(15,17,21,.05)` | none — border only |
| `--shadow-2` | `0 4px 12px rgba(15,17,21,.07)` | `0 4px 16px rgba(0,0,0,.4)` |
| `--shadow-3` (drawers) | `0 12px 32px rgba(15,17,21,.12)` | `0 12px 40px rgba(0,0,0,.55)` |

## 5. Motion

| Token | Value | Use |
|---|---|---|
| `--dur-1` | 120ms | hover, dot transitions |
| `--dur-2` | 200ms | drawer slide, palette open, toast |
| `--dur-3` | 320ms | sheet, command palette |
| `--ease-out` | `cubic-bezier(.16,1,.3,1)` | everything entering |
| `--ease-in-out` | `cubic-bezier(.4,0,.2,1)` | theme switch |

`@media (prefers-reduced-motion: reduce)` collapses all of them to 0ms and drops the transitions.
One pulse animation exists — the `Needs input` dot — and it is the only one.

## 6. Components

Small set, each defined once:

| Component | Spec notes |
|---|---|
| **StatusDot** | 8px, `--r-full`, glyph + label beside it. The only animated dot is `Needs input`. |
| **StatTile** | label (sentence case, no colon) · value (`--fs-2xl`, semibold, auto-compact: `1,284` / `12.9K` / `4.2M`) · optional signed delta (colour = direction × whether up is good) · optional 12-point sparkline in the **de-emphasis** hue with the current period in the accent. |
| **Sparkline** | 12 points, 2px line, no axes, no dots. Current period in `--accent`, history in `--ink-3`. |
| **Meter** | 6px bar, `--r-full`, fill carries severity, track is the same ramp's step. |
| **SegmentedBar** | 8px (4px in dense rows), fully rounded, no text, 2px surface gap between segments. Tall variant: 28px max, 4px corners, share printed inside at the leading edge — and a block too narrow for its label prints none. |
| **Card** | `--surface`, `--border` ring, `--r-md`, `--shadow-1`. |
| **Drawer** | right side, 640px desktop / full-width sheet mobile, `--r-lg` on the leading corners, `--shadow-3`. |
| **Toast** | bottom-right desktop, top-centre mobile, `--dur-2`. |
| **ConfirmDialog / TypeToConfirm** | the two-tier confirmation from [ux §4](ux.md#confirmation-calibrated): a plain confirm for reversible actions, type-the-name for fleet-wide ones. |
| **CommandPalette** | centred dialog desktop, bottom sheet mobile. `⌘K` on desktop, search field in the top bar on mobile. |
| **Tabs** | underline in `--accent`, 36px tall, 44px touch target on mobile. |
| **Chip** | `--r-sm`, `--fs-xs` 500, `--surface-2` fill; the severity variant takes its fill from §2.5 with `--ink` text. |
| **Terminal** | xterm.js, `--fs-base` minimum 14px, mono stack, no wrap — horizontal scroll. |
| **LogRow** | mono `--fs-sm`, timestamp in `--ink-3`, level coloured via a 2px left rule (not coloured text). |
| **Fingerprint** | mono `--fs-xs`, `sha256:` prefix, tabular figures, `[⧉]` copy affordance. |

## 7. The `palette-check` gate

Both siblings validate their tokens in CI; `pgsql-insights` has a `palette-check` Makefile
target, and this project gets the same. `scripts/palette-check.sh` extracts every hex from a
stylesheet and runs `scripts/validate_palette.js` against the surfaces that palette documents, in
both modes:

```sh
make palette-check   # → six checks, both modes, exit non-zero on FAIL
```

The expected values come from [`mockups/palettes.json`](mockups/palettes.json) — the palette
manifest, one entry per direction, each declaring its hue order, both ramps, both surfaces, its
accent, and the stylesheet that carries them:

| Invocation | Grades |
|---|---|
| `palette-check.sh` | `web/src/styles/tokens.css` against `current` — what `make palette-check` and CI run |
| `palette-check.sh <file.css>` | any stylesheet against `current` |
| `palette-check.sh --palette foundry` | a manifest entry on its own (checks 1/6 then read the declaration, and the output line says so rather than implying a file was read) |
| `palette-check.sh docs/mockups/mockups-ledger.css --palette ledger` | that direction's own CSS against its own entry |
| `palette-check.sh --palette all` | every entry, in one report |

Before WP24 the script carried one palette in three shell variables, so it could answer exactly one
question — *does `tokens.css` still match §2.4?* — and any alternative direction failed check 6 by
definition: the gate could reject a proposal it had no way to grade. A direction is now graded by
pointing the script at its own entry, which is how Foundry and Ledger were shown to pass (§1.2).
`current` keeps an inline fallback so a missing manifest cannot take the CI gate down, and its
output lines are byte-identical to the pre-manifest script's, so an old CI log still diffs cleanly.

`scripts/palette-search.mjs` reads the same manifest (`--palette ledger --limit 5`), so a proposed
ordering can be checked against the search that produced it instead of taken on faith.

The gate is what keeps the numbers in §2 honest: change a token and the CVD ordering has to be
re-verified, not eyeballed. Same for the first-paint and dist checks inherited from the
siblings (`dist-check`, `first-paint-check`).

## 8. The mockups

Static HTML in [`docs/mockups/`](mockups/), built from these tokens — no framework, no build
step, open in a browser. Chosen over generated images deliberately: a 4B image model renders UI
type badly, and the point of a mockup here is to be *readable and diffable* so the look-and-feel
can be argued about in review.

| File | Direction | Shows |
|---|---|---|
| `index.html` | — | **the review surface** — every direction per screen, the component sheet, the pending as-built tiles, and the radios that record the answer |
| `overview-desktop.html` | Vellum | Overview at 1440px, dark |
| `overview-desktop--foundry.html` | Foundry | the same markup, Foundry's stylesheet |
| `overview-desktop--ledger.html` | Ledger | the same markup, Ledger's stylesheet |
| `machine-desktop.html` | Vellum | Machine detail at 1440px, dark |
| `machine-desktop--foundry.html` | Foundry | the same markup, Foundry's stylesheet |
| `machine-desktop--ledger.html` | Ledger | the same markup, Ledger's stylesheet |
| `config-desktop.html` | Vellum | Config & keys at 1440px, light |
| `config-desktop--foundry.html` | Foundry | the same markup, Foundry's stylesheet |
| `config-desktop--ledger.html` | Ledger | the same markup, Ledger's stylesheet |
| `overview-mobile.html` | Vellum | Overview at 390px, dark |
| `attention-desktop.html` | Vellum | Needs attention at 1440px, dark — new in WP24; ux.md:42 makes the inbox first-class but only a mobile rendering existed, so the desktop nav item had no page to land on |
| `attention-mobile.html` | Vellum | Needs-attention inbox at 390px, light |
| `terminal.html` | Vellum | Machine detail — terminal + logs, dark |
| `light.html` | Vellum | Overview at 1440px, light — the light-mode proof |
| `components.html` | — | the variant sheet: Table, StatTile, Drawer, Chip, SegmentedBar, ErrorPanel and the nav, 2+ variants each, including the two audit fixes |

Supporting files: `mockups.css` (Vellum's stylesheet — all 69 token names it shares with
`web/src/styles/tokens.css` carry identical values), `mockups-foundry.css` and
`mockups-ledger.css` (each `@import`s the shared sheet, then re-declares the token block and the
component rules its direction changes), `palettes.json` (the manifest §7 reads), and `mockups.js`
(the corner theme toggle).

Each mockup links one shared stylesheet per direction, with the theme applied per-page via
`data-theme`, so the light and dark versions are the same markup with different values — which is
the point. The `--foundry` / `--ledger` pages are markup copies of their Vellum counterpart with
the `<link>` swapped and the title and pill relabelled, generated from the originals by script so a
pair cannot drift while the review is open; editing one in isolation is the one way this set goes
stale.

---

**Next:** the review itself — record a direction per screen in
[mockups/index.html](mockups/index.html), which closes the `plan.md:289` gate; wave 10 then
rewrites `web/src/styles/tokens.css` from the answer (§1.3) and lands the component fixes with it.
