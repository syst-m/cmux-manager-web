package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/net/http/httpguts"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// middleware.go is the cross-cutting layer, and the split between the two halves of it is the point:
//
//   - **Per route** (instrumentRoute, plus auth.Middleware which auth builds): the route group is a
//     property of the route table, not of the path, so the metrics label and the auth gate are both
//     resolved from the row the mux matched. architecture.md §3's "a table of route groups, not one
//     global middleware" is why the auth wrap happens per registration rather than around the mux.
//   - **Around the mux** (withRequestID + withAccessLog): the request id and the access log exist
//     before routing is decided, because a 404 and a gated 401 both need an id to be correlatable
//     (§1.3's requestId, §6.1's request_id field).
//
// The order per request is therefore: request id → access log → [route] metrics → auth gate → handler.
// Metrics wrap the auth middleware rather than sitting under it, so a rejected request is counted:
// 401s are the number an operator needs most, and a counter that only records successes cannot show a
// broken token.

// newRequestID mints a request id in api.md §1.3's shape (`req_01JH2Z7C`): the prefix plus 8 hex
// characters of entropy. It is an id, not a token — nothing authorises with it — so 32 bits of
// entropy per process-lifetime is enough to correlate logs without a UUID dependency.
func newRequestID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "req_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "req_" + hex.EncodeToString(b[:])
}

// requestIDKey is the context key the request id rides on, so a handler deep in a call chain can name
// the request it is part of without threading the *http.Request around.
type requestIDKey struct{}

// RequestID returns the id middleware minted for r — empty for a request that never went through the
// router (a test calling a handler directly), which is why it returns a string rather than erroring.
func RequestID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v, ok := r.Context().Value(requestIDKey{}).(string); ok {
		return v
	}
	return r.Header.Get(HeaderRequestID)
}

// maxRequestIDLen caps a client-supplied request id (the audit's F-09): the echo exists so a
// caller that chose its own id can correlate its call, and 64 bytes covers any UUID or hex form
// with room to spare. Over the cap the value is discarded and a fresh id minted.
const maxRequestIDLen = 64

// withRequestID mints the id, puts it on the context, and echoes it in the response header. It runs
// before routing so every response — 200, 401, 404, 501 — carries one.
//
// F-09 fixes what may come back out. A client-supplied id used to be echoed verbatim, so any
// caller could put arbitrary content — response splitting via CR/LF where a server is lax, log
// injection via crafted text, megabyte-long values — into a response header the client's own
// next request could bounce back. An incoming id is honoured only when it is at most
// maxRequestIDLen bytes and httpguts.ValidHeaderFieldValue accepts it; anything else is replaced
// by a minted id. The minted shape (`req_` + 8 hex) already satisfies both, so the echo path is
// symmetric: what comes back out is always a well-formed request id.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(HeaderRequestID)
		if len(id) > maxRequestIDLen || !httpguts.ValidHeaderFieldValue(id) {
			id = ""
		}
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set(HeaderRequestID, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// responseRecorder captures what a handler actually sent, which is what both the access log and the
// metrics need and what http.ResponseWriter does not expose.
type responseRecorder struct {
	http.ResponseWriter
	status  int
	bytes   int
	written bool
}

func (rr *responseRecorder) WriteHeader(status int) {
	if rr.written {
		return
	}
	rr.written = true
	rr.status = status
	rr.ResponseWriter.WriteHeader(status)
}

func (rr *responseRecorder) Write(b []byte) (int, error) {
	if !rr.written {
		rr.WriteHeader(http.StatusOK)
	}
	n, err := rr.ResponseWriter.Write(b)
	rr.bytes += n
	return n, err
}

// Flush passes flushing through, so a streaming handler (the REST log tail, a long-lived watch) still
// works behind the recorder.
func (rr *responseRecorder) Flush() {
	if f, ok := rr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the embedded writer to http.ResponseController. Why it has to exist: gorilla's
// upgrade path is http.NewResponseController(w).Hijack() (server.go:175), and http.Hijacker is an
// interface of its own — embedding http.ResponseWriter does not supply it — so the controller reaches
// the real connection writer only by walking a Unwrap() http.ResponseWriter chain. Without this
// method every route the recorder wraps is unhijackable: all three /ws/* streams, which are wrapped
// by instrumentRoute at every registration, answered 500 "websocket: hijack: …" through the Router.
//
// The recorder keeps recording exactly what it did: WriteHeader/Write/Flush still capture every byte
// the handler writes through the recorder itself. What the hijack takes away is visibility, not
// accuracy — once the connection leaves ResponseWriter's hands, post-handshake bytes never pass
// through here — so a hijacked route reports bytes: 0. Read that as "not measured", never as "zero
// bytes sent"; this comment is where a metrics reader should learn the difference.
func (rr *responseRecorder) Unwrap() http.ResponseWriter { return rr.ResponseWriter }

// statusOr resolves the recorded status, defaulting to 200 for a handler that wrote a body without
// calling WriteHeader (the common case) and 404 for one that did nothing at all.
func (rr *responseRecorder) statusOr() int {
	if rr.status != 0 {
		return rr.status
	}
	if rr.written {
		return http.StatusOK
	}
	return http.StatusNotFound
}

// withAccessLog wraps the mux with the request line observability.md §6.1 describes: one structured
// line per request with method, path, status, duration, actor and request id.
//
// It is a middleware and not a slog RequestLogger because the fields have to come from the same place
// the auth middleware puts them (the subject on the context) and the metrics take them from (the
// recorder) — one recorder, one log line, one counter.
func withAccessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		fields := []any{
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", rec.statusOr()),
			slog.Int("bytes", rec.bytes),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
		}
		// F-09: the access log carries the request id, which is what makes §6.1's correlation
		// claim true — a log line, an audit row, and a client-side requestId are the same id.
		fields = append(fields, slog.String("request_id", RequestID(r)))
		if sub, ok := auth.SubjectFrom(r); ok {
			fields = append(fields, slog.String("actor", sub.ID), slog.String("actor_mode", string(sub.Credential)))
		}
		log.Info("request", fields...)
	})
}

// instrumentRoute records cmxweb_http_requests_total and cmxweb_http_request_duration_seconds for one
// registered route.
//
// The labels come from the table row, which is the whole reason the family is labelled `route_group`
// and `status_class` (observability.md §1.2): a per-path label on a namespace with hundreds of
// sessions is a cardinality problem, and a per-status label is one too many buckets. The row is also
// the only place the group is knowable — the mux has matched the pattern, and the table says which
// group that pattern belongs to.
func instrumentRoute(row auth.Route, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		status := rec.statusOr()
		method := row.Method
		if method == "" {
			method = r.Method
		}
		metrics.ObserveHTTP(string(row.Group), method, status, time.Since(start).Seconds())
	})
}
