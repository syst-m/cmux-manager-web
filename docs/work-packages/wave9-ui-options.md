# WP24 — `docs/mockups/**`, `docs/design.md`: style and component *options* to put the M1 gate in front of review

**Owner:** deep-coder (strong) · **Wave:** 9 · **Base:** `main` @ `140462a`

## What this is

`docs/plan.md:289` still reads *"Q1–Q6 settled in §8; mockups complete 8/8. `Awaiting your
approval` — this is the one gate M2 was meant to wait behind."* It is the oldest open item in the
repo: M2 started before the gate closed (recorded in the decision log as deliberate), and the gate
has never been shut. The reason it cannot be closed is that there is only **one** design to approve.
You cannot review a single option.

This package produces the options. Two alternative style directions plus a per-component variant
sheet and a review index that puts current-vs-alternatives side by side, so the user can approve the
current design, pick an alternative, or mix — which is the mechanism that finally closes M1.

What is **not** here: no `web/src/**` changes. This is a *review* package, not a restyling package —
nothing gets re-implemented until the user picks. If the user picks an alternative, the re-implementation
is wave 10's work.

## You own

- `docs/mockups/**` — all 10 existing files, plus everything you add
- `docs/design.md` — the design system of record
- `scripts/palette-check.sh`, `scripts/palette-search.mjs`, `scripts/validate_palette.js` — the
  palette tooling (you are the only package this wave that touches them; see Finding 4 for why they
  matter)

## You do not touch

**Contested — another live package owns these right now:** `docs/ux.md`, `docs/observability.md`,
`docs/deployment.md`, `docs/api.md` (**WP22**); `docs/testing/matrix.md`, `Makefile`, `.gitignore`,
`.github/workflows/ci.yml`, `web/package.json`, `web/package-lock.json`, `docs/licenses/**`,
`e2e/**` (**WP23**); `api/openapi.yaml`, `scripts/check-openapi.py`, `internal/api/sessions.go`,
`internal/api/sessions_test.go`, `internal/metrics/registry.go`, `internal/metrics/registry_test.go`,
`web/src/api/types.ts` (**WP21**); `deploy/**` (**WP25**).

**Also off-limits:** `docs/plan.md`, `docs/wiring-audit.md`, `docs/work-packages/**` (the
orchestrator's), `web/**` including `web/dist/**`, `cmd/**`, `internal/**`, `api/**`, `deploy/**`,
`scripts/gen-licenses.py`, `scripts/render-manifests.py`, `scripts/kaniko-build.sh`, root files.

## Counters you may claim

| Counter | Your range | Already taken |
|---|---|---|
| work-package number | `WP24` | through `WP20` |
| mockup filenames | any new name; the 8 screens + `light` are the existing set (read at `140462a`) | see Finding 3's list |
| openapi `x-index-row`, migrations, interpretations, enum members | none — confirmed | n/a |

## Scope

**1 — Two alternative style directions, applied to the three highest-traffic screens.**
Not eight screens each — that is a redesign marathon, and the user cannot judge a direction from
eight thin renderings when three good ones would do. Apply each direction to `overview-desktop`,
`machine-desktop`, and `config-desktop`, which between them exercise the dashboard grid, the detail
layout, and the form/settings layout — every layout primitive the app has.

Name the directions and make them *actually* different, not one palette nudged a few degrees. Each
direction states in its own header what it is optimising for and what it gives up — a direction that
costs nothing is not a direction, it is a tweak. Derive the type scale, spacing rhythm, radius, and
elevation for each from first principles rather than copying `mockups.css` and shifting a hue.

**2 — A component variant sheet.**
For the components where layout is the open question, show two or more variants each on one page so
they can be compared without tab-switching: `Table`, `StatTile`, `Drawer`, `Chip`, `SegmentedBar`,
`ErrorPanel`, and the nav. The audit already flags two of these as by-design candidates for review —
`SegmentedBar` sums `total` over all segments but renders only the first four, and `ErrorPanel`
prints the message twice for a plain `Error`. Show variants that resolve each, so the review settles
the design question and the code question at once.

**3 — A review index that makes the comparison the actual product.**
`docs/mockups/index.html` exists (2,229 B). Rebuild it as the review surface: per screen, the current
mockup and each alternative side by side, with the tradeoff written out in one line each and a
place for the user to record a choice. The index is the deliverable — a pile of HTML files with no
comparison is not reviewable, and "it's in the folder" is not an answer to "which one?".

Include the as-built app in the comparison. **WP23** is producing screenshots of the running app
under `e2e/artifacts/` this wave. Do **not** block on their files: reference them by the path
convention `../e2e/artifacts/<page>-<viewport>.png`, mark those tiles "pending — lands at
integration", and put the exact filenames you referenced in your report's `FOLLOW-UPS` so the
orchestrator drops the right images in. A broken `<img>` in a review page is a known-pending
artifact; a silently missing one is a bug.

**4 — Use the palette tooling, and fix it if it cannot validate your alternatives.**
`scripts/palette-check.sh`, `scripts/palette-search.mjs` and `scripts/validate_palette.js` exist and
are the repo's palette gate. Every palette you propose must pass it — an alternative that fails
contrast is not an option, it is a defect the user would have to rediscover. Run them on each
direction and report the output. If the tooling cannot express or validate a direction you want,
that is a finding: fix the script (you own it) and say what it could not do before.

**5 — `docs/mockups/attention-desktop.html` — the recorded gap, now yours to close.**
The decision log says: *"`ux.md:42` calls Needs attention a first-class screen, and
`overview-desktop.html:207`'s `Open inbox →` links at the *mobile* mockup, so the screen has no
desktop rendering. Adding a ninth mockup is a design call, not a mechanical fix — reported rather
than invented."* It was reported rather than invented because no package owned mockups that wave.
You do. Make the call and say in your report what you decided and why.

**6 — `docs/design.md`: describe the current system, and mark it as under review.**
`docs/design.md` is the design system of record and `docs/design.md:236` was corrected at `42df7bd`
(`$4.2M` → `4.2M`) — read the current version before editing. Restructure it so it states: which
direction is currently implemented, which alternatives exist, and what changing means for
`web/src/**` (the CSS tokens are hand-written per rule 3 — no Tailwind, no CSS-in-JS, no UI kit — so
a direction change is a token-file rewrite, and the doc must say so rather than letting a direction
look free to adopt).

## Rules that bind this package

- **The stack is inherited, not chosen** (rule 3): Go 1.26 + React 19.3 + TypeScript + Vite 8 +
  **hand-written CSS tokens** + `@visx` + `d3-scale` + `react-router-dom` 7. **No Tailwind. No
  CSS-in-JS. No UI kit.** Your mockups are HTML/CSS, but any direction you propose must be
  expressible as hand-written CSS custom properties. A direction that needs a component library to
  exist is a direction that violates rule 3, and must say so in its header.
- **`web/dist/**` is committed** (rule 7) and you are not touching it — no mockup work rebuilds the
  SPA.
- **Verify, don't assert** (rule 10): every mockup you add must be opened and checked to render (the
  existing set is static HTML — a page that 404s its own CSS is a page nobody reviewed). Report the
  check per file.

## Tests

Mockups have no test suite, so the bar is: every new file renders, every link and asset path in
`index.html` resolves to a file that exists in the tree, and every palette passes
`scripts/palette-check.sh`. Require of the review index: **enumerate every `href`/`src` it emits and
confirm each target exists** — a review page with broken links is how an option gets silently
skipped.

If you write CSS that will become the token set, it must be expressible as the `:root` custom
properties `web/src` already uses; show the token block per direction, not just the rendered page.

## Definition of done

```sh
cd <worktree>
bash -n scripts/palette-check.sh && bash scripts/palette-check.sh   # report real output
node scripts/palette-search.mjs --help 2>&1 | head -5               # or its documented invocation
python3 -c "import html.parser,sys,glob; [html.parser.HTMLParser().feed(open(f).read()) for f in glob.glob('docs/mockups/*.html')]"
```

Every new mockup committed, `docs/design.md` updated to name the current direction and the
alternatives, committed on your branch ending
`Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

Report in the format in [README.md](README.md).

## Hand forward

- The chosen direction becomes the token set wave 10 implements in `web/src/**`; until the user
  picks, `web/src/**` does not change.
- `docs/mockups/index.html` becomes the M1 review artifact, and `docs/plan.md:289`'s
  `Awaiting your approval` becomes closable on the user's selection.
- The `e2e/artifacts/` filenames you referenced get folded in by the orchestrator at integration —
  list them in `FOLLOW-UPS` or they will not arrive.
