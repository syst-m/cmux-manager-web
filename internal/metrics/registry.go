// Package metrics holds the cmxweb_* self-metrics surface: one prometheus registry and one
// collector family per file (docs/deployment.md §2: "the cmxweb_* registry; one family per file").
//
// The family names are not invented here — docs/observability.md §1.2 tabulates them and §7 lists
// the eight alerts that query them, so a metric named here and queried there is the contract. A
// family that exists here but not there, or the reverse, is a defect in one of the two files.
//
// Two labelling decisions from observability.md §1.2 are encoded in the helpers below rather than
// left to call sites: `route_group` and not `path` on the HTTP families (a per-path label makes
// the series count a function of the URL space), and `status_class` and not `status` (500 and 503
// alert identically; 404 and 400 do not need separate series).
package metrics

import "github.com/prometheus/client_golang/prometheus"

// registry is the single registry the /metrics handler serves (observability.md §1.1: one mux,
// three auth policies — the surface is one endpoint, not one per package).
var registry = prometheus.NewRegistry()

// Registry returns the process registry. internal/api serves it through promhttp at /metrics,
// gated by the metrics route group rather than by --auth (docs/api.md §2.1).
func Registry() *prometheus.Registry { return registry }

// mustRegister is the init-time registrar for the family files. A duplicate collector name is a
// programming error caught at process start, which is cheaper than a /metrics handler that
// silently serves a partial surface.
func mustRegister(cs ...prometheus.Collector) {
	for _, c := range cs {
		if err := registry.Register(c); err != nil {
			panic("metrics: " + err.Error())
		}
	}
}

// StatusClass reduces an HTTP status code to the observability.md §1.2 label value: one of "1xx",
// "2xx", "3xx", "4xx", "5xx". §1.2's decision is "`status_class`, not `status`. `500` and `503`
// behave identically for alerting; `404` and `400` do not need separate series." — the label is the
// hundred, so a 304 is a 3xx, which is what the switch below returns. The comment used to read "304
// is a 2xx for alerting purposes (the request succeeded)"; the docstring was the side that drifted
// and registry_test.go pins the shipped class.
func StatusClass(status int) string {
	switch {
	case status >= 100 && status < 200:
		return "1xx"
	case status < 300:
		return "2xx"
	case status < 400:
		return "3xx"
	case status < 500:
		return "4xx"
	default:
		return "5xx"
	}
}

// ObserveHTTP records one request against the two HTTP families. Called from the mux middleware in
// internal/api, which is the only place that knows the route group the request matched.
func ObserveHTTP(routeGroup, method string, status int, seconds float64) {
	class := StatusClass(status)
	HTTPRequestsTotal.WithLabelValues(routeGroup, method, class).Inc()
	HTTPRequestDurationSeconds.WithLabelValues(routeGroup, method, class).Observe(seconds)
}

// SetBuildInfo stamps the ldflags-injected identity onto cmxweb_build_info (observability.md
// §1.3: the gauge is permanently 1 because its job is to attach dimensions, and it is the only
// metric guaranteed to exist before any informer syncs).
func SetBuildInfo(version, commit string) {
	BuildInfo.WithLabelValues(version, commit).Set(1)
}

// IncAuthEvent counts an authentication outcome (docs/api.md §6.1 / observability.md §6.2):
// mode is oidc|local|token|none and result is success|denied|error.
func IncAuthEvent(mode, result string) { AuthEventsTotal.WithLabelValues(mode, result).Inc() }

// IncAction counts a completed mutation; `action` matches the audit event's action field exactly
// (observability.md §6.2: "matches cmxweb_actions_total{action=...} exactly").
func IncAction(action, actor, session string) {
	ActionsTotal.WithLabelValues(action, actor, session).Inc()
}
