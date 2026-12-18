package metrics

// helpers_test.go — the small readers the two test files share. They go through
// prometheus.Registry.Gather() rather than through the collectors' Go API on purpose: Gather is the
// path /metrics renders through, so a label that Gather cannot see is a label a scrape cannot see.

import (
	"sort"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// gatherFamily returns the one family with this name from r's exposition.
func gatherFamily(t *testing.T, r *prometheus.Registry, name string) *dto.MetricFamily {
	t.Helper()
	fams, err := r.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, f := range fams {
		if f.GetName() == name {
			return f
		}
	}
	t.Fatalf("registry exposes no family named %q (it exposes %v)", name, familyNames(fams))
	return nil
}

// labelSet renders one metric's labels as a map.
func labelSet(m *dto.Metric) map[string]string {
	out := make(map[string]string, len(m.GetLabel()))
	for _, l := range m.GetLabel() {
		out[l.GetName()] = l.GetValue()
	}
	return out
}

// seriesOf returns every series in the family, each as its label set.
func seriesOf(t *testing.T, r *prometheus.Registry, name string) []map[string]string {
	t.Helper()
	metrics := gatherFamily(t, r, name).GetMetric()
	out := make([]map[string]string, 0, len(metrics))
	for _, m := range metrics {
		out = append(out, labelSet(m))
	}
	return out
}

// seriesCount is the family's cardinality: how many series it holds.
func seriesCount(t *testing.T, r *prometheus.Registry, name string) int {
	t.Helper()
	return len(gatherFamily(t, r, name).GetMetric())
}

// labelValues is the distinct set of values one label takes across the family's series.
func labelValues(t *testing.T, r *prometheus.Registry, name, label string) []string {
	t.Helper()
	seen := map[string]bool{}
	out := []string{}
	for _, s := range seriesOf(t, r, name) {
		v := s[label]
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// optionalValue is valueOf with the "no such series yet" case spelled out: the bool is false and the
// value 0 when the family holds no series with these labels — which is the baseline a reader wants
// before the first Inc/Set has happened.
func optionalValue(t *testing.T, r *prometheus.Registry, name string, want map[string]string) (float64, bool) {
	t.Helper()
	for _, m := range gatherFamily(t, r, name).GetMetric() {
		if !sameLabels(labelSet(m), want) {
			continue
		}
		switch {
		case m.GetGauge() != nil:
			return m.GetGauge().GetValue(), true
		case m.GetCounter() != nil:
			return m.GetCounter().GetValue(), true
		case m.GetUntyped() != nil:
			return m.GetUntyped().GetValue(), true
		}
		t.Fatalf("%s series %v is not a counter or gauge — read it with optionalCount", name, want)
	}
	return 0, false
}

// optionalSum and optionalCount are sumOf and sampleCount with the same "not yet" case: they return
// the zero value and false rather than failing when the series does not exist yet.
func optionalSum(t *testing.T, r *prometheus.Registry, name string, want map[string]string) (float64, bool) {
	t.Helper()
	for _, m := range gatherFamily(t, r, name).GetMetric() {
		if !sameLabels(labelSet(m), want) {
			continue
		}
		if m.GetHistogram() == nil {
			t.Fatalf("%s series %v is not a histogram", name, want)
		}
		return m.GetHistogram().GetSampleSum(), true
	}
	return 0, false
}

func optionalCount(t *testing.T, r *prometheus.Registry, name string, want map[string]string) (uint64, bool) {
	t.Helper()
	for _, m := range gatherFamily(t, r, name).GetMetric() {
		if !sameLabels(labelSet(m), want) {
			continue
		}
		if m.GetHistogram() == nil {
			t.Fatalf("%s series %v is not a histogram", name, want)
		}
		return m.GetHistogram().GetSampleCount(), true
	}
	return 0, false
}

// valueOf returns the value of the family's series carrying exactly these labels. Counters and
// gauges only; a histogram is read through sampleCount.
func valueOf(t *testing.T, r *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	for _, m := range gatherFamily(t, r, name).GetMetric() {
		if !sameLabels(labelSet(m), want) {
			continue
		}
		switch {
		case m.GetGauge() != nil:
			return m.GetGauge().GetValue()
		case m.GetCounter() != nil:
			return m.GetCounter().GetValue()
		case m.GetUntyped() != nil:
			return m.GetUntyped().GetValue()
		}
		t.Fatalf("%s series %v is not a counter or gauge — read it with sampleCount", name, want)
	}
	t.Fatalf("%s has no series with labels %v; it has %v", name, want, seriesOf(t, r, name))
	return 0
}

// sampleCount is the number of observations a histogram family's series has seen.
func sampleCount(t *testing.T, r *prometheus.Registry, name string, want map[string]string) uint64 {
	t.Helper()
	for _, m := range gatherFamily(t, r, name).GetMetric() {
		if !sameLabels(labelSet(m), want) {
			continue
		}
		if m.GetHistogram() == nil {
			t.Fatalf("%s series %v is not a histogram — read it with valueOf", name, want)
		}
		return m.GetHistogram().GetSampleCount()
	}
	t.Fatalf("%s has no histogram series with labels %v", name, want)
	return 0
}

// sumOf is the sum of a histogram family's series.
func sumOf(t *testing.T, r *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	for _, m := range gatherFamily(t, r, name).GetMetric() {
		if !sameLabels(labelSet(m), want) {
			continue
		}
		if m.GetHistogram() == nil {
			t.Fatalf("%s series %v is not a histogram", name, want)
		}
		return m.GetHistogram().GetSampleSum()
	}
	t.Fatalf("%s has no histogram series with labels %v", name, want)
	return 0
}

func sameLabels(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// diffStrings returns the entries of a that b does not contain, both sorted.
func diffStrings(a, b []string) []string {
	inB := map[string]int{}
	for _, s := range b {
		inB[s]++
	}
	out := []string{}
	count := map[string]int{}
	for _, s := range a {
		if count[s] < inB[s] {
			count[s]++
			continue
		}
		out = append(out, s)
	}
	return out
}

// seriesKey renders a label set as one comparable string — the canonical form of the series'
// identity. Two label sets are the same series if and only if their keys are equal.
func seriesKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+labels[k])
	}
	return strings.Join(out, ",")
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
