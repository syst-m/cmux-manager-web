package collector

// DefaultAllowlist is the allowlist content — this file, queries.go: one entry per metric family in
// observability.md §1.2 plus the five non-app series observability.md §3.1's panels 4, 5, 16, 17 and
// 18 read from cadvisor and kube-state-metrics.
//
// Two things about the expressions are load-bearing:
//
//   - They match the generated label sets exactly. A selector like `cmxweb_exec_sessions{namespace=
//     "ade-sandbox"}` compiles, ships, and returns nothing, because that family is labelled
//     {session, actor} and has no namespace — the failure mode observability.md §1.2 warns about
//     ("a metric named here and queried there is the contract"). Each expression below was written
//     against internal/metrics, not against the prose.
//   - Histograms are queried through their _bucket series, which is what Prometheus exposes and what
//     histogram_quantile consumes; a query naming cmxweb_exec_duration_seconds alone finds no series.
func DefaultAllowlist() *Allowlist {
	// Built once and shared: NewAllowlist validates the set (duplicate names, duplicate expressions, template
	// parse), and a deploy that ships a broken table should fail at startup rather than on the first
	// query.
	list, err := NewAllowlist(namedQueries...)
	if err != nil {
		panic("collector: default allowlist: " + err.Error())
	}
	return list
}

// namedQueries is the table. The Description column cites the observability.md §3.1 panel each query
// serves, so a reviewer can check a query against the doc row that required it without re-deriving it.
var namedQueries = []NamedQuery{
	// — sessions (panels 1, 2) —
	{
		Name: "sessions_by_runtime", Source: SourceApp, Version: "v1",
		Expr:        `sum by (runtime) (cmxweb_session_ready{namespace="{{.Namespace}}"})`,
		Description: "panel 1 — sessions by runtime and state",
	},
	{
		Name: "sessions_ready_total", Source: SourceApp, Version: "v1",
		Expr:        `sum(cmxweb_session_ready{namespace="{{.Namespace}}"})`,
		Description: "panel 2 — ready sessions, the left half of the ready-vs-total pair",
	},
	{
		Name: "sessions_total", Source: SourceApp, Version: "v1",
		Expr:        `count(cmxweb_sessions{namespace="{{.Namespace}}"})`,
		Description: "panel 2 — total sessions, the right half of the pair",
	},
	{
		Name: "session_info", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_sessions{namespace="{{.Namespace}}",session="{{.Session}}"}`,
		Description: "the session's own row: runtime and node labels, for a detail page header",
	},

	// — one session (panels 3, 6, 9, 11) —
	{
		Name: "session_ready", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_session_ready{namespace="{{.Namespace}}",session="{{.Session}}"}`,
		Description: "panel 1's per-session value: ready containers for one session",
	},
	{
		Name: "session_restarts", Source: SourceApp, Version: "v1",
		Expr:        `increase(cmxweb_session_restarts{namespace="{{.Namespace}}",session="{{.Session}}"}[1h])`,
		Description: "panel 3 — restart rate for one session",
	},
	{
		Name: "session_started", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_session_started{namespace="{{.Namespace}}",session="{{.Session}}"}`,
		Description: "the session's start timestamp as a metric, for the api.md §4.4 startedAt column",
	},
	{
		Name: "session_resource_request", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_session_resource_request{namespace="{{.Namespace}}",session="{{.Session}}"}`,
		Description: "panel 6's left side — requested cpu/memory",
	},
	{
		Name: "session_resource_limit", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_session_resource_limit{namespace="{{.Namespace}}",session="{{.Session}}"}`,
		Description: "panel 6's right side — limited cpu/memory",
	},
	{
		Name: "session_resource_ratio", Source: SourceApp, Version: "v1",
		Expr: `cmxweb_session_resource_limit{namespace="{{.Namespace}}",session="{{.Session}}"} / ` +
			`cmxweb_session_resource_request{namespace="{{.Namespace}}",session="{{.Session}}"}`,
		Description: "panel 6 — requested vs limit, per session",
	},
	{
		Name: "session_cpu", Source: SourceCadvisor, Version: "v1",
		Expr:        `rate(container_cpu_usage_seconds_total{namespace="{{.Namespace}}",pod="{{.Session}}"}[5m])`,
		Description: "panel 4 / api.md §4.6 — per-container CPU for the session sparklines",
	},
	{
		Name: "session_memory", Source: SourceCadvisor, Version: "v1",
		Expr:        `container_memory_working_set_bytes{namespace="{{.Namespace}}",pod="{{.Session}}"}`,
		Description: "panel 5 / api.md §4.6 — per-container memory working set",
	},
	{
		Name: "session_container_restarts", Source: SourceKubeStateMetrics, Version: "v1",
		Expr:        `kube_pod_container_status_restarts_total{namespace="{{.Namespace}}",pod="{{.Session}}"}`,
		Description: "panel 16's per-session form — cluster truth about restarts, deliberately not reconciled with session_restarts",
	},
	{
		Name: "session_pod_phase", Source: SourceKubeStateMetrics, Version: "v1",
		Expr:        `kube_pod_status_phase{namespace="{{.Namespace}}",pod="{{.Session}}"}`,
		Description: "panel 18's per-session form",
	},

	// — cadvisor and kube-state-metrics, namespace-wide (panels 16, 17, 18) —
	{
		Name: "pod_container_restarts", Source: SourceKubeStateMetrics, Version: "v1",
		Expr:        `kube_pod_container_status_restarts_total{namespace="{{.Namespace}}"}`,
		Description: "panel 16 — pod restart count (cluster truth)",
	},
	{
		Name: "pod_start_time", Source: SourceKubeStateMetrics, Version: "v1",
		Expr:        `time() - kube_pod_start_time{namespace="{{.Namespace}}"}`,
		Description: "panel 17 — pod age / age since last restart",
	},
	{
		Name: "pod_phase", Source: SourceKubeStateMetrics, Version: "v1",
		Expr:        `kube_pod_status_phase{namespace="{{.Namespace}}"}`,
		Description: "panel 18 — pod phase spread",
	},

	// — actions and auth (panels 7, 8, 13) —
	{
		Name: "actions_by_action", Source: SourceApp, Version: "v1",
		Expr:        `sum by (action) (rate(cmxweb_actions_total{session="{{.Session}}"}[30m]))`,
		Description: "panel 7 — action rate by type, for one session",
	},
	{
		Name: "actions_by_actor", Source: SourceApp, Version: "v1",
		Expr:        `sum by (actor) (increase(cmxweb_actions_total[24h]))`,
		Description: "panel 8 — action rate by actor",
	},
	{
		Name: "auth_events", Source: SourceApp, Version: "v1",
		Expr:        `sum by (mode, result) (rate(cmxweb_auth_events_total[30m]))`,
		Description: "panel 13 — auth outcome mix",
	},

	// — requests and exec (panels 9, 10, 11, 14) —
	{
		Name: "http_requests_by_route", Source: SourceApp, Version: "v1",
		Expr:        `sum by (route_group, method, status_class) (rate(cmxweb_http_requests_total[5m]))`,
		Description: "the request counter behind panel 14's latency panel",
	},
	{
		Name: "request_latency_p95", Source: SourceApp, Version: "v1",
		Expr: `histogram_quantile(0.95, sum by (le) ` +
			`(rate(cmxweb_http_request_duration_seconds_bucket{route_group="app"}[5m])))`,
		Description: "panel 14 — manager request latency p95",
	},
	{
		Name: "exec_sessions", Source: SourceApp, Version: "v1",
		Expr:        `sum(cmxweb_exec_sessions)`,
		Description: "panel 9 — exec sessions in flight, cluster-wide",
	},
	{
		Name: "session_exec_sessions", Source: SourceApp, Version: "v1",
		Expr:        `sum(cmxweb_exec_sessions{session="{{.Session}}"})`,
		Description: "panel 9's per-session form",
	},
	{
		Name: "session_exec_duration_p95", Source: SourceApp, Version: "v1",
		Expr: `histogram_quantile(0.95, sum by (le) ` +
			`(rate(cmxweb_exec_duration_seconds_bucket{session="{{.Session}}"}[5m])))`,
		Description: "panel 10 — exec session duration, per session",
	},
	{
		Name: "session_log_streams", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_log_streams{session="{{.Session}}"}`,
		Description: "panel 11 — log-stream health, per session",
	},
	{
		Name: "session_log_stream_lines", Source: SourceApp, Version: "v1",
		Expr:        `rate(cmxweb_log_stream_lines_total{session="{{.Session}}"}[5m])`,
		Description: "panel 11 — lines per second, per session",
	},
	{
		Name: "watch_reconnects", Source: SourceApp, Version: "v1",
		Expr:        `sum by (watch) (increase(cmxweb_watch_reconnects_total[1h]))`,
		Description: "panel 12 — watch reconnects",
	},

	// — the collector's own health, the build, and the registry (panels 15, and §1.2's self-metrics) —
	{
		Name: "build_info", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_build_info`,
		Description: "panel 15 — which build is running",
	},
	{
		Name: "cache_objects", Source: SourceApp, Version: "v1",
		Expr:        `cmxweb_cache_objects`,
		Description: "the informer cache's working set, per resource",
	},
	{
		Name: "prometheus_query_duration_p95", Source: SourceApp, Version: "v1",
		Expr: `histogram_quantile(0.95, sum by (le) ` +
			`(rate(cmxweb_prometheus_query_duration_seconds_bucket[5m])))`,
		Description: "the proxy's own upstream latency — the metric that distinguishes a slow Prometheus from a slow proxy",
	},
	{
		Name: "prometheus_query_errors", Source: SourceApp, Version: "v1",
		Expr:        `sum by (query) (increase(cmxweb_prometheus_query_errors_total[1h]))`,
		Description: "failed upstream queries per named query (observability.md §5)",
	},
	{
		Name: "registry_blob_mismatch", Source: SourceApp, Version: "v1",
		Expr:        `sum by (registry) (increase(cmxweb_registry_blob_mismatch_total[1h]))`,
		Description: "api.md §4.8's drift counter, per registry",
	},

	// — leases (panels 19, 20) — v1.1 metrics, on the allowlist now so M3 does not add a second gate —
	{
		Name: "lease_seconds_remaining", Source: SourceApp, Version: "v1.1",
		Expr:        `min(cmxweb_lease_seconds_remaining{session="{{.Session}}"})`,
		Description: "panel 19 — lease countdown, per session",
	},
	{
		Name: "leases_active", Source: SourceApp, Version: "v1.1",
		Expr:        `cmxweb_leases_active{session="{{.Session}}"}`,
		Description: "active leases, per session",
	},
	{
		Name: "leases_issued", Source: SourceApp, Version: "v1.1",
		Expr:        `sum by (reason) (rate(cmxweb_leases_issued_total{session="{{.Session}}"}[1h]))`,
		Description: "panel 20 — lease issue rate, per session",
	},
	{
		Name: "leases_revoked", Source: SourceApp, Version: "v1.1",
		Expr:        `sum by (reason) (rate(cmxweb_leases_revoked_total{session="{{.Session}}"}[1h]))`,
		Description: "panel 20's revoke half",
	},
}
