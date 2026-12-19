package api

// response_test.go — WP20 finding 2's pin. api.md §1.5's ETag formula and internal/kube's
// Client.ETag had drifted apart — weakETag hashed the content while the spec parenthesised
// "informer generation + content hash" — because the suite pinned the formula nowhere. WP20
// decided the shared writer's formula is the content half (the reasoning lives on weakETag and in
// the commit message); these tests are what makes the decision hold: the value is pinned, the
// stability the decision rests on is pinned, and the §1.5 rule is pinned through the production
// write path so neither side can drift silently again.

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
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
