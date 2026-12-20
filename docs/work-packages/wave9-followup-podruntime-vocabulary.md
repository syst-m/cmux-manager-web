# WP26 — `internal/api/sessions.go`: WP21's `labelRuntime` allowlist is too narrow and breaks three of the four fixture machines

**Owner:** deep-coder (strong) · **Wave:** 9 (follow-on) · **Base:** `main` @ `6b7e1a0`

## What this is

WP21 replaced `podRuntime`'s substring test with a four-entry allowlist:

```go
var labelRuntime = map[string]string{
	"cmux-dev": "cmux",
	"orca-dev": "orca",
	"cmux":     "cmux",
	"orca":     "orca",
}
```

That fixed the bug it was written for — the manager's own pod was being classified as a cmux
session — but it replaced a test that was *too loose* with one that is *too tight*. Machine names
are not a closed set. `docs/deployment.md` §6.1 documents two session workloads (`cmux-dev`,
`orca-dev`); the actual fixture cluster has four more label values, and every one of them now
classifies as no runtime at all.

**This is measured, not argued.** `make e2e` on `6b7e1a0`, with every mutation reverted and no
server to reuse, is **32 passed / 6 failed**. WP23's branch reported 38 passed because it was
measured inside `wp23-e2e-second-stab`, whose `internal/api/sessions.go` predates WP21. The two
reports are not in conflict — they are two different trees, and the merge is the first time they
were ever in the same one.

## You own

- `internal/api/sessions.go`
- `internal/api/sessions_test.go`

## You do not touch

`internal/kube/**` (its `cache_test.go` documents the label contract and its own `podRuntime`
fixture set), `api/openapi.yaml`, `web/**` including `web/dist/**`, `e2e/**`, `Makefile`,
`docs/**`, `cmd/**`, `internal/{auth,metrics,collector,lease,store,logx}/**`, root files.

If the correct fix needs a change outside those two files, **say so in your report instead of
making it.** A fix that widens the vocabulary by editing the kube layer's selector is a different
contract change and needs its own package.

## The evidence, in order

1. **The four fixture pods and their labels** (`e2e/fixtures/kube.json`, unchanged since
   `140462a` — WP23 did not touch it):

   | pod | `app.kubernetes.io/name` | image | runtime pre-WP21 | runtime now |
   |---|---|---|---|---|
   | `cmux-dev-0` | `cmux-dev` | `…/cmux-dev:1.4.2` | cmux | **cmux** ✓ |
   | `cmux-web-1` | `cmux-web` | `…/cmux-web:0.9.7` | cmux | **""** ✗ |
   | `cmux-api-2` | `cmux-api` | `…/cmux-api:2.1.0` | cmux | **""** ✗ |
   | `orca-ml-0` | `orca-ml` | `…/orca-ml:0.3.1` | orca | **""** ✗ |

   Pre-WP21 the image was consulted first, and `cmux-api` HasPrefix-matches `"cmux"`, so all four
   classified correctly. The cost of that version was the manager's own pod: image base `cmuxweb`
   also HasPrefix-matches `"cmux"`, which is the bug WP21 fixed.

2. **The six failing e2e assertions**, all downstream of the same empty string:
   - `02-overview` fleet grid: `.rt` cell `Expected: "cmux" Received: ""` (first card, sorted, is
     `cmux-api-2`).
   - `03-machines` list view: every cell matches the fixture — same cell, same cause.
   - `04-machine-detail` × 3: `Expected: "cmux@10.42.7.24:2222" Received:
     "cmux-api-2.ssh.local:22 (in-cluster)"`, and for orca `Expected:
     "http://orca-ml-0.ade-sandbox.svc.cluster.local:6768" Received: "orca-ml-0.ssh.local:22
     (in-cluster)"`. The received values are the SPA's own fallback for a null `connect`.
   - `09-audit`: `Received: null`.

3. **Why one function causes all six.** `sessionSummary` sets `Runtime: podRuntime(pod)` and
   `Connect: podConnect(pod)`, and `podConnect` is a `switch podRuntime(pod)` with cases `"cmux"`
   and `"orca"` and **no default**. An empty runtime leaves both `SSH` and `WS` nil, so the detail
   page renders its fallback and the list renders an empty runtime cell.

## The contract to implement

The runtime is the **leading segment** of `app.kubernetes.io/name`, up to the first `-`, when that
segment is `cmux` or `orca` — with the manager's own name excluded by name, not by luck:

- `cmux-dev`, `cmux-web`, `cmux-api`, `cmux-anything` → `cmux`
- `orca-dev`, `orca-ml`, `orca-anything` → `orca`
- `cmux-manager-web` → `""` — this is the case WP21 was written for and it must keep returning
  `""`. It is the manager's documented name (`docs/deployment.md` §6.1) and its leading segment is
  `cmux`, so a pure prefix rule would regress it. Exclude it explicitly.
- a pod with no `app.kubernetes.io/name` label at all → fall back to the image base's leading
  segment, same rule. Keep WP21's existing image fallback behaviour for unlabelled pods.
- anything else → `""`.

Two things this must NOT do:

- **Do not reintroduce a substring test.** `strings.Contains(name, "cmux")` is what misclassified
  the manager in the first place, and `internal/kube/cache_test.go` keeps that trap on record.
- **Do not widen the fix into the kube layer.** `internal/kube`'s session selector is a separate
  contract with its own tests; this package changes only how `internal/api` reads the label.

## Tests

`internal/api/sessions_test.go` is yours and currently pins `podRuntime(manager) == ""` and
`podRuntime(cmux session) == "cmux"`. Extend it to pin the four fixture label values — the table
above is the spec, and the reason the bug survived is that the test suite only ever exercised
`cmux-dev`. A test set that covers two names out of an open-ended vocabulary is how this shipped.

Required of your report: the `make e2e` output on your branch showing **38 passed**, and the
`go test ./internal/api/... -count=1` output.

## Definition of done

```sh
cd <worktree>
go build ./... && go vet ./... && gofmt -s -l .
golangci-lint run ./internal/api/...      # run directly; `make lint-go` can exit 0 on failure
go test ./... -count=1
make e2e                                   # must be 38 passed, not 32
```

Committed on your branch ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

**You may refuse an instruction.** If the contract above is wrong — if the runtime vocabulary is
actually documented somewhere as a closed set that the fixture cluster violates — say so and cite
the document rather than implementing it.
