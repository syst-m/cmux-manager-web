package api

// audit_test.go — the router-enforced audit row (the audit's F-07) and the seam WP36 added to it.
//
// The case in evidence is the login. POST /api/v1/login/local is a write row, so auditWrite builds
// its row from the request — and the request arrives anonymously: the open group's ModeOff gate
// authenticates nobody, and the subject only exists once Local.Authenticate succeeds inside the
// handler. The wrapper sits around the gate, so the request object it holds is the pre-gate one:
// SubjectFrom misses, actorFrom's !ok arm returned ("", ""), and every login was audited as
// `"actor": {}` — a row that could not name who logged in (rule 5 in substance: an audit row that
// cannot name its actor fails, even when the HTTP response is correct).
//
// The fix's shape: the handler hands the resolved subject to the write via setAuditSubject, and
// routerAuditEvent prefers it. These tests read the row back through the same HTTP surface the SPA
// and the e2e journey do — GET /api/v1/audit — and assert the serialised actor, because the defect
// was visible in the JSON and invisible in the struct.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// doLogin performs the §2.3 local login through the full chain and asserts it answered 200.
func doLogin(t *testing.T, router *Router, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/login/local",
		strings.NewReader(`{"username":`+jsonString(username)+`,"password":`+jsonString(password)+`}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/login/local = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	return rec
}

// TestLoginLocalAuditRowNamesItsActor is WP36's definition of done, end to end at the JSON level:
// a successful local login must leave one audit row naming the account that logged in, with
// via "local" — the credential the login established — and not the empty actor the pre-fix generic
// row serialised.
func TestLoginLocalAuditRowNamesItsActor(t *testing.T) {
	st := store.NewMemory()
	hash, err := auth.HashPassword("hunter2")
	if err != nil {
		t.Fatalf("auth.HashPassword: %v", err)
	}
	a, err := auth.New(auth.Config{
		Auth: "local", AuthMetrics: "none", OnAuthError: WriteAuthError,
		Local: auth.LocalConfig{Users: []auth.LocalUser{
			{Username: "frank", Role: auth.RoleAdmin, PasswordHash: hash},
		}},
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	router, err := NewRouter(Deps{Auth: a, Kube: newTestKube(t), Store: st})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	login := doLogin(t, router, "frank", "hunter2")

	// Read the row back through the wire — the same route the e2e's 09-audit journey reads. The
	// reader needs a credential of its own: /api/v1/audit is an app-group route, and the one the
	// login just issued is the honest one to read the trail with.
	readReq := httptest.NewRequest(http.MethodGet, "/api/v1/audit", nil)
	for _, cookie := range login.Result().Cookies() {
		readReq.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, readReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/audit = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode audit list: %v", err)
	}

	var found int
	for _, entry := range body.Items {
		if entry["action"] != "login.local" {
			continue
		}
		found++
		// The serialised-JSON assertion. Pre-fix the actor was `{}`; post-fix it must name frank.
		// The literal defect shape is re-checked on the entry's own JSON, since an empty Go map and
		// an absent key are what a struct-level assertion would conflate.
		raw, err := json.Marshal(entry["actor"])
		if err != nil {
			t.Fatalf("marshal actor: %v", err)
		}
		if strings.Contains(string(raw), "{}") {
			t.Fatalf("login.local row serialised the actor as %s — the pre-WP36 empty object", raw)
		}
		actor, ok := entry["actor"].(map[string]any)
		if !ok {
			t.Fatalf("login.local row actor = %s, want an object", raw)
		}
		if actor["id"] != "frank" {
			t.Errorf("login.local row actor.id = %v, want \"frank\" — the row must name who logged in", actor["id"])
		}
		if actor["username"] != "frank" {
			t.Errorf("login.local row actor.username = %v, want \"frank\"", actor["username"])
		}
		if actor["via"] != string(auth.KindLocal) {
			t.Errorf("login.local row actor.via = %v, want \"local\" — the credential the login established", actor["via"])
		}
	}
	if found != 1 {
		t.Errorf("audit list carries %d login.local rows, want exactly 1", found)
	}
}

// TestAuditSubjectSeamIsANoOpOutsideTheWrapper pins the other end of the seam: a handler invoked
// directly — a unit test, not the router — has no sink on its context, and setAuditSubject must
// neither panic nor invent a sink. The positive control proves the lookup fires when auditWrite did
// run, so the no-op above is the wrapper's absence and not a broken seam.
func TestAuditSubjectSeamIsANoOpOutsideTheWrapper(t *testing.T) {
	st := store.NewMemory()
	a, err := auth.New(auth.Config{Auth: "local", AuthMetrics: "none", OnAuthError: WriteAuthError})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	router, err := NewRouter(Deps{Auth: a, Kube: newTestKube(t), Store: st})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	subject := auth.Subject{ID: "frank", Username: "frank", Credential: auth.KindLocal}

	// The no-op: a bare request, no sink on the context.
	bare := httptest.NewRequest(http.MethodPost, "/api/v1/login/local", nil)
	router.setAuditSubject(bare, subject)
	if sink := auditSinkFrom(bare.Context()); sink != nil {
		if sub := sink.resolved(); sub != nil {
			t.Errorf("setAuditSubject reached a sink on a bare request — the seam fired outside auditWrite (%+v)", *sub)
		}
	}

	// The positive control: inside auditWrite the same call must land on the per-request sink.
	var seen *auth.Subject
	wrapped := router.auditWrite(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.setAuditSubject(r, subject)
		if sink := auditSinkFrom(r.Context()); sink != nil {
			seen = sink.resolved()
		}
	}))
	wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", nil))
	if seen == nil {
		t.Fatal("setAuditSubject did not reach the sink inside auditWrite")
	}
	if seen.ID != subject.ID || seen.Credential != subject.Credential {
		t.Errorf("sink resolved %+v, want the login subject {ID:frank, Credential:local}", *seen)
	}
}
