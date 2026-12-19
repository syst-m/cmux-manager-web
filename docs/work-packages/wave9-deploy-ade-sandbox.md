# WP25 — `deploy/**`: build the image and put `cmxweb` in `ade-sandbox` so it can be dogfooded

**Owner:** deep-coder (strong) · **Wave:** 9 · **Base:** `main` @ `140462a`

## What this is

**`cmxweb` has never been deployed.** Verified on `140462a`: `kubectl -n ade-sandbox get all
-l app.kubernetes.io/name=cmux-manager-web` returns `No resources found`, and the namespace contains
only `statefulset/cmux-dev` and `statefulset/orca-dev`. Every gate this project has run — build,
vet, lint, 287 web tests, 34 Playwright tests — has run against a local binary. Nothing has ever
proved the container, the manifests, the TLS path, or the freeidp login work in the cluster the app
is built for.

The user asked for this directly: deploy it to `ade-sandbox` so they can dogfood it and onboard a
couple of friends. So this package has two jobs that are the same job: **make it run in the
cluster**, and **report what breaks**, because a first deploy is where manifest bugs surface and
those findings are as valuable as its output.

What is **not** here: no `web/src/**`, no `internal/**`, no `Makefile` (WP23's), no
`docs/deployment.md` (WP22's — see the escape hatch under *You do not touch*).

## You own

- `deploy/**` — `plain-yaml/`, `templates/`, `kustomize/`, `grafana/`, `freeidp-ca.pem`
- `docs/deploy-log.md` — **new file, yours**: the deployment record (image digest, apply order,
  every fix you made and why, and the URL the user opens)

## You do not touch

**Contested — another live package owns these right now:** `api/openapi.yaml`,
`scripts/check-openapi.py`, `internal/api/sessions.go`, `internal/api/sessions_test.go`,
`internal/metrics/registry.go`, `internal/metrics/registry_test.go`, `web/src/api/types.ts`
(**WP21**); `docs/observability.md`, `docs/deployment.md`, `docs/api.md`, `docs/ux.md` (**WP22**);
`e2e/**`, `Makefile`, `.gitignore`, `.github/workflows/ci.yml`, `web/package.json`,
`web/package-lock.json`, `docs/licenses/**`, `docs/testing/matrix.md` (**WP23**);
`docs/mockups/**`, `docs/design.md`, `scripts/palette-*` (**WP24**).

**Also off-limits:** `web/**`, `cmd/**`, every `internal/**`, `api/**`, `scripts/**`, `go.mod`,
`go.sum`, root files other than via `deploy/**`, `docs/**` other than `docs/deploy-log.md`.

**The escape hatch that matters:** `docs/deployment.md` is WP22's and documents the very runbook you
are executing (§6.5, §9, §11). If the doc is wrong — a command that does not work, a path that does
not exist, a step in the wrong order — **do not edit it.** Put the corrected text in your report's
`DEVIATIONS` and the orchestrator folds it in. Editing it under WP22 produces a merge neither of you
will understand.

## Counters you may claim

| Counter | Your range | Already taken |
|---|---|---|
| work-package number | `WP25` | through `WP20` |
| plain-yaml manifest numbers (`00-`, `10-`, `20-`, `30-`, `40-`) | `50`+ if you need a new manifest | `00`,`10`,`20`,`30`,`40` (read at `140462a`) |
| openapi `x-index-row`, migrations, interpretations, enum members | none — confirmed | n/a |

## Scope

**1 — Build the image. This box has no docker, so `make image` is not available.**
`command -v docker` → not found. The path is `make push-local`, which runs the kaniko Job in
`ade-sandbox` via kubectl, waits for `job/$(KANIKO_JOB)` with a 900s timeout, and reads the pushed
digest out of the job logs. The registry is `10.10.111.134:5000`. Report the digest you pushed.

**Name the digest risk before you hit it.** The Dockerfile carries an explicit
`TODO(M2): all three digests below are the ones pgsql-insights pins today … each must be
re-resolved against this repo's build date at M2`. A pinned digest that has since been re-pushed or
garbage-collected fails the build with an error that looks like a cluster problem and is not. If the
build fails on a digest resolution, that is the finding — re-resolve all three (syntax frontend,
`golang:1.26-alpine`, `distroless/static:nonroot`), record the old and new values in
`docs/deploy-log.md`, and confirm the Dockerfile's comment about OCI *index* digests still holds for
the ones you pick.

**2 — Render and apply the manifests, in dependency order.**
`make render` fills the templates from `deploy/templates/*.tmpl` into `deploy/plain-yaml/*.yaml`;
`make render`'s input includes the LB address. Apply order is `00-rbac` → `10-config` →
`20-service` → `30-deployment` → `40-monitoring`. Expect first-deploy failures and fix them in
`deploy/**`:

- **The certificate chicken-and-egg.** `20-service.yaml`'s header says the Certificate's IP SAN
  comes from `CMXW_LB_IP`, "filled from the previous release's `kubectl get svc` output". **There is
  no previous release.** Decide and document how the first deploy gets its SAN — issue-then-reconcile,
  a self-signed first cert, or a DNS-less IP SAN from the pool's reservation — and say which you
  chose. This is the single most likely thing to block the deploy and it is not answered in the
  manifest comments.
- **A free LoadBalancer IP.** MetalLB serves `10.10.111.128/25` from pool `serv-net`. In use today:
  `10.10.111.138` (orca-dev-lb), `10.10.111.139` (cmux-dev-lb), `10.10.111.134` (registry),
  `10.10.111.140` (freeidp issuer). Confirm the pool has capacity and that MetalLB actually
  assigns an address to `service/cmux-manager-web` — an address in a manifest survives neither a
  pool change nor a renumber, which is the known wart the manifest itself calls out.
- **RBAC.** `00-rbac.yaml` scopes the manager's Role to `ade-sandbox` and deliberately omits
  `deployments`, `daemonsets`, `jobs`, `nodes`, `namespaces`. The informers need whatever they
  actually list — if a handler 500s because the ServiceAccount cannot get a resource the RBAC omits,
  that is a real finding about the RBAC, not about the handler.
- **`40-monitoring.yaml`** needs the Prometheus operator's CRDs. If they are absent in this cluster,
  the apply fails and the fix is to gate that manifest, not to delete it.

**3 — Prove it actually serves, past `/readyz`.**
`/healthz` and `/readyz` are unconditionally open (rule 4 — distroless has no shell, so probes
cannot carry a token), so a green `readyz` proves the pod started and nothing else. Verify, in order,
and report each: the pod is `Running` and `ready` on the distroless image; `GET /healthz` and
`GET /readyz` answer over the LoadBalancer address; `GET /api/v1/machines` (or the route that exists)
returns a real payload from the informers rather than a 501; `GET /metrics` on the ClusterIP answers
and carries the label vocabulary `docs/observability.md` §1.1 documents. A deployed app whose API
returns 501 for most routes is expected at M2 — say which routes answer for real and which do not.

**4 — The dogfood question: can the user and two friends actually log in?**
`deploy/plain-yaml/10-config.yaml` sets `auth.mode: oidc` with `issuer: https://10.10.111.140` and
`redirect_base: https://cmux-manager-web.ade-sandbox.svc`, and `deploy/freeidp-ca.pem` is mounted as
a file rather than envFrom'd. This is the question that decides whether "onboard a couple friends" is
possible today, so answer it with evidence, not assumption:

- Is freeidp reachable at `https://10.10.111.140` from inside the cluster, and does its discovery
  document validate against the committed CA?
- Can a **non-admin** identity complete the OIDC flow and reach the app? The test suite covers
  `auth.mode: off` in a browser (matrix G4 records that the login form is unreachable outside that
  mode), so **the OIDC login path has never been exercised in a browser.** Create or use a second
  identity and log in as it.
- What role does a new friend get, and is that role's view useful? If a non-admin sees an empty or
  403'd dashboard, that is the finding the user needs before inviting anyone.
- Report the exact URL the user opens, and whether it needs a hosts entry or works by IP with the
  cert's SAN.

**5 — Write the record.**
`docs/deploy-log.md`: image digest, apply order and each command's real output, every manifest you
changed and why, the assigned LB address, the login result, and the URL. This file is how the next
deploy is reproducible; a deploy that happened but was not written down is a deploy that will be
re-derived from scratch.

## Rules that bind this package

- **One binary, one image, one port** (rule 1): `cmxweb` embeds the SPA via `go:embed` so SPA and API
  share an origin and need exactly one LoadBalancer IP. If your work produces a second Service that
  publishes the SPA, you have broken rule 1.
- **`web/dist/**` is committed** (rule 7) precisely so the image build needs no Node toolchain — the
  Dockerfile copies `web/dist` and never runs npm. Confirm the image you build serves the committed
  `dist`, not a rebuilt one.
- **`api/` and `web/` are Go packages** (rule 8): the Dockerfile's `COPY api/ ./api/` line is the
  only place the `api/embed.go` dependency can be broken, and building the image is the only check
  that finds it. Your build is the first time that line has ever been exercised.
- **Secrets are never returned raw** (rule 6): only names, `sha256:` fingerprints, last-modified.
  When you verify the secrets UI in the deployed app, confirm no value crosses the wire — the
  `oidc-client-secret` is mounted from a file, and it must not appear in any response body, log line,
  or the pod spec you paste into your report.
- **Verify, don't assert** (rule 10): every claim needs the command and its real output.
  `kubectl get pods | tail` and `cmd; echo EXIT=$?` both hide failures.

## Tests

The deploy's tests are cluster queries with quoted output:

```sh
kubectl -n ade-sandbox get deploy,rs,pods -l app.kubernetes.io/name=cmux-manager-web -o wide
kubectl -n ade-sandbox get svc cmux-manager-web cmux-manager-web-metrics -o wide
kubectl -n ade-sandbox logs deploy/cmux-manager-web --tail=50
curl -sk https://<LB_IP>/healthz ; curl -sk https://<LB_IP>/readyz
curl -sk https://<LB_IP>/api/v1/machines | head -c 400
curl -sk https://<LB_IP>:<metrics-port>/metrics | head -40
```

Plus the gates that must stay green in your worktree — you are editing `deploy/**`, and the repo has
a manifest gate:

```sh
cd <worktree>
make render && git diff --stat          # rendered output must match what you committed
make lint                               # fmt vet lint-go openapi-check sha-check licenses-check
```

## Definition of done

A `Running` and `ready` pod in `ade-sandbox` serving the committed `web/dist` over HTTPS on one
LoadBalancer address, `make lint` green in your worktree, `docs/deploy-log.md` written, and a
verified login as a non-admin identity. Committed on your branch ending
`Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

Report in the format in [README.md](README.md).

## Hand forward

- `docs/deploy-log.md` becomes the reproducible runbook record; wave 10's deploys read the digest and
  apply order from it rather than re-deriving.
- The image digest becomes the value `make render` consumes for the next roll (§11.1's runbook).
- Every manifest fix here is a finding the orchestrator folds into `docs/deployment.md` (WP22's) and
  `docs/wiring-audit.md`.
- The **dogfood URL** — the thing the user has been waiting on. Report it in the first line of your
  report, not the last.
