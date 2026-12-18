package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/collector"
)

// query.go — api.md §11, the Prometheus proxy: the two pass-through query routes and the asymmetry that
// defines them (§11.3): a down *source* is a degraded 200, a broken *proxy* is a 503.
//
// "The chart is missing" is a page state; "the app is broken" is an outage, and the spec refuses to let
// the first one look like the second. Everything the handler needs to tell them apart comes from the
// error's type — collector.UpstreamError means the source answered badly (degrade), collector.
// ErrNotAllowlisted means the caller asked for something outside §11.2's allowlist (422) — so the
// mapping lives in one function, writeQueryError, that both routes share.
//
// The routes are implemented rather than stubbed because internal/collector is complete: the TTL cache,
// the singleflight dedupe and the named-query allowlist all exist, and the handler's job is the wire
// shape plus the status-code mapping and nothing else.

// defaultStep is api.md's MetricsStep default ("schema: {type: string, default: 60s}").
const defaultStep = 60 * time.Second

// handleQuery is GET /api/v1/query (api.md §11.1): an instant query, `query` plus an optional `time`
// (RFC 3339, defaulting to now).
func (r *Router) handleQuery(w http.ResponseWriter, req *http.Request) {
	if r.deps.Collector == nil {
		notImplemented(w, req)
		return
	}
	q := req.URL.Query()
	expr := q.Get("query")
	if expr == "" {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "query is required (§11.1)")
		return
	}
	at, err := parseTimestamp(q.Get("time"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "time: %v", err)
		return
	}
	res, err := r.deps.Collector.Query(req.Context(), expr, at)
	if err != nil {
		writeQueryError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, queryResponse(res))
}

// handleQueryRange is GET /api/v1/query_range (api.md §11.1): the same allowlist and the same degrade
// semantics, over a window. `start` and `end` are required, `step` defaults to 60s.
func (r *Router) handleQueryRange(w http.ResponseWriter, req *http.Request) {
	if r.deps.Collector == nil {
		notImplemented(w, req)
		return
	}
	q := req.URL.Query()
	expr := q.Get("query")
	if expr == "" {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "query is required (§11.1)")
		return
	}
	start, err := parseTimestamp(q.Get("start"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "start: %v", err)
		return
	}
	end, err := parseTimestamp(q.Get("end"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "end: %v", err)
		return
	}
	if start.IsZero() || end.IsZero() {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request",
			"start and end are both required on query_range (§11.1)")
		return
	}
	if !end.After(start) {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "end must be after start")
		return
	}
	step, err := parseStep(q.Get("step"))
	if err != nil {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "step: %v", err)
		return
	}
	res, err := r.deps.Collector.QueryRange(req.Context(), expr, start, end, step)
	if err != nil {
		writeQueryError(w, req, err)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, queryResponse(res))
}

// ——— helpers ———

// parseStep reads the §11.1 `step` parameter. The spec's own schema says "Go duration string (e.g.
// 60s)", which is what time.ParseDuration accepts, and an empty value is the documented 60s default
// rather than an error.
func parseStep(s string) (time.Duration, error) {
	if strings.TrimSpace(s) == "" {
		return defaultStep, nil
	}
	// A bare number is Prometheus's own shorthand for seconds ("60" == "60s"); the spec's schema names
	// the suffixed form, but accepting the bare one costs one ParseInt and saves a class of 422.
	if secs, err := strconv.Atoi(s); err == nil {
		if secs <= 0 {
			return 0, errBadStep
		}
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, errBadStep
	}
	return d, nil
}

// errBadStep is the one step error worth naming: time.ParseDuration accepts "-5m", and a negative step
// would ask Prometheus for a backwards window.
var errBadStep = errors.New("step must be positive")

// queryResponse projects a collector.Result onto dto.QueryResponse — the Prometheus envelope, with the
// result array rebuilt from whichever shape the result type names.
//
// The projection is not a straight copy because dto types `result` as []map[string]any (the JSON shape
// Prometheus uses for vector and matrix), while collector decodes it into typed Samples and Streams so
// Go code can read values without re-parsing. Re-marshalling through the dto keeps the wire bytes
// identical to the upstream ones, which is what §11.1's "pass-through, reshaped for the SPA" means.
func queryResponse(res *collector.Result) dto.QueryResponse {
	data := dto.QueryResponseData{ResultType: res.ResultType}
	for _, s := range res.Samples {
		// Value marshals back to Prometheus's [timestamp, "value"] pair, so the pair on the wire is
		// byte-identical to the one that came off the upstream.
		data.Result = append(data.Result, map[string]any{"metric": s.Metric, "value": s.Value})
	}
	for _, stream := range res.Streams {
		data.Result = append(data.Result, map[string]any{"metric": stream.Metric, "values": stream.Values})
	}
	return dto.QueryResponse{Status: "success", Data: data}
}

// writeQueryError is §11.3's asymmetry in one place, shared by both query routes:
//
//   - collector.ErrNotAllowlisted → 422 validation_failed: the caller asked for something outside
//     §11.2's allowlist, which is the spec's "not a tunnel" rule enforced.
//   - collector.UpstreamError → degraded 200: the source is down, the app is not.
//   - anything else → 503 metrics_unavailable: the proxy itself is broken.
func writeQueryError(w http.ResponseWriter, req *http.Request, err error) {
	switch {
	case errors.Is(err, collector.ErrNotAllowlisted):
		WriteErrorf(w, req, http.StatusUnprocessableEntity, "validation_failed", "%v", err)

	case collector.IsUpstream(err):
		// api.md §11.3's exact shape: status degraded, an empty matrix so the chart has something to
		// render, and the reason plus when it was last checked.
		var upstream *collector.UpstreamError
		reason := "prometheus unreachable"
		if errors.As(err, &upstream) && upstream.Reason() != "" {
			reason = upstream.Reason()
		}
		_ = writeDTO(w, req, http.StatusOK, dto.QueryResponse{
			Status: "degraded",
			Data:   dto.QueryResponseData{ResultType: "matrix"},
			Degraded: &dto.QueryResponseDegraded{
				Reason:    reason,
				CheckedAt: nowString(),
			},
		})

	default:
		WriteErrorf(w, req, http.StatusServiceUnavailable, "metrics_unavailable", "%v", err)
	}
}
