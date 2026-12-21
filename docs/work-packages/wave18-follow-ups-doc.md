# WP54 — `docs/FOLLOW-UPS.md` + both READMEs: the document every wave was told to write into has never existed, and the docs index's line counts are stale on seven of eight rows

**Owner:** deep-coder · **Wave:** 18 · **Base:** `main` @ `5ffec98`

## What this is

Two defects in the documentation layer, both found by the orchestrator while wave 17 closed, both
verified against the tree rather than read off a status doc.

### 1. `FOLLOW-UPS` is cited by six files and has never existed

`FOLLOW-UPS` is the name the repo's own packages use for the place you record a finding you are not
allowed to fix. Every wave package from wave 1 onward instructs it in some form — wave 11's API
read-path package says *"If a fix needs a file on that list, record it in `FOLLOW-UPS` rather than
editing it"* and *"list in `FOLLOW-UPS` exactly which handlers you left as 501"*; wave 1's mockups
package says *"put it in FOLLOW-UPS rather than editing the shared stylesheet (every other mockup
depends on it)"*; wave 4's kube-metrics package ends the instruction with *"and ask."* Twelve wave
package files carry the instruction.

**The file does not exist, and never did.** The orchestrator checked:

```
git log --all --oneline --diff-filter=A -- '*FOLLOW-UPS*'   →  (empty)
git log --all --oneline --diff-filter=D -- '*FOLLOW-UPS*'   →  (empty)
git ls-files | grep -i follow                               →  only
   docs/work-packages/wave9-followup-podruntime-vocabulary.md
```

No add and no delete across every ref means this is not a file that was created and later removed —
it is a document the process referred to and never wrote. The consequence is not cosmetic. Four Go
docblocks send a reader to it and the reader finds nothing:

| Citing site | What it says is recorded there |
|---|---|
| `cmd/cmxweb/config.go:115` | the prometheus block's `cache` is one key in the file and two TTLs in `internal/collector` (instant and range), because data-flow.md §5 gives the two query forms different lifetimes |
| `cmd/cmxweb/config.go:420` | the same gap, at the `RangeTTL` assignment: the file has one `cache` key, so the range TTL keeps collector's own default rather than inheriting a value written for the instant form |
| `internal/api/login.go:36` | `openapi.yaml` declares `/login` with `parameters: []` — the spec never names the parameter that carries the post-auth destination — so the handler reads `returnTo`, after `auth.LoginState`'s field. Named as *"the WP6 FOLLOW-UPS"*. |
| `internal/api/sessions.go:1332` | openapi's `SessionMetricsResponse` example names a series `container_cpu`, which is the PromQL metric inside `session_cpu`'s query rather than the allowlist name the API speaks; the allowlist name is what the handlers echo back. *"the doc gap is in FOLLOW-UPS"*. |

and two docs files do the same:

| Citing site | What it says is recorded there |
|---|---|
| `docs/plan.md:405` | *"the full TOML implementation left in FOLLOW-UPS as a dependency question"* — `go.mod` carries no TOML module and `validateTOMLContent` (`internal/api/config.go:526`, docblock at `:518`) ships a structural check instead of a grammar |
| `docs/work-packages/merged-branches.md:71` | `wp38-client-dist-seam`'s accepted scope deviation: the `writeGate` docblock said *"web/src/api/client.ts does not send it yet (recorded in FOLLOW-UPS)"* |

**The deliverable is the document, populated from the citations rather than invented.** Every entry
must be derivable from a site that points at it — the six tables above are the seed set, and the
package's job is to expand them into a real document with one entry per known follow-up. Where a
wave package says it recorded something whose content survives only in an agent report that is no
longer in the repo, **say that** rather than reconstructing a plausible-sounding item: an honest
"recorded by wave 9's package, text not in the tree" is worth more than a confident invention, and
this repo has already been burned once by a doc that stated a thing more confidently than the
evidence supported.

Do **not** edit the four Go docblocks. Creating the document is what makes their citations resolve;
rewriting them under this package would move four files to add one doc, and `internal/api/*.go` is
not yours to churn for a documentation fix.

### 2. `docs/README.md`'s Lines column is stale on seven of eight rows

`docs/README.md`'s reading-order table carries a `Lines` column. The orchestrator measured every row
with `wc -l` on `5ffec98`:

| Doc | claimed | actual | |
|---|---|---|---|
| `plan.md` | 302 | — | the table's own number predates WP48's and WP53's edits to that file |
| `architecture.md` | 287 | — | the only row that is correct |
| `data-flow.md` | 309 | — | |
| `ux.md` | 340 | — | |
| `design.md` | 290 | — | |
| `api.md` | 826 | — | |
| `deployment.md` | 1320 | — | |
| `observability.md` | 675 | — | |

Fill the dashes by measuring; the point of the column is that it is true, and a column that is wrong
on seven of eight rows teaches the reader to ignore the column. **Use `wc -l` and say so** — `wc -l`
and a Python `splitlines()` count differ by one on files with no trailing newline (`api.md`,
`deployment.md` and `observability.md` all differ by exactly one between the two methods), so pick
one tool, name it in the package's header comment or your report, and use it for all eight rows.
Mixing them produces a column that is wrong in a way no reader can reproduce.

The `plan.md` row is the instructive one: it is stale *because of this session's own work* — WP48
and WP53 both edited `docs/plan.md` and neither touched the index that counts its lines. That is the
mechanism, not an oversight: nothing in the gate ties the column to the file, so the column only
moves when someone remembers. Say that in the row's note rather than silently fixing the number, so
the next reader knows why it was wrong.

## You own

- `docs/FOLLOW-UPS.md` — new file
- `docs/README.md` — the reading-order table: add the FOLLOW-UPS row, re-derive all eight `Lines` values
- `README.md` — the root repo README's "Read first" table at `:85-93`: add the FOLLOW-UPS row

## You do not touch

- **`docs/plan.md`** — re-derived through M0–M6 by WP48 and WP53 (merged `8c05306`, `204ef92`,
  `b3dbca6`). It cites FOLLOW-UPS at `:405`; quote that, do not edit it.
- **`docs/work-packages/**`** — the wave-18 package file and `merged-branches.md` are the
  orchestrator's. Twelve of those files contain the `FOLLOW-UPS` instruction; quote them, do not edit them.
- **`e2e/journeys/**`** — live branch `wp49-palette-leg` owns it right now.
- **Any `.go`, `.ts`, `.tsx`, `.yaml` file** — documentation-only package. In particular the four Go
  docblocks that cite FOLLOW-UPS stay as they are.

## Rules that bind this package

- **Every entry cites its origin.** A follow-up entry with no citing file and line is an
  unverified claim, and unverified claims are this session's most-repeated error. The format the
  repo already uses is `file:line` plus the sentence it came from.
- **Re-derive, don't re-word.** For the Lines column that means running `wc -l` on all eight files
  in this package's own checkout, not copying the table's current numbers and nudging them.
- **`make lint` must stay green.** It parses `api/openapi.yaml`, the license manifest and the Go —
  not markdown — so a docs-only change cannot break it. Run it anyway and report the exit code.
- **No `npm ci`, no `make web`, no `make dist-check`.** Nothing here touches `web/src` or
  `web/dist`, so repo rule 7 never comes into play. Say so rather than rebuilding defensively.

## Definition of done

`docs/FOLLOW-UPS.md` exists, every entry in it names the file and line that pointed at it, the
entries whose original text is unrecoverable are labelled as such instead of reconstructed, both
README indexes list the new doc, all eight `Lines` values are measured with one named tool and
match the tree, `make lint` is green, and nothing outside the three owned files changed.
