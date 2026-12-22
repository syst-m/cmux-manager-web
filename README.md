# cmux-manager-web

**A web console for the remote cmux sandboxes** — the dev machines set up by
ade-sandbox-containers. One Go binary (`cmxweb`, Go 1.27) serves an embedded React SPA and a
REST/WebSocket API on a single port, authenticated against the cluster's own freeidp and reading
its metrics from the Prometheus that is already there.

It is the missing backend the sandbox repo always assumed: `CMUX_WS_LEASE_FILE` is wired into the
container entrypoint and documented as "backend-written," with no writer anywhere in the tree.
This project is that backend.

## What it does

- **Fleet overview** — every machine, its state (Starting / Running / Failed / Paused / Deleted),
  leases, and what needs attention.
- **Machine detail** — terminals (`pods/exec`, role-gated and audited), logs, config and
  image-drift views, an audited reveal path for secrets (fingerprints otherwise).
- **Needs-attention inbox** — the failures and drifts that want a human, triaged.
- **The SPA ships inside the binary.** `web/dist` is a committed artifact embedded with
  `go:embed`, so there is no static-file server, no CDN, and exactly one LoadBalancer IP.

## Build and run

Requires Go 1.27 and make. The web bundle is committed, so a normal build needs **no Node
toolchain**:

```sh
make build              # bin/cmxweb, stamped with git describe + full SHA
./bin/cmxweb serve      # listens on :8080 (8443 for TLS)
```

`make help` lists every target. The web half (`make web`, `make typecheck`) builds the SPA from
`web/` with npm — only needed when you change the frontend.

## The gates

CI never runs a command the Makefile lacks; every red CI run reproduces locally:

| Gate | Command | Checks |
|---|---|---|
| Go lint | `make lint` | gofmt, vet, the pinned golangci-lint v2.16.0, openapi, sha, licenses |
| Tests | `make test` / `make cover` | `go test ./...` against a 70% coverage floor |
| SPA types | `make typecheck` | `tsc --noEmit` over `web/` and `e2e/**` |
| Bundle freshness | `make dist-check` | rebuild `web/dist`, fail on drift |
| First paint | `make first-paint-check` | gzipped first-paint bytes under budget |
| Palette | `make palette-check` | six checks on the chart tokens, both modes |
| Manifests | `make render-check` | re-render `deploy/plain-yaml`, fail on diff |

Targets whose inputs belong to a parallel package (the deploy tree, `web/`, `api/`) **fail loudly
when the input is absent** — a green gate over an absent check proves only that nothing checked
it.

## Deploy

Two paths, same Dockerfile:

```sh
# from a laptop with a registry:
make image

# from inside the sandbox — kaniko Job against the cluster's own API server (§9):
make push-local TAG=v0.1.1        # prints the pushed digest
make render CMXW_IMAGE=... CMXW_IMAGE_DIGEST=<digest>   # pin the manifests
kubectl apply -k deploy/kustomize -n ade-sandbox
```

## Where the repo looks

```
cmd/cmxweb/          the binary
internal/            api · auth · kube · collector · lease · store · logx · metrics · version
api/                 openapi.yaml + embed.go — the API contract as a Go package
web/                 the SPA; dist/ committed so the image build needs no Node toolchain
deploy/              plain-yaml/ + kustomize/ — rendered from templates, diff-gated
scripts/             build + verify helpers (palette-check, gen-licenses, render-manifests, …)
docs/                the design set
```

## The docs

`docs/` is the project's design set — plan, architecture, data flow, UX, design system, API
contract, deployment, observability, the static mockups, and the follow-ups register. **Start with
[docs/README.md](docs/README.md)**; it carries the full reading order. The short version:

| Read first | For |
|---|---|
| [docs/plan.md](docs/plan.md) | the problem, the domain vocabulary, the cut lines |
| [docs/architecture.md](docs/architecture.md) | the stack and why it was inherited rather than chosen |
| [docs/ux.md](docs/ux.md) | screens, wireframes, interaction rules |
| [docs/design.md](docs/design.md) | the tokens and the validated palette |
| [docs/api.md](docs/api.md) | the wire contract |
| [docs/deployment.md](docs/deployment.md) | Dockerfile, Makefile, CI, every manifest, the runbook |
| [docs/observability.md](docs/observability.md) | self-metrics, alerts, Grafana |
| [docs/FOLLOW-UPS.md](docs/FOLLOW-UPS.md) | the register of findings a wave was not allowed to fix — every entry cites the `file:line` that pointed at it |

`FOLLOW-UPS.md` was the missing half of the process until wave 18: twenty-six wave packages
instruct their agent to record findings there and nineteen Go files send a reader to it, and the
document itself had never been written.

## Status

**M3 in progress.** M0–M2 are closed and every gate passes on `main`: `go test ./...` green across
14 packages, `make lint` green, `make dist-check` green, and `make e2e` at 51 Playwright tests
passing. The web suite is 288 vitest tests across 38 files — the Playwright and vitest figures
re-measured by WP55 — and Go coverage is 82.4%, tabulated in [docs/testing/matrix.md](docs/testing/matrix.md).

The app is deployed to the `ade-sandbox` namespace and serving at `https://10.10.111.144/`. Login
is the one thing that does not work end-to-end yet: freeidp has no `cmux-manager-web` client row,
so the OIDC exchange cannot be verified and the `redirect_base` fix is held behind it.

Milestone-by-milestone state lives in the §9 table of [docs/plan.md](docs/plan.md), which is
re-derived rather than carried forward; the wording this paragraph replaced — "Pre-implementation
(wave 1)" — had been stale for about twenty waves, for the same reason the `Lines` column in
[docs/README.md](docs/README.md) was stale: nothing in the gate ties either number to the tree, so
both moved only when someone remembered to move them.

## License

Apache-2.0. See [LICENSE](LICENSE). The dependency audit lives in
[docs/licenses/](docs/licenses/), regenerated by `make licenses`.