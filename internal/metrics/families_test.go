package metrics

// families_test.go — the contract test for the cmxweb_* surface (docs/observability.md §1.2, the
// table the family files were generated from by internal/metrics/generate.py).
//
// The family files are generated, so "does the code match the table" looks like a question the
// generator already answers — and `generate.py --check` does answer it for the committed bytes. What
// it does not answer is the question a dashboard actually asks: does the registry *serve* these
// families, with these names, these types and these label sets? A renamed metric breaks every panel
// and every alert rule that queries it, silently, in both directions:
//
//   - a family the doc lists and the registry does not serve → the alert silently never fires;
//   - a family the registry serves and the doc does not list → the panel silently reads nothing,
//     or an operator budgets cardinality against the wrong set.
//
// So the table below is transcribed from the doc independently of generate.py's own copy, and the
// assertions read it back through prometheus.Registry.Gather() — the same call /metrics renders
// through. That keeps the test independent of the generator: if generate.py's table and the doc
// disagree, this file fails rather than agreeing with itself.

import (
	"sort"
	"testing"

	"strings"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// familyContract is one row of observability.md §1.2: the metric name, its Prometheus type, its
// label set, the family variable that implements it, and a seed that writes one series so Gather
// has something to return. Labels are listed in declaration order — that is the order Describe
// emits them; the exposition sorts them, so the order here is the code's and not the wire's.
type familyContract struct {
	name      string
	typ       string
	labels    []string
	collector prometheus.Collector
	seed      func(values ...string)
	values    []string
}

// The table, transcribed from docs/observability.md §1.2. Names, types and labels are verbatim; the
// seed values are chosen to be plausible rather than meaningful.
var familyContracts = []familyContract{
	{
		name: "cmxweb_build_info", typ: "gauge", labels: []string{"version", "commit"},
		collector: BuildInfo,
		seed:      func(v ...string) { BuildInfo.WithLabelValues(v...).Set(1) },
		values:    []string{"0.1.0-test", "abc1234"},
	},
	{
		name: "cmxweb_sessions", typ: "gauge", labels: []string{"namespace", "session", "runtime"},
		collector: Sessions,
		seed:      func(v ...string) { Sessions.WithLabelValues(v...).Set(1) },
		values:    []string{"ade-sandbox", "sess-one", "cmux"},
	},
	{
		name: "cmxweb_session_ready", typ: "gauge",
		labels:    []string{"namespace", "session", "runtime", "node"},
		collector: SessionReady,
		seed:      func(v ...string) { SessionReady.WithLabelValues(v...).Set(1) },
		values:    []string{"ade-sandbox", "sess-one", "cmux", "node-1"},
	},
	{
		name: "cmxweb_session_started", typ: "gauge", labels: []string{"namespace", "session"},
		collector: SessionStarted,
		seed:      func(v ...string) { SessionStarted.WithLabelValues(v...).Set(1) },
		values:    []string{"ade-sandbox", "sess-one"},
	},
	{
		name: "cmxweb_session_restarts", typ: "gauge", labels: []string{"namespace", "session"},
		collector: SessionRestarts,
		seed:      func(v ...string) { SessionRestarts.WithLabelValues(v...).Set(3) },
		values:    []string{"ade-sandbox", "sess-one"},
	},
	{
		name: "cmxweb_session_resource_limit", typ: "gauge",
		labels:    []string{"namespace", "session", "resource"},
		collector: SessionResourceLimit,
		seed:      func(v ...string) { SessionResourceLimit.WithLabelValues(v...).Set(2) },
		values:    []string{"ade-sandbox", "sess-one", "cpu"},
	},
	{
		name: "cmxweb_session_resource_request", typ: "gauge",
		labels:    []string{"namespace", "session", "resource"},
		collector: SessionResourceRequest,
		seed:      func(v ...string) { SessionResourceRequest.WithLabelValues(v...).Set(1) },
		values:    []string{"ade-sandbox", "sess-one", "memory"},
	},
	{
		name: "cmxweb_actions_total", typ: "counter", labels: []string{"action", "actor", "session"},
		collector: ActionsTotal,
		seed:      func(v ...string) { ActionsTotal.WithLabelValues(v...).Inc() },
		values:    []string{"restart", "alice", "sess-one"},
	},
	{
		name: "cmxweb_exec_sessions", typ: "gauge", labels: []string{"session", "actor"},
		collector: ExecSessions,
		seed:      func(v ...string) { ExecSessions.WithLabelValues(v...).Set(1) },
		values:    []string{"sess-one", "alice"},
	},
	{
		name: "cmxweb_exec_duration_seconds", typ: "histogram",
		labels:    []string{"session", "actor", "result"},
		collector: ExecDurationSeconds,
		seed:      func(v ...string) { ExecDurationSeconds.WithLabelValues(v...).Observe(0.5) },
		values:    []string{"sess-one", "alice", "ok"},
	},
	{
		name: "cmxweb_log_streams", typ: "gauge", labels: []string{"session", "container"},
		collector: LogStreams,
		seed:      func(v ...string) { LogStreams.WithLabelValues(v...).Set(1) },
		values:    []string{"sess-one", "ade-agent"},
	},
	{
		name: "cmxweb_log_stream_lines_total", typ: "counter", labels: []string{"session", "container"},
		collector: LogStreamLinesTotal,
		seed:      func(v ...string) { LogStreamLinesTotal.WithLabelValues(v...).Inc() },
		values:    []string{"sess-one", "ade-agent"},
	},
	{
		name: "cmxweb_watch_reconnects_total", typ: "counter", labels: []string{"watch"},
		collector: WatchReconnectsTotal,
		seed:      func(v ...string) { WatchReconnectsTotal.WithLabelValues(v...).Inc() },
		values:    []string{"pods"},
	},
	{
		name: "cmxweb_cache_objects", typ: "gauge", labels: []string{"resource"},
		collector: CacheObjects,
		seed:      func(v ...string) { CacheObjects.WithLabelValues(v...).Set(1) },
		values:    []string{"pods"},
	},
	{
		name: "cmxweb_auth_events_total", typ: "counter", labels: []string{"mode", "result"},
		collector: AuthEventsTotal,
		seed:      func(v ...string) { AuthEventsTotal.WithLabelValues(v...).Inc() },
		values:    []string{"local", "success"},
	},
	{
		name: "cmxweb_http_requests_total", typ: "counter",
		labels:    []string{"route_group", "method", "status_class"},
		collector: HTTPRequestsTotal,
		seed:      func(v ...string) { HTTPRequestsTotal.WithLabelValues(v...).Inc() },
		values:    []string{"app", "GET", "2xx"},
	},
	{
		name: "cmxweb_http_request_duration_seconds", typ: "histogram",
		labels:    []string{"route_group", "method", "status_class"},
		collector: HTTPRequestDurationSeconds,
		seed:      func(v ...string) { HTTPRequestDurationSeconds.WithLabelValues(v...).Observe(0.01) },
		values:    []string{"app", "GET", "2xx"},
	},
	{
		name: "cmxweb_prometheus_query_errors_total", typ: "counter", labels: []string{"query"},
		collector: PrometheusQueryErrorsTotal,
		seed:      func(v ...string) { PrometheusQueryErrorsTotal.WithLabelValues(v...).Inc() },
		values:    []string{"session_charts"},
	},
	{
		name: "cmxweb_prometheus_query_duration_seconds", typ: "histogram", labels: []string{"query"},
		collector: PrometheusQueryDurationSeconds,
		seed:      func(v ...string) { PrometheusQueryDurationSeconds.WithLabelValues(v...).Observe(0.25) },
		values:    []string{"session_charts"},
	},
	{
		name: "cmxweb_lease_seconds_remaining", typ: "gauge", labels: []string{"session", "principal"},
		collector: LeaseSecondsRemaining,
		seed:      func(v ...string) { LeaseSecondsRemaining.WithLabelValues(v...).Set(900) },
		values:    []string{"sess-one", "alice"},
	},
	{
		name: "cmxweb_leases_active", typ: "gauge", labels: []string{"session"},
		collector: LeasesActive,
		seed:      func(v ...string) { LeasesActive.WithLabelValues(v...).Set(1) },
		values:    []string{"sess-one"},
	},
	{
		name: "cmxweb_leases_issued_total", typ: "counter",
		labels:    []string{"session", "principal", "reason"},
		collector: LeasesIssuedTotal,
		seed:      func(v ...string) { LeasesIssuedTotal.WithLabelValues(v...).Inc() },
		values:    []string{"sess-one", "alice", "initial"},
	},
	{
		name: "cmxweb_leases_revoked_total", typ: "counter",
		labels:    []string{"session", "principal", "reason"},
		collector: LeasesRevokedTotal,
		seed:      func(v ...string) { LeasesRevokedTotal.WithLabelValues(v...).Inc() },
		values:    []string{"sess-one", "alice", "expiry"},
	},
	{
		name: "cmxweb_registry_blob_mismatch_total", typ: "counter", labels: []string{"registry"},
		collector: RegistryBlobMismatchTotal,
		seed:      func(v ...string) { RegistryBlobMismatchTotal.WithLabelValues(v...).Inc() },
		values:    []string{"registry.ade-sandbox.svc"},
	},
}

// TestFamilyNamesTypesAndLabelsMatchTheDoc checks each family in isolation: the contract's collector
// goes into a registry of its own, one series is written, and the gathered result must be a single
// family with the documented name, the documented Prometheus type and the documented label set —
// exactly, no more and no fewer. Gather sorts the labels of a series alphabetically, so the set is
// what the contract fixes and the order the family files declare is not observable here.
//
// A private registry per row is what makes this meaningful: gathered against the process registry it
// would return every family at once and one row's assertion would be drowned in the rest.
func TestFamilyNamesTypesAndLabelsMatchTheDoc(t *testing.T) {
	for _, fc := range familyContracts {
		t.Run(fc.name, func(t *testing.T) {
			r := prometheus.NewRegistry()
			fc.seed(fc.values...)

			// The collectors are registered into the process registry at init; registering the same
			// collector into this one is what lets the family be gathered on its own.
			if err := r.Register(fc.collector); err != nil {
				t.Fatalf("register %s in a private registry: %v", fc.name, err)
			}

			fams, err := r.Gather()
			if err != nil {
				t.Fatalf("gather %s: %v", fc.name, err)
			}
			if len(fams) != 1 {
				t.Fatalf("the private registry gathered %d families (%v), want exactly 1 — "+
					"%s leaked into it or registered a second collector",
					len(fams), familyNames(fams), fc.name)
			}
			got := fams[0]
			if got.GetName() != fc.name {
				t.Errorf("family name = %q, want %q — a rename breaks every panel and every alert "+
					"rule querying the old name", got.GetName(), fc.name)
			}
			if gotType := strings.ToLower(dto.MetricType_name[int32(got.GetType())]); gotType != fc.typ {
				t.Errorf("%s type = %q, want %q", fc.name, gotType, fc.typ)
			}
			if got.GetHelp() == "" {
				t.Errorf("%s has no HELP line — the scrape would serve the samples without the text "+
					"that makes them readable", fc.name)
			}
			if len(got.GetMetric()) == 0 {
				t.Fatalf("%s gathered zero series — the seed wrote none", fc.name)
			}
			for i, m := range got.GetMetric() {
				gotLabels := make([]string, 0, len(m.GetLabel()))
				for _, l := range m.GetLabel() {
					gotLabels = append(gotLabels, l.GetName())
				}
				sort.Strings(gotLabels)
				want := append([]string{}, fc.labels...)
				sort.Strings(want)
				if !equalStrings(gotLabels, want) {
					t.Errorf("%s metric[%d] labels = %v, want %v", fc.name, i, gotLabels, want)
				}
			}
		})
	}
}

// TestGlobalRegistryServesExactlyTheDocumentedFamilies is the other direction: the registry /metrics
// serves must contain every documented family and nothing else. A family registered here and absent
// from the doc is cardinality nobody budgeted; a family the doc lists and this registry does not
// serve is an alert that never fires.
func TestGlobalRegistryServesExactlyTheDocumentedFamilies(t *testing.T) {
	for _, fc := range familyContracts {
		fc.seed(fc.values...)
	}

	fams, err := Registry().Gather()
	if err != nil {
		t.Fatalf("gather the process registry: %v", err)
	}

	got := familyNames(fams)
	want := make([]string, 0, len(familyContracts))
	for _, fc := range familyContracts {
		want = append(want, fc.name)
	}
	sort.Strings(want)

	if missing := diffStrings(want, got); len(missing) > 0 {
		t.Errorf("documented but not served: %v", missing)
	}
	if extra := diffStrings(got, want); len(extra) > 0 {
		t.Errorf("served but not documented: %v", extra)
	}
	if len(got) != len(familyContracts) {
		t.Errorf("the registry serves %d families, the doc tabulates %d", len(got), len(familyContracts))
	}
	for _, name := range got {
		if len(name) < 7 || name[:7] != "cmxweb_" {
			t.Errorf("family %q does not carry the house prefix — observability.md §1.2 fixes it", name)
		}
	}
}

// familyNames renders the gathered families' names, sorted, for a readable failure message.
func familyNames(fams []*dto.MetricFamily) []string {
	out := make([]string, 0, len(fams))
	for _, f := range fams {
		out = append(out, f.GetName())
	}
	sort.Strings(out)
	return out
}
