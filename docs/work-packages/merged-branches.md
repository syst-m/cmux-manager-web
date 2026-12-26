# Merged-branch record — tip SHAs at deletion

Every branch below is an ancestor of `main` (verified with `git branch --merged main`);
the worktree was removed and the branch deleted. The SHA is recorded here so the commit
survives the reflog expiry and nobody re-discovers the branch as unmerged work.

| Branch | Tip SHA | Merged via |
|---|---|---|
| `wp21-go-correctness` | `84b1265` | `b591adb` |
| `wp23-e2e-second-stab` | `fa2b1cc` | `6b7e1a0` |
| `wp24-ui-options` | `ee76617` | `dba97e7` |
| `wp25-deploy` | `84a860c` | `3783706` |
| `wp26-podruntime-vocabulary` | `70b8ac9` | fast-forward, `70b8ac9` is on main |
| `wp-hacker-man` | `2c55ee4` | `f152b38` |
| `wp27-pen-remediation` | `b9361be` | fast-forward, `b9361be` is main |
| `wp31-contract` | `d5ed751` | `a16e1c1` |
| `wp30-jwks` | `f76947a` | `6b6a479` |
| `wp30-client-secret` | `c36c709` | `1476dbc` — WP30's follow-on (the dead `client_secret_file`), not a separate package |
| `wp29-ws-kube` | `ca44a08` | `d613075` |
| `wp32-secrets-informer` | `6855581` | `8b9aeeb` |
| `wp33-e2e-components` | `e1c51f9` | `e2d0f7c` |
| `wp28-api-readpath` | `26bdf61` | `6d7886e` |
| `fix-spec13-post-merge` | `ebcba96` | `775367d` |
| `wp35-ws-reachability` | `1bd60f3` | `f64ce38` |
| `wp36-audit-actor` | `7076f74` | `76349ca` |
| `wp39-ws-error-shape` | `74071c0` | `413c1ff` |
| `wp37-allowlist-render` | `6c06a59` | `7a2485e` |
| `wp38-client-dist-seam` | `7b0ba6d` | `947eaca` |
| `wp42-collector-cache` | `da24e84` | `736e305` |
| `wp40-api-contract` | `524d7c2` | `f704ab8` |
| `wp41-handler-residuals` | `28f6323` | `7bf7f6e` |
| `wp43-e2e-logs` | `a0b0b4d` | `4cad0ab` |
| `wp44-requestid-logs` | `3786c2e` | `05be9dc` |
| `wp45-web-client` | `a3f2923` | `1c2f6d6` |
| `wp46-collector-named` | `a09fda8` | `9a364d0` |
| `wp47-e2e-hygiene` | `9bab654` | `cecbf73` |
| `wp51-page-skeletons` | `752045d` | `d362aa7` |
| `wp50-auth-off-profile` | `a18528f` | `edf5e95` |
| `wp48-matrix-rederive` | `6f58833` | `8c05306` |
| `wp52-needs-input` | `5f969d1` | `204ef92` |
| `wp53-plan-rederive` | `07332f8` | `b3dbca6` |
| `wp54-follow-ups-doc` | `c245dad` | `2781d61` |
| `wp49-palette-leg` | `83b873f` | `46d35b2` |
| `wp56-oidc-placeholder` | `5bc1396` | `d8403e6` |
| `wp55-e2e-legs` | `5605e3f` | `83930e3` |
| `wp57-token-file` | `4c626cc` | `ecc6047` |
| `wp58-offgroup-session` | `6c4bc6c` | `2879679` |
| `wp59-kubeconfig-validation` | `3d4c2c8` | `720466a` |
| `wp60-oidc-validate` | `07b1925` | `82040fb` |
| `wp61-logout` | `556dbcd` | `ffc3052` |
| `wp63-kube-incluster` | `18143aa` | `8af65c3` |
| `wp64-doc-manifest-sync` | `f89c49f` | `1e327b9` |
| `wp62-web-logout` | `cd1c06d` | `4b4a576` |
| `wp65-spec-declarations` | `dd5898b` | `32167f7` |
| `wp66-ws-cluster` | `027ae51` | `85a2366` |
| `wp67-kube-redundant-check` | `0654b34` | `f65a1da` |
| `wp68-doc-copy-gate` | `c6b1a00` | `c8bbed7` |
| `ci/fix-lint-manifest-steps` | `bae6480` | `f457bbd` — PR #3, merged from GitHub; the branch survived the local sweep |
| `wp71-auth-error-body` | `cb41bff` | `c0a264c` |
| `wp72-logrow-stream` | `b5242c3` | `c800f81` |
| `wp73-config-schema-split` | `4221e99` | `c1c69d4` |
| `wp74-drift-fingerprint-cache` | `6a40c72` | `f93acb5` |
| `wp75-oidc-success-bound` | `1964473` | `9bef042` |
| `wp76-e2e-typecheck` | `abf73a9` | `75a0c17` |
| `wp77-es256-raw-signature` | `5e5b3b7` | `d2b4216` |
| `wp79-oidc-read-error-shape` | `101ba82` | `4416373` |
| `wp78-e2e-oidc-leg` | `e076efc` | `d5cf32b` |
| `wp80-oidc-username-mapping` | `f420d80` | `1214288` |
| `wp81-e2e-trace-secret` | `ea065f1` | `88a562b` |
| `wp82-token-reject-truncation` | `d6b35a9` | `c36bb79` |
| `wp83-salvage-nested-walk` | `677ab49` | `8e6d0ee` |
| `wp84-ci-red-jobs` | `c9ab6b6` | `b0496f1` |
| `wp86-image-job-push` | `d89e314` | `a36cbd5` |
| `wp85-godeps` | `3485990` | `c661024` |
| `wp87-licenses-fail-loud` | `330f113` | `8efc58d` |
| `wp88-release-push` | `19fd7b2` | `cda75ff` |
| `wp89-ci-audit-commitback` | `84513c5` | `47d4d41` |
| `wp90-e2e-coverage-audit` | `ec0c47e` | `031d715` |
| `wp91-drawer-scrim` | `0e75662` | `48c28e2` |
| `wp92-licenses-test-harness` | `e6bb13a` | `f9c5647` |
| `wp93-goroot-makefile` | `7106893` | `d070728` |
| `wp94-kaniko-node` | `2a29b20` | `7749d97` |
| `wp95-store-manifest` | `0997bd1` | `19d8bf6` |
| `wp98-scripts-tests` | `f1da44b` | `67fbb35` |
| `wp97-db-config` | `b85e1bf` | `b968844` |
| `wp96-store-go` | `2cfee87` | `d0cd1a4` |
| `wp100-rbac-clusterrole` | `1f34a26` | `c85c409` |
| `wp99-tenancy-core` | `8e4c427` | `5f4b98a` |
| `wp101-api-tenancy` | `5ec562c` | `3e7d67d` |
| `wp102-web-tenancy` | `ce12e59` | `75228e1` |
| `wp105-exec-hub` | `f2c09bf` | `81cd845` |
| `wp101-review-fixes` | `619a015` | `ded1e5a` |
| `wp102-web-fixes` | `272e25d` | `26d282c` |
| `wp104-provision-core` | `925cb43` | `5949179` |
| `wp106-provisioning-api` | `7b9fc84` | `fc8bad0` |
| `wp103-e2e-tenancy` | `4ecc301` | `94b7885` |
| `wp107-web-m9m10` | `48932b9` | `e01dbce` |
| `wp107-web-fixes` | `f7e982c` | `70d4276` |
| `wp108-e2e-provision-terminal` | `3f00ebb` | `fd8eb9d` |
| `wp8788-pagination` | `c4b3dab` | `1f5cc17` |
| `wp-teststrength` | `398c1f2` | `86e095b` |
| `wp-matrix-redrive` | `5ed97bd` | `800fb21` |
| `wp-wizard-correctness` | `9e6b1a3` | `da47efd` |
| `wp-teardown-f115` | `4799ba1` | `8437590` |
| `wp-coverage-f113f114` | `b3b6195` | `ed9be75` |
| `wp-exec-reaper` | `a442354` | `1c0a6e0` |
| `wp-exec-order` | `da0e286` | `0577bc8` |
| `wp-g12-matrix` | `278c4cb` | `fddcf3f` |
| `wp-name-spine` | `b2a8aaa` | `c9b2157` |
| `wp-lease-list-join` | `6349c44` | `221146a` |
| `wp-m11-contract` | `6c88358` | `4fb1424` |
| `wp-pollfix` | `59a7a87` | `978da9b` |
| `wp-deploy-gates` | `d667e48` | `11eb83e` |
| `wp-lease-legacy` | `9de9073` | `f5dbb9f` |
| `wp-lease-index` | `ed3e7e3` | `2664c04` |

`wp27-pen-remediation` carries three commits, and the second and third are the orchestrator's,
not the package's. `3091529` regenerates `docs/licenses/go-dependencies.txt`, which the brief's
gate list named as `golangci-lint run ./...` and so never ran — `make lint` is broader than
`make lint-go` and also runs `scripts/check-openapi.py` and `scripts/gen-licenses.py --check`.
`b9361be` fixes the e2e regression the branch introduced: F-05's CA-bundle error, F-06's role
default and F-07's structural auditing each broke a file the brief put on the do-not-touch list
(`cmd/cmxweb/config.go`, `e2e/fixtures/kube.json`, `e2e/journeys/09-audit.spec.ts`). Both are
recorded as instructed deviations in [wave10-pen-remediation.md](wave10-pen-remediation.md) and
the decision log, not folded into the agent's own commit.

`wp36-audit-actor` carries one accepted scope deviation. Its commit touches `internal/api/login.go`,
which the package's **You own** list does not name — though its scope item 2 says "apply it at the login
call site", so the instruction implies the file and the do-not-touch list does not name it either. The
agent flagged it rather than implementing it silently, which is the behaviour the package's
"you may refuse an instruction" clause exists to produce. The merge message records the acceptance.

`wp37-allowlist-render` has two commits and the second is a verification artefact, not a fix.
`2a9b7c4` passed `go test ./...`; the orchestrator's mutation — `ValidateNamed` stubbed to
`return nil` — passed `internal/collector` *and* `internal/api`, which showed the named gate's
reject direction had nothing behind it. `TestNamedUnknownName` grades `Render`, not the gate:
`QueryNamed` renders first and `Render` refuses an unknown name before `ValidateNamed` is reached.
`6c06a59` adds `TestValidateNamedRejects`, which hands the gate a `RenderedQuery` a caller
assembled — the only way in. The tip recorded above is the second commit, so the verification of the
first still names a real object.

`wp38-client-dist-seam` carries one accepted scope deviation and one error in the package file itself.
The deviation is `internal/api/sessions.go`: on neither the owned list nor the do-not-touch list, and
the change is two comment lines. The `writeGate` doc block said "web/src/api/client.ts does not send
it yet (recorded in FOLLOW-UPS)" and shipping the client fix without editing that sentence would have
left the source describing a state it had just ended. The agent flagged the file rather than editing it
silently, which is what the deviation clause is for. The package-file error is mine: it names
`web/src/components/MachineDetail.tsx`, twice, and that file does not exist — the page is
`web/src/pages/MachineDetail.tsx`. The agent edited the real path and reported the discrepancy instead
of creating a second file beside the first; the package file is corrected now.

`wp28-api-readpath` carries one orchestrator-authored resolution rather than a follow-on commit.
`internal/api/stubs_test.go` conflicted because WP28 and WP29 deleted rows from opposite bases:
WP28 branched from `9718174`, before WP29's merge, so its copy still carried the three `/ws/*` rows
main had already removed, while main still carried the 18 rows WP28 had implemented. The base table
had 23 rows, the two packages implemented 21 of them between them, and the two survivors are the
query routes. The reasoning is in the merge message; the case it is the worked example for the
ownership rule's claim that a shared table is a seam and needs one owner.
`wp40-api-contract` carries eleven files beyond its owned list, and the two that matter are
`internal/api/sessions.go` and `internal/api/router.go` — both named on the package's own
do-not-touch list as WP41's. The deviation is not drift, it is item 5: moving the `X-DryRun` setter
from `writeGate` into `response.go` is a `response.go` change that cannot be made without editing the
call site, and declaring the five lease and token writes as dry-run-capable means putting a gate in
the files that answer them. The merge message carries the acceptance and the counts it was verified
against (49 paths, 51 operations, 50 mux patterns — the 51-to-50 collapse read out of
`auth.MuxPattern`, not taken from the comment that now claims it).

`wp41-handler-residuals` carries six files outside its owned list, and three of the package file's own
claims were wrong. The claims: item 1 said "the 412 path" where §1.3 has no 412 and a failed If-Match
is 409 `conflict` throughout this repo; item 6 said `TrustedProxies` existed in `cmd/cmxweb`'s config
struct and the template and that nothing read it, which is inverted — it existed in `auth.Config` and
`api.Deps` with full F-03 resolution in `NewRouter` and was missing from `cmd/cmxweb`; item 8 put
`GetSecret` in `internal/store`, and it lives in `internal/kube/cache.go`. The first and third of
those wrong entries are why the branch touches `deploy/templates/*.tmpl` and `internal/kube/**` — the
agent edited the files that hold the things the package named. The `web/src/api/types.ts` edit (a
comment at `:273`) is the one that breaks the wave rule stating that exactly one package may touch
`web/src`: WP43 owns it. Accepted because a comment in a type-only file cannot change the emitted
bundle, which is what the rule protects — verified by rebuilding on the merged tree, where the
committed bundle is byte-identical at 345339 bytes.

`wp43-e2e-logs` is the wave's only package with no scope deviation: six files, six owned. Its
pre-fix test claim was verified by restoring the pre-fix `Logs.tsx` and re-running the suite rather
than by mutation — `1 failed | 4 passed`, the failure naming `.error-panel[role="alert"]` null on a
page with content.

## Wave 15

`wp44-requestid-logs` is the only branch here whose recorded tip is not the commit its agent ended
on. `9e362c9` is theirs; `3786c2e` is the orchestrator's, added at merge, and it exists because of a
mutation. Their `TestLogLineParsersAgreeOnOneLine` has four rows and every one of them fails the
first `Cut`, the stamp parse, or the second `Cut` — so none of them ever reaches the
`stream != "stdout" && stream != "stderr"` clause, and deleting that clause left the whole suite
green. The row the branch now carries (a valid stamp with the stream token `metrics`) is what makes
the clause guarded: with it the mutation fails three assertions naming the row, without it nothing
notices. Their test's own comment claimed the table catches "a mutation inside `parseLogLineParts`
itself", which was true of the cut and not of the validation. The branch's headline is a correction
to the wave's own package — the package said "the routing path drops the header", and it doesn't:
`withRequestID` sits inside `Router.Handler()` and every response through the chain already carried
`X-Cmxweb-Request-Id`, so the defect was the writers invoked *below* the chain. Their call-site
table needed a split the merge message records: a naive grep gives 19 `writeJSON(` outside
`response.go`, 17 of which plus the definition are the `(c *wsConn)` method, not the HTTP helper.

`wp45-web-client`, `wp46-collector-named` and `wp47-e2e-hygiene` are covered by their merge messages
(`1c2f6d6`, `9a364d0`, `cecbf73`) and by the corrections written into their package files in
`d478faf`. Two facts are worth carrying past those: `web/dist` stayed a single-owner seam this wave,
and the proof is `make dist-check` rc=0 on the merged tree — the only check that survives an
uncommitted merge being misread as drift; and `e2e/lib/reap.sh` now owns every leftover process and
scratch directory on a checkout, replacing the Makefile's inline `pgrep` loop that could see one of
the three populations and that two naive `pgrep -fc` invocations from the orchestrator reproduced
live, each counting its own wrapping shell's argv.

Wave 21 is the wave where the packages corrected their own briefs, and all three merges carry
a correction rather than only a fix. **WP59** implemented the `cfg.Host == ""` guard its
package specified and then proved the specification impossible: `BuildConfigFromFlags` cannot
return a hostless `rest.Config` with `err == nil` — `merged_client_builder.go:104-127` returns
`nil, err` on any non-empty error, falls through to the in-cluster config when a pod
environment exists, and its terminal `return mergedConfig, err` always carries the
empty-config error. The agent enumerated 144 inputs across three environments and found zero
hostless results; I checked the source claim against client-go v0.37.1 rather than take the
probe's word, and both of its mutations were grep-confirmed and *passed*, which is the honest
answer for a guard that is unreachable by construction. The live defect it found beside the
guard — a `kube.kubeconfig` that is not a kubeconfig silently yields the pod's own cluster —
becomes F23. **WP60** was told to call `Validate()` unconditionally and measured that doing so
breaks 143 tests across three packages, so it gated the call on a new `oidcEndpointsComplete`
and defended the gate with two further mutants; it also found the finding's cited grep was
scoped to `oidc.go` alone while `auth.go:311` has called `Validate()` since WP19, so the
deploy path was already strict and F11's real residual was every caller that is not
`auth.New`. **WP61** found the app had no logout at all — not a half-implemented method but no
spec row, no openapi path, no route entry and zero non-test callers of `Clear` — and shipped
`POST /api/v1/logout` as row 40, appending rather than inserting so no row renumbered.

Two orchestrator-side notes from that wave. The register's numbering was not pre-allocated, so
WP59 proposed a new finding numbered F22, which is taken by the closed `oidc.go` `REPLACE-ME`
entry; WP61 caught it, verified F22 was the highest existing number and took F23. And two of
three packages reported that the finding they were handed described reality from a single-file
grep — which is now a fifth register status label, *Closed, description corrected*, applied to
F11 and F21 and nowhere else. The release commit `b31c134` belongs to this wave too: the v0.1.3
kaniko build printed a render command carrying the image and digest but not `CMXW_VERSION`, so
the render fell back to the Makefile's stale `RELEASE_VERSION ?= v0.1.2` and put a v0.1.3
digest behind a v0.1.2 label; the pins were bumped at the Makefile, which is where the release
record lives, and `make render-check` with no overrides now reproduces all five manifests.

## Wave 22

Three packages, and the wave's shape was set by one file: `web/dist` is a committed artefact and
`make e2e` serves it rather than `web/src`, so only one package per wave may own `web/src`. That
left `web/**` to WP62, `internal/kube/` to WP63 and `deploy/**` + `docs/**` to WP64 — a genuinely
disjoint partition, and the reason the wave ran at three again rather than four.

**WP63** closed F23 and, in doing so, produced a second finding out of my own mutation. Its
`validateKubeconfig` runs before `BuildConfigFromFlags` because the in-cluster substitution that F23
is about happens *inside* that call, so no check on its return value can see it. I ran a mutation
different from the author's — `len(cfg.Clusters) == 0` softened to `< 0` — grep-confirmed it at
`:119`, and it **passed**. Not a weak test: a structural impossibility. Whenever `Clusters` is empty,
either `CurrentContext` is unresolvable (the context check fires) or the named cluster is absent from
the empty map (the next check fires), so the clusters predicate can never be the sole discriminator.
Filed as F28, and named in the register as the second consecutive wave in which a package ships a
check that cannot be the reason for the thing it claims to catch — the first being WP59's
`cfg.Host == ""` guard, which WP63 had itself caught and replaced.

**WP64** closed F1, F2 and F8 and made one accepted deviation from its own do-not-touch list: it
edited `api/openapi.yaml:391`, which its brief excluded on the grounds that "nothing here needs
them". The exclusion was wrong — that line carries the assumed Secret name verbatim, and
`scripts/check-openapi.py` validates structure only, so lint would have stayed green straight over
the stale name. Accepted and recorded in the merge message rather than smoothed over, in the same
category as WP36's and WP38's accepted deviations. It also edited `docs/FOLLOW-UPS.md`, which its own
brief says is WP62's file and that it should *report* rather than edit.

**WP62** shipped the sign-out control WP61 deliberately left behind, and found four false premises in
its own brief (F25, F26, F27) — two of the premise table's four greps do not reproduce at the commit
the brief vouches it was written against, and the ownership list omits the two files its own
tripwires force the moment `api` gains a member. Its `npm test` count (291 across 38 files) is the
reported number, reproduced in the worktree rather than accepted from the report.

**The register's section numbers were the wave's one real merge problem.** Finding numbers were
pre-allocated for wave 22 — the fix for wave 21's F22/F23 collision — but *section* numbers were not,
and WP64 created "6 · The docs/rendered-artefact pair" while WP62 created a section 6 "Web SPA".
Git's three-way merge took the content union cleanly, so the defect survived into `main` as two
headers numbered 6. Settled as 6 · Web SPA and 7 · The docs/rendered-artefact pair: the numbered
subsystem sections continue in order, and the docs/rendered-artefact section is a grouping section
whose own text says its entries are "grouped here rather than slotted into sections 1–5", so it goes
last. The general rule is the pre-allocation rule extended — a wave that allocates finding numbers
without section numbers has allocated half a counter.

`6aa0feb` is the orchestrator's own commit and belongs to this wave: WP63's and WP64's merge messages
each promised to apply a comment wording the other had *reported* rather than edited (WP64's
replacement for `internal/kube/client.go:52-57`, WP64's F33 wording for `internal/auth/local.go:21-23`
once WP64's own branch carried it). Applying reported wording as a separate commit is what keeps the
report-only co-ownership rule from being decorative.

Gated on the merged tree at `4b4a576`: `go test ./...` exit 0, `make -s lint` exit 0 (0 issues),
`make -s dist-check` exit 0, `make -s e2e E2E_PORT=8182` exit 0 with **53 passed** — up from the 51
baseline, the 15th leg being WP62's. Pushed and verified against `git ls-remote origin refs/heads/main`.

## Wave 23

Four packages, and the wave was partitioned from the register rather than from the plan. The plan's
M3 row still named three blockers when two of them were gone — `Exchange` sending no client secret
was fixed by WP60 (`82040fb`, tip `07b1925`) and the `redirect_base` fix had landed in the templates —
so M3's remaining blocker is a browser OIDC login, which is not delegatable. That left the open
register findings as the only delegatable work, and the four packages were cut from it: WP65 (spec
declarations), WP66 (the `/ws/live` residuals), WP67 (the kube redundant check), WP68 (the doc-copy
gate). `web/src` had no owner this wave, deliberately, so the two packages that needed a `web/src`
change reported the diff instead of making it.

**WP65** (tip `dd5898b`, merged `32167f7`) closed F25, F14 and F17 and applied four register
corrections the orchestrator had re-derived rather than carried forward — F15 (fixed by WP31, still
marked Open), F33 (fixed by `6aa0feb`, still marked Open), F4 (the named function no longer exists;
WP46's `ValidateNamed` is the fix), and F20 (terminal, listed so it would not be treated as open
work). Briefing an agent against an already-fixed finding gets you a branch that "fixes" it again, so
these went into the brief as pre-written corrections rather than as work. Its `api/openapi.yaml`
change forced a `web/src/api/client.test.ts` change it was not allowed to make — dropping the
`noCsrf` field and flipping the grading assertion from `toBe(!e.noCsrf)` to `toBe(true)` — and that
report-only diff was applied into the merge commit itself, because the branch alone is red on
`npm test` by design.

**WP67** (tip `0654b34`, merged `f65a1da`) is the wave's lesson about the difference between citing a
line and reading a function. My brief asserted the clusters predicate sat *last* in
`validateKubeconfig` and recommended moving it to the top; it has been **first** since `18143aa`, and
my line citation (`:119`) was correct while my description of the order around it was not. The brief
also asserted "Every location above was opened against `2c45525`." The agent reported the false
premise instead of implementing the no-op, reframed F28 as *redundant as a rejection, not as a
diagnostic*, and opened F40 for the register's half of the same error. Its change is comment-only. My
mutation was a fifth beyond the author's four — the ordering swap the new docblock claims is
load-bearing — and produced `got "…no cluster for the current context" want "…not a kubeconfig: no
clusters defined"` through both doors.

**WP66** (tip `027ae51`, merged `85a2366`) closed F18 and F19 and deviated from its own ownership in a
way the deviation clause exists for: it edited `internal/api/sessions.go`, which is on neither its
own-list nor its do-not-touch list, to extract `handleSessionDrift`'s body verbatim into
`driftReport(ctx, pod)` so `wsLiveResources` could reuse it. F19's projection needs the computation
the REST handler already has, and duplicating it would put two drift implementations in one package.
Accepted and recorded in the merge message. Its F18 fix also needed a paragraph in `docs/api.md` §13.2,
which WP65 owned and had already merged, so the paragraph went in at merge time — the same
report-only pattern as WP65's `web/src` diff. The `FOLLOW-UPS.md` merge conflicted, with three
co-owners on one file; both sides were appendices to the same paragraph and neither replaced the
other, so the resolution keeps both. `make e2e` run twice on `E2E_PORT=8184`, both at **53 passed**.
My two mutations were deliberately not the author's: for F18 I set the fallback stream to `"stderr"`
where the author had reverted it to `"stdout"` (both tests die naming `stderr`), and for F19 I
deleted `item["id"] = report.SessionID` where the author had renamed `"drift"` to `"drifts"` — three
tests die naming the missing `id` key, which is the F38 finding's own subject.

**WP68** (tip `c6b1a00`, merged `c8bbed7`) closed F32 and took the *other* branch of the fork its
brief had recommended against: the brief recommended a tolerant gate, and the package argued that the
doc blocks had to be rewritten as byte-identical true copies first, which resolves the drift, the
missing documents and the crossed `---`/fence anchor problem in one move and then lets the gate
compare parsed YAML. Its attribution rule is the `(kind, metadata.name)` multiset rather than
`metadata.name` alone, because `cmux-manager-web` names six objects across four manifests. It closed
F43 (the §6.4 block shipped the template's unsubstituted `image: __IMAGE__`) and opened F44 and F45.
My mutations used two sites the author had not: a string drift on `Service…spec.loadBalancerIP`
(exit 1, both values named) and a numeric drift on `spec.ports[0].port`. The second one was the
informative one — softening `scalars_equal` to `return True` turns the numeric case from exit 1 to
exit 0, proving that branch load-bearing, while the string case never reaches it because `compare`
routes `str/str` through `diff_strings` instead.

Gated on the merged tree at `c8bbed7`: `go test ./... -count=1` exit 0 (12 packages), `make -s lint`
exit 0 (0 issues, now including `doc-copies-check`), `make render-check` exit 0, `make e2e`
`E2E_PORT=8184` exit 0 twice with **53 passed** both times. Pushed and verified against
`git ls-remote origin refs/heads/main`. All four branches deleted with their tips recorded above; no
worktrees remain.

## Wave 25

Three packages, and the fourth candidate deferred rather than squeezed in. Wave 24 left nine open
findings; three are terminal (F3's TOML grammar, F26 and F27), one is not delegatable (M3's browser
half), and the actionable set is F51, F37, F49+F50 and F31 — four packages. **F37 went to wave 26** on
the skill's own rule that the ceiling is orchestrator verification throughput, not agent count, and
because its fix needs a design decision a brief cannot make for an agent. WP74's brief is already
written, so the deferral costs the next wave nothing.

**WP71** (tip `cb41bff`, merged `c0a264c`) closed F51 and filed F52. Its work arrived **uncommitted** —
the branch tip was still the base commit and the change existed only in the working tree, which is the
failure mode the skill's "never trust the report" step exists to catch: the report was accurate about
the file list and silent about the commit, and a merge of that branch would have merged nothing. The
orchestrator committed the diff on the branch and verified the merged result rather than merging the
claim. The design judgement the brief forced — sentinel vs constructed `*AuthError` — went to
constructed, and the premise behind it was checked rather than accepted: `auth.go:205` compares
`ae == ErrCSRF` **by pointer**, so a constructed `AuthError` with a novel Cause still maps to
401/`unauthenticated` through the type branch. That is what lets the fix add a diagnostic without
adding a §1.3 row or touching `auth.go`, and it is the part an agent could have gotten wrong silently.
F52 came out of the brief's own instruction to check the success path for the same property: the 200
branch decodes with `json.NewDecoder(resp.Body).Decode`, unbounded, where `jwks.go` already reads its
fetches through a `LimitReader`.

**WP72** (tip `b5242c3`, merged `c800f81`) closed F49 and F50 and filed F53. The brief forced one design
out of three and forbade implementing two "for coverage"; the agent took the `data-stream` attribute and
argued the other two away in the component's own docblock, not only in the report — a visible label is a
fourth column in a row `design.md:299` specifies as three, and folding `stream` into the `.lv` glyph
would make the left rule mean severity *and* provenance at once. F50's union widening is the part that
could have broken the build and didn't: the sweep over `web/src` found no exhaustive `switch` and no
`Record<LogLine['stream'], …>`, so `'stdout' | 'stderr' | ''` breaks nothing and `make typecheck` exits
0. **F53 is a process finding about this repo's own gate**: the agent's first e2e run failed on its own
edit — `stream: row.getAttribute('data-stream')` without `await`, a `Promise<string>` assigned to a
field declared `string | null` — and `make typecheck` did not see it, because `web/tsconfig.json:20`
includes only `src` and `vite.config.ts`. The repo has `sha-check`, `dist-check` and `doc-copies-check`
each grading an artefact; the type of `e2e/**` is the artefact none of them grades. It also verified the
correction the brief carried to WP70's report: two `stream` occurrences in `LogRow.tsx`, not the three
WP70 counted.

**WP73** (tip `4221e99`, merged `c1c69d4`) closed F31 and filed F54. The package's substance was the
compat judgement, and the agent argued it rather than inheriting the brief's recommendation:
additive-with-deprecation, with the hard cut rejected because the repo itself ships the old key (an
upgraded deploy would either fail on a required-but-absent key or silently drop the operator's 30 s),
and plain additivity rejected because two permanent spellings of one value is a permanent ambiguity. The
deprecation warning is what makes the old key a migration rather than a museum piece.
`TestPrometheusCacheSetsBothTTLs` — WP64's F1 test, the one the split removes the premise of — was
revised rather than deleted, which is the easy place to cheat: the legacy arm survives intact (30s →
30s/30s, now also asserting the warning), the unset arm survives, and two arms were added with values
distinct from each other and from the defaults so a collapse fails by name. **F54** is a genuine find
inside the package: `config.go`'s docblock argued at `:411-414` that an unset key must stay unset
*"rather than writing the instant default into the range TTL of every unconfigured deploy"*, and
`defaultConfig()` at `:173` did exactly that. Latent rather than a field defect, but a comment arguing
against a behaviour 240 lines below it performed.

**Step 0 corrections that mattered.** `.github/workflows/ci.yml` has `cache:` hits at lines 151 and 204,
but they are `actions/setup-node` cache settings, not the prometheus key — so ci.yml was never in
WP73's scope, and taking the register's five-site list at face value would have put a false file in its
ownership. And F51's register entry and the brief disagreed about the answer (400 + a new §1.3 row, vs
401 under the existing row); the brief won as the newer text, and the entry now carries an annotation
saying so rather than a closure that contradicts the prescription above it.

**My mutations were again not the authors'.** For WP71 I shrank the bounded read itself
(`maxTokenErrorBodyBytes` → `1`) where the author had neutered `isOAuthErrorCode` — the author's
mutation tests the code-shape check, mine tests the cap, and the test died naming the fallback
swallowing the value. For WP72 I rendered `data-stream={line.stream || undefined}` where the author had
rendered a constant — mine tests F50's specific claim that the empty string must be *rendered* and not
omitted, and it failed `expected null to be ''` in two tests. For WP73 I made the `cache_instant`
override unconditional (`if instant > 0` → `if true`) where the author had moved the range value into
the instant field and dropped the legacy fallback — mine tests the *condition* under which a specific key
applies, and it failed naming `cache: 30s + cache_range: 60s = 0s/1m0s, want 30s/60s`. All three
grep-confirmed applied before their results were read, and each reverted with `git status` verified
clean afterwards.

| Gate | On the merged tree |
|---|---|
| `go build ./...`, `go vet ./...`, `go test ./... -count=1` | 0, 0, 0 — 12 packages ok |
| `make -s lint`, `make dist-check` | 0, 0 |
| `cd web && npm test` | 0 — 293 passed / 38 files (291 + WP72's two new `LogRow` tests) |
| `make e2e E2E_PORT=8090` | 0 — 53 passed (30.0s), 0 — 53 passed (27.5s) |

## Wave 24

Two packages, cut from the register the same way wave 23's were, and sized to the orchestrator's
verification throughput rather than to the finding count. Of wave 23's eleven open findings, three are
terminal (F3's TOML grammar, closed by never adding a parser; F26 and F27, this session's own process
findings), one explicitly wants its own wave (F31's `prometheus.cache` schema split), and one is not
delegatable at all (M3's browser half). That left five actionable findings across four files, and
pairing them by *gate* rather than by *feature* collapsed three plausible packages into two: F34 and
F35 are one-sentence docblock fixes whose own package would have run the full Go gate to ship eight
lines of prose, so they ride with the e2e work that has to run that gate anyway.

**WP69** (tip `3229757`, merged `d328299`) closed F44 and F45 — the two things `make lint`'s new
`doc-copies-check` could not see, both of which WP68 had filed rather than fixed. It took the durable
half of F44's fork: rather than deleting the §6.1 version line, the marker syntax grew an
`expect="KEY=VALUE"` attribute the gate checks against the *rendered* output, so a snippet that quotes
a rendered value can now be graded without being a copy of it, and the stale `v0.1.3` fails today. On
F45 it added the mirror direction — every rendered manifest's `(kind, metadata.name)` must appear in
the doc — and then had to write the missing section to be mergeable, since the check alone ships red:
§6.6 embeds `deploy/plain-yaml/40-monitoring.yaml` as a true copy, two paragraphs and a block, and
`DOC_EXEMPT` ships empty. It also corrected two dangling §6.7 cross-references to §6.6.

The report volunteered a limitation rather than smoothing it over: mutation B (coverage compared by
kind only) is not differentially provable on this tree, because attribution pins every block
contributing to `covered`, so `covered ⊆ manifest pairs` and each kind lives in exactly one file — the
two comparisons agree on every reachable injection. The brief had asked for a mutation the tree cannot
isolate. The merge message records the answer instead of a pass.

**WP70** (tip `b4fef51`, merged `634ebfb`) closed F34, F35 and F39 and filed and closed F48 in the same
commit. The two docblocks took the register's pre-written wording verbatim, and the F34 closure also
corrects the register's own two citations in place — `:1385-1389` and `:1388` were correct at
`f65a1da` and moved eleven lines when WP66's `driftReport` extraction landed above them, which is this
register's F40 class rather than a new finding. F39's fix is the substantive half: `syntheticLog` now
brackets the stamped run with two records carrying an empty `ts`, and `logRecords` prefixes only a
record that has a stamp to prefix, so the unparseable-line branch F18 settled is finally reached under
Playwright. The entry's hedge — *"a go-level table test … may be the only cover"* — is disproved by
running the suite: the existing 53 tests pass with the fixture changed.

F48 is the finding the brief did not have and the value of opening a comment against the code it
describes. `05-logs.spec.ts` excused asserting only the stream rows' *count* by describing a parser
divergence WP44 had already removed, and that stale comment was the stated reason the stream's content
went ungraded — so correcting it upgraded an assertion rather than only fixing prose. The rows are now
compared as **tiling**: whole copies of the log, an exact multiple of the tail's length, reading as
that log repeated. `===` against the prescribed slice would fail on correct behaviour, because
`Logs.tsx:129-133` reconnects three seconds after the socket closes and legitimately appends another
copy. The package also corrected the old comment's *reasoning* about overshoot: the 250 ms pump window
decides when rows arrive, not how many, so batching was never why the count could exceed two tails.

WP70's report self-reported a near-miss that is worth more than a clean result. Its first version of
the F39 assertion used `/^\S+ (stdout|stderr) /`, and the always-prefix mutation **passed the whole
suite** under it — `${''} stdout ${text}` yields a leading space the regex cannot match, and both
parsers agree about that line either way, so nothing downstream of the fixture notices. Exact literals
replaced the regex. It is the same class of hole F39 was filed for, found in the package that closes
F39, and it was caught by a re-run rather than by the report's own confidence. The report also caught
its own `sed` slip: the F35 reflow had moved `wsParseLogLine`'s parseable-branch return from `:812` to
`:811`, so a line-number-pinned patch would have silently hit a blank line — the grep-before-reading
discipline caught it, and F48's entry now cites both numbers.

F49 and F50 came out of that work and are reported rather than fixed: `LogRow` renders no `stream`, so
F18's stream half is unobservable at e2e however rich the fixture gets, and `web/src/api/types.ts:352`
types `stream: 'stdout' | 'stderr'` where the DTO answers `""`. Both live in `web/src/**`, which no
package owned this wave, so they went to the register instead of the diff.

Gated on the merged tree at `f2edebe`: `go build ./...` and `go vet ./...` exit 0, `go test ./...
-count=1` exit 0 (12 packages), `make -s lint` exit 0, `make e2e E2E_PORT=8186` exit 0 twice with **53
passed** both times, `cd web && npm test` exit 0 at **291 passed / 38 files**. `make render-check` was
run on WP69's branch and merged tree, not on WP70's, which changes no rendered artefact. Pushed and
verified against `git ls-remote origin refs/heads/main`. Both branches deleted with their tips recorded
above; no worktrees remain.
