# WP1 — mockups: the four missing pages

## Goal

`docs/README.md` and `docs/design.md` §8 both list **eight** mockups. Only four exist. Add the
four missing ones so the M1 review gate — which is literally "approve the look and feel from the
mockups" — has something complete to approve.

| File | Must show | Status |
|---|---|---|
| `overview-desktop.html` | Overview, 1440px, dark | exists |
| `overview-mobile.html` | Overview, 390px, dark | exists |
| `machine-desktop.html` | Machine detail, 1440px, dark | exists |
| `light.html` | Overview, 1440px, light | exists |
| **`index.html`** | Index linking all of the above | **missing** |
| **`terminal.html`** | Machine detail — terminal + logs, dark | **missing** |
| **`config-desktop.html`** | Config & keys, 1440px, light | **missing** |
| **`attention-mobile.html`** | Needs-attention inbox, 390px, light | **missing** |

`docs/mockups/overview-mobile.html` already links to `attention-mobile.html` in its bottom tab
bar, so the current set ships a broken link. Fixing that is part of this package's value.

## You own

- `docs/mockups/index.html`
- `docs/mockups/terminal.html`
- `docs/mockups/config-desktop.html`
- `docs/mockups/attention-mobile.html`

## You do not touch

- `docs/mockups/mockups.css` — the class inventory is fixed; build against it, do not extend it.
  If a page genuinely needs a class that doesn't exist, use an inline style and log it in
  FOLLOW-UPS rather than editing the shared stylesheet (every other mockup depends on it).
- `docs/mockups/mockups.js` — the theme toggle. Include it via `<script src="mockups.js">` exactly
  as the existing pages do; do not modify it.
- The four existing `.html` files, and every file outside `docs/mockups/`.

## Read first

1. `docs/ux.md` — the ASCII wireframes for **Terminal — desktop** and **Config & keys — desktop**
   are your content spec, line for line. The **Needs attention** screen is specified in §3's
   inventory and §1's "Attend" job; the mobile pattern follows `overview-mobile.html`.
2. `docs/design.md` §6 Components — the component set (Terminal, LogRow, Drawer, Chip, Fingerprint,
   ConfirmDialog…) and §2 for the token meanings.
3. `docs/mockups/mockups.css` — read the whole thing. Every class you use must come from here.
4. `docs/mockups/overview-desktop.html` and `machine-desktop.html` — copy their document shell
   exactly: `<!doctype html>`, `<html lang="en" data-theme="…">`, the viewport meta, the
   `<link rel="stylesheet" href="mockups.css">`, and the trailing `.mockup-note` pill with its
   `theme-toggle` button and `<script src="mockups.js"></script>`.

## Deliverables

**`index.html`** — a plain index page linking all seven mockups, grouped by viewport and theme,
matching the table in `docs/README.md`. It needs no `data-theme` beyond the default and no
`mockup-note` pill; keep it minimal and honest, it is a launcher not a screen.

**`terminal.html`** — the Terminal screen from the ux.md wireframe: the machine/title bar with
attach state and `⧉ 80×24`, the `.term` body with realistic `cmux@cmux-dev-0:~$` transcript lines,
and the `.term-bar` footer (font size, encoding, session type, ⌘K hint). Use the `.term`,
`.term-bar`, `.logline`, `.logtable` classes. Content must be consistent with the other mockups —
same machine names (`cmux-dev-0`, `orca-dev-0`, `brave-otter-0/1`), same versions (`v0.65.2.2`),
same node/resource figures. Cross-mockup consistency is reviewable, so do not invent a fourth value
for something the other pages already fix.

**`config-desktop.html`** — Config & keys at 1440px in **light** theme (`data-theme="light"`),
from the ux.md wireframe: the `[ Environment ] [ Agent files ] [ Secrets ]` tabs, the
`ade-agent-env` key table with masked values and `[👁] [⧉]` affordances, the Source and Drift
columns, and the `Diff against last change (v3 → current)` block with its `-`/`+` lines. Use
`.table`, `.kv`, `.diff`, `.chip-drift`, `.chip-ok`, `.tabs`, `.btn`. Per rule 6, values are
masked — never print a plausible-looking secret value.

**`attention-mobile.html`** — the Needs-attention inbox at 390px in **light** theme, using the
`.phone-stage` / `.phone` / `.notch` / `.phone-screen` / `.m-topbar` / `.m-body` / `.tabbar`
pattern from `overview-mobile.html`. Content: the inbox rows (`orca-dev-0` idle 2h waiting on
approval, `brave-otter-0` needs input 14:02) with `.inbox`, `.inbox-row`, `.dot`, `.dot-needs`,
`.glyph`, plus `Mark read` and per-row jump. The tab bar must mark **Attention** as current, and
its links must point at the real files (`overview-mobile.html`, `attention-mobile.html`).

Every page: the `.mockup-note` pill says `mockup · <screen> · <width> · <theme>` and carries the
`theme-toggle` button, matching the existing pages' wording.

## Verification

Run and report the real output of:

```sh
ls -1 /absolute/path/to/worktree/docs/mockups/            # 8 html + css + js
```

Then prove the links resolve — every `href` in every mockup must point at a file that exists:

```sh
cd <worktree>/docs/mockups && grep -ohE 'href="[a-z-]+\.html"' *.html | sort -u
```

Cross-check that against `ls`. Report any href that has no file. Also confirm each new file
references only classes present in `mockups.css`:

```sh
# for each new file, list classes used and diff against the stylesheet's inventory
```

No build step exists for mockups — do not add one.

## Hand forward

The class inventory in `mockups.css` is what `web/src/styles/` will be generated from (WP5). Do not
invent new visual vocabulary here; a class invented in a mockup that has no token behind it becomes
a bug in the SPA.
