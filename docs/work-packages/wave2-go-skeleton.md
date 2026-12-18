# WP6 — go-skeleton: `cmd/cmxweb` and every `internal/` package

Wave 2. Single owner, on purpose: `cmd/cmxweb/main.go` imports every `internal/` package, so
splitting the tree across agents means two agents inventing two signatures for the same function —
the seam collision wave 1 was structured to avoid. Everything wave 1 produced is already merged;
read it, do not rewrite it.

## Goal

Make the repo a **compiling Go program that serves the embedded SPA** — the last piece of M2. M2 is
scaffold, not implementation: M3 ("read path end-to-end") is where handlers get real bodies. So the
test for this package is not "does it do something", it is **"does it build, vet, and run, with the
real signatures in place so M3 fills bodies instead of redesigning APIs."**

A stub that compiles and has the right signature is worth more here than a partial implementation
with the wrong one.

## You own

- `cmd/cmxweb/main.go`
- `internal/api/**` and `internal/api/dto/**`
- `internal/auth/**`, `internal/kube/**`, `internal/collector/**`, `internal/lease/**`,
  `internal/store/**`, `internal/logx/**`, `internal/metrics/**`, `internal/version/**`
- `go.mod` — add the `require` block. Wave 1's WP4 left it as `module` + `go` only, deliberately,
  so that exactly one agent per wave ever edits a dependency manifest. **List every dependency you
  add in your report.** If you need a dependency wave 1's CI doesn't yet have a cache entry for,
  that is fine; if you want to *change* a root file (Makefile, .golangci.yml), say so in
  FOLLOW-UPS instead of editing it — those belong to the scaffold-root package.
- `test/**` if you want an integration-test home (deployment.md §2 lists the directory).

## You do not touch

- `api/**` — WP4's, merged. Import it; do not edit `openapi.yaml`.
- `web/**` — WP5's, merged. Import it; do not edit `web/embed.go` or rebuild `dist/`.
- `deploy/**` — WP3's, merged.
- `docs/**` — read, don't edit. If a doc contradicts the merged code, **report it**: wave 1 found
  six such contradictions in `deployment.md` alone and each was a real defect, so a new
  doc-vs-code disagreement is evidence, not noise.
- Root files (`Dockerfile`, `Makefile`, `.golangci.yml`, `.github/**`, `scripts/**`) — scaffold-root's.

## The four contracts you must copy verbatim, not reinvent

Each of these was handed forward by a merged wave-1 package specifically so you would not have to
guess. Quote them as given; a local rename here is the thing M3 will have to undo.

1. **The OpenAPI bytes** — from `api/embed.go` (WP4):
   ```go
   //go:embed openapi.yaml
   var OpenAPIYAML []byte
   ```
   Import as `api.OpenAPIYAML`. Do not re-read the file at runtime and do not re-marshal it.
2. **The SPA assets** — from `web/embed.go` (WP5):
   ```go
   func Assets() (fs.FS, error)  // fs.Sub(dist, "dist") — index.html and assets/ at the top level
   func Index() (string, error)  // the built index.html source, for the /assets/* URL rewrite
   ```
   Import as `web.Assets()` / `web.Index()`. Two things the signature will bite you on: the
   `fs.FS` is rooted *inside* `dist/`, so the path to serve is `/index.html`, not
   `/dist/index.html`; and both return an `error` that a handler which discards it turns
   into a blank 200 rather than a failure.
3. **The ldflags** — from the `Makefile`'s `build` target (WP2):
   ```make
   MODULE := github.com/syst-m/cmux-manager-web
   LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) \
              -X $(MODULE)/internal/version.Commit=$(COMMIT)
   ```
   So `internal/version` declares exactly two package-level `string` variables, `Version`
   and `Commit`, at import path `github.com/syst-m/cmux-manager-web/internal/version`.
   Both must be `string` — an `-X` onto any other type is silently dropped — and neither may
   be assigned in code, or the initialiser overwrites the linker value and `make build`
   ships a binary that reports an empty version. `VERSION` there is
   `git describe --tags --always --dirty`, *not* the release version: the Makefile splits
   those two roles deliberately (see its `RELEASE_VERSION` block) — `make build` stamps the
   SHA into the binary, `make render` stamps the release version into the manifests.
4. **The flag set** — from `deploy/plain-yaml/30-deployment.yaml`'s `args:` (WP3):
   ```
   ["serve", "--config", "/etc/cmxweb/config/config.yaml", "--auth-metrics=none"]
   ```
   `main.go` must accept every one of these. A flag the manifest passes and the binary rejects is a
   CrashLoopBackOff on first deploy, and nothing in `go build` catches it.

## Read first

1. `docs/architecture.md` **§3 Backend layout** — the package list above is that layout; implement
   the directory exactly as drawn, including `internal/api/dto/`.
2. `docs/api.md` **§2.1 the route-group table** (`open` / `metrics` / `app`). This is the auth
   model and it must be a table in code, not one global middleware — architecture.md §3's second
   "decision worth its salt" explains the failure mode (a gated `/readyz` answers 401 to a kubelet
   that sends no header, the pod never goes Ready, the Service drops its endpoints).
3. `docs/data-flow.md` — what `internal/kube`'s informer cache and `internal/collector`'s
   Prometheus client are for, and the caching/debounce rules.
4. `docs/deployment.md` §3 (Dockerfile — how your `main.go` gets built) and §4 (Makefile — the
   targets that invoke it).
5. `docs/plan.md` §8 **Q6** (fixed stack) and the v1/v1.1 split: `internal/store` is **v1.1+** and
   `internal/lease` is **v1.1** — v1 is stateless. Declare both packages with their v1 surface and
   no Postgres dependency; a `store` that opens a connection in v1 contradicts plan.md.

## Deliverables

- **`cmd/cmxweb/main.go`** — flag parsing (`serve`, `--config`, `--auth-metrics`, plus whatever
  `api.md` §2 names), wiring, graceful shutdown on SIGTERM (the Deployment's `terminationGracePeriod`
  is the budget), server start. `main.go` should be wiring only — no business logic in `main`.
- **`internal/api/`** — the mux, the route-group table, and **one file per resource group** per
  architecture.md §3. Handlers may return `not implemented` bodies, but the routes must all exist
  and match `api/openapi.yaml`'s 45 paths. Serve `api.OpenAPIYAML` at the path api.md specifies.
- **`internal/api/dto/`** — the request/response types. architecture.md §3 says these are
  "generated from api/". Generate them if you can do so reproducibly and commit the generator;
  otherwise hand-write them from `openapi.yaml`'s `components.schemas` and record in FOLLOW-UPS
  that generation is deferred. Do not hand-write types that contradict the spec's schemas — that is
  the seam M3 inherits.
- **`internal/auth/`** — the route-group table as a type, plus stubs for the OIDC RP (PKCE S256),
  local credentials, and bearer tokens. Signatures real, bodies may be minimal.
- **`internal/kube/`** — client-go clients + **one shared informer per resource type** (pods,
  services, configmaps, secrets, events, PVCs, StatefulSets) + the synced cache. The informer
  pattern is architecture.md §3's first "decision worth its salt"; a `List` per request is the
  failure it exists to prevent, so the cache must be the read path even in stub form.
- **`internal/collector/`** — Prometheus HTTP API client (instant + range) with the caching layer
  from data-flow.md.
- **`internal/metrics/`** — the `cmxweb_*` families. The names are specified in
  `docs/observability.md` §4 (they are the metrics the eight alerts in §5 query, so a metric named
  here and queried there is the contract).
- **`internal/logx/`** — slog-based structured logging.
- **`internal/version/`** — `Version` / `Commit`, ldflags-injected per contract 3.
- **`internal/lease/`**, **`internal/store/`** — declared, v1 surface only, no Postgres.

## Verification

```sh
cd <worktree>
go build ./... && echo BUILD_OK          # every package, not just one
go vet ./...   && echo VET_OK
gofmt -l cmd internal | tee /dev/null    # must print nothing
go test ./...  2>&1 | tail -20           # report the real output, including "no test files"
golangci-lint run 2>&1 | tail -30        # use the repo's .golangci.yml; if the tool is absent, say so
go build -o /tmp/cmxweb ./cmd/cmxweb && /tmp/cmxweb --help    # the binary must actually run
```

Then prove the two contracts that `go build` cannot:

```sh
# contract 3: the ldflags produce a non-empty version
make build && ./bin/cmxweb version    # or the Makefile's equivalent — an empty string is a failure
# contract 4: every flag the Deployment passes is accepted
grep -A1 'args:' deploy/plain-yaml/30-deployment.yaml   # diff against main.go's flag set, by hand
```

Report honestly which of these you could run. `go build ./...` passing is necessary and not
sufficient — the two contracts above are the ones that break at deploy time rather than at compile
time, and an empty `version` output is a passing build that ships a broken binary.

## Hand forward to M3

The exported constructor and method set of every `internal/` package (M3 implements bodies against
these), and the `dto` type names for each endpoint. Quote the `internal/api` router's exported
signature verbatim in your report.
