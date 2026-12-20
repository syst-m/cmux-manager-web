# WP28 — implement the 18 remaining `internal/api` stub handlers (sessions, config writes, user role)

**Owner:** deep-coder (strong) · **Wave:** 11 · **Base:** `main` @ `9718174`
**Spec:** `docs/api.md` and `api/openapi.yaml` are the contract. This file routes you to the work;
neither document is yours to edit (see *You do not touch*).

## Why this is one package and not three

`internal/api/stubs_test.go:43` is `TestNotImplementedStubs` — a single table of `{method, path}`
rows, each asserting a 501 with the §1.3 `not_implemented` envelope. Every stub implemented this
wave must have **its row deleted from that table**, or the package's own test suite goes red. That
makes the whole `internal/api` stub set one seam: two agents editing one table is the collision the
ownership rule exists to prevent, and the same reasoning that made WP27 a single package applies —
the work splits across files, the risk sits in the merge.

So you own every stub handler except `ws.go` (WP29 owns the three WebSocket endpoints, because
`/ws/exec` needs a streaming `kube` API that the current `kube.Client.Exec` does not provide, and
that is a co-design between those two files).

## You own

- `internal/api/sessions.go` + `internal/api/sessions_test.go`
- `internal/api/config.go` + `internal/api/config_test.go`
- `internal/api/users.go` + `internal/api/users_test.go`
- `internal/api/stubs_test.go` — **delete the rows you implement; do not delete the test**
- `e2e/journeys/04-machine-detail.spec.ts`, `05-logs.spec.ts`, `06-terminal.spec.ts`,
  `07-config-keys.spec.ts`, `08-secrets.spec.ts`, `10-settings.spec.ts`

The e2e half is not optional and it is the reason this brief names six spec files. Those specs
**assert the 501s you are removing** — `05-logs.spec.ts:39` pins `containers.status === 501`,
`:60` pins `logs.status === 501`; `07-config-keys.spec.ts:118` pins `keys`; `08-secrets.spec.ts:94`
pins the reveal probe; `06-terminal.spec.ts:38` pins `connect`; `04-machine-detail.spec.ts:74,:101`
pin `stats` and `drift`. Implementing a handler without updating its spec produces exactly the WP27
failure mode, recorded in the README's decision log as *"WP27 was green on every gate it owned and
still broke `make e2e`"*: **a package's gate list must include every gate its merge can break.**
Update each spec to assert the real response, and keep the assertions structural enough to survive
fixture changes — the pattern `09-audit.spec.ts` now uses (assert the documented rule, not one
accidental value) is the model.

## You do not touch

`internal/api/ws.go`, `internal/api/ws_test.go`, `internal/api/leases.go`, `internal/api/login.go`,
`internal/api/query.go`, `internal/api/audit.go`, `internal/api/response.go`, `internal/api/routes.go`,
`internal/api/dto/**`, `internal/api/router.go`, `internal/api/middleware.go` — all of those are
implemented already and editing them this wave buys nothing but merge risk. Also:
`internal/auth/**` (WP30), `internal/kube/**` and `go.mod`/`go.sum` (WP29), `api/openapi.yaml` and
`docs/api.md` (WP31), `web/**` including `web/dist/**`, `Makefile`, `.github/**`, `docs/**`,
`pen/**`, `e2e/journeys/01,02,03,09,11`, `e2e/lib/**`, `e2e/fixtures/**`, root files.

**If a fix needs a file on that list, record it in `FOLLOW-UPS` rather than editing it.** One
exception is granted up front: if implementing a handler needs a field that `internal/api/dto/dto.go`
does not have, say so in your report with the exact struct and field — do not add it yourself,
because `dto.go` is a generated-shape seam and WP31's contract work reads from it.

## The work — 18 handlers, in this priority order

Each handler's own doc comment in the source names what it awaits and which existing helper supplies
the data. Read the comment before writing the body; in most cases it is a more precise spec than
anything here.

**Read path first (M3 names these explicitly):**
1. `handleSessionLogs` (`sessions.go:128`) — `kube.PodLogs(kube.PodLogsRequest{…})` returns the
   stream; §5's line-splitting rules + `dto.LogsResponse`. This is the one M3 calls out by name.
2. `handleSessionContainers` (`:92`) — project `pod.Status.ContainerStatuses` onto
   `dto.ContainerStatusResponse`.
3. `handleSessionEvents` (`:86`) — `kube.EventsForPod` already returns the cached Events;
   `dto.EventList`.
4. `handleSessionStats` (`:99`) — the named-query call plus the §11.3 degraded-vs-503 rule, which is
   the same shape `handleQuery` already implements. Read `query.go` before writing this one.
5. `handleSessionMetrics` (`:103`) — `collector.QueryNamedWindow` over the session's pod →
   `dto.SessionMetricsResponse`.
6. `handleSessionConnect` (`:110`) — the ssh/in-cluster/knownHosts block; the list already inlines
   the same pair, so the projection exists. The `wsLease` field is v1.1 — leave it empty and say so.
7. `handleSessionConfig` (`:121`) — the per-session twin of `config.go`'s namespace surface.
8. `handleSessionKeys` (`:148`) — authorized keys + host key fingerprint off the pod's
   annotations/secret.

**Then the writes:**
9. `handleSessionRestart` (`:132`) and `handleSessionRollout` (`:138`) — `kube.RestartAnnotationPatch`
   + `PatchStatefulSet`, with §7's idempotency key and the dry-run response.
10. `handleSessionScale` (`:144`) — `kube.ScaleStatefulSet` with `dto.ScaleRequest`, plus §7 dry-run.
11. `handleSessionKeysAuthorized` (`:153`) — Secret patch + the §6.1
    `dto.AuthorizedKeyResultRestart` restart-if-required contract.
12. `handleSessionSecretReveal` (`:166`) — §12.3's one endpoint allowed to return a value: gated on a
    reason, an expiry, an audit record, and **never cached** (rule 6).
13. `handleSessionHostKeyRegenerate` (`:159`) — §6.2, including the known-hosts footgun the spec
    spells out.
14. `handleConfigEnvKey` (`config.go:166`) — the four steps §7.3 defines as one unit: validate key,
    patch ConfigMap via `kube.ConfigMapDataPatch`, append a store revision, answer
    `dto.ConfigWriteResult`. A patch without the revision is how a config history silently goes
    incomplete.
15. `handleConfigFile` (`config.go:170`) — §7.3's file blob write with the per-file
    `restartRequired`/`persistsAcrossReplacement` answer.
16. `handleUserRole` (`users.go:110`) — the one mutation v1 cannot do in place (the role lives in
    v1.1's users table; v1's `auth.LocalUsers` has only `SetUsers`). The comment argues the route is
    declared-and-501 rather than half-implemented through `SetUsers`. **If you implement it through
    `SetUsers`, say why the comment's objection is wrong** — otherwise this one legitimately stays
    501 and you should leave it and record that you did.
17. `handleSessionDrift` (`sessions.go:117`) — §4.5's live-vs-committed-manifest comparison plus its
    `ignored` allowlist. The comment calls this "a body of work the spec describes in full and M3
    owns". It is the hardest item here and the last in priority order.

**You may stop early.** If the whole set is more than you can do well, take them in the order above
and list in `FOLLOW-UPS` exactly which handlers you left as 501 — a partial implementation with
honest rows left in `stubs_test.go` merges fine; a rushed one does not.

## Definition of done

```sh
cd <your worktree>                      # absolute path, every command
go build ./... && go vet ./... && gofmt -s -l .
golangci-lint run ./...                 # run directly; `make lint-go` can exit 0 on failure
go test ./... -count=1
make cover                              # must stay >= 70%
make e2e                                # all specs, not a subset — capture the real count
```

Capture the e2e command's real exit code (`make e2e > /tmp/e2e.log 2>&1; echo EXIT=$?`) — a pipe's
exit code is the pipe's. And kill any `cmxweb` already listening before the run:
`e2e/playwright.config.ts` sets `reuseExistingServer: !process.env.CI`, so a local run will happily
test a **stale binary someone else left on the port** and report a green you did not earn. Use
`pkill -f '[c]mxweb'` — the bracket, or the `pkill` matches its own command line and kills your
shell.

Commit on your branch ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
