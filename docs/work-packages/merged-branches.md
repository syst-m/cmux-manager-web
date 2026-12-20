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
