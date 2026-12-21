# WP64 — three value disagreements between the docs, the templates and the code (F1, F2, F8), plus the comment drift between `docs/deployment.md` and its own templates

**Owner:** deep-coder · **Wave:** 22 · **Base:** `main` @ `35d5b7f`

## What this is

Four separate drift defects, all of the same class — a value or a name that exists in more than one
place and the places disagree. They are packaged together because they are one *kind* of work and
touch one disjoint set of files; each still needs its own decision.

### F1 — `prometheus.cache` is one key in the file and two TTLs in the code

Verified at `35d5b7f`:

- `deploy/templates/10-config.yaml.tmpl:80` and `deploy/plain-yaml/10-config.yaml:80` both ship
  `cache: 30s`, and that is the only cache key in the block.
- `cmd/cmxweb/config.go:119` declares `Cache string \`yaml:"cache"\`` — one field.
- `cmd/cmxweb/config.go:409-421` parses it and builds `collector.Config{InstantTTL: cache, …,
  RangeTTL: base.RangeTTL}`. **The parsed value goes to `InstantTTL` only; `RangeTTL` takes the
  collector default.** The comment at `:419-420` says so out loud.
- `internal/collector/prometheus.go:52-53` — `DefaultInstantTTL = 15 * time.Second`,
  `DefaultRangeTTL = 60 * time.Second`, and `:49` documents **`SetCacheTTL` as "the seam main.go uses
  when config supplies one value for both."**

So there is an existing, documented seam whose whole purpose is "config supplied one value for both",
and `config.go` does not use it. A value written for the instant form never reaches the range form.

**This one is a judgement, not a typo, and the package owns it.** The three options:

| | Fix | Cost |
|---|---|---|
| **(a)** | `RangeTTL: cache` — the single published key sets both TTLs. | One line. Makes the config self-consistent, but a range query then gets 30 s where data-flow.md §5 specifies 60 s. |
| **(b)** | Split the schema: `cache_instant` / `cache_range` in the struct, the template, the plain-yaml render and `docs/deployment.md`. | A config-schema change — the schema is the published contract, and every deploy carries the old key. |
| **(c)** | Route through the existing `collector.SetCacheTTL` (`prometheus.go:49`) instead of hand-building the literal. | Uses the seam the code already documents for exactly this case; same behavioural outcome as (a). |

**Recommendation: (c), falling back to (a) if `SetCacheTTL`'s signature does not fit the call site.**
It is the option the codebase already chose and documented — `prometheus.go:49` names that function as
the answer to "config supplies one value for both", and `config.go` not calling it is the defect.
Option (b) is the *correct long-term* shape and it is a larger change than a drift package; if you
think (b) is the right call now, **say so and argue it** — do not implement the opposite silently.
Whichever you pick, record the schema split as a new finding if you did not do it.

### F2 — `kube.resync` is 30 s in the manifest and 10 m in the doc

- `deploy/templates/10-config.yaml.tmpl:39` and `deploy/plain-yaml/10-config.yaml:39`: `resync: 30s`.
- `docs/deployment.md:554`: `resync: 30s`.
- `internal/kube/client.go:56` `DefaultResync = 10 * time.Minute`, with a comment naming the
  disagreement: *"deploy/plain-yaml/10-config.yaml ships `kube.resync: 30s`, a 20× more frequent
  re-list than the doc specifies."*
- data-flow.md §2 specifies ten minutes and gives the reason: *"re-delivers known state so a missed
  watch event can't strand the cache forever."*

**Fix: the manifest and the doc copy take `10m`.** The doc states a rationale for the value; the
manifest ships a different one with no recorded reason anywhere. The constant at `client.go:56` is
already right.

**The one line you may not edit:** the comment at `internal/kube/client.go:56` is WP63's file this
wave. Put your replacement wording in your report — the merge applies it. Do not edit the file.

### F8 — the local-credentials Secret has two names

- `docs/api.md:247` reads `cmux-manager-web-credentials` **(`assumed` name)**.
- `deploy/plain-yaml/10-config.yaml:145`, `deploy/templates/10-config.yaml.tmpl:136`,
  `deploy/plain-yaml/30-deployment.yaml:129`, `deploy/plain-yaml/00-rbac.yaml:123`,
  `deploy/plain-yaml/40-monitoring.yaml:28`, `docs/deployment.md:585,594,707` all say
  **`cmux-manager-web-auth`**.
- `internal/auth/local.go:23` records the resolution already: *"api.md §2.3 calls it
  `cmux-manager-web-credentials` and marks the name assumed; the manifest is the deployed artefact, so
  its name is the default."*

**Fix: `docs/api.md:247` becomes `cmux-manager-web-auth` and the `(assumed)` marker comes off** — the
name is no longer assumed, it is the shipped one. Check whether any other doc or test string still
carries `cmux-manager-web-credentials` and report the full list before changing any of it.

### The comment drift — `docs/deployment.md` documents comments its own templates do not have

Verified at `35d5b7f`:

| Comment | In the doc | In the template |
|---|---|---|
| ``# `__IMAGE__` is the whole image ref (registry/repo@digest) — the contract`` | `docs/deployment.md:647` | **absent** — `deploy/templates/30-deployment.yaml.tmpl:72` is a bare `image: __IMAGE__` |
| `# down while the app is healthy (the CmuxManagerScrapeDown cause).` | `docs/deployment.md:654` | **absent** from `30-deployment.yaml.tmpl`; `CmuxManagerScrapeDown` itself lives in `deploy/templates/40-monitoring.yaml.tmpl:73,81,117` |

So the doc's embedded copy of the Deployment manifest carries two explanatory comments the template
does not. Either the doc is documenting a template it drifted from, or the template lost comments the
doc kept. **Decide which, per comment, and say how you decided** — the `__IMAGE__` one is checkable
against `scripts/render-manifests.py` (which the doc cites at §6.4/§11.1 as defining the five
placeholders) and the `CmuxManagerScrapeDown` one against `40-monitoring.yaml.tmpl:73`.

**Deliberately not in this package: the doc-copy gate.** There is currently no check that
`docs/deployment.md`'s embedded manifests match the rendered templates — `scripts/render-manifests.py`
covers templates→`plain-yaml`, and nothing covers templates→doc. A gate is worth having, but a gate
added *before* the bytes agree will just codify whatever drift is present at the moment it lands. It
goes to the next wave, once this package's fixes are merged and the two sides genuinely match.

## You own

- `deploy/templates/**` and `deploy/plain-yaml/**` — the F2 value, and the F1 key if you choose (b)
- `docs/deployment.md` — the F2 doc copy, and the two drifted comments
- `docs/api.md` — the F8 name correction
- `cmd/cmxweb/config.go`, `cmd/cmxweb/config_test.go` — the F1 fix
- `docs/FOLLOW-UPS.md` — co-owner, see the numbering allocation below

## You do not touch

- **`internal/kube/client.go`** — WP63 owns it. The `:56` comment is F2's and you must report your
  replacement wording rather than editing it.
- **`internal/auth/local.go`** — WP61's, merged. Its `:23` comment already describes the F8
  resolution correctly; it needs no change.
- **`api/openapi.yaml`, `Makefile`, `scripts/**`, `web/**`, `e2e/**`, `internal/**`** (other than
  `cmd/cmxweb`) — nothing here needs them.
- **`deploy/templates/30-deployment.yaml.tmpl`'s `image:` line and the release pins** — those moved in
  `b31c134` and are not part of this drift.

## Finding-number allocation (pre-allocated)

**You close F1, F2 and F8, and you may create F31, F32, F33.** WP62 owns F25–F27, WP63 owns F28–F30.
Use only your range; anything outside it goes in the report for the merge to assign.

**Register co-ownership rule:** WP62 owns `docs/FOLLOW-UPS.md` this wave. Report your F1/F2/F8 closure
wording and any new entries in your report; the merge applies them. If two packages edit the register,
one loses the merge and redoes the work.

## Rules that bind this package

- **`make render-check` must pass with no overrides** — you are changing templates and their rendered
  output together, and this is the check that grades whether you got both. It grades `git status`, so
  commit the render and re-run to confirm exit 0.
- **`make lint` green**, real exit code (golangci-lint v2.16.0, `scripts/check-openapi.py`,
  `scripts/gen-licenses.py --check`).
- **`go test ./cmd/cmxweb/... -count=1` and `go test ./... -count=1`** green, real exit codes — for
  the F1 change.
- **No `make e2e`, no `make web`, no `make dist-check`, no `npm ci`** — nothing here touches `web/`,
  and `npm ci` in a worktree has previously wiped the main checkout's `node_modules` through the
  tracked symlink. No `make e2e` means no port to allocate.
- **Mutation-test the F1 fix and confirm the mutation applied** (grep afterwards). The mutation that
  matters: revert the RangeTTL assignment to `base.RangeTTL` and confirm a test fails naming the range
  TTL specifically — not just "a test failed". If no test can distinguish the two TTLs, say so: that
  is the finding, and it means F1 was untestable before this package too.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `35d5b7f`.

## Definition of done

F1 fixed at `cmd/cmxweb/config.go` with the chosen option named and argued (and the schema split
recorded as a finding if not done); F2's value corrected in the template, the render and the doc copy,
with the `client.go:56` replacement wording reported rather than applied; F8's name corrected in
`docs/api.md` with the `(assumed)` marker removed and the full list of remaining
`cmux-manager-web-credentials` occurrences reported; both drifted comments resolved with a stated
decision on which side was right per comment; `make render-check` and `make lint` at exit 0 with real
exit codes; `go test ./cmd/cmxweb/...` and `go test ./...` at exit 0; the F1 mutation confirmed applied
and confirmed failing; F1/F2/F8 closure wording in the report for the register owner.
