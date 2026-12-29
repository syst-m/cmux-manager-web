# cmux-manager-web

**A web console for the remote cmux sandboxes** — the dev machines set up by
[ade-sandbox-containers](https://github.com/…). One Go binary serving an embedded React SPA and a
REST/WebSocket API, running on the same k3s cluster it manages, authenticated against the cluster's
own freeidp, and reading its metrics from the Prometheus that is already there.

It is the missing backend the sandbox repo always assumed: `CMUX_WS_LEASE_FILE` is wired into the
container entrypoint and set nowhere in `k8s/`, documented as "backend-written," with no writer and
no schema anywhere in the tree. This project is that backend.

---

## Reading order

| # | Doc | Read it for | Lines |
|---|---|---|---|
| 1 | [**plan.md**](plan.md) | What the problem is, the domain vocabulary, the v1 / v1.1 / v2 cut lines, the risks, the open questions | 419 |
| 2 | [**architecture.md**](architecture.md) | The stack and *why it was inherited rather than chosen*, the lease service, exposure | 287 |
| 3 | [**data-flow.md**](data-flow.md) | Informers, the WebSocket fan-out, and the table that says where every visible field comes from | 313 |
| 4 | [**ux.md**](ux.md) | Information architecture, screen inventory, ASCII wireframes, interaction patterns, responsive rules — **a design-time record of intent, not a usage guide**; see row 4a | 358 |
| 4a | [**ui.md**](ui.md) | **How to actually use the app** — every screen in navigation order, the shell, keyboard, mobile, and twenty quirks that read as bugs. Where `ux.md`'s intent and the shipped code disagree, §9 tabulates it | 588 |
| 4b | [**identity.md**](identity.md) | **How sign-in with freeidp works and what to expect** — the flow, what must be registered and why each value matters, claims→roles, diagnosis. Leads with the operational reality: browser SSO is known-broken (F61) and the local floor is what works | 483 |
| 4c | [**users.md**](users.md) | **How users come to exist and what an admin can assign** — the two identity sources, no create route and why, roles vs grants vs tokens, and what "permission" means here (namespace grants only; no machine ACL) | 769 |
| 5 | [**design.md**](design.md) | The design tokens the mockups are built from, and the validated palette | 382 |
| 6 | [**api.md**](api.md) | The wire contract: 38 endpoints, error envelope, WS frame vocabulary, secrets policy | 1004 |
| 7 | [**deployment.md**](deployment.md) | Dockerfile, Makefile, CI, every manifest, the kaniko path from inside the pod, runbook | 1384 |
| 8 | [**observability.md**](observability.md) | Self-metrics, the ServiceMonitor, Grafana panels, alerting | 677 |
| — | [**mockups/**](mockups/) | The look and feel, as static HTML — open [`mockups/index.html`](mockups/index.html) | 16 files |
| — | [**FOLLOW-UPS.md**](FOLLOW-UPS.md) | The register: every finding a wave was not allowed to fix, each entry citing the `file:line` that pointed at it | — |

**About the `Lines` column.** Every value above was measured with **`wc -l`** in the WP54 checkout
(`main` @ `fbd6dbe`), and all nine rows use that one tool. *(The column stays pinned to that commit by
design — a live count would move every time any document is edited, which is the decay this note
describes rather than a thing to keep chasing. Measured at `670df17` for the record: `deployment.md`
1843, `api.md` 1048, `plan.md` 414. WP69 widened the first gap deliberately and said so rather than
quietly re-basing the column.)* `wc -l` and a Python `splitlines()` count
differ by one on the three files with no trailing newline — `api.md`, `deployment.md` and
`observability.md` — so mixing the two produces a column no reader can reproduce. `FOLLOW-UPS.md`
carries no number by choice: a self-count moves every time the register grows.

Seven of the eight rows were wrong before WP54. `plan.md` read 302 against an actual 419, and it was
stale *because of this repo's own recent work* — WP48 and WP53 both edited that file and neither
touched the index that counts its lines. That is the mechanism rather than an oversight: nothing in
the gate ties the column to the file, so the column only moves when someone remembers. `architecture.md`
was the one correct row.

The `mockups/**` row's count was wrong the same way — it read "6 files" while the directory holds
sixteen `.html` files. It is corrected here because it is a value in this column; the per-file table
further down still lists eight of them and is a mockups inventory rather than a line count, so WP54
re-derived the count and left that table alone. The re-derivation itself first came out as
fifteen, because the listing that produced it was capped at twenty entries and `terminal.html`
sat at twenty-first — the same failure this package is fixing, reproduced on its own fix.

If you only read two, read **plan** and **ui** — the problem, and how to actually use what was built. `ux.md` was the second pick when it was the only screen document; it is now a design-time record of intent, and **ui.md** is the guide. Read `ux.md` when you want to know what was meant, `ui.md` for what shipped.

## The one-minute version

- **One binary, one image, one port.** `cmxweb` (Go 1.27) embeds the built SPA via `go:embed`, so
  the SPA and the API share an origin and need exactly one LoadBalancer IP.
- **v1 is stateless.** Everything on screen comes from Kubernetes informers and the Prometheus
  HTTP API. Postgres (via CloudNativePG, already on the cluster) arrives in v1.1 and holds only
  the three things that can't be derived: the audit log, config history, and leases.
- **The stack is inherited.** Go + React 19.3 + Vite 8 + hand-written CSS tokens + `@visx` —
  exactly what `pgsql-insights` and `freeidp` use. No Tailwind, because neither sibling ships one
  and `pgsql-insights` gates its token set with a `palette-check` CI target.
- **Auth is a table of route groups, not one middleware** — `/healthz` and `/readyz` must be
  unconditionally open (distroless has no shell, so probes can't carry a token), `/metrics` is
  gated separately for the scraper, everything else requires a session.
- **`pods/exec` is a write-equivalent permission.** The web terminal is role-gated and every exec
  is audited. Secrets are never returned raw — only names, sha256 fingerprints, and last-modified,
  with an audited reveal endpoint.

## Glossary

The words the product uses. **cmux itself already has all of them** — the brief's word
"*session*" covers three different things in the product, and collapsing them is the easiest way
to build a UI that is wrong at the edges. Full derivation in [plan §2](plan.md#2-domain-model--the-words-the-product-already-uses).

| Term | In cmux | On this cluster |
|---|---|---|
| **Machine** | a persistent computer, named like `brave-otter`; its ID in the app and the CLI | one StatefulSet pod in `ade-sandbox` |
| **Workspace** | the top-level unit, mapped to a working directory | a directory under `~/workspace` |
| **Surface** | the word for a tab | a PTY served by `cmuxd-remote` |
| **Pane** | a split view | client-side only |
| **Agent session** | a saved agent conversation | a claude / codex / opencode run |
| **Runtime** | which harness the image bakes in | `cmux` (`cmuxd-remote`) or `orca` |

### Machine states

| State | K8s reality |
|---|---|
| `Starting` | pod Pending, or Ready=false |
| `Running` | Ready |
| `Failed` | CrashLoopBackOff / ImagePullBackOff / Error |
| `Paused` | replicas 0 — hibernated; the PVC and `~/workspace` survive, `$HOME` does not |
| `Deleted` | StatefulSet gone |

### Acronyms

| Term | Meaning |
|---|---|
| **cmux** | Manaflow's multiplexer for agentic work — a macOS app over the Linux-side `cmuxd-remote` daemon |
| **freeidp** | the cluster's own OIDC provider. *Not* Keycloak/Zitadel/Authentik; its discovery lives at the root and its issuer string is the LB IP |
| **CNPG** | CloudNativePG — the Postgres operator on the cluster |
| **MetalLB** | the LoadBalancer implementation; pool `serv-net` |
| **kaniko** | image building from inside a pod. There is no docker, buildah, crane, or kaniko binary in the sandbox — the `kaniko-builds` skill posts Jobs to the API server instead |

## The mockups

Static HTML under [`mockups/`](mockups/), built from the tokens in
[design.md](design.md#-design-system) — no framework, no build step. Open any file in a browser.

They are HTML rather than generated images deliberately: a 4B image model renders UI type badly,
and the point of a mockup here is to be **readable and diffable** so the look-and-feel can be
argued about in review.

| File | Viewport | Theme |
|---|---|---|
| [index.html](mockups/index.html) | — | — |
| [overview-desktop.html](mockups/overview-desktop.html) | 1440px | dark |
| [overview-mobile.html](mockups/overview-mobile.html) | 390px | dark |
| [machine-desktop.html](mockups/machine-desktop.html) | 1440px | dark |
| [terminal.html](mockups/terminal.html) | 1440px | dark |
| [config-desktop.html](mockups/config-desktop.html) | 1440px | light |
| [attention-mobile.html](mockups/attention-mobile.html) | 390px | light |
| [light.html](mockups/light.html) | 1440px | light |

Each page has a **Light / Dark** toggle in the corner pill, so a mockup can be checked in either
theme without editing it. Light and dark are the same markup with different token values — which
is the whole point of defining them as tokens in the first place.

## Where the repo will look

This directory is the only thing that exists today. M2+ builds the rest:

```
cmd/cmxweb/          the binary
internal/            api · auth · kube · collector · lease · store · logx · metrics · version
api/                 openapi.yaml + embed.go
web/                 the SPA; dist/ committed so the image build needs no Node toolchain
deploy/              plain-yaml/ + kustomize/ (+ chart/ later)
scripts/             build + verify helpers, including palette-check and palette-search
docs/                this directory
```

## Status

Every document here is **draft for review**. Milestone gates, per
[plan §9](plan.md#9-milestones):

- **M0** — scope. The problem, the domain model, the non-goals. ✅ written
- **M1** — design. Architecture, data flow, UX, design system, API, deployment, observability,
  mockups. ✅ written — **this is the gate**; nothing in M2+ should start before M0/M1 are
  approved, because auth (Q1) and the framework choice (Q6) are both expensive to change later.
- **M2+** — code.

The palette is the one design artifact that is *computed* rather than chosen:
[`../scripts/palette-search.mjs`](../scripts/palette-search.mjs) ran the dataviz validator over
all 5,040 orderings of the eight brand hues against this project's own surfaces. Four pass both
modes; the numbers in [design §2.4](design.md#-design-system) are the validator's output, not an
eyeball.
