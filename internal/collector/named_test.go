package collector

// named_test.go — the named-query path through the Client, and the seam it shares with
// prometheus.go's arbitrary-query path. WP37 is what this file pins: /stats and /metrics answer their
// reads by *name* (named.go:24 renders it), and the rendered string then went through the same
// Allowlist.Validate that /api/v1/query puts raw caller text through. Validate looks the text up in
// an index keyed on the unrendered template, so every templated named query failed with
// ErrNotAllowlisted and internal/api's queryFailure mapped that to 422 — a validation error where
// api.md §11.3 wants either a number or a degraded 200.
//
// Three things are asserted here: the rendered expression is what actually reaches Prometheus (so a
// "fix" that suppressed the query rather than the check would fail), a collector failure on the
// named path comes back as an *UpstreamError rather than the allowlist sentinel (§11.3's two
// states must stay distinguishable), and an unknown name is still refused before any HTTP.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// captureTransport answers every request with a scalar payload and records the query parameter it
// was asked for. Recording is the point: the named path is only fixed if the rendered expression
// is the expression upstream receives.
type captureTransport struct {
	queries []string
	// status and body override the canned answer; zero/empty mean a healthy 200.
	status int
	body   string
}

func (rt *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.queries = append(rt.queries, req.URL.Query().Get("query"))
	status, body := rt.status, rt.body
	if status == 0 {
		status = http.StatusOK
	}
	if body == "" {
		body = `{"status":"success","data":{"resultType":"scalar","result":[1702825200,"3"]}}`
	}
	resp := okResponse(body)
	resp.StatusCode = status
	resp.Status = http.StatusText(status) + " " + strconv.Itoa(status)
	return resp, nil
}

// TestNamedQueriesReachUpstream: every entry on the table, through all three named forms. Each must
// render, run, and send exactly the rendered expression — no validation failure on the way, and no
// query mangled by one.
func TestNamedQueriesReachUpstream(t *testing.T) {
	rt := &captureTransport{}
	c := newTestClient(t, rt)
	at := time.Unix(1702825200, 0)
	end := at.Add(time.Hour)

	for _, q := range namedQueries {
		rt.queries = nil
		want, err := c.NamedExpr(q.Name, "cmux-dev-0")
		if err != nil {
			t.Fatalf("NamedExpr(%q): %v", q.Name, err)
		}

		if _, err := c.QueryNamed(context.Background(), q.Name, "cmux-dev-0", at); err != nil {
			t.Errorf("QueryNamed(%q): %v", q.Name, err)
		}
		if _, err := c.QueryNamedRange(context.Background(), q.Name, "cmux-dev-0", at, end, time.Minute); err != nil {
			t.Errorf("QueryNamedRange(%q): %v", q.Name, err)
		}

		if len(rt.queries) != 2 {
			t.Fatalf("%q: upstream saw %d requests, want 2", q.Name, len(rt.queries))
		}
		for i, got := range rt.queries {
			if got != want {
				t.Errorf("%q request %d sent %q, want the rendered %q", q.Name, i+1, truncate(got, 72), truncate(want, 72))
			}
		}
	}
}

// TestNamedWindowRendersTheSameExpression: the window helper is a named form too, and the window
// must not be the thing that decides which expression runs.
func TestNamedWindowRendersTheSameExpression(t *testing.T) {
	rt := &captureTransport{}
	c := newTestClient(t, rt)

	if _, err := c.QueryNamedWindow(context.Background(), "session_cpu", "cmux-dev-0", time.Hour, time.Minute); err != nil {
		t.Fatalf("QueryNamedWindow: %v", err)
	}
	want, err := c.NamedExpr("session_cpu", "cmux-dev-0")
	if err != nil {
		t.Fatalf("NamedExpr: %v", err)
	}
	if len(rt.queries) != 1 || rt.queries[0] != want {
		t.Errorf("QueryNamedWindow sent %v, want [%q]", rt.queries, want)
	}
	if _, err := c.QueryNamedWindow(context.Background(), "session_cpu", "cmux-dev-0", 0, time.Minute); err == nil {
		t.Error("QueryNamedWindow accepted a zero window")
	}
}

// TestNamedWindowIsFetchedOncePerTTL is WP46's fetch-count test, and its shape is the one
// TestUnstampedInstantQueryIsCached set for the instant path: the assertion is a request count, not
// a map. QueryNamedWindow used to derive `end` from time.Now() at nanosecond resolution and hand it
// to rangeQuery, which puts every parameter in the cache key — so each ?range=&step= poll minted a
// unique key, stored its 60s entry beside a pile of siblings, and read none of them. A test that
// the cache map holds one entry would pass on the day the bug was written; only the count can tell
// a hit from a write.
//
// The count needs two guards of its own. One fetch could mean the entry never expires, so the third
// part re-runs the same window on a client whose RangeTTL is shorter than the gap between reads and
// requires two — the entry still dies. And a count of one could mean the clock never moved, which
// is why the middle part reads a step finer than the TTL: only a floor to max(step, RangeTTL) puts
// `end` on a whole minute, so a regression to a bare Truncate(step) fails on the alignment even
// while the count still says 1.
func TestNamedWindowIsFetchedOncePerTTL(t *testing.T) {
	type window struct{ start, end string }
	newRecorder := func() (*Client, *[]window) {
		var fetched []window
		c := newTestClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			q := req.URL.Query()
			fetched = append(fetched, window{q.Get("start"), q.Get("end")})
			return okResponse(`{"status":"success","data":{"resultType":"matrix","result":[]}}`), nil
		}))
		return c, &fetched
	}

	// The count: three polls of the same window inside the TTL, each a millisecond after the last so
	// the wall clock really moves and a nanosecond `end` would differ every time.
	c, fetched := newRecorder()
	const reads = 3
	for range reads {
		if _, err := c.QueryNamedWindow(context.Background(), "session_cpu", "cmux-dev-0", time.Hour, time.Minute); err != nil {
			t.Fatalf("QueryNamedWindow: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if len(*fetched) != 1 {
		ends := map[string]bool{}
		for _, w := range *fetched {
			ends[w.end] = true
		}
		t.Errorf("%d QueryNamedWindow reads cost %d upstream requests (%s), want 1; "+
			"%d distinct end= stamps means the window helper is still putting the wall clock in the cache key",
			reads, len(*fetched), (*fetched)[0].end, len(ends))
	}

	// The alignment: a step finer than the TTL. Only max(step, RangeTTL) as the floor lands `end` on
	// a whole minute; Truncate(step) with step=5s would leave it on an arbitrary multiple of 5s.
	// The window must still be exactly `window` wide, and the floor must never look forward.
	c2, fetched2 := newRecorder()
	if _, err := c2.QueryNamedWindow(context.Background(), "session_cpu", "cmux-dev-0", time.Hour, 5*time.Second); err != nil {
		t.Fatalf("QueryNamedWindow: %v", err)
	}
	end, err := time.Parse(time.RFC3339Nano, (*fetched2)[0].end)
	if err != nil {
		t.Fatalf("parse %q: %v", (*fetched2)[0].end, err)
	}
	if end.Unix()%60 != 0 {
		t.Errorf("end=%s is not floored to a boundary coarser than RangeTTL — a step finer than the "+
			"TTL must not make the key unique per call", (*fetched2)[0].end)
	}
	if want := end.Add(-time.Hour); want.UTC().Format(time.RFC3339Nano) != (*fetched2)[0].start {
		t.Errorf("start=%s, end=%s: the window is %v wide, want 1h", (*fetched2)[0].start, (*fetched2)[0].end,
			end.Sub(mustParse(t, (*fetched2)[0].start)))
	}

	// The expiry mirror: the same window on a 1ms-TTL client must fetch twice. The two fetches send
	// the *same* floored end — that equality is the point — so two requests for one key can only
	// mean the entry died and was read again.
	short, fetched3 := newRecorder()
	short.cfg.RangeTTL = time.Millisecond
	if _, err := short.QueryNamedWindow(context.Background(), "session_cpu", "cmux-dev-0", time.Hour, time.Minute); err != nil {
		t.Fatalf("QueryNamedWindow: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := short.QueryNamedWindow(context.Background(), "session_cpu", "cmux-dev-0", time.Hour, time.Minute); err != nil {
		t.Fatalf("QueryNamedWindow after its TTL: %v", err)
	}
	if len(*fetched3) != 2 {
		t.Errorf("two window reads 5ms apart on a 1ms-TTL client cost %d upstream requests (%s), want 2",
			len(*fetched3), (*fetched3)[0].end)
	}
	if len(*fetched3) == 2 && (*fetched3)[0].end != (*fetched3)[1].end {
		t.Errorf("the two reads sent different ends (%s then %s): the floor is leaking the wall clock "+
			"back into the key, so the count above proves nothing", (*fetched3)[0].end, (*fetched3)[1].end)
	}
}

// mustParse reads an RFC3339Nano stamp the recorder captured; a failure here is a broken test, not
// a broken client, so it t.Fatalf's.
func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	when, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("parse captured stamp %q: %v", s, err)
	}
	return when
}

// TestNamedPathDegradesNotValidates: §11.3's asymmetry on the named path. A source that answers
// badly is a collection failure and must arrive as an *UpstreamError; if the allowlist were still
// rejecting the rendered text, the same call would arrive as ErrNotAllowlisted and the API layer
// would answer 422 for a Prometheus that is merely down.
func TestNamedPathDegradesNotValidates(t *testing.T) {
	rt := &captureTransport{
		status: http.StatusBadGateway,
		body:   `upstream connect error or disconnect/reset before headers`,
	}
	c := newTestClient(t, rt)

	_, err := c.QueryNamed(context.Background(), "session_ready", "cmux-dev-0", time.Unix(1702825200, 0))
	if err == nil {
		t.Fatal("a 502 upstream produced no error")
	}
	if IsAllowlisted(err) {
		t.Errorf("QueryNamed against a failing source came back as the allowlist sentinel: %v — "+
			"a collection failure is being reported as a validation failure (§11.3)", err)
	}
	var upstream *UpstreamError
	if !errors.As(err, &upstream) {
		t.Errorf("QueryNamed against a failing source: %T (%v), want an *UpstreamError", err, err)
	}
}

// TestNamedUnknownName: the name half of the gate, still enforced on the named path — Render
// refuses a name that is not on the table, before any HTTP is spent proving it.
func TestNamedUnknownName(t *testing.T) {
	rt := &captureTransport{}
	c := newTestClient(t, rt)

	_, err := c.QueryNamed(context.Background(), "session_ready_and_then_some", "cmux-dev-0", time.Unix(1702825200, 0))
	if !IsAllowlisted(err) {
		t.Errorf("QueryNamed of an unlisted name: %v, want the allowlist sentinel", err)
	}
	_, err = c.QueryNamedRange(context.Background(), "no_such_query", "cmux-dev-0", time.Unix(1702825200, 0),
		time.Unix(1702825260, 0), time.Minute)
	if !IsAllowlisted(err) {
		t.Errorf("QueryNamedRange of an unlisted name: %v, want the allowlist sentinel", err)
	}
	if _, err := c.NamedExpr("", "cmux-dev-0"); !IsAllowlisted(err) {
		t.Errorf("NamedExpr of an empty name: %v, want the allowlist sentinel", err)
	}
	if len(rt.queries) != 0 {
		t.Errorf("upstream saw %s — an unlisted name reached Prometheus", strings.Join(rt.queries, ", "))
	}
}
