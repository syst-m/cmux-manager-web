# WP22 — `docs/observability.md`, `docs/deployment.md`, `docs/api.md`, `docs/ux.md`: fix the dead alert query and the doc drift the audit still carries

**Owner:** deep-coder (fast) · **Wave:** 9 · **Base:** `main` @ `140462a`

## What this is

Four prose findings in `docs/wiring-audit.md` that are doc edits, plus one the audit records as
"doc drift" without resolving it. The load-bearing one is §7 of `observability.md`: every alert rule
in that document targets a label value the binary never emits, so **no alert in the repo can ever
fire**. The rest are smaller drift corrections in the same file and its siblings.

What is **not** here: `docs/wiring-audit.md` and `docs/plan.md` are the orchestrator's and are not
to be edited by anyone this wave. `docs/design.md` and `docs/mockups/**` are **WP24's**.
`docs/testing/matrix.md` is **WP23's**. `api/openapi.yaml` is **WP21's** — read it, do not edit it.

## You own

- `docs/observability.md`
- `docs/deployment.md`
- `docs/api.md`
- `docs/ux.md`

## You do not touch

**Contested — another live package owns these right now:** `docs/mockups/**`, `docs/design.md`,
`scripts/palette-check.sh`, `scripts/palette-search.mjs`, `scripts/validate_palette.js`
(**WP24**); `docs/testing/matrix.md`, `Makefile`, `.gitignore`, `.github/workflows/ci.yml`,
`web/package.json`, `web/package-lock.json`, `docs/licenses/**`, `e2e/**` (**WP23**);
`api/openapi.yaml`, `scripts/check-openapi.py`, `internal/api/sessions.go`,
`internal/api/sessions_test.go`, `internal/metrics/registry.go`, `internal/metrics/registry_test.go`
(**WP21**); `deploy/**` (**WP25**).

**Also off-limits:** `docs/work-packages/**`, `docs/plan.md`, `docs/wiring-audit.md` (the
orchestrator's), `web/**`, `cmd/**`, `internal/**`, `api/**`, root files.

## Counters you may claim

| Counter | Your range | Already taken |
|---|---|---|
| work-package number | `WP22` | through `WP20` |
| openapi `x-index-row`, migrations, interpretations, enum members | none — confirmed: a prose package writes no sequence | n/a |

## Scope

**1 — `observability.md` §7's alert rules target a label value the binary never emits.**
The audit's line 133, quoted: *"§7's alerts query `route_group="api"` but §1.1's vocabulary is
`open|metrics|app` — every alert rule in the doc targets a label value the binary never emits, so
NO alert can match."* Derive the real value set from `internal/metrics/registry.go`'s `RouteGroup`
vocabulary and `registry_test.go`'s pinning test (both read-only for you — **WP21** is editing
`registry.go` this wave, so read the version at `140462a` and say in your report that you did), then
correct every §7 rule that filters on `route_group`. Enumerate in your report how many alert rules
§7 defines and how many of them carried the bad value — a fix that changes one rule when seven are
broken will read as complete and not be.

**2 — `observability.md` §6.2 uses bare verbs where `api.md` §10 uses dotted names.**
Audit line 269. Reconcile the two to one spelling and say which document you moved and why; the
audit's framing is that `api.md` §10 is the contract of record for operation naming, so the default
is to correct `observability.md` to match it, not the reverse.

**3 — `docs/api.md` §1.5's ETag wording vs `internal/api/response.go`'s `weakETag`.**
WP20's Finding 2 established the repo has two ETag formulas — `response.go:102` hashes body bytes
only, `internal/kube`'s `Client.ETag` hashes generation + resourceVersion, and `api.md:71` specifies
the latter. WP20 decided it in code. Read WP20's commit and make §1.5's prose say what the code now
does. Do not re-open the decision; the audit's job here is to record it, and a doc that describes a
formula the code abandoned is the drift.

**4 — `docs/deployment.md` §4's `e2e` row and the CI gap.**
Already added at `140462a` (the `e2e` row in the Makefile target table, plus the paragraph noting
`ci.yml` has no Playwright job). Verify that paragraph is still accurate against the current
`.github/workflows/ci.yml` — read it, list its job names, and correct the paragraph if WP23's
parallel work changes the picture. If WP23 adds a Playwright job to CI this wave, §4's paragraph
becomes stale on merge; flag it in your report rather than guessing at their wording.

**5 — `docs/ux.md`: the screens the mockups do not cover.**
`docs/ux.md:42` calls *Needs attention* a first-class screen, and the decision log records that
`docs/mockups/attention-desktop.html` was never created (only `attention-mobile.html` exists). That
gap is **WP24's** to close this wave — your job is to make `ux.md`'s screen list agree with what
`docs/mockups/` will contain, and to flag in your report any screen `ux.md` lists that has no
mockup, rather than inventing one.

## Rules that bind this package

- **Verify, don't assert** (README rule 10): for each correction, your report must show the command
  that found the old text (`grep -n`, `sed -n`) and the corrected line. A doc fix with no quoted
  before-state is unverifiable.
- **The house label set** (rule 9) is `docs/deployment.md` §6.1 exactly as written — you are not
  editing §6.1, but §7's alert rules must use label *values* that the binary emits, which is a
  different list from the manifest labels. Do not conflate the two.
- **Docs must describe the code, not the intent.** Where a doc and the code disagree, establish
  which one is wrong before editing either. Editing the doc to match a bug is how a bug becomes
  documented.

## Tests

A prose package's tests are its checks. Run and report:

```sh
cd <worktree>
make openapi-check          # docs/** does not gate on it, but the tree must stay green
git diff --stat             # every changed line must be in one of your four files
```

Require of each §7 fix: quote the alert expression before and after. A doc edit that cannot show its
before-state did not happen.

## Definition of done

`make openapi-check` green, `git diff --stat` showing changes only in the four files you own,
committed on your branch with a message listing which audit lines each edit closes, ending with
`Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

Report in the format in [README.md](README.md).

## Hand forward

Nothing executable. The contract forward is the corrected §7 alert vocabulary — wave 10's alert
work must use the label values this package documents, and `docs/wiring-audit.md` will be updated by
the orchestrator to mark lines 133 and 269 closed on merge.
