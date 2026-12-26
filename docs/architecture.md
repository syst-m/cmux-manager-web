# Architecture

Status: **draft for review** · Last updated: 2026-12-17 · Related: [plan](plan.md) · [data-flow](data-flow.md) · [deployment](deployment.md)

---

## 1. Shape

```
                         ┌──────────────────────────────────────────┐
   browser (desktop)     │  SPA  React 19.3 + TS + Vite 8           │
   browser (mobile) ───► │  built to web/dist, committed, embedded  │
                         │  via go:embed — served by the Go binary  │
                         └───────────────────┬──────────────────────┘
                                             │  same origin, same port
                         ┌───────────────────▼──────────────────────┐
                         │  cmxweb  (single Go binary, Go 1.27)     │
                         │                                          │
                         │  /            SPA                        │
                         │  /api/v1/*    REST + WebSocket           │
                         │  /metrics     Prometheus text            │
                         │  /healthz /readyz   always-open probes   │
                         ├──────────────────────────────────────────┤
                         │ internal/api      handlers + dto         │
                         │ internal/auth     OIDC · token · local   │
                         │ internal/kube     shared informers       │
                         │ internal/collector  Prometheus reads     │
                         │ internal/lease    lease issuer (v1.1)    │
                         │ internal/store    Postgres (v1.1+)       │
                         │ internal/metrics  self-metrics           │
                         │ internal/logx     structured logs        │
                         │ internal/version  ldflags Version/Commit │
                         └───┬──────────────┬──────────────┬────────┘
                             │              │              │
              ┌──────────────▼──┐   ┌───────▼──────┐  ┌────▼─────────────┐
              │ Kubernetes API  │   │ Prometheus   │  │ freeidp          │
              │ (watch, exec,   │   │ :9090        │  │ :443 OIDC        │
              │  logs, patch)   │   │ (ClusterIP)  │  │ (self-signed)    │
              └─────────────────┘   └──────────────┘  └──────────────────┘
                             │
              ┌──────────────▼───────────────────────────────────────┐
              │  namespace ade-sandbox                               │
              │  sts/cmux-dev  sts/orca-dev   (+ N more at v2)       │
              │  Secrets: ade-agent-keys cmux-ssh-key                │
              │           cmux-ssh-host-key                          │
              │  ConfigMaps: ade-agent-env ade-agent-files           │
              └──────────────────────────────────────────────────────┘
```

One binary, one image, one port. The SPA and the API share an origin, which removes the
entire CORS/cookie-SameSite class of problems and means the app needs exactly one LoadBalancer
IP.

## 2. Stack, and why this stack

The stack is **inherited, not chosen**. Three sibling repos in this workspace
(`pgsql-insights`, `freeidp`, `apikey-mgr`) are all Go web services with the same skeleton, and
`pgsql-insights` — the most actively maintained, committed the same day this project started —
is close enough in shape to be a template: a read-mostly Go service that surfaces a
namespace-scoped resource plus its metrics, embedded SPA, distroless image, Helm chart plus
plain-yaml deploy.

| Layer | Choice | Why |
|---|---|---|
| Language | **Go 1.27** | Every sibling is Go. The local toolchain is `go1.26.8` and this repo's `go.mod` pins `go 1.27.0` — the floor moved off 1.26.0 with dependabot's k8s 0.38 bump (F71), so a build here resolves the 1.27 toolchain through `GOTOOLCHAIN`. Go's `client-go` is the only first-class Kubernetes client, and `go:embed` is what makes single-image SPA+API deployment trivial. |
| Module | **`github.com/syst-m/cmux-manager-web`** | Org prefix from `github.com/syst-m/pgsql-insights`. |
| Binary | **`cmxweb`** | Sibling convention is a short binary (`pgsi` for `pgsql-insights`). `cmuxd` is taken by the upstream daemon, so `cmxweb` is the unambiguous short form. |
| HTTP | **stdlib `net/http` with Go 1.22 method+path patterns** | `pgsql-insights` uses the stdlib mux; a router library is unnecessary once Go has method patterns, and it keeps the dependency surface small. |
| Frontend | **React 19.3 + TypeScript + Vite 8** | Exactly what both `pgsql-insights` (`@pgsql-insights/web`) and `freeidp` (`@freeidp/console`) use. |
| Styling | **Hand-written CSS with design tokens** — *no Tailwind* | Neither sibling ships Tailwind; both keep `web/src/styles/`, and `pgsql-insights` has a **`palette-check`** Makefile/CI target that validates the token set. Introducing Tailwind here would make this the odd one out for no benefit. See [design](design.md). |
| Charts | **`@visx` + `d3-scale`** | The `pgsql-insights` choice (`@visx/{group,scale,shape,tooltip}` + `d3-scale`). |
| Routing | **`react-router-dom` 7** | `freeidp`'s choice; needed because this app has many routes, unlike the single-page `pgsql-insights`. |
| Terminal | **xterm.js** (`@xterm/xterm`) | The de facto browser terminal; needed for `pods/exec`, and later for cmux's own WS-PTY frames. |
| Auth | **`oauth4webapi`** for the OIDC RP | `freeidp`'s own console uses it; PKCE S256 is what freeidp advertises. |
| Tests | **vitest + @testing-library + Playwright** (web), `go test` + `golangci-lint` (Go) | Sibling-identical. |
| Image | **`gcr.io/distroless/static:nonroot`**, pinned by digest, multi-arch | `pgsql-insights` pattern; cross-compiles from `$BUILDPLATFORM` so no QEMU on Apple Silicon. |
| Deploy | **plain-yaml** in `deploy/`, Helm chart deferred | `link-manager` and `apikey-mgr` use hand-written manifests; `pgsql-insights` has a chart. For one app, plain-yaml first; chart when a second consumer appears. |

### Alternatives considered

| Alternative | Why not |
|---|---|
| **A Headlamp plugin** instead of an app | Headlamp is a generic k8s dashboard with a plugin API — cheap to get a pod list, but it would dictate the UI shell and could not express cmux's vocabulary (machines, workspaces, agent status, leases) as first-class screens. The brief asks for a designed product, not a panel. |
| **k9s in a browser** (via xterm + a terminal pod) | No auth model, no mobile story, no metrics, and it manages pods rather than cmux machines. |
| **Next.js / SSR** | Needs a Node server in the image, breaks the single-static-binary deploy, and diverges from every sibling. SSR buys nothing for an authenticated app shell. |
| **SvelteKit** | Lovely, but no sibling uses it; consistency wins for a project this size. |
| **Rust (axum)** | Excellent fit for a terminal proxy, but the workspace is Go and `client-go` beats `kube-rs` in practice. |
| **Two images (separate frontend)** | Doubles the rollout surface for a 1-replica internal tool. `go:embed` is the proven sibling pattern. |

## 3. Backend layout

```
cmd/cmxweb/main.go        flag parsing, wiring, graceful shutdown, server start
internal/api/             HTTP handlers; one file per resource group
internal/api/dto/         request/response types — the wire contract, generated from api/
internal/auth/            OIDC RP (PKCE), local credentials, bearer tokens, the route-group table
internal/kube/            client-go clients + shared informers + the in-memory cache
internal/collector/       Prometheus HTTP API client (instant + range queries), caching layer
internal/lease/           lease issue/revoke/rotate/expiry  (v1.1 — the CMUX_WS_LEASE_FILE contract)
internal/store/           Postgres (cnpg) — audit log, config history, leases  (v1.1+)
internal/metrics/         self-metrics registry, cmxweb_* families
internal/logx/            structured logging, slog-based
internal/version/         Version/Commit, ldflags-injected
api/                      openapi.yaml + x-planned-paths.yaml + embed.go
web/                      SPA (see §4)
deploy/                   plain-yaml/ + kustomize/ (+ chart/ later)
docs/                     this directory
scripts/                  build/verify helpers
test/                     integration tests
```

Two decisions worth their salt:

**Informers, not polling.** `internal/kube` holds **one shared informer per resource type**
(pods, services, configmaps, secrets, events, PVCs, StatefulSets) and serves reads from its
synced cache. A dashboard that issues a `GET /pods` per page load, per client, is the usual way
these tools fall over at ten pods; an informer costs one list + one watch per type regardless of
client count. Detail in [data-flow](data-flow.md#cache).

**Auth as a table of route groups, not one middleware.** Taken from `pgsql-insights`'
`internal/api/auth.go`, and the reason matters: `/healthz` and `/readyz` must be **unconditionally
open**, because a distroless image has no shell so exec probes cannot run, kubelet sends no
`Authorization` header, and a gated `/readyz` answers 401 to the kubelet — the pod never becomes
Ready and the Service drops its endpoints. `/metrics` is separately gated by `--auth-metrics` so
Prometheus can scrape without holding a token while everything else requires one. A single global
middleware cannot express "required here, not there"; a table can.

## 4. Frontend layout

```
web/
  embed.go            //go:embed all:dist  → the SPA ships inside the binary
  index.html
  vite.config.ts
  tsconfig.json
  package.json        @pgsql-insights/web's shape, renamed
  dist/               committed build output (the Dockerfile needs no Node toolchain)
  src/
    main.tsx  App.tsx  routes.ts  routes.test.tsx
    api/      generated client from api/openapi.yaml + hand-written WS client
    pages/    Overview · Machines · MachineDetail · Logs · Terminal · Config · Metrics · Audit · Settings · Login
    components/   Table, Card, Drawer, StatusDot, Sparkline, Tabs, Toast, ConfirmDialog, …
    lib/      formatting, ws client, hooks (useMachines, useMetrics, useLogs)
    state/    client state (a store, not a server cache)
    styles/   design tokens + component CSS  (see design.md)
    test/
  e2e/        Playwright
```

`dist/` is **committed** — the same trick `pgsql-insights` uses so the Dockerfile's build stage
needs no Node toolchain (the CI web job builds and commits it; the Go image job just copies
`web/`). The tradeoff is a noisier diff on `dist/`, accepted deliberately to keep the image build
one `COPY` and one `go build`.

## 5. Auth <a id="auth"></a>

```
   ┌─────────────────────────────────────────────────────────────┐
   │ freeidp  https://10.10.111.140  (self-signed TLS)           │
   │   /.well-known/openid-configuration   → verified 200        │
   │   authorization_endpoint /authorize                         │
   │   token_endpoint         /token                             │
   │   jwks_uri               /.well-known/jwks.json             │
   │   response_types_supported: [code]                          │
   │   code_challenge_methods_supported: [S256]                  │
   └───────────────▲─────────────────────────────────────────────┘
                   │ 1. browser: authorize + PKCE(S256)
                   │ 2. server: code → token (server-side, secret held)
   ┌───────────────┴─────────────────────────────────────────────┐
   │ cmxweb internal/auth                                        │
   │   mode=oidc    → validate id_token against jwks, issue session│
   │   mode=token   → Authorization: Bearer <token>  (scripts)   │
   │   mode=local   → username + password hash from Secret       │
   │   mode=none    → lab only, never the default                │
   └─────────────────────────────────────────────────────────────┘
```

**Primary: OIDC authorization code + PKCE against freeidp.** Verified live: issuer
`https://10.10.111.140`, `response_types_supported: [code]`, `code_challenge_methods_supported:
[S256]`. Client registration has two supported routes — RFC 7591 dynamic `POST /register`
(requires the `freeidp.register` scope) or the **`oauthclients.freeidp.io` CRD**. The CRD is
preferred: it is declarative, lives in git next to the app's manifests, and survives an IdP
restart without a re-registration dance.

Three sharp edges, all verified:

1. **The issuer string is the LB IP.** In-cluster DNS
   (`https://freeidp.freeidp.svc.cluster.local`) answers discovery too, but the `issuer` field
   inside still says `https://10.10.111.140`. Validating against the DNS form fails. Pin the IP
   form as the expected issuer and make it a config value, not a constant.
2. **TLS is self-signed.** The only ClusterIssuer in the cluster is `freeidp-selfsigned`
   (`spec: {selfSigned: {}}`) — there is no ACME. The app must trust the freeidp CA to call
   `/token`; the freeidp repo ships `freeidp-ca.pem`, which is the file to mount.
3. **The paths people guess are 404.** `/auth/realms/master/...`, `/api/.well-known/...` and
   `/oidc/.well-known/...` all return `{"detail":"no route matches this path"}`. Discovery lives
   at the root only.

**Fallback: local credentials.** A `cmux-manager-web-auth` Secret holding a password hash, so
the app still logs in when freeidp is down — which matters because freeidp is itself a
dependency of *this* app's login, and a manager you cannot reach because another pod is unhealthy
is a bad trade. Local and OIDC coexist; the login screen offers "Sign in with freeidp" plus a
credentials form.

**Programmatic: bearer token.** For CI and scripts, `Authorization: Bearer <token>` validated
against a hashed token in the same Secret — the `pgsql-insights` `AuthToken` mode, kept.

**Roles.** `admin` (all), `member` (act on machines: restart/scale/keys), `read-only` (read +
logs, no terminal). The terminal is role-gated because `pods/exec` is a write-equivalent
permission — exec runs arbitrary commands in a peer pod, and handing that to every authenticated
viewer is a real exposure.

## 6. Data layer

**v1 is stateless.** Everything on screen comes from the Kubernetes API (via informers) and the
Prometheus HTTP API. No database. This is a deliberate scope decision, not an omission: the
first useful thing to ship is visibility, and visibility needs no schema.

**v1.1 adds Postgres via CloudNativePG** — the operator already on the cluster, the same one
backing `freeidp-pg` and `open-webui-pg`. It exists to hold the three things that cannot be
derived: the **audit log**, **config history/diffs**, and **leases**. Pattern follows
`open-webui`: a `Cluster` with `bootstrap.initdb`, and the generated `<name>-pg-app` Secret
(`username`/`password`/`dbname`) wired by `secretKeyRef`.

| Data | v1 source | v1.1 source |
|---|---|---|
| machines, pods, services, events, PVCs | informer cache | same |
| env / config files / secret fingerprints | ConfigMap + Secret reads | same, + history table |
| CPU/mem/net | Prometheus API | same |
| audit trail | — (logs only) | Postgres |
| config diffs | — | Postgres |
| leases | — | Postgres |
| users/roles | OIDC claims + config | Postgres |

## 7. The lease service — the part that changes the sandbox architecture

The reference repo documents two transports for `cmuxd-remote`: sshd on `:2222` (what actually
runs) and `cmuxd-remote serve --ws` on `:7777`, the latter enabled by setting
`CMUX_WS_LEASE_FILE` to a **backend-written** lease file. That file has **no writer and no
schema anywhere in the repo** — the cloud-image path was designed and left without a backend.

`cmxweb` is that backend — but the integration this section describes is a **design, not an
observed behaviour**, and the M11 spec walk found the two sides do not currently share a schema.
The observed facts, attributed: the deployed binary's lease-file struct is
`{protocol, version, relay_id, nonce}` — **observed from its strings, not published in docs** —
and two runtime facts the probe settled against the live binary
([F119](FOLLOW-UPS.md)): the daemon does **not** validate the lease at startup, and its auth is
a **nonce challenge in the first WebSocket frame**, not a token read from the file.
`internal/lease` issues leases under a **different schema this repo chose** — zero field
overlap; the observed-vs-chosen labels live in [api.md §8.1](api.md#81-lease-schema), the
reconciliation is filed under [F119](FOLLOW-UPS.md) (contract first, milestone deferred), and
nothing writes a lease file today in any case. A provisioned machine would mount its lease and
start `cmuxd-remote serve --ws --auth-lease-file <path>`; what the daemon does with a file this
repo writes is undetermined until that decision lands. Consequences, read as intent:

- **N machines, one endpoint.** WS-PTY multiplexes per-session over one listener, so scaling
  out stops costing one LoadBalancer IP and one hand-edited pairing address per machine. That is
  the current hard ceiling on multi-machine growth, and the reference repo's
  `ORCA_PAIRING_ADDRESS: "10.10.111.138"` literal is the same wart on the Orca side.
- **Credentials get a lifetime.** Today an authorized key is permanent and rotation means
  `kubectl create secret` plus a pod restart. A lease has an expiry — the binary's own lease
  vocabulary carries `lease expired` (observed) — and this repo's issuer adds revocation and
  rotation on top. **The qualification the spec walk forced:** the observed file struct carries
  no state field at all, and the binary's vocabulary carries **no `revoked`** (the states
  present are `lease expired`, `attach lease missing`, `superseded`, plus the `/admin/leases`
  admin endpoint) — so "access becomes revocable" is a property of this repo's lease records,
  not a behaviour the file contract is observed to carry to the daemon. Whether revocation
  reaches the daemon at all is a question the schema decision (F119) has to answer, not a fact.
- **The web terminal stops being a k8s curiosity.** At v2 the terminal speaks cmux's own frame
  protocol (`pty.input`, `pty.resize`, `pty.session.token`, `session_attached`) instead of
  proxying `pods/exec` SPDY — the same transport the macOS app uses.

The observed schema is recorded in [plan §5.2](plan.md#52-the-lease-contract-v11): the field set
(`{protocol, version, relay_id, nonce}`, plus `/admin/leases` and the
`-admin-ed25519-public-key` / `-admin-token-sha256` signed-install path) is **observed from the
binary's strings, not published in docs** — so v1.1 ships an RFC that says so out loud rather
than presenting a guess as a spec. The RFC's job is now half done and half pending: api.md
§8.1 labels every field observed or chosen and declares the divergence, while the choice itself
— which schema ships, and what the authority for `protocol`/`version` is — is the pending
design decision (F119), with the deliberately-red probe test on the held branch `wp-lease-probe`
as the checkable evidence.

## 8. Exposure

**`type: LoadBalancer` via MetalLB**, annotated `metallb.io/ip-allocated-from-pool: "serv-net"`
(pool `10.10.111.128/25`) — the proven path here, matching `open-webui`, `link-manager`,
`freeidp`, and both sandbox LBs. The Gateway API is installed but **no usable Gateway exists in
any listable namespace**, so Gateways are not the primary path.

TLS from the only available issuer (`freeidp-selfsigned`), served by the Go binary itself from a
mounted cert Secret: HTTP on `:8080`, HTTPS on `:8443`, HTTP→HTTPS redirect except `/healthz`,
`/readyz`, `/metrics`. Self-signed means a browser warning; the honest options (trust the CA, or
front it with the cluster's rev-proxy and a real hostname the way `link-manager` uses
`links.company.com`) are laid out in [deployment](deployment.md#tls).

The app should **discover and record its own assigned IP** at runtime rather than hardcoding it
— the reference repo's habit of baking LB IPs into manifests is exactly the failure this app
exists to end.

## 9. What is deliberately *not* here

No image building (kaniko stays with the `kaniko-builds` skill). No multi-cluster. No second
dashboard tool — Grafana is reused, not reimplemented. No new auth system — freeidp is the
identity source of truth and this app is a client of it. No agent-side agent orchestration:
`cmux` runs the agents; this app manages the environments they run in.

---

**Next:** [data-flow](data-flow.md) for the request paths and the WebSocket protocol.
