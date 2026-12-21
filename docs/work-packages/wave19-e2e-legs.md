# WP55 — the two e2e residuals the matrix names: G1's fixture + journey legs, and G4's login-form leg

**Owner:** deep-coder · **Wave:** 19 · **Base:** `main` @ `8805b83`

## What this is

`docs/testing/matrix.md:168` states the remaining work in one line — *"0 gaps remain fully open; 2
residuals are named — G1's fixture + journey legs, and G4's"* — and this package closes both. They
are one package, not two, because both live in `e2e/journeys/**` and that directory is a seam: two
agents editing it from the same base produce two merges whose spec counts disagree with each other.

### 1. G1 — make the fixture produce a `needs` machine, and let the two legs assert it

The matrix's G1 row (`matrix.md:145` area) and `wave16-needs-input.md` describe the defect: WP52
(`5f969d1`, merged `204ef92`) shipped the **Go** projection that can spell `needs`, and the e2e side
was left behind. Three files carry the old assumption and all three have to move in one commit:

- **`e2e/fixtures/kube.json`** — `cmux-web-1` carries no `cmux.io/NeedsInput` condition. Add it, in
  the shape WP52's Go reads. Read the Go first and copy its condition type, reason and status
  verbatim; do not invent a spelling the Go does not parse.
- **`e2e/lib/fixtures.ts:194`** — `export function stateOf(pod: Pod): string { return
  pod.status.phase.toLowerCase(); }`, docblock `/** podState: lowercase phase. */`. This function is
  the **TypeScript mirror of the Go projection**, and the matrix's whole premise is that a projection
  changing in Go fails a spec instead of shipping. So `stateOf()` must now mirror whatever
  `internal/api/sessions.go`'s `podState()` does — read that function and match it, including the
  precedence between the condition and the phase. Update the docblock too: `podState: lowercase
  phase` stops being a complete description the moment the function consults a condition.
- **`e2e/journeys/11-attention.spec.ts`** — three edits, and the order matters because the first two
  are what make the third meaningful:
  - `:44` `expect(attentionCount).toBe(0); // G1: \`needs\` is not a pod phase — see lib/fixtures.ts's
    note` — the assertion is now false and the comment's claim is what WP52 disproved. Delete the
    assertion, rewrite the comment to say the fixture now carries a `needs` pod.
  - `:60` `expect(new Set(list.items.map((i) => i.state))).toEqual(new Set(['running', 'failed']));`
    → `new Set(['running', 'failed', 'needs'])`.
  - `:61` `expect(list.items.filter((i) => i.state === 'needs')).toHaveLength(0);` →
    `toHaveLength(1)`.
  - Then assert the **populated** branch of the page, which nothing currently does: the leg has only
    ever rendered the empty state, so the populated inbox markup is untested. The empty-state strings
    at `:46-50` are asserted for both pages; the populated equivalent is the half that is missing.
- **`e2e/journeys/02-overview.spec.ts:12-13`** — *"The one number it cannot verify honestly is
  'Needs input': the app's attentionItems() wants state `needs`, which a pod-backed API never emits
  (gap G1)."* Once the fixture emits one, that sentence is false. Rewrite it; do not delete it, since
  it is the record of why the leg was written the way it was.

**The trap in this half.** `11-attention.spec.ts:59` asserts
`expect(list.items.map((i) => i.state)).toEqual(machines.map((m) => m.state))` — the API's states
against the fixture mirror's states, element-wise. That assertion is the reason `stateOf()` and the
Go have to agree exactly: get the precedence wrong and this fails with a state-ordering diff, not a
missing-state diff. Fix `stateOf()` before running the leg, and read the failure message rather than
the exit code.

### 2. G4 — the login-form leg WP50 unblocked and nobody wrote

`matrix.md:145` specifies the shape and it is worth quoting rather than paraphrasing: *"**What is
left is the leg itself:** a spec importing `OFF_BASE_URL`, navigating by absolute URL (relative
navigations resolve against the local server via `baseURL`), asserting the form's fields, filling the
seeded credential, and confirming the authenticated shell replaces the screen."*

The harness half already exists — WP50 (`a18528f`, merged `edf5e95`) added the `E2E_AUTH` knob,
`e2e/lib/topology.ts` exporting both `BASE_URL` and `OFF_BASE_URL`, and a two-entry `webServer` array
so a `local` and an `off` server come up on one run. `e2e/journeys/01-login.spec.ts` tests the local
profile's HTTP contract and says so in its own header (`:11-16`: *"The form itself is not fillable
here"*). The `off` profile has no spec at all.

The absolute-URL requirement is the part an agent gets wrong by default: `playwright.config.ts:121`
sets `baseURL: BASE_URL`, so `page.goto('/login')` hits the **local** server no matter which profile
the test means. Every navigation in this leg must be `page.goto(OFF_BASE_URL + '/login')` or the
equivalent, and the leg should say why in a comment so the next spec does not re-break it.

Decide and justify in the report whether this is a new file (`14-login-form.spec.ts`) or a second
`test.describe` inside `01-login.spec.ts`. Both are defensible; the package's preference is a new
file, because `01-login.spec.ts`'s header describes the local profile and mixing two auth profiles
into one file is how a future reader ends up unsure which server a given assertion graded.

### 3. The counts that move when a spec is added

Adding a spec changes the Playwright test count, and two documents cite it as a fixed number:
`docs/testing/matrix.md`'s counts row and `README.md:103` (*"47 Playwright tests passing"*). Both
must be re-measured from the run, not incremented by one from the last claim — the same rule WP48
established when it replaced `39/287` with `38/284` and named both. Update the G1 and G4 rows' status
columns and `matrix.md:168`'s residuals line in the same commit.

## You own

- `e2e/fixtures/kube.json`
- `e2e/lib/fixtures.ts`
- `e2e/journeys/**` — all thirteen specs, plus any new file
- `docs/testing/matrix.md` — the G1 and G4 rows, the counts row, and the `:168` residuals line
- `README.md` — the test-count sentence at `:102-105` only

## You do not touch

- **`internal/**` and `cmd/**`** — WP56 owns `internal/auth/oidc.go` right now. If the Go's
  `needs` projection looks wrong while you are mirroring it, **report it, do not fix it**: you are
  grading its behaviour from the outside and a fix you make under a green e2e run is a fix nobody
  verified twice.
- **`docs/FOLLOW-UPS.md`** — WP56 adds entry F22. Claim a number you did not earn and the register's
  numbering becomes the thing a later wave has to re-derive.
- **`Makefile`, `e2e/server.sh`, `e2e/playwright.config.ts`, `e2e/lib/topology.ts`** — read-only for
  this package. WP50 settled them and the `E2E_PORT + 1` derivation is the reason the off profile is
  reachable at all; if a config change looks necessary, say so in the report.
- **`web/src/**` and `web/dist/**`** — repo rule 7 makes `web/dist` a single-owner seam. This package
  should need no rebuild; if it does, that is a finding, not a licence.

## Rules that bind this package

- **`make e2e` must pass on the merged shape, and run it twice.** A single green run on a leg you
  just wrote is what WP49's palette leg turned out not to be: it had been passing a race by luck
  since WP33. Two runs is the minimum evidence that a new leg is deterministic.
- **Use a port pair, and check both are free before you start.** Since WP50 a run consumes
  `E2E_PORT` and `E2E_PORT + 1` (`Makefile:311`), so `E2E_PORT=8150` needs 8150 **and** 8151 free.
  `ss`/`lsof`/`fuser` do not exist on this box; probe with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/` and treat a non-zero exit as free.
- **Report the real command and the real exit code.** `make e2e | tail` reports success when the run
  failed; capture the log and read it.
- **Re-derive every count you restate.** Test counts, fixture pod counts, the `attentionCount`
  comment's arithmetic — measure them in your own checkout and say how.
- **If a premise here is wrong, say so rather than implementing it.** Every claim above was checked
  against `8805b83`, and this session's track record is that checked claims still go wrong about one
  time in five.

## Definition of done

`e2e/fixtures/kube.json` carries the condition WP52's Go reads; `stateOf()` mirrors that Go;
`11-attention.spec.ts` asserts a populated inbox and `02-overview.spec.ts`'s comment matches; the G4
leg exists, navigates by absolute URL against `OFF_BASE_URL`, and passes; `make e2e` green twice with
the new count reported from the run; `matrix.md`'s G1/G4 rows, counts row and residuals line updated;
`README.md`'s count sentence updated; `make lint` green; nothing outside the owned files changed.
