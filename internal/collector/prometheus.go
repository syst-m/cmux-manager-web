// Package collector is the Prometheus read path: the thin HTTP client over Prometheus's own API
// that observability.md §5 names ("a thin internal/collector/prometheus.go"), the response cache
// data-flow.md §5 specifies, and the named-query allowlist that keeps the proxy from becoming a
// tunnel (api.md §11.2).
//
// Two rules from the docs hold the package's shape:
//
//   - A down Prometheus is a degraded 200, not a 503 (api.md §11.3). The client therefore returns a
//     typed UpstreamError the API layer renders as the `degraded` block; 503 `metrics_unavailable`
//     is reserved for a broken proxy, which is a property of this process, not of the source.
//   - The proxy exists so the browser never talks to Prometheus (data-flow.md §4.7: "the browser
//     can't reach the ClusterIP"), which also makes this the only place the allowlist and the cache
//     can live.
package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// DefaultBaseURL is the DNS form observability.md §5 mandates: "Use the DNS form in config.yaml
// (prometheus.base_url), not the ClusterIP" — the ClusterIP of an operator-managed Service is
// stable but not named anything, and the DNS name is the contract.
const DefaultBaseURL = "http://prometheus-operated.monitoring.svc.cluster.local:9090"

// DefaultTimeout is deploy/plain-yaml/10-config.yaml's `prometheus.timeout`. A query that exceeds
// it becomes a degraded result rather than a hung request: the alternative is a browser request
// outliving its own page render.
const DefaultTimeout = 5 * time.Second

// DefaultInstantTTL and DefaultRangeTTL are data-flow.md §5's cache row: instant metrics 15s,
// range metrics 60s keyed by query+window.
//
// config.yaml ships the pair WP73 (FOLLOW-UPS F31) split the schema for: `prometheus.cache_instant`
// and `prometheus.cache_range`, one key per query form. The legacy single key `prometheus.cache`
// still parses — it sets both fields wherever a specific key is absent, and warns on every use —
// and SetCacheTTL is the seam main.go uses for that one-value-for-both shape.
const (
	DefaultInstantTTL = 15 * time.Second
	DefaultRangeTTL   = 60 * time.Second
)

// maxQueryLabelLength bounds the `query` label on the two Prometheus metrics. The label is the
// query string for a non-allowlisted query, and an unbounded label on a high-cardinality family is
// a memory leak with a monitoring name.
const maxQueryLabelLength = 128

// maxUpstreamBytes caps one upstream response body (the audit's F-04: fetch used a bare
// io.ReadAll, so a compromised or confused Prometheus could answer any query with an arbitrarily
// large body and the manager would buffer all of it). 8 MiB is generous — a 40 000-sample vector
// is well under a megabyte — so legitimate responses never trip it.
const maxUpstreamBytes = 8 << 20

// Config is the `prometheus:` block of config.yaml.
type Config struct {
	// BaseURL is the Prometheus root, e.g. DefaultBaseURL. No trailing slash required.
	BaseURL string
	// Namespace is the namespace the named-query templates fill {{.Namespace}} with. main.go sets it
	// from the kube config so the metrics and the cache describe the same scope; the default is
	// kube.DefaultNamespace, the only namespace v1 manages.
	Namespace string
	// Timeout bounds one upstream request; 0 means DefaultTimeout.
	Timeout time.Duration
	// InstantTTL and RangeTTL are the cache lifetimes; 0 means the data-flow.md §5 defaults.
	InstantTTL time.Duration
	RangeTTL   time.Duration
	// Allowlist gates which queries are accepted (api.md §11.2). Nil means DefaultAllowlist().
	Allowlist *Allowlist
	// Transport is the HTTP transport; nil means http.DefaultTransport. The test seam: a
	// RoundTripper that answers with a canned Prometheus payload.
	Transport http.RoundTripper
	// Logger receives query failures; nil means the package default.
	Logger *slog.Logger
}

// DefaultConfig returns the config a deploy with no `prometheus:` block runs on.
func DefaultConfig() Config {
	return Config{
		BaseURL:    DefaultBaseURL,
		Namespace:  kube.DefaultNamespace,
		Timeout:    DefaultTimeout,
		InstantTTL: DefaultInstantTTL,
		RangeTTL:   DefaultRangeTTL,
		Allowlist:  DefaultAllowlist(),
	}
}

// Normalize fills the defaults so callers can pass a partially-filled Config.
func (c Config) Normalize() Config {
	d := DefaultConfig()
	if c.BaseURL == "" {
		c.BaseURL = d.BaseURL
	}
	if c.Namespace == "" {
		c.Namespace = d.Namespace
	}
	if c.Timeout <= 0 {
		c.Timeout = d.Timeout
	}
	if c.InstantTTL <= 0 {
		c.InstantTTL = d.InstantTTL
	}
	if c.RangeTTL <= 0 {
		c.RangeTTL = d.RangeTTL
	}
	if c.Allowlist == nil {
		c.Allowlist = d.Allowlist
	}
	if c.Transport == nil {
		c.Transport = http.DefaultTransport
	}
	if c.Logger == nil {
		c.Logger = logx.Named(nil, logx.LoggerProm)
	}
	return c
}

// SetCacheTTL sets both cache lifetimes from one value — the shape config.yaml's deprecated
// `prometheus.cache:` key has, for deployments that would rather state one number than two. The
// split keys (`cache_instant` / `cache_range`) override the fields directly beside this seam, so
// it stays exactly what its name says: the single-value entry point.
func (c *Config) SetCacheTTL(ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.InstantTTL, c.RangeTTL = ttl, ttl
}

// Client is the Prometheus HTTP API client: one http.Client, the response cache, and the in-flight
// query deduplicator. One instance is built in main.go and shared by every handler.
type Client struct {
	cfg    Config
	http   *http.Client
	cache  *cache
	flight *inflight
}

// New builds a client from cfg, filling every unset field from DefaultConfig.
func New(cfg Config) (*Client, error) {
	cfg = cfg.Normalize()
	if _, err := url.Parse(cfg.BaseURL); err != nil {
		return nil, fmt.Errorf("collector: base url %q: %w", cfg.BaseURL, err)
	}
	if !strings.HasPrefix(cfg.BaseURL, "http://") && !strings.HasPrefix(cfg.BaseURL, "https://") {
		return nil, fmt.Errorf("collector: base url %q must be an http(s) URL", cfg.BaseURL)
	}
	return &Client{
		cfg:    cfg,
		http:   &http.Client{Timeout: cfg.Timeout, Transport: cfg.Transport},
		cache:  newCache(),
		flight: newInflight(),
	}, nil
}

// Config returns the normalised configuration the client was built with.
func (c *Client) Config() Config { return c.cfg }

// Query runs an instant query (GET /api/v1/query). `at` zero means now.
//
// The returned error is a *UpstreamError whenever Prometheus itself answered badly or not at all —
// the case api.md §11.3 wants rendered as a degraded 200 rather than a 503.
//
// The query is arbitrary text: the caller wrote it, and the allowlist is what makes it legal. The
// collector's own named queries arrive through queryRendered, which checks the name instead of
// re-deriving membership from rendered text; both then fall into the same body below.
func (c *Client) Query(ctx context.Context, query string, at time.Time) (*Result, error) {
	if err := c.cfg.Allowlist.Validate(query); err != nil {
		return nil, err
	}
	return c.instantQuery(ctx, query, at)
}

// queryRendered runs an instant query the allowlist rendered. Its gate is ValidateNamed, not
// Validate: the rendered expression is not a row in the template-keyed index byExpr holds, and
// asking it was what made every templated named query answer 422 until WP37.
func (c *Client) queryRendered(ctx context.Context, q RenderedQuery, at time.Time) (*Result, error) {
	if err := c.cfg.Allowlist.ValidateNamed(q); err != nil {
		return nil, err
	}
	return c.instantQuery(ctx, q.Expr, at)
}

// instantQuery is the body both instant paths share, past the point where the two differ.
//
// `at` zero means now — the whole un-timestamped instant path. The distinction matters twice here:
// it decides what Prometheus is asked for, and it decides whether `time=` belongs to the cache key.
// A caller that passed an instant chose it, and the choice is part of the question; a caller that
// passed nothing is asking for "now", and the stamp that answers it is the client's, not the
// question's. Both go upstream either way; only the second stays out of the key.
func (c *Client) instantQuery(ctx context.Context, query string, at time.Time) (*Result, error) {
	var stamped []string
	if at.IsZero() {
		at = time.Now().UTC()
		stamped = []string{"time"}
	}
	q := url.Values{"query": {query}, "time": {at.UTC().Format(time.RFC3339Nano)}}
	return c.do(ctx, "api/v1/query", q, stamped, query, c.cfg.InstantTTL)
}

// QueryRange runs a range query (GET /api/v1/query_range). Arbitrary text, validated as Query's is.
func (c *Client) QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) (*Result, error) {
	if err := c.cfg.Allowlist.Validate(query); err != nil {
		return nil, err
	}
	return c.rangeQuery(ctx, query, start, end, step)
}

// queryRenderedRange is queryRendered's range half, for the named path named.go takes.
func (c *Client) queryRenderedRange(ctx context.Context, q RenderedQuery, start, end time.Time, step time.Duration) (*Result, error) {
	if err := c.cfg.Allowlist.ValidateNamed(q); err != nil {
		return nil, err
	}
	return c.rangeQuery(ctx, q.Expr, start, end, step)
}

// rangeQuery is the body both range paths share.
//
// Nothing here is stamped: start, end and step are all the caller's, so the whole query string
// already is the question and every parameter belongs in the key — data-flow.md §5's "range metrics
// 60s keyed by query+window" says exactly that. (QueryNamedWindow used to be the exception that
// proved the rule — it derived `end` from time.Now() and reintroduced the instant path's problem on
// the window path. WP46 floored it to max(step, RangeTTL) at its own door instead, which is why the
// stamping half of the rule belongs here and the alignment half belongs there.)
func (c *Client) rangeQuery(ctx context.Context, query string, start, end time.Time, step time.Duration) (*Result, error) {
	if step <= 0 {
		return nil, fmt.Errorf("collector: query_range needs a positive step")
	}
	q := url.Values{
		"query": {query},
		"start": {start.UTC().Format(time.RFC3339Nano)},
		"end":   {end.UTC().Format(time.RFC3339Nano)},
		"step":  {formatDuration(step)},
	}
	return c.do(ctx, "api/v1/query_range", q, nil, query, c.cfg.RangeTTL)
}

// do is the shared body of both query forms: cache, singleflight, HTTP, decode, metrics.
//
// The order matters and is data-flow.md §4.7's list verbatim — cache first (a hit costs nothing),
// then singleflight (concurrent identical queries share one upstream request), then the request.
//
// `stamped` names the parameters this process wrote into q rather than the caller, which is why the
// key names a different set from the URL (see cacheKey).
func (c *Client) do(ctx context.Context, path string, q url.Values, stamped []string, query string, ttl time.Duration) (*Result, error) {
	key := cacheKey(path, q, stamped)
	if res, ok := c.cache.get(key); ok {
		return res, nil
	}
	res, err := c.flight.do(key, func() (*Result, error) {
		return c.fetch(ctx, path, q, query)
	})
	if err != nil {
		return nil, err
	}
	c.cache.put(key, res, ttl)
	return res, nil
}

// cacheKey names one cache entry: the path plus every query parameter except the ones in `stamped`,
// the parameters this process filled in from the wall clock rather than the caller supplied.
//
// It is the whole key policy in one place because it has exactly one subtlety to get right, and
// getting it wrong is invisible. Keying on the full URL — stamps included — left the instant cache
// unreachable: every zero-`at` query stamped its own time= at nanosecond resolution, so each call
// minted a unique key, stored its 15s entry beside a pile of siblings, and read none of them. The
// TTL was dead code on that path and two identical queries 1 ms apart cost two upstream requests.
//
// A wall-clock stamp is not part of the question being asked; the TTL is what says the answer may
// be up to InstantTTL old. An instant the *caller* named is part of the question, so those stay in
// the key and two callers asking about two instants never share one entry.
func cacheKey(path string, q url.Values, stamped []string) string {
	key := url.Values{}
	for name, values := range q {
		if slices.Contains(stamped, name) {
			continue
		}
		key[name] = values
	}
	return path + "?" + key.Encode()
}

// fetch performs one upstream request and decodes the Prometheus envelope.
func (c *Client) fetch(ctx context.Context, path string, q url.Values, query string) (*Result, error) {
	u, err := url.Parse(c.cfg.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("collector: base url %q: %w", c.cfg.BaseURL, err)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + path
	u.RawQuery = q.Encode()

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("collector: request %s: %w", u.String(), err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.observe(query, start, "error")
		return nil, &UpstreamError{Query: query, URL: u.String(), Cause: err, At: time.Now().UTC()}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readUpstream(resp.Body)
	if err != nil {
		c.observe(query, start, "error")
		return nil, &UpstreamError{Query: query, URL: u.String(), Cause: err, At: time.Now().UTC()}
	}
	if resp.StatusCode != http.StatusOK {
		c.observe(query, start, "error")
		return nil, &UpstreamError{
			Query: query, URL: u.String(), At: time.Now().UTC(),
			Cause: fmt.Errorf("prometheus answered %s: %s", resp.Status, truncate(string(body), 256)),
		}
	}
	var env promResponse
	if err := json.Unmarshal(body, &env); err != nil {
		c.observe(query, start, "error")
		return nil, &UpstreamError{
			Query: query, URL: u.String(), At: time.Now().UTC(),
			Cause: fmt.Errorf("decode prometheus response: %w", err),
		}
	}
	if env.Status != "success" {
		c.observe(query, start, "error")
		return nil, &UpstreamError{
			Query: query, URL: u.String(), At: time.Now().UTC(),
			Cause: fmt.Errorf("prometheus %s: %s", env.Status, env.Error),
		}
	}
	result, err := env.Data.result()
	if err != nil {
		c.observe(query, start, "error")
		return nil, &UpstreamError{Query: query, URL: u.String(), At: time.Now().UTC(), Cause: err}
	}
	c.observe(query, start, "ok")
	return result, nil
}

// readUpstream reads one upstream body bounded by maxUpstreamBytes. The limit reader allows one
// byte over the cap so "exceeded" is distinguishable from "exactly at the cap": a truncated body
// would otherwise reach json.Unmarshal and fail there with a confusing half-decoded message, when
// the real story is that the upstream answered more than the manager will buffer.
func readUpstream(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxUpstreamBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxUpstreamBytes {
		return nil, fmt.Errorf("prometheus response exceeds the %d-byte cap", maxUpstreamBytes)
	}
	return body, nil
}

// observe records cmxweb_prometheus_query_duration_seconds and, on failure,
// cmxweb_prometheus_query_errors_total (observability.md §1.2, both labelled per named query).
func (c *Client) observe(query string, start time.Time, result string) {
	label := query
	if len(label) > maxQueryLabelLength {
		label = label[:maxQueryLabelLength]
	}
	metrics.PrometheusQueryDurationSeconds.WithLabelValues(label).Observe(time.Since(start).Seconds())
	if result == "error" {
		metrics.PrometheusQueryErrorsTotal.WithLabelValues(label).Inc()
	}
}

// promResponse is Prometheus's HTTP API envelope (api/v1/query and api/v1/query_range share it).
type promResponse struct {
	Status    string   `json:"status"`
	ErrorType string   `json:"errorType,omitempty"`
	Error     string   `json:"error,omitempty"`
	Data      promData `json:"data"`
}

// promData keeps `result` as raw JSON: its shape depends on resultType (a single value for a
// scalar, one sample per series for a vector, a value array per series for a matrix), and
// decoding it lazily in result() is what lets one type describe all three.
type promData struct {
	ResultType string          `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

// Result is a decoded query result: the resultType plus whichever shape belongs to it.
type Result struct {
	ResultType string
	// Samples is populated for "vector" (an instant result: one value per series).
	Samples []Sample
	// Streams is populated for "matrix" (a range result: a value array per series).
	Streams []SampleStream
	// Scalar is populated for "scalar" and "string" (a single unlabelled value).
	Scalar *Value
}

// Sample is one labelled instant value.
type Sample struct {
	Metric map[string]string `json:"metric"`
	Value  Value             `json:"value"`
}

// SampleStream is one labelled series of values — the shape a chart consumes.
type SampleStream struct {
	Metric map[string]string `json:"metric"`
	Values []Value           `json:"values"`
}

// Value is a Prometheus sample value: a Unix timestamp and a string. The value stays a string
// because Prometheus itself returns it as one (float64 formatting differences between two
// Prometheus versions would otherwise change the API's bytes).
type Value struct {
	TS    time.Time
	Value string
}

// UnmarshalJSON reads Prometheus's `[1702825200.000, "1"]` pair.
func (v *Value) UnmarshalJSON(b []byte) error {
	var pair []json.RawMessage
	if err := json.Unmarshal(b, &pair); err != nil {
		return fmt.Errorf("value %s: %w", b, err)
	}
	if len(pair) != 2 {
		return fmt.Errorf("value %s: expected [timestamp, value], got %d fields", b, len(pair))
	}
	var secs float64
	if err := json.Unmarshal(pair[0], &secs); err != nil {
		return fmt.Errorf("value %s: timestamp: %w", b, err)
	}
	if err := json.Unmarshal(pair[1], &v.Value); err != nil {
		return fmt.Errorf("value %s: value: %w", b, err)
	}
	v.TS = time.Unix(int64(secs), int64((secs-float64(int64(secs)))*float64(time.Second))).UTC()
	return nil
}

// MarshalJSON writes the pair back in the same form, so a dto built from a Result round-trips to
// what Prometheus sent rather than a reformatted approximation of it.
func (v Value) MarshalJSON() ([]byte, error) {
	secs := strconv.FormatFloat(float64(v.TS.UnixNano())/float64(time.Second), 'f', 3, 64)
	value, err := json.Marshal(v.Value)
	if err != nil {
		return nil, err
	}
	return []byte("[" + secs + "," + string(value) + "]"), nil
}

// result decodes the raw result into the shape resultType promises.
func (d promData) result() (*Result, error) {
	switch d.ResultType {
	case "vector":
		var samples []Sample
		if err := json.Unmarshal(d.Result, &samples); err != nil {
			return nil, fmt.Errorf("decode vector result: %w", err)
		}
		return &Result{ResultType: d.ResultType, Samples: samples}, nil
	case "matrix":
		var streams []SampleStream
		if err := json.Unmarshal(d.Result, &streams); err != nil {
			return nil, fmt.Errorf("decode matrix result: %w", err)
		}
		return &Result{ResultType: d.ResultType, Streams: streams}, nil
	case "scalar", "string":
		var v Value
		if err := json.Unmarshal(d.Result, &v); err != nil {
			return nil, fmt.Errorf("decode %s result: %w", d.ResultType, err)
		}
		return &Result{ResultType: d.ResultType, Scalar: &v}, nil
	default:
		return nil, fmt.Errorf("unknown prometheus resultType %q", d.ResultType)
	}
}

// UpstreamError is a Prometheus-side failure: unreachable, non-200, or an unparseable answer.
//
// It is a type and not a plain error because api.md §11.3 splits the two failure classes: a down
// *source* is a degraded 200 with a `degraded` block naming the reason and the time it was checked,
// while a broken *proxy* is a 503. The handler cannot make that call from an error string.
type UpstreamError struct {
	Query string
	URL   string
	Cause error
	At    time.Time
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("collector: query %s against %s: %v", truncate(e.Query, 128), e.URL, e.Cause)
}

// Unwrap exposes the transport or decode error for errors.Is/As.
func (e *UpstreamError) Unwrap() error { return e.Cause }

// Reason is the human-readable cause the `degraded.reason` field carries (api.md §11.3's
// "prometheus unreachable").
//
// A transport failure arrives as Cause wrapped in an *url.Error, whose own Error() is
// `Get "<upstream URL>": <cause>` — and that URL carries the query plus a per-request nanosecond
// `time=`. Two reads of the same broken Prometheus therefore produce two different reasons, which is
// what 04-machine-detail.spec.ts:145 caught once the named path stopped answering 422: the panel is
// rendered from one /stats read and the expectation comes from another. Error() keeps the URL
// because the log line wants it; the degraded block wants the cause, so the wrapper is peeled here —
// which also stops a long query from eating the 256-byte cap and truncating the cause out of the
// reason entirely.
func (e *UpstreamError) Reason() string {
	if e.Cause == nil {
		return "prometheus unreachable"
	}
	cause := e.Cause
	var ue *url.Error
	for errors.As(cause, &ue) {
		if ue.Err == nil {
			break
		}
		cause = ue.Err
	}
	return truncate(cause.Error(), 256)
}

// IsUpstream reports whether err is a Prometheus-side failure — the predicate a handler uses to
// choose "degraded 200" over "503 metrics_unavailable".
func IsUpstream(err error) bool {
	var ue *UpstreamError
	return errors.As(err, &ue)
}

// formatDuration renders a step the way Prometheus accepts it: a Go duration string is valid
// PromQL-step syntax ("60s", "5m"), and config.yaml's Duration pattern is a subset of Go's, so one
// formatter serves both.
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		m := int(d.Minutes())
		if s := int(d.Seconds()) - m*60; s != 0 {
			return fmt.Sprintf("%dm%ds", m, s)
		}
		return fmt.Sprintf("%dm", m)
	}
	h := int(d.Hours())
	if m := int(d.Minutes()) - h*60; m != 0 {
		return fmt.Sprintf("%dh%dm", h, m)
	}
	return fmt.Sprintf("%dh", h)
}

// truncate bounds a string before it becomes a log line, an error message, or a metric label.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
