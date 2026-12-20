package collector

// prometheus_test.go — WP11's internal/collector tests, first file: the scrape/normalise path.
// A roundTripFunc standing in for Prometheus answers with canned payloads, and what is pinned is
// the normalisation contract: each resultType decodes to its own shape, a sample's Unix timestamp
// keeps its fractional seconds, the value stays the string Prometheus sent, and every malformed
// answer — empty body, 500, an envelope whose status is error, an unknown resultType, a value
// pair with the wrong arity — comes back as an *UpstreamError the API layer can render as the
// degraded 200 of api.md §11.3 instead of panicking or masquerading as a broken proxy.
//
// The Config.Transport seam is what makes all of this testable without a cluster: it is the seam
// prometheus.go documents as "the test seam", and these tests are what it is for.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// okResponse wraps a Prometheus payload as a 200.
func okResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    nil,
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// newTestClient builds a client whose only upstream is rt.
func newTestClient(t *testing.T, rt http.RoundTripper) *Client {
	t.Helper()
	c, err := New(Config{
		BaseURL:   "http://prom.test",
		Namespace: "ade-sandbox",
		Logger:    discardLogger(),
		Transport: rt,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// The fixture queries are the allowlist's own table expressions, template form and all —
// Validate matches Query's argument against the table exactly, so a pre-rendered query string
// is the one thing that never passes the gate. (The API renders by name; the rendered form is
// what reaches Prometheus.)
//
// This comment and named_test.go's header are the two halves of that gate: this file grades what
// Validate accepts coming in, named_test.go grades what the rendered expression does going out
// ("the rendered expression is what actually reaches Prometheus"). Neither half alone would notice
// the other missing — WP37's 422 was a query that passed this file's gate and failed named.go's —
// so each file names the other rather than the two silently testing one thing twice.
const (
	testVectorExpr = `sum by (runtime) (cmxweb_session_ready{namespace="{{.Namespace}}"})`
	testMatrixExpr = `rate(container_cpu_usage_seconds_total{namespace="{{.Namespace}}",pod="{{.Session}}"}[5m])`
)

// TestConfigDefaultsAndNew: the config the binary runs on with no prometheus: block, plus New's
// refusal of a base URL that is not one.
func TestConfigDefaultsAndNew(t *testing.T) {
	d := DefaultConfig()
	if d.BaseURL != DefaultBaseURL || d.Namespace == "" || d.Timeout != 5*time.Second ||
		d.InstantTTL != 15*time.Second || d.RangeTTL != 60*time.Second || d.Allowlist == nil {
		t.Errorf("DefaultConfig = %+v", d)
	}

	n := Config{Timeout: -1, InstantTTL: 0}.Normalize()
	if n.Timeout != DefaultTimeout || n.InstantTTL != DefaultInstantTTL || n.RangeTTL != DefaultRangeTTL ||
		n.BaseURL != DefaultBaseURL || n.Allowlist == nil || n.Transport == nil || n.Logger == nil {
		t.Errorf("Normalize left a hole: %+v", n)
	}

	var cfg Config
	cfg.SetCacheTTL(30 * time.Second)
	if cfg.InstantTTL != 30*time.Second || cfg.RangeTTL != 30*time.Second {
		t.Errorf("SetCacheTTL set %v/%v, want 30s/30s", cfg.InstantTTL, cfg.RangeTTL)
	}
	before := cfg
	cfg.SetCacheTTL(0) // the <=0 no-op: config.yaml's "cache: 0" must not disable the cache
	if cfg != before {
		t.Errorf("SetCacheTTL(0) changed %+v to %+v", before, cfg)
	}

	// An empty BaseURL is the unset case Normalize fills; a non-empty one must be an http(s) URL.
	if _, err := New(Config{BaseURL: "", Allowlist: DefaultAllowlist()}); err != nil {
		t.Errorf("New(BaseURL %q) rejected the empty (defaulted) form: %v", "", err)
	}
	for _, bad := range []string{"prometheus.test:9090", "ftp://prometheus", "://prometheus"} {
		if _, err := New(Config{BaseURL: bad, Allowlist: DefaultAllowlist()}); err == nil {
			t.Errorf("New(BaseURL %q) accepted it", bad)
		}
	}
}

// TestQueryVectorDecoding: the instant path. Labels arrive as the metric map, the value stays
// the string Prometheus sent, and a fractional Unix timestamp keeps its nanoseconds — the
// sparkline x-axis is built from exactly these.
func TestQueryVectorDecoding(t *testing.T) {
	payload := `{"status":"success","data":{"resultType":"vector","result":[` +
		`{"metric":{"__name__":"cmxweb_session_ready","runtime":"containerd"},"value":[1702825200.5,"3"]},` +
		`{"metric":{"runtime":"docker"},"value":[1702825200,"0"]}]}}`
	c := newTestClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return okResponse(payload), nil
	}))

	res, err := c.Query(context.Background(), testVectorExpr, time.Unix(1702825200, 0))
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if res.ResultType != "vector" || len(res.Samples) != 2 || res.Samples[0].Value.Value != "3" || res.Samples[1].Value.Value != "0" {
		t.Fatalf("vector decoded wrong: %+v", res)
	}
	if res.Samples[0].Metric["runtime"] != "containerd" {
		t.Errorf("labels lost: %v", res.Samples[0].Metric)
	}
	if ns := res.Samples[0].Value.TS.Nanosecond(); ns != 500000000 {
		t.Errorf("fractional timestamp lost: TS = %s (ns = %d), want ns = 500000000", res.Samples[0].Value.TS, ns)
	}
	if res.Samples[1].Value.TS.Nanosecond() != 0 {
		t.Errorf("integer timestamp gained ns: %v", res.Samples[1].Value.TS)
	}

	// The marshal side round-trips: what the API returns for this sample is the pair the
	// normaliser rebuilt, second-and-nanosecond exact.
	if b, err := res.Samples[0].Value.MarshalJSON(); err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	} else if string(b) != `[1702825200.500,"3"]` {
		t.Errorf("round-trip = %s, want [1702825200.500,\"3\"]", b)
	}
}

// TestQueryRangeMatrixDecoding: the range path decodes to per-series value arrays.
func TestQueryRangeMatrixDecoding(t *testing.T) {
	var gotStep string
	c := newTestClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotStep = req.URL.Query().Get("step")
		return okResponse(`{"status":"success","data":{"resultType":"matrix","result":[` +
			`{"metric":{"pod":"cmux-dev-0"},"values":[[1702825200,"1"],[1702825260,"2"],[1702825320,"2"]]}]}}`), nil
	}))

	res, err := c.QueryRange(context.Background(), testMatrixExpr,
		time.Unix(1702825200, 0), time.Unix(1702825320, 0), 60*time.Second)
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if res.ResultType != "matrix" || len(res.Streams) != 1 {
		t.Fatalf("matrix decoded wrong: %+v", res)
	}
	stream := res.Streams[0]
	if len(stream.Values) != 3 || stream.Values[2].Value != "2" {
		t.Errorf("stream values wrong: %+v", stream.Values)
	}
	if gotStep != "1m" {
		t.Errorf("step sent to Prometheus = %q, want 1m", gotStep)
	}

	if _, err := c.QueryRange(context.Background(), testMatrixExpr, time.Now(), time.Now(), 0); err == nil {
		t.Error("QueryRange with step 0 was accepted; the step is the window definition")
	}
}

// TestQueryScalarDecoding: scalar and string resultTypes both decode to the single value.
func TestQueryScalarDecoding(t *testing.T) {
	c := newTestClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return okResponse(`{"status":"success","data":{"resultType":"scalar","result":[1702825200,"42"]}}`), nil
	}))
	res, err := c.Query(context.Background(), `sum(cmxweb_exec_sessions)`, time.Unix(1702825200, 0))
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if res.Scalar == nil || res.Scalar.Value != "42" {
		t.Fatalf("scalar decoded wrong: %+v", res)
	}
}

// TestQueryUpstreamFailures: every way Prometheus can answer badly must come back as an
// UpstreamError — the error type api.md §11.3 tests to pick "degraded 200" over "503" — and
// none of them may panic. The table includes the malformed-answer shapes the brief named.
func TestQueryUpstreamFailures(t *testing.T) {
	cases := []struct {
		name    string
		rt      roundTripFunc
		causeAt string // substring the Cause must contain
	}{
		{
			"empty body",
			func(*http.Request) (*http.Response, error) { return okResponse(""), nil },
			"decode",
		},
		{
			"truncated json",
			func(*http.Request) (*http.Response, error) { return okResponse(`{"status":"suc`), nil },
			"decode",
		},
		{
			"non-200",
			func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: 502, Status: "502 Bad Gateway",
					Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<html>502</html>")),
				}, nil
			},
			"502",
		},
		{
			"envelope says error",
			func(*http.Request) (*http.Response, error) {
				return okResponse(`{"status":"error","errorType":"bad_data","error":"unknown function: foo"}`), nil
			},
			"unknown function",
		},
		{
			"unknown resultType",
			func(*http.Request) (*http.Response, error) {
				return okResponse(`{"status":"success","data":{"resultType":"graph","result":[]}}`), nil
			},
			`resultType "graph"`,
		},
		{
			"value pair of wrong arity",
			func(*http.Request) (*http.Response, error) {
				return okResponse(`{"status":"success","data":{"resultType":"vector","result":[` +
					`{"metric":{},"value":[1702825200]}]}}`), nil
			},
			"expected [timestamp, value]",
		},
		{
			"transport failure",
			func(*http.Request) (*http.Response, error) {
				return nil, errors.New("dial tcp 10.0.0.9:9090: connect: connection refused")
			},
			"connection refused",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, tc.rt)
			res, err := c.Query(context.Background(), testVectorExpr, time.Unix(1702825200, 0))
			if err == nil {
				t.Fatalf("Query succeeded against a bad upstream: %+v", res)
			}
			var ue *UpstreamError
			if !errors.As(err, &ue) {
				t.Fatalf("err = %T (%v), want *UpstreamError", err, err)
			}
			if !IsUpstream(err) {
				t.Error("IsUpstream(err) = false on an *UpstreamError")
			}
			if res != nil {
				t.Errorf("Query returned a result alongside the error: %+v", res)
			}
			if !strings.Contains(ue.Reason(), tc.causeAt) {
				t.Errorf("Reason() = %q, want it to mention %q", ue.Reason(), tc.causeAt)
			}
			if !strings.Contains(ue.Error(), "collector: query ") {
				t.Errorf("Error() = %q, missing the query context", ue.Error())
			}
			if ue.At.IsZero() {
				t.Error("UpstreamError.At is zero; the degraded block names when it was checked")
			}
			if !errors.Is(errors.Unwrap(ue), ue.Cause) {
				t.Error("Unwrap does not expose the cause")
			}
		})
	}
}

// TestQueryCacheAtTheClient: the second identical query within the TTL costs the transport
// nothing, and a TTL that has passed does not. This is data-flow.md §5's 15s row, observed from
// the only side that matters — how many requests Prometheus actually answers.
func TestQueryCacheAtTheClient(t *testing.T) {
	var calls atomic.Int64
	c := newTestClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return okResponse(`{"status":"success","data":{"resultType":"vector","result":[]}}`), nil
	}))
	c.cfg.InstantTTL = time.Hour // the only knob: instant queries live an hour here

	at := time.Unix(1702825200, 0)
	for range 3 {
		if _, err := c.Query(context.Background(), testVectorExpr, at); err != nil {
			t.Fatalf("Query: %v", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("three identical queries cost %d upstream requests, want 1", got)
	}

	// A different window is a different cache key — "keyed by query+window".
	if _, err := c.Query(context.Background(), testVectorExpr, at.Add(time.Second)); err != nil {
		t.Fatalf("Query at a different instant: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("a different window cost %d requests total, want 2", got)
	}

	// And once the TTL passes, the same key is a miss again.
	short := newTestClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return okResponse(`{"status":"success","data":{"resultType":"vector","result":[]}}`), nil
	}))
	short.cfg.InstantTTL = time.Nanosecond
	if _, err := short.Query(context.Background(), testVectorExpr, at); err != nil {
		t.Fatalf("Query: %v", err)
	}
	after := calls.Load()
	time.Sleep(5 * time.Millisecond)
	if _, err := short.Query(context.Background(), testVectorExpr, at); err != nil {
		t.Fatalf("Query after TTL: %v", err)
	}
	if calls.Load() != after+1 {
		t.Error("a 1ns-TTL entry survived its own TTL")
	}
}

// TestUnstampedInstantQueryIsCached is WP42's first defect, asserted from the only side that can
// see it. TestQueryCacheAtTheClient above passes an explicit `at` on every call, so the key always
// carried a fixed `time=` and the cache looked alive. The un-timestamped path — `at` zero, which is
// what /api/v1/query answers when the caller sends no `time`, and what most of the dashboard sends —
// filled `time=` in from time.Now() at nanosecond resolution and then keyed the cache entry on the
// URL that included it. Every call minted its own key, stored a 15s entry beside a pile of
// siblings, and read none of them: the TTL was dead code and two identical queries 1 ms apart cost
// two upstream requests.
//
// So the assertion is a request count, not a map: a test that the cache holds one entry would pass
// on the day it was written. The count alone cannot distinguish "cached" from "the clock never
// moved", which is why each read is a millisecond apart and the stamps are recorded and checked for
// difference below.
func TestUnstampedInstantQueryIsCached(t *testing.T) {
	var times []string
	c := newTestClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		times = append(times, req.URL.Query().Get("time"))
		return okResponse(`{"status":"success","data":{"resultType":"vector","result":[]}}`), nil
	}))

	const reads = 3
	for range reads {
		if _, err := c.Query(context.Background(), testVectorExpr, time.Time{}); err != nil {
			t.Fatalf("Query with no instant: %v", err)
		}
		time.Sleep(time.Millisecond) // move the wall clock, so the next stamp would differ
	}
	if len(times) != 1 {
		distinct := map[string]bool{}
		for _, ts := range times {
			distinct[ts] = true
		}
		t.Errorf("%d un-timestamped reads of one query cost %d upstream requests (%s), want 1; "+
			"%d distinct time= stamps means the cache key is still carrying the client's own wall clock",
			reads, len(times), strings.Join(times, " | "), len(distinct))
	}

	// Two things the count above cannot say on its own. A hit that never expires would pass it, so
	// the same path on a client whose TTL is shorter than the gap between reads must fetch again —
	// the stamp leaves the key, not the entry. And a frozen clock would pass it too, so the stamps
	// the second client sees must differ: the wall clock really moved between the two reads.
	var expired []string
	short := newTestClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		expired = append(expired, req.URL.Query().Get("time"))
		return okResponse(`{"status":"success","data":{"resultType":"vector","result":[]}}`), nil
	}))
	short.cfg.InstantTTL = time.Millisecond
	if _, err := short.Query(context.Background(), testVectorExpr, time.Time{}); err != nil {
		t.Fatalf("Query with no instant: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := short.Query(context.Background(), testVectorExpr, time.Time{}); err != nil {
		t.Fatalf("Query with no instant, after its TTL: %v", err)
	}
	if len(expired) != 2 {
		t.Errorf("two un-timestamped reads 5ms apart on a 1ms-TTL client cost %d upstream requests (%s), want 2",
			len(expired), strings.Join(expired, " | "))
	}
	if len(expired) == 2 && expired[0] == expired[1] {
		t.Errorf("both reads sent time=%s: the clock never moved, so the count above proves nothing", expired[0])
	}
}

// TestRangeCacheIsKeyedOnTheWindow: the range half of the key rule. A range caller supplies
// start, end and step, so nothing is stamped and the whole query string is the question — which is
// data-flow.md §5's "range metrics 60s keyed by query+window". Asserted from the request side for
// the same reason as the instant test: the same window is one fetch, and each of window and step
// changing is another.
func TestRangeCacheIsKeyedOnTheWindow(t *testing.T) {
	type window struct{ start, end, step string }
	var seen []window
	c := newTestClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		seen = append(seen, window{q.Get("start"), q.Get("end"), q.Get("step")})
		return okResponse(`{"status":"success","data":{"resultType":"matrix","result":[]}}`), nil
	}))
	q := func(start, end time.Time, step time.Duration) {
		t.Helper()
		if _, err := c.QueryRange(context.Background(), testMatrixExpr, start, end, step); err != nil {
			t.Fatalf("QueryRange: %v", err)
		}
	}

	at, end := time.Unix(1702825200, 0), time.Unix(1702825560, 0)
	stamp := func(when time.Time) string { return when.UTC().Format(time.RFC3339Nano) }
	q(at, end, time.Minute)
	q(at, end, time.Minute) // same window, same step: one entry
	q(at, end, 5*time.Minute)
	q(at.Add(-time.Hour), end, time.Minute)
	want := []window{
		{stamp(at), stamp(end), "1m"},
		{stamp(at), stamp(end), "5m"},
		{stamp(at.Add(-time.Hour)), stamp(end), "1m"},
	}
	if len(seen) != len(want) {
		t.Fatalf("the range cache took %d upstream requests (%+v), want %d — the same window %+v",
			len(seen), seen, len(want), want[0])
	}
	for i, w := range want {
		if seen[i] != w {
			t.Errorf("request %d reached Prometheus as %+v, want %+v", i+1, seen[i], w)
		}
	}
}

// TestQuerySingleflight: the SPA fan-out. Five concurrent identical queries collapse into one
// upstream request — the leader runs it, the others take its result. Without this the overview
// page costs one query per browser open; with it the page costs one query.
func TestQuerySingleflight(t *testing.T) {
	var calls atomic.Int64
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	c := newTestClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			started <- struct{}{}
			<-release
		}
		return okResponse(`{"status":"success","data":{"resultType":"vector","result":[]}}`), nil
	}))

	const n = 5
	var wg sync.WaitGroup
	errs := make([]error, n)
	ctx := context.Background()
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = c.Query(ctx, testVectorExpr, time.Unix(1702825200, 0))
		}()
	}
	<-started
	time.Sleep(20 * time.Millisecond) // let the rest arrive and join the leader's call
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Errorf("%d concurrent identical queries cost %d upstream requests, want 1", n, got)
	}
	for i, err := range errs {
		if err != nil {
			t.Errorf("waiter %d got %v, want the shared result", i, err)
		}
	}
}

// TestUpstreamErrorReasonWithoutCause covers the Reason() branch a nil Cause takes — the
// "prometheus unreachable" string api.md §11.3's degraded block names.
func TestUpstreamErrorReasonWithoutCause(t *testing.T) {
	ue := &UpstreamError{Query: testVectorExpr, URL: "http://prom.test"}
	if ue.Reason() != "prometheus unreachable" {
		t.Errorf("Reason() = %q, want %q", ue.Reason(), "prometheus unreachable")
	}
}

// TestUpstreamErrorReasonPeelsTheURLWrapper is WP37's second defect, and the one the fix
// un-masked. http.Client wraps a transport failure in an *url.Error, whose Error() reads
// `Get "<url>": <cause>` — so Reason() used to hand the degraded block a string containing the whole
// upstream URL, `time=` at nanosecond precision included. Two /stats reads never agree, and
// 04-machine-detail.spec.ts:145 (which renders the panel from one read and expects the reason from
// another) failed on every machine row. The URL belongs in Error(), the log line; Reason() wants the
// cause. The table's "transport failure" row exercises the same wrapping through the real client.
func TestUpstreamErrorReasonPeelsTheURLWrapper(t *testing.T) {
	const dial = "dial tcp 10.0.0.9:9090: connect: connection refused"
	// The URL exactly as http.Client builds it for an instant read: the query, and `time=`.
	u := `http://prom.test/api/v1/query?query=rate(container_cpu_usage_seconds_total%5B5m%5D)` +
		`&time=2026-12-20T17%3A52%3A25.074344679Z`

	ue := &UpstreamError{Query: testVectorExpr, URL: u, Cause: &url.Error{Op: "Get", URL: u, Err: errors.New(dial)}}
	if got := ue.Reason(); got != dial {
		t.Errorf("Reason() = %q, want the bare cause %q — the url.Error wrapper is not a cause", got, dial)
	}
	for _, part := range []string{"Get \"", "time=", "http://"} {
		if strings.Contains(ue.Reason(), part) {
			t.Errorf("Reason() = %q still carries %q, which the degraded block renders verbatim", ue.Reason(), part)
		}
	}
	if !strings.Contains(ue.Error(), "time=") {
		t.Errorf("Error() = %q, want it to keep the upstream URL — a log line without it is half a report", ue.Error())
	}
	// Two layers (http.Client can wrap twice) peel in one pass.
	twice := &UpstreamError{Query: testVectorExpr, URL: u, Cause: &url.Error{
		Op: "Get", URL: u, Err: &url.Error{Op: "Get", URL: u, Err: errors.New(dial)},
	}}
	if got := twice.Reason(); got != dial {
		t.Errorf("Reason() over two url.Error layers = %q, want %q", got, dial)
	}
	// And the cap earns its keep now: 240 bytes of wrapper used to fit inside Reason()'s 256 and push
	// the cause out of the string entirely, so the degraded block said nothing a reader could act on.
	long := &UpstreamError{Query: testVectorExpr, URL: u, Cause: &url.Error{
		Op: "Get", URL: u, Err: errors.New(strings.Repeat("x", 240) + ": " + dial),
	}}
	got := long.Reason()
	if !strings.Contains(got, "dial tcp") || !strings.HasSuffix(got, "…") || len(got) != 256+len("…") {
		t.Errorf("Reason() = %q (%d bytes), want the cause truncated at the cap with the dial error still visible", got, len(got))
	}
}

// TestTruncateAndTheAllowlistedPredicate: the error-string bound and the two predicates the
// handlers choose between — an unallowlisted query is the client's 422, a bad upstream answer is
// the degraded 200, and each must fail exactly one of them.
func TestTruncateAndTheAllowlistedPredicate(t *testing.T) {
	if truncate("abc", 10) != "abc" {
		t.Errorf("truncate(%q, 10) = %q, want the string itself", "abc", truncate("abc", 10))
	}
	if got := truncate("abcdef", 3); got != "abc…" {
		t.Errorf("truncate(%q, 3) = %q, want %q", "abcdef", got, "abc…")
	}

	c := newTestClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("boom")
	}))
	_, err := c.Query(context.Background(), strings.Repeat("rate(x[5m]) ", 400), time.Unix(1702825200, 0))
	if err == nil {
		t.Fatal("expected the allowlist to reject a 4800-byte non-member query")
	}
	if !IsAllowlisted(err) {
		t.Fatalf("err = %v, want the allowlist rejection", err)
	}
	if IsUpstream(err) {
		t.Error("an allowlist rejection reported as an upstream failure")
	}
	if !strings.Contains(err.Error(), "…") {
		t.Errorf("the 4800-byte query travelled untruncated through the error:\n%v", err)
	}

	// The other side: a bad upstream answer must not look allowlisted.
	_, err = c.Query(context.Background(), testVectorExpr, time.Unix(1702825200, 0))
	if err == nil {
		t.Fatal("expected the dead transport to fail")
	}
	if !IsUpstream(err) || IsAllowlisted(err) {
		t.Errorf("err = %v: want upstream and not allowlisted", err)
	}
}
