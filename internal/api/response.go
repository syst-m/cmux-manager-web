package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// response.go is the single implementation of api.md §1.1's "one shape everywhere": the JSON write,
// the error envelope (§1.3), the ETag / If-None-Match rule (§1.5), pagination limits (§1.4), and the
// request-body decode. Every handler writes through these functions, so a response's shape is a
// property of the package rather than a per-file decision M3 has to re-derive 46 times.
//
// The ETag rule is the subtle one and it lives here on purpose: api.md §1.5 says a cacheable GET
// returns a **weak** ETag built from the "informer generation + content hash", and that for
// Secret-bearing resources it must be computed over the **redacted projection** (§12.3) so an ETag
// cannot become a per-value oracle. A handler that computes its own ETag gets that wrong per
// endpoint; one that computes it over the marshalled response inherits it, because the response is
// already the redacted projection.

// maxRequestBytes bounds a decoded request body. api.md has no explicit cap, and an unbounded
// `io.ReadAll` on a PUT body turns a 1 GB request into a 1 GB allocation on a single-replica pod.
const maxRequestBytes = 1 << 20 // 1 MiB

// defaultLimit and maxLimit are api.md §1.4's numbers ("`limit` defaults 50, max 200").
const (
	defaultLimit = 50
	maxLimit     = 200
)

// HeaderRequestID is the response header carrying the id api.md §1.3 puts in every error body;
// middleware.go mints it and response.go echoes it, so a client that got a bare 200 can still
// correlate the call with the audit log.
//
// WP27's F-09 collapsed the duplicate: internal/auth/session.go declared a second, differently-
// valued constant (X-Request-Id) under the same name. The auth package owns the declaration — it
// documents the id as "the correlation id the mux mints per request and the error envelope echoes"
// — and the wire value keeps the repo's X-Cmxweb- family (the value this file shipped before the
// collapse), so response headers do not move and the SPA's and the manifests' agreements hold.
const HeaderRequestID = auth.HeaderRequestID

// setRequestID stamps §1.3.1's correlation header on w — unless something already set it. WP44 moved
// the stamp out of the individual writers and callers and into this one function: middleware.go's
// withRequestID sets the header for every response that goes through the full Router.Handler()
// chain, but a handler invoked directly (a component test calling handleVersion without the chain,
// or an embedding that mounts the bare mux) never meets the middleware, and there the writer is the
// only place the id can come from. RequestID(r) reads the id the middleware put on the context,
// falling back to the header the client supplied — §1.3.1 lets a client supply its own — so the
// guard never lets the two layers compete: the middleware's value wins and the writer fills the
// blank. This is the same move WP40 made for X-DryRun in writeDryRun: the header is a property of
// the writer set, not of whichever handler happened to own the call site.
func setRequestID(w http.ResponseWriter, r *http.Request) {
	if w == nil || r == nil {
		return
	}
	if id := RequestID(r); id != "" && w.Header().Get(HeaderRequestID) == "" {
		w.Header().Set(HeaderRequestID, id)
	}
}

// HeaderDryRun marks §1.7's dry-run responses. WP40: the header has been declared in docs/api.md and
// the schema's per-path headers since the dry-run contract landed, but the three lines that set it
// lived inline in writeGate's dry-run arm in sessions.go. They now live here, beside the writer they
// configure, so "the Go sets X-DryRun" is a property of response.go rather than of whichever handler
// happens to own the arm — and the other dry-run call sites (leases, tokens) get the header by going
// through the same gate.
const HeaderDryRun = "X-DryRun"

// writeDryRun writes §1.7's plan response: the body is the dto.DryRunResponse, the header rides on
// it, and no ETag is minted — a body that describes work not done is not a versioned resource.
// Cache-Control is set here rather than left to writeBody because writeJSON writes directly; the
// plan is per-request output, so like writeBody's 200s it is no-store. WP44: it takes the request
// so writeJSON can stamp §1.3.1's request-id header through it.
func writeDryRun(w http.ResponseWriter, r *http.Request, plan dto.DryRunResponse) error {
	w.Header().Set(HeaderDryRun, "true")
	w.Header().Set("Cache-Control", "no-store")
	return writeJSON(w, r, http.StatusOK, plan)
}

// HeaderRetryAfter is §14's back-off promise on a 429. It sat in the contract — §14 and the spec's
// x-error-codes table both promised it — while the Go sent no 429 carrying it; writeRateLimited is
// the one place a 429 is written, so the header cannot again be promised in one document and sent
// by none.
const HeaderRetryAfter = "Retry-After"

// writeRateLimited writes the 429 rate_limited envelope with the Retry-After header, delay-seconds.
// The wait is rounded up to whole seconds and never sent as zero: a 429 that says "retry now" says
// nothing, and the sub-second remainder of the window is exactly when the next attempt fails.
func writeRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration, format string, args ...any) {
	if retryAfter > 0 {
		secs := (retryAfter + time.Second - 1) / time.Second
		if secs < 1 {
			secs = 1
		}
		w.Header().Set(HeaderRetryAfter, strconv.FormatInt(int64(secs), 10))
	}
	WriteErrorf(w, r, http.StatusTooManyRequests, "rate_limited", format, args...)
}

// writeJSON serialises v and writes it with status. The encoder writes straight to w rather than
// through a buffer so a large list does not cost two allocations, and the returned error is the
// caller's to log — a failed write to a disconnected client is not a handler failure. WP44: it
// takes the request so setRequestID can put §1.3.1's header on the response — every success
// response this writer answers used to carry the header only when the global middleware chain
// happened to run first.
func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("api: encode %T: %w", v, err)
	}
	setRequestID(w, r)
	return writeRaw(w, status, "application/json; charset=utf-8", body)
}

// writeRaw writes pre-encoded bytes — the path for api.OpenAPIYAML and the embedded index.html,
// where re-marshalling the bytes would be the bug contract 1 warns about ("Do not re-read the file
// at runtime and do not re-marshal it").
func writeRaw(w http.ResponseWriter, status int, contentType string, body []byte) error {
	if h := w.Header(); h.Get("Content-Type") == "" {
		h.Set("Content-Type", contentType)
	}
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("api: write body: %w", err)
	}
	return nil
}

// writeBody is writeRaw plus api.md §1.5's ETag / 304 handling, for any content type, and it is where
// the rule lives: hash the bytes about to be sent, answer 304 when the client's If-None-Match matches,
// otherwise send exactly the bytes it hashed.
//
// Every non-streaming response goes through it — writeDTO for JSON, the embedded spec, the SPA shell,
// an asset — so the rule is one implementation rather than one per endpoint, which is how §12.3's
// "ETag over the redacted projection" is inherited instead of re-derived 46 times.
func writeBody(w http.ResponseWriter, r *http.Request, status int, contentType string, body []byte) error {
	setRequestID(w, r) // before the 304 arm: §1.3.1 says a 304 carries the header too
	tag := weakETag(body)
	if r != nil && matchETag(r, tag) {
		// A bare 304: no body, and the headers the matching client already has stay valid.
		w.Header().Set("ETag", tag)
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "no-store") // api.md §1.5: the value is live, so only the ETag caches
	return writeRaw(w, status, contentType, body)
}

// writeDTO writes a successful JSON response through writeBody — the normal path for every JSON GET:
// it marshals once, then hands the bytes to writeBody, which derives the ETag from them. A handler
// that called writeJSON directly would still be correct, just uncached.
func writeDTO(w http.ResponseWriter, r *http.Request, status int, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("api: encode %T: %w", v, err)
	}
	return writeBody(w, r, status, "application/json; charset=utf-8", body)
}

// weakETag renders api.md §1.5's weak ETag: W/"<the first 8 bytes of sha256(body), hex>".
//
// WP20 finding 2 decided this formula deliberately. §1.5 parenthesises it as "informer generation
// + content hash", and the repo had been running two formulas — this one (the content half only)
// and kube.Client.ETag's W/"<generation>-<resourceVersion>". The content half is the shared
// writer's formula; the generation half belongs to the object-scoped twin, and §1.5's
// parenthetical is the one being corrected. Three reasons, any of them decisive on its own:
//
//   - The shared writer answers bodies no informer owns — the embedded SPA shell, the OpenAPI
//     bytes, /version. "Informer generation" is undefined for those, and the content hash is the
//     only half every response it writes can carry.
//   - Stability. §1.5's validator must not move on an unchanged read — kube's own pin
//     (TestETagIsTheGenerationAndResourceVersion) says a validator that moves is worse than none.
//     A generation counter moved by any cluster delta re-validates bodies whose bytes never
//     changed; a content hash moves exactly when the bytes do.
//   - §1.5's own second sentence already locates the ETag over the **redacted projection** — the
//     marshalled response body this function hashes.
//
// So the two formulas agree as one contract rather than one input set: every ETag in the repo is
// a weak W/"…" validator carrying a content-derived version — kube's is the object's
// resourceVersion, the shared writer's is the body's hash. response_test.go pins the formula so
// the two cannot drift apart silently again; that is how they got here.
func weakETag(body []byte) string {
	sum := sha256.Sum256(body)
	return fmt.Sprintf("W/%q", strconv.FormatUint(truncate64(sum), 16))
}

// truncate64 takes the first 8 bytes of a digest as the ETag's payload — a full 32-byte hex string in
// every response header is 64 bytes of wire for entropy a client cannot exploit.
func truncate64(sum [sha256.Size]byte) uint64 {
	var v uint64
	for _, b := range sum[:8] {
		v = v<<8 | uint64(b)
	}
	return v
}

// matchETag applies RFC 9110's If-None-Match semantics: a strong comparison against a weak tag never
// matches for If-Match, but for If-None-Match a weak tag matches on the opaque value.
func matchETag(r *http.Request, tag string) bool {
	in := r.Header.Get("If-None-Match")
	if in == "" {
		return false
	}
	if in == "*" {
		return true
	}
	for _, candidate := range strings.Split(in, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == tag || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(tag, "W/") {
			return true
		}
	}
	return false
}

// WriteError is api.md §1.3's envelope, and the only place the envelope is built:
//
//	{"error": {"code": …, "message": …, "requestId": …, "details": {…}}}
//
// It is exported because auth.Config takes it as OnAuthError — the Authenticator renders its own
// failures through this function so there is exactly one error shape on the wire, whether the failure
// came from the gate or from a handler.
//
// WP40: the envelope now serialises through dto.Error — the type components.schemas.Error generates —
// instead of a hand-written struct. The two had drifted apart on the one rule the schema states:
// `required: [code, message]` means an SDK generated from the schema makes both members mandatory,
// while the hand-written struct carried `,omitempty` on all four fields and dropped an empty message
// off the wire entirely. code never was empty in practice (the fallback above), but message and
// requestId could, and the schema is what a third-party client is generated against. dto.Error's
// required members take the bare json tag, the optional ones `,omitempty` — the wire spelling is
// generated once, from the same document the rest of the contract is read from.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string, details map[string]any) {
	if code == "" {
		code = "internal"
	}
	if status == 0 {
		status = http.StatusInternalServerError
	}
	var requestID string
	if r != nil {
		requestID = RequestID(r)
	}
	body := dto.Error{}
	body.Error.Code = code
	body.Error.Message = message
	body.Error.RequestID = requestID
	body.Error.Details = details
	// The header and the body carry the same id: the body is what the SPA reads (§1.3), and the
	// header is what correlates a call the server did not reject. WP44 moved the header stamp out
	// of here and into setRequestID, which writeJSON now calls — the envelope stops being the one
	// writer that knew how to set it.
	_ = writeJSON(w, r, status, body)
}

// internalErrorLog is the F-10 sink: WriteAuthError's 500 branch keeps the full error text here,
// keyed by the request id, instead of shipping it to the caller.
var internalErrorLog = logx.Named(nil, logx.LoggerAPI)

// WriteAuthError renders an error from anywhere in the request path: the status and code come from
// auth.Status / auth.Code (api.md §1.3's 401/403 rows), and any other error becomes a 500 `internal`.
// Handlers use this instead of choosing a status per endpoint.
//
// F-10 (CWE-209) fixes what the 500 branch says. It used to pass err.Error() through verbatim for
// every class of error, so any non-auth failure — a kube cache miss naming informer paths, a
// collector failure naming the upstream Prometheus URL — handed the read-only caller the server's
// internal topology in the response body. The auth classes (401/403/404) are the errors whose text
// the caller can act on ("token expired", "no such session"), and those still pass through. The 500
// branch now carries the fixed message "internal error"; the detail goes to internalErrorLog under
// the request id the envelope already quotes, so an operator with the id can still read the whole
// error from the server side.
func WriteAuthError(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		return
	}
	status, code := auth.Status(err), auth.Code(err)
	message := err.Error()
	if status == http.StatusInternalServerError {
		message = "internal error"
		internalErrorLog.Error(err.Error(),
			slog.String("request_id", RequestID(r)),
			slog.String("request_method", requestMethodOrDash(r)),
			slog.String("request_path", requestPathOrSlash(r)),
		)
	}
	WriteError(w, r, status, code, message, nil)
}

func requestMethodOrDash(r *http.Request) string {
	if r == nil || r.Method == "" {
		return "-"
	}
	return r.Method
}

func requestPathOrSlash(r *http.Request) string {
	if r == nil || r.URL == nil {
		return "/"
	}
	return r.URL.Path
}

// WriteErrorf writes a formatted error with an explicit status and code — the form handlers use for
// the spec's own 404/409/422 cases, where the code is the endpoint's rather than auth's.
func WriteErrorf(w http.ResponseWriter, r *http.Request, status int, code, format string, args ...any) {
	WriteError(w, r, status, code, fmt.Sprintf(format, args...), nil)
}

// notImplemented is M2's honest stub body: 501 with the envelope, naming the route so a caller (and
// M3's checklist) can tell "not built yet" from "broken".
//
// api.md §1.3's code table has no entry for it — the spec has no concept of an unimplemented
// endpoint, because the spec describes the finished product. The code is `not_implemented` and the
// gap is recorded in the WP6 FOLLOW-UPS rather than dressed up as `internal`.
func notImplemented(w http.ResponseWriter, r *http.Request) {
	WriteError(w, r, http.StatusNotImplemented, "not_implemented",
		fmt.Sprintf("%s %s: handler not implemented (M2 scaffold)", r.Method, r.URL.Path), nil)
}

// notFound is the spec's 404 for a resource the caller addressed by name.
func notFound(w http.ResponseWriter, r *http.Request, kind, name string) {
	WriteErrorf(w, r, http.StatusNotFound, "not_found", "no %s named %q", kind, name)
}

// decodeJSON reads a request body into v, bounded by maxRequestBytes. The bound is the point: an
// unbounded read on a PUT body is a memory-DoS with a valid content-type.
func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return fmt.Errorf("api: empty request body")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes))
	if err != nil {
		return fmt.Errorf("api: read body: %w", err)
	}
	if len(body) == 0 {
		return fmt.Errorf("api: empty request body")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("api: decode body: %w", err)
	}
	return nil
}

// pathParam reads one mux path variable ({id}, {key}, {leaseId}, {revId}, {name}, {tokenId}), with the
// spec's custom-method suffix removed — see splitPathValue for why the value can carry one.
func pathParam(r *http.Request, name string) string {
	value, _ := splitPathValue(r.PathValue(name))
	return value
}

// pathValueAction returns the `:verb` suffix glued to a path value — ":revoke", ":rotate", ":reveal" —
// or "" when the value carries none. It is pathParam's counterpart for the three spec paths written
// that way: the mux cannot put the suffix in the pattern, so it arrives inside the captured value and
// the dispatcher (leases.go's handleLeaseAction) reads it from here instead of re-parsing the URL.
func pathValueAction(r *http.Request, name string) string {
	_, action := splitPathValue(r.PathValue(name))
	return action
}

// splitPathValue separates an id from the `:verb` the spec attaches to it.
//
// Three of api.md's paths glue a custom method onto a wildcard segment — /api/v1/leases/{leaseId}:revoke,
// …:rotate and /api/v1/sessions/{id}/secrets/{key}:reveal — and Go's pattern grammar requires a
// wildcard to fill its whole segment, so the registered pattern stops at the colon
// (auth.MuxPattern documents the translation) and the captured value arrives as "abc:revoke". Every
// handler reads its ids through pathParam, so the split lives here once rather than at each call site.
// No other id in the spec contains a colon — session ids are pod names, token ids are `tok_` plus hex,
// config keys are env-var names and file names — so there is nothing to over-strip.
func splitPathValue(v string) (value, action string) {
	if i := strings.Index(v, ":"); i >= 0 {
		return v[:i], v[i:]
	}
	return v, ""
}

// limit reads and clamps the §1.4 `limit` parameter.
func limit(r *http.Request) int {
	n := defaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			n = parsed
		}
	}
	if n > maxLimit {
		n = maxLimit
	}
	return n
}

// cursor echoes the pagination pair every list response carries. The store encodes its cursor as the
// next offset, so the response's nextCursor is that string and a client can page without knowing it
// is an offset — which is what lets v1.1's Postgres cursor replace it unchanged.
func cursor(total, returned int) *string {
	if returned == 0 || returned >= total {
		return nil
	}
	next := strconv.Itoa(returned)
	return &next
}

// nowString is the RFC 3339 UTC stamp api.md §1.2 requires for every timestamp on the wire.
func nowString() string { return rfc3339(now()) }

// now is the package's single clock. Every timestamp a handler stamps goes through it so a test can
// pin one instant instead of asserting on a window, and so nothing in the package reads the local
// timezone (§1.2: every timestamp on the wire is UTC).
func now() time.Time { return time.Now().UTC() }

// parseTimestamp reads an RFC 3339 timestamp off the wire (§1.2), returning the zero time for the empty
// string — the shape every optional dto timestamp takes.
func parseTimestamp(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("api: not an RFC 3339 timestamp: %w", err)
	}
	return t.UTC(), nil
}

// rfc3339 formats t as api.md §1.2's RFC 3339 UTC string, and returns "" for the zero time — the
// shape the spec's optional timestamps take, where a zero time formatted naively would print
// "0001-01-01T00:00:00Z" and read as a real date.
func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// strPtrIfNotEmpty returns a pointer to s, or nil when s is empty — the shape every nullable string
// field in dto takes, and the one place that decides "absent" versus "present but empty".
func strPtrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
