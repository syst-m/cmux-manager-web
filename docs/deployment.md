# Deployment

Status: **draft for review** · Owner: cmux-manager-web · Last updated: 2026-12-17

How `cmxweb` is built, published, and run on the `ade-sandbox` k3s cluster. Sibling docs:
[plan](plan.md) (what the product is), [architecture](architecture.md) (the components),
[data-flow](data-flow.md) (how a request becomes a Kubernetes call), [observability](observability.md)
(metrics, scraping, alerts), [api](api.md) (the OpenAPI surface).

Every cluster fact below is either **verified** by recon against the live cluster or marked
**assumed** / **(recommended)**. Where a choice is a preference rather than a constraint, it is
said so, because the failure mode of this workspace's docs is a runbook that reads like physics
and hides a decision in the indicative.

---

## 1. Deployment shape

### 1.1 Deployment, not StatefulSet

Both existing `ade-sandbox` workloads are StatefulSets, and the obvious move is to be a third.
The reason to be a Deployment instead is that **v1 has no persistent state at all**. The manager
is stateless by design — [plan](plan.md#5-feature-inventory-and-phasing) sets the cut line at
"v1 must be useful on the day it deploys and must not need a database" — so every read comes live
from the Kubernetes API through shared informers and nothing is written to a volume. A
StatefulSet's three guarantees (stable network identity, stable storage, ordered rollout) each buy
something this app does not consume:

| StatefulSet guarantee | Who needs it | Does the manager? |
|---|---|---|
| Stable per-pod DNS (`<sts>-<n>.<svc>`) | something reachable by a fixed peer name | No — it is behind a LoadBalancer, never dialled by name |
| `volumeClaimTemplates` + per-pod PVC | `~/workspace`, the session's disk | No — `readOnlyRootFilesystem` + an `emptyDir` for `/tmp` is the whole filesystem |
| Ordered, rolling `podManagementPolicy` | a runtime that must come up in order to hand out peer addresses | No — N replicas are interchangeable |

The precedents in this cluster cut both ways and are worth reading side by side: `open-webui`
is a StatefulSet because its chart ships one (upstream chart default, Helm chart `19.0.0`),
while `link-manager` — hand-written manifests, two tiny Go services, no volume at all — is a
**Deployment**. `cmux-manager-web` is much closer to `link-manager` than to `open-webui`: small
resources, hand-written manifests, auth from a `secretKeyRef`, a dedicated ServiceAccount.

**Revisit at v1.1**, when Postgres arrives via CloudNativePG. The database is *external* (a cnpg
`Cluster` named `cmux-manager-pg`, exactly as `open-webui-pg` and `freeidp-pg` are), so the
manager still owns no volume and the Deployment stays correct. The case that would flip the
decision is local state: persisted terminal recordings ([plan](plan.md) 3.5) or a
write-ahead lease journal kept on a PVC. If v1.1 puts a PVC under `~/workspace` for the manager
itself, that is the moment to convert — and converting a Deployment to a StatefulSet is a
manifest edit plus a `--force` recreate, not a migration.

### 1.2 Replica count

**One replica in v1.** The manager is a SPOF for itself — if it is down you cannot manage the
sandboxes from the UI — and [plan](plan.md#7-risks) already records that as accepted. Two
replicas buy availability against a failure (the pod dies) and not against the failure that
matters here (a bad rollout, or the RBAC is wrong), which both replicas share. The lease service
in v1.1 is the thing that will need a second replica, because two issuers writing one lease file
is a correctness question rather than an availability one; it gets a `leaderElect` decision then,
not now.

`RollingUpdate` with `maxSurge: 1`, `maxUnavailable: 0` — no PVC means a surge pod can start
immediately and the manager's state is rebuilt from informers in a second or two. This is the one
rollout property a Deployment has that the two existing StatefulSets do not use.

### 1.3 Where it runs

Namespace `ade-sandbox`, alongside `cmux-dev` and `orca-dev`. Not `monitoring`, not a new
namespace: the app's RBAC is namespaced to `ade-sandbox` (§6.3), and putting it in the namespace
it manages means the `RoleBinding` is the only cross-namespace object in the whole deployment.
No `nodeSelector` — the cluster's nodes are all x86_64 and the app is ~15 MB static. The
`kaniko-builds` path (§9) pins a *build* pod to `cmux-dev-0`'s node when it builds from the RWO
workspace PVC; that is a build constraint and must not leak into the runtime manifest.

### 1.4 `automountServiceAccountToken`

`open-webui` sets `automountServiceAccountToken: false` and `link-manager` does not. The manager
**must** have an API token — informers, `pods/exec`, and StatefulSet patches all go through it —
so the naive answer is `true` and the kubelet's default projected token at
`/var/run/secrets/kubernetes.io/serviceaccount`.

The tight answer, and the one this doc writes: **`automountServiceAccountToken: false` on the pod
template, plus an explicit `projected` volume** carrying a `serviceAccountToken` with
`expirationSeconds: 3600`. Three reasons:

1. The kubelet-legacy path is a token the API server rotates but never *expires*, and it is
   readable by anything that can `exec` into the pod. A 1-hour bound token limits the damage of
   the one privilege the app holds that is genuinely dangerous — `pods/exec` into a peer pod.
2. `expirationSeconds` and `audience` are only settable on a projected volume. Setting `audience`
   narrows the token so a copy of it cannot be replayed against some other API.
3. The token path becomes an explicit config value (`CMXW_KUBE_TOKEN_FILE`) instead of a
   kubelet convention the app has to know about, and it is the same knob a `kubectl proxy` or
   out-of-cluster developer uses.

The cost is that client-go's `rest.InClusterConfig()` default no longer resolves, so the app must
read `CMXW_KUBE_API` / `CMXW_KUBE_CA_FILE` / `CMXW_KUBE_TOKEN_FILE` (§8). That is one function in
`internal/kube` and it is the reason the app can also run against a *remote* cluster in tests.

---

## 2. Repo layout

Module `github.com/syst-m/cmux-manager-web`, binary `cmxweb`, mirroring the sibling
`github.com/syst-m/pgsql-insights` / `pgsi` convention.

```
cmux-manager-web/
├── cmd/cmxweb/main.go            flag parsing, config load, mux assembly; ~nothing else
├── internal/
│   ├── api/                      HTTP handlers: the route-group table + per-resource handlers
│   │   └── dto/                  request/response structs; the JSON contract, kept out of api/
│   ├── auth/                     OIDC against freeidp, local credentials, bearer tokens
│   ├── kube/                     client-go config, shared informers, the patch helpers
│   ├── collector/                informer → session model; the Prometheus-API client
│   ├── lease/                    the v1.1 lease issuer: schema, issuance, rotation, revocation
│   ├── store/                    v1: in-memory cache. v1.1: Postgres (cnpg) behind the same iface
│   ├── logx/                     structured JSON logs + the audit-event writer
│   ├── metrics/                  the cmxweb_* registry; one family per file
│   └── version/                  Version/Commit, injected by ldflags; serves /api/v1/version
├── api/
│   ├── openapi.yaml              the committed OpenAPI document
│   └── embed.go                  go:embed of openapi.yaml — makes api/ a Go package
├── web/
│   ├── src/{App.tsx,main.tsx,routes.ts}
│   ├── src/{pages,components,lib,state,api,styles}/
│   ├── dist/                     committed vite build — what go:embed actually ships
│   ├── embed.go                  //go:embed all:dist, exposing Assets() + Index
│   ├── index.html  vite.config.ts  tsconfig.json  package.json  package-lock.json
├── deploy/
│   ├── templates/                deploy/plain-yaml/*.yaml.tmpl — the source of truth
│   ├── plain-yaml/               rendered manifests; committed; render-check gates them
│   ├── grafana/                  the cmux-manager dashboard JSON
│   └── kustomize/                optional overlay for the two profiles (dev/, prod/)
├── docs/                         this set
├── scripts/                      gen-licenses.py, check-openapi.py, kaniko-build.sh, …
├── test/                         build-tagged integration tests (real kube API server)
├── .github/{workflows/ci.yml,workflows/release.yml,dependabot.yml,renovate.json}
├── Dockerfile  Makefile  .golangci.yml  .dockerignore  .gitignore
└── README.md  LICENSE (Apache-2.0)  CHANGELOG.md
```

The tree is the build's output shape; the visual system inside `web/src/styles/` — the hand-written
design tokens, neither sibling repo ships Tailwind — is specified in [design](design.md), and the
page inventory the `src/pages/` directory mirrors is in [ux](ux.md).

`api/` and `web/` being **Go packages** is the load-bearing detail, and it is easy to miss from
the tree: `api/embed.go` and `web/embed.go` are ordinary `.go` files. `go build ./...` walks them,
`internal/api` imports `api/` for the OpenAPI bytes, and `internal/api`'s server imports `web/`
for the SPA. Omit either directory from the image build and the *build* fails, not the runtime.
`web/dist` is committed (with a `!/web/dist/` negation in `.gitignore`) precisely so that neither
the Dockerfile nor the CI image job needs a Node toolchain — §5 explains the two halves of that
loop.

---

## 3. Dockerfile

```dockerfile
# syntax=docker/dockerfile:1.7@sha256:a57df69d0ea827fb7266491f2813635de6f17269be881f696fbfdf2d83dda33e
#
# Multi-stage build for the single cmxweb binary.
#
# The build stage is pinned to --platform=$BUILDPLATFORM and Go itself cross-compiles to
# $TARGETARCH, so no QEMU emulation is involved in either direction. That is what lets the
# same `docker buildx build --platform linux/amd64,linux/arm64` publish from an arm64 dev
# machine, and it is why the cluster's kaniko path (§9) can build amd64 on an x86_64 node
# without a second builder: the cross-compile is the normal path here, not the fallback.
#
# Digest status — pinned; Renovate owns the refreshes. All three digests below are OCI *index*
# digests: each covers linux/amd64 and linux/arm64, so a per-platform digest would resolve on
# one target and 404 on the other. .github/renovate.json sets pinDigests: true and its
# dockerfile manager matches ^Dockerfile$ (plus a regex manager for the deploy/ manifests), so
# digest refreshes arrive as scheduled PRs and CI re-runs the whole gate set on each. The golang
# build stage floats within 1.x by rule — a 2.x bump is a Go toolchain decision, not a digest
# refresh. This was originally a TODO(M2) to "re-resolve at M2 and then hand to Renovate"; M2
# closed and the hand-off is the renovate.json above, so the marker is resolved.
#
#   syntax frontend   1.7                       shared with pgsql-insights
#   build stage       golang:1.27-alpine        shared — same Go 1.27 pin
#   runtime           distroless/static:nonroot shared — same base

FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown

WORKDIR /src

# Module files first, so the dependency layer caches independently of the source.
COPY go.mod go.sum* ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
# api/ is a Go package, not only a spec directory: api/embed.go embeds openapi.yaml and
# internal/api imports it. A host `go build ./...` cannot catch its absence — the host tree
# always has api/ — so this COPY line is the only place the dependency can be broken, and
# building an image is the only check that finds it.
COPY api/ ./api/
# Same for web/: web/embed.go declares `//go:embed all:dist`, and web/dist is committed.
# Omitting this directory fails the build with "pattern all:dist: no matching files found".
# No node toolchain is needed in this stage because the bundle is a committed artifact.
COPY web/ ./web/

# The ldflags-injected Version/Commit are the same values `make build` injects locally, and
# they surface in cmxweb_build_info, /api/v1/version, and the OCI labels below. CGO off — the
# binary must stay static so it runs on distroless with no libc.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X github.com/syst-m/cmux-manager-web/internal/version.Version=${VERSION} -X github.com/syst-m/cmux-manager-web/internal/version.Commit=${COMMIT}" \
      -o /out/cmxweb ./cmd/cmxweb

# Distroless static: no shell, no package manager, no libc. The consequences are load-bearing
# elsewhere in this repo and are stated so they are not rediscovered:
#   - probes must be httpGet, never exec (§6.4) — there is no shell to run one;
#   - the uid is a fixed 65532, so runAsNonRoot works and no fsGroup is needed;
#   - a stray `sh -c` in a crash-loop gives you no diagnostics, which is why the entrypoint
#     logs its config resolution at startup into the container log.
FROM gcr.io/distroless/static:nonroot@sha256:aafe993665bf6200db38a02c11a9351e782a84b6a45e7f33b6695638c88e3931
ARG TARGETARCH
LABEL org.opencontainers.image.title="cmxweb" \
      org.opencontainers.image.description="Management web UI for the ade-sandbox cmux/orca development sessions" \
      org.opencontainers.image.source="https://github.com/syst-m/cmux-manager-web" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="Apache-2.0"

COPY --from=build /out/cmxweb /usr/local/bin/cmxweb

USER 65532:65532
EXPOSE 8080 8443

ENTRYPOINT ["/usr/local/bin/cmxweb"]
CMD ["serve"]
```

Two deliberate omissions. `ARG TARGETPLATFORM` is not declared — `$BUILDPLATFORM` and `$TARGETARCH`
are all the build uses, and an unused ARG is a hint that someone intended `--platform=$TARGETPLATFORM`.
And there is no `HEALTHCHECK`: in Kubernetes that instruction is ignored by every runtime that
matters here and would mislead a reader into thinking the image self-reports.

---

## 4. Makefile

Every target is the local mirror of a step in `.github/workflows/ci.yml`; CI never runs a command
the Makefile lacks. That rule is what makes a red CI run reproducible on a laptop.

`e2e` is one exception in the other direction today — the target exists and passes locally, but
`ci.yml` has no Playwright job yet. A runner needs `npx playwright install --with-deps` before the
suite can start (the browser's system libraries are not on a stock runner image), and that install
is not yet pinned, so wiring it into CI is a separate step from landing the framework.

| Group | Target | Purpose |
|---|---|---|
| meta | `help` | list targets from their `## ` docblock lines |
| meta | `all` | alias for `build` |
| build | `build` | `CGO_ENABLED=0 go build` with the version ldflags into `bin/cmxweb` |
| build | `image` | `docker buildx build --platform linux/amd64,linux/arm64 --push` (needs a daemon) |
| build | `push-local` | publish to `10.10.111.134:5000` **from inside the sandbox**, via the kaniko Job (§9) |
| build | `kaniko-job` | render + submit just the kaniko Job object; `push-local` calls it |
| web | `web` | `npm ci` + `tsc --noEmit` + `vite build` into `web/dist` |
| web | `typecheck` | `tsc --noEmit` over `web/src` and `vite.config.ts`, then over `e2e/**` under its own `e2e/tsconfig.json` |
| web | `dist-check` | rebuild the SPA and fail if `web/dist` changed — the golden test on the bundle |
| web | `palette-check` | validate the chart palettes in `web/src/styles/tokens.css`, light and dark |
| web | `first-paint-check` | assert the built bundle's first-paint byte budget |
| web | `e2e` | the Playwright journeys in `e2e/`, run against a real `bin/cmxweb` backed by `e2e/fake-kube-api.mjs`; preflights the config, the `@playwright/test` resolve and the Chromium path before starting Playwright, so a missing install names itself instead of surfacing as a stack trace |
| go | `vet` | `go vet ./...` |
| go | `lint` | `vet` + the pinned golangci-lint + the doc/manifest gates below |
| go | `test` | `go test ./... -count=1` |
| go | `cover` | coverage report against the gate on `internal/...` |
| go | `tidy-check` | fail if `go.mod` changes under `go mod tidy` |
| go | `sha-check` | fail if any `scripts/*.sh` stamps with `git rev-parse --short` |
| go | `licenses-check` | regenerate the license manifest from `go.mod` + `web/package-lock.json` |
| api | `openapi` | regenerate `api/openapi.yaml` from its inputs |
| api | `openapi-check` | validate the committed document: duplicate keys, dangling `$ref`s, missing `operationId`s |
| deploy | `render` | `deploy/templates/*.yaml.tmpl` → `deploy/plain-yaml/*.yaml`, substituting version/digest |
| deploy | `render-check` | `render`, then `git diff --exit-code deploy/plain-yaml` |
| deploy | `rules-check` | `promtool check rules` over the rendered `PrometheusRule` ([observability](observability.md#7-alerting)) |
| deploy | `kustomize` | `kubectl kustomize deploy/kustomize --load-restrictor=LoadRestrictionsNone` |
| deploy | `deploy` | `kubectl apply -k deploy/kustomize -n ade-sandbox` |
| release | `verify` | the end-of-pipeline gate: image digest recorded, `cmxweb_build_info` matches the tag, dashboard JSON parses |
| clean | `clean` | remove `bin/`, `dist/`, rendered output |

`render`/`render-check` are the interesting pair, because the manifests are hand-written rather
than generated from a chart. There is no `chart/` here (§6), so the house golden-file pattern is
transplanted onto a template step instead: `deploy/templates/` holds the authored manifests with
three placeholders — `app.kubernetes.io/version`, the image tag, and the image digest — and
`deploy/plain-yaml/` holds the rendered result. `render-check` then catches the exact defect the
pattern exists to catch: a template edit committed without re-rendering, which would otherwise
ship a Deployment pinned to last release's digest while `CHANGELOG.md` claims a new one. It also
makes `app.kubernetes.io/version: "<tag>"` a *derived* label rather than a hand-maintained one,
which is the only reason it is worth carrying at all.

---

## 5. CI

### 5.1 `.github/workflows/ci.yml`

Triggers: `push: [main]`, `pull_request: [main]`, `workflow_dispatch`. Pinned env block:
`GO_VERSION: "1.27.0"`, `GOLANGCI_LINT_VERSION: "v2.16.0"`, `GO_LICENSES_VERSION`,
`IMAGE_REPO: 10.10.111.134:5000/ade-sandbox/cmux-manager-web`.

| Job | Runs | Depends on |
|---|---|---|
| `build` | `make tidy-check`, `make build`, and an assert that `cmxweb version` reports `$GITHUB_SHA` | — |
| `lint` | `gofmt -s`, `go vet`, `make openapi-check`, `make sha-check`, `make licenses-check`, `golangci-lint run` | — |
| `test` | `go test ./... -count=1`, `make cover` | — |
| `web` | `npm ci`, `npm run typecheck`, `vite build`, `make dist-check`, `make palette-check`, Vitest, commit-back of `web/dist` | — |
| `manifests` | `make render-check`, `make rules-check`, `make kustomize` | — |
| `image` | `docker buildx --platform linux/amd64,linux/arm64`; OCI tarball on PRs, push to the local registry on `main` | all five above |

The golangci-lint pin deserves its own sentence, because it is the trap: a v1 binary reads a
v1-schema `.golangci.yml` and *rejects* the `version: "2"` key that a v2 config carries. The
pin and the config schema are one contract — bumping past the v1 boundary requires migrating
the config (`golangci-lint migrate`) in the same PR. That migration has happened: the pin is
now **`v2.16.0` with a v2-schema `.golangci.yml`**, whose check set is pinned to `SA*` + `S*`
— exactly what v1.64.8 ran (staticcheck + gosimple), so the v1→v2 move added no new verdicts.
The pin remains a contract, not a version number.

### 5.2 The web job and the Dockerfile

`web/dist` is committed and the Dockerfile `COPY web/`s it with no Node anywhere in the image.
Those two facts are one design, and the web job is the half that keeps them true:

<!-- cmxweb:snippet -->
```yaml
      - name: build the bundle and fail on drift
        run: make dist-check          # builds; non-empty `git diff web/dist` → fail
      - name: commit the bundle back
        if: github.ref == 'refs/heads/main'
        run: |
          git config user.name  "cmxweb-ci"
          git config user.email "cmxweb-ci@users.noreply.github.com"
          git add web/dist
          git diff --cached --quiet || git commit -m "chore(web): rebuild dist for ${GITHUB_SHA}"
          git push
```

Read forward: the job rebuilds `web/dist`, commits it if it changed, and the `image` job then
builds from whatever is committed — so the shipped bundle is provably the bundle this commit's
`web/src` produces. Read backward: the Dockerfile needs no Node toolchain, no `npm ci` layer, and
no `.node-version` file, which is why `golang:1.27-alpine` → `distroless/static` is the whole
build graph.

The cost of committing the bundle is that it must be reviewable, which is why `vite.config.ts`
pins unhashed filenames (`dist/index.html`, `dist/assets/index.js`) rather than letting Vite emit
content hashes. A hashed bundle makes every rebuild a rename of every file, and the diff becomes
unreadable — the same reason the sibling repo carries the same pin and documents it in its
`web/embed.go`.

`dist-check` runs *before* the commit-back and is the gate; the commit-back only fires on `main`,
so a PR that edited `web/src` without rebuilding fails loudly instead of silently shipping.

### 5.3 `release.yml`, `dependabot.yml`, `renovate.json`

`release.yml` is a separate file, not a job in `ci.yml`, for the reason the sibling repo states:
`ci.yml` triggers on branch pushes and PRs, and **a tag push matches none of its triggers**. Adding
`tags: ['v*']` to `ci.yml` would run every job on the tag and take the PR path (its
`if: github.ref != 'refs/heads/main'` is true for a tag ref), building an OCI tarball and
publishing nothing. `release.yml` publishes the `:vX.Y.Z` + `:latest` pair to
`10.10.111.134:5000/ade-sandbox/cmux-manager-web` and attaches the committed license audit.

Dependency policy is split so the two tools do not open duplicate PRs: **Dependabot** owns
`gomod` (weekly, grouped minor/patch) and `github-actions`; **Renovate** owns Dockerfile digests
(`pinDigests: true`, `allowedVersions: <2.0` on `golang`) and anything under `deploy/`. Renovate
is the only thing that moves the three digests in the Dockerfile after M2.

---

## 6. Kubernetes manifests

`deploy/plain-yaml/`, hand-written. Helm is overkill for one app with one profile; the
`chart/` + `index.yaml` GitHub-Pages option the sibling repo uses is the later path, and it earns
its cost only when there are profiles to lint. The link-manager precedent is the closer one:
hand-written manifests, a dedicated SA, `secretKeyRef` auth, small resources.

The six blocks in §6.2–§6.7 are verbatim copies of the rendered manifests — the bytes of
`deploy/plain-yaml/00-rbac.yaml`, `10-config.yaml`, `30-deployment.yaml`, `20-service.yaml`,
`40-monitoring.yaml` and `50-store.yaml`, comments included. That is what makes them gradeable: `make
doc-copies-check` (in `make lint`) parses each block and compares it against the rendered
manifest it is attributed to by the `kind` / `metadata.name` of its documents, so comments and
formatting drift freely while any *value* difference fails. When `make render` moves a manifest,
the copy in this document moves with it; a copy left behind is exactly the failure the gate
exists to name. Snippet blocks — prose illustrations like §6.1's label set and §5.2's CI job —
carry no manifest documents and are exempted by an explicit `<!-- cmxweb:snippet -->` marker
above the fence. A snippet that quotes a rendered value can carry the value itself:
`<!-- cmxweb:snippet expect="app.kubernetes.io/version=v0.1.6" -->` — the gate parses the
snippet and fails when the quoted value disagrees (§6.1 uses it). And the gate runs in both
directions: every rendered manifest's `(kind, metadata.name)` must appear in at least one
embedded block, so the next manifest embedded nowhere fails `make lint` by name instead of
passing quietly the way §6.6's did until wave 24.

### 6.1 The house label set

Every object carries:

<!-- cmxweb:snippet expect="app.kubernetes.io/version=v0.1.6" -->
```yaml
  labels:
    app: cmux-manager-web                  # matches the existing `app: cmux-dev` / `app: orca-dev`
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"    # rendered from VERSION by `make render`; the
                        # expect= above pins this line, so a bump that misses it fails
                        # `make lint` by name (F44)
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: <web|rbac|config|auth|metrics|monitoring>
    # `metrics` is the sixth value: §6.5 gives the scrape-target Service its own
    # component so the ServiceMonitor selector (§6.6) can name it without also
    # matching the LoadBalancer. The enum above omitted it until now.
```

`part-of: ade-sandbox` matches the convention already in the namespace — the namespace object
itself carries `app.kubernetes.io/part-of: ade-sandbox`, and the two session workloads carry the
same value. Keeping `app: cmux-manager-web` alongside the three `app.kubernetes.io/*` keys is
redundant by Kubernetes standards and deliberate: the ServiceMonitor selector (§6.6) and any
`kubectl -l` someone writes by hand in this namespace will match `app`, and the existing objects
already use it.

### 6.2 The RBAC triangle: ServiceAccount, ClusterRole, per-namespace RoleBindings, and the grants

M9 (WP104) made the managed surface a namespace *set* (`CMXW_KUBE_NAMESPACES`, §8.1), and a set of
namespaces is what turned this section's Role into a triangle: one `ClusterRole` carrying the
per-namespace rules, one `RoleBinding` per managed namespace binding the manager's ServiceAccount
to it, and a provisioner `ClusterRole` that lets the manager write the first two into a namespace
that has neither yet. The block below is the whole file; the prose after it explains the shape.

```yaml
# deploy/templates/00-rbac.yaml.tmpl — ServiceAccount, ClusterRole, RoleBinding, provisioner
# ClusterRole + ClusterRoleBinding, impersonation ClusterRole + ClusterRoleBinding.
#
# Source of truth: docs/deployment.md §6.2. Rendered to deploy/plain-yaml/00-rbac.yaml by
# `make render` (scripts/render-manifests.py), which substitutes four render inputs:
# CMXW_VERSION (→ app.kubernetes.io/version), CMXW_IMAGE, CMXW_LB_IP and
# CMXW_FREEIDP_CA_FILE (see docs/deployment.md §4). Only this file's version label moves; the
# others never appear here. The rendered file is committed; `make render-check` fails when a
# template edit is committed without re-rendering.
#
# ServiceAccount + ClusterRole + RoleBinding for the cmux-manager-web manager.
#
# The manager gets its OWN identity rather than borrowing serviceaccount/cmux-dev, which the
# pod it would otherwise run beside already has. Three reasons, in the order they matter:
#
#   1. Least privilege. cmux-dev's Role today is namespaced *.* [*] in ade-sandbox PLUS
#      cluster-level clusterroles, clusterrolebindings and clusterissuers.cert-manager.io on
#      [get list watch create update patch]. The manager needs none of that cluster surface.
#      Borrowing the identity means the manager's compromise inherits cert-manager and
#      ClusterRoleBinding *write* — the difference between "can patch a StatefulSet" and
#      "can escalate to cluster-admin by rebinding a ClusterRole".
#   2. Separate blast radius. Two identities means either can be tightened independently.
#      When the manager grows an RBAC need the v1.1 wizard will create (it will want
#      *services*, *endpoints*, possibly *events.k8s.io*), the edit lands on a Role that
#      exists only for the manager and does not quietly widen the sandbox pod's.
#   3. Attribution. Every audit record for a restart, a scale, a key rotation or an exec
#      carries the acting user. With a borrowed identity the manager and cmuxd-remote share
#      one `user`, and the audit log cannot tell "the operator restarted the sandbox" apart
#      from "the manager restarted the sandbox". Its own SA makes `user.username` say which.
#
# automountServiceAccountToken is false on the Deployment (§1.4); the token arrives through the
# explicit projected volume there describes, so it is a 1-hour bound token, not the kubelet
# default.
apiVersion: v1
kind: ServiceAccount
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
---
# ClusterRole for the cmux-manager-web manager — the big per-namespace rules, bound per-namespace
# through RoleBindings.
#
# WP104 (M9) renamed it from the Role it used to be. The manager now watches a *set* of
# namespaces (CMXW_KUBE_NAMESPACES), and a ClusterRole bound per-namespace is the shape that
# covers a set while every grant stays namespace-scoped: each namespace in the set carries one
# RoleBinding to this ClusterRole, exactly as ade-sandbox's did when this was a Role. The read
# verbs and the resourceNames narrowing below are unchanged from the Role; M9 adds one rule pair
# (create/delete, below) and widens the scope from one namespace to the configured set.
#
# Read verbs cover the inventory, health, config-drift and log views. The write verbs are the
# small allowlist plan.md Q3 settles, plus M9's machine bundle:
#
#   pods/log (get)          the live-log viewer and the terminal's history pane
#   pods/exec (create)      the browser terminal. THE dangerous one — exec runs arbitrary
#                           commands in a peer pod, so it is role-gated in the app and every
#                           use is audited ([observability](observability.md#6-telemetry-beyond-metrics))
#   pods (delete)           restart. Under a StatefulSet there is nothing meaningful to patch
#                           on the pod itself; the controller recreates whatever you delete.
#   secrets (patch/update)  rotating cmux-ssh-key's publicKey and cmux-ssh-host-key's host keys —
#                           F-11 (the audit): scoped by resourceNames to the two keys this app
#                           writes, plus the auth Secret it reads, so a container compromise
#                           harvests three Secrets instead of every Secret in the namespace
#   statefulsets (patch)    the roll action — rewrite the image and the annotations
#   statefulsets/scale      hibernate / wake, replicas 1 -> 0 -> 1. A separate rule because
#                           the scale subresource is not covered by `statefulsets: patch`.
#   statefulsets, services  the M9 machine bundle (create/delete): internal/kube/machine.go
#                           renders and applies StatefulSets and Services into any managed
#                           namespace — apply creates, teardown deletes. The pair rides on the
#                           existing statefulsets rule and a new services rule.
#
# Deliberately absent: `deployments`, `daemonsets`, `jobs`, `nodes`, `clusterroles`,
# `clusterrolebindings`, `certificates`. The manager does not create the Certificate
# (cert-manager does, from §6.5) and it does not list nodes in v1 — `kubectl get nodes` is
# Forbidden for the current identity today and nothing in v1 needs it; the node name comes from
# pod spec.nodeName. The old note predicted the widening: "v2 widens this by namespace opt-in
# label, not by going cluster-wide." WP104 took exactly that path — the provisioner grant below
# and the per-namespace bindings widen the set, and this ClusterRole still only bites where a
# binding says.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  # The -namespaced suffix exists because the rename gave up the bare name: `cmux-manager-web`
  # alone is the name of the ServiceAccount, the RoleBinding, the Deployment and more, and the
  # bindings below — this file ships the ade-sandbox one, EnsureNamespace ships the rest —
  # have to point the role at a name that is only the role's.
  name: cmux-manager-web-namespaced
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
rules:
  # F-11 (the audit): the old shape listed `secrets` inside the namespace-wide read rule AND
  # granted it get/list/watch/patch/update unscoped — every Secret in ade-sandbox, readable raw
  # by the projected token. Split into the two resourceNames rules below.
  #
  # The ruling this block used to carry — that the list/watch verbs here "authorise nothing and
  # are harmless decoration", because a collection LIST carries an empty resource name and so
  # matches no resourceNames rule — was true of an *unscoped* LIST and false of a *name-scoped*
  # one, and F55 is the entry that caught it. apiserver's
  # pkg/endpoints/request/requestinfo.go (v0.31.0, :247-251) sets requestInfo.Name from the
  # parsed field selector whenever RequiresExactMatch("metadata.name") succeeds on a nameless
  # list/watch request, and that block sits inside the `len(Name) == 0 && Verb == "get"` branch
  # WITHOUT being behind the AuthorizeWithSelectors feature gate. So a LIST carrying
  # `fieldSelector=metadata.name=cmux-ssh-key` is authorised as a get of cmux-ssh-key, and these
  # verbs authorise exactly the scoped watch WP32 gave up on. WP74 proved it against the live
  # ade-sandbox API with this app's own ServiceAccount token — scoped LIST 200, unscoped LIST 403,
  # GET cmux-ssh-key 200, GET a Secret outside the resourceNames set 403 — and the namespace-wide
  # LIST F-11 feared is still denied, so the narrowing is intact. The general rule, stated here
  # because this file is where the wrong ruling was recorded and there is no docs/rbac.md to put
  # it in: **a resourceNames rule is not decoration if the request can name the resource, and a
  # field selector naming `metadata.name` does name it.**
  #
  # What the manager reads is now a watched set, not only a by-name GET: GetSecret
  # (internal/kube/cache.go) is served from per-name informers over those very verbs (WP74's F37
  # fix — `watchedSecretNames`, informers.go), falling through to the by-name GET the Role also
  # grants until an informer syncs. The comment this replaces said the informer "left the set in
  # WP32, once this name restriction proved it could never LIST", which is the sentence F55
  # corrects: the restriction never blocked the scoped watch, and the code has since used it.
  # The write verbs stay on the pair the
  # manager actually rotates. The cross-namespace shape of this Role was not verifiable from the
  # audit box (namespace-scoped kube context, `kubectl auth can-i` at cluster scope Forbidden);
  # the resourceNames narrowing is the fix WP27 could verify here.
  #
  # WP41 item 7 verified the cross-namespace shape from a box that can list namespaces, against
  # the deployed Role: as system:serviceaccount:ade-sandbox:cmux-manager-web, can-i
  # get secret/cmux-ssh-key -n ade-sandbox → yes, and get secret/ade-agent-keys -n ade-sandbox →
  # no (the namespace holds a fourth Secret the rules do not name — the narrowing bites even
  # inside its own namespace); get secret and create pods/exec in kube-system, monitoring and
  # freeidp → no; and no ClusterRoleBinding anywhere references the SA. So the Role was
  # ade-sandbox-only at both levels — and the app's own read path agreed: every informer and
  # GetSecret was scoped to the one namespace cfg.Kube.Namespace names, so a session in a second
  # namespace never entered the list the handlers resolve {id} against. Single-namespace was the
  # intended v1 scoping, not an oversight; WP104 (M9) is the widening that note predicted — the
  # set now comes from cfg.Namespaces, and the rules bite in exactly the namespaces the set's
  # RoleBindings cover.
  - apiGroups: [""]
    resources: ["pods", "services", "events", "persistentvolumeclaims",
                "configmaps", "statefulsets"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: [""]
    resources: ["pods/exec"]
    verbs: ["create"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["delete"]
  # M9 (WP104): the machine bundle's write pair on services — apply creates and replaces
  # StatefulSets/Services (internal/kube/machine.go), teardown deletes them.
  - apiGroups: [""]
    resources: ["services"]
    verbs: ["create", "delete"]
  - apiGroups: [""]
    resources: ["secrets"]
    resourceNames: ["cmux-manager-web-auth"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["secrets"]
    resourceNames: ["cmux-ssh-key", "cmux-ssh-host-key"]
    verbs: ["get", "list", "watch", "patch", "update"]
  - apiGroups: ["apps"]
    resources: ["statefulsets"]
    verbs: ["get", "list", "watch", "patch", "update", "create", "delete"]
  - apiGroups: ["apps"]
    resources: ["statefulsets/scale"]
    verbs: ["get", "patch", "update"]
---
# The per-namespace leg of the M9 triangle (WP104): one RoleBinding per managed namespace,
# binding the manager's SA to the ClusterRole above. This file ships the ade-sandbox binding;
# every namespace CMXW_KUBE_NAMESPACES adds arrives through internal/kube/machine.go's
# EnsureNamespace, which writes the identical shape. The binding is what turns the ClusterRole's
# cluster-wide text into namespace-wide authority — unbound namespaces grant nothing.
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
roleRef:
  # No version in the group: the API server rejects `rbac.authorization.k8s.io/v1` here
  # ("roleRef.apiGroup: Unsupported value") — the §6.2 block in the doc carries the version
  # and is wrong; the fix was found by the wave-1 server dry-run and stays fixed here. The kind
  # says ClusterRole since WP104: the rename from the Role carried the binding's reference with it.
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cmux-manager-web-namespaced
subjects:
  - kind: ServiceAccount
    name: cmux-manager-web
    namespace: ade-sandbox
---
# ClusterRole + ClusterRoleBinding — the M9 provisioner (WP104).
#
# Two rules, both deliberately minimum: EnsureNamespace (internal/kube/machine.go) creates the
# Namespace object and the per-namespace RoleBinding that admits it to the set, and re-applies
# both idempotently — so get/create/update on namespaces and rolebindings is the whole ask. No
# delete: a namespace leaves the set by removing its binding, an operator's job, not the
# manager's.
#
# The rolebindings rule is name-pinned, in the file's own established style: the manager only
# ever writes a binding called cmux-manager-web, so resourceNames: ["cmux-manager-web"] bites
# exactly as the secrets pin does. The residual it does NOT close: a pinned-name binding can
# reference any roleRef, so the pin narrows the *objects* the manager can write and nothing
# about which grant lands in them — the same honesty the impersonation ClusterRole's comment
# one section down records for the grant table.
#
# It is a ClusterRole because namespaces are cluster-scoped and the set can name namespaces the
# manager has never been bound in — the bootstrap write can only come from above.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: cmux-manager-web-provisioner
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
rules:
  - apiGroups: [""]
    resources: ["namespaces"]
    verbs: ["get", "create", "update"]
  - apiGroups: ["rbac.authorization.k8s.io"]
    resources: ["rolebindings"]
    resourceNames: ["cmux-manager-web"]
    verbs: ["get", "create", "update"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: cmux-manager-web-provisioner
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
roleRef:
  # Same group quirk as the bindings above: no version in the group.
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cmux-manager-web-provisioner
subjects:
  - kind: ServiceAccount
    name: cmux-manager-web
    namespace: ade-sandbox
---
# ClusterRole + ClusterRoleBinding — D3's impersonation grant, shipped by wave 40's M8 spec
# (docs/work-packages/wave40-tenancy.md, WP100).
#
# Why the cluster-scoped documents live HERE and not in `NN-rbac-cluster.yaml.tmpl` files of
# their own — the M9 provisioner pair and this pair alike: scripts/render-manifests.py maps one
# template to one plain-yaml file by basename, and all three deploy/kustomize/*/kustomization.yaml
# files (base, dev/, prod/) list the plain-yaml files by name. A separate template file would
# force an edit to all three kustomizations into the blast radius; documents appended to an
# existing file keep them out of it. (WP104 added its provisioner pair the same way.)
#
# The guard — the actual deliverable of WP100. The ClusterRole has exactly ONE rule:
# impersonate on users and groups, with resourceNames pinned to the three M8 groups —
# cmux-admin, cmux-member, cmux-read-only. resourceNames is the load-bearing half: an
# impersonation request names its target, so a name list is the only shape that can bite
# at all. An unscoped `impersonate` would hand the manager the identity of
# system:serviceaccount:kube-system:* and every other service account in the cluster;
# everything outside those three names is excluded BY ABSENCE from the list, and that
# absence is the whole control. The binding below is as much the guard as the rules are:
# a second subject would be a second identity that can impersonate the cmux-* set.
#
# The residual, stated plainly: a human whose freeidp identity lands outside those three
# groups becomes impersonable only once someone adds them by name. And the list is a
# static manifest value — it is NOT read from namespace_grants. The grant table can grant
# a namespace this list has never heard of, and this list can name a group the grant table
# has never heard of; the two reconcile in the handler (if at all), not here.
#
# The ruling this rides on: M8 ships the ClusterRole and does NOT ship an impersonation
# handler — nothing in M8's scope impersonates anyone; the handler lands with M9 or M10.
# This grant is dead RBAC carried ahead of its consumer until then, the way M7 shipped pgx
# a release before the `db:` block could reach it. The dissent — recorded in WP100's spec
# section so the plan survives being overruled — points at the graveyard of exactly that
# shape: auth.NewMemoryTokenStore, generate.py --check.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: cmux-manager-web
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
rules:
  - apiGroups: [""]
    resources: ["users", "groups"]
    resourceNames: ["cmux-admin", "cmux-member", "cmux-read-only"]
    verbs: ["impersonate"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: cmux-manager-web
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: rbac
roleRef:
  # Same shape quirk as the RoleBinding above: no version in the group — the API server
  # rejects `rbac.authorization.k8s.io/v1` in a roleRef ("roleRef.apiGroup: Unsupported
  # value"), the fix the wave-1 server dry-run found and that stays fixed here.
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cmux-manager-web
subjects:
  - kind: ServiceAccount
    name: cmux-manager-web
    namespace: ade-sandbox
```

**The M9 triangle.** Three things happened to this section at once. The old `Role
cmux-manager-web` became the `ClusterRole cmux-manager-web-namespaced` — same rules, cluster-wide
*text* — and the binding below it is what turns that text into namespace-wide authority: one
`RoleBinding` per managed namespace, unbound namespaces granting nothing. The rules grew M9's one
extension pair: `statefulsets` and `services` gained `create`/`delete` (the machine bundle,
rendered at runtime by `internal/kube/machine.go`, creates and tears down StatefulSets and
Services), riding alongside the pre-existing `statefulsets (patch)` and `statefulsets/scale`. And
a third pair of documents joined the file: the `cmux-manager-web-provisioner` ClusterRole +
ClusterRoleBinding, minimum `get/create/update` on namespaces and on the name-pinned
`cmux-manager-web` rolebinding — what lets `EnsureNamespace` write the Namespace object and its
RoleBinding into a namespace the manager has never been bound in. The old comment's prediction
("v2 widens this by namespace opt-in label, not by going cluster-wide") is what the set took:
every LIST and WATCH the informers send stays namespace-scoped, so one namespace in the set sends
byte-for-byte the request the single-namespace code sent.

The ClusterRole and ClusterRoleBinding at the end of the file are wave 40's addition (WP100, M8
tenancy): D3's impersonation grant, carried ahead of its consumer. The guard is the single rule's
`resourceNames` — `cmux-admin`, `cmux-member`, `cmux-read-only` — the only shape that can bite
on an impersonation target, because the target is a named resource; every other service account
in the cluster, `system:serviceaccount:kube-system:*` included, is excluded by absence from the
list. The residual is recorded in the manifest comment: humans outside those three groups are
impersonable only once added by name, and the list is a static manifest value, not read from
`namespace_grants`. Nothing in M8 consumes the grant — the impersonation handler lands with M9
or M10 — so until then this is dead RBAC shipped the way M7 shipped pgx a release before the
`db:` block could reach it, and the dissent is on record in the WP100 spec section.

**Secret exposure.** The read set includes `secrets`, which is what makes the config-drift view
possible: `ade-agent-keys` holds `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `OPENAI_API_KEY`
and `GH_TOKEN`, and a UI that cannot read it cannot tell you it drifted. `get secrets` is also
the single most abused verb in a namespace like this. The mitigation is a rule the API layer
enforces rather than a convention the handlers remember:

- The config view returns **key names and fingerprints only** — `sha256:<12 hex>` of the decoded
  value, plus the byte length. Never the value.
- `secrets`-backed env entries in the session-detail DTO are rendered as
  `{"name": "GH_TOKEN", "source": "secret:ade-agent-keys", "key": "GH_TOKEN", "fingerprint": "…"}`
  and nothing else. No `valueFrom` echo.
- Reveal is an **explicit, audited** `POST /api/v1/sessions/{session}/secrets/{name}/reveal`,
  gated by the admin role, and it emits `cmxweb_actions_total{action="secret_reveal"}` plus an
  audit event. Nothing in the informer cache stores plaintext after the first decode; the reveal
  path fetches the object and discards it.
- Error shapes are checked for the leak the sibling repo names: a Kubernetes `Secret` object
  echoed back by an API-server error (`secrets "x" is forbidden`, or a 422 body containing the
  object) must be *sanitised by the handler*, not trusted to the JSON encoder's field set.

### 6.3 ConfigMap, Secret, and the freeidp CA

```yaml
# deploy/templates/10-config.yaml.tmpl — the app ConfigMap, the freeidp CA ConfigMap, and the
# auth Secret.
#
# Source of truth: docs/deployment.md §6.3 (freeidp-ca: §8.2, Open items). Rendered to
# deploy/plain-yaml/10-config.yaml by `make render`. The CA PEM is substituted from the file
# named by CMXW_FREEIDP_CA_FILE; everything else renders verbatim.
#
# cmux-manager-web-config — the app's config file.
#
# Mounted as a FILE, never envFrom'd. That is a lesson taken from this namespace: ade-sandbox
# puts file-bearing keys (`codex-config.toml`, `claude-settings.json`, `mcp.json`) into
# ConfigMaps and exports them with envFrom, and the kubelet then warns InvalidVariableNames on
# every key it cannot turn into an environment variable name. A file-bearing key must be
# mounted; a `config.yaml` key is exactly such a key.
apiVersion: v1
kind: ConfigMap
metadata:
  name: cmux-manager-web-config
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: config
data:
  config.yaml: |
    listen:
      http:  ":8080"
      https: ":8443"
      tls:
        dir:  /etc/cmxweb/tls
        cert: tls.crt
        key:  tls.key

    kube:
      namespace: ade-sandbox
      resync:    10m

    auth:
      # Precedence: CLI flag > CMXW_* env > this file > built-in default.
      #
      # WP25's first deploy moved this from `oidc` to `both`, and the reason is a live 401 rather
      # than a preference. In oidc mode the gate consults only OIDC-issued cookies:
      # auth.SessionStore.Lookup calls lookupKind(r, KindOIDC), which refuses a session whose
      # subject carries KindLocal — so the cookie POST /api/v1/login/local hands out is rejected by
      # the very mode local_enabled is meant to back up. Verified on the deployed pod: the login
      # answers 200 with a cmxweb_session cookie, and every app-group route then answers 401 with
      # that same cookie. `both` is the value auth/mode.go documents for exactly this state ("once
      # freeidp is up and the bootstrap users still exist"), and that is the state here: freeidp
      # answers discovery while its client credential for this app is still the REPLACE-ME below, so
      # the local path is the only credential that works today. The value set is
      # oidc | local | token | both | off (auth.ParseMode); the comment here used to list three of five.
      mode:            both
      local_enabled:   true        # bootstrap floor: works when freeidp is down
      # The CIDRs whose X-Forwarded-For may assert the client (audit F-03, WP41 item 6). This is the
      # value the pod must trust because of where it sits: traffic reaches the pod through the
      # ade-sandbox ingress LoadBalancer at 10.10.111.144, and the MetalLB pool serving it is
      # serv-net 10.10.111.128/25 — the LB VIP and the nodes that front it all live inside that
      # range. Without this key the binary ran on the built-in default — trust no proxy — so the
      # very header the ingress is there to set was ignored, and the login rate limit keyed on
      # whatever address the pod happened to see. A peer outside the set cannot borrow it: the
      # header is ignored and the direct peer address is the client.
      trusted_proxies: ["10.10.111.128/25"]
      oidc:
        issuer:        https://10.10.111.140
        redirect_base: https://10.10.111.144
        scopes:        ["openid", "profile", "email"]
        # freeidp's discovery document reports issuer https://10.10.111.140 even when fetched
        # over in-cluster DNS, so the expected issuer MUST be the IP form. Validating the
        # in-cluster hostname form fails every login.
        ca_file:       /etc/cmxweb/freeidp/freeidp-ca.pem
        client_id:     cmux-manager-web
        client_secret_file: /etc/cmxweb/auth/oidc-client-secret

    prometheus:
      base_url:       http://prometheus-operated.monitoring.svc.cluster.local:9090
      timeout:        5s
      # Two TTLs: data-flow.md §5's pair, stated as two numbers (WP73 / FOLLOW-UPS F31). `cache`
      # is the deprecated legacy key — it still sets both wherever cache_instant/cache_range are
      # absent, and logs a warning on every use.
      cache_instant:  15s
      cache_range:    60s

    log:
      level:  info      # debug | info | warn | error
      format: json
      audit:  true

    lease:
      dir:  /var/lib/cmxweb/leases     # v1.1
      ttl:  12h

    db:
      # The store's `db:` block (M7, WP97). The value is `memory` TODAY on purpose: store.Open's
      # postgres branch lands in WP96, and until it does, anything but memory makes Open() fail at
      # startup and the pod crash-loops. Flipping this one line to `postgres` IS the rollback lever
      # the M7 row always claimed — before WP97 the key did not exist at all and the deployed
      # binary could not select a driver.
      driver:      memory
      # The DSN arrives by PATH, not as a literal: this template is committed to git and reproduced
      # verbatim in docs/deployment.md §6.3, and the Postgres DSN carries a password. Same shape as
      # auth.oidc.client_secret_file — the path is config, the value is a Secret (§8.2: "secrets
      # are referenced by path, never by env") — filled by the `cmux-manager-web-pg-app` Secret
      # cnpg generates for the Cluster in 50-store.yaml. The volume that carries it is not mounted
      # yet; cmd/cmxweb tolerates the unreadable path while driver is memory (the DSN is inert),
      # and hard-fails on it the moment driver is postgres.
      url_file:    /etc/cmxweb/db/dsn
---
# freeidp-ca — the freeidp CA, mounted at /etc/cmxweb/freeidp for OIDC discovery and TLS
# verification. Public material, deliberately NOT folded into cmux-manager-web-auth: mixing it
# in makes the auth Secret's rotation story ("three keys, two of which are secrets") needless.
# Seeding path is undecided (freeidp repo root vs a Secret seeded from it); the content is
# fixed. `make render` substitutes CMXW_FREEIDP_CA_FILE here.
apiVersion: v1
kind: ConfigMap
metadata:
  name: freeidp-ca
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: config
data:
  freeidp-ca.pem: |
    -----BEGIN CERTIFICATE-----
    MIIBsTCCATagAwIBAgIRAIWgpkSk8e+SbS74cRUBRCgwCgYIKoZIzj0EAwMwGTEX
    MBUGA1UEAxMOZnJlZWlkcCBsYWIgQ0EwHhcNMjYxMDExMjAyMTEyWhcNMzYxMDA4
    MjAyMTEyWjAZMRcwFQYDVQQDEw5mcmVlaWRwIGxhYiBDQTB2MBAGByqGSM49AgEG
    BSuBBAAiA2IABIYIQ74ucQkZJpsfmpQtBG3iZElWwMNFog67ZnxskdkwrXO9vV1i
    RJHLHL0vkYuf8LygMvJfWBRNTSNX8dNnqlnyHygCXCsLxdyJp6qCR4l6iEDNUR3l
    NrDrdR+nVYMKUqNCMEAwDgYDVR0PAQH/BAQDAgKkMA8GA1UdEwEB/wQFMAMBAf8w
    HQYDVR0OBBYEFN1Ir9EJAJz8GA4AJnXJLLRs2XiwMAoGCCqGSM49BAMDA2kAMGYC
    MQCSgkEztNbtZ+kXD2mttH+4ocXYiGV8Zgu2I6SLsHiNQgy6J3nMgtKOehyga/am
    Mt8CMQDe48cu1HUPkvKPvB1CpHZVVe5WW87v563Hy2jhTz4my9ND89bxiRgkvWv3
    p+S/GZk=
    -----END CERTIFICATE-----
---
# cmux-manager-web-auth — the auth Secret.
#
# Key names follow the link-manager precedent (management-auth uses MGMT_USERNAME /
# MGMT_PASSWORD) rather than inventing a third convention. `admin-token` is optional and empty
# until someone creates it; the bearer path is disabled while it is empty, so the app never
# accepts `Authorization: Bearer ` against a zero-length token.
#
# WP25's deploy is the "someone": the live Secret in ade-sandbox carries a minted `cmxweb_…` token
# (its sha256 is recorded in docs/deploy-log.md) while this file keeps the empty string, because
# committing a minted credential would put a live secret in git and the render has no input for it —
# the follow-up is a CMXW_ADMIN_TOKEN render input so `make render` can carry a seeded value.
#
# `users.yaml` is the roster auth.LoadSecretData reads in preference to the admin-* pair, and it is
# the only key here that describes more than one local identity: the admin-username/admin-password
# fallback builds exactly one user, so without this file "onboarding a friend" has no representation
# at all. The second entry is the account WP25 created to exercise matrix G4 — role member, the role
# that reads everything and may mutate sessions but not config, users, or audit. Values are bcrypt
# hashes, which is what auth.Authenticate compares; the admin hash is the hash of the REPLACE-ME
# placeholder below, so nothing here is a secret the file does not already publish.
apiVersion: v1
kind: Secret
metadata:
  name: cmux-manager-web-auth
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: auth
type: Opaque
stringData:
  admin-username:      "admin"
  admin-password:      "REPLACE-ME"          # rotate: §11.3
  oidc-client-secret:  "REPLACE-ME"          # rotate: §11.4
  admin-role:          "admin"               # explicit: the code default is read-only (WP27 F-06)
  admin-token:         ""                    # optional bearer token for scripts
  users.yaml: |
    - username: admin
      display_name: ADE Sandbox Admin
      role: admin
      password_hash: "$2a$10$I9fIlJFT3ScpPUIwtNdMKO1tFGI2E4RTr1nL1gbe.mH8jw6fgdNPS"
    - username: friend
      display_name: ADE Sandbox Friend
      role: member
      password_hash: "$2a$10$K41AAKgqaj9s00nuK0BMpexNbw6hshZv1mvkq8EZx68x4RKrJS54."
```

The freeidp CA is mounted separately from the freeidp repo or a ConfigMap seeded from
`freeidp-ca.pem`; it is **not** part of this Secret, because it is public material and mixing it
in makes the Secret's rotation story ("three keys, two of which are secrets") needless.

**The prometheus block's two cache keys are the one precedence pair in the schema** (WP73 closes
FOLLOW-UPS F31). `cache_instant` and `cache_range` state data-flow.md §5's two TTLs as two numbers
— the shipped pair being 15s instant / 60s range. `cache` is the **deprecated legacy key**: it
still sets both TTLs wherever a specific key is absent, so every deploy in the field carrying
`cache: 30s` upgrades without its value changing, and any use of it logs a deprecation warning at
startup. Where a specific key **is** stated it wins its own field and `cache` fills the other;
where all three are absent the collector's own defaults — the 15s/60s pair — stand. The rule is
documented twice on purpose: here, and in `prometheusConfig`'s docblock in `cmd/cmxweb/config.go`
(`TestPrometheusCacheSetsBothTTLs` pins all four shapes).

**The `db:` block is M7's config half (WP97).** It gives the deployed binary a way to select its
store: `driver` takes `memory | postgres` (store's closed value set; `cmd/cmxweb` validates it at
parse time), and the DSN arrives via `url_file` — a path, the same shape `client_secret_file`
uses — so the password lives in the `cmux-manager-web-pg-app` Secret cnpg generates and never in
this ConfigMap or in this document. The value ships as `memory` on purpose: `store.Open()`'s
postgres branch lands in WP96, and a config selecting postgres before it does crash-loops the pod
on `ErrUnsupportedDriver`. Flipping the one line is the rollback lever — the line the M7 row
always described, which until WP97 had no key to live in.

### 6.4 Deployment

```yaml
# deploy/templates/30-deployment.yaml.tmpl — the manager Deployment.
#
# Source of truth: docs/deployment.md §6.4. Rendered to deploy/plain-yaml/30-deployment.yaml by
# `make render`; CMXW_VERSION fills the version label and CMXW_IMAGE fills the image reference —
# a tag on a PR build, the full `repo@sha256:<digest>` form on `main`
# (`make render CMXW_IMAGE=...`). Render-check gates the committed file.
#
# The cmux-manager-web manager: one pod, no volume, own ServiceAccount, own RBAC.
#
# Deployment rather than StatefulSet — see §1.1. The only persistent path is readOnlyRootFilesystem
# plus an emptyDir for /tmp, and v1.1's Postgres is external (cnpg), so there is nothing here
# that wants per-pod identity or per-pod storage.
#
# One replica (§1.2): the manager is a SPOF for itself and that is accepted; two replicas buy
# availability against a pod dying, not against the failures that matter here (a bad rollout,
# wrong RBAC), which both replicas share. RollingUpdate maxSurge 1 / maxUnavailable 0 — no PVC
# means a surge pod starts immediately and informer state rebuilds in a second or two.
#
# Two probes plus a startup probe is the deliberate difference from `open-webui`, which ships
# **no probes at all**: /readyz gates on the first informer list, so the LB never advertises a
# pod that would render an empty session list.
#
# `resources` are (recommended), not observed: the manager runs informers, streams logs over
# WebSocket, and proxies pods/exec, so the requests floor sits above link-manager's and the
# limit above open-webui's. Tune from measured container_memory_working_set_bytes, not by feel.
apiVersion: apps/v1
kind: Deployment
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: web
spec:
  replicas: 1
  revisionHistoryLimit: 5
  strategy:
    type: RollingUpdate
    rollingUpdate: {maxSurge: 1, maxUnavailable: 0}
  selector:
    matchLabels:
      app: cmux-manager-web
  template:
    metadata:
      labels:
        app: cmux-manager-web
        app.kubernetes.io/name: cmux-manager-web
        app.kubernetes.io/instance: cmux-manager-web
        app.kubernetes.io/version: "v0.1.6"
        app.kubernetes.io/part-of: ade-sandbox
        app.kubernetes.io/component: web
    spec:
      # automount off (§1.4): the kubelet-legacy token never expires and is readable by
      # anything that can exec into the pod. The token arrives via the projected volume
      # below instead — expirationSeconds 3600 and no pinned audience, both explained there;
      # §1.4's `audience: api` is the one part of that sentence WP25 had to drop.
      automountServiceAccountToken: false
      serviceAccountName: cmux-manager-web
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        fsGroup: 65532
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: cmxweb
          # Pinned by digest on `main`; by tag on a PR build. `make render` fills this in.
          # `10.10.111.134:5000/ade-sandbox/cmux-manager-web@sha256:c7b3ef38d19fb0f13f5162558c70d41415a3df77b31f85920ee633a8179660b2` is the whole image ref (registry/repo@digest) — the contract
          # §11.2 states and 30-deployment.yaml.tmpl implements. Inlining the registry
          # around a `8c7a9a61358130a7e2566c1e11544e58393d2e90c3fa6be5359a6a76437af807` placeholder — as §6.4's copy did before e04fbe8 —
          # is a second placeholder name for the same slot and renders nothing.
          image: 10.10.111.134:5000/ade-sandbox/cmux-manager-web@sha256:c7b3ef38d19fb0f13f5162558c70d41415a3df77b31f85920ee633a8179660b2
          # --auth-metrics=none is required, not optional: §6.5's ServiceMonitor carries
          # no bearerTokenSecret, so a gated /metrics answers 401 and the target reads
          # down while the app is healthy (the CmuxManagerScrapeDown cause). It is safe
          # only because the scrape lands on the ClusterIP Service, never on the
          # LoadBalancer (§6.5, observability §1.1) — it keeps the metrics surface off
          # the LAN without handing Prometheus a bearer token.
          args: ["serve", "--config", "/etc/cmxweb/config/config.yaml", "--auth-metrics=none"]
          ports:
            - {name: http,    containerPort: 8080, protocol: TCP}
            - {name: https,   containerPort: 8443, protocol: TCP}
          env:
            # Explicit rather than the kubelet default, because automount is off (§1.4).
            - name: CMXW_KUBE_NAMESPACE
              valueFrom: {fieldRef: {fieldPath: metadata.namespace}}
            # M9 (WP104): the managed namespace *set*. Operators widen it by hand — a comma-
            # separated list, e.g. "ade-sandbox,ade-team-two" — once each namespace carries the
            # RoleBinding 00-rbac.yaml ships and the manager's provisioner grant covers. Unset or
            # empty, kube.Config.Normalize folds CMXW_KUBE_NAMESPACE's own value in and the set is
            # exactly the single namespace above: the pre-M9 behaviour, byte-identical.
            - name: CMXW_KUBE_NAMESPACES
              value: "ade-sandbox"
            - name: CMXW_KUBE_API
              value: https://kubernetes.default.svc
            - name: CMXW_KUBE_TOKEN_FILE
              value: /var/run/cmxweb/kube/token
            - name: CMXW_KUBE_CA_FILE
              value: /var/run/cmxweb/kube/ca.crt
          volumeMounts:
            - {name: config, mountPath: /etc/cmxweb/config,  readOnly: true}
            - {name: auth,   mountPath: /etc/cmxweb/auth,    readOnly: true}
            - {name: tls,    mountPath: /etc/cmxweb/tls,     readOnly: true}
            - {name: freeidp-ca, mountPath: /etc/cmxweb/freeidp, readOnly: true}
            - {name: kube-api,   mountPath: /var/run/cmxweb/kube, readOnly: true}
            - {name: tmp, mountPath: /tmp}
          resources:
            requests: {cpu: 100m, memory: 256Mi}
            limits:   {cpu: "1",  memory: 512Mi}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: [ALL]}
          # httpGet, never exec: the image is distroless and has no shell (§3). These two
          # paths are always open regardless of --auth, because the kubelet sends no
          # Authorization header and a gated probe is a broken pod.
          livenessProbe:
            httpGet: {path: /healthz, port: 8080}
            initialDelaySeconds: 5
            periodSeconds: 20
            failureThreshold: 3
          readinessProbe:
            httpGet: {path: /readyz, port: 8080}
            initialDelaySeconds: 3
            periodSeconds: 10
            # Must exceed store.DefaultPingTimeout (2s). /readyz gates on the datastore since M7,
            # and a ping that takes 1-2s used to answer 200 *after* kubelet had already timed out
            # at its own 1s default -- the pod left the Service while the process was healthy.
            timeoutSeconds: 3
            # /readyz is not Ready until the informers have listed at least once, so a slow
            # first sync keeps the pod out of the Service rather than serving an empty page.
            failureThreshold: 6
          startupProbe:
            httpGet: {path: /readyz, port: 8080}
            periodSeconds: 5
            # Same handler as the readiness probe, so the same rule applies: the probe timeout has
            # to outlast the handler's own 2s store-ping budget.
            timeoutSeconds: 3
            failureThreshold: 24
      volumes:
        - name: config
          configMap: {name: cmux-manager-web-config, items: [{key: config.yaml, path: config.yaml}]}
        - name: auth
          secret:
            secretName: cmux-manager-web-auth
            defaultMode: 0400
        - name: tls
          secret: {secretName: cmux-manager-web-tls, defaultMode: 0400}
        - name: freeidp-ca
          configMap: {name: freeidp-ca, items: [{key: freeidp-ca.pem, path: freeidp-ca.pem}]}
        - name: kube-api
          projected:
            defaultMode: 0400
            sources:
              # No `audience:` here, and WP25's first deploy is the reason. With §1.4's
              # `audience: api` the kubelet mints a token whose only aud is "api"; k3s's
              # kube-apiserver accepts `https://kubernetes.default.svc.cluster.local` and `k3s`,
              # so that token is correctly signed and still refused — every informer gets
              # `failed to list *v1.Pod: Unauthorized`, the pod never syncs a cache, /readyz stays
              # false, and the CrashLoopBackOff reads like an RBAC bug from outside. (RBAC bugs
              # answer 403 Forbidden; 401 is authentication, which is why the Role was not the
              # problem.) Omitting the field makes the kubelet ask the serving API server for its
              # own audience, which is right on k3s and on upstream kube alike.
              - serviceAccountToken:
                  path: token
                  expirationSeconds: 3600
              - configMap: {name: kube-root-ca.crt, items: [{key: ca.crt, path: ca.crt}]}
        - name: tmp
          emptyDir: {}
```

The one env key M9 (WP104) added is `CMXW_KUBE_NAMESPACES` — the managed set, comma-separated,
shipped here as the degenerate single value. Each managed namespace must carry the RoleBinding
§6.2's triangle describes, and the manager's provisioner grant (§6.2) is what admits the next one.
Unset or empty, `kube.Config.Normalize` folds `CMXW_KUBE_NAMESPACE`'s own value in and the set is
exactly the single namespace above: the pre-M9 behaviour, byte-identical. The key is the whole
rollback lever — unsetting it is the rollback.

Two probes plus a startup probe is the deliberate difference from `open-webui`, which ships **no
probes at all** and pays for it: its pod is Ready the instant the container starts, so a slow
Redis connect or a failed DB handshake is invisible to the Service. `open-webui` gets away with
it because nothing depends on its endpoints for routing decisions that matter. `cmxweb` does —
`/readyz` gates on the first informer list, so the LB never advertises a pod that would render an
empty session list.

`resources` are `(recommended)`, not observed. `link-manager` runs at `50m/64Mi → 100m/128Mi`,
which is right for a service that serves one page. The manager runs informers, streams logs over
WebSocket, and proxies `pods/exec`, so the requests floor is set above link-manager's and the
limit is set above `open-webui`'s `500m/2Gi`. Expect the limit to be the binding constraint on
the first heavy log tail; adjust from measured `container_memory_working_set_bytes`, not by feel.

### 6.5 Services and the Certificate

```yaml
# deploy/templates/20-service.yaml.tmpl — the front-door LoadBalancer Service, the metrics
# ClusterIP Service, and the TLS Certificate.
#
# Source of truth: docs/deployment.md §6.5 (pool: docs/architecture.md §8). Rendered to
# deploy/plain-yaml/20-service.yaml by `make render`; the Certificate's IP SAN comes from
# CMXW_LB_IP, filled from the previous release's `kubectl get svc` output
# (deployment.md §6.5 / Open items).
#
# Two Services, on purpose.
#
#   cmux-manager-web          type LoadBalancer — the front door. Publishes 443 (TLS) and
#                             80 (redirect). MetalLB pulls 10.10.111.128/25 from pool serv-net.
#   cmux-manager-web-metrics  type ClusterIP — the scrape target for Prometheus.
#
# Splitting them is what makes --auth-metrics=none safe. A single LoadBalancer publishing both
# 8080 and 8443 would put the unauthenticated metrics surface on the LAN at 10.10.111.1xx, and
# the metrics are exactly what an attacker wants for recon: session names, pod names, action
# counts, auth-failure counts. The scrape does NOT need the LB — Prometheus resolves the
# ClusterIP and kube-proxy routes to the pod IP:8080 either way. So the LB carries the browser
# and the ClusterIP carries the scraper, and no token is held on either side.
#
# Neither Service pins spec.externalIPs. The reference repo does exactly that
# (ORCA_PAIRING_ADDRESS: 10.10.111.138 as a literal in the StatefulSet) and it is the known
# wart: an IP in a manifest survives neither a pool change nor a renumber. The manager
# DISCOVERS its own address from /status/loadBalancer/ingress at startup and renders any
# pairing address it writes into a session from that value instead of a literal.
#
# spec.loadBalancerIP is a separate question and WP25's first deploy is what settled it. The
# Certificate below renders its IP SAN from CMXW_LB_IP, and §6.5 + scripts/render-manifests.py
# both named 10.10.111.143 for this app. A LoadBalancer that only *documents* its address gets
# whatever MetalLB's auto-assign hands out, and the first apply proved the documented address was
# never ours to take: 10.10.111.143 belongs to svc/pgsi in namespace pgsi, so the pool gave this
# Service 10.10.111.144 and the certificate (SAN .143) disagreed with the address (.144) before a
# browser ever connected. Requesting the address is what makes the render input load-bearing — the
# Service asks for the same value the Certificate is drawn from, so the two cannot drift again —
# and it is also how §6.5's "filled from the previous release's `kubectl get svc`" rule stops being
# a comment: the value the render takes is now the value the Service insists on.
#
# The field itself is deprecated upstream (its meaning varies per implementation), which is why
# MetalLB's own annotation is the other half of the answer: the pool annotation above is what the
# live Service carries, and k3s's MetalLB honours spec.loadBalancerIP alongside it.
apiVersion: v1
kind: Service
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: web
  annotations:
    metallb.io/ip-allocated-from-pool: "serv-net"
spec:
  type: LoadBalancer
  loadBalancerIP: "10.10.111.144"
  selector: {app: cmux-manager-web}
  ports:
    - {name: http,  port: 80,  targetPort: http,  protocol: TCP}
    - {name: https, port: 443, targetPort: https, protocol: TCP}
---
# The scrape target. Its labels are written out in full rather than shared with the LB
# Service above because the component value differs: this is the only object carrying
# `app.kubernetes.io/component: metrics`, and it is what the ServiceMonitor's selector
# matches (observability.md §2.2, trap 2).
apiVersion: v1
kind: Service
metadata:
  name: cmux-manager-web-metrics
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: metrics
spec:
  type: ClusterIP
  selector: {app: cmux-manager-web}
  ports:
    - {name: metrics, port: 8080, targetPort: http, protocol: TCP}
---
# Certificate for the manager, signed by the cluster's only ClusterIssuer.
#
# freeidp-selfsigned is the ONLY ClusterIssuer in the cluster — spec: {selfSigned: {}},
# Ready=True. There is no ACME resolver and no external CA, so this certificate is
# self-signed and every browser will say so (§7).
#
# The IP SAN is what makes it work at the address people actually type. The DNS SANs make it
# work in-cluster. cert-manager renews before expiry; the app watches the mounted files and
# reloads its TLS listener (§7.3) — a listener that loads the cert once at boot serves a stale
# certificate for up to a full renewal period after every renewal.
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: cmux-manager-web-tls
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: web
spec:
  secretName: cmux-manager-web-tls
  issuerRef: {group: cert-manager.io, kind: ClusterIssuer, name: freeidp-selfsigned}
  privateKey: {algorithm: ECDSA, size: 384, rotationPolicy: Always}
  dnsNames:
    - cmux-manager-web.ade-sandbox.svc
    - cmux-manager-web.ade-sandbox.svc.cluster.local
    - cmux-manager-web.ade-sandbox
  ipAddresses:
    - 10.10.111.144        # placeholder: the LB IP once assigned; filled from the previous
                       # release's `kubectl get svc` output (deployment.md §6.5 / Open items)
```

The `ipAddresses` entry cannot be known at authoring time — the IP is assigned by MetalLB after
the Service exists. The template carries a placeholder and `scripts/render-manifests.py` takes
`CMXW_LB_IP` as an input, filled from the previous release's `kubectl get svc` output. A missing
IP SAN is the failure worth naming: the browser warns on the IP even when everything else is
right, and the warning looks like a cert problem rather than a manifest problem.

### 6.6 Monitoring: the ServiceMonitor and the PrometheusRule

The ServiceMonitor is the scrape entry for the cluster's Prometheus. It selects the *metrics*
Service from §6.5 — `app.kubernetes.io/component: metrics`, the ClusterIP rather than the
LoadBalancer — and scrapes port `metrics` at `/metrics` every 30 seconds. No token rides the
scrape: `--auth-metrics=none` (§6.5) means the metrics surface carries no credential, which is
the whole reason the two Services are split. The one label that decides whether any of this
works at all is `release: prom-operator`, carried by both objects below: the Prometheus CR's
`serviceMonitorSelector` is `{matchLabels: {release: prom-operator}}`, so a ServiceMonitor that
carries only the house label set applies cleanly, looks correct, and is never selected — a
silent failure with no event and no error. This is also where the `monitoring` component value
in §6.1's enum comes from.

The PrometheusRule is the alerting half: six alerts in four groups. Two are critical —
`CmuxManagerScrapeDown` and `CmuxRegistryBlobMismatch` — because they are observability or
integrity failures that hide every other signal; the rest are per-session degradations a human
can triage. The thresholds are starting points, not tuned values, and the `for: 0m` counters
mark point facts rather than trends — they should fire on the first observation. The detailed
source of truth for the two objects is [observability.md](observability.md) §2.2 and §7; this
section embeds the rendered file because the gate grades manifests→docs, and a manifest the doc
never shows was the one blind spot the gate could not see until the coverage direction landed
in wave 24. The block below is a true copy under the same rule as §6.2–§6.5.

```yaml
# deploy/templates/40-monitoring.yaml.tmpl — ServiceMonitor and PrometheusRule.
#
# Source of truth: docs/observability.md §2.2 (ServiceMonitor) and §7 (PrometheusRule).
# Rendered to deploy/plain-yaml/40-monitoring.yaml by `make render`.
#
# A PodMonitor exists as an alternative shape (observability.md §2.3) — right if the target
# must survive the Service being replaced — but its selector caveat is unverified, so the
# ServiceMonitor is the shipped object and the PodMonitor is not carried here.
#
# Both objects carry the house label set (deployment.md §6.1) PLUS `release: prom-operator`.
#
# ServiceMonitor for the cmux-manager-web scrape target.
#
# Three things this file has to get right, in order of how quietly they fail:
#
#   1. `release: prom-operator` in metadata.labels. The Prometheus CR's
#      serviceMonitorSelector is {matchLabels: {release: prom-operator}}. A ServiceMonitor
#      without it is applied, looks correct, and is never selected. Silent — no event, no error.
#      (serviceMonitorNamespaceSelector is {}, so the NAMESPACE is not the problem; the label is.)
#   2. spec.selector matching the *metrics* Service's labels, i.e.
#      app.kubernetes.io/component: metrics — the ClusterIP Service from
#      [deployment §6.5], not the LoadBalancer. Selecting the LB Service would make the scrape
#      go through MetalLB for no reason.
#   3. endpoints.port naming the Service port called `metrics`, and path /metrics.
#
# No bearerTokenSecret and no authorization block: the app runs --auth-metrics=none (§1.1), so
# the scrape carries no credential. If --auth-metrics ever moves to `token`, add
# bearerTokenSecret: {name: cmux-manager-web-auth, key: admin-token} and the operator needs read
# access to that Secret — which is the cost the flag split exists to avoid.
#
# honorLabels is left at its default (false), which matters more here than it looks: the
# operator attaches a `namespace` target label from the Service, and the app's own families also
# carry a `namespace` label. With honorLabels false the scrape-time label loses, so the app's
# value survives — and it survives *correctly*, because the app's value comes from the object it
# is watching rather than from wherever the scrape landed. The two agree today and keep agreeing
# when plan.md 3.6 widens scope past ade-sandbox.
#
# No relabelling. The app exports no container_* or kube_* families, so there is nothing to
# strip; the operator already supplies job, namespace, pod, service and endpoint.
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    release: prom-operator
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: monitoring
spec:
  namespaceSelector:
    matchNames: ["ade-sandbox"]
  selector:
    matchLabels:
      app.kubernetes.io/component: metrics
  endpoints:
    - port: metrics
      path: /metrics
      scheme: http
      interval: 30s
      scrapeTimeout: 10s
      honorLabels: false
---
# PrometheusRule for cmux-manager-web.
#
# Six alerts, each chosen because it is actionable by the person who owns the sandboxes rather
# than by whoever owns Prometheus:
#
#   CmuxSessionNotReady      a session is down and nobody has noticed
#   CmuxManagerScrapeDown    the thing that watches the sandboxes stopped being watched
#   CmuxExecFailures         the web terminal is broken — a UX failure with an RBAC-shaped cause
#   CmuxAuthFailureSpike     freeidp is down, or someone is guessing passwords
#   CmuxLeaseExpiringSoon    a WS-PTY session is about to lose its credential (v1.1)
#   CmuxRegistryBlobMismatch the local registry's in-memory blob-descriptor cache is lying
#                            ([deployment §9.2]) — the alert that turns a silent push failure
#                            into a page
#
# severity: warning on all but CmuxManagerScrapeDown and CmuxRegistryBlobMismatch. Rationale:
# the first two mean an *observability or integrity* failure that hides every other signal, so
# they are critical; the rest are per-session degradations that a human can triage.
apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    release: prom-operator
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: monitoring
spec:
  groups:
    - name: cmux-manager-web.sessions
      rules:
        - alert: CmuxSessionNotReady
          expr: cmxweb_session_ready == 0
          for: 5m
          labels: {severity: warning}
          annotations:
            summary: 'Session {{ $labels.session }} ({{ $labels.runtime }}) has been not-ready for 5m'
            description: 'Pod on node {{ $labels.node }}. Cross-check kube_pod_status_phase — if the app says 0 restarts and kube_pod_container_status_restarts_total disagrees, the informer is stale.'
        - alert: CmuxSessionRestartStorm
          expr: increase(cmxweb_session_restarts[30m]) > 3
          for: 0m
          labels: {severity: warning}
          annotations:
            summary: '{{ $labels.session }} restarted more than 3 times in 30m'

    - name: cmux-manager-web.manager
      rules:
        - alert: CmuxManagerScrapeDown
          expr: up{job="cmux-manager-web"} == 0
          for: 3m
          labels: {severity: critical}
          annotations:
            summary: 'Prometheus lost cmx-manager-web'
            description: 'The manager is either down or --auth-metrics is rejecting the scrape. If the pod is Running, suspect the auth flag: a gated /metrics answers 401 and the target goes down without the app being unhealthy.'
        - alert: CmuxManagerPrometheusQueriesFailing
          expr: |
            sum(rate(cmxweb_prometheus_query_errors_total[10m]))
              / sum(rate(cmxweb_http_requests_total{route_group="app"}[10m])) > 0.5
          for: 10m
          labels: {severity: warning}
          annotations:
            summary: 'Over half of API requests are failing on a Prometheus query'
            description: 'The manager should be degrading to no-charts. If it is not, the error path is leaking into the request path — see observability.md §5.1.'

    - name: cmux-manager-web.actions
      rules:
        - alert: CmuxExecFailures
          expr: sum by (session) (rate(cmxweb_exec_duration_seconds_count{result!="ok"}[15m])) > 0
          for: 10m
          labels: {severity: warning}
          annotations:
            summary: 'Web terminal execs are failing on {{ $labels.session }}'
            description: 'Usually RBAC (pods/exec create missing or revoked) or the session pod is not Running. Check the audit events with result=denied.'
        - alert: CmuxAuthFailureSpike
          expr: |
            sum(rate(cmxweb_auth_events_total{result!="success"}[10m])) > 0.5
              and
            sum(rate(cmxweb_auth_events_total[10m])) > 0
          for: 10m
          labels: {severity: warning}
          annotations:
            summary: 'Auth failures above 30/min for 10m'
            description: 'freeidp unreachable, the OIDC client secret was rotated without a manager restart, or someone is guessing. mode=local points at the second; mode=oidc with result=denied and no local failures points at the first.'

    - name: cmux-manager-web.leases
      rules:
        - alert: CmuxLeaseExpiringSoon
          expr: min(cmxweb_lease_seconds_remaining) < 900
          for: 5m
          labels: {severity: warning}
          annotations:
            summary: 'A lease has under 15 minutes left'
            description: 'WS-PTY session {{ $labels.session }} loses its credential at expiry unless the manager reissued it. If cmxweb_leases_active is not rising, the issuer is not running.'

    - name: cmux-manager-web.registry
      rules:
        - alert: CmuxRegistryBlobMismatch
          expr: increase(cmxweb_registry_blob_mismatch_total[1h]) > 0
          for: 0m
          labels: {severity: critical}
          annotations:
            summary: 'Registry {{ $labels.registry }} answered a HEAD with a size the blob does not have'
            description: 'The in-memory blob-descriptor cache is stale. A push may have exited 0 having published nothing recoverable. Run the verification loop in deployment.md §9.4, delete the registry pod explicitly (rollout restart deadlocks on the RWO PVC), and re-push.'

# The rate thresholds (> 0.5, > 3, > 0) are starting points, not tuned values (assumed). They
# are set to fire on a handful of events per window so the first week is spent learning the
# real distribution rather than silencing noise. `for: 0m` on the two counters that represent a
# *point* fact — a restart storm, a blob mismatch — rather than a trend; those should fire on
# the first observation and the alert is the record.
```
### 6.7 The store: the CloudNativePG Cluster

The `Cluster` is the M7 object — the manager's own Postgres. It is the only manifest here whose
API group is cluster-scoped (`postgresql.cnpg.io/v1`) while still living namespaced in
`ade-sandbox`: the app's RBAC is namespaced there, and the namespaced Role is `*.* [*]`, so
`create clusters.postgresql.cnpg.io` was permitted before this file existed. Sizing is
deliberately minimal, because [architecture.md §6](architecture.md) pins the shape — `Cluster` +
`bootstrap.initdb` + the generated `<name>-pg-app` Secret, consumed by `secretKeyRef` — and pins
no numbers: one instance, 5Gi, single-writer by construction. `storageClass: iscsi-ext4` is
written explicitly because it is the one StorageClass this identity can prove — the class
`freeidp-pg`'s PVCs provision on. What would make it grow: `instances: 2` plus `enablePDB` the
moment the lease issuer cannot tolerate a failover window; more storage the moment the audit
table's retention is set by data rather than by guesswork.

The name is `cmux-manager-web-pg`: the app's `cmux-manager-web-*` object naming, plus the `-pg`
suffix of the siblings it pattern-matches (`freeidp-pg`, `open-webui-pg`) — and since cnpg names
the app Secret `<cluster>-app`, that name makes architecture.md's "`<name>-pg-app` Secret"
literally true. Two fields carry the non-obvious weight. `spec.imageName` is a literal in the
template, not a render placeholder — the five placeholders are app-release inputs and a Postgres
image is not one — and the value was verified, not guessed: ghcr.io's tag list for
`cloudnative-pg/postgresql` includes `17`, and its index digest resolves to
`sha256:70664ebc…`, byte-identical to the digest the live `freeidp-pg` cluster pins. The digest
is pinned for the same discipline as the app image on `main`: a future retag of `17` cannot move
this cluster under it. `component: store` is the seventh value of §6.1's component enum — the
way `metrics` was added when §6.5 split the scrape Service. Monitoring is left at operator
defaults: nothing scrapes this DB yet, and the first alert that earns a PrometheusRule group
brings the ServiceMonitor with it. The block below is a true copy under the same rule as
§6.2–§6.6.

```yaml
# deploy/templates/50-store.yaml.tmpl — the cnpg Cluster for the manager's own Postgres.
#
# Source of truth: plan.md §9 (M7) and docs/architecture.md §6 — "v1.1 adds Postgres via
# CloudNativePG … a Cluster with bootstrap.initdb, and the generated <name>-pg-app Secret
# (username/password/dbname) wired by secretKeyRef." Rendered to deploy/plain-yaml/50-store.yaml
# by `make render`.
#
# The name: cmux-manager-web-pg. The app's objects are named cmux-manager-web-*; the `-pg`
# suffix follows the two clusters architecture.md §6 names as the precedent — freeidp-pg and
# open-webui-pg. The suffix also makes architecture.md's sentence literally true: cnpg
# generates `<cluster>-app`, so a Cluster named cmux-manager-web-pg yields exactly the
# `<name>-pg-app` Secret that section says the app consumes.
#
# spec.imageName is a LITERAL, and deliberately not a render placeholder: render-manifests.py
# substitutes exactly five placeholders (VERSION, IMAGE, IMAGE_DIGEST, LB_IP, FREEIDP_CA_PEM)
# and all five are app-release inputs. A Postgres image is not one, so it is written here and
# render-check reproduces it. The registry cannot be asked either: the cluster-scoped
# clusterimagecatalogs.postgresql.cnpg.io that would supply a default is Forbidden to
# system:serviceaccount:ade-sandbox:cmux-dev, and the operator Deployment's
# OPERATOR_IMAGE_NAME is the operator's own image, not a Postgres one. So the value was
# verified to exist, not guessed: ghcr.io's tag list for cloudnative-pg/postgresql includes
# `17`, and the OCI index digest of `17` is sha256:70664ebc… — byte-identical to the digest
# the live freeidp-pg Cluster pins. Proven twice: once against the registry, once against
# the workload this cluster will sit beside. The digest pin also means a future retag of
# `17` cannot move this cluster under it — the same discipline as the app image on main.
#
# Namespace: ade-sandbox, hardcoded like every other template — there is no namespace
# placeholder. The `databases` namespace exists and is empty, but M7 is the manager's OWN
# store and the app's RBAC is namespaced there; the namespaced Role is *.* [*], so
# `create clusters.postgresql.cnpg.io` in ade-sandbox is already permitted.
#
# Sizing is deliberately minimal, because architecture.md §6 specifies no numbers: ONE
# instance, 5Gi. This is the manager's audit/config/lease DB, single-writer by construction —
# not the fleet datastore freeidp-pg (two instances) backs. storageClass is written
# explicitly as iscsi-ext4 because that is the one class provable from this identity — the
# class freeidp-pg's PVCs actually provision on. What would make it grow: instances 2 plus
# enablePDB the moment the lease issuer cannot tolerate a failover window; more storage the
# moment the audit table's retention is set by data rather than by guesswork.
#
# bootstrap.initdb: database and owner cmux_manager_web — underscores per Postgres convention,
# and the name is WP96's schema contract: the three tables M8–M10 all read. encoding and
# locale follow freeidp-pg: UTF8, C collation.
#
# The house label set (deployment.md §6.1) carries `component: store` — the seventh value the
# enum has grown, the same way `metrics` was added when §6.5 split the scrape Service. And
# monitoring is left at operator defaults: no PodMonitor, no custom queries. Nothing scrapes
# this DB yet; a ServiceMonitor comes with the first alert that earns a group.
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: cmux-manager-web-pg
  namespace: ade-sandbox
  labels:
    app: cmux-manager-web
    app.kubernetes.io/name: cmux-manager-web
    app.kubernetes.io/instance: cmux-manager-web
    app.kubernetes.io/version: "v0.1.6"
    app.kubernetes.io/part-of: ade-sandbox
    app.kubernetes.io/component: store
spec:
  imageName: ghcr.io/cloudnative-pg/postgresql:17@sha256:70664ebcfa1100361b5bdc28bbf06fdbe08db2dc4ad7bd14de33c5e05fe8ea8e
  description: cmux-manager-web's own store — audit log, config history/diffs, leases (M7)
  instances: 1
  storage:
    storageClass: iscsi-ext4
    size: 5Gi
  bootstrap:
    initdb:
      database: cmux_manager_web
      owner: cmux_manager_web
      encoding: UTF8
      localeCType: C
      localeCollate: C
```


---

## 7. TLS

### 7.1 The self-signed reality

There is exactly one ClusterIssuer, `freeidp-selfsigned`, `spec: {selfSigned: {}}`, Ready=True.
**No ACME, no Let's Encrypt, no external CA.** Namespaced `certificates` are readable; the
`clusterissuer` resource is readable cluster-wide. So TLS on the manager means: a self-signed
certificate, renewed by cert-manager, trusted by whatever is told to trust it.

The app therefore serves **two listeners**: `:8080` HTTP and `:8443` HTTPS from the mounted
`cmux-manager-web-tls` Secret. Port `:8080` answers `/healthz`, `/readyz` and `/metrics`
directly and 308-redirects everything else to `https://`.

The redirect target has one subtlety worth writing down, because the two ingress paths reach the
container on the *same* port. The LoadBalancer maps `80 → 8080`; the metrics ClusterIP maps
`8080 → 8080`; kubelet probes hit `8080` too. The container cannot tell them apart by its own
listen port. So the redirect is derived from the **`Host` header**: take the hostname, strip any
port, and emit `https://<hostname>/` with no port. On the LB path that is correct because the LB
publishes 443; on the in-cluster path it is correct because the Service the browser would use is
`cmux-manager-web.ade-sandbox.svc` on 443. The rule that would *not* work is "append `:8443` when
the request arrived on 8080" — the container has no such signal.

The three always-open paths are the same three that make the probes work (§6.4) — the redirect must
not fire on them, or the kubelet's probe follows it and the pod never goes Ready.

### 7.2 Trusting it

| Audience | What happens | Fix |
|---|---|---|
| A person on the LAN, first visit | Browser interstitial (`NET::ERR_CERT_AUTHORITY_INVALID`) | Click through once per host, per profile. It recurs on cert renewal only if the profile caches the exception |
| A person who wants it clean | Install the CA once | The **freeidp repo ships `freeidp-ca.pem` at its root**; import it into the OS/browser trust store. This is the "trust the freeidp CA once" option and it covers freeidp *and* the manager with one import |
| The app itself talking to freeidp | `oidc.ca_file` → `/etc/cmxweb/freeidp/freeidp-ca.pem` | Already wired in §6.3. Go's default `https://10.10.111.140` would fail the chain, so the CA file is not optional |
| Prometheus scraping `:8080` | Plain HTTP on the ClusterIP | No TLS involved on the scrape path at all |

The self-signed cert is the right answer here rather than a wart to apologise for, because the
alternative — a real CA — needs either an ACME resolver against a public domain the cluster does
not have, or an internal CA nobody has stood up. Both are cluster-level projects, not app-level
ones.

### 7.3 The v2 alternative

Put the manager behind the cluster's **rev-proxy** (already in the registry as `rev-proxy` and
`rev-proxy-importer`, with jobs `ai-api-gateway/rev-proxy-direct` and `rev-proxy-service` in
Prometheus) or a real ingress hostname, the way `link-manager` does it: an Ingress
`link-manager-ingress`, class `<none>`, host `links.company.com`, port 80, sitting *beside* its
LoadBalancer. Under a hostname with a real certificate, the redirect is clean, the browser warning
disappears, and the IP-SAN question in §6.5 stops mattering. Record it as the v2 exposure option;
do not build it now, because there is no usable Gateway in any listable namespace today.

---

## 8. Config & secrets wiring

### 8.1 Precedence

**CLI flags > `CMXW_*` environment > `config.yaml` > built-in defaults.** This is the documented
convention carried over from the sibling (`R11.8`), and each level earns its place: flags for a
one-off `kubectl run` override, env for the manifest, the file for everything an operator edits
without rebuilding, defaults for the thing nobody set.

Env names are `CMXW_` + the upper-snake path of the key, with `_` replacing `.`:

| Key in `config.yaml` | Env var |
|---|---|
| `listen.http` | `CMXW_LISTEN_HTTP` |
| `auth.mode` | `CMXW_AUTH_MODE` |
| `auth.trusted_proxies` | `CMXW_AUTH_TRUSTED_PROXIES` |
| `auth.oidc.issuer` | `CMXW_AUTH_OIDC_ISSUER` |
| `kube.namespace` | `CMXW_KUBE_NAMESPACE` |
| `kube.namespaces` | `CMXW_KUBE_NAMESPACES` |
| `prometheus.base_url` | `CMXW_PROMETHEUS_BASE_URL` |
| `log.level` | `CMXW_LOG_LEVEL` |
| `lease.ttl` | `CMXW_LEASE_TTL` |
| `db.driver` | `CMXW_DB_DRIVER` |
| `db.url_file` | `CMXW_DB_URL_FILE` |

A list-valued key takes its env form as the comma-separated list:
`CMXW_AUTH_TRUSTED_PROXIES="10.10.111.128/25,192.0.2.0/24"`, and M9's `CMXW_KUBE_NAMESPACES` is
the second such key (§6.2's triangle). `kube.namespaces` is never required: its default is
`kube.namespace`'s own value, so unsetting it degenerates the managed set back to the one
namespace — M9's rollback lever. A credential-bearing key names its
*path* in env, never its value: `CMXW_DB_URL_FILE` sets the path to the DSN file, and there is no
`CMXW_DB_URL` — §8.2's rule ("secrets are referenced by path, never by env") applied at this layer.

### 8.2 Which key lives where

| Key | Home | Why there |
|---|---|---|
| `listen.*`, `log.level`, `log.format`, `prometheus.*`, `lease.ttl`, `db.driver` | ConfigMap `cmux-manager-web-config` | Operator-editable, not sensitive, benefits from `kubectl edit` |
| `auth.oidc.issuer`, `auth.oidc.client_id`, `auth.oidc.scopes`, `auth.local_enabled` | ConfigMap | Public configuration. The issuer must be the IP form `https://10.10.111.140` |
| `auth.oidc.client_secret_file`, `db.url_file` | ConfigMap (a *path*) | The path is config; the value is a Secret |
| `admin-username`, `admin-password`, `oidc-client-secret`, `admin-token` | Secret `cmux-manager-web-auth` | Credentials |
| `freeidp-ca.pem` | ConfigMap `freeidp-ca` | Public material; shared with anything else that talks to freeidp |
| `kube.token`, `kube.ca.crt` | Projected volume | Per-pod, 1-hour bound (§1.4) |

Rules that keep the two from blurring:

- **The ConfigMap is never `envFrom`'d.** It has exactly one key, `config.yaml`, and it is mounted
  with an explicit `items:` entry. `envFrom` on a file-bearing key is what produces the kubelet's
  `InvalidVariableNames` warning, and this namespace already has the exhibit: `ade-agent-files`
  carries `codex-config.toml`, `claude-settings.json` and `mcp.json` as ConfigMap keys.
- **Secrets are referenced by path, never by env.** Every credential is a `secret:` volume mount
  read with `defaultMode: 0400`, and the config file names the path. An env-borne password is
  visible in `kubectl describe pod`, in `/proc/<pid>/environ` to anything with `SYS_PTRACE`, and
  in every crash-dump tool that reads the pod spec. A file at mode `0400` owned by uid 65532 is
  readable only by the process.
- **An empty Secret key disables its feature.** `admin-token: ""` means the bearer path is off.
  The alternative — omit the key — makes the app's behaviour depend on which keys happen to exist,
  and `secretKeyRef` with `optional: false` would block the pod instead of degrading.

---

## 9. Build & publish from inside the sandbox

### 9.1 There is no build tooling in the pod

Verified by absence: `docker`, `podman`, `buildah`, `kaniko`, `buildctl`, `nerdctl`, `crane`,
`skopeo`, `oras` are **all** absent from `cmux-dev-0`. `/usr/local/bin` holds only `bun`, `cmux`,
`cmux-entrypoint.sh`, `cmuxd-remote`, `gh`, `helm`, `kubectl`. Go 1.26.8 is present.

So the build path is the **`kaniko-builds` skill**: a Job created through the Kubernetes API,
running `gcr.io/kaniko-project/executor:v1.24.0` (pinned), which reads the Dockerfile, executes
the stages in a userspace container, and pushes straight to the registry. `scripts/kaniko-build.sh`
renders the Job and `kubectl apply`s it:

```bash
#!/usr/bin/env bash
# scripts/kaniko-build.sh — build and push cmxweb from inside the sandbox.
#
# Why a Job and not a CLI: nothing in the pod can build an image (§9.1), and kaniko is the only
# build tool in this cluster that needs neither a daemon nor a privileged node agent. The Job
# talks to 10.10.111.134:5000 directly over plain HTTP.
#
# --snapshot-mode=redo is required when the build context comes off the RWO workspace PVC: the
# default `fs` mode reads the whole tree into memory, and the workspace is tens of gigabytes.
#
# The pod is pinned to cmux-dev-0's node because the context lives on a ReadWriteOnce PVC that
# is only attached there. That pin is a BUILD constraint; it must not appear in the runtime
# Deployment (§6.4 has no nodeSelector).
set -euo pipefail

NODE="${NODE:-um760-1}"
REGISTRY="${REGISTRY:-10.10.111.134:5000}"
REPO="${REPO:-ade-sandbox/cmux-manager-web}"
TAG="${TAG:-dev}"
VERSION="${VERSION:-$(git describe --tags --always --dirty)}"
COMMIT="${COMMIT:-$(git rev-parse HEAD)}"          # full SHA, never --short (sha-check)
KANIKO_IMAGE="${KANIKO_IMAGE:-gcr.io/kaniko-project/executor:v1.24.0}"

cat <<YAML | kubectl apply -f -
apiVersion: batch/v1
kind: Job
metadata:
  name: cmxweb-kaniko-${TAG}
  namespace: ade-sandbox
spec:
  backoffLimit: 2
  ttlSecondsAfterFinished: 600
  template:
    spec:
      restartPolicy: Never
      nodeName: ${NODE}
      containers:
        - name: executor
          image: ${KANIKO_IMAGE}
          args:
            - "--dockerfile=Dockerfile"
            - "--context=dir:///workspace/src"
            - "--destination=${REGISTRY}/${REPO}:${TAG}"
            - "--label=org.opencontainers.image.revision=${COMMIT}"
            - "--label=org.opencontainers.image.version=${VERSION}"
            - "--snapshot-mode=redo"
            - "--single-snapshot"
          env:
            - {name: TARGETOS,   value: linux}
            - {name: TARGETARCH, value: amd64}
            - {name: VERSION,    value: "${VERSION}"}
            - {name: COMMIT,     value: "${COMMIT}"}
          volumeMounts:
            - {name: src, mountPath: /workspace/src, readOnly: true}
            # kaniko writes its cache and layers here; the default /cache is a volume it
            # creates itself, which needs a dynamic PV. Point it at the workspace instead.
            - {name: cache, mountPath: /cache}
      volumes:
        - name: src
          persistentVolumeClaim: {claimName: workspace-cmux-dev-0}
        - name: cache
          persistentVolumeClaim: {claimName: workspace-cmux-dev-0, subPath: kaniko-cache}
YAML
```

`--single-snapshot` matters for reproducibility: without it the tree can change mid-build and the
pushed layers are a blend of two states. `--compression-level` defaults to best; the resulting
static binary plus an embedded SPA lands the image in the low tens of megabytes either way.

### 9.2 The registry lies about blobs it has lost

**Documented failure mode, verified.** The registry at `10.10.111.134:5000` runs
`storage.cache.blobdescriptor: inmemory`. If blob *data* is removed underneath it — a
`garbage-collect`, or a push that died on a full disk — then:

```
HEAD /v2/<repo>/blobs/sha256:<digest>   →  200 OK, Content-Length: <the original size>
```

…for a blob that is gone. `buildx` trusts the `200`, skips the upload (it believes the blob is
already mounted), pushes the manifest, and **exits 0 having published nothing recoverable**. The
manifest points at a missing blob. Pulls then fail with:

```
short read: expected 4194304 bytes but got 0
```

The trap is that the *push* looks successful. The only signal is the pull.

### 9.3 The `ReadWriteOnce` restart deadlock

The registry's backing PVC is `ReadWriteOnce`. If you try the obvious recovery —
`kubectl -n <registry-ns> rollout restart deploy/local-registry` — the new pod is scheduled
alongside the old one, both want the same RWO volume, and the rollout **deadlocks**: the old pod
never terminates (it holds the volume, and a `RollingUpdate` will not remove it until the new one
is Ready), the new pod sits in `Pending`. You must delete the old pod explicitly:

```bash
REG_NS=<registry-namespace>            # the ns holding deploy/local-registry
kubectl -n "$REG_NS" get deploy local-registry -o jsonpath='{.spec.template.spec.volumes[*].persistentVolumeClaim.claimName}{"\n"}'
kubectl -n "$REG_NS" delete pod -l app=local-registry --wait=true   # NOT rollout restart
kubectl -n "$REG_NS" wait --for=condition=Ready pod -l app=local-registry --timeout=180s
```

The same shape applies to any RWO-backed pod in this cluster with `strategy: RollingUpdate` and
`maxSurge > 0`; it is not specific to the registry, but the registry is where it bites.

### 9.4 Verifying a published blob

Before believing a push, check the blob the *way a pull does* — a ranged read, not a `HEAD`:

```bash
REPO=ade-sandbox/cmux-manager-web
REG=10.10.111.134:5000
ACCEPT='Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'

# 1. Manifest: does it resolve, and what digests does it name?
curl -sfL "http://$REG/v2/$REPO/manifests/dev" -H "$ACCEPT" -o /tmp/manifest.json

# 2. Config blob + every layer blob, read for real rather than asked about.
#    `size_download` is what the registry actually sent; head_len is what it claimed.
python3 - <<'PY' > /tmp/digests.txt
import json
m = json.load(open('/tmp/manifest.json'))
print(m['config']['digest'])
for l in m.get('layers', []):
    print(l['digest'])
PY

while read -r d; do
  head_len=$(curl -sI  "http://$REG/v2/$REPO/blobs/$d" \
             | tr -d '\r' | awk 'tolower($1) ~ /^content-length/ {gsub("\r",""); print $2}')
  got=$(curl -sL -o /dev/null -w '%{size_download}' "http://$REG/v2/$REPO/blobs/$d")
  [ "$head_len" = "$got" ] && verdict=ok || verdict="MISMATCH (claimed $head_len, got $got)"
  printf '%s  %s\n' "$d" "$verdict"
done < /tmp/digests.txt
```

**Why `ACCEPT` names two media types in one header, measured 2026-12-22.** Asking for *one* at a
time is the trap. `HEAD /v2/<repo>/manifests/v0.1.4` with
`Accept: application/vnd.docker.distribution.manifest.v2+json` alone returns **404** on an image
that is there, because kaniko pushes a single-arch *OCI image manifest*, not a Docker one and not
an index; the registry's 404 body says so plainly —
`{"errors":[{"code":"MANIFEST_UNKNOWN","message":"OCI manifest found, but accept header does not
support OCI manifests"}]}` — but a script that only reads the status code records "no such tag".
`application/vnd.oci.image.index.v1+json` alone 404s for the same reason (there is no index), and
so does `*/*`, which is the surprising one: this registry will not negotiate a wildcard. Only the
exact OCI manifest type resolves, which is why the command above sends both types together instead
of picking one. The same session hit this four times on a healthy tag before reading the body, and
the second time it was mistaken for a failed push.

No `crane`, `skopeo` or `oras` in the pod, so the manifest comes from `curl` (step 1) or from
whatever the kaniko Job left in the workspace. A full `GET` returning `0` bytes while `HEAD` claims
a size **is** the lying-cache signature: delete the registry pod per §9.3, let it come back clean,
re-push, and re-run this loop — the loop is the only thing that distinguishes a real push from a
successful-looking one. Clearing the blob-descriptor cache is
**not repo-scoped** — the `inmemory` cache is per-registry-process, so every image in the catalog
loses its cache entries at once and the first push of each of them after the restart re-uploads.

---

## 10. Apply order

Ordering constraints and the failure each one prevents.

| # | Object | Prevents |
|---|---|---|
| 1 | `ServiceAccount cmux-manager-web` | The Deployment referencing a ServiceAccount that does not exist. The pod stays in `CreateContainerConfigError` with `serviceaccount "cmux-manager-web" not found` and no container is ever created |
| 2 | `Role cmux-manager-web` | The RoleBinding's `roleRef` dangling. `kubectl apply` accepts it; the pod starts and every API call 403s, which reads as an app bug rather than a missing Role |
| 3 | `RoleBinding cmux-manager-web` | The inverse of #2: an identity with no permissions. Same symptom as #1 — 403s that look like an RBAC-proxy or informer bug |
| 4 | `ConfigMap cmux-manager-web-config` | The `configMap` volume missing → `MountVolume.SetUp failed`, pod `Pending`, and `args: --config /etc/cmxweb/config/config.yaml` pointing at nothing |
| 5 | `Secret cmux-manager-web-auth` | Same `MountVolume` failure for the auth mount; the app cannot start in either mode |
| 6 | `ConfigMap freeidp-ca` | The TLS/OIDC CA mount missing. `FailedMount`, and OIDC discovery fails the chain in a way that looks like a freeidp outage |
| 7 | **`Certificate cmux-manager-web-tls`** — and wait for `status.ready=True` | The `tls` volume references `cmux-manager-web-tls`, which **cert-manager creates**, not `kubectl apply`. Applied together with the Deployment, the first pod mounts a Secret that does not exist yet. It self-heals in seconds, but you get a `Pending` pod and a confusing event as the record of it |
| 8 | **`Service cmux-manager-web`** — before the workload | See below |
| 9 | `Service cmux-manager-web-metrics` | Prometheus has no target until it does; harmless either way, so it can go before or after #8 |
| 10 | `Deployment cmux-manager-web` | — |

**Why the Service precedes the workload.** The reference repo's Orca advertises its pairing
address at startup and needs the LoadBalancer IP already assigned when it does; the StatefulSet
hardcodes `ORCA_PAIRING_ADDRESS: 10.10.111.138` to paper over exactly that ordering problem, and
it is the wart §6.5 names. Apply the Service first, MetalLB assigns the IP, and by the time any
pod starts the address exists and can be *discovered* rather than guessed. A LoadBalancer with no
endpoints is a fine state — MetalLB announces it, connections refuse rather than black-hole. The
same reasoning is what lets the manager render its own address instead of hardcoding one, which is
the difference between this manifest and the one it is fixing.

**Why #7 comes before #10 and #8 is allowed after it.** #7 is a hard dependency (a volume that
cannot be set up blocks container creation). #8 is a soft one (an endpoint-less Service does not
block anything). Where they conflict, #7 wins — so the sequence applies the Certificate, waits for
Ready, then applies both Services and the Deployment.

```bash
# As the cluster-admin operator — 00-rbac.yaml's ClusterRoles need cluster-admin (§10.1 below):
kubectl apply -f deploy/plain-yaml/00-rbac.yaml          # SA, ClusterRoles, RoleBinding(s)
# As the deploy identity — everything below is the workload half:
kubectl apply -f deploy/plain-yaml/10-config.yaml        # both ConfigMaps + the auth Secret
kubectl -n ade-sandbox wait --for=condition=Ready \
  certificate/cmux-manager-web-tls --timeout=120s         # cert-manager sets this
kubectl apply -f deploy/plain-yaml/20-service.yaml       # LB first: the IP must exist
kubectl -n ade-sandbox get svc cmux-manager-web \
  -o jsonpath='{.status.loadBalancer.ingress[0].ip}{"\n"}'   # record it; feeds §6.5's IP SAN
kubectl apply -f deploy/plain-yaml/30-deployment.yaml
```

**`make deploy` automates this sequence for whatever the identity in use may apply** — one
`kubectl apply -f` per file in the order the table numbers them, the Certificate wait between the Services and the
workload, and a summary of which files landed and which did not (`DEPLOY_DRY_RUN=1` runs it
against `--dry-run=server`). The block above is the manual route and is still the right one for a
single file. Two differences from it are deliberate: the Certificate is applied *inside*
`20-service.yaml`, so the wait that this table places before the Service is placed after it — the
constraint that matters is Certificate-Ready-before-Deployment, and on a first install the wait
cannot precede the object it waits for. And a file that fails does not stop the ones after it,
because an operator needs to know which half landed; the target still exits non-zero.

**`make deploy` decides per document what it can do, and says so with the API's own words.**
The logic is `scripts/deploy.sh`, graded by `make deploy-test` (`scripts/test_deploy.sh`, F142).
Before applying anything it dry-runs the document against the server, and the answer decides:

| The dry-run says | `make deploy` does |
|---|---|
| it would succeed | **applies the document for real** — including `00-rbac.yaml`, on a context whose credentials may grant it |
| `Forbidden` / 403 | **excludes it** and prints the API's own message, whose `{APIGroups: … Resources: … Verbs: …}` lines name the permissions the document grants that this caller does not hold. The exit code is unaffected: the exit code is about the workload |
| anything else — a validation error, `field is immutable`, a dangling `roleRef` | **fails the run.** Not a principal mismatch, so not laundered into an exclusion |

There is no skip list and no filename comparison anywhere in the target: any manifest this identity
cannot apply is handled by the same rule, so a future one needs no second hardcoded case. The
dry-run is per *file*, deliberately not per object, because of §10.2's whole-file rule — what is
per-document is the answer, and kubectl's own error names the object it refused.

**The detection is a dry-run and not `kubectl auth can-i`, which is a measured finding rather than
a style choice.** On this cluster, 2026-12-27, as `system:serviceaccount:ade-sandbox:cmux-dev`:

```bash
$ kubectl auth can-i create clusterroles.rbac.authorization.k8s.io
yes                                        # <- object-level: TRUE, and it misleads
$ kubectl apply --dry-run=server -f deploy/plain-yaml/00-rbac.yaml
Error from server (Forbidden): … is attempting to grant RBAC permissions not currently held:
{APIGroups:[""], Resources:["configmaps"], Verbs:["get" "list" "watch"]}
…
```

Object-level `create` really is allowed. What rejects the document is the API's
**privilege-escalation check on its contents** — a role may not grant permissions the caller does
not itself hold — and `can-i` answers from object-level rules only (F141). A `can-i`-based detection
would conclude "this identity can apply the RBAC", proceed, and fail. A server dry-run is the
real authorization decision, so it is the only honest test; `scripts/test_deploy.sh` grades both
directions so the next person who reaches for `can-i` meets a red test instead.

After the loop the target still probes for the cluster-scoped documents and prints a WARNING
naming them on every run until they exist — a report of the post-state, not the detection. The
workload exit code stays about the workload. `make deploy-rbac` is unchanged and remains the
operator's route for the RBAC half: one apply of the whole file, non-zero on failure, run as the
operator. It is not detection-driven on purpose — its job is to *be* the principal, and a target
that quietly excludes its own reason for existing would prove nothing.

`DEPLOY_RBAC_REQUIRED=1` keeps its meaning, narrowed to the half only a person can decide: detection
answers *capability*, the flag states *policy* — "this deploy is expected to leave the RBAC half
converged". With it set, a document the authorizer excluded fails the run; on a context that can
apply it the flag is a no-op, because there is nothing to exclude. The combination F135 measured —
the flag set under a namespace-scoped identity — still exits 1, and the suite grades that case by
name. The one change: under `DEPLOY_DRY_RUN=1` the post-state probe is reported but not graded,
because nothing was written and grading the cluster's prior state would grade a claim the target
never made.

What `make deploy-rbac` will not do is migrate a `RoleBinding` whose `roleRef` has drifted — no
target will, because `roleRef` is immutable and replacing the live object to force it would swap
the running app's permissions for a green exit code. When the apply fails on `field is immutable`
that is the drift, and the decision is a person's: `kubectl -n ade-sandbox replace --force -f
deploy/plain-yaml/00-rbac.yaml`, or delete the binding and re-apply, once you have confirmed the
ClusterRole it will point at exists.

### 10.1 Who runs what, with which identity

On **this** cluster the deploy has two halves and two principals, and no single identity here can
do both (F135). The split is a measurement about this cluster's credentials — `wp-deploy-sa` turned
it into a target, and `wp-deploy-detect` (F142) turned the assertion into a question the cluster
answers, so the target no longer *encodes* the split, it *observes* it:

| Half | Files | Who applies them | Identity | Exit code means |
|---|---|---|---|---|
| Workload | `10-config`, `20-service`, `30-deployment`, `40-monitoring`, `50-store` | `make deploy`, always | the deploy identity — on this box `system:serviceaccount:ade-sandbox:cmux-dev`, namespace-scoped | `0` = the workload converged; non-zero = it did not (including the Certificate wait, which stops the sequence) |
| RBAC | `00-rbac.yaml` (SA + three ClusterRoles + two ClusterRoleBindings + the RoleBinding) | `make deploy` **when the dry-run says the authorizer allows it**; otherwise excluded and reported, with `make deploy-rbac` as the operator's route | whichever identity is in the kubeconfig | unchanged — the workload's |

Why the split exists here, measured rather than assumed: the build host's identity is rejected with
`"attempting to grant RBAC permissions not currently held"` on every ClusterRole in the file
(`kubectl apply --dry-run=server -f deploy/plain-yaml/00-rbac.yaml`, 2026-12-27), the
`clusterrolebindings … not found` errors that follow are a *cascade* of that rejection, and the
`RoleBinding cmux-manager-web` additionally cannot be migrated by apply at all because its live
`roleRef` points at `Role/cmux-manager-web` while the manifest points at
`ClusterRole/cmux-manager-web-namespaced` — which does not exist in the cluster. An operator
with cluster-admin set these roles up; this environment deliberately does not.

So: a script or CI gate runs `make deploy` and relies on `0` meaning *workload converged*, in
either world. The RBAC gap is reported on every run — a WARNING block listing the absent
cluster-scoped documents, plus the excluded file's own Forbidden message — and never silently
absorbed, but it does not flip the exit code, because the exit code is about the workload.
`DEPLOY_RBAC_REQUIRED=1` makes an excluded document a failure.

### 10.2 The RBAC step, and the drift inside the file

`00-rbac.yaml` is one file on purpose: `scripts/render-manifests.py` maps one template to one
plain-yaml file by basename, and all three kustomizations list files by name, so splitting the
cluster-scoped documents into their own file would force an edit to every kustomization into the
blast radius. The cost is that the file mixes principals' work: its ServiceAccount and RoleBinding
are namespace-scoped, its three ClusterRoles and two ClusterRoleBindings are not. Both targets that
touch it — `make deploy` and `make deploy-rbac` — apply the whole file in one `kubectl apply`, and
neither will apply a subset: a partial file would leave a half-changed principal set behind, which
is worse than either half.

That rule is also why `make deploy`'s detection is per file rather than per object. It dry-runs the
file as a unit, so it can only ever say "this identity may or may not apply `00-rbac.yaml`", never
"apply the ServiceAccount and skip the ClusterRoles". What *is* per-document is the answer: when
the dry-run is refused, kubectl's own error names the object that tripped the authorizer, and that
is what gets printed — which is how an operator learns that it was
`clusterroles "cmux-manager-web-namespaced"` and not, say, the ServiceAccount.

On a drifted cluster `make deploy-rbac` fails on the parts it cannot change and names them. That
failure is the honest output for a namespace-scoped identity, and for the operator it is the
migration decision of §10's tail, not a bug to chase. `make deploy` classifies the same failure
(`field is immutable`) as a **real failure and exits non-zero** rather than as an excluded
document — an immutable `roleRef` is not a permission question, and no apply can migrate one, so
silently excluding it would hide a cluster that needs a person (F128 residual 2, F142).

---

## 11. Runbook

### 11.1 Roll the manager

Restart on the digest already pinned — no manifest change, fresh pods. The Deployment is
`cmux-manager-web`, which is what every manifest in `deploy/` renders; there is no `cmxweb`
Deployment or Service to name:

```bash
kubectl -n ade-sandbox rollout restart deploy/cmux-manager-web
kubectl -n ade-sandbox rollout status deploy/cmux-manager-web --timeout=120s
```

To move the version — the normal path, because the Deployment pins a **digest**, not a tag
(§3's rationale: the registry has a mutable tag space and a documented lying-cache failure, so a
tag in a manifest is a promise the registry can break). The sequence below is the whole route, and
the **order of the middle two steps is not the order the names suggest**:

```bash
# 1. Build. TAG defaults to `git describe --tags --always --dirty` — the same string the binary is
#    stamped with — so the Job is named after the tree it built (`cmxweb-kaniko-v0.1.6-167-g05fcb76`)
#    and a second build can never collide with a finished one, because a Job's spec.template is
#    immutable (F127). An explicit TAG is still the release form: `make push-local TAG=v0.1.1`.
make push-local                       # §9.1; prints sha256:… and the next four commands
DIGEST=<paste the sha256:… it printed>   # or recover it by hand, below

# 2. Render, and KEEP the inputs. render-check re-renders with whatever it is given and then
#    grades against COMMITTED state, so a bare `make render-check` here would overwrite this
#    render with the Makefile's defaults and the commit that follows would find nothing to stage
#    (F129 trap 1). Hence render → commit → render-check, not render → render-check → commit
#    (trap 2).
IMG=10.10.111.134:5000/ade-sandbox/cmux-manager-web
make render CMXW_IMAGE=$IMG CMXW_IMAGE_DIGEST=$DIGEST
git add -A && git commit -m "roll: pin <digest>"

# 3. Grade, deploy, verify — the same inputs to render-check.
make render-check CMXW_IMAGE=$IMG CMXW_IMAGE_DIGEST=$DIGEST
make deploy        # every manifest it is allowed to apply, one file at a time in §10's order;
                   # exit 0 = workload converged. Each document is dry-run first and the answer
                   # decides: applied, excluded (reported with the API's own message), or failed
                   # (§10). DEPLOY_DRY_RUN=1 to see it without writing anything.
make verify        # the running binary's build_info against the rendered manifest
```

`make push-local` prints steps 2–4 itself with the digest filled in, which is the short route
through this sequence. **That hint is graded by running the target, not by reading it** —
`make push-local-test` (`scripts/test_push_local_hint.sh`, F143) runs `make push-local` against a
stub `kubectl` and asserts the eight hint lines come out as eight lines with no folded `echo`
token in any of them. The hint printed literal `echo`es for one roll because every continuation
line must end `; \` and not `\` alone, and neither shell suite saw it: both stub `kubectl` around
`scripts/*.sh`, and neither ever ran a Makefile recipe.

Recovering the digest by hand, if the target's copy is gone: kaniko
writes `Pushed <registry>/<repo>@sha256:<hex>`, so the delimiter between the repository and the
digest is an `@`, not whitespace — a sed that accepts only whitespace matches nothing and reports
"no digest parsed" from a build that pushed cleanly.

```bash
DIGEST=$(kubectl -n ade-sandbox logs "job/cmxweb-kaniko-$(git describe --tags --always --dirty)" \
         | sed -n 's/.*[[:space:]@]\(sha256:[0-9a-f]\{64\}\).*/\1/p' | tail -1)
test ${#DIGEST} -eq 71 || { echo "no digest parsed from the kaniko log"; exit 1; }
```

Run that **before** step 2's commit: the Job is named after the commit that was built, and
committing the render moves `HEAD`. (When the image is built on the dev machine instead —
`make image` — the equivalent is `docker buildx imagetools inspect <repo>:<tag>`.)

The digest is committed back into `deploy/plain-yaml/`, which is why `render-check` exists: a
roll done by hand without re-rendering leaves the *manifest* on the old digest while
`CHANGELOG.md` claims the new one.

Three things this runbook does not promise, each of which cost a step in the 2026-12-26 roll and
is recorded in [FOLLOW-UPS](FOLLOW-UPS.md) as F127–F129:

- **`make deploy` applies what this identity is allowed to apply, and reports the rest in the
  API's own words**, one file at a time in §10's order; its exit code means *workload converged*,
  nothing more. Each document is dry-run against the server first, and the answer decides: allowed
  → applied for real; `Forbidden` → excluded and reported, with the `{APIGroups: … Verbs: …}` lines
  naming the permissions it grants that this caller does not hold; anything else → a real failure
  (F142). On this box that excludes `00-rbac.yaml` — the build host's identity is rejected with
  "attempting to grant RBAC permissions not currently held" on every ClusterRole — so the RBAC
  half stays the operator's step, `make deploy-rbac`, run as cluster-admin; on a context that does
  hold it, `make deploy` applies the file itself and there is nothing to run twice. The gap is still
  reported on every run: a WARNING naming the absent cluster-scoped documents, until they exist
  (F135). The test is a server dry-run and **not** `kubectl auth can-i`, which answers from
  object-level rules only and says `yes` for exactly this document (§10). Nothing silently
  migrates a `RoleBinding` whose `roleRef` has drifted — `roleRef` is immutable, so no apply can,
  and `make deploy` exits non-zero on it rather than excluding it (§10.2).
- **`make verify` accepts a `git describe` suffix.** A dogfood roll's binary reports
  `v0.1.6-158-gd5f3f91` while the manifest says `v0.1.6`, and that is a pass — the rule is that
  `vX.Y.Z-<commits>-g<sha>` satisfies a manifest reading `vX.Y.Z`. A release must match exactly,
  and a `-dirty` build fails.
- **`make render-check` will not overwrite a render it cannot reproduce.** If `deploy/plain-yaml`
  is dirty and the render changes it, the tree is restored and the target fails naming the
  inputs. That is the guard against the silent revert; the price is that a hand edit in
  `deploy/plain-yaml` has to be committed or reconciled before `render-check` will run.

### 11.2 Pin to a digest

`30-deployment.yaml.tmpl` carries `image: __IMAGE__`. Pin once, by digest, and thereafter the
tag is documentation:

```bash
kubectl -n ade-sandbox patch deploy cmux-manager-web --type=json \
  -p='[{"op":"replace","path":"/spec/template/spec/containers/0/image","value":"10.10.111.134:5000/ade-sandbox/cmux-manager-web@sha256:<digest>"}]'
```

Verify what is actually running — the binary reports its own stamped commit, and `cmxweb_build_info`
exposes the same pair to Prometheus ([observability](observability.md#1-the-self-metrics-surface)):

```bash
kubectl -n ade-sandbox exec deploy/cmux-manager-web -- /usr/local/bin/cmxweb version
# (distroless: no shell, so use the binary directly — kubectl exec needs no shell)
```

### 11.3 Rotate the admin credential

```bash
# Read the current value FIRST. This is not reconnaissance: it becomes the `before` field of the
# audit event ([observability §6.2](observability.md#62-audit-events)), and the audit record is
# the only copy of the old password that exists after the patch. Nothing else backs up Secret.
kubectl -n ade-sandbox get secret cmux-manager-web-auth -o jsonpath='{.data.admin-password}' | base64 -d
PW=$(openssl rand -base64 33)
kubectl -n ade-sandbox patch secret cmux-manager-web-auth --type=merge \
  -p "$(printf '{"stringData":{"admin-password":"%s"}}' "$PW")"
kubectl -n ade-sandbox rollout restart deploy/cmux-manager-web
```

The first step prints a live credential to the terminal *and into your shell history*, which is
the whole cost of a recoverable `before` field — worth paying once per rotation, not worth
avoiding by writing the old value to a file. The restart is not cosmetic. A `secretKeyRef`- or file-mounted secret *does* update on disk
(eventually, on the kubelet's sync period), but the app reads it once at startup into memory and
`local_enabled` credentials are verified against that in-memory copy. Without the restart, the old
password keeps working for up to the sync period and the two answers differ depending on which pod
you hit — the classic split-brain credential rotation. Same procedure for `oidc-client-secret`.

### 11.4 Rotate the OIDC client secret

**As of 2026-12-20 there is no `cmux-manager-web` client in this freeidp to rotate.** Verified
against the database rather than against this document:

```bash
kubectl -n freeidp exec freeidp-pg-1 -c postgres -- psql -U postgres -d freeidp \
  -Atc "select id from clients where id ilike '%cmux%' or id ilike '%manager%'"
```

**State as of 2026-12-22:** the row exists — `clients` carries
`cmux-manager-web | cmux manager web | confidential | client_secret_basic`, created 2026-12-21, and the
`freeidp-admin | freeidp operator bootstrap | confidential` row that gates the management API was created
the same day. Browser login reaches the app with a real code; the request then fails at F58, which is a
bug in this repo, not a freeidp blocker. Everything below this line is the 2026-12-20 derivation, kept
because the section's value is the derivation and a reader needs to know which facts were true when.

At that point the query above returned zero rows, out of 27 clients. The `redirect_uris` value this
section carried — `https://10.10.111.143/oidc/callback` — matched nothing on the freeidp side on either
the host or the path, and the `invalid_client` the app received at `/authorize` was correct behaviour
rather than a bad credential: the row did not exist. The row freeidp would create, agreed with the
freeidp session on 2026-12-20, was `client_type='public'`, `token_endpoint_auth_method='none'`,
`consent_mode='explicit'`, `id_token_signed_response_alg='ES256'`, with `redirect_uris` set to
`https://10.10.111.144/login/callback` and `https://cmux-manager-web.ade-sandbox.svc/login/callback`.
It was to flip to `confidential` + `client_secret_basic` on 2026-12-23, pegged to the deploy of a build
containing `1476dbc` — which v0.1.2 is, so the peg was already satisfied and the date was the binding
constraint. Creating it looked blocked on freeidp's own admin path, not on a decision here: `/admin`
needs a token carrying `freeidp.admin`, minting that token needs a client that already holds it, the only
holder in this cluster is the public `freeidp-console` (so it cannot do a `client_credentials` grant),
and `freeidp-admin` had not been bootstrapped yet. That blocker ended on 2026-12-21; the sentence that
recorded it is filed as F59 rather than deleted.

Two routes, both valid against this freeidp once the row exists:

```bash
# Route 1: the CRD. Authoritative, survives a freeidp restart.
kubectl -n freeidp get oauthclients.freeidp.io cmux-manager-web -o yaml
kubectl -n freeidp edit oauthclients.freeidp.io cmux-manager-web     # client_secret
```

```bash
# Route 2: RFC 7591 dynamic registration. POST /register needs scope freeidp.register,
# and TLS is self-signed, so this needs the CA.
curl -sSk --cacert freeidp-ca.pem \
  -H 'Content-Type: application/json' \
  -d '{"client_name":"cmux-manager-web",
       "redirect_uris":["https://10.10.111.144/login/callback",
                       "https://cmux-manager-web.ade-sandbox.svc/login/callback"],
       "token_endpoint_auth_method":"client_secret_basic","grant_types":["authorization_code","refresh_token"],
       "response_types":["code"]}' \
  https://10.10.111.140/register
```

`client_secret_basic`, not `client_secret_post`. This document said `post` while the code sent
neither form: `Exchange` posted `client_id` in the form body with **no secret at all**, because
`auth.OIDCConfig` had no `ClientSecret` field to read — the credential the manifest mounted was
dead config, and the app behaved as a public client whatever this page claimed. `Exchange` now
calls `SetBasicAuth(client_id, client_secret)` and drops `client_id` from the body when it does,
which is the `basic` shape; with no secret configured it sends `client_id` alone and authenticates
as `none`. The rule is send-the-secret-iff-one-is-configured, and it is
what lets freeidp move this row from `public`/`none` to `confidential`/`client_secret_basic`
without a coordinated release: freeidp rejects a `none` client that presents a secret *and* a
`confidential` client that presents none, so the conditional is correct in both row states instead
of correct-today.

Then write the new secret into `cmux-manager-web-auth` and restart per §11.3. Register a
*second* client, cut over, and delete the old one if you want zero downtime — freeidp's
`response_types_supported: [code]` and `code_challenge_methods_supported: [S256]` mean the cutover
is a redirect-URI change plus a secret change, and nothing in the PKCE flow depends on which
client issued it.

### 11.5 Scale to 0 — what survives and what resets

```bash
kubectl -n ade-sandbox scale statefulset cmux-dev --replicas=0
```

| Survives | Resets |
|---|---|
| `workspace-cmux-dev-0`, the 120Gi `iscsi-ext4` PVC — **not deleted**, and nothing deletes it on STS scale-down | `$HOME` outside the workspace mount: any package installed into `/usr/local`, any `~/.bashrc` edit outside a mounted ConfigMap |
| The StatefulSet object and its spec | Running `cmuxd-remote` / `orca` processes; the LoadBalancer keeps its IP but has no endpoints |
| Every Secret and ConfigMap in `ade-sandbox` | In-pod tmp state, `/tmp`, and any lease file written under a non-PVC path (v1.1) |
| `cmux-dev`'s ServiceAccount token | The `kubectl exec` session and any open xterm.js terminal |

Scale-to-0 **keeps the PVC**; deleting the StatefulSet **does not delete the PVC either** —
`persistentVolumeClaimRetentionPolicy` defaults to `Retain`/`Retain` for both `whenDeleted` and
`whenScaled` when unset. Which is precisely why §12's hazard is not symmetric with intuition: the
PVC usually outlives everything that references it, and only its *own* deletion triggers
`reclaimPolicy: Delete`.

Wake it with `--replicas=1`. Expect the pod to land on a different node than before —
`cmux-dev-0` was on `um760-1`, `orca-dev-0` on `k8s-ctrl`, and an RWO iscsi volume re-attaches
wherever the scheduler puts the pod.

### 11.6 `ssh-keygen -R` after a sandbox pod replacement

The reference repo's manual step list includes removing the stale host key after a rollout, and
the entry is written in the bracketed-port form:

```bash
ssh-keygen -R '[10.10.111.139]:2222'
```

**Both halves of that syntax are load-bearing.** `ssh-keygen` keys `known_hosts` entries by
`[hostname]:port`, so dropping the brackets (`ssh-keygen -R 10.10.111.139:2222`) matches nothing
and `known_hosts` still holds the old key — the next connection fails with
`REMOTE HOST IDENTIFICATION HAS CHANGED`. And the brackets **must be quoted**: unquoted, the shell
treats `[...]` as a pathname-expansion character class, and depending on the shell and the
directory it either expands to something else entirely or errors. Single quotes, always. When the
manager runs this for the user after a roll, it must build the argument as
`ssh-keygen -R '[<ip>]:<port>'` with the quotes intact — a naive `exec` with a slice array drops
them and reproduces the original bug through the UI.

---

## 12. Teardown

### 12.1 What is safe to delete

| Object | Safe? | Note |
|---|---|---|
| `deploy/cmxweb`, `svc/cmxweb`, `svc/cmxweb-metrics` | Yes | The manager owns no volume. `kubectl delete -f deploy/plain-yaml/` removes all of it |
| `Role` / `RoleBinding` / `ServiceAccount cmux-manager-web` | Yes | Nothing else references them |
| ConfigMap + Secret `cmux-manager-web-*` | Yes | Owned entirely by this project |
| `Certificate cmux-manager-web-tls` + Secret of the same name | Yes | Deleting the Certificate deletes the Secret; cert-manager recreates both on re-apply |
| `deploy/grafana/` dashboard, the `ServiceMonitor` | Yes | Both are additive |

### 12.2 What is not

| Object | Why |
|---|---|
| **`pvc/workspace-cmux-dev-0`** | `reclaimPolicy: Delete`, 120Gi, `~/workspace` — **a careless `kubectl delete pvc` wipes a developer's entire workspace, immediately and irreversibly.** `allowVolumeExpansion: true` says nothing about safety |
| `pvc/workspace-orca-dev-0` | Same, 120Gi |
| `secret/ade-agent-keys`, `cmux-ssh-key`, `cmux-ssh-host-key` | Not the manager's, but the manager *patches* `cmux-ssh-key` (§6.2), so a teardown that deletes the manager and the keys together takes out the sandboxes' access too |
| `configmap/ade-agent-env`, `ade-agent-files`, `claude-*` | Mounted into the session pods by the reference repo |
| `svc/cmux` (`10.10.111.139`), `svc/orca` (`10.10.111.138`) | The pairing endpoints. Deleting them releases two MetalLB addresses back to `serv-net` |
| `statefulset/cmux-dev`, `statefulset/orca-dev` | The sandboxes themselves. Deleting them leaves the PVCs orphaned-but-intact |

### 12.3 The design consequence

A management UI that can delete things is the reason the teardown hazard above is *new* rather
than merely long-standing. Two rules follow, and they are requirements on the app rather than
notes for an operator:

1. **The manager must have no path to `delete pvc` at all.** Not gated by role — absent. The RBAC
   Role in §6.2 grants `persistentvolumeclaims: [get list watch]` and no `delete`, which is why
   the app *cannot* do it even if the handler is written by accident. The destructive verbs it
   holds are `pods/exec create`, `pods delete`, `statefulsets patch/update`,
   `statefulsets/scale`, `secrets patch/update`. Note that `pods delete` and
   `secrets patch/update` are each individually dangerous — a `pods delete` on a *wrong*
   namespace is recoverable (the StatefulSet recreates it) and a `secrets patch` on
   `ade-agent-keys` is not obviously so — so the Role is namespaced to `ade-sandbox` and no
   cluster-wide grant exists to widen it by mistake.
2. **The UI must name the resource it is about to destroy.** Restart and roll are reversible by
   definition. `scale 0` and `secret patch` are reversible only if you know what the value was.
   So the confirmation step shows the session name, the runtime, the PVC name and size, the
   current spec digest, and requires the resource name typed back for the non-reversible verbs —
   the same affordance the `kubectl`-adjacent tools converge on, and the one [ux](ux.md) should
   specify per-verb rather than per-dialog. And the audit event (§12 of
   [observability](observability.md#6-telemetry-beyond-metrics)) records the *pre-change* value,
   not just the fact of the change, so a bad rotation is recoverable from the log rather than
   from backup.

The corollary worth writing down: `reclaimPolicy: Delete` is correct for the sandboxes — you want
the volume gone when the sandbox is deliberately removed — and it is *dangerous* exactly when
someone removes the sandbox by accident. The policy is right and the UI is the guard rail. Do not
"fix" it by switching the StorageClass to `Retain`; switch the UI's expectations.

---

## Open items

| Item | State |
|---|---|
| Pin the three Dockerfile digests against this repo's build date | **Resolved** — pinned as OCI index digests; `.github/renovate.json` (`pinDigests: true`, dockerfile + regex managers) owns the refreshes on a weekly schedule, CI re-runs the gate set per PR. The `TODO(M2)` marker is cleared. |
| `CMXW_LB_IP` for the Certificate's `ipAddresses` SAN | **Resolved** — the Service exists; the MetalLB-assigned address is `10.10.111.144` (`Makefile`'s `CMXW_LB_IP`, confirmed against the live `kubectl get svc`). |
| `freeidp-ca` ConfigMap — seed from the freeidp repo root or from a Secret | **Resolved** — the repo renders the `freeidp-ca` ConfigMap from `deploy/freeidp-ca.pem` into `deploy/plain-yaml/10-config.yaml` (`make render`), mounted at `/etc/cmxweb/freeidp`; it is deliberately not folded into the auth Secret (public material). |
| Resource requests/limits in §6.4 | `(recommended)` — tune from measured `container_memory_working_set_bytes` after the first heavy log tail |
| `chart/` + `index.yaml` GitHub-Pages packaging | Deferred; the sibling repo's path, worth it only when profiles exist |
| Rev-proxy / real ingress hostname as the v2 exposure | Recorded in §7.3, not built |
| HA (2 replicas) and the leader-election question for the lease issuer | v1.1 |
| `statefulsetpvcretentionPolicy` on the session StatefulSets | Currently unset (defaults to `Retain`/`Retain`); a deliberate `Delete` policy is a sandbox-lifecycle decision the reference repo owns, not this one |