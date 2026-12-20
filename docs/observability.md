# Observability

Status: **draft for review** · Owner: cmux-manager-web · Last updated: 2026-12-17

The manager's own telemetry, and the cluster's existing observability reused rather than
rebuilt. The cluster already runs **Prometheus v2.55.1** (54 active targets, operator-managed)
and **Grafana 11.3.0** at `10.10.111.132:80`. Neither is installed by this project; both are
scraped, provisioned, and read from.

Sibling docs: [deployment](deployment.md) (manifests, build, runbook),
[architecture](architecture.md), [data-flow](data-flow.md), [plan](plan.md).

Cluster facts below are **verified** by recon unless marked **assumed** or **(recommended)**.

---

## 1. The self-metrics surface

### 1.1 One mux, three auth policies

`cmxweb` serves `/metrics` in Prometheus text format from the **same `http.Handler`** as the SPA
and the API — not a sidecar, not a second container. The reason it can be on the same mux is the
route-group table in `internal/api/auth.go` (the design carried over from the sibling repo's
`--auth` model):

| Route group | Paths | Policy |
|---|---|---|
| probes | `/healthz`, `/readyz` | **always open**, under any `--auth` |
| scrape | `/metrics` | `--auth-metrics` |
| everything else | `/`, `/assets/*`, `/api/v1/*`, `/ws/*`, `/debug/pprof/*` | `--auth` (default `token`/`oidc`) |

A single global middleware cannot express "the token is required here and not there", so auth is
modelled as a table and the middleware picks a row by request path. `/metrics` gets its **own
flag** rather than inheriting `--auth`, and the flag exists for exactly one reason: **Prometheus
must be able to scrape without holding a token.** A scrape config carrying a bearer token means
the token lives in `bearerTokenSecret` (readable by the operator, which needs RBAC on the Secret),
or in a ServiceMonitor `authorization.credentials` block — and either way Prometheus holds a
credential that grants it *application* access. `--auth-metrics=none` splits the surface so the
scrape needs nothing and the application needs everything.

The probes are exempt unconditionally rather than through `--auth-metrics`, for the reason
[deployment](deployment.md#64-deployment) gives: the image is distroless, so probes are `httpGet`
and the kubelet sends no `Authorization` header. A gated probe is a broken pod.

`--auth-metrics` is safe to set to `none` here only because the scrape port is on a **ClusterIP
Service** (`cmux-manager-web-metrics`), not on the LoadBalancer — see
[deployment §6.5](deployment.md#65-services-and-the-certificate). If a future revision puts `:8080`
back on the LB, `--auth-metrics=token` with `bearerTokenSecret: cmux-manager-web-auth` becomes the
correct setting, and the table's third row grows a fourth policy.

### 1.2 Metric families

Prefix `cmxweb_`, house convention (the sibling exports `pgsi_*` and its build gauge is
`pgsi_build_info`). Types are Prometheus-native; the `(1)` note on the `*_info` gauge means it is
permanently 1 and carries its dimensions as labels.

| Metric | Type | Labels | Source |
|---|---|---|---|
| `cmxweb_build_info` | gauge `(1)` | `version`, `commit` | ldflags-injected `internal/version` — the only metric guaranteed to exist before any informer syncs |
| `cmxweb_sessions` | gauge | `namespace`, `session`, `runtime` | informer cache; `runtime` ∈ `cmux`\|`orca` |
| `cmxweb_session_ready` | gauge `0\|1` | `namespace`, `session`, `runtime`, `node` | pod `status.conditions[Ready]` |
| `cmxweb_session_started` | gauge (unix seconds) | `namespace`, `session` | pod `status.startTime` |
| `cmxweb_session_restarts` | gauge | `namespace`, `session` | sum of `containerStatuses[].restartCount` |
| `cmxweb_session_resource_limit` | gauge | `namespace`, `session`, `resource` (`cpu`\|`memory`) | live pod spec — the config-drift surface, exposed as a metric |
| `cmxweb_session_resource_request` | gauge | `namespace`, `session`, `resource` | live pod spec |
| `cmxweb_actions_total` | counter | `action`, `actor`, `session` | the write path (§6.2) |
| `cmxweb_exec_sessions` | gauge | `session`, `actor` | in-flight `pods/exec` WebSockets |
| `cmxweb_exec_duration_seconds` | histogram | `session`, `actor`, `result` | one observation per closed exec session |
| `cmxweb_log_streams` | gauge | `session`, `container` | in-flight `pods/log` followers |
| `cmxweb_log_stream_lines_total` | counter | `session`, `container` | lines shipped to clients |
| `cmxweb_watch_reconnects_total` | counter | `watch` | informer resyncs and relists |
| `cmxweb_cache_objects` | gauge | `resource` | objects held in each shared informer |
| `cmxweb_auth_events_total` | counter | `mode`, `result` | §6.1 |
| `cmxweb_http_requests_total` | counter | `route_group`, `method`, `status_class` | request middleware |
| `cmxweb_http_request_duration_seconds` | histogram | `route_group`, `method`, `status_class` | request middleware |
| `cmxweb_prometheus_query_errors_total` | counter | `query` | the Prometheus client (§5) |
| `cmxweb_prometheus_query_duration_seconds` | histogram | `query` | the Prometheus client |
| `cmxweb_lease_seconds_remaining` | gauge | `session`, `principal` | v1.1 |
| `cmxweb_leases_active` | gauge | `session` | v1.1 |
| `cmxweb_leases_issued_total` | counter | `session`, `principal`, `reason` | v1.1; `reason` ∈ `initial`\|`rotation`\|`reissue` |
| `cmxweb_leases_revoked_total` | counter | `session`, `principal`, `reason` | v1.1 |
| `cmxweb_registry_blob_mismatch_total` | counter | `registry` | §7's integrity check |

Two labelling decisions worth defending rather than restating:

- **`route_group`, not `path`, on the HTTP metrics.** A per-path label makes the series count a
  function of the URL space and turns every typo into a new series; `/api/v1/sessions/{name}`
  alone would generate one series per session per verb. The route-group label is the same
  partition the auth table already uses, so the cardinality is bounded by the number of policies
  and cannot drift from the code that produced it. `(recommended)`
- **`status_class`, not `status`.** `500` and `503` behave identically for alerting; `404` and
  `400` do not need separate series.

Cardinality is bounded by sessions × actors, and both are small and known. If this repo carries
the sibling's `cardinality-check` gate, `cmxweb_*` is the natural first family to assert a budget
over — the metric families above produce a few thousand series at 100 sessions, and the number
that matters is `cmxweb_actions_total`, whose `session` × `actor` product grows with usage.

### 1.3 `cmxweb_build_info`

The ldflags-injected `Version`/`Commit` (§3 of [deployment](deployment.md#3-dockerfile)) are the
same values `/api/v1/version` returns and the same values the OCI labels carry. The gauge is
permanently 1 because its job is not to report a quantity but to attach dimensions: joining it
against any other `cmxweb_*` series answers "which build emitted this", which is the question
asked after every roll. It is the metric that makes [deployment §11.2](deployment.md#112-pin-to-a-digest)
checkable from Prometheus instead of from a terminal.

---

## 2. Scraping it

### 2.1 The `release: prom-operator` label

**The critical constraint.** The cluster's `Prometheus` CR in namespace `monitoring`
(`prom-operator-kube-prometh-prometheus`) sets:

```yaml
serviceMonitorNamespaceSelector: {}
serviceMonitorSelector:
  matchLabels:
    release: prom-operator
```

Two consequences, and the second is the one that bites:

1. `serviceMonitorNamespaceSelector: {}` means **all namespaces**, so a ServiceMonitor in
   `ade-sandbox` needs nothing changed in `monitoring` — no added namespace, no operator edit, no
   restart.
2. But it is still *selected by label*. A ServiceMonitor in `ade-sandbox` carrying only the house
   label set is **ignored silently**: it applies, it validates, `kubectl get servicemonitor` shows
   it, and the target never appears. There is no error and no event.

The existing Grafana ServiceMonitor carries `app.kubernetes.io/instance: prom-operator` — a
*different* key — yet its job does exist, which means either the CR was different when it was
created or something else selected it. The safe move is to copy the literal the **current**
selector requires: `release: prom-operator`, on its own line, alongside the house labels rather
than instead of them. Do not reason from the Grafana object's precedent; reason from the selector.

### 2.2 ServiceMonitor

```yaml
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
```

The resulting `job` label is the ServiceMonitor's name, `cmux-manager-web`, so
`up{job="cmux-manager-web"}` is the query. Worth noting the cluster's existing job labels are not
uniform — `apiserver`, `kubelet`, `kube-state-metrics`, `node-exporter`, `freeidp/freeidp`,
`apikey-mgr-service`, `rev-proxy-service`, `ai-api-gateway/rev-proxy-direct`, `coredns`,
`kube-system/pv-sentinel`, `prom-operator-*`, `unifi-poller` — so the target will not match any
existing naming convention exactly. Do not set `spec.jobLabel` to chase one; accept
`cmux-manager-web` and note it in the dashboard's datasource description.

### 2.3 PodMonitor instead

`podmonitors.monitoring.coreos.com/v1` exists and is namespaced, same as ServiceMonitors, and no
PodMonitor or ServiceMonitor exists in `ade-sandbox` today. A PodMonitor is the right shape if you
want the target to survive the Service being replaced, and it is what you want if the manager ever
runs with `podManagementPolicy: Parallel` and you care about per-pod targets:

```yaml
apiVersion: monitoring.coreos.com/v1
kind: PodMonitor
metadata:
  name: cmux-manager-web
  namespace: ade-sandbox
  labels:
    release: prom-operator          # carry it anyway — see the caveat below
    app.kubernetes.io/name: cmux-manager-web
spec:
  namespaceSelector:
    matchNames: ["ade-sandbox"]
  selector:
    matchLabels:
      app: cmux-manager-web
  podMetricsEndpoints:
    - port: https                   # 8443; --auth-metrics governs it the same way
      path: /metrics
      scheme: https
      tlsConfig: {insecureSkipVerify: true}
      interval: 30s
```

**Caveat, stated because it is not verified:** the recon captured `serviceMonitorSelector` on the
Prometheus CR. The `podMonitorSelector` value was **not** captured. It may be unset (match all) or
it may carry the same `release: prom-operator` requirement. Carry the label on both objects and
the question stops mattering; the cost of an unnecessary label is zero and the cost of assuming
"unset" is a silently unscraped target, which is the same silent failure §2.1 describes.

---

## 3. Dashboards

Shipped as JSON in the repo at **`deploy/grafana/cmux-manager-sessions.json`**, with a
`deploy/grafana/README.md` explaining the import path. Grafana **11.3.0** — provisioned through
its existing config (sidecar or API `POST /api/dashboards/db`), not through a new Helm release.
Keeping the JSON in the repo means a dashboard change is a PR and reviewable; the sidecar picks it
up without a Grafana reinstall.

### 3.1 Panels

| # | Panel | Viz | Query | Metric source |
|---|---|---|---|---|
| 1 | Sessions by runtime and state | stat + bargauge | `sum by (runtime) (cmxweb_session_ready)` | app |
| 2 | Ready vs total, over time | timeseries | `sum(cmxweb_session_ready)` vs `count(cmxweb_sessions)` | app |
| 3 | Restart rate | timeseries | `increase(cmxweb_session_restarts[1h])` per session | app |
| 4 | Pod CPU | timeseries | `rate(container_cpu_usage_seconds_total{pod=~"cmux-dev-0\|orca-dev-0"}[5m])` | cadvisor via `job="kubelet"` |
| 5 | Pod memory working set | timeseries | `container_memory_working_set_bytes{pod=~"cmux-dev-0\|orca-dev-0"}` | cadvisor via `job="kubelet"` |
| 6 | Requested vs limit, per session | bargauge | `cmxweb_session_resource_limit / cmxweb_session_resource_request` | app |
| 7 | Action rate by type | timeseries | `sum by (action) (rate(cmxweb_actions_total[30m]))` | app |
| 8 | Action rate by actor | piechart | `sum by (actor) (increase(cmxweb_actions_total[24h]))` | app |
| 9 | Exec sessions in flight | stat | `sum(cmxweb_exec_sessions)` | app |
| 10 | Exec session duration | heatmap | histogram buckets of `cmxweb_exec_duration_seconds` | app |
| 11 | Log-stream health | stat + table | `cmxweb_log_streams`, `rate(cmxweb_log_stream_lines_total[5m])` | app |
| 12 | Watch reconnects | timeseries | `increase(cmxweb_watch_reconnects_total[1h])` per `watch` | app |
| 13 | Auth outcome mix | timeseries stacked | `sum by (mode, result) (rate(cmxweb_auth_events_total[30m]))` | app |
| 14 | Manager request latency | heatmap + p95 | `histogram_quantile(0.95, sum by (le) (rate(cmxweb_http_request_duration_seconds_bucket[5m])))` | app |
| 15 | Which build is running | table | `cmxweb_build_info` | app |
| 16 | Pod restart count (cluster truth) | timeseries | `kube_pod_container_status_restarts_total{namespace="ade-sandbox"}` | **kube-state-metrics** |
| 17 | Pod age / age since last restart | stat | `time() - kube_pod_start_time{namespace="ade-sandbox"}` | **kube-state-metrics** |
| 18 | Pod phase spread | bargauge | `kube_pod_status_phase{namespace="ade-sandbox"}` | **kube-state-metrics** |
| 19 | Lease countdown (v1.1) | stat + timeseries | `min(cmxweb_lease_seconds_remaining)` | app (v1.1) |
| 20 | Lease issue/rotate rate (v1.1) | timeseries | `sum by (reason) (rate(cmxweb_leases_issued_total[1h]))` | app (v1.1) |

Panels 4, 5, 16, 17, 18 are **not app metrics** and deliberately so. Panels 4 and 5 come from
cadvisor-style container metrics already scraped under `job="kubelet"`; panels 16–18 come from
**kube-state-metrics** (`prom-operator-kube-state-metrics`, ClusterIP `10.43.121.189:8080`,
`/metrics` verified working, **134 `kube_pod_info` series** — pod-level dashboards are fully
backed). The reason to prefer kube-state-metrics for restart and phase over the app's own
`cmxweb_session_restarts` is that they disagree in a useful way: when the app says "0 restarts"
and `kube_pod_container_status_restarts_total` says 3, the informer is stale, and that is a
finding rather than a mystery. Do not reconcile them in code; put them in the same row and let the
gap be visible.

Template variables: `$(namespace)` defaulting to `ade-sandbox`, `$(session)` from
`label_values(cmxweb_sessions, session)`, and `$(runtime)`. Every panel filters on `namespace`,
which is what makes the dashboard reusable when [plan](plan.md) 3.6 widens the app's scope
beyond `ade-sandbox`.

---

## 4. Embedded panels in the UI

Two ways to show a chart: render it in the SPA with `@visx` + `d3-scale`, or iframe a Grafana
panel. They have different costs and the split is not arbitrary.

### 4.1 The split

**Native `@visx` charts for inline sparklines and tiles** — the session-list rows, the overview
tiles, the per-session drill-down header. Three reasons: they load with the SPA bundle, so there
is no auth round-trip before the first pixel; they need no Grafana credentials on the client at
all; and a sparkline over 24 hourly points is ~200 bytes of SVG, which an iframe cannot beat
(iframe minimum is ~300px of chrome before content).

**Grafana embeds only for the heavy per-session drill-down page** — the multi-series resource
view, the 30-day restart history, anything where the user wants to pan, zoom, and change the time
range. That is a full Grafana interaction model and reimplementing it in `@visx` is the difference
between a dashboard and a chart library.

The rule that keeps this honest: **if a user would never change the time range or zoom, it is
native.** Everything else is an embed. Panels 1–3, 6, 9, 13–15 above are native. Panels 2, 4, 5,
10, 14 in their drill-down form are embeds. The rule also happens to be the mobile answer
([ux](ux.md)): a 300px-wide iframe of a Grafana panel is unreadable on a phone, while a native
sparkline scales, and the drill-down page is the one place a phone user accepts a horizontally
scrolled embed.

### 4.2 Grafana embedding: the auth problem

`allow_embedding` (Grafana's `[security]` section; default `true` in 11.x but frequently set
explicitly) removes the `X-Frame-Options: deny` header. **It does not authenticate the viewer.** A dashboard served to an anonymous browser is still anonymous, and Grafana 11.3
defaults `dashboards` public-view access to *Viewers and editors* only. So embedding is three
problems: framing, identity, and datasource permissions.

| Option | Framing | Identity | Verdict |
|---|---|---|---|
| `allow_embedding = true` + anonymous Viewer role | solved | everyone on the LAN | Works, and the manager sits on the LB next to Grafana, so the exposure is the same shape. Leaks **every** dashboard in the instance, not just this one. (recommended as the v1 default, with the exposure stated) |
| Grafana **service account** token in the iframe URL | solved | the token | Bad as shipped: the token is in the DOM and in `document.referrer`. Only viable through a proxy that injects it server-side and strips it from the response |
| App-side proxy that fetches panels and re-serves them | solved | the app's own Grafana credentials | Most control, most code: you are reimplementing Grafana's render path |
| **Grafana Image Renderer** (`GF_RENDERING_*`) screenshot API | solved | server-side | The renderer service authenticates once; the app requests a PNG per panel and serves it. **No client credential at all**, no iframe, no `allow_embedding` question. The cost is a static image — no pan/zoom |
| SSO on the Grafana LB | solved | freeidp | The clean answer, and it is a Grafana-side project |

**(Recommended)**: ship `allow_embedding = true` with an anonymous Viewer role scoped to a
dedicated `cmux-manager` folder containing only this dashboard, and design the drill-down so the
iframe is an *enhancement* — the page renders native charts first and the embed replaces them when
it loads. If Grafana is unreachable or anonymous viewing is off, the page is still complete.
That also sidesteps the failure mode where a locked-down Grafana turns the drill-down page into a
blank rectangle.

Deep links, per session:

```
http://10.10.111.132/d/<uid>/cmux-manager-sessions
  ?var-namespace=ade-sandbox
  &var-session=cmux-dev
  &var-runtime=cmux
  &from=now-7d&to=now
  &orgId=1
  &kiosk=tv
```

`kiosk=tv` strips Grafana's chrome so the iframe is all panel. `var-session` is the parameter that
makes the deep link per-session and it must match the template variable name in §3.1 exactly —
`var-` prefixed, lowercase, hyphenated. A mismatch renders the dashboard at its default `All`
value, which looks like a working embed and shows the wrong session.

### 4.3 Where the JSON lives

`deploy/grafana/` in the repo, imported by `scripts/import-dashboards.sh` against
`POST /api/dashboards/db` with a Grafana service-account API token. Committing the JSON means the
dashboard is reviewed like code; the import script means the live instance is reproducible. The
`uid` is set explicitly in the JSON (`"uid": "cmux-manager-sessions"`) so the deep links above
survive a re-import — Grafana otherwise generates one and every re-import changes it.

---

## 5. Prometheus as a data source

The app reads the cluster Prometheus directly for inline charts. No proxy, no sidecar, no
Prometheus client library's query builder beyond a thin `internal/collector/prometheus.go`.

```
http://prometheus-operated.monitoring.svc.cluster.local:9090
http://prom-operator-kube-prometh-prometheus.monitoring.svc.cluster.local:9090
```

Both forms verified reachable; `http://10.43.226.253:9090` is the ClusterIP. The probe that
established it:

```bash
curl -s 'http://10.43.226.253:9090/api/v1/query?query=up' | head -c 400
# {"status":"success", ... "metric":{"job":"kubelet"}, ...}   6 series of up{job="kubelet"}
```

Use the **DNS form** in `config.yaml` (`prometheus.base_url`), not the ClusterIP: the ClusterIP of
an operator-managed Service is stable but is not *named* anything, and a comment saying
"10.43.226.253 is the ClusterIP of prom-operator-kube-prometh-prometheus" rots the moment the
operator is reinstalled. The DNS name is the contract.

### 5.1 When Prometheus is down

The failure mode to design against is a monitoring stack that is itself the dependency of the page
that monitors it. Rules:

1. **Never fail the page.** A failed range query returns HTTP 200 with the panels that succeeded
   and a `degraded` block naming the failure:

   ```json
   {
     "sessions": [...],
     "charts": [],
     "degraded": {
       "prometheus": {
         "url": "http://prometheus-operated.monitoring.svc.cluster.local:9090",
         "error": "dial tcp: lookup ... no such host",
         "since": "2026-12-17T06:41:02Z"
       }
     }
   }
   ```

   The SPA renders each empty tile as "no data — Prometheus unreachable" with the `since`
   timestamp. A tile that silently renders an empty axis is worse than one that says so, because
   the user reads absence of data as absence of load.

2. **Never block the request path.** The session list, detail, and log endpoints must not await a
   Prometheus query. Charts are a **separate endpoint** the SPA fetches after the primary data
   renders — `GET /api/v1/metrics/{range}`, shaped and named like every other route in
   [api](api.md) — so a slow or dead Prometheus costs charts and nothing else. This is the reason
   the charts are not folded into `/api/v1/sessions`.

3. **Count it.** `cmxweb_prometheus_query_errors_total{query=...}` and
   `cmxweb_prometheus_query_duration_seconds`. The manager's own `/metrics` still works when
   Prometheus is down, so the failure is observable from the very surface that is failing — the
   counter is scraped by the dead Prometheus's *last* successful scrape plus whatever the
   operator's remote-write retains, and the alert in §7 fires on the counter rising.

4. **Timeout hard, not soft.** `prometheus.timeout: 5s` in `config.yaml`. A range query over a
   dead-but-resolvable endpoint hangs on connect; without a hard timeout every chart request holds
   a goroutine and a connection for the OS default. 5s is long enough for a legitimate 30-day
   range query over 20 sessions and short enough that a hung connection does not pile up behind a
   page load.

### 5.2 Caching and debounce

| Layer | Policy | Why |
|---|---|---|
| Server cache | 30s TTL, keyed on `(query, start, end, step)` | Range queries for the same session and window are identical for 30s at 5m resolution. A 30s TTL makes the second viewer of a page free |
| Query fan-out | a fixed set of ~8 queries per page view, issued once | The classic way these pages get slow is N queries × M tiles × viewers. A fixed query set is bounded by construction |
| Client debounce | 5s on time-range or session change | Dragging a time slider fires a query per pixel otherwise |
| Step selection | `step = max(30s, (end-start)/250)` | ~250 points per series regardless of range; keeps the payload and the `@visx` path cost constant |
| Staleness marker | the cached response carries `cached_at` | The SPA can show "as of 06:41" rather than implying live |

The cache lives in `internal/collector`, in memory, per pod. With one replica there is no
coherence problem; at two replicas (§ v2 HA) the caches diverge harmlessly because each entry
expires independently and the values are 30 seconds old at worst.

---

## 6. Telemetry beyond metrics

### 6.1 Structured logs

`internal/logx` — JSON lines to stdout, one line per event, no stack-trace pretty printer (the
cluster's log pipeline is the kubelet's, not an ELK stack this project owns). `log.level` and
`log.format` come from `config.yaml`; `format` exists so a developer can set `text` locally and
read the output, and `json` in the manifest.

Every line carries, at minimum: `ts`, `level`, `msg`, `logger` (`api`\|`kube`\|`collector`\|
`lease`\|`auth`\|`prometheus`), plus `request_id` and `actor` on anything in the request path.
`request_id` is generated at the mux, propagated through the handler into the Kubernetes call, and
attached to the audit event — it is the only thing that ties a log line to an audit record.

The request log is a **separate stream** from the application log: one line per request at
`level=info` (and `warn` for `status_class >= 4xx`) with `route_group`, `method`, `path`,
`status`, `duration_ms`, `actor`, `mode`. It is deliberately not sampled — at one manager with a
handful of users, the volume is trivial and the value of an unsampled request log is that the
missing line means something. It also overlaps `cmxweb_http_requests_total` by design: the
counter answers "how many", the log answers "which".

### 6.2 Audit events

This is the security-relevant telemetry and it belongs here rather than only in
[deployment](deployment.md): the manager performs **cluster mutations** — restart, roll, scale,
key rotation, secret reveal, and `pods/exec` into a peer pod. An app with a web terminal and
`pods/exec create` in its Role is an app that must be able to answer *who ran what in whose
shell*.

Emitted through `internal/logx` as `logger=audit` JSON lines, and (v1.1, into Postgres) as rows.

| Field | Example | Notes |
|---|---|---|
| `ts` | `2026-12-17T06:41:02Z` | |
| `event` | `session.restart` | dotted, one namespace: `session.*`, `lease.*`, `config.*`, `auth.*`, `exec.*` |
| `actor` | `alice` / `oidc:…sub…` | the authenticated principal, never the pod name |
| `actor_mode` | `oidc` \| `local` \| `token` | which auth path produced it |
| `session` | `cmux-dev` | target, absent for namespace-level events |
| `request_id` | `01JD…` | joins the log line to the HTTP request |
| `source_ip` | `10.10.111.44` | `X-Forwarded-For`, first hop, taken from the LB not the client |
| `action` | `session.scale` | dotted like `event`, and in the code the two carry the same value; matches `cmxweb_actions_total{action=...}` exactly |
| `target` | `statefulset/cmux-dev` | the API object, so the audit record is readable without the app |
| `before` | `{"replicas":1,"image":"…@sha256:aaa…"}` | **the pre-change value**, not just the fact of change |
| `after` | `{"replicas":0}` | |
| `result` | `ok` \| `denied` \| `error` | `denied` is an event in its own right |
| `dry_run` | `false` | |

Three fields earn their keep:

- **`before`/`after`.** A secret rotation audited as "alice rotated `GH_TOKEN`" is only useful if
  you can recover the old value. [Deployment §12.3](deployment.md#123-the-design-consequence)
  makes this a requirement: the log is the recovery mechanism, because there is no backup of a
  patched Secret.
- **`result: denied`.** A failed authorisation is a *stronger* signal than a successful mutation.
  `cmxweb_auth_events_total{result="denied"}` is the aggregate; the audit event is the record of
  which session was being touched when it happened.
- **`exec.*` events.** Every exec session emits one at start (`event=exec.open`) and one at close
  (`event=exec.close`, with `duration_ms` and the exit status). The start event carries no
  command — capturing the command line is terminal recording, which is [plan](plan.md) 3.5 and a
  different privacy class. Start/exit is the audit floor.

### 6.3 Traces

**v2, optional, and stated plainly as such.** OpenTelemetry spans over the request path — mux →
auth → handler → informer/`kube` client → Prometheus query — would answer "why was this page
slow" better than the latency histogram does. It is not in v1 because: the app makes one kind of
downstream call, so there is no fan-out to attribute; the informer cache means most requests never
leave process; and adding an OTel SDK plus a collector is a standing operational dependency for a
single-replica manager. Revisit if the drill-down page's latency histogram shows a spread that
`route_group` cannot explain.

If it lands, it lands as `internal/logx`-adjacent spans exported over OTLP to whatever collector
exists at the time — not a Jaeger installed by this project.

---

## 7. Alerting

Alertmanager exists and is not installed by this project: `alertmanager-operated`,
`prom-operator-kube-prometh-alertmanager`, and the `alertmanagerconfigs.monitoring.coreos.com`
CRD are all present. Rules ship as a **`PrometheusRule`** in namespace `ade-sandbox`, selected the
same way the ServiceMonitor is — carry `release: prom-operator` and confirm the CR's
`ruleSelector` (not captured during recon; same caveat as `podMonitorSelector` in §2.3).

`make rules-check` runs `promtool check rules` over the rendered file, extracting `spec.groups`
first because promtool wants a bare `{groups: [...]}` document. It checks syntax and PromQL
parseability; it says nothing about whether the rules fire.

```yaml
# PrometheusRule for cmux-manager-web.
#
# Eight alerts, each chosen because it is actionable by the person who owns the sandboxes
# rather than by whoever owns Prometheus:
#
#   CmuxSessionNotReady      a session is down and nobody has noticed
#   CmuxSessionRestartStorm  a session is crash-looping: >3 restarts in 30m
#   CmuxManagerScrapeDown    the thing that watches the sandboxes stopped being watched
#   CmuxManagerPrometheusQueriesFailing  over half of API requests failing on a Prom query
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
    app.kubernetes.io/name: cmux-manager-web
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
```

The rate thresholds (`> 0.5`, `> 3`, `> 0`) are **starting points, not tuned values** (assumed).
They are set to fire on a handful of events per window so the first week is spent learning the
real distribution rather than silencing noise. `for: 0m` on the two counters that represent a
*point* fact — a restart storm, a blob mismatch — rather than a trend; those should fire on the
first observation and the alert is the record.

---

## 8. What this is deliberately not

| Not | Because |
|---|---|
| **A second monitoring stack** | Prometheus v2.55.1 is already running 54 targets with an operator, kube-state-metrics, node-exporter and an Alertmanager. This project adds one ServiceMonitor and one PrometheusRule. It does not install, upgrade, or configure any of them |
| **A second dashboard tool** | Grafana 11.3.0 exists at `10.10.111.132`. Native `@visx` charts cover the inline case where an iframe cannot; Grafana covers the drill-down. There is no third rendering path and no charting library beyond the two |
| **A metrics backend** | The app exports Prometheus text and reads PromQL. It does not store, downsample, or retain anything. Its own TSDB is whatever the cluster's is |
| **Per-agent token / cost accounting** | Cut to v2/v3 in [plan](plan.md#explicit-non-goals-for-v1). `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` live in `ade-agent-keys` and the config view shows their *fingerprint*; nothing meters spend against them. This is the expensive omission to get right later and the reason the Secret's key names are recorded rather than invented |
| **Log aggregation** | `internal/logx` writes structured JSON to stdout. It is not shipped anywhere, indexed, or retained by this project. The audit stream is queryable through the app in v1.1 (Postgres) and through the cluster's log pipeline if one exists by then |
| **Distributed tracing** | §6.3 — v2/optional, and explicitly not in v1 |
| **A Grafana replacement for the terminal** | The xterm.js over `pods/exec` path is an application feature, not a monitoring one. It appears in `cmxweb_exec_*` metrics and nowhere else |

---

## Open items

| Item | State |
|---|---|
| `podMonitorSelector` and `ruleSelector` values on the cluster's `Prometheus` CR | **Not captured during recon.** `serviceMonitorSelector: {matchLabels: {release: prom-operator}}` was. Carry the label on all three objects and the question is moot |
| Grafana `allow_embedding` value on the live 11.3.0 instance | Default in 11.x is `true`, but confirm by fetching `/` and inspecting `X-Frame-Options` before relying on the embed |
| Grafana dashboard `uid` | Set explicitly to `cmux-manager-sessions` in the JSON so §4.2's deep links survive a re-import |
| Grafana provisioning path — sidecar vs `POST /api/dashboards/db` | `(recommended)` sidecar if the existing install has one; otherwise the import script in §4.3 |
| Alert thresholds in §7 | Assumed starting points; retune after the first week |
| `cardinality-check` for `cmxweb_*` | Worth carrying from the sibling repo; the family that grows is `cmxweb_actions_total` |
| Whether the app's `/metrics` should be behind `--auth-metrics=token` | Only if `:8080` ever returns to the LoadBalancer ([deployment §6.5](deployment.md#65-services-and-the-certificate)) |