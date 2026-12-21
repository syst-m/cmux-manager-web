# WP69 — F44 and F45: the copy gate has no coverage direction, and the one block it exempts carries a stale version

**Owner:** deep-coder · **Wave:** 24 · **Base:** `main` @ `4892d47`

## What this is

Two findings in the same file, and they are the two halves of the same blind spot. WP68 built
`scripts/check-doc-copies.py` and wired it into `make lint` (closing F32); these are the two things that
gate does not see, both of which WP68 itself filed rather than fixed.

### F44 — the §6.1 label-set snippet pins `v0.1.0` and the gate exempts it by design

`docs/deployment.md:395` carries:

```
    app.kubernetes.io/version: "v0.1.0"    # rendered from VERSION by `make render`
```

Every object in `deploy/plain-yaml/` carries `v0.1.3` (the Makefile's `RELEASE_VERSION ?= v0.1.3`,
line 64). The §6.2–§6.5 blocks carry `v0.1.3` correctly — they are true copies and WP68's gate grades
them — which makes this snippet the one version string in the document that a version bump does not
move.

The comment is the actual defect. It asserts the one property the snippet cannot have: it is
hand-written prose, so no `make render` output ever reaches it. The block is exempt whole-block via its
`<!-- cmxweb:snippet -->` marker, so its values are graded by nothing at all.

**The two options, and the one this package takes.** F44's own text offers "drop the version line" or
"make the gate state an expectation per snippet."

- **Dropping it** is the cheap half and it loses information: §6.1 is where the doc explains the label
  set, and the version label is part of that set.
- **An expectation per snippet** is the durable half. The gate already parses `<!-- cmxweb:snippet -->`
  markers; extend the marker syntax to carry assertions the gate checks against the *rendered* output
  rather than against a copied block — e.g. `<!-- cmxweb:snippet expect="app.kubernetes.io/version=v0.1.3" -->`.
  Then the snippet's values are graded, the stale `v0.1.0` fails the gate today, and the next bump
  cannot miss it.

**Take the second.** It closes F44 and it also closes the general class — any future snippet that quotes
a rendered value can carry the same assertion — which the first option does not. Say in the report that
you rejected the deletion and why.

### F45 — `40-monitoring.yaml` is embedded nowhere and nothing grades coverage

The gate is one-directional: *every embedded block must be a true copy*. It never asks the mirror
question — *every rendered manifest must appear in the doc at least once*. The tree carries five files
under `deploy/plain-yaml/`; `docs/deployment.md` quotes four of them.
`deploy/plain-yaml/40-monitoring.yaml` has no block anywhere in the document, so a drift inside it — a
changed scrape interval, a renamed alert — fails nothing.

The green run states the gap in its own summary line: `doc-copies-check: 4 block(s) compared against
the rendered manifests; 2 snippet block(s) exempted by marker`. Four blocks, five manifests.

**The work, and the scope decision.** Add the reverse direction to the gate: build the set of
`(kind, metadata.name)` pairs across every rendered manifest and the set across every checkable doc
block, and report any manifest pair absent from the doc. Then decide what closes it, and this is the
judgement the brief makes for you:

- `40-monitoring.yaml` needs **prose it does not have**. So the coverage check, added alone, ships
  **red** — which is correct and is also a gate you cannot merge.
- **Chosen scope: add the check *and* the missing section.** Write a short monitoring section to
  `docs/deployment.md` embedding `deploy/plain-yaml/40-monitoring.yaml` as a true copy (the same
  true-copy rule the other four blocks follow — the gate will grade it the moment it exists), with
  enough prose to say what the ServiceMonitor scrapes and why. Two paragraphs and a block, not a
  chapter.
- **If you would rather ship the check with an explicit, named exemption list** — a manifest may be
  listed as intentionally-not-doc'd, and the gate reports it as exempt rather than missing — build
  that too, and use it for nothing this wave. An empty exemption list plus a real section is a
  stronger claim than a populated list, and the report should say which you prefer.

**Do not weaken the existing direction to make the new one pass.** A common way to fail this package is
to make the coverage check tolerant of a block that is *almost* the manifest, so the monitoring block
passes on a paraphrase. It must be a true copy, graded by the same comparison the other four use.

## You own

- `docs/deployment.md` — the F44 fix and the new monitoring section
- `scripts/check-doc-copies.py` — the snippet-expectation syntax and the coverage direction
- `docs/FOLLOW-UPS.md` — **this wave's register owner.** You close F44 and F45.

## You do not touch

- **`deploy/**`** — you read `deploy/plain-yaml/*.yaml` and `deploy/templates/*.tmpl`; you do not edit
  them. If `40-monitoring.yaml` must change for your section to read correctly, that is a finding to
  report, not an edit to make.
- **`Makefile`** — `doc-copies-check` already exists and already runs in `lint`. You are changing the
  script it invokes, not the target. If the target must change, report it.
- **`api/openapi.yaml`, `docs/api.md`** — not yours this wave.
- **`internal/**`, `cmd/**`, `web/**`, `e2e/**`** — WP70 owns all of those this wave.

## Finding-number allocation

**You may create F46 and F47.** `docs/FOLLOW-UPS.md` has sections 1–8 and every section that could hold
your findings already exists — section 7 is "The docs/rendered-artefact pair", which is where F44 and
F45 live. **Do not create a new section.** If you find something that belongs in no existing section,
that is a finding to raise in your report rather than a section to invent.

## Rules that bind this package

- **`make lint` green, real exit code.** Your script is in `lint`'s prerequisite list, so a script that
  crashes on a malformed block fails the whole gate. Handle a YAML parse error as a reported failure
  naming the file and the block, not as a traceback.
- **`make render-check` green, real exit code.** You are not editing the Makefile, but you are editing
  a doc the render pipeline reads. Capture the real exit code.
- **`go test ./... -count=1` green, real exit code.**
- **No `make e2e`, no `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle.
  `npm ci` in a worktree has previously wiped the main checkout's `node_modules` through the tracked
  symlink. No e2e means no port to allocate.
- **Every claim in this brief was opened against `4892d47`, and all four were checked by the
  orchestrator, not carried forward.** `docs/deployment.md:395` is the line quoted above; the five
  files under `deploy/plain-yaml/` are five; `40-monitoring`'s name appears zero times in
  `docs/deployment.md`. **If any of that is wrong when you look, say so rather than implementing it** —
  a package built on a stale citation produces a branch that "fixes" something that is already fixed,
  which is the failure mode waves 22 and 23 each paid for.
- **Mutation-test your own work, and make your mutation different from WP68's.** WP68's own mutation
  softened `scalars_equal` to `return True`, which turned out to test only the non-string branch —
  `compare()` routes `str`/`str` pairs through `diff_strings` and reaches `scalars_equal` only in the
  `else`. So for the **coverage** direction, mutate by making the manifest set and the doc set compare
  *by kind only* (drop `metadata.name` from the key) and confirm the check still fails on a renamed
  manifest. For the **snippet-expectation** half, mutate by making the expectation comparison
  case-insensitive, or by dropping the `expect=` attribute from the marker regex, and confirm the
  F44 assertion dies. **Grep to confirm each mutation applied before you read the result** — an edit
  that silently fails to match leaves the file untouched, the gate passes, and you record a mutation
  that never happened.
- **Demonstrate the new check green on your tree and red on an injected one.** Add the monitoring
  section, show the gate green. Then rename the `40-monitoring` block's `metadata.name` in the doc,
  show the gate red naming it, and restore.

## Definition of done

`docs/deployment.md`'s §6.1 snippet carries a version the gate can check and that matches
`RELEASE_VERSION`; a monitoring section embeds `deploy/plain-yaml/40-monitoring.yaml` as a true copy;
`scripts/check-doc-copies.py` implements the reverse direction (every rendered manifest's
`(kind, metadata.name)` must appear in the doc) and the per-snippet expectation syntax, with the
exemption rule documented in its docstring; the gate is demonstrated green on the branch and red on a
grep-confirmed injected rename; two mutations, each grep-confirmed applied, each failing with a message
naming the defect; `make lint`, `make render-check`, `go test ./...` all at real exit 0; F44 and F45
closure wording in the report, including the rejected cheaper option for each.
