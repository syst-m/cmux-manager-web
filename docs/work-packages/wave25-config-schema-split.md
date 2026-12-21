# WP73 — F31: splitting `prometheus.cache` into `cache_instant` / `cache_range` is the published-contract change wave 22 deferred

**Owner:** deep-coder · **Wave:** 25 · **Base:** `main` @ `94dd8ec`
**Register:** closes **F31**. You may also create **F54** for anything you find.

## What this is

The register's own words set the scope and the warning:

> **Status: Open**, as a named follow-up. A config-schema change is larger than a drift package: the
> schema is the published contract and every deploy carries the old key, so it wants its own wave.

The history in one paragraph. **F1** was a defect: `cmd/cmxweb/config.go` hand-built the collector
config and wrote the one published `prometheus.cache` value to `InstantTTL` only, so the operator's
number never reached the range queries. **WP64** fixed it with *option (c) of the wave-22 package* —
route the one key through `collector.SetCacheTTL` (`internal/collector/prometheus.go:133`), the
documented seam for "config supplies one value for both" — and recorded the *schema split* as the
deferral that became F31. **WP73 is that split.**

What the split buys, in the register's framing: *"the shape that lets a deploy state data-flow.md §5's
two TTLs as two numbers instead of trading one away."* `docs/data-flow.md:270` gives instant metrics a
15 s cache and `:255` describes the response cache at TTL 15 s; `internal/collector`'s defaults are a
**15 s / 60 s pair** (instant / range — `cmd/cmxweb/config.go:411-413` names the pair). One published
key forces an operator to pick one number for both lifetimes, and any value that is right for one is
wrong for the other.

## The five sites the split touches, and the sixth nobody lists

| Site | Current | After |
|---|---|---|
| `cmd/cmxweb/config.go:118-121` | `prometheusConfig{BaseURL, Timeout, Cache}` | `Cache` becomes `CacheInstant` + `CacheRange` (see the compat decision) |
| `cmd/cmxweb/config.go:418-429` | `parseDuration(c.Prometheus.Cache, 0)` then `cfg.SetCacheTTL(cache)` | two parses; the two fields set directly |
| `deploy/templates/10-config.yaml.tmpl:80` | `cache:    30s` | the new key form |
| `deploy/plain-yaml/10-config.yaml:80` | `cache:    30s` | the rendered form of the above |
| `docs/deployment.md` | embeds `10-config.yaml` as a true copy | must match the new render byte for byte |
| **`cmd/cmxweb/config_test.go:235`** | `TestPrometheusCacheSetsBothTTLs` — WP64's F1 test, asserting one key lands in both fields | the test that *most* constrains you, and the one to change deliberately |

That sixth row is the one a brief that lists five sites misses. `TestPrometheusCacheSetsBothTTLs`
exists to pin F1's fix — *one key, both TTLs*. The split's whole point is that they are no longer one
value, so the test's premise ends. Do not delete it to make the build green: it is the only thing
proving F1 stayed fixed. Keep the case that still applies under whatever compat rule you choose, and
say in the report which of its rows survive and which become obsolete and why.

`internal/collector/prometheus.go:133`'s `SetCacheTTL` is the seam WP64 created and `config.go:115`
still names in prose (*"the seam prometheus.go:49 names for exactly this shape"*). Decide whether it
survives as the single-value entry point (with the two new keys setting the fields directly beside it)
or whether the config stops calling it — and update the prose that names it, which is the part a
mechanical rename leaves behind.

## The compat decision, which is the actual work

Every deploy in the field carries `cache: 30s`. The schema is the published contract, so choose and
argue between:

1. **Hard cut.** `cache` removed; `cache_instant` and `cache_range` required. Cleanest contract, and
   it breaks every existing config — including `deploy/plain-yaml/10-config.yaml`, which the repo
   itself ships.
2. **Additive with fallback.** Keep `cache`; the two new keys override it when present; `cache` alone
   still sets both, exactly as today. Backwards-compatible, and it keeps `TestPrometheusCacheSetsBothTTLs`
   meaningful. Costs a documented precedence rule and the ambiguity of two ways to say one thing.
3. **Additive with deprecation.** Option 2 plus a logged deprecation warning when `cache` is used, so
   the old key has a documented end-of-life rather than quietly persisting forever.

The brief recommends **3** and asks you to argue it rather than inherit it: it is the only option that
is simultaneously backwards-compatible and *self-eliminating*, and a published contract that gains a
second permanent spelling of a value is a contract with a permanent ambiguity in it. If you choose
otherwise, say what the warning costs that you are avoiding.

Whatever you choose, the rule must be **stated in the config's own docblock and in
`docs/deployment.md`**, not only in the code path — a precedence rule an operator can only discover by
reading Go is a rule the deployment doc does not actually document.

## You own

- `cmd/cmxweb/config.go`, `cmd/cmxweb/config_test.go` — the struct, the parse, and WP64's F1 test
- `internal/collector/prometheus.go` — `SetCacheTTL` and the two TTL fields, nothing else in it
- `deploy/templates/10-config.yaml.tmpl`, `deploy/plain-yaml/10-config.yaml` — the key and its render
- `docs/deployment.md` — the embedded copy, and the prose that documents the key
- `docs/data-flow.md` — §5's TTL table, if the split changes what it can now express
- **`docs/FOLLOW-UPS.md` is the orchestrator's this wave.** Put your F31 closure wording in your
  report; the orchestrator applies it at merge.

## You do not touch

- **`api/openapi.yaml`, `docs/api.md`** — WP71 owns `docs/api.md` this wave. The config schema is not
  part of the wire contract, so this should not cost you anything; if you think it is, report it.
- **`internal/api/**`, `internal/auth/**`, `web/**`, `e2e/**`, `Makefile`** — other packages' or not
  yours. `Makefile:64`'s `RELEASE_VERSION` and `:78`'s digest are not yours to bump.
- **`deploy/kustomize/**`** — read it if it renders from the templates; edit only if the render
  genuinely requires it, and say so.

## Rules that bind this package

- **`make render-check`, real exit code.** This is the load-bearing one for you: it renders
  `deploy/templates/` and compares against the committed `deploy/plain-yaml/`. A template edited
  without re-rendering the plain-yaml tree fails it, and the fix is to commit the render, not to
  adjust the check.
- **`make -s lint`, real exit code.** Its `doc-copies-check` grades every embedded block of
  `docs/deployment.md` against the rendered manifests as a **true copy**. So the doc, the template and
  the plain-yaml must agree byte for byte — the same chain WP68 built and WP69 extended with the
  `expect=` marker syntax. If you add a snippet rather than a copy, it needs a marker and an
  expectation, not a paraphrase.
- **The Go gate**: `go build ./...`, `go vet ./...`, `go test ./... -count=1` at real exit 0.
- **`make e2e`, allocated `E2E_PORT=8190`** (which also claims 8191 — `Makefile:311` derives the
  off-profile server's port as `E2E_PORT + 1`). Probe both with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free (exit 7).
  **Baseline is 53 tests across 15 legs.** Run it **twice** and report both counts. The suite builds
  and starts its own binary, so a config the binary rejects fails the whole run — which is the point:
  an e2e green is evidence the shipped config still loads.
- **No `make web`, no `make dist-check`, no `npm ci`.** Nothing here changes the bundle.
- **Mutation-test your own work, and make your mutation different from WP64's.** WP64's mutation was
  of the hand-built literal it replaced. Yours is the precedence rule. The load-bearing property is
  *the two fields get two different values*: mutate the parse so both new keys are read but the range
  value is written into the instant field (the exact shape F1 had), and confirm the test dies naming
  the two values. Second mutation, for the compat half: with a config carrying only the old `cache`
  key, break the fallback so the value is dropped rather than applied, and confirm the surviving F1
  test dies. **Grep to confirm each mutation applied before you read the result.**
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `94dd8ec` by the orchestrator — including the sixth row, which the register's own five-site
  list omits. If `config.go:418` does not parse against `0`, or `prometheus.go:133` is not
  `SetCacheTTL`, or the template's key is not at `:80`, that is the thing to report.

## Definition of done

`cmd/cmxweb/config.go` carries the split with the compat rule implemented *and* documented in its
docblock; `internal/collector/prometheus.go`'s `SetCacheTTL` is either kept as the single-value entry
point or retired, with the prose that names it at `config.go:115` updated to match; the template, the
rendered plain-yaml and `docs/deployment.md` all carry the new key form and pass `make render-check`
and `doc-copies-check`; `TestPrometheusCacheSetsBothTTLs` is revised rather than deleted, with the
report naming which rows survive and why; `go build`, `go vet`, `go test ./... -count=1`,
`make -s lint`, `make render-check` at real exit 0; `make e2e E2E_PORT=8190` green twice with counts
against the 53 baseline; two mutations each grep-confirmed applied and each failing with a message
naming the defect; F31 closure wording in the report including the rejected compat options.
