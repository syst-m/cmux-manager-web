# WP63 — a parseable kubeconfig that is not a kubeconfig silently becomes the **in-cluster** config (F23)

**Owner:** deep-coder · **Wave:** 22 · **Base:** `main` @ `35d5b7f`

## What this is

`docs/FOLLOW-UPS.md` F23, opened by WP59 and numbered by WP61 in wave 21. Read F21 and F23 together —
F21 is closed with a corrected description, and F23 is the half of it that is still real.

The three-branch config build in `internal/kube/client.go`:

| Branch | Line | Where the host comes from |
|---|---|---|
| `case c.Kubeconfig != "":` | `:107` | `clientcmd.BuildConfigFromFlags("", c.Kubeconfig)` → `cfg.Host` |
| `case c.API != "":` | `:126` | the API URL that selected the branch |
| in-cluster | `:153` | `rest.InClusterConfig()` |

WP59 added a guard to the first branch (`:121` `if cfg.Host == ""`) and then **proved it
unreachable**: `BuildConfigFromFlags` cannot return a hostless `rest.Config` with `err == nil`. In
client-go v0.37.1 `merged_client_builder.go:96-127` returns `nil, err` on any non-empty error, falls
through to the in-cluster config when a pod environment exists, and its terminal statement is
`return mergedConfig, err` — which always carries the empty-config error. WP59 enumerated 144 inputs
across three environments and found zero hostless results, and both of its mutations were
grep-confirmed and *passed*, which is the honest answer for a guard that cannot fire.

**F23 is the half that is real.** In a pod, a `kube.kubeconfig` naming a file that parses as YAML but
is not a kubeconfig does not error and does not yield a config pointing nowhere — clientcmd's
`if config.icc.Possible() { return config.icc.ClientConfig() }` path **substitutes the pod's own
cluster**. The bad file is never named anywhere, and the process comes up talking to a cluster the
operator never configured. WP59's guard cannot catch it, because a substituted in-cluster config has
a perfectly good host.

## The decision this package is not free to re-open

**Validate the file *is* a kubeconfig before calling `BuildConfigFromFlags`, so the substitution
cannot happen silently.** Concretely: in the `c.Kubeconfig != ""` branch, call `clientcmd.LoadFromFile(c.Kubeconfig)`
first and reject it when it yields no clusters (`len(cfg.Clusters) == 0`) or names no current context
it can resolve — then proceed to `BuildConfigFromFlags` as now. Reasoning:

- The substitution happens *inside* `BuildConfigFromFlags`, so no post-hoc check on its return value
  can see it — which is exactly what WP59 proved about `cfg.Host == ""`. The only place to catch it is
  **before** the call, on the file itself.
- `LoadFromFile` is the loader `BuildConfigFromFlags` itself uses, so this is not a second, divergent
  parser — it is the same parse, done where the result is still inspectable.
- The error must name the file and never echo its contents. Rule 6: a kubeconfig carries credentials.
  WP59's existing guard follows this shape (`"kube: kubeconfig %s: no cluster for the current
  context"`) — match it.

**The thing to verify rather than assume:** does `LoadFromFile` succeed on the documents WP59 tested
(a `ConfigMap`, a plain mapping, a kubeconfig-shaped file with a cluster but no server)? If
`LoadFromFile` *errors* on the first two, then `BuildConfigFromFlags` errors too and there is nothing
to fix there — the only real case is the third shape. **Enumerate this before writing the fix and
report which of the three shapes the new check actually catches.** A check that only fires on one
input out of three is still worth having, but the report has to say so rather than implying coverage
it does not have.

If you conclude the fix belongs somewhere other than here — that the right move is to delete WP59's
unreachable guard and replace it with this one — **say so in the report**. Do not delete a guard an
adjacent wave added without arguing for it.

## The trap

**The test environment decides whether the bug reproduces.** WP59's test clears
`KUBERNETES_SERVICE_HOST` and `KUBERNETES_SERVICE_PORT` — because this worktree's host is itself a
pod, and leaving them set makes the in-cluster branch possible. That is precisely the condition F23
needs. So:

- A test that clears those variables proves the *error* path and proves **nothing** about the
  substitution — with in-cluster impossible, `BuildConfigFromFlags` returns the error and the branch
  already failed before WP59's guard existed.
- **The test that matters sets `KUBERNETES_SERVICE_HOST`/`PORT` to a fake value** and asserts that a
  bogus kubeconfig still produces an error naming the file, instead of a config whose host is the
  fake in-cluster host. That is the regression test for F23 and it is the one that would have failed
  before this fix.

Restore the real environment afterwards — a test that mutates process env must clean up in
`t.Cleanup`, not at the end of the body, or a failure mid-test leaks the env into every later test in
the package.

## You own

- `internal/kube/client.go`
- `internal/kube/client_test.go`
- `docs/FOLLOW-UPS.md` — co-owner this wave, see the numbering allocation below

## You do not touch

- **`internal/kube/informers.go`, `cache.go`, `named.go`, `remotecommand`** and their tests — the
  package is bigger than the config builder and this is a config-builder change.
- **`cmd/cmxweb/config.go`** — WP64 owns it this wave. If the fix belongs there, say so and leave it.
- **`deploy/**`, `docs/api.md`, `api/openapi.yaml`, `web/**`, `e2e/**`, `Makefile`** — nothing here
  needs them.

## Finding-number allocation (pre-allocated)

**You may create F28, F29, F30.** WP62 owns F25–F27 and WP64 owns F24 plus F31+. Wave 21's numbering
collision (WP59 proposed a number that was taken and the finding became F23 instead of F22) is the
reason this exists. Use only your range; if you find something outside it, report it and let the
merge assign it.

**Register co-ownership rule:** WP62 owns `docs/FOLLOW-UPS.md` this wave. You and WP64 send it
content rather than editing it — put your F23-closure wording and any new F28–F30 entries **in your
report**, formatted to match the existing entries, and the merge applies them. If you and WP62 both
edit the file, one of you loses the merge and the work is redone.

## Rules that bind this package

- **Go-only.** `go test ./internal/kube/... -count=1` and `go test ./... -count=1`, both with real
  exit codes. **No `make e2e`, no `make dist-check`, no `npm ci`, no `make web`** — and no
  `make e2e` means no port to allocate.
- **`make lint` green**, with its real exit code (golangci-lint v2.16.0, `check-openapi.py`,
  `gen-licenses.py --check`).
- **Mutation-test your own fix and confirm each mutation applied** (grep afterwards) before believing
  the result. At minimum: revert the new `LoadFromFile` precondition while keeping WP59's
  `cfg.Host == ""` guard, and confirm the new in-cluster-substitution test fails naming the
  substituted host. Then a second mutation — make the precondition permissive (`if false`) rather
  than deleting it, which catches a test that only passes because of something else in the branch.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `35d5b7f`, and this session's track record is that checked claims still go wrong about one
  time in five.

## Definition of done

The `c.Kubeconfig != ""` branch validates the file before `BuildConfigFromFlags` and rejects a
parseable non-kubeconfig naming the path without echoing contents; a test sets a fake
`KUBERNETES_SERVICE_HOST`/`PORT` and proves the in-cluster substitution is now caught (and was
observed failing before the fix); the report enumerates which of the three document shapes the check
actually catches and says so plainly; the disposition of WP59's unreachable `cfg.Host == ""` guard is
stated and argued; two mutations confirmed applied and confirmed failing;
`go test ./internal/kube/...`, `go test ./...` and `make lint` report real exit codes; F23 closure
wording is in the report for the register owner to apply; nothing outside the owned files changed.
