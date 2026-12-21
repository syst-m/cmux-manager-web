# WP59 — a well-formed YAML document that is not a kubeconfig builds a client pointing nowhere (F21)

**Owner:** deep-coder · **Wave:** 21 · **Base:** `main` @ `13c99a9`

## What this is

`docs/FOLLOW-UPS.md` F21, open since the register was written and never re-checked by the wave that
inherited it. Verified against `13c99a9` before this package was cut.

`internal/kube/client.go:106-112` is the kubeconfig branch of `RESTConfig()`:

```go
case c.Kubeconfig != "":
    cfg, err := clientcmd.BuildConfigFromFlags("", c.Kubeconfig)
    if err != nil {
        return nil, fmt.Errorf("kube: kubeconfig %s: %w", c.KubeConfig, err)
    }
    cfg.QPS, cfg.Burst = defaultQPS, defaultBurst
    return cfg, nil
```

`BuildConfigFromFlags` errors on a file it cannot *parse*. It does not error on a file that parses
as YAML but is not a kubeconfig — `apiVersion: v1` + `kind: ConfigMap` is a well-formed document,
clientcmd finds no clusters, no contexts and no authinfos, and hands back a `*rest.Config` whose
`Host` is the empty string. `RESTConfig()` returns it with `err == nil`, so `kube.kubeconfig:
/etc/not-a-kubeconfig.yaml` produces a client that points at nothing and a process that started
happily.

The sibling branches do not have this hole, and that asymmetry is the argument for fixing it here
rather than in `Normalize()`. The `c.API != ""` branch below it cannot produce an empty host — the
host is the value that selected the branch. The in-cluster `default:` branch sets
`https://kubernetes.default:443`. Only the kubeconfig branch can return a config with no address,
because only it derives the address from a file whose contents it does not inspect.

## The fix

Reject the empty result rather than the unparseable one. After `BuildConfigFromFlags` succeeds:

```go
if cfg.Host == "" {
    return nil, fmt.Errorf("kube: kubeconfig %s: no cluster for the current context", c.Kubeconfig)
}
```

**Verify the premise before implementing it.** The fix rests on one claim: that a `rest.Config` with
an empty `Host` is never legitimate on this path. Check it against the library and the two sibling
branches, and if you find a case where an empty host is correct — an override, a test double, a
`Normalize()` product — **say so in the report rather than implementing a check that rejects a
working config.** A guard that rejects a valid configuration is worse than the hole it closes.

Note also that the error must not echo the file's contents. Rule 6 — a kubeconfig carries
credentials, and the file path is already in the message.

## The test that proves it

`internal/kube/client_test.go:194`'s existing test covers the *unparseable* file. Add a case beside
it for the well-formed-but-not-a-kubeconfig file: write a temp file containing a valid YAML document
that is not a kubeconfig, point `Config.Kubeconfig` at it, and assert `RESTConfig()` returns an
error naming the file. This test must fail before the fix and pass after it — say which you observed.

Do not weaken the existing unparseable-file assertion. If adding the new case forces a change to it,
that is a finding about the test and the report has to name it.

## You own

- `internal/kube/client.go`
- `internal/kube/client_test.go`

## You do not touch

- **`internal/kube/`'s other files** — `cache.go`, `informers.go`, `write.go` and their tests.
- **`internal/auth/**`** — WP60 owns `oidc.go` and WP61 owns `routes.go` + `session.go` this wave.
- **`docs/**`** — WP61 owns `docs/FOLLOW-UPS.md` this wave. Report the F21 closure wording you want
  and let WP61's merge carry it; do not edit the register from a package that does not own it.
- **`e2e/**`, `web/**`, `api/**`, `deploy/**`, `Makefile`** — nothing here needs them.

## Rules that bind this package

- **`go test ./internal/kube/... -count=1` and `go test ./... -count=1` green**, both with real exit
  codes. **No `make e2e`, no `make dist-check`, no `npm ci`, no `make web`** — this is a Go-only
  change and `npm ci` in a worktree has previously wiped the main checkout's `node_modules` through
  the tracked symlink. Say so rather than rebuilding defensively.
- **`make lint` green**, with its real exit code. It runs golangci-lint v2.16.0,
  `scripts/check-openapi.py` and `scripts/gen-licenses.py --check`; a Go-only change can still fail
  it (formatting, vet), so run it.
- **Mutation-test your own fix and confirm the mutation applied** (grep afterwards) before believing
  the result. At minimum: delete the new `cfg.Host == ""` guard and confirm the new test fails
  naming the file; then soften it (`if false && cfg.Host == ""`) rather than deleting it, which is a
  different mutation and catches a different mistake.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was
  opened against `13c99a9`.

## Definition of done

`RESTConfig()`'s kubeconfig branch rejects an empty `Host` with an error naming the file and not its
contents; a new test covers the well-formed-but-not-a-kubeconfig case and was observed failing
before the fix; the existing unparseable-file assertion is unchanged or its change is explained; two
mutations confirmed applied and confirmed failing; `go test ./internal/kube/...`, `go test ./...` and
`make lint` report real exit codes; nothing outside the two owned files changed.
