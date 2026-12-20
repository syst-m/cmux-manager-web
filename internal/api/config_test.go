package api

// config_test.go — WP28's coverage of the two §7.3 writes and the validation layer under them.
//
// The reads (config/env, config/files, config/history, a missing diff) stay covered by
// TestConfigSurface in stubs_test.go; what that test could not cover was the write half, because both
// routes were 501. The four things every §7.3 write promises — validate, honour If-Match, patch,
// record a revision — are asserted here as one sequence per route, so a handler that patched without
// recording (the failure mode config.go's comment names) fails a test rather than shipping a silently
// incomplete history.
//
// The helpers at the bottom (doBodyIfMatch, errorCode, issueList, auditEvents, auditCount, asString)
// are shared with sessions_test.go and users_test.go: every write route in the package answers through
// the same §1.3 envelope and the same audit sink, so one set of readers serves all three files.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// configFixture is the two ConfigMaps §7.1 names over a fresh memory store, returning the router, its
// admin token, and the store itself so a test can read the history and audit rows a write produced
// instead of trusting the response body alone. A nil data map leaves that ConfigMap out of the
// clientset, which is how the "ConfigMap missing" branches are reached.
func configFixture(t *testing.T, envData, filesData map[string]string) (*Router, string, *store.Memory) {
	t.Helper()
	// The resourceVersions are declared rather than discovered: client-go's fake tracker only assigns one
	// through a typed Create call, and objects handed to NewSimpleClientset keep whatever they carry — so
	// without these the projection's resourceVersion is empty and the PUT's answer cannot name a revision.
	var objs []runtime.Object
	if envData != nil {
		objs = append(objs, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: configMapEnv, Namespace: kube.DefaultNamespace, ResourceVersion: "101"},
			Data:       envData,
		})
	}
	if filesData != nil {
		objs = append(objs, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: configMapFiles, Namespace: kube.DefaultNamespace, ResourceVersion: "102"},
			Data:       filesData,
		})
	}
	st := store.NewMemory()
	router, token := buildFixture(t, st, objs...)
	return router, token, st
}

// TestConfigEnvKeyWrite is the §7.3 four-step contract in one request sequence: the GET's ETag is the
// PUT's precondition, a stale precondition 409s without patching, the accepted write answers
// dto.ConfigWriteResult with the key and the ConfigMap's resourceVersion, and the same write leaves one
// history revision and one audit row carrying the same before/after pair.
func TestConfigEnvKeyWrite(t *testing.T) {
	router, token, st := configFixture(t, map[string]string{"TZ": "UTC", "ADMIN_USERNAME": "tester"}, nil)

	get := doRequest(router, http.MethodGet, "/api/v1/config/env", token)
	if get.Code != http.StatusOK {
		t.Fatalf("GET config/env = %d, want 200: %s", get.Code, truncate(get.Body.String()))
	}
	var env dto.ConfigEnvResponse
	if err := json.Unmarshal(get.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode config/env: %v", err)
	}
	etag := get.Header().Get("ETag")
	if etag == "" {
		t.Fatal("GET config/env carried no ETag; §1.5 makes every read conditional")
	}
	// The header is exactly weakETag of the body that shipped (response.go's writeDTO), and the PUT
	// re-derives the same validator from the ConfigMap rather than trusting the client to hand it back.
	if want := weakETag(get.Body.Bytes()); want != etag {
		t.Errorf("ETag %s is not weakETag of the body it shipped on (want %s)", etag, want)
	}
	if want, err := etagForBody(env); err != nil || want != etag {
		t.Errorf("etagForBody(the projected value) = %q (err %v), want the shipped %s — the PUT's precondition "+
			"is checked against a re-derived validator, so it has to agree with the read byte for byte", etag, want, err)
	}
	if env.ResourceVersion == "" {
		t.Error("the read body carries no resourceVersion, so §7.1's answer is incomplete")
	}

	// A stale validator: 409 conflict (§1.3), and nothing written.
	stale := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/env/TZ", token,
		`{"value":"Europe/Berlin","message":"wp28"}`, `W/"deadbeefdeadbeef"`)
	if stale.Code != http.StatusConflict {
		t.Fatalf("PUT config/env/TZ with a stale If-Match = %d, want 409: %s", stale.Code, truncate(stale.Body.String()))
	}
	if code := errorCode(t, stale); code != "conflict" {
		t.Errorf("stale-precondition code = %q, want conflict", code)
	}
	if n := auditCount(t, st, "config.env.TZ"); n != 0 {
		t.Errorf("a rejected write audited %d rows, want 0 — the 409 must not record an execution", n)
	}

	// The accepted write, with the validator the GET handed out.
	put := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/env/TZ", token,
		`{"value":"Europe/Berlin","message":"wp28"}`, etag)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT config/env/TZ = %d, want 200: %s", put.Code, truncate(put.Body.String()))
	}
	var res dto.ConfigWriteResult
	if err := json.Unmarshal(put.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode the write result: %v", err)
	}
	if derefString(res.Key) != "TZ" {
		t.Errorf("result.key = %q, want TZ", derefString(res.Key))
	}
	if derefString(res.ResourceVersion) == "" {
		t.Error("result.resourceVersion is empty; §7.3's answer names the new revision")
	}
	// An env write has no per-file restart semantics, so both flags stay nil rather than answering false.
	if res.RestartRequired != nil || res.PersistsAcrossReplacement != nil {
		t.Errorf("result flags = {%v %v}, want both absent on an env write (§7.3 gives them only to file writes)",
			res.RestartRequired, res.PersistsAcrossReplacement)
	}
	// The response's own ETag must be the new body's validator, not the one the request sent.
	if put.Header().Get("ETag") == etag {
		t.Error("the write response echoed the pre-write ETag; the new body needs a new validator")
	}

	// The history half of the same write.
	hist := doRequest(router, http.MethodGet, "/api/v1/config/history?target=ade-agent-env", token)
	if hist.Code != http.StatusOK {
		t.Fatalf("GET config/history = %d, want 200: %s", hist.Code, truncate(hist.Body.String()))
	}
	var history dto.ConfigHistoryResponse
	if err := json.Unmarshal(hist.Body.Bytes(), &history); err != nil {
		t.Fatalf("decode config/history: %v", err)
	}
	if history.TotalCount != 1 || len(history.Revisions) != 1 {
		t.Fatalf("history = %+v, want exactly one revision for one write", history)
	}
	rev := history.Revisions[0]
	if rev.Target != configMapEnv || rev.Message != "wp28" {
		t.Errorf("revision = {target %q message %q}, want {%s, wp28}", rev.Target, rev.Message, configMapEnv)
	}
	if rev.Actor.ID != "tester" || rev.Actor.Username != "tester" {
		t.Errorf("revision actor = %+v, want the token's owner (tester)", rev.Actor)
	}
	if rev.At == "" {
		t.Errorf("revision %s carries no timestamp, so the history list cannot be ordered", rev.RevID)
	}

	// The diff endpoint reads the same revision back — the list carries the revision's identity, the diff
	// carries its per-field changes, and both come from the one record the write appended.
	diff := doRequest(router, http.MethodGet, "/api/v1/config/history/"+rev.RevID+"/diff", token)
	if diff.Code != http.StatusOK {
		t.Fatalf("GET config/history/%s/diff = %d, want 200: %s", rev.RevID, diff.Code, truncate(diff.Body.String()))
	}
	var diffBody dto.ConfigDiffResponse
	if err := json.Unmarshal(diff.Body.Bytes(), &diffBody); err != nil {
		t.Fatalf("decode the diff: %v", err)
	}
	if diffBody.RevID != rev.RevID || diffBody.Target != configMapEnv {
		t.Errorf("diff = {revId %q target %q}, want {%s %s}", diffBody.RevID, diffBody.Target, rev.RevID, configMapEnv)
	}
	if len(diffBody.Changes) != 1 || diffBody.Changes[0].Path != "TZ" ||
		diffBody.Changes[0].Before != "UTC" || diffBody.Changes[0].After != "Europe/Berlin" {
		t.Errorf("diff changes = %+v, want [{TZ UTC Europe/Berlin}]", diffBody.Changes)
	}

	// And the audit row, whose action is the one audit.go derives from the path.
	audits := auditEvents(t, st, "config.env.TZ")
	if len(audits) != 1 {
		t.Fatalf("audit rows for config.env.TZ = %d, want 1", len(audits))
	}
	if audits[0].Actor != "tester" || audits[0].ActorMode == "" {
		t.Errorf("audit row = {actor %q mode %q}, want tester and a mode", audits[0].Actor, audits[0].ActorMode)
	}
	if asString(audits[0].Before, "TZ") != "UTC" || asString(audits[0].After, "TZ") != "Europe/Berlin" {
		t.Errorf("audit before/after = %v / %v, want UTC / Europe/Berlin", audits[0].Before, audits[0].After)
	}
	if audits[0].RequestID == "" {
		t.Error("audit row carries no requestId (§1.3 pairs an action with the request that performed it)")
	}
}

// TestConfigEnvKeyWriteValidation covers the validate-first step: every rejection answers 422 (or 400
// for a body that is not JSON at all) and none of them patches, so a bad request cannot leave a
// revision behind.
func TestConfigEnvKeyWriteValidation(t *testing.T) {
	cases := []struct {
		path, body, why, issue string
		status                 int
	}{
		{"/api/v1/config/env/TZ", `{}`, "openapi's required: [value]", "value: required (§7.3)", http.StatusUnprocessableEntity},
		{"/api/v1/config/env/tz-bad", `{"value":"x"}`, "a key that is not an env var name", `key "tz-bad" is not a valid environment variable name`, http.StatusUnprocessableEntity},
		{"/api/v1/config/env/TZ", `not json`, "a body that is not JSON", "", http.StatusBadRequest},
	}
	router, token, st := configFixture(t, map[string]string{"TZ": "UTC"}, nil)
	for _, tc := range cases {
		rec := doBody(router, http.MethodPut, tc.path, token, tc.body)
		if rec.Code != tc.status {
			t.Errorf("PUT %s (%s) = %d, want %d: %s", tc.path, tc.why, rec.Code, tc.status, truncate(rec.Body.String()))
			continue
		}
		if tc.issue == "" {
			continue
		}
		if got := issueList(t, rec); !containsString(got, tc.issue) {
			t.Errorf("PUT %s (%s) details.issues = %v, want it to contain %q", tc.path, tc.why, got, tc.issue)
		}
	}
	// An empty key segment is a 404, not the handler's 422: {key} matches one non-empty segment, so
	// /api/v1/config/env/ names no route at all and the mux answers before handleConfigEnvKey runs. The
	// empty-key branch itself is pinned on the validator directly (TestValidateConfigEnvKey), which is the
	// only place it is reachable from now that the route requires the segment to exist.
	if rec := doBody(router, http.MethodPut, "/api/v1/config/env/", token, `{"value":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("PUT config/env/ (empty key) = %d, want 404 (no route): %s", rec.Code, truncate(rec.Body.String()))
	}
	if n := auditCount(t, st, "config.env.TZ"); n != 0 {
		t.Errorf("the rejected writes audited %d rows, want 0", n)
	}

	// The ConfigMap itself missing: 404 on the configmap, not a 500 about a nil cache entry. Its own
	// fixture (no ConfigMaps at all) mints its own token, which is what the app group's gate needs.
	bareRouter, bareToken := buildFixture(t, store.NewMemory())
	rec := doBody(bareRouter, http.MethodPut, "/api/v1/config/env/TZ", bareToken, `{"value":"x"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT config/env/TZ with no ConfigMap = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
	if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("code = %q, want not_found", code)
	}
}

// TestConfigEnvKeyWriteDryRun is §1.7's arm: the plan is the answer, no write happens, and the plan is
// audited as a dry-run rather than as an execution.
func TestConfigEnvKeyWriteDryRun(t *testing.T) {
	router, token, st := configFixture(t, map[string]string{"TZ": "UTC"}, nil)
	get := doRequest(router, http.MethodGet, "/api/v1/config/env", token)
	etag := get.Header().Get("ETag")

	rec := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/env/TZ?dryRun=true", token,
		`{"value":"Europe/Berlin","message":"wp28"}`, etag)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT config/env/TZ?dryRun=true = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if rec.Header().Get("X-DryRun") != "true" {
		t.Errorf("X-DryRun = %q, want true", rec.Header().Get("X-DryRun"))
	}
	if rec.Header().Get("ETag") != "" {
		t.Errorf("a dry-run shipped an ETag (%s); §1.7 mints a validator only for work actually done",
			rec.Header().Get("ETag"))
	}
	var plan dto.DryRunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the dry-run body: %v", err)
	}
	if !plan.DryRun || plan.Action != "config.env.TZ" {
		t.Errorf("plan = {dryRun %v action %q}, want {true config.env.TZ}", plan.DryRun, plan.Action)
	}
	if asString(plan.Before, "TZ") != "UTC" || asString(plan.After, "TZ") != "Europe/Berlin" {
		t.Errorf("plan before/after = %v / %v, want UTC / Europe/Berlin", plan.Before, plan.After)
	}
	if len(plan.SideEffects) == 0 || plan.Reversibility == "" {
		t.Errorf("plan = %+v, want side effects and a reversibility note", plan)
	}
	// A dry-run is not an execution: no history revision, and the audit row exists with dryRun set.
	audits := auditEvents(t, st, "config.env.TZ")
	if len(audits) != 1 {
		t.Fatalf("audit rows = %d, want 1 (the dry-run itself)", len(audits))
	}
	if !audits[0].DryRun {
		t.Error("the dry-run's audit row has dryRun unset, so router.go's generic row would read as an execution")
	}
	hist := doRequest(router, http.MethodGet, "/api/v1/config/history", token)
	var history dto.ConfigHistoryResponse
	_ = json.Unmarshal(hist.Body.Bytes(), &history)
	if history.TotalCount != 0 {
		t.Errorf("history after a dry-run = %+v, want empty", history)
	}
}

// TestConfigFileWrite is §7.3's per-file semantics, the reason the route exists separately from the env
// write: mcp.json is a read-only subPath mount (restartRequired, and it persists), the two init-copy
// files are writable in the pod (no restart, and the content resets at pod replacement), and a file the
// mount table does not name answers neither flag rather than inventing an answer.
func TestConfigFileWrite(t *testing.T) {
	cases := []struct {
		file              string
		content           string
		restart, persists bool
		known             bool
	}{
		{"mcp.json", `{"mcpServers":{}}`, true, true, true},
		{"codex-config.toml", "model = \"gpt\"\n", false, false, true},
		{"claude-settings.json", `{"env":{}}`, false, false, true},
		{"brand-new.conf", "anything at all", false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			router, token, st := configFixture(t, nil, map[string]string{tc.file: "old"})
			get := doRequest(router, http.MethodGet, "/api/v1/config/files", token)
			if get.Code != http.StatusOK {
				t.Fatalf("GET config/files = %d, want 200: %s", get.Code, truncate(get.Body.String()))
			}
			etag := get.Header().Get("ETag")

			body, err := json.Marshal(configFileWriteRequest{
				Content: strPtr(base64.StdEncoding.EncodeToString([]byte(tc.content))),
				Message: "wp28",
			})
			if err != nil {
				t.Fatalf("marshal the request: %v", err)
			}
			rec := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/files/"+tc.file, token, string(body), etag)
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT config/files/%s = %d, want 200: %s", tc.file, rec.Code, truncate(rec.Body.String()))
			}
			var res dto.ConfigWriteResult
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("decode the write result: %v", err)
			}
			if derefString(res.File) != tc.file {
				t.Errorf("result.file = %q, want %q", derefString(res.File), tc.file)
			}
			if res.RestartRequired == nil || *res.RestartRequired != tc.restart {
				t.Errorf("restartRequired = %v, want %v (§7.3 derives it from the mount mechanism)",
					res.RestartRequired, tc.restart)
			}
			if res.PersistsAcrossReplacement == nil || *res.PersistsAcrossReplacement != tc.persists {
				t.Errorf("persistsAcrossReplacement = %v, want %v", res.PersistsAcrossReplacement, tc.persists)
			}
			// The history entry carries fingerprints, not the blob (§12.3's rule for a recorded value).
			audits := auditEvents(t, st, "config.files."+tc.file)
			if len(audits) != 1 {
				t.Fatalf("audit rows for config.files.%s = %d, want 1", tc.file, len(audits))
			}
			if got := asString(audits[0].After, tc.file); got != fingerprintBody(tc.content) {
				t.Errorf("audit after[%s] = %q, want the fingerprint %q", tc.file, got, fingerprintBody(tc.content))
			}
			if got := asString(audits[0].Before, tc.file); got != fingerprintBody("old") {
				t.Errorf("audit before[%s] = %q, want the fingerprint %q", tc.file, got, fingerprintBody("old"))
			}
		})
	}
}

// TestConfigFileWriteValidation is the content half of §7.3's validation, plus the If-Match and dry-run
// arms on this route.
func TestConfigFileWriteValidation(t *testing.T) {
	cases := []struct {
		file, body, why string
		status          int
	}{
		{"mcp.json", `{}`, "openapi's required: [content]", http.StatusUnprocessableEntity},
		{"mcp.json", `{"content":"!!!not base64!!!"}`, "content that is not Base64", http.StatusUnprocessableEntity},
		{"mcp.json", `{"content":"eyJhIjoxLH0="}`, "JSON with a trailing comma", http.StatusUnprocessableEntity},
		{"mcp.json", `not json`, "a body that is not JSON", http.StatusBadRequest},
		{"notes.txt", `{"content":"aGVsbG8="}`, "a file with no parse rule is valid by absence", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.file+" "+tc.why, func(t *testing.T) {
			router, token, _ := configFixture(t, nil, map[string]string{tc.file: "old"})
			rec := doBody(router, http.MethodPut, "/api/v1/config/files/"+tc.file, token, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("PUT config/files/%s (%s) = %d, want %d: %s",
					tc.file, tc.why, rec.Code, tc.status, truncate(rec.Body.String()))
			}
			switch tc.status {
			case http.StatusBadRequest:
				if code := errorCode(t, rec); code != "invalid_request" {
					t.Errorf("code = %q, want invalid_request", code)
				}
			case http.StatusUnprocessableEntity:
				// §1.3: a 422 names the field, so an empty details.issues is an answer without a reason.
				if got := issueList(t, rec); len(got) == 0 {
					t.Errorf("details.issues = %v, want a per-field issue (§1.3)", got)
				}
			}
		})
	}

	// A stale If-Match on a file write: 409, and the body's content is not stored.
	router, token, st := configFixture(t, nil, map[string]string{"mcp.json": "old"})
	rec := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/files/mcp.json", token,
		`{"content":"eyJhIjoxfQ==","message":"wp28"}`, `W/"0000000000000000"`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale If-Match on a file write = %d, want 409: %s", rec.Code, truncate(rec.Body.String()))
	}
	if n := auditCount(t, st, "config.files.mcp.json"); n != 0 {
		t.Errorf("a 409 file write audited %d rows, want 0", n)
	}

	// And the dry-run arm, which answers the plan with the file's fingerprints in before/after.
	get := doRequest(router, http.MethodGet, "/api/v1/config/files", token)
	planRec := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/files/mcp.json?dryRun=true", token,
		`{"content":"eyJhIjoxfQ==","message":"wp28"}`, get.Header().Get("ETag"))
	var plan dto.DryRunResponse
	if err := json.Unmarshal(planRec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode the file dry-run: %v", err)
	}
	if plan.Action != "config.files.mcp.json" {
		t.Errorf("plan.action = %q, want config.files.mcp.json", plan.Action)
	}
	if asString(plan.Before, "mcp.json") != fingerprintBody("old") {
		t.Errorf("plan.before[mcp.json] = %q, want %q", asString(plan.Before, "mcp.json"), fingerprintBody("old"))
	}
	if asString(plan.After, "mcp.json") != fingerprintBody(`{"a":1}`) {
		t.Errorf("plan.after[mcp.json] = %q, want %q", asString(plan.After, "mcp.json"), fingerprintBody(`{"a":1}`))
	}
	// mcp.json needs a restart, so the plan must say so — the dialog renders this, not the response flags.
	joined := fmt.Sprint(planLines(plan))
	if !strings.Contains(joined, "pod restart required") {
		t.Errorf("plan lines = %s, want the restart side effect for a subPath-readonly file", joined)
	}
}

// TestValidateConfigContent pins the validation layer directly, so a wording change in one validator
// fails a named case rather than a route test whose body happens to exercise it.
func TestValidateConfigContent(t *testing.T) {
	cases := []struct {
		desc    string
		file    string // the ConfigMap data key, which is what selects the parse rule
		content string
		want    string // "" means valid; otherwise a prefix one issue must start with
	}{
		{"a valid mcp.json", "mcp.json", `{"mcpServers":{}}`, ""},
		{"valid claude settings", "claude-settings.json", `{"env":{"A":"b"}}`, ""},
		{"a json trailing comma names line 3", "a.json", "{\n  \"a\": 1,\n}", "line 3:"},
		{"a json error on line 1", "a.json", `{"a":1,,}`, "line 1:"},
		{"a valid toml", "codex-config.toml", "# comment\nmodel = \"gpt\"\n\n[features]\nx = true\n", ""},
		{"a duplicated table", "x.toml", "[a]\n[a]\n", "line 2: table [a] declared twice"},
		{"an unclosed table header", "x.toml", "[a\n", "line 1: table header has no closing bracket"},
		{"an empty table header", "x.toml", "[]\n", "line 1: empty table header"},
		{"unbalanced quotes", "x.toml", "a = \"1\n", "line 1: unbalanced quotes"},
		{"a binding with an empty key", "x.toml", "= 1\n", "line 1: binding with an empty key"},
		{"a prose line", "x.toml", "hello world\n", "line 1: not a table header or a key = value binding"},
		{"crlf line endings", "x.toml", "a = \"1\"\r\n[b]\r\n", ""},
		{"a comment holding a stray quote", "x.toml", "a = \"1\" # note with \" inside\n", ""},
		{"an extension with no rule", "notes.txt", "this is not a parseable anything", ""},
	}
	for _, tc := range cases {
		got := validateConfigContent(tc.file, tc.content)
		if tc.want == "" {
			if len(got) != 0 {
				t.Errorf("validateConfigContent(%s, %q) = %v, want valid (%s)", tc.file, tc.content, got, tc.desc)
			}
			continue
		}
		found := false
		for _, issue := range got {
			if strings.HasPrefix(issue, tc.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("validateConfigContent(%s, %q) = %v, want an issue starting with %q (%s)",
				tc.file, tc.content, got, tc.want, tc.desc)
		}
	}
	// writeValidationFailed's own empty-issues guard: a caller with nothing to say still answers §1.3's shape.
	rec := httptest.NewRecorder()
	writeValidationFailed(rec, httptest.NewRequest(http.MethodGet, "/api/v1/version", nil), nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("writeValidationFailed with no issues = %d, want 422", rec.Code)
	}
	if got := issueList(t, rec); len(got) != 1 || !strings.Contains(got[0], "no detail") {
		t.Errorf("details.issues = %v, want the placeholder issue", got)
	}
}

// TestValidateConfigEnvKey pins the key grammar: the intersection of a ConfigMap data key and a shell
// env var name.
func TestValidateConfigEnvKey(t *testing.T) {
	valid := []string{"TZ", "ADMIN_USERNAME", "ANTHROPIC_API_KEY", "_PRIVATE", "a1", "Z9_"}
	invalid := []string{"", "tz-bad", "9LIVES", "with space", "a.b", "TZ=1", "TZ "}
	for _, k := range valid {
		if err := validateConfigEnvKey(k); err != nil {
			t.Errorf("validateConfigEnvKey(%q) = %v, want valid", k, err)
		}
	}
	for _, k := range invalid {
		if err := validateConfigEnvKey(k); err == nil {
			t.Errorf("validateConfigEnvKey(%q) = nil, want an error", k)
		}
	}
}

// TestConfigWriteWithNilStore is the degradation Deps.Store's nilability implies: the write still
// happens (the ConfigMap is patched and the response is a 200) and the history simply does not exist,
// which is what handleConfigHistory's notImplemented branch already says about a router with no store.
func TestConfigWriteWithNilStore(t *testing.T) {
	router, token := buildFixture(t, nil, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: configMapEnv, Namespace: kube.DefaultNamespace, ResourceVersion: "101"},
		Data:       map[string]string{"TZ": "UTC"},
	})
	get := doRequest(router, http.MethodGet, "/api/v1/config/env", token)
	rec := doBodyIfMatch(router, http.MethodPut, "/api/v1/config/env/TZ", token,
		`{"value":"UTC","message":"wp28"}`, get.Header().Get("ETag"))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT config/env/TZ with a nil Store = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	if hist := doRequest(router, http.MethodGet, "/api/v1/config/history", token); hist.Code != http.StatusNotImplemented {
		t.Errorf("GET config/history with a nil Store = %d, want 501", hist.Code)
	}
	if d := doRequest(router, http.MethodGet, "/api/v1/config/history/rev_x/diff", token); d.Code != http.StatusNotImplemented {
		t.Errorf("GET config/history/rev_x/diff with a nil Store = %d, want 501", d.Code)
	}
}

// TestConfigReadsOnEmptyRouter covers the two read routes' 404 arms, which TestConfigSurface reaches
// only through fixtures that always carry both ConfigMaps.
func TestConfigReadsOnEmptyRouter(t *testing.T) {
	router, token := buildFixture(t, store.NewMemory())
	for _, path := range []string{"/api/v1/config/env", "/api/v1/config/files"} {
		rec := doRequest(router, http.MethodGet, path, token)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s with no ConfigMaps = %d, want 404: %s", path, rec.Code, truncate(rec.Body.String()))
		}
		if code := errorCode(t, rec); code != "not_found" {
			t.Errorf("GET %s code = %q, want not_found", path, code)
		}
	}
}

// TestConfigFileMountTable pins the §7.1/§7.2 mapping the file write's two flags are built from, and
// isConfigFileKey's rule that the ConfigMap — not the filename — decides env from file.
func TestConfigFileMountTable(t *testing.T) {
	want := map[string]dto.ConfigFileMount{
		"codex-config.toml":    {Path: "~/.codex/config.toml", Mechanism: "init-copy", WritableInPod: true},
		"claude-settings.json": {Path: "~/.claude/settings.json", Mechanism: "init-copy", WritableInPod: true},
		"mcp.json":             {Path: "~/.mcp.json", Mechanism: "subPath-readonly", PersistsAcrossReplacement: true},
	}
	for name, mount := range want {
		if got := configFileMounts[name]; got != mount {
			t.Errorf("configFileMounts[%s] = %+v, want %+v", name, got, mount)
		}
	}
	if len(configFileMounts) != len(want) {
		t.Errorf("configFileMounts has %d entries, want %d (§7.1 names exactly these three files)",
			len(configFileMounts), len(want))
	}
	// The rule is the table, not the filename: any key in ade-agent-files is a file, a key the table names
	// is a file even in ade-agent-env (the older inlined shape), and a key the table does not name is an
	// env value there — including one whose name ends in .json.
	if !isConfigFileKey(configMapEnv, "mcp.json") {
		t.Error("isConfigFileKey(ade-agent-env, mcp.json) = false, want true — the table names it, so the older " +
			"inlined shape still surfaces it as a file")
	}
	if isConfigFileKey(configMapEnv, "settings.json") {
		t.Error("isConfigFileKey(ade-agent-env, settings.json) = true, want false — a .json name the table does " +
			"not name is still an env value in the env ConfigMap")
	}
	if !isConfigFileKey(configMapFiles, "anything-at-all") {
		t.Error("isConfigFileKey(ade-agent-files, anything) = false, want true — that ConfigMap is the file source")
	}
}

// ——— shared test helpers for the write routes (also used by sessions_test.go and users_test.go) ———

// doBodyIfMatch runs one authenticated write with a JSON body and an If-Match header.
func doBodyIfMatch(router *Router, method, path, token, body, ifMatch string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	router.ServeHTTP(rec, req)
	return rec
}

// errorCode reads the §1.3 envelope's code out of a recorder. A non-envelope body fails the test rather
// than returning "", so a handler that answered 200-with-HTML cannot pass a code assertion by accident.
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the §1.3 envelope from %d %s: %v", rec.Code, truncate(rec.Body.String()), err)
	}
	return body.Error.Code
}

// issueList reads details.issues from a 422 envelope.
func issueList(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var body struct {
		Error struct {
			Details struct {
				Issues []string `json:"issues"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the 422 envelope: %v (body %s)", err, truncate(rec.Body.String()))
	}
	return body.Error.Details.Issues
}

// auditEvents lists every stored audit row for one action.
func auditEvents(t *testing.T, st *store.Memory, action string) []logx.AuditEvent {
	t.Helper()
	events, _, err := st.Audit().List(context.Background(), store.AuditQuery{Action: action, Limit: 50})
	if err != nil {
		t.Fatalf("store.Audit().List(%s): %v", action, err)
	}
	return events
}

// auditCount is the cheap form: how many rows one action produced.
func auditCount(t *testing.T, st *store.Memory, action string) int {
	t.Helper()
	return len(auditEvents(t, st, action))
}

// asString reads one string out of an audit event's map[string]any before/after side.
func asString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}
