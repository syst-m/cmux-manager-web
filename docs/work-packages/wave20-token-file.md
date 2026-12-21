# WP57 — `internal/kube` reads the service-account token once at startup, so the live pod 401s an hour after every start

**Owner:** deep-coder · **Wave:** 20 · **Base:** `main` @ `2e9a45e`

## What this is

A production defect on the deployment the user is dogfooding at `https://10.10.111.144/`, found by
a root-cause pass over `internal/kube` and verified line-by-line before this package was cut.

`internal/kube/client.go:113-121` builds the in-cluster REST config like this:

```go
case c.API != "":
    cfg := &rest.Config{Host: c.API, QPS: defaultQPS, Burst: defaultBurst}
    if c.TokenFile != "" {
        tok, err := os.ReadFile(c.TokenFile)   // read ONCE, at New()
        if err != nil {
            return nil, fmt.Errorf("kube: token file %s: %w", c.TokenFile, err)
        }
        cfg.BearerToken = string(tok)          // static string; BearerTokenFile never set
    }
```

`rest.Config` offers both a `BearerToken` string and a `BearerTokenFile`. Setting only the string
freezes the credential at the moment `New()` ran. `deploy/templates/30-deployment.yaml.tmpl:148-150`
mounts the service-account token as a **projected** volume with `expirationSeconds: 3600`, so the
kubelet rotates the file every hour — and the running process keeps presenting the value it read at
startup. One hour after every pod start, every Kubernetes API call the app makes is
`Unauthorized`.

Three things make this the diagnosis rather than a guess, and the package should re-derive all three
rather than take them on faith:

1. **RBAC would have said 403, not 401.** The live Role in `deploy/plain-yaml/00-rbac.yaml` covers
   every resource the failing calls name. A permission gap returns `403 Forbidden`; an expired
   credential returns `401 Unauthorized`. The log line says `Unauthorized`, so the credential is the
   suspect, not the policy.
2. **The onset time matches the token lifetime and nothing else.** The pod's `status.startTime` is
   `2026-12-20T15:30:12Z` and the first 401 is at `16:31:16` — 61m04s. That is `expirationSeconds:
   3600` plus a minute of skew. Neither an audience mismatch nor a Role change predicts a delay
   measured in exactly one token lifetime.
3. **Nothing in the tree re-reads the file.** `grep -rn 'BearerToken' --include='*.go'` outside
   tests hits `internal/kube/client.go:120` and nothing else that could refresh it. A config with
   `BearerToken` set and `BearerTokenFile` empty has no rotation path.

The consequence is the part worth stating in the commit message: **`/readyz` keeps answering 200 and
the pod stays `1/1 Running`** while the dashboards serve a frozen snapshot and the entire write path
(`pods/exec`, `GetSecret`, StatefulSet patches) is dead. A health probe that does not consult the
kube client cannot see this, so the failure is invisible until someone opens the UI.

`git blame -L 113,121 internal/kube/client.go` traces the line to `74ba483` (the WP6 skeleton). It
was untouched by WP25's audience fix and WP32's RBAC fix — which is why two previous auth waves
closed their own tickets and left this one open underneath them. It is a different class of failure
wearing the same log line, and no wave ever tested the axis that actually changes: **the clock**.

## The fix, and the test that has to move with it

```go
if c.TokenFile != "" {
    tok, err := os.ReadFile(c.TokenFile) // keep: fail fast at New(), and the first value
    if err != nil {
        return nil, fmt.Errorf("kube: token file %s: %w", c.TokenFile, err)
    }
    cfg.BearerToken = strings.TrimSpace(string(tok))
    cfg.BearerTokenFile = c.TokenFile // the kubelet rotates this file; the transport must follow
}
```

Keep the eager `ReadFile`. It is what makes a missing token file a startup error rather than a
request-time one, and dropping it in favour of `BearerTokenFile` alone would trade a loud failure at
boot for a quiet one at first request. Setting **both** fields is the point: the string is the value
used now, the file is what the transport re-reads after rotation.

`internal/kube/client_test.go:142-145` currently **forbids** the fix:

```go
// The file holds a trailing newline; the bearer token is the file's contents as sent.
if cfg.BearerToken != "  sa-token\n" {
    t.Errorf("bearer token = %q, want the token file's contents verbatim", cfg.BearerToken)
}
```

That assertion pins the untrimmed `"  sa-token\n"` — leading spaces and trailing newline — as the
correct wire value. `strings.TrimSpace` makes it fail, so the assertion changes in the same commit as
the fix, and the comment above it has to change too: it is the record of the old contract. Say in the
report that you changed a pre-existing assertion and why; do not weaken it silently.

Add `TestRESTConfigFollowsTheTokenFile` — a test that would have failed before this commit. It cannot
observe the clock, so it grades the field that carries the rotation contract: with a token file
configured, `cfg.BearerTokenFile` must equal that path. Assert both fields together, the way the fix
sets them.

## `docs/deployment.md` — the doc copy that drifted from the template

Two separate problems in one file, and the package owns the whole file so both can be settled:

1. **`docs/deployment.md:713-721`** embeds a copy of the pod manifest that still carries
   `audience: api` at `:720` — not `:719`, which is the `expirationSeconds: 3600` line above it; the
   package's first cut had the off-by-one and WP57 caught it. The template dropped it —
   `deploy/templates/30-deployment.yaml.tmpl:59-61`
   says so in its own comment: *"§1.4's `audience: api` is the one part of that sentence WP25 had to
   drop."* Reconcile the embedded copy with the current template output.
2. **The structural reason it drifted.** `make render-check` re-renders `deploy/plain-yaml` from
   `deploy/templates` and fails on a diff, so the *manifests* cannot drift silently — but
   `docs/deployment.md`'s inline copies are in no gate at all. Assess whether the doc copies can be
   generated or checked, and say in the report whether that is worth a package of its own. Do not
   build a new check inside this package without saying why the fix above was not enough.

## You own

- `internal/kube/client.go`
- `internal/kube/client_test.go`
- `docs/deployment.md`

## You do not touch

- **`internal/kube/`'s other files** — `cache.go`, `informers.go`, `write.go` and their tests. The
  defect is in `client.go` alone; a fix that spreads is a review you cannot scope.
- **`internal/auth/**`** — WP58 owns `auth.go` and `mode.go` this wave.
- **`e2e/**` and `web/**`** — nothing here changes the SPA or a journey. If you think an e2e change is
  implied, report it rather than making it.
- **`deploy/templates/**` and `deploy/plain-yaml/**`** — read-only. The template is correct; the doc
  copy is wrong. `make render-check` is the template's gate and it is green.

## Rules that bind this package

- **`go test ./internal/kube/... -count=1` and `make lint` green**, both with real exit codes. Then
  `go test ./... -count=1` and `make e2e` on the merged shape — `make e2e` needs a free port **pair**
  (since WP50 the off-profile server takes `E2E_PORT + 1`, `Makefile:311`). **You are allocated
  `E2E_PORT=8160`**, which also claims 8161. Probe with
  `curl -s -o /dev/null --max-time 1 http://127.0.0.1:<port>/`; a non-zero exit means free.
  `ss`/`lsof`/`fuser` do not exist on this box and `pgrep -f` self-matches the invoking shell.
- **No `npm ci`, no `make web`, no `make dist-check`.** Nothing here touches `web/`, and `npm ci` in a
  worktree has previously wiped the main checkout's `node_modules` through the tracked symlink.
- **Mutation-test your own fix, and confirm the mutation applied before believing the result.** At
  minimum: revert `BearerTokenFile` while keeping the trim, and revert the trim while keeping
  `BearerTokenFile`. Each must fail a named test. Grep for the mutated line afterwards — a patch that
  silently fails to match leaves the code untouched and the suite green.
- **If a premise here is wrong, say so rather than implementing it.** Every location above was opened
  against `2e9a45e`; this session's track record is that checked claims still go wrong about one time
  in five.

## Definition of done

`client.go` sets both `BearerToken` (trimmed) and `BearerTokenFile`; `client_test.go:143`'s
assertion and its comment are updated in the same commit with the reason stated;
`TestRESTConfigFollowsTheTokenFile` exists and fails without the fix; two mutations of the fix are
confirmed failing and confirmed applied; `docs/deployment.md:720`'s stale `audience: api` is
reconciled and the render-check gap is assessed in prose; `go test ./internal/kube/...`,
`go test ./...`, `make lint` and `make e2e` all report real exit codes; nothing outside the three
owned files changed.
