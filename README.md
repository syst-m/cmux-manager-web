# cmux-manager-web

**A web console for the remote cmux sandboxes** — the dev machines set up by
ade-sandbox-containers. One Go binary (`cmxweb`, Go 1.26) serves an embedded React SPA and a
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

Requires Go 1.26 and make. The web bundle is committed, so a normal build needs **no Node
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
| Go lint | `make lint` | gofmt, vet, the pinned golangci-lint v1.64.8, openapi, sha, licenses |
| Tests | `make test` / `make cover` | `go test ./...` against a 70% coverage floor |
| SPA types | `make typecheck` | `tsc --noEmit` over `web/` |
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

**Pre-implementation (wave 1).** The design set is written and this scaffold is in place —
Dockerfile, Makefile, CI, the verification scripts. `cmd/`, `internal/`, `api/`, `web/`, and
`deploy/` are being built in parallel work packages; until they merge, the gates above that read
those trees fail loudly by design.

## License

Apache-2.0. See [LICENSE](LICENSE). The dependency audit lives in
[docs/licenses/](docs/licenses/), regenerated by `make licenses`.