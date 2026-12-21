package api

// response_test.go — WP20 finding 2's pin. api.md §1.5's ETag formula and internal/kube's
// Client.ETag had drifted apart — weakETag hashed the content while the spec parenthesised
// "informer generation + content hash" — because the suite pinned the formula nowhere. WP20
// decided the shared writer's formula is the content half (the reasoning lives on weakETag and in
// the commit message); these tests are what makes the decision hold: the value is pinned, the
// stability the decision rests on is pinned, and the §1.5 rule is pinned through the production
// write path so neither side can drift silently again.
//
// The file carries one later addition: TestWriteAuthErrorKeepsTopologyOutOfThe500Body, the pin for
// the 2026-12-20 audit's F-10 — WriteAuthError lives in this file's subject matter, response
// bodies, so the 500-branch fix is pinned here beside the ETag pins.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// TestWeakETagIsTheContentFormula pins the value weakETag computes: W/"…" wrapping the hex of the
// first 8 bytes of sha256(body), big-endian and unpadded. Recomputing the digest here rather than
// calling the package's own helper is the point — if the formula changes, this fails.
func TestWeakETagIsTheContentFormula(t *testing.T) {
	body := []byte(`{"hello":"world"}`)
	sum := sha256.Sum256(body)
	var v uint64
	for _, b := range sum[:8] {
		v = v<<8 | uint64(b)
	}
	want := fmt.Sprintf(`W/%q`, strconv.FormatUint(v, 16))
	if got := weakETag(body); got != want {
		t.Fatalf("weakETag = %s, want %s — §1.5's validator is the content half of the body", got, want)
	}
}

// TestWeakETagIsStableAndDiscriminating pins the two properties the decision rests on: the same
// body always produces the same tag (a formula carrying a generation term could still satisfy the
// value pin above only while its generation never moved — this is the property that does not
// depend on any counter), and different bodies produce different tags.
func TestWeakETagIsStableAndDiscriminating(t *testing.T) {
	again := weakETag([]byte("alpha"))
	if got := weakETag([]byte("alpha")); got != again {
		t.Errorf("weakETag of the same body returned %s then %s — a validator that moves on an "+
			"unchanged read is worse than none", again, got)
	}
	if weakETag([]byte("beta")) == again {
		t.Errorf("weakETag of \"beta\" equals weakETag of \"alpha\" (%s) — the tag must discriminate content", again)
	}
}

// TestWriteBodySendsTheTagAndHonoursIfNoneMatch pins §1.5 end to end through the shared writer:
// the 200 carries ETag == weakETag of the bytes actually sent (computed from the response body
// itself, tying the header to the content), Cache-Control stays no-store, and a repeating
// If-None-Match yields the bare 304 the section specifies.
func TestWriteBodySendsTheTagAndHonoursIfNoneMatch(t *testing.T) {
	body := []byte(`{"hello":"world"}`)

	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	if err := writeBody(rec, r, http.StatusOK, "application/json; charset=utf-8", body); err != nil {
		t.Fatalf("writeBody: %v", err)
	}
	tag := rec.Header().Get("ETag")
	if want := weakETag(rec.Body.Bytes()); tag != want {
		t.Fatalf("200 response carries ETag %s, want the tag over the bytes sent (%s)", tag, want)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	cached := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodGet, "/x", nil)
	r2.Header.Set("If-None-Match", tag)
	if err := writeBody(cached, r2, http.StatusOK, "application/json; charset=utf-8", body); err != nil {
		t.Fatalf("writeBody (If-None-Match): %v", err)
	}
	if cached.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match reply = %d, want 304", cached.Code)
	}
	if cached.Body.Len() != 0 {
		t.Errorf("304 carries %d bytes of body, want a bare 304", cached.Body.Len())
	}
}

// TestTheTagOnTheWireIsTheContentFormula runs the pin through a real endpoint: the ETag the
// version route answers with must equal weakETag of the body it sent. This is the path every GET
// takes (writeDTO → writeBody), so the production responses — not just the helper — are what the
// formula is pinned on. A second endpoint with a different body must carry a different tag: the
// two bodies discriminate, and so must the validator derived from them.
func TestTheTagOnTheWireIsTheContentFormula(t *testing.T) {
	router, token := newRouterFixture(t)

	versionRec := doBody(router, http.MethodGet, "/api/v1/version", token, "")
	if versionRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/version = %d, want 200", versionRec.Code)
	}
	if got, want := versionRec.Header().Get("ETag"), weakETag(versionRec.Body.Bytes()); got != want {
		t.Errorf("version ETag on the wire = %s, want weakETag of the body it sent (%s)", got, want)
	}

	// The control: a different body answers a different tag. If the formula ever stopped
	// discriminating content, every response would converge on one validator.
	auditRec := doBody(router, http.MethodGet, "/api/v1/audit", token, "")
	if auditRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/audit = %d, want 200", auditRec.Code)
	}
	if got, want := auditRec.Header().Get("ETag"), weakETag(auditRec.Body.Bytes()); got != want {
		t.Errorf("audit ETag on the wire = %s, want weakETag of the body it sent (%s)", got, want)
	}
	if versionRec.Header().Get("ETag") == auditRec.Header().Get("ETag") {
		t.Errorf("/version and /audit carry the same ETag %q despite different bodies",
			versionRec.Header().Get("ETag"))
	}
}

// TestWriteAuthErrorKeepsTopologyOutOfThe500Body pins the 2026-12-20 audit's F-10 (CWE-209).
// WriteAuthError's 500 branch used to pass err.Error() through verbatim, so any non-auth failure —
// a collector error naming the upstream Prometheus URL, a kube cache miss naming informer paths —
// handed the read-only caller the server's internal topology in the response body. The fixed
// branch replaces the message with "internal error" and files the detail under the request id.
//
// The assertion the audit's follow-ups name: no `http://` or `https://` in the 500 body's
// message. A second call pins the other half of the fix — the auth classes (401/403/404) still
// pass their text through — so the 500 rewrite is a per-branch rule and not a blanket one.
func TestWriteAuthErrorKeepsTopologyOutOfThe500Body(t *testing.T) {
	topology := "collector: get https://prometheus-operated.monitoring.svc.cluster.local:9090/api/v1/query: " +
		"dial tcp 10.128.3.17:9090: connect: no route to host"

	// A request that never went through the router: RequestID finds no context value and the
	// body's requestId simply stays empty, which is fine — this pins the message, not the id.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	req.RemoteAddr = "10.9.9.9:54321"
	rec := httptest.NewRecorder()
	WriteAuthError(rec, req, errors.New(topology))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for a non-auth error", rec.Code)
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 500 body: %v (body %s)", err, rec.Body.String())
	}
	if body.Error.Code != "internal" {
		t.Errorf("code = %q, want %q", body.Error.Code, "internal")
	}
	if strings.Contains(body.Error.Message, "http://") || strings.Contains(body.Error.Message, "https://") {
		t.Errorf("500 message leaks a URL: %q", body.Error.Message)
	}
	if body.Error.Message != "internal error" {
		t.Errorf("message = %q, want the fixed %q", body.Error.Message, "internal error")
	}

	// The control: an auth-class error keeps its text. auth.ErrUnauthenticated carries the message
	// the caller can act on, so the 500 branch's rewrite must not swallow the 401/403 rows.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req2.RemoteAddr = "10.9.9.9:54321"
	WriteAuthError(rec2, req2, auth.ErrUnauthenticated)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 for the auth-class control", rec2.Code)
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 401 body: %v (body %s)", err, rec2.Body.String())
	}
	if body.Error.Message != auth.ErrUnauthenticated.Error() {
		t.Errorf("401 message = %q, want the pass-through %q",
			body.Error.Message, auth.ErrUnauthenticated.Error())
	}
}

// ——— WP40: the dry-run header, the 429's Retry-After, and the envelope's required members ———
//
// Three declarations the two documents carried with no Go behind them. X-DryRun was set inline in
// writeGate's arm in sessions.go and now belongs to response.go; Retry-After was promised by §14
// and the spec's 429 row and sent by no 429; and the error envelope's `required: [code, message]`
// was contradicted by the hand-written struct that tagged all four members ,omitempty. The pins
// make each property hold; the reasoning lives on the functions themselves and in the WP40 commit.

// TestWriteDryRunCarriesTheHeaderAndMintsNoETag pins the other half of §1.7: the dry-run response
// carries X-DryRun: true and no-store, and — because a body that describes work not done is not a
// versioned resource — mints no ETag. writeJSON writes straight through, so the ETag stays absent
// unless someone "helpfully" routes it through writeBody.
func TestWriteDryRunCarriesTheHeaderAndMintsNoETag(t *testing.T) {
	plan := dto.DryRunResponse{
		DryRun: true,
		Action: "lease.issue",
		Before: map[string]any{"session": "sess-wp40"},
		After:  map[string]any{"session": "sess-wp40", "ttl": "24h"},
	}
	rec := httptest.NewRecorder()
	if err := writeDryRun(rec, httptest.NewRequest(http.MethodPost, "/x", nil), plan); err != nil {
		t.Fatalf("writeDryRun: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-DryRun"); got != "true" {
		t.Errorf("X-DryRun = %q, want %q — the header §1.7 declares rides the plan response", got, "true")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store (the plan is per-request output)", cc)
	}
	if tag := rec.Header().Get("ETag"); tag != "" {
		t.Errorf("ETag = %q, want none — a dry run is not a versioned resource", tag)
	}
	if !strings.Contains(rec.Body.String(), `"dryRun":true`) {
		t.Errorf("body = %s, want the dto.DryRunResponse with dryRun true", rec.Body.String())
	}
}

// TestWriteRateLimitedRoundsUpAndNeverSaysZero pins the §14 back-off promise: Retry-After goes out
// in delay-seconds, rounded up (a sub-second remainder is exactly when the next attempt fails, so
// rounding down would promise a retry that is refused), and never sent as 0 — a 429 that says
// "retry now" says nothing. The zero case is the writer's guard, not the caller's: RetryAfter can
// return 0 only when no failure is live, which never reaches a 429 branch.
func TestWriteRateLimitedRoundsUpAndNeverSaysZero(t *testing.T) {
	cases := []struct {
		wait time.Duration
		want string
	}{
		{1500 * time.Millisecond, "2"}, // 1.5s rounds up, not down
		{900 * time.Second, "900"},     // the 15-minute window, whole
		{900*time.Second + 500*time.Millisecond, "901"},
		{time.Millisecond, "1"}, // the never-zero guard
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/login/local", nil)
		writeRateLimited(rec, r, c.wait, "too many failed attempts")
		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("wait %v: status = %d, want 429", c.wait, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != c.want {
			t.Errorf("wait %v: Retry-After = %q, want %q", c.wait, got, c.want)
		}
	}
	// The guard: a zero wait omits the header rather than sending "Retry-After: 0".
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/login/local", nil)
	writeRateLimited(rec, r, 0, "too many failed attempts")
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q for a zero wait, want the header absent", got)
	}
}

// TestTheEnvelopeCarriesBothRequiredMembers pins the schema's `required: [code, message]` through
// the Go: the components.schemas.Error the spec generates (dto.Error) makes code and message
// mandatory members, so an SDK generated from the schema receives both even when the message is
// empty. The hand-written struct the envelope used before WP40 carried ,omitempty on all four and
// would have dropped `"message":""` off the wire entirely — the one place the two drifted.
func TestTheEnvelopeCarriesBothRequiredMembers(t *testing.T) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	WriteError(rec, r, http.StatusBadRequest, "invalid_request", "", nil)

	var wire map[string]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		t.Fatalf("decode envelope %q: %v", rec.Body.String(), err)
	}
	inner, ok := wire["error"]
	if !ok {
		t.Fatalf("envelope %q has no error member", rec.Body.String())
	}
	if _, ok := inner["code"]; !ok {
		t.Errorf("envelope %q carries no error.code — a required member missing", rec.Body.String())
	}
	msg, ok := inner["message"]
	if !ok {
		t.Errorf("envelope %q carries no error.message even when empty — the ,omitempty the "+
			"hand-written struct carried dropped a required member", rec.Body.String())
	} else if msg != "" {
		t.Errorf("error.message = %v, want the empty string the handler passed", msg)
	}
	// The control: an empty message must not conjure the optional members. requestId stays absent
	// with no middleware in the path, and details stays absent with no details passed.
	if _, ok := inner["details"]; ok {
		t.Errorf("envelope carries error.details with none passed — the optional member leaked")
	}
}

// TestThe429OnTheWireCarriesRetryAfter runs the promise through the real endpoint: five wrong
// passwords spend the §14 budget, the sixth POST /api/v1/login/local answers 429, and the response
// carries a Retry-After that is a whole second count within the 15-minute window. This is the pin
// that a future handler could not satisfy by setting the header only in writeRateLimited's unit
// tests while the login branch regresses back to a bare WriteErrorf.
func TestThe429OnTheWireCarriesRetryAfter(t *testing.T) {
	router, _ := newRouterFixture(t)
	const body = `{"username":"tester","password":"wrong"}`
	for i := 1; i <= 5; i++ {
		rec := doBody(router, http.MethodPost, "/api/v1/login/local", "", body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("failed attempt %d = %d, want 401: %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := doBody(router, http.MethodPost, "/api/v1/login/local", "", body)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt = %d, want 429", rec.Code)
	}
	raw := rec.Header().Get("Retry-After")
	secs, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatalf("Retry-After = %q, want delay-seconds: %v", raw, err)
	}
	if secs < 1 || secs > 15*60 {
		t.Errorf("Retry-After = %d, want 1..900 (the 15-minute window in seconds)", secs)
	}
}

// ——— WP44: §1.3.1's header on the success path ———
//
// Before WP44 the X-Cmxweb-Request-Id header rode on two carriers: the global middleware chain, and
// WriteError alone. writeJSON and writeBody set nothing, so a 200 — the response §1.3.1 singles out
// ("so a call that *succeeded* is correlatable with the audit log too") — carried the header only
// as long as withRequestID ran first, and a handler invoked without the chain answered with no id at
// all. The two tests below pin the halves the package separates: the wire contract through the full
// router, and the writers standing on their own underneath it.

// TestSuccessResponsesCarryTheRequestID is the wire-contract pin: every 200 the router answers —
// the probes, the version, a list read, the OpenAPI bytes — carries X-Cmxweb-Request-Id in the
// §1.3.1 shape. It does not depend on the writer's own stamp (the middleware would satisfy it), so
// what it grades is the header never disappearing from the response again, whichever layer loses it.
func TestSuccessResponsesCarryTheRequestID(t *testing.T) {
	router, token := newRouterFixture(t)
	for _, tc := range []struct{ path, tok string }{
		{"/readyz", ""},
		{"/api/v1/version", token},
		{"/api/v1/sessions", token},
		{"/api/openapi.yaml", token}, // the 401 arm it took under newRouterFixture — the SPA trio is gated here
	} {
		rec := doRequest(router, http.MethodGet, tc.path, tc.tok)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200: %s", tc.path, rec.Code, truncate(rec.Body.String()))
		}
		id := rec.Header().Get(HeaderRequestID)
		if !strings.HasPrefix(id, "req_") || len(id) != 12 {
			t.Errorf("GET %s: %s = %q, want the minted %s shape", tc.path, HeaderRequestID, id, HeaderRequestID)
		}
	}
}

// TestWritersEchoASuppliedRequestID is the pin underneath the contract: a request that never meets
// the middleware — §1.3.1 lets a client supply its own id, and RequestID falls back to the request
// header — handed to each writer directly. The response header can then only come from the writer
// itself, which is exactly the mutation the pin exists for: delete the Header().Set inside
// setRequestID and every assertion below loses the echoed id.
func TestWritersEchoASuppliedRequestID(t *testing.T) {
	const supplied = "req_deadbeef"
	newReq := func(path string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(HeaderRequestID, supplied)
		return req
	}

	check := func(t *testing.T, what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if got := rec.Header().Get(HeaderRequestID); got != supplied {
			t.Errorf("%s: %s = %q, want the id the request supplied (%q)", what, HeaderRequestID, got, supplied)
		}
	}

	rec := httptest.NewRecorder()
	_ = writeJSON(rec, newReq("/x"), http.StatusOK, dto.HealthResponse{Status: "ok"})
	check(t, "writeJSON", rec)

	rec = httptest.NewRecorder()
	_ = writeBody(rec, newReq("/x"), http.StatusOK, "application/json; charset=utf-8", []byte(`{}`))
	check(t, "writeBody", rec)

	// The 304 arm: §1.3.1 says a 304 carries the header too, and writeBody stamps before the
	// If-None-Match branch rather than after it.
	rec = httptest.NewRecorder()
	req := newReq("/x")
	req.Header.Set("If-None-Match", "*")
	_ = writeBody(rec, req, http.StatusOK, "application/json; charset=utf-8", []byte(`{}`))
	if rec.Code != http.StatusNotModified {
		t.Fatalf("writeBody with If-None-Match:* = %d, want 304", rec.Code)
	}
	check(t, "writeBody (304)", rec)

	// Through a real handler, still below the middleware chain: handleVersion answers a 200 via
	// writeDTO → writeBody, and the header must survive that path on its own.
	router, _ := newRouterFixture(t)
	rec = httptest.NewRecorder()
	router.handleVersion(rec, newReq("/api/v1/version"))
	if rec.Code != http.StatusOK {
		t.Fatalf("direct handleVersion = %d, want 200", rec.Code)
	}
	check(t, "handleVersion", rec)

	// And the error writer: WriteError's inline stamp moved into writeJSON's setRequestID call, so
	// the 50 WriteErrorf sites now carry the header by the same one-line mechanism.
	rec = httptest.NewRecorder()
	WriteErrorf(rec, newReq("/x"), http.StatusNotFound, "not_found", "no such thing")
	check(t, "WriteErrorf", rec)
}

// TestWriteAuthErrorCarriesASuppliedRequestID is the sibling of the F-10 pin above: there, a
// request with no id left the body's requestId empty and the test said so on purpose ("this pins
// the message, not the id"). WP44 makes it possible to pin the id half too — a request that
// carries one must come back with it in the envelope, not only in the header.
func TestWriteAuthErrorCarriesASuppliedRequestID(t *testing.T) {
	const supplied = "req_0abc1234"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	req.Header.Set(HeaderRequestID, supplied)
	WriteAuthError(rec, req, errors.New("collector: get https://prometheus:9090/api/v1/query: nope"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var body struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"requestId"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 500 body: %v (body %s)", err, rec.Body.String())
	}
	if body.Error.RequestID != supplied {
		t.Errorf("envelope requestId = %q, want the supplied %q", body.Error.RequestID, supplied)
	}
	if got := rec.Header().Get(HeaderRequestID); got != supplied {
		t.Errorf("%s = %q, want the supplied %q — the header and the body carry the same id", HeaderRequestID, got, supplied)
	}
}
