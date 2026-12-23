// Package proofs holds the non-runtime exploit proofs for the 2026-12-20 offensive-security
// audit of cmux-manager-web (branch wp-hacker-man @ 59a36a8).
//
// It is a test package inside the module so it can import internal/... — the audit's rule is that
// a finding must be reproducible by someone else without attacking the live deployment, so every
// proof here is a Go test against the real exported surface (api.NewRouter, auth.New,
// auth.NewOIDCRP, collector.New, kube.NewWithClientset) and nothing is mocked in place of the
// code under test. The only fakes are the ones the repo itself documents as seams:
// k8s.io/client-go/kubernetes/fake behind kube.NewWithClientset, and collector.Config.Transport.
//
// Test-to-finding map (see ../report.md). Test functions are named after the finding id, so
// grepping a finding id from the report lands on its proof. The names are the ones the audit
// published and the ones report.md cites; after the WP27 remediation each proof asserts the
// FIXED behaviour — the function names stayed put so the report's citations still resolve.
//
//	harness_test.go
//	  TestF02_OpenRedirectAndAdminSessionFromUnsignedToken      F-02  returnTo sanitized to a table path (else "/"), chained with F-01
//	  TestF03_XFFDefeatsLoginRateLimit                          F-03  X-Forwarded-For honoured only from a trusted proxy
//	  TestF04_UnboundedUpstreamRead                             F-04  8 MiB upstream cap + bounded LRU cache
//	  TestF09_RequestIDReflection                               F-09  echoed request id capped at 64 bytes + valid field value; logged
//	  TestF12_RuntimeClassifierCorpus                           F-12  runtimeOfSegment/podRuntime/podConnect corpus
//	  TestEvidence_AuthTableAndSessionKindChecks                —     "checked and correctly handled" evidence
//	f05_f06_test.go
//	  TestF05_CABundleErrorSwallowed                            F-05  an unreadable CA bundle is a NewOIDCRP error, not a silent fallback
//	  TestF06_APITokenRoleDefaultsToAdmin                       F-06  the default role is read-only unless admin-role says admin
package proofs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api"
	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// ns is kube.DefaultNamespace, the only namespace v1 manages (deploy/templates/00-rbac.yaml.tmpl
// scopes the Role to it).
const ns = "ade-sandbox"

// ————————————————————————— helpers —————————————————————————

// testKube builds a synced kube.Client over a fake clientset — the seam internal/api's own
// router_test.go uses (internal/api/router_test.go:478), so the harness exercises the real informer
// cache rather than a stub.
func testKube(t *testing.T, objs ...k8sruntime.Object) *kube.Client {
	t.Helper()
	kc, err := kube.NewWithClientset(kube.Config{Namespace: ns}, fake.NewSimpleClientset(objs...))
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := kc.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}
	return kc
}

// proofStore seeds the users table the way cmd/cmxweb's buildDeps does: one row per local user,
// with the row id equal to the username — F89's shape, the id the subject carries and the one the
// route family resolves. The proofs predate M8: handleUsers read auth.LocalUsers, so Deps carried
// no Store at all and /api/v1/users answered from the bcrypt index. WP101 moved the read onto
// store.Users(), and a nil Store answers the M2 scaffold guard's 501 — which is why F02's
// forged-admin-session proof started failing at 3e7d67d without a single gate turning red, the
// proof suite being the one go-test target `make lint` does not run. Mirroring the seed here makes
// the proof assert what it always meant to: that the session reaches a route answering 200 with a
// real list, rather than 501 with a scaffold error.
func proofStore(t *testing.T, cfg auth.Config) *store.Memory {
	t.Helper()
	st := store.NewMemory()
	ctx := context.Background()
	for _, u := range cfg.Local.Users {
		if u.Username == "" {
			continue
		}
		if err := st.Users().Upsert(ctx, store.User{
			ID:           u.Username,
			Username:     u.Username,
			DisplayName:  u.DisplayName,
			Email:        u.Email,
			Source:       "local",
			Role:         store.Role(u.Role),
			PasswordHash: u.PasswordHash,
		}); err != nil {
			t.Fatalf("seed user %q: %v", u.Username, err)
		}
	}
	return st
}

// mustRouter assembles the real router the way cmd/cmxweb does: auth.Config → auth.New →
// api.NewRouter. OnAuthError is set because that is the wiring main.go uses; leaving it nil makes
// auth write its own error body and hides api's envelope from the proof.
func mustRouter(t *testing.T, cfg auth.Config, objs ...k8sruntime.Object) *api.Router {
	t.Helper()
	a, err := auth.New(cfg)
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	r, err := api.NewRouter(api.Deps{Auth: a, Kube: testKube(t, objs...), Store: proofStore(t, cfg)})
	if err != nil {
		t.Fatalf("api.NewRouter: %v", err)
	}
	return r
}

// do runs one request through the full chain (withAccessLog → withRequestID → mux), the way
// http.Server does, with an optional header set and body.
func do(r *api.Router, method, path string, headers map[string]string, body string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "10.9.9.9:54321"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// adminToken mints one admin API token and returns the store plus the raw bearer value.
func adminToken(t *testing.T) (auth.TokenStore, string) {
	t.Helper()
	ts := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := ts.Add(raw, auth.TokenRecord{
		ID: "tok_proof", Owner: "proof", Role: auth.RoleAdmin, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	return ts, raw
}

// jwt builds a compact JWS from an arbitrary header and payload plus the given signature segment.
// Because encoding/json sorts map keys, the encoding is deterministic.
func jwt(t *testing.T, header, claims map[string]any, sig string) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(hb) + "." +
		base64.RawURLEncoding.EncodeToString(cb) + "." + sig
}

// queryParam reads one query parameter out of an absolute URL.
func queryParam(t *testing.T, raw, name string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u.Query().Get(name)
}

// ————————————————————————— F-02 —————————————————————————

// TestF02_OpenRedirectAndAdminSessionFromUnsignedToken chains F-01 with the callback's returnTo
// handling. At the audit the chain was: returnTo was stored verbatim in LoginState and the
// callback 302'd back to it unvalidated (internal/api/login.go:36 → :89-95), so an attacker who
// sent the victim to GET /login?returnTo=https://evil.example/steal aimed the whole OIDC flow —
// and the cmxweb_session cookie set in the same 302 response — at the attacker's origin.
//
// WP27 runs the chain twice, through the HTTP surface in both steps:
//
//   - the attack flow: returnTo is the absolute URL. sanitizeReturnTo (internal/api/login.go)
//     keeps only root-relative paths that match auth.Default()'s path set, so the callback's
//     Location must now be "/" — the flip.
//   - the still-passing flows: returnTo=/api/v1/sessions is a known path and must survive
//     verbatim; returnTo=/settings is relative but not a table path and must fall back to "/".
//
// The forged id_token the IdP stub returns is signed with the RSA key f01_test.go publishes, and the
// RP's jwks_uri is that same stub JWKS. WP27 could hand Verify the literal signature "Z2FyYmFnZQ"
// because the signature was not checked yet; after WP30 closed that residual an unsigned token buys
// no session at all, so the token this chain needs to be one Verify accepts. What is still forged is
// the identity inside it — sub, email and groups are the attacker's, and the session the callback
// mints from a genuine signature still authenticates /api/v1/me as admin. That is the chain the
// finding described: verify the signature and the payload's own contents are what decide the role.
func TestF02_OpenRedirectAndAdminSessionFromUnsignedToken(t *testing.T) {
	const attacker = "https://evil.example/steal"

	forged := signRS256(t,
		map[string]any{"alg": "RS256", "typ": "JWT", "kid": f01RSAKid},
		map[string]any{
			"iss": "https://10.10.111.140", "aud": "cmux-manager-web", "sub": "attacker",
			"email": "attacker@evil.example", "name": "Attacker",
			"groups": []string{"freeidp.admin"},
			"exp":    time.Now().Add(time.Hour).Unix(),
		})

	var tokenCalls int
	var mu sync.Mutex
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/token" {
			http.NotFound(w, req)
			return
		}
		mu.Lock()
		tokenCalls++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": forged,
		})
	}))
	defer idp.Close()

	cfg := auth.Config{
		Auth:        "both", // the deployed value: deploy/templates/10-config.yaml.tmpl auth.mode
		AuthMetrics: "none",
		OIDC: auth.OIDCConfig{
			Issuer: "https://10.10.111.140", ClientID: "cmux-manager-web",
			AuthorizationURL: idp.URL + "/authorize", TokenURL: idp.URL + "/token",
			JWKSURL: f01JWKSServer(t), // the stub JWKS that publishes the key `forged` is signed with
		},
	}
	a, err := auth.New(cfg)
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	r, err := api.NewRouter(api.Deps{Auth: a, Kube: testKube(t), Store: proofStore(t, cfg)})
	if err != nil {
		t.Fatalf("api.NewRouter: %v", err)
	}

	// runFlow drives the complete browser flow over HTTP: GET /login?returnTo=… (the handler
	// sanitizes the parameter before it reaches LoginState.ReturnTo), then the callback with the
	// attacker's code and the state the authorize redirect named. It returns the redirect Location,
	// the session cookie the callback set, the state (so the replay can reuse it), and the number
	// of times the stub's token endpoint was reached during the flow.
	runFlow := func(returnTo string) (location, session, state string, calls int) {
		rec := do(r, http.MethodGet, "/login?returnTo="+url.QueryEscape(returnTo), nil, "")
		if rec.Code != http.StatusFound {
			t.Fatalf("GET /login?returnTo=%s → %d, want 302 (body %s)", returnTo, rec.Code, rec.Body.String())
		}
		state = queryParam(t, rec.Header().Get("Location"), "state")
		if state == "" {
			t.Fatal("authorize URL carries no state")
		}
		mu.Lock()
		tokenCalls = 0
		mu.Unlock()

		rec = do(r, http.MethodGet, "/login/callback?code=attacker-code&state="+url.QueryEscape(state), nil, "")
		if rec.Code != http.StatusFound {
			t.Fatalf("callback status = %d, want 302 (body %s)", rec.Code, rec.Body.String())
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == auth.CookieName {
				session = c.Value
			}
		}
		if session == "" {
			t.Fatalf("callback set no %s cookie (headers %v)", auth.CookieName, rec.Header())
		}
		mu.Lock()
		calls = tokenCalls
		mu.Unlock()
		return rec.Header().Get("Location"), session, state, calls
	}

	// The attack flow: everything about it is attacker-supplied — the returnTo, and through the
	// handler's own step 1 the code and the state.
	location, session, state, calls := runFlow(attacker)
	// The flip: the absolute URL did not survive sanitization, and the flow lands on the home
	// page instead of the attacker's origin.
	if location != "/" {
		t.Fatalf("Location = %q, want %q — an absolute returnTo must be sanitized to the fallback", location, "/")
	}
	if calls != 1 {
		t.Fatalf("token endpoint called %d times, want 1", calls)
	}

	// Replay the same callback → the state is single-use (auth.TakeState deletes it), so the
	// second attempt fails at the state. This is the one control that was correctly implemented
	// pre-remediation and still is.
	rec2 := do(r, http.MethodGet, "/login/callback?code=attacker-code&state="+url.QueryEscape(state), nil, "")
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("replayed callback status = %d, want 401 invalid_state", rec2.Code)
	}

	// The forged cookie authenticates the app group, and the role it carries is admin — the
	// chain's other half: the sanitization fixed the redirect, not the token.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Cookie", auth.CookieName+"="+session)
	rec3 := httptest.NewRecorder()
	r.ServeHTTP(rec3, req)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me with the forged session = %d, want 200 (body %s)", rec3.Code, rec3.Body.String())
	}
	var u dto.User
	if err := json.Unmarshal(rec3.Body.Bytes(), &u); err != nil {
		t.Fatalf("decode /api/v1/me: %v (body %s)", err, rec3.Body.String())
	}
	if u.Role != dto.RoleAdmin {
		t.Fatalf("role = %q, want admin (groups claim freeidp.admin)", u.Role)
	}
	if u.Username != "attacker@evil.example" {
		t.Fatalf("username = %q, want attacker@evil.example", u.Username)
	}
	if u.Source != "oidc" {
		t.Fatalf("source = %q, want oidc", u.Source)
	}

	// And the admin session reaches an admin-only route, which is the actual privilege gained.
	rec4 := do(r, http.MethodGet, "/api/v1/users", map[string]string{"Cookie": auth.CookieName + "=" + session}, "")
	if rec4.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/users with the forged admin session = %d, want 200 (body %s)", rec4.Code, rec4.Body.String())
	}

	// The still-passing case: a returnTo that names a real table path survives the sanitizer.
	if got, _, _, _ := runFlow("/api/v1/sessions"); got != "/api/v1/sessions" {
		t.Fatalf("Location for a known relative returnTo = %q, want it preserved verbatim", got)
	}
	// The conservative side of the trade, recorded for the report: a root-relative path that is
	// *not* a table path (/settings is an SPA route, not an API row) falls back to "/" rather
	// than to the deep link.
	if got, _, _, _ := runFlow("/settings"); got != "/" {
		t.Fatalf("Location for the unknown relative returnTo = %q, want the %q fallback", got, "/")
	}
}

// ————————————————————————— F-03 —————————————————————————

// TestF03_XFFDefeatsLoginRateLimit proves what api.clientIP (internal/api/login.go) enforces
// about X-Forwarded-For. At the audit it was trusted unconditionally, so the per-(username, IP)
// budget of api.md §14 was only as strong as the header the client sent: rotating XFF never
// accumulated attempts. WP27's fix — XFF is honoured only when the direct peer is inside
// Deps.TrustedProxies, and the default (no proxies configured) is never trust — flips the proof:
// the rotating-XFF case now accumulates against the peer alone, and the audit's original
// 12-distinct-addresses-never-lock-out behaviour holds only from a configured proxy.
func TestF03_XFFDefeatsLoginRateLimit(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	cfg := auth.Config{
		Auth:        "local",
		AuthMetrics: "none",
		Local: auth.LocalConfig{
			SecretName:    "cmux-manager-web-auth",
			MaxAttempts:   5,
			AttemptWindow: 15 * time.Minute,
			Users: []auth.LocalUser{{
				Username: "admin", Role: auth.RoleAdmin, PasswordHash: string(hash),
			}},
		},
	}
	body := `{"username":"admin","password":"wrong-password"}`

	t.Run("fixed source address → 429 after the budget", func(t *testing.T) {
		r := mustRouter(t, cfg)
		var codes []int
		for i := 0; i < 7; i++ {
			codes = append(codes, do(r, http.MethodPost, "/api/v1/login/local", nil, body).Code)
		}
		want := []int{401, 401, 401, 401, 401, 429, 429}
		if fmt.Sprint(codes) != fmt.Sprint(want) {
			t.Fatalf("codes = %v, want %v", codes, want)
		}
	})

	t.Run("rotating X-Forwarded-For from an untrusted peer → the header is ignored", func(t *testing.T) {
		// The audit's shape — a rotating header — against the fix. The peer is 10.9.9.9 (harness
		// do()) and 10.9.9.9 is not a configured trusted proxy, so clientIP drops the header and
		// keys the limit on the peer alone: the budget that took 12 rotating addresses pre-
		// remediation now takes 5 attempts and locks out from the 6th.
		r := mustRouter(t, cfg)
		for i := 0; i < 12; i++ {
			xff := fmt.Sprintf("203.0.113.%d", i)
			rec := do(r, http.MethodPost, "/api/v1/login/local", map[string]string{"X-Forwarded-For": xff}, body)
			want := http.StatusUnauthorized
			if i >= 5 {
				want = http.StatusTooManyRequests
			}
			if rec.Code != want {
				t.Fatalf("attempt %d with XFF %s → %d, want %d (the peer is untrusted, so the header cannot choose the bucket)", i, xff, rec.Code, want)
			}
		}
	})

	t.Run("one XFF value shared by all attempts → 429 on the 6th", func(t *testing.T) {
		// Same router, single header value: it survives the fix by accident of value — XFF is now
		// ignored and the peer's own budget fills the same way. This sub-test predates the fix
		// (it proved the limiter worked, not that the IP was unspoofable) and still passes.
		r := mustRouter(t, cfg)
		for i := 0; i < 5; i++ {
			if code := do(r, http.MethodPost, "/api/v1/login/local", map[string]string{"X-Forwarded-For": "198.51.100.7"}, body).Code; code != 401 {
				t.Fatalf("attempt %d → %d, want 401", i, code)
			}
		}
		if code := do(r, http.MethodPost, "/api/v1/login/local", map[string]string{"X-Forwarded-For": "198.51.100.7"}, body).Code; code != http.StatusTooManyRequests {
			t.Fatalf("6th attempt from the same spoofed XFF → %d, want 429", code)
		}
	})

	// The unbounded-key-space finding of the same audit wave, re-asserted against the fix: the
	// attempts map grew one entry per distinct header value. With XFF ignored from an untrusted
	// peer, 40 rotating addresses no longer mint 40 keys — they are one attacker against one
	// bucket, and everything past the first budget of 5 is a 429.
	t.Run("40 spoofed addresses x 5 attempts → one bucket, not 40", func(t *testing.T) {
		r := mustRouter(t, cfg)
		var codes []int
		for i := 0; i < 200; i++ {
			xff := fmt.Sprintf("192.0.2.%d", i%40)
			codes = append(codes, do(r, http.MethodPost, "/api/v1/login/local", map[string]string{"X-Forwarded-For": xff}, body).Code)
		}
		for i, code := range codes {
			want := http.StatusUnauthorized
			if i >= 5 {
				want = http.StatusTooManyRequests
			}
			if code != want {
				t.Fatalf("request %d (XFF 192.0.2.%d) -> %d, want %d", i, i%40, code, want)
			}
		}
	})

	// The flip in the other direction: XFF honoured when the peer *is* a configured proxy. The
	// peer 10.9.9.9 (harness do()) is inside the single-CIDR set, so the first XFF entry keys the
	// limit and 12 attempts across 12 distinct addresses each stay under their own budget — the
	// audit's original 12×401 sequence, which now requires the deployment to name the proxy.
	t.Run("XFF from a trusted peer is honoured → 12 distinct budgets", func(t *testing.T) {
		a, err := auth.New(cfg)
		if err != nil {
			t.Fatalf("auth.New: %v", err)
		}
		r, err := api.NewRouter(api.Deps{Auth: a, Kube: testKube(t), TrustedProxies: []string{"10.9.9.9/32"}, Store: proofStore(t, cfg)})
		if err != nil {
			t.Fatalf("api.NewRouter: %v", err)
		}
		for i := 0; i < 12; i++ {
			xff := fmt.Sprintf("203.0.113.%d", i)
			rec := do(r, http.MethodPost, "/api/v1/login/local", map[string]string{"X-Forwarded-For": xff}, body)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d with XFF %s → %d, want 401 (the peer is trusted, so each address gets its own budget)", i, xff, rec.Code)
			}
		}
	})
}

// ———————————————————————————————————————————————————————————————————— F-12 ————————————————————————————————————————————————————————————————————

// TestF12_RuntimeClassifierCorpus exercises the classifier chain (internal/api/sessions.go:273
// runtimeOfSegment → :293 podRuntime → :369 podConnect → :425 splitImage) through the HTTP
// surface, over the corpus the audit brief names plus the pod shapes the cluster actually contains.
// The cluster supplies every input: pod name, the app.kubernetes.io/name label, the container image
// reference, and the pod IP.
//
// WP27 asserts the fixed behaviour. The audit's five flipped rows now read: CMUX-x and
// nolabel-CMUX classify (the case decision is fold, recorded in fuzz/runtimeofsegment.tsv);
// cmux-manager-web-2 does not (the exclusion is prefix-aware); orca-x;curl evil and cmux-ip" lose
// their ws URL and ssh target respectively (podConnect validates pod.Name and Status.PodIP before
// either reaches the wire). The other rows still answer exactly what they answered pre-remediation —
// the fixes must not move a row that was never affected.
func TestF12_RuntimeClassifierCorpus(t *testing.T) {
	type row struct {
		name        string
		label       string // "" → no app.kubernetes.io/name label at all
		image       string
		ip          string
		wantRuntime string
		wantSSH     string
		wantWS      string
		note        string
	}
	rows := []row{
		{"cmux-dev", "cmux-dev", "ghcr.io/syst-m/cmux:1.9.0", "10.42.0.11", "cmux", "cmux@10.42.0.11:2222", "", "the normal case"},
		{"orca-ml", "orca-ml", "ghcr.io/syst-m/orca:0.4.2", "10.42.0.12", "orca", "", "http://orca-ml.ade-sandbox.svc.cluster.local:6768", "the normal case"},
		{"cmux", "cmux", "img:1", "10.42.0.13", "cmux", "cmux@10.42.0.13:2222", "", "bare segment"},
		{"orca", "orca", "img:1", "10.42.0.14", "orca", "", "http://orca.ade-sandbox.svc.cluster.local:6768", "bare segment"},
		{"cmux-", "cmux-", "img:1", "10.42.0.15", "cmux", "cmux@10.42.0.15:2222", "", "trailing dash → segment is cmux"},
		{"orca-", "orca-", "img:1", "", "orca", "", "http://orca-.ade-sandbox.svc.cluster.local:6768", "ws URL built from a name that is only a dash"},
		{"cmuxbox", "cmuxbox", "img:1", "10.42.0.16", "", "", "", "not the substring test: cmuxbox ≠ cmux"},
		{"oracled", "oracled", "img:1", "10.42.0.17", "", "", "", "oracled ≠ orca"},
		{"CMUX-x", "CMUX-x", "img:1", "10.42.0.18", "cmux", "cmux@10.42.0.18:2222", "", "WP27/F-12: the case decision is fold — CMUX-x folds to cmux-x and keeps the runtime AND the ssh endpoint"},
		{"-", "-", "img:1", "10.42.0.19", "", "", "", "leading dash → empty segment"},
		{"", "", "", "", "", "", "", ""}, // placeholder, replaced below
		{"cmuxbox2", "cmuxbox2", "img:1", "", "", "", "", ""},
		{"cmux-manager-web", "cmux-manager-web", "ghcr.io/syst-m/cmux-manager-web:59a36a8", "10.42.0.20", "", "", "", "the manager's own pod, excluded by exact name"},
		{"cmux-manager-web-2", "cmux-manager-web-2", "img:1", "10.42.0.21", "", "", "", "WP27/F-12: the exclusion is prefix-aware, so a second manager replica under the manager's name is excluded like the original"},
		{"nolabel-cmux", "", "registry.example/cmux-dev:v1", "10.42.0.22", "cmux", "cmux@10.42.0.22:2222", "", "image fallback when the label is absent"},
		{"nolabel-manager", "", "ghcr.io/syst-m/cmux-manager-web@sha256:5ce4a51e", "10.42.0.23", "", "", "", "manager excluded via the image base too"},
		{"nolabel-CMUX", "", "registry.example/CMUX:v1", "10.42.0.24", "cmux", "cmux@10.42.0.24:2222", "", "WP27/F-12: the image fallback is case-folded like the label path — registry.example/CMUX:v1 classifies as cmux"},
		{"cmux-meta", `cmux;rm -rf /`, "img:1", "10.42.0.25", "", "", "", "the cut is at the first dash, so the segment is cmux;rm: a label with shell metacharacters after cmux loses the runtime AND the ssh endpoint"},
		{"orca-meta", `orca;X`, "img:1", "10.42.0.26", "", "", "", "same rule: the segment orca;X is not orca, so the ws URL disappears with the runtime"},
		{"weird;name", "cmux", "img:1", "10.42.0.29", "cmux", "cmux@10.42.0.29:2222", "", "for a labelled pod the label is the classifier input; the pod name only reaches the orca ws URL"},
		{"orca-x;curl evil", "orca-x", "img:1", "10.42.0.27", "orca", "", "", "WP27/F-12: pod.Name fails the dnsNameish gate, so the ws URL is dropped instead of carrying the metacharacters"},
		{`cmux-ip"`, "cmux-ip", `img:1`, `1.2.3.4"`, "cmux", "", "", "WP27/F-12: Status.PodIP fails netip.ParseAddr, so the ssh target is dropped instead of carrying the quote"},
		{"cmux-../../etc", "cmux-../../etc", "img:1", "10.42.0.28", "cmux", "cmux@10.42.0.28:2222", "", "path metacharacters in the name"},
	}
	// The manager row with no label is the last real entry; drop the placeholder.
	clean := rows[:0]
	for _, r := range rows {
		if r.name != "" {
			clean = append(clean, r)
		}
	}
	rows = clean

	objs := make([]k8sruntime.Object, 0, len(rows))
	for _, r := range rows {
		p := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: r.name, Namespace: ns},
			Spec: corev1.PodSpec{
				NodeName:   "node-a",
				Containers: []corev1.Container{{Name: "main", Image: r.image}},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning, PodIP: r.ip,
				ContainerStatuses: []corev1.ContainerStatus{{Name: "main", Ready: true}},
			},
		}
		if r.label != "" {
			p.Labels = map[string]string{"app.kubernetes.io/name": r.label}
		}
		objs = append(objs, p)
	}

	ts, raw := adminToken(t)
	r := mustRouter(t, auth.Config{Auth: "token", AuthMetrics: "none", Tokens: ts}, objs...)
	rec := do(r, http.MethodGet, "/api/v1/sessions", map[string]string{"Authorization": "Bearer " + raw}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var list dto.SessionList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode session list: %v", err)
	}
	got := map[string]dto.SessionSummary{}
	for _, s := range list.Items {
		got[s.ID] = s
	}
	if int(list.TotalCount) != len(rows) {
		t.Fatalf("totalCount = %d, want %d (the list is capped at api.limit's default 50)", list.TotalCount, len(rows))
	}

	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			s, ok := got[r.name]
			if !ok {
				t.Fatalf("pod %q missing from the list", r.name)
			}
			if s.Runtime != r.wantRuntime {
				t.Errorf("runtime = %q, want %q%s", s.Runtime, r.wantRuntime, noteOf(r.note))
			}
			haveSSH, haveWS := "", ""
			if s.Connect.SSH != nil {
				haveSSH = *s.Connect.SSH
			}
			if s.Connect.WS != nil {
				haveWS = *s.Connect.WS
			}
			if haveSSH != r.wantSSH {
				t.Errorf("connect.ssh = %q, want %q%s", haveSSH, r.wantSSH, noteOf(r.note))
			}
			if haveWS != r.wantWS {
				t.Errorf("connect.ws = %q, want %q%s", haveWS, r.wantWS, noteOf(r.note))
			}
		})
	}
}

func noteOf(n string) string {
	if n == "" {
		return ""
	}
	return " — " + n
}

// ———————————————————————————————————————————————————————————————————— F-04 ————————————————————————————————————————————————————————————————————

// countingTransport is the documented collector seam (collector.Config.Transport,
// internal/collector/prometheus.go:74-76): it answers every request with a canned body and counts
// how many upstream requests the client actually made.
type countingTransport struct {
	mu   sync.Mutex
	n    int
	body func(req *http.Request) string
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	body := ""
	if c.body != nil {
		body = c.body(req)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func (c *countingTransport) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// TestF04_UnboundedUpstreamRead proves what the two allocation findings on the metrics path now
// enforce. At the audit: collector.fetch read the whole upstream body with io.ReadAll and no
// cap, and the cache key embeds every caller-supplied query parameter, so varying ?time= minted
// unbounded entries. WP27's fix — maxUpstreamBytes (8 MiB) on readUpstream and maxCacheEntries
// (1024) with soonest-to-expire eviction in cache.put — flips the proof: a sub-cap body still
// buffers whole, an over-the-cap body is an error rather than an allocation, and the cache stops
// growing at the cap instead of at query cardinality. (The comment here said TestF05 until
// WP27; the finding id is F-04, as ../report.md names it.)
func TestF04_UnboundedUpstreamRead(t *testing.T) {
	al := collector.DefaultAllowlist()
	names := al.Names()
	if len(names) == 0 {
		t.Fatal("default allowlist is empty")
	}
	nq, ok := al.Lookup(names[0])
	if !ok {
		t.Fatalf("allowlist.Names()[0] = %q does not Lookup", names[0])
	}

	t.Run("a multi-MiB upstream body is buffered whole", func(t *testing.T) {
		// ~5 MiB — under maxUpstreamBytes (8 MiB), so the fix leaves this case exactly as the
		// audit found it: the body is allocated whole. The over-cap side is the next sub-test.
		body := vectorBody(t, 40000)
		tr := &countingTransport{body: func(*http.Request) string { return body }}
		c, err := collector.New(collector.Config{
			BaseURL:   "http://prometheus-operated.monitoring.svc.cluster.local:9090",
			Namespace: ns,
			Transport: tr,
		})
		if err != nil {
			t.Fatalf("collector.New: %v", err)
		}
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		res, err := c.Query(context.Background(), nq.Expr, time.Unix(1700000000, 0).UTC())
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("Query: %v", err)
		}
		if len(res.Samples) != 40000 {
			t.Fatalf("samples = %d, want 40000", len(res.Samples))
		}
		allocated := after.TotalAlloc - before.TotalAlloc
		if allocated < uint64(len(body)) {
			t.Fatalf("TotalAlloc grew by %d bytes for a %d-byte upstream body — expected the whole body to be allocated (no io.LimitReader)", allocated, len(body))
		}
		t.Logf("upstream body %d bytes → %d bytes allocated (ratio %.2f)", len(body), allocated, float64(allocated)/float64(len(body)))
		if tr.count() != 1 {
			t.Fatalf("upstream calls = %d, want 1", tr.count())
		}
	})

	t.Run("caller-supplied time mints one cache entry per value", func(t *testing.T) {
		small := `{"status":"success","data":{"resultType":"vector","result":[]}}`
		tr := &countingTransport{body: func(*http.Request) string { return small }}
		c, err := collector.New(collector.Config{
			BaseURL: "http://prometheus-operated.monitoring.svc.cluster.local:9090", Namespace: ns, Transport: tr,
		})
		if err != nil {
			t.Fatalf("collector.New: %v", err)
		}
		const n = 60
		base := time.Unix(1700000000, 0).UTC()
		for i := 0; i < n; i++ {
			if _, err := c.Query(context.Background(), nq.Expr, base.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatalf("Query %d: %v", i, err)
			}
		}
		if got := tr.count(); got != n {
			t.Fatalf("upstream calls for %d distinct ?time= values = %d, want %d (every distinct value is a new cache key)", n, got, n)
		}
		// Replaying the same 60 values is free, which is what proves the growth is key cardinality
		// and not a broken cache: the entries are retained, not re-fetched.
		for i := 0; i < n; i++ {
			if _, err := c.Query(context.Background(), nq.Expr, base.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatalf("replay Query %d: %v", i, err)
			}
		}
		if got := tr.count(); got != n {
			t.Fatalf("replay caused %d upstream calls, want %d (all replays should be cache hits)", got, n)
		}
	})

	// The over-the-cap assertion the WP27 report names: readUpstream allows one byte over
	// maxUpstreamBytes (8 MiB) so "exceeded" is distinguishable from "exactly at the cap", and
	// the failure is an error naming the cap — not a truncated body decodable as JSON.
	t.Run("an over-the-cap upstream body is an error, not an allocation", func(t *testing.T) {
		body := vectorBody(t, 70000) // ~9 MiB of valid vector JSON, over the 8 MiB cap
		if len(body) <= 8<<20 {
			t.Fatalf("corpus body is %d bytes, want over the %d-byte cap", len(body), 8<<20)
		}
		tr := &countingTransport{body: func(*http.Request) string { return body }}
		c, err := collector.New(collector.Config{
			BaseURL:   "http://prometheus-operated.monitoring.svc.cluster.local:9090",
			Namespace: ns,
			Transport: tr,
		})
		if err != nil {
			t.Fatalf("collector.New: %v", err)
		}
		_, err = c.Query(context.Background(), nq.Expr, time.Unix(1700000000, 0).UTC())
		if err == nil {
			t.Fatalf("Query accepted a %d-byte upstream body, want an error over the %d-byte cap", len(body), 8<<20)
		}
		if !strings.Contains(err.Error(), "8388608-byte cap") {
			t.Fatalf("err = %v, want the error naming the 8 MiB cap", err)
		}
	})

	// The N+1-keys-evicts-LRU assertion the WP27 report names: maxCacheEntries is 1024 and put
	// evicts the soonest-to-expire entry (the oldest insert under equal TTLs) once the cap is
	// passed. 1324 distinct ?time= values — the cap plus 300 — must leave the map holding
	// exactly the newest 1024: a replay of the 300th is a hit, a replay of the 0th a miss.
	t.Run("the cap holds: N+300 keys evict the 300 oldest", func(t *testing.T) {
		small := `{"status":"success","data":{"resultType":"vector","result":[]}}`
		tr := &countingTransport{body: func(*http.Request) string { return small }}
		c, err := collector.New(collector.Config{
			BaseURL: "http://prometheus-operated.monitoring.svc.cluster.local:9090", Namespace: ns, Transport: tr,
		})
		if err != nil {
			t.Fatalf("collector.New: %v", err)
		}
		base := time.Unix(1700000000, 0).UTC()
		const fill = 1324 // maxCacheEntries (1024) + 300
		for i := 0; i < fill; i++ {
			if _, err := c.Query(context.Background(), nq.Expr, base.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatalf("fill Query %d: %v", i, err)
			}
		}
		if got := tr.count(); got != fill {
			t.Fatalf("fill phase made %d upstream calls, want %d", got, fill)
		}
		// The 300th entry: inserted after the 300 oldest were evicted, so it must survive.
		if _, err := c.Query(context.Background(), nq.Expr, base.Add(300*time.Second)); err != nil {
			t.Fatalf("replay Query 300: %v", err)
		}
		if got := tr.count(); got != fill {
			t.Fatalf("replay of entry 300 cost %d upstream calls, want 0 — the newest 1024 survive the cap", got-fill)
		}
		// The 0th entry: evicted first. One more upstream call — and exactly one, which is what
		// bounds the map: the eviction removed the oldest entries, not everything above some age.
		if _, err := c.Query(context.Background(), nq.Expr, base); err != nil {
			t.Fatalf("replay Query 0: %v", err)
		}
		if got := tr.count(); got != fill+1 {
			t.Fatalf("replay of entry 0 left %d upstream calls, want %d — entry 0 was evicted", got, fill+1)
		}
	})

	t.Run("an upstream error reflects the upstream URL and 256 bytes of its body", func(t *testing.T) {
		errTr := &statusTransport{status: http.StatusInternalServerError, body: strings.Repeat("boom ", 2000)}
		c2, err := collector.New(collector.Config{
			BaseURL: "http://prometheus-operated.monitoring.svc.cluster.local:9090", Namespace: ns, Transport: errTr,
		})
		if err != nil {
			t.Fatalf("collector.New: %v", err)
		}
		_, err = c2.Query(context.Background(), nq.Expr, time.Unix(1700000000, 0).UTC())
		if err == nil {
			t.Fatal("want an error for a 500 upstream")
		}
		var ue *collector.UpstreamError
		if !errors.As(err, &ue) {
			t.Fatalf("error type %T, want *collector.UpstreamError", err)
		}
		if !strings.Contains(ue.Error(), "prometheus-operated.monitoring.svc.cluster.local:9090") {
			t.Fatalf("Error() = %q, want it to name the upstream URL (internal/collector/prometheus.go:398)", ue.Error())
		}
		if len(ue.Reason()) > 256+40 {
			t.Fatalf("Reason() = %d bytes, want ≤256 + prefix", len(ue.Reason()))
		}
		if !strings.HasPrefix(ue.Reason(), "prometheus answered 500") {
			t.Fatalf("Reason() = %q", ue.Reason())
		}
	})
}

// statusTransport answers every request with a fixed status and body.
type statusTransport struct {
	status int
	body   string
}

func (s *statusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: s.status,
		Status:     fmt.Sprintf("%d %s", s.status, http.StatusText(s.status)),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    req,
	}, nil
}

// vectorBody builds a valid Prometheus vector response with n samples (~130 bytes each).
func vectorBody(t *testing.T, n int) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(`{"status":"success","data":{"resultType":"vector","result":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"metric":{"__name__":"cmxweb_session_ready","namespace":"%s","pod":"cmux-dev-%05d"},"value":[1700000000.000,"1"]}`, ns, i)
	}
	b.WriteString(`]}}`)
	return b.String()
}

// ———————————————————————————————————————————————————————————————————— F-09 ————————————————————————————————————————————————————————————————————

// isMintedRequestID reports whether id is the shape withRequestID mints: "req_" + 8 hex chars.
func isMintedRequestID(id string) bool {
	if !strings.HasPrefix(id, "req_") || len(id) != 12 {
		return false
	}
	for _, c := range id[4:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// TestF09_RequestIDReflection proves what api.withRequestID (internal/api/middleware.go) enforces
// about X-Cmxweb-Request-Id (api.HeaderRequestID). At the audit the header was echoed verbatim —
// no length cap, no charset filter — so a caller could bounce megabyte-long values, or CR/LF where
// a server was lax, back out of the response header. WP27's fix flips the proof: a client id is
// honoured only when it is ≤64 bytes and httpguts.ValidHeaderFieldValue accepts it; anything else
// is replaced by a minted id. The access-log half inverts the other way — withAccessLog now emits
// request_id, which is what makes the correlation claim in observability §6.1 true.
func TestF09_RequestIDReflection(t *testing.T) {
	ts, _ := adminToken(t)
	r := mustRouter(t, auth.Config{Auth: "token", AuthMetrics: "none", Tokens: ts})

	t.Run("304-char value → a minted id replaces the echo", func(t *testing.T) {
		// The audit sent "req_" + 300 A's and got them back. Past maxRequestIDLen (64) the
		// value is discarded before it is set on the response, so what comes back is a fresh id.
		long := "req_" + strings.Repeat("A", 300)
		rec := do(r, http.MethodGet, "/healthz", map[string]string{api.HeaderRequestID: long}, "")
		got := rec.Header().Get(api.HeaderRequestID)
		if got == long {
			t.Fatalf("the %d-byte input was echoed verbatim — the cap never applied", len(got))
		}
		if !isMintedRequestID(got) {
			t.Fatalf("echoed %q, want a minted id (req_ + 8 hex chars)", got)
		}
	})

	t.Run("exactly 64 bytes is honoured verbatim", func(t *testing.T) {
		// The cap is ≤64, not <64: a UUID-shaped id at the boundary keeps its value.
		v := strings.Repeat("B", 64)
		rec := do(r, http.MethodGet, "/healthz", map[string]string{api.HeaderRequestID: v}, "")
		if got := rec.Header().Get(api.HeaderRequestID); got != v {
			t.Fatalf("a 64-byte id came back as %q, want it honoured verbatim", got)
		}
	})

	t.Run("generated id is 8 hex chars", func(t *testing.T) {
		rec := do(r, http.MethodGet, "/healthz", nil, "")
		id := rec.Header().Get(api.HeaderRequestID)
		if !isMintedRequestID(id) {
			t.Fatalf("generated id = %q, want req_ + 8 hex chars (4 random bytes)", id)
		}
	})

	t.Run("CRLF value is replaced, not folded (the middleware validates before the wire ever sees it)", func(t *testing.T) {
		// At the audit this value reached the header map verbatim and Go's serialisation path was
		// what stopped it: http.Header.Write folds CR/LF into spaces — reflection into a response
		// header, no splitting. With F-09's fix the value fails ValidHeaderFieldValue at the door
		// and is replaced before it is ever set, so the wire carries a minted id and the injected
		// text is gone rather than folded.
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.Header.Set(api.HeaderRequestID, "a\r\nX-Injected: yes")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		resp := rec.Result()
		if got := resp.Header.Get(api.HeaderRequestID); !isMintedRequestID(got) {
			t.Fatalf("header map value = %q, want a minted id — a CRLF value must not reach the map", got)
		}
		var buf bytes.Buffer
		if err := resp.Write(&buf); err != nil {
			t.Fatalf("serialise response: %v", err)
		}
		wire := buf.String()
		if strings.Count(wire, "X-Cmxweb-Request-Id:") != 1 {
			t.Fatalf("%d X-Cmxweb-Request-Id header lines on the wire, want exactly 1\n%s",
				strings.Count(wire, "X-Cmxweb-Request-Id:"), wire)
		}
		// The value on the wire is the minted id: no injected text, no CR/LF folded into it.
		after := strings.SplitN(wire, "X-Cmxweb-Request-Id:", 2)[1]
		value, _, _ := strings.Cut(strings.TrimPrefix(after, ":"), "\r\n")
		if got := strings.TrimSpace(value); !isMintedRequestID(got) {
			t.Fatalf("wire value = %q, want a minted id (no folded CRLF, no X-Injected text):\n%s", got, wire)
		}
	})

	// The access-log half, inverting the audit's documented-vs-actual gap: withAccessLog now
	// emits request_id. The router is built with a JSON handler into a buffer so the field is
	// asserted, not assumed — a log line, a response header, and a client-side requestId are the
	// same id.
	t.Run("access log carries request_id", func(t *testing.T) {
		var logBuf bytes.Buffer
		cfgLocalToken := auth.Config{Auth: "token", AuthMetrics: "none", Tokens: ts}
		a, err := auth.New(cfgLocalToken)
		if err != nil {
			t.Fatalf("auth.New: %v", err)
		}
		lr, err := api.NewRouter(api.Deps{
			Auth:   a,
			Kube:   testKube(t),
			Logger: slog.New(slog.NewJSONHandler(&logBuf, nil)),
			Store:  proofStore(t, cfgLocalToken),
		})
		if err != nil {
			t.Fatalf("api.NewRouter: %v", err)
		}
		rec := do(lr, http.MethodGet, "/healthz", map[string]string{api.HeaderRequestID: "req_deadbeef"}, "")
		if got := rec.Header().Get(api.HeaderRequestID); got != "req_deadbeef" {
			t.Fatalf("response header = %q", got)
		}
		var entry struct {
			RequestID string `json:"request_id"`
			Path      string `json:"path"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(logBuf.Bytes()), &entry); err != nil {
			t.Fatalf("decode the access-log line %q: %v", logBuf.String(), err)
		}
		if entry.Path != "/healthz" {
			t.Fatalf("log line path = %q, want /healthz", entry.Path)
		}
		if entry.RequestID != "req_deadbeef" {
			t.Fatalf("log line request_id = %q, want the request's id — the correlation claim of observability §6.1", entry.RequestID)
		}
	})
}

// ————————————————————————— checked and correctly handled —————————————————————————

// TestF07_AuthTableAndSessionKindChecks is the "I checked X and it is correctly handled" evidence:
// the route-table lookup for paths in neither list, the `/` row that must not swallow /api/v1/*,
// the {name}:verb collapse, and the credential-kind separation that fixed the shipped
// 200-then-401 bug in `both` mode.
func TestEvidence_AuthTableAndSessionKindChecks(t *testing.T) {
	tbl := auth.Default()
	cases := []struct {
		method, path string
		wantGroup    auth.Group
		wantRole     auth.Role
		wantOK       bool
	}{
		{"GET", "/healthz", auth.GroupOpen, "", true},
		{"GET", "/api/v1/healthz", auth.GroupOpen, "", true},
		{"GET", "/readyz", auth.GroupOpen, "", true},
		{"GET", "/api/v1/readyz", auth.GroupOpen, "", true},
		{"GET", "/login", auth.GroupOpen, "", true},
		{"GET", "/login/callback", auth.GroupOpen, "", true},
		{"POST", "/api/v1/login/local", auth.GroupOpen, "", true},
		{"GET", "/metrics", auth.GroupMetrics, "", true},
		{"GET", "/", auth.GroupApp, "", true},
		{"GET", "/assets/index.js", auth.GroupApp, "", true},
		{"GET", "/api/v1/version", auth.GroupApp, auth.RoleReadOnly, true},
		{"GET", "/api/v1/sessions", auth.GroupApp, auth.RoleReadOnly, true},
		{"GET", "/api/v1/sessions/cmux-dev", auth.GroupApp, auth.RoleReadOnly, true},
		{"POST", "/api/v1/sessions/cmux-dev/restart", auth.GroupApp, auth.RoleMember, true},
		{"POST", "/api/v1/sessions/cmux-dev/secrets/ssh:reveal", auth.GroupApp, auth.RoleAdmin, true},
		{"POST", "/api/v1/leases/l1:rotate", auth.GroupApp, auth.RoleAdmin, true},
		{"GET", "/api/v1/ws/exec", auth.GroupApp, auth.RoleMember, true},
		// Paths in neither list: a 404, never an open default.
		{"GET", "/api/v1/nope", "", "", false},
		{"GET", "/api/v1/sessions/", auth.GroupApp, auth.RoleReadOnly, true}, // matchPath trims the trailing slash, so this is the list row, as the mux also redirects it there
		{"GET", "/api/v1/sessions/cmux-dev/extra", "", "", false},
		{"POST", "/healthz", "", "", false}, // method-constrained rows do not match other verbs
		{"DELETE", "/api/v1/version", "", "", false},
		// "/secrets" used to be pinned here as not-found. It was the F-02 bypass the penetration
		// pass recorded and this row froze: a path under no claimed top-level segment resolves to
		// the `/` row as of WP41 item 5, gated as the shell is — Lookup's second pass. The row
		// now pins the fixed behaviour instead of the bug.
		{"GET", "/secrets", auth.GroupApp, "", true},
		{"GET", "/api/v1/config/history", auth.GroupApp, auth.RoleAdmin, true},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			route, ok := tbl.Lookup(tc.method, tc.path)
			if ok != tc.wantOK {
				t.Fatalf("Lookup(%s %s) ok = %v, want %v", tc.method, tc.path, ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if route.Group != tc.wantGroup {
				t.Fatalf("group = %q, want %q", route.Group, tc.wantGroup)
			}
			if route.Role != tc.wantRole {
				t.Fatalf("role = %q, want %q", route.Role, tc.wantRole)
			}
		})
	}

	t.Run("session kinds do not cross (the both-mode fix)", func(t *testing.T) {
		sessions := auth.NewSessionStore()
		rec := httptest.NewRecorder()
		oidcID, err := sessions.Issue(auth.Subject{ID: "o", Username: "o@x", Role: auth.RoleAdmin, Credential: auth.KindOIDC}, rec)
		if err != nil {
			t.Fatalf("Issue(oidc): %v", err)
		}
		localID, err := sessions.Issue(auth.Subject{ID: "l", Username: "l", Role: auth.RoleMember, Credential: auth.KindLocal}, rec)
		if err != nil {
			t.Fatalf("Issue(local): %v", err)
		}
		with := func(id string) *http.Request {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
			req.Header.Set("Cookie", auth.CookieName+"="+id)
			return req
		}
		if _, ok := sessions.Lookup(with(oidcID)); !ok {
			t.Error("Lookup(oidc session) = false, want true")
		}
		if _, ok := sessions.LookupLocal(with(oidcID)); ok {
			t.Error("LookupLocal(oidc session) = true, want false (the shipped bug this fixes)")
		}
		if _, ok := sessions.LookupLocal(with(localID)); !ok {
			t.Error("LookupLocal(local session) = false, want true")
		}
		if _, ok := sessions.Lookup(with(localID)); ok {
			t.Error("Lookup(local session) = true, want false")
		}
		if _, ok := sessions.Lookup(httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)); ok {
			t.Error("Lookup(no cookie) = true, want false")
		}
		if _, ok := sessions.Lookup(with("deadbeef")); ok {
			t.Error("Lookup(unknown id) = true, want false")
		}
	})

	t.Run("CSRF covers cookie writes and spares bearer reads", func(t *testing.T) {
		ts, raw := adminToken(t)
		r := mustRouter(t, auth.Config{Auth: "token", AuthMetrics: "none", Tokens: ts})
		// A bearer caller is exempt from the X-Cmxweb check (internal/auth/auth.go:461-469).
		rec := do(r, http.MethodPost, "/api/v1/leases/l1:rotate", map[string]string{"Authorization": "Bearer " + raw}, `{}`)
		if rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), "csrf") {
			t.Fatalf("bearer POST was csrf-challenged: %d %s", rec.Code, rec.Body.String())
		}
		// An unauthenticated POST to an app route is 401, not 403 — the 401/403 split of §2.6.
		if rec := do(r, http.MethodPost, "/api/v1/leases/l1:rotate", nil, `{}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous POST /api/v1/leases/{id}:rotate = %d, want 401", rec.Code)
		}
	})

	t.Run("SPA serving has no path traversal", func(t *testing.T) {
		ts, raw := adminToken(t)
		r := mustRouter(t, auth.Config{Auth: "token", AuthMetrics: "none", Tokens: ts})
		for _, p := range []string{"/assets/../../../etc/passwd", "/assets/%2e%2e/%2e%2e/go.mod", "/assets/index.js"} {
			rec := do(r, http.MethodGet, p, map[string]string{"Authorization": "Bearer " + raw}, "")
			if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "root:") {
				t.Fatalf("%s served a Go source file (body starts %q)", p, rec.Body.String()[:32])
			}
		}
	})
}
