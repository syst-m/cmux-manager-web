# WP52 — `api/openapi.yaml` + `docs/api.md` + `internal/api/sessions.go`: give the design system's `needs` state a source (G1, contract-first)

**Owner:** deep-coder · **Wave:** 16 · **Base:** `main` @ `192ad63`

## What this is

Matrix gap G1: Overview's "Needs input" tile is always 0 and the `needs` StatusDot state is
unreachable, because `podState()` — `internal/api/sessions.go:983`, the single place the API mints a
session's state — can only ever return `terminating` or a lowercased pod phase:

```go
func podState(pod *corev1.Pod) string {
	if pod.DeletionTimestamp != nil { return "terminating" }
	return strings.ToLower(string(pod.Status.Phase))
}
```

`attentionItems()` (`web/src/state/app.ts:124`) filters on a value the API cannot produce. The web
side is already built and tested for it: `uiState()` maps `'needs' → 'needs'` (`StatusDot.tsx:38-39`),
`MachineState` lists it (`web/src/api/types.ts:82`), `Overview.tsx:58` tones the tile, `Machines.tsx:22`
offers it in the filter dropdown. **This package changes no web file at all** — which is the point: the
gap is in the *source*, and the source is the Go projection, not the component.

## The measured fact that shapes this package

The design question was whether `needs` should be an API enum, a Go derivation, or a client-side
inference. It was settled by reading the repo's own two vocabularies — `web/src/api/types.ts:71-76`
says the spec's `state` is *"deliberately not an enum, so the client must not declare one"*, and
`StatusDot.tsx:6-11` says `uiState()` is *"the single mapping between them"*. So the API owns the
runtime's vocabulary (open string), the web owns the design system's (closed union), and the fix
belongs in the projection. Adding an enum to `api/openapi.yaml` would *close* a vocabulary the spec
left open on purpose and retype `SessionSummary.State` through every call site.

**Then the live cluster was queried, and the signal does not exist.** `kubectl get pods -n
ade-sandbox` publishes exactly `ContainersReady`, `Initialized`, `PodReadyToStartContainers`,
`PodScheduled`, `Ready` on all three pods (`cmux-dev-0`, `orca-dev-0`, `cmux-manager-web-…`) — no
`cmux.io/*` and no `orca.io/*` condition anywhere. So `cmux.io/NeedsInput` is a condition this repo is
**specifying**, not one it observed.

That is not a reason to skip the work, and it must not be papered over. The repo's precedent is
`drift`: `sessions.go:846` ships `out.Drift = false` with a docblock stating the honest value is a
declared default pending the manifest checkout, not a guess. **Do the same here.** The deliverable is
the contract — the spec and `api.md` naming the condition the runtime owes — with the Go branch as its
first implementation. Say in the docblock and in `api.md` that no runtime publishes it yet. A green Go
test over a condition only this repo's fixture sets is honest *only if the docs say so out loud*;
otherwise it is a feature that ships dead with a passing test next to it.

## You own

- `api/openapi.yaml` — the `SessionSummary.state` property description only (see scope 1)
- `docs/api.md` — §4.1, the human-facing half of the same contract
- `internal/api/sessions.go` — `podState()` and one new helper
- `internal/api/sessions_test.go` — the table test for it

## You do not touch

**Contested — other live packages own these right now:** `docs/testing/matrix.md` and `docs/plan.md`
(WP48), `e2e/journeys/**` (WP49), `e2e/server.sh`, `e2e/playwright.config.ts`, `Makefile` (WP50).
**Owned by the orchestrator:** `e2e/fixtures/kube.json` — quote it, do not edit it.
**Deliberately excluded, see scope 4:** `web/src/**` and `web/dist/**`.

## Counters you may claim

No shared sequence. No migration, no `D-n`, no enum member — this package adds no enum by design.

## Scope

1. **`api/openapi.yaml` — widen the description, add no enum.** The property at `:2165` reads
   `state: {type: string, description: Pod state (running, pending, terminated, …).}`. Keep
   `type: string`. Widen the description to name all three sources: the lowercase phase, `terminating`
   for a pod with a deletion timestamp, and `needs` when a runtime publishes a `NeedsInput` condition.
   This is verified byte-neutral for `dto.go`: `generate.py` stores property descriptions in
   `self.descriptions` (`:112`) and never emits them — only *named* scalar/enum schemas get doc
   comments (`emit()`, `:205`/`:218`) — so `python3 internal/api/dto/generate.py --check` stays green
   without regenerating. Confirm that, don't assume it.
2. **`docs/api.md` §4.1 — the same sentence on the human-facing side.** Its example at `:361` shows
   `"state": "running"`. Name the three sources and state plainly that no runtime in `ade-sandbox`
   publishes the condition yet, so the state is specified ahead of the signal.
3. **`internal/api/sessions.go` — the branch, in this order.** Deletion check, then `needs`, then the
   phase:

   ```go
   const needsInputCondition = "cmux.io/NeedsInput"

   func podState(pod *corev1.Pod) string {
       if pod.DeletionTimestamp != nil { return "terminating" }
       if podNeedsInput(pod) { return "needs" }
       return strings.ToLower(string(pod.Status.Phase))
   }
   ```

   `podNeedsInput` must match the condition type exactly and require `status == "True"`. **It must not
   be gated on `!podReady(pod)`** — the intended case is a Running, `Ready: True` pod whose agent is
   blocked on a prompt, and gating on readiness collides with the `starting` state. Rewrite `podState()`'s
   docblock: its current sentence, *"inventing a 'starting' state would put a value on the wire the
   schema does not define"*, is exactly what makes `needs` look illegal, and after this change the
   schema defines it.
4. **`web/src/**` — no change, and prove it.** `uiState()` already maps `'needs'`, so no web edit is
   needed. That means `web/dist` is untouched and repo rule 7 never comes into play: no `make web`
   rebuild, no `dist-check` diff. Say so in your report rather than rebuilding defensively.
5. **The e2e fixture and the legs are NOT yours this wave.** `e2e/fixtures/kube.json` is the
   orchestrator's, and `e2e/journeys/11-attention.spec.ts:44` asserts `expect(attentionCount).toBe(0)`
   — a change to the fixture and to that assertion must land in the *same* commit, or every `make e2e`
   run between the two reads as a regression. WP49 owns the journeys right now, so the fixture +
   `e2e/lib/fixtures.ts` `stateOf()` + the two leg edits are a follow-on package, not yours. Do not
   add the condition to the fixture to make your Go change "reachable" — that detaches the fixture
   change from the assertion that depends on it.

## Rules that bind this package

- **`dto.go` is generated** from `api/openapi.yaml` by `python3 internal/api/dto/generate.py`;
  `generate.py --check` is the freshness gate. Your openapi edit must not require regeneration — if it
  does, your edit is wrong, stop and report it.
- **`make lint` is broader than `lint-go`** — it runs `fmt vet lint-go openapi-check sha-check
  licenses-check`. Run the whole thing.
- **Never run `npm ci` in a worktree** — `web/node_modules` is a symlink and `npm ci` follows it
  (`3f54d53`). You need no node toolchain for this package.
- **Run on `E2E_PORT=8134`** if you run e2e at all. 8130 is the orchestrator's, 8131/8133 are WP49/WP50.
  Your change is Go-side and the fixture is unchanged, so `make e2e` should be a formality — but run it
  and say the port, because a Go change to a projection every journey reads is exactly the kind of
  change that breaks a leg quietly.

## Tests

`go test ./... -count=1` green, `make lint` green, `make e2e` green on your own port.

The load-bearing test is the new `podState()` table. Cover at minimum: phase-only (a plain Running pod
→ `running`), condition + Running (→ `needs`), condition + Failed (→ `needs`, the condition wins over
the phase), deletionTimestamp + condition (→ `terminating`, deletion still wins), and `status:
"False"` on the condition (must not match). The Go suite builds its own `stubPod`s and does not read
`kube.json`, so this test is independent of the fixture.

The orchestrator's mutation will differ from yours — expect a change to the *condition matching*, not to
the branch's position (e.g. accepting `status: "False"` as a match, or matching the condition type by
substring). Keep the matcher in one place a one-line mutation can soften.

## Definition of done

The contract names the condition in both `api/openapi.yaml` and `docs/api.md`, the Go projection
implements it with a table test that covers all five cases above, the docs say out loud that no runtime
publishes it yet, `web/src` and `web/dist` are untouched, and the three gates are green.
