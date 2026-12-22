# WP67 — F28: the kubeconfig validation check my own mutation proved can never be the reason

**Owner:** deep-coder · **Wave:** 23 · **Base:** `main` @ `2c45525`

## What this is

One finding, in one file, and the finding came out of the orchestrator's mutation rather than out of
the code.

### F28 — `validateKubeconfig`'s clusters predicate is structurally unreachable as a sole discriminator

`internal/kube/client.go`'s `validateKubeconfig` (added by WP63, merged `8af65c3`, closing F23) checks
three things in order: `len(cfg.Clusters) == 0`, the current-context resolves, and the named cluster
exists. (The order this file originally stated — context, cluster, membership — was the wrong sequence
for the file at `8af65c3` and at `5e7b997`; F40 is the entry that caught it, and the package's
recommendation, *"the predicate is reachable if it moves first"*, described a move that had already been
made.) The orchestrator's mutation — `len(cfg.Clusters) == 0` softened to
`< 0`, grep-confirmed at `:119` — **passed the whole suite**. Not a weak test: a structural
impossibility. Whenever `Clusters` is empty, either `CurrentContext` is unresolvable (the context
check fires first) or the named cluster is absent from the empty map (the cluster check fires next), so
the clusters predicate can never be the sole discriminator for any input.

It is filed in the register as **the second consecutive wave in which a package ships a check that
cannot be the reason for the thing it claims to catch** — the first being WP59's `cfg.Host == ""`
guard, which WP63 had itself caught and replaced.

**What the package has to decide, and it is a judgement, not a deletion.** Two defensible readings and
the brief takes a side:

1. **Delete the predicate.** It is dead code, dead code in a validation path is worse than no code
   because it advertises a guarantee it cannot give, and the register already names it as such.
2. **Keep it and make it reachable.** The predicate is reachable *if it moves first*: a
   `len(cfg.Clusters) == 0` check placed **before** the context resolution is the one ordering in
   which it can be the sole discriminator — an empty cluster map with any `CurrentContext` at all is a
   kubeconfig no other check describes as malformed except this one.

**The recommendation is reading 2, and the reason is the ordering, not the predicate.** WP63's own
argument for placing `validateKubeconfig` before `BuildConfigFromFlags` was that the in-cluster
substitution F23 is about happens *inside* that call, so nothing after it can see the state before the
substitution. The same argument applies inside `validateKubeconfig` itself: the most general statement
about the config ("it names no clusters at all") should be the first check, and the specific ones
("the context does not resolve", "the named cluster is missing") after it. Moving the check to the top
makes it both reachable and correctly ordered, and it costs one moved `if` block.

Do **not** do both — deleting and re-adding in a different place is the same diff as moving it, and if
you delete it you must say in the report that you rejected the ordering fix and why.

**The second half of the work, and the half that decides whether this package is real:** whichever
option you choose, the suite must end with a test that **fails when the clusters check is removed and
passes when it is present**. If you move it to the top, the test is a kubeconfig with an empty
`clusters:` map and a `current-context` pointing at a name — which currently reaches the *context*
check and produces an error message about the context when the real defect is that there are no
clusters at all. Assert on the **error string**, not just on the error being non-nil: a test that only
asserts `err != nil` cannot distinguish which of the three checks fired, which is exactly the
weakness that let the unreachable predicate through. If you delete it, the test is the same input
asserting the context error, and you should say so.

## You own

- `internal/kube/client.go`, `internal/kube/client_test.go`
- `docs/FOLLOW-UPS.md` — co-owner, see the allocation below. **You may close F28** and you may create
  **F40, F41, F42**.

## You do not touch

- **`internal/api/**`, `internal/collector/**`, `internal/auth/**`, `cmd/**`** — any caller of
  `validateKubeconfig` whose expectations shift is a finding to report, not an edit to make. WP66 owns
  `internal/api/ws.go` this wave and WP65 owns the rest of the spec surface.
- **`api/openapi.yaml`, `docs/api.md`, `Makefile`, `scripts/**`, `deploy/**`** — other packages own
  them this wave.
- **`web/src/**`, `web/dist/**`, `e2e/**`** — no package owns `web/src` this wave. A kubeconfig
  validation change cannot reach the bundle; if you think it can, that is a finding.

## Rules that bind this package

- **The full Go gate, real exit codes**: `go build ./...`, `go vet ./...`, `go test ./... -count=1`,
  `make -s lint`.
- **No `make e2e`, no `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle
  and no package owns `web/src` this wave, so there is no port to allocate. `npm ci` in a worktree has
  previously wiped the main checkout's `node_modules` through the tracked symlink — if you need node at
  all, symlink it (`ln -s /home/cmux/workspace/git/cmux-manager-web/web/node_modules <worktree>/web/node_modules`),
  never `npm ci`.
- **This package has one job and it is small.** Do not widen it. If you find a third unreachable
  predicate in `validateKubeconfig` — and WP59's and WP63's track record says there is a real chance
  there is one — file it as F40 rather than fixing it here.
- **Mutation-test your own fix and confirm the mutation applied (grep afterwards).** And since the
  finding *is* a mutation result, do not re-run the author's: if you moved the check, mutate by
  softening the *context* check instead of deleting the clusters one, and show that the new test still
  dies for the right reason.
- **If a premise here is wrong, say so rather than implementing it.** The structural-impossibility
  argument is reproducible: enumerate the inputs yourself (empty `Clusters` with a resolvable context,
  empty `Clusters` with an unresolvable one, non-empty `Clusters` with a missing named cluster) and
  show which check fires for each. If you find an input where the clusters check *is* reachable in the
  current ordering, the finding is wrong and that is the most valuable thing you can report.

## Definition of done

`validateKubeconfig`'s clusters predicate either moved above the context resolution or deleted, with
the choice argued in the report and the rejected option named; a test added that asserts on the **error
string** so the three checks are distinguishable, and shown to fail without the clusters check and pass
with it; the input enumeration from the rules section written out in the report (three inputs, which
check fires for each, in the pre- and post-fix orderings); `go test ./...` and `make -s lint` at exit
0 with real exit codes; one mutation grep-confirmed and confirmed failing with a message naming the
defect; F28 closure wording in the report.
