# WP3 — deploy/: every Kubernetes manifest

## Goal

Materialise `deploy/` — the directory `docs/deployment.md` §2 specifies as
`templates/` + `plain-yaml/` + `grafana/` + `kustomize/`. As with the Dockerfile, the manifests
exist as fenced YAML inside the docs; extract them faithfully.

## You own

- `deploy/templates/**` — the `*.yaml.tmpl` sources of truth (deployment.md §2: "deploy/plain-yaml/
  is rendered from deploy/templates/")
- `deploy/plain-yaml/**` — the rendered, committed manifests
- `deploy/grafana/**` — the cmux-manager dashboard JSON (specified in `docs/observability.md` §3
  and §4.3 "Where the JSON lives")
- `deploy/kustomize/**` — the overlay for the two profiles

## You do not touch

- `docs/**` — read `deployment.md` and `observability.md`, don't edit them.
- `api/**` (WP4), `web/**` (WP5), `docs/mockups/**` (WP1), and root files — `Dockerfile`,
  `Makefile`, `.github/**`, `scripts/**` (WP2). The Makefile's render-check target is WP2's; if
  your templates need a render command, put it in FOLLOW-UPS rather than editing the Makefile.
- `cmd/**`, `internal/**` (wave 2).

## Read first

1. `docs/deployment.md` **§6 Kubernetes manifests** and every subsection: §6.1 the house label set
   (apply it verbatim to every object), §6.2 ServiceAccount + Role + RoleBinding, §6.3–§6.5
   (Deployments/Services — including the separate `component: metrics` ClusterIP Service), and
   §1 (why a Deployment and not a StatefulSet, replica count, `automountServiceAccountToken`).
2. `docs/observability.md` §2.2 ServiceMonitor, §2.3 (PodMonitor alternative), §3.1 panel list,
   §4.3 where the dashboard JSON lives, §5 the PrometheusRule with its six alerts.
3. `docs/architecture.md` §8 Exposure (LoadBalancer, MetalLB pool `serv-net`, cert-manager TLS).

## Deliverables and the details that fail silently

Every one of these is a documented trap in the docs — the comments explaining them must come with
the manifests, not be summarised away:

- **ServiceAccount + Role + RoleBinding.** The manager gets its **own** identity, not
  `serviceaccount/cmux-dev`. The Role is scoped to `ade-sandbox` and must not inherit the
  cluster-level cert-manager surface the pod identity has (deployment.md §6.2 / plan.md §7 risk
  row 1). `pods/exec` create is in the Role and is role-gated in the app, not by RBAC alone.
- **Deployment, not StatefulSet** (§1.1) and the replica count from §1.2.
- **`automountServiceAccountToken`** — §1.4 explains the specific value and why; keep the reasoning.
- **Probes must be `httpGet`, never `exec`** — distroless has no shell, so an exec probe cannot
  run. §3 and §6.4 both state this.
- **Two Services**: the LoadBalancer (MetalLB pool `serv-net`, per architecture.md §8) and a
  separate ClusterIP Service carrying `app.kubernetes.io/component: metrics` for scraping.
- **ServiceMonitor** — three things that fail silently, all in observability.md §2.2:
  1. `metadata.labels.release: prom-operator` — without it the Prometheus CR's
     `serviceMonitorSelector` never selects it, with no event and no error.
  2. `spec.selector` must match the **metrics** Service (`component: metrics`), not the LB.
  3. `endpoints.port` must name the Service port called `metrics`, with `path: /metrics`.
  Also carry the `honorLabels` reasoning and the "no bearerTokenSecret because `--auth-metrics=none`"
  note.
- **PrometheusRule** — the six alerts from observability.md §5, with the per-alert `severity`
  labels and the rationale comment block.
- **Grafana dashboard JSON** — `deploy/grafana/`, built from the panel list in observability.md
  §3.1. Valid JSON (this is the artifact most likely to be subtly malformed); it must parse.
- **`deploy/kustomize/`** — the two-profile overlay named in deployment.md §2.

## Verification

```sh
cd <worktree>
# every manifest must parse as YAML, and every doc must be a k8s object with apiVersion+kind+metadata.name
python3 - <<'PY'
import glob,sys,yaml
bad=[]
for f in glob.glob('deploy/**/*.yaml',recursive=True)+glob.glob('deploy/**/*.yml',recursive=True):
    try:
        for d in yaml.safe_load_all(open(f)):
            if d is None: continue
            if not all(k in d for k in ('apiVersion','kind','metadata')): bad.append(f+' (no header)')
    except Exception as e: bad.append(f'{f}: {e}')
print('FILES',len(glob.glob('deploy/**/*',recursive=True)))
print('BAD',bad or 'none')
PY
python3 -c "import json,glob;[json.load(open(f)) for f in glob.glob('deploy/grafana/*.json')];print('GRAFANA_JSON_OK')"
```

Then, **if** `kubectl` is on PATH in your environment, validate against the real API server
(read-only, no apply):

```sh
kubectl apply --dry-run=server -R -f deploy/plain-yaml/ 2>&1 | tail -30
```

Report whether you could reach a cluster. If you could, the server dry-run output is the real
verification and the YAML parse is only the fallback — say which you got. If the Role's verbs are
rejected or a field is unknown to the server's API version, that is a genuine finding; report it.

Finally, prove the label set is uniform: list every object's `metadata.labels` and diff against
deployment.md §6.1's required set. Report any object missing a required label.

## Hand forward

The container image name and tag your manifests reference, and the flag set the Deployment's
`args` pass to `cmxweb` (e.g. `--auth-metrics=none`). Wave 2's `cmd/cmxweb/main.go` must accept
every flag the manifest passes — quote the full `args:` block in your report.
