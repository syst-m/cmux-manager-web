package metrics

// registry_test.go — the hand-written half of the package: the registry itself and the four helpers
// internal/api calls (ObserveHTTP, SetBuildInfo, IncAuthEvent, IncAction), read back through the
// exposition.
//
// The families are contract 4 of the spec (docs/observability.md §1): the eight alerts in §7 query
// these series by name and by label, and §1.2's two defended labelling decisions — `route_group` and
// not `path`, `status_class` and not `status` — are the difference between a bounded cardinality and
// a series per URL. Both are asserted here as *sets*, not as samples: a renamed or widened label is
// a bug that only shows up as an empty panel in a dashboard three weeks later.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// The three route groups auth.Group names (internal/auth/routes.go), spelled as observability.md
// §1.2's help text and §1.1's table have them. The metrics package cannot import internal/auth —
// auth imports metrics — so the vocabulary is written out here, which is the only way this file can
// catch the group constants drifting away from the doc.
var documentedRouteGroups = []string{"app", "metrics", "open"}

// statusClassForNotModified is the status the implementation and its own docstring used to disagree
// about. registry.go's comment on StatusClass said `304 is a 2xx for alerting purposes (the request
// succeeded)` while the switch answers "3xx", because 304 is neither < 300 nor caught by the 2xx
// arm. The read path answers 304 constantly (api.md §1.5's If-None-Match), so it was not an edge
// case. WP21 settled it: observability.md §1.2 defines the label as the status class, the switch is
// the class, and the docstring is the side that moved — the constant stays "3xx" and
// TestStatusClassDocstringMatchesTheSwitch keeps the two files from drifting apart again.
const statusClassForNotModified = "3xx"

func TestStatusClass(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusContinue, "1xx"},
		{199, "1xx"},
		{http.StatusOK, "2xx"},
		{http.StatusNoContent, "2xx"},
		{299, "2xx"},
		{http.StatusMovedPermanently, "3xx"},
		{399, "3xx"},
		{http.StatusBadRequest, "4xx"},
		{http.StatusUnauthorized, "4xx"},
		{http.StatusNotFound, "4xx"},
		{499, "4xx"},
		{http.StatusInternalServerError, "5xx"},
		{http.StatusServiceUnavailable, "5xx"},
		{599, "5xx"},
		// The two the alerts actually query: 500 and 503 must land in the same class ("500 and 503
		// behave identically for alerting"), and 404 and 400 do not need separate series but may
		// share one.
		{http.StatusInternalServerError, "5xx"},
		{http.StatusServiceUnavailable, "5xx"},
		// NotModified: the documented 2xx (registry.go's own comment) versus the shipped 3xx.
		{http.StatusNotModified, statusClassForNotModified},
		// Below 100 is not a status a server writes. The 1xx guard is written `status >= 100`, so a
		// zero — an unset recorder — falls through to the `status < 300` arm and is classified 2xx.
		// Pinned because that is the classifier's behaviour for the only input it cannot receive.
		{0, "2xx"},
	}
	for _, tc := range cases {
		got := StatusClass(tc.status)
		if got == tc.want {
			continue
		}
		if tc.status == http.StatusNotModified {
			t.Errorf("StatusClass(304) = %q, want %q — §1.2 defines the label as the status class, so "+
				"the classifier is the reference and the docstring is the side that moved; "+
				"TestStatusClassDocstringMatchesTheSwitch pins the pair", got, tc.want)
			continue
		}
		t.Errorf("StatusClass(%d) = %q, want %q", tc.status, got, tc.want)
	}

	// The value set is closed: whatever a handler writes, the label only ever takes these.
	seen := map[string]bool{}
	for _, status := range []int{0, 100, 200, 299, 300, 301, 304, 399, 400, 401, 404, 418, 499, 500, 503} {
		seen[StatusClass(status)] = true
	}
	want := map[string]bool{"1xx": true, "2xx": true, "3xx": true, "4xx": true, "5xx": true}
	for class := range want {
		if !seen[class] {
			t.Errorf("StatusClass never returns %q across the status range", class)
		}
	}
	if len(seen) != len(want) {
		t.Errorf("StatusClass produced %d distinct values (%v), want the closed set %v",
			len(seen), seen, want)
	}
}

// classInQuotes finds every status class a doc comment names in quotes: "2xx", "5xx", …
var classInQuotes = regexp.MustCompile(`"([1-5]xx)"`)

// TestStatusClassDocstringMatchesTheSwitch reads registry.go and compares the classes StatusClass's
// doc comment names against the set the switch returns. The two used to disagree — the comment
// listed "2xx", "4xx", "5xx" and called a 304 a 2xx while the switch answers 3xx — and a docstring
// bug is invisible to every test that only calls the function. Parsing the file is the only way to
// pin the pair: observability.md §1.2 defines the label, the switch implements it, and now the
// comment cannot drift from either without failing a test in the same package.
func TestStatusClassDocstringMatchesTheSwitch(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "registry.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse registry.go: %v", err)
	}
	var doc string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "StatusClass" {
			continue
		}
		if fn.Doc == nil {
			t.Fatal("StatusClass has no doc comment — an exported helper in a package whose whole job " +
				"is documented labelling cannot be undocumented")
		}
		doc = fn.Doc.Text()
	}
	if doc == "" {
		t.Fatal("registry.go declares no StatusClass to document")
	}

	named := map[string]bool{}
	for _, match := range classInQuotes.FindAllStringSubmatch(doc, -1) {
		named[match[1]] = true
	}
	produced := map[string]bool{}
	for status := 0; status < 600; status++ {
		produced[StatusClass(status)] = true
	}
	for class := range produced {
		if !named[class] {
			t.Errorf("the switch returns %q but StatusClass's doc comment never names it", class)
		}
	}
	for class := range named {
		if !produced[class] {
			t.Errorf("StatusClass's doc comment names %q but the switch never returns it", class)
		}
	}

	// The sentence the finding was about, rebuilt from the code so the comment cannot answer the
	// question by dodging it.
	want := fmt.Sprintf("304 is a %s", StatusClass(http.StatusNotModified))
	if !strings.Contains(doc, want) {
		t.Errorf("StatusClass's doc comment does not contain %q — a comment that calls a 304 anything "+
			"other than what the classifier returns is the drift this test exists to catch", want)
	}
}

func TestObserveHTTPRecordsBothFamilies(t *testing.T) {
	const family = "cmxweb_http_requests_total"
	const duration = "cmxweb_http_request_duration_seconds"
	labels := map[string]string{"route_group": "app", "method": "POST", "status_class": "2xx"}

	beforeCount, _ := optionalCount(t, Registry(), duration, labels)
	beforeTotal, _ := optionalValue(t, Registry(), family, labels)

	ObserveHTTP("app", "POST", http.StatusOK, 0.25)

	if got := valueOf(t, Registry(), family, labels); got != beforeTotal+1 {
		t.Errorf("%s = %v after one ObserveHTTP, want %v — the counter did not move by exactly one",
			family, got, beforeTotal+1)
	}
	if got := sampleCount(t, Registry(), duration, labels); got != beforeCount+1 {
		t.Errorf("%s sample count = %d, want %d — the histogram missed the observation",
			duration, got, beforeCount+1)
	}
	if got := sumOf(t, Registry(), duration, labels); got < 0.25 {
		t.Errorf("%s sum = %v after observing 0.25s onto a sum that was already >= 0, want >= 0.25",
			duration, got)
	}

	// A 503 and a 500 are the same series: that is what `status_class` and not `status` buys.
	ObserveHTTP("app", "POST", http.StatusServiceUnavailable, 1)
	if got := valueOf(t, Registry(), family,
		map[string]string{"route_group": "app", "method": "POST", "status_class": "5xx"}); got != beforeTotal+1 {
		t.Errorf("a 503 landed on its own series instead of the 5xx class: %s = %v, want %v",
			family, got, beforeTotal+1)
	}
}

// TestObserveHTTPRouteGroupCardinalityIsBounded is the production-class assertion: the HTTP family's
// label set is closed and no request attribute other than the group, the verb and the status class
// can leak into it. observability.md §1.2's warning is that a per-path label "makes the series count
// a function of the URL space"; a handler that passed r.URL.Path instead of the route group would do
// exactly that, one series per session, and nothing but a cardinality gate would ever notice.
//
// The requests here span every status class over 25 distinct codes, under one group and verb, plus one
// observation per documented group. ObserveHTTP has no path parameter at all, so the family after the
// writes must be exactly the set of series it could have — one per (group, verb, class), never one
// per request. Any series outside that set is a request attribute becoming a label.
func TestObserveHTTPRouteGroupCardinalityIsBounded(t *testing.T) {
	const family = "cmxweb_http_requests_total"
	before := seriesOf(t, Registry(), family)

	statuses := []int{100, 101, 102, 103, 200, 201, 202, 203, 204, 301, 302, 304, 307, 308,
		400, 401, 403, 404, 409, 422, 429, 500, 502, 503, 504}
	wantClasses := map[string]bool{}
	for _, status := range statuses {
		wantClasses[StatusClass(status)] = true
		for _, group := range documentedRouteGroups {
			ObserveHTTP(group, "HEAD", status, 0.001)
		}
		ObserveHTTP("app", "GET", status, 0.001)
	}

	// The exact set the family is allowed to hold: whatever it held before, plus the (group, verb,
	// class) combinations these requests could have produced.
	allowed := map[string]bool{}
	for _, s := range before {
		allowed[seriesKey(s)] = true
	}
	for class := range wantClasses {
		for _, group := range documentedRouteGroups {
			allowed[seriesKey(map[string]string{"route_group": group, "method": "HEAD",
				"status_class": class})] = true
		}
		allowed[seriesKey(map[string]string{"route_group": "app", "method": "GET",
			"status_class": class})] = true
	}

	after := seriesOf(t, Registry(), family)
	held := map[string]bool{}
	for _, s := range before {
		held[seriesKey(s)] = true
	}
	grew := 0
	for _, s := range after {
		if !held[seriesKey(s)] {
			grew++
		}
	}
	if len(allowed) != len(after) {
		t.Errorf("%s holds %d series, the requests could have produced %d — it grew by %d over %d "+
			"requests spanning %d status classes and %d groups; anything request-shaped (a path, a "+
			"token) is becoming a label", family, len(after), len(allowed), grew,
			4*len(statuses), len(wantClasses), len(documentedRouteGroups))
	}
	for _, s := range after {
		if !allowed[seriesKey(s)] {
			t.Errorf("series %v was not produced by any request's (group, verb, class) triple", s)
		}
	}

	for _, s := range after {
		if len(s) != 3 {
			t.Errorf("series %v has %d labels, want exactly 3 — the label set is not closed", s, len(s))
		}
		for _, forbidden := range []string{"path", "url", "handler", "route", "status", "actor", "token"} {
			if _, ok := s[forbidden]; ok {
				t.Errorf("series %v carries a %q label — observability.md §1.2 bounds the HTTP "+
					"series at route_group × method × status_class", s, forbidden)
			}
		}
		if group := s["route_group"]; !contains(documentedRouteGroups, group) {
			t.Errorf("series %v has route_group=%q, outside the documented set %v — the route table's "+
				"vocabulary drifted from the doc, and every alert keying on the group breaks with it",
				s, group, documentedRouteGroups)
		}
	}

	groups := labelValues(t, Registry(), family, "route_group")
	if len(groups) != len(documentedRouteGroups) {
		t.Errorf("route_group takes %d distinct values %v across the suite, want the documented %v",
			len(groups), groups, documentedRouteGroups)
	}
}

func TestSetBuildInfoIsPermanentlyOne(t *testing.T) {
	SetBuildInfo("0.1.0-test", "abc1234")

	labels := map[string]string{"version": "0.1.0-test", "commit": "abc1234"}
	if got := valueOf(t, Registry(), "cmxweb_build_info", labels); got != 1 {
		t.Errorf("cmxweb_build_info{version=%q,commit=%q} = %v, want 1 — the gauge attaches "+
			"dimensions, it does not measure a quantity", labels["version"], labels["commit"], got)
	}
	// §1.3: the only metric guaranteed to exist before any informer syncs.
	if series := seriesOf(t, Registry(), "cmxweb_build_info"); len(series) == 0 {
		t.Fatal("cmxweb_build_info has no series")
	}
}

func TestIncAuthEventCountsOutcomes(t *testing.T) {
	const family = "cmxweb_auth_events_total"

	IncAuthEvent("local", "success")
	IncAuthEvent("local", "success")
	IncAuthEvent("oidc", "denied")

	if got := valueOf(t, Registry(), family,
		map[string]string{"mode": "local", "result": "success"}); got < 2 {
		t.Errorf("%s{mode=local,result=success} = %v, want at least 2", family, got)
	}
	if got := valueOf(t, Registry(), family,
		map[string]string{"mode": "oidc", "result": "denied"}); got < 1 {
		t.Errorf("%s{mode=oidc,result=denied} = %v, want at least 1", family, got)
	}
	// The two §7 alert selectors need both: result!=="success" and the unfiltered total.
	IncAuthEvent("token", "error")
	deniedOrErrored := 0.0
	for _, s := range seriesOf(t, Registry(), family) {
		if s["result"] != "success" {
			deniedOrErrored += valueOf(t, Registry(), family, s)
		}
	}
	if deniedOrErrored < 2 {
		t.Errorf("sum of %s where result != \"success\" = %v, want >= 2 — the CmuxAuthFailureSpike "+
			"selector would read the wrong thing", family, deniedOrErrored)
	}
}

func TestIncActionCountsMutations(t *testing.T) {
	const family = "cmxweb_actions_total"
	const session = "sess-actions-test"

	before, _ := optionalValue(t, Registry(), family,
		map[string]string{"action": "restart", "actor": "alice", "session": session})

	IncAction("restart", "alice", session)
	IncAction("restart", "alice", session)

	if got := valueOf(t, Registry(), family,
		map[string]string{"action": "restart", "actor": "alice", "session": session}); got != before+2 {
		t.Errorf("%s{action=restart,actor=alice,session=%s} = %v, want %v — the audit event and the "+
			"metric disagree about who did what", family, session, got, before+2)
	}
	// §1.2 names this family as the one whose session × actor product grows with usage: a distinct
	// actor must be a distinct series, not a merged one.
	bobBefore, _ := optionalValue(t, Registry(), family,
		map[string]string{"action": "restart", "actor": "bob", "session": session})
	IncAction("restart", "bob", session)
	if got := valueOf(t, Registry(), family,
		map[string]string{"action": "restart", "actor": "bob", "session": session}); got != bobBefore+1 {
		t.Errorf("bob's series = %v, want %v — actors are not separate series", got, bobBefore+1)
	}
}

// TestMustRegisterRejectsADuplicateRegistration covers the init-time registrar: a family whose name
// is already taken must fail at process start rather than serve a partial /metrics. The happy path
// registers a collector of its own and unregisters it again, so the exact-set test above sees the
// documented families and not this test's probe.
func TestMustRegisterRejectsADuplicateRegistration(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("mustRegister accepted a duplicate collector — the registry would serve a " +
				"partial surface without saying so")
		}
		msg, ok := r.(string)
		if !ok {
			t.Fatalf("mustRegister panicked with %T(%v), want the prefixed error string", r, r)
		}
		if !strings.HasPrefix(msg, "metrics: ") {
			t.Errorf("panic = %q, want it prefixed with \"metrics: \" so the startup log says which "+
				"package refused to register", msg)
		}
	}()
	mustRegister(HTTPRequestsTotal)
}

// TestMustRegisterAcceptsANewCollector is the other half of the same guard: the registrar is not
// broken, it only refuses what it already holds.
func TestMustRegisterAcceptsANewCollector(t *testing.T) {
	probe := prometheus.NewGauge(prometheus.GaugeOpts{Name: "cmxweb_test_probe_gauge", Help: "probe"})
	probe.Set(7)
	mustRegister(probe)
	t.Cleanup(func() { _ = registry.Unregister(probe) })

	if got := valueOf(t, Registry(), "cmxweb_test_probe_gauge", nil); got != 7 {
		t.Errorf("probe gauge = %v, want 7", got)
	}
}

// TestPromhttpServesTheDocumentedSeries renders the registry the way internal/api/metrics.go does —
// promhttp.HandlerFor(metrics.Registry(), …) — and reads the text back. Everything above asserts
// through Gather(); this asserts through the bytes the scrape actually receives, which is where a
// renamed metric shows up in a dashboard.
func TestPromhttpServesTheDocumentedSeries(t *testing.T) {
	ObserveHTTP("app", "GET", http.StatusUnauthorized, 0.01)
	ObserveHTTP("open", "GET", http.StatusOK, 0.001)
	ObserveHTTP("metrics", "GET", http.StatusOK, 0.002)
	LeasesActive.WithLabelValues("sess-exposition").Set(2)

	srv := httptest.NewServer(promhttp.HandlerFor(Registry(), promhttp.HandlerOpts{}))
	t.Cleanup(srv.Close)

	resp, err := srv.Client().Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /metrics: %v", err)
	}
	text := string(body)

	// The label ordering the exposition prints is alphabetical, so a caller-written expectation that
	// spells them in declaration order is exactly the kind of thing this check should not swallow.
	mustContain(t, text, `cmxweb_http_requests_total{method="GET",route_group="app",status_class="4xx"} `)
	mustContain(t, text, `cmxweb_http_requests_total{method="GET",route_group="open",status_class="2xx"} `)
	mustContain(t, text, `cmxweb_http_requests_total{method="GET",route_group="metrics",status_class="2xx"} `)
	mustContain(t, text, `cmxweb_http_request_duration_seconds_count{method="GET",route_group="app",status_class="4xx"} `)
	mustContain(t, text, `cmxweb_leases_active{session="sess-exposition"} 2`)
	mustContain(t, text, `# TYPE cmxweb_build_info gauge`)
	mustContain(t, text, `cmxweb_build_info{commit="abc1234",version="0.1.0-test"} 1`)

	for _, name := range append([]string{}, familyNamesOf(text)...) {
		if !strings.HasPrefix(name, "cmxweb_") {
			t.Errorf("the scrape serves %q, which is not a cmxweb_ family — internal/api serves "+
				"this registry and nothing else", name)
		}
	}
}

func mustContain(t *testing.T, body, want string) {
	t.Helper()
	if strings.Contains(body, want) {
		return
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, want) {
			return
		}
	}
	t.Errorf("the exposition has no line beginning %q", want)
}

// familyNamesOf lists the family names a rendered exposition carries, from its TYPE comments.
func familyNamesOf(body string) []string {
	out := []string{}
	for _, line := range strings.Split(body, "\n") {
		rest, ok := strings.CutPrefix(line, "# TYPE ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, " ")
		out = append(out, name)
	}
	return out
}
