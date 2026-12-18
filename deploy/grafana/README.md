# deploy/grafana/

The **cmux-manager sessions dashboard**, shipped as JSON so a dashboard change is a PR and
reviewable like code. Specified in `docs/observability.md` §3 (dashboards) and §4.3 (where the
JSON lives); the panel list it is built from is §3.1.

## Files

| File | What |
|---|---|
| `cmux-manager-sessions.json` | The dashboard. `"uid": "cmux-manager-sessions"` is set **explicitly** — Grafana otherwise generates one on import and every re-import changes it, breaking the deep links (`http://10.10.111.132/d/cmux-manager-sessions?...`) that the SPA's drill-down page embeds. |

Target: **Grafana 11.3.0** at `10.10.111.132:80` — the cluster's existing install, not a new
release. Provisioned through its existing config, not through Helm.

## Import paths

Two, both fine; the doc prefers whichever the live install already has (observability.md §3,
Open items):

1. **Sidecar.** If the existing Grafana install runs a sidecar that watches a label/namespace,
   point it at this file. No Grafana reinstall either way.
2. **API import.** `scripts/import-dashboards.sh` (WP2 owns `scripts/`) against
   `POST /api/dashboards/db` with a Grafana service-account API token:

   ```sh
   curl -sf -H "Authorization: Bearer $GRAFANA_TOKEN" -H 'Content-Type: application/json' \
     -d "$(jq -n --argjson d "$(cat cmux-manager-sessions.json)" \
           '{dashboard: $d, folderUid: "", overwrite: true, message: "import"}')" \
     http://10.10.111.132/api/dashboards/db
   ```

   Because the uid is fixed in the JSON, re-imports overwrite the same dashboard instead of
   forking a new one.

## Datasource

The dashboard's `DS_PROMETHEUS` is a **datasource-type template variable** (`type: datasource`,
query `prometheus`), so import does not depend on a datasource uid that happens to exist on the
target instance — the importer (or a human, once) picks the cluster's Prometheus at import time.
The job label of the scrape target is `cmux-manager-web` (the ServiceMonitor's name) and it does
not match the cluster's existing job naming convention — noted in the dashboard's own description,
as observability.md §2.2 asks.

## Template variables

Per observability.md §3.1, every panel filters on namespace:

- `$namespace` — `label_values(cmxweb_sessions, namespace)`, default `ade-sandbox`. This is what
  makes the dashboard reusable when plan 3.6 widens the app's scope beyond `ade-sandbox`.
- `$session` — `label_values(cmxweb_sessions, session)`. The deep-link parameter `var-session`
  must match this name exactly (lowercase, hyphenated); a mismatch renders at the default `All`
  and looks like a working embed showing the wrong session.
- `$runtime` — `label_values(cmxweb_sessions, runtime)`.

## Panel rows

Five rows; panels 4, 5 (cadvisor via `job="kubelet"`) and 16–18 (kube-state-metrics) are
**deliberately not app metrics**. The doc's composite panels ("stat + table" etc.) are shipped as
adjacent pairs. Panels 16–18 sit side by side with the app's own `cmxweb_session_restarts`
panel on purpose: when the app says "0 restarts" and
`kube_pod_container_status_restarts_total` says 3, the informer is stale — that gap is a finding,
not a mystery, and the dashboard must not hide it.