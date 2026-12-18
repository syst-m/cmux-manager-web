package logx

// logx_test.go — WP11's internal/logx tests. Two halves of the package's contract, per
// deployment.md §6.3 and observability.md §6.1–6.2: the level/format config surface
// (ParseLevel, NewWriter) and the audit-event writer (Audit, NewAuditID, AuditEvent).
//
// The redaction side is the strictest one WP11 was briefed on: api.md §12.3's rule is that a
// secret in a config-diff record is never the raw value — the record carries the secret's
// *name* and its `sha256:` fingerprint. So the tests here pin the shape a fingerprint must keep
// when it travels through the writer: the key survives, the value keeps its `sha256:` form
// rather than being masked to asterisks or dropped, and the fingerprint arrives in the line
// byte-for-byte. A writer that stringifies maps through %#v or that collapses nil maps loses
// exactly that shape, and the reader of the audit line can no longer tell the diff apart.

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// captureStdout redirects os.Stdout into a buffer while f runs, and returns what f wrote.
// Default() writes to os.Stdout, so this is the only way to capture the pre-config wiring
// paths without swapping anything the package owns.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	saved := os.Stdout
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	f()
	os.Stdout = saved
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out
}

// ——— levels and formats ———

// TestParseLevel is the config-string → slog.Level map. The table includes the two cases the
// doc's grammar invites: "warning" as the long alias of "warn" (deployment.md §6.3's enum), and
// whatever a human typed in — case and padding both tolerated, and anything unknown falling back
// to info rather than silencing the logger.
func TestParseLevel(t *testing.T) {
	cases := []struct {
		in   string
		want slog.Level
	}{
		{"", slog.LevelInfo},
		{"debug", slog.LevelDebug},
		{"DEBUG", slog.LevelDebug},
		{"  debug\t", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"Info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{" warn ", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"WARNING", slog.LevelWarn},
		{"error", slog.LevelError},
		{"Error", slog.LevelError},
		{"  error\n", slog.LevelError},
		{"trace", slog.LevelInfo}, // unknown → info, not disabled
		{"critical", slog.LevelInfo},
		{"-4", slog.LevelInfo}, // a raw slog number is not the config form
	}
	for _, tc := range cases {
		if got := ParseLevel(tc.in); got != tc.want {
			t.Errorf("ParseLevel(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// capture is NewWriter against a buffer; every format test reads the bytes back.
func capture(cfg Config) *slog.Logger {
	buf := &bytes.Buffer{}
	return NewWriter(cfg, buf)
}

func TestNewWriterFormats(t *testing.T) {
	cases := []struct {
		format string
		json   bool
	}{
		{"", true}, // empty means the manifest value
		{"json", true},
		{"JSON", true},
		{"text", false},
		{"TEXT", false},
		{" yaml ", true}, // anything unrecognised stays json — the pipeline can parse it
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		l := NewWriter(Config{Format: tc.format}, &buf)
		Named(l, LoggerAPI).Info("hello", slog.String("actor", "alice"))
		line := buf.String()
		if tc.json {
			var rec map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &rec); err != nil {
				t.Fatalf("format %q: line is not JSON (%v):\n%s", tc.format, err, line)
			}
			for _, key := range []string{"time", "level", "msg", "logger", "actor"} {
				if _, ok := rec[key]; !ok {
					t.Errorf("format %q: JSON line lacks the §6.1 field %q: %s", tc.format, key, line)
				}
			}
			if rec["logger"] != LoggerAPI || rec["msg"] != "hello" {
				t.Errorf("format %q: lost the named fields: %s", tc.format, line)
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			t.Errorf("format %q produced JSON, want text:\n%s", tc.format, line)
		}
		if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "logger="+LoggerAPI) ||
			!strings.Contains(line, "actor=alice") {
			t.Errorf("format %q text line lost its fields:\n%s", tc.format, line)
		}
	}
}

// TestNewWriterLevelGate: the level does its job — a warn-level logger drops the info line and
// keeps the warning.
func TestNewWriterLevelGate(t *testing.T) {
	var buf bytes.Buffer
	l := NewWriter(Config{Level: "warn", Format: "json"}, &buf)
	l.Info("dropped")
	l.Warn("kept")
	var lines []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("audit-less JSON line: %v (%q)", err, line)
		}
		lines = append(lines, rec)
	}
	if len(lines) != 1 {
		t.Fatalf("warn-level logger emitted %d lines, want 1:\n%s", len(lines), buf.String())
	}
	if lines[0]["msg"] != "kept" || lines[0]["level"] != "WARN" {
		t.Errorf("kept line = %v, want msg=kept level=WARN", lines[0])
	}
}

// ——— the named/request seams ———

func TestNamedAndForRequest(t *testing.T) {
	var buf bytes.Buffer
	base := NewWriter(Config{Format: "json"}, &buf)

	Named(Named(base, LoggerLease), LoggerLease).Info("double name keeps the last")
	// Named over an already-named logger overwrites the logger field, it does not append:
	// observability.md §6.1 wants one partition per line.
	var last map[string]any
	if err := json.Unmarshal(bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))[0], &last); err != nil {
		t.Fatalf("line: %v", err)
	}
	if last["logger"] != LoggerLease {
		t.Errorf("logger = %v, want lease", last["logger"])
	}

	// Named(nil, ...) is the pre-config startup path — it must fall back to Default
	// rather than panic on the nil receiver.
	bootstrap := captureStdout(t, func() { Named(nil, LoggerProm).Info("bootstrap") })
	if !strings.Contains(bootstrap, "bootstrap") || !strings.Contains(bootstrap, LoggerProm) {
		t.Errorf("Named(nil, prometheus) wrote an unexpected line:\n%s", bootstrap)
	}

	buf.Reset()
	req := ForRequest(NewWriter(Config{Format: "json"}, &buf), "req-42", "alice")
	Named(req, LoggerAPI).Info("in request")
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("line: %v", err)
	}
	if rec["request_id"] != "req-42" || rec["actor"] != "alice" || rec["logger"] != LoggerAPI {
		t.Errorf("ForRequest/Named fields lost: %v", rec)
	}
}

// ——— the audit writer ———

var auditIDRe = regexp.MustCompile(`^audit_[0-9a-f]{8}$`)

// TestAuditMintsIdentityAndTimestamp: a handler that hands Audit an event with neither an id nor
// an At must still get a record — the sink mints both, and the stamp is RFC3339 UTC.
func TestAuditMintsIdentityAndTimestamp(t *testing.T) {
	var buf bytes.Buffer
	Audit(NewWriter(Config{}, &buf), AuditEvent{Event: "session.restart", Actor: "alice", Action: "restart"})

	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("audit line: %v\n%s", err, buf.String())
	}
	id, _ := rec["id"].(string)
	if !auditIDRe.MatchString(id) {
		t.Errorf("minted id = %q, want audit_<8 hex>", id)
	}
	at, _ := rec["at"].(string)
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("minted at = %q, not RFC3339: %v", at, err)
	}
	if rec["logger"] != LoggerAudit || rec["msg"] != "audit" {
		t.Errorf("audit line is not tagged: logger=%v msg=%v", rec["logger"], rec["msg"])
	}
	if rec["dry_run"] != false {
		t.Errorf("dry_run = %v, want the false JSON literal (no omitempty)", rec["dry_run"])
	}

	// Caller-supplied id and At survive untouched.
	buf.Reset()
	Audit(NewWriter(Config{}, &buf), AuditEvent{
		ID: "audit_deadbeef", At: "2026-01-01T00:00:00Z", Event: "config.write", Action: "config.update",
	})
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("second audit line: %v", err)
	}
	if rec["id"] != "audit_deadbeef" || rec["at"] != "2026-01-01T00:00:00Z" {
		t.Errorf("caller-supplied identity overwritten: %v", rec)
	}
}

// TestAuditCarriesTheDiff: before/after ride through as real JSON objects — the §6.2 record the
// api.md §10 reader replays.
func TestAuditCarriesTheDiff(t *testing.T) {
	var buf bytes.Buffer
	Audit(NewWriter(Config{}, &buf), AuditEvent{
		Event: "config.write", Action: "config.update", Actor: "alice", ActorMode: "oidc",
		Target: "session/cmux-dev-0",
		Before: map[string]any{"replicas": 1},
		After:  map[string]any{"replicas": 3},
		Result: "ok",
		DryRun: true,
		Extra:  map[string]any{"request_id": "req-1"},
	})
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("audit line: %v\n%s", err, buf.String())
	}
	before, _ := rec["before"].(map[string]any)
	after, _ := rec["after"].(map[string]any)
	if before["replicas"] != float64(1) || after["replicas"] != float64(3) {
		t.Errorf("diff did not ride through: before=%v after=%v", rec["before"], rec["after"])
	}
	if rec["dry_run"] != true {
		t.Errorf("dry_run lost")
	}
	if rec["result"] != "ok" || rec["target"] != "session/cmux-dev-0" || rec["actor_mode"] != "oidc" {
		t.Errorf("record fields lost: %v", rec)
	}
}

// TestAuditRedactionKeepsTheFingerprintShape is api.md §12.3 through the wire: a secret among the
// changed values must arrive as `sha256:<64 hex>` — the name still identifying which secret
// changed, the value never raw, and the fingerprint's shape intact rather than asterisk-masked
// into the `"sha256:…"`-style ellipsis the package's own truncate() would print. If a writer
// ever stringifies maps through fmt, masks values blindly, or drops nil maps, this is the test
// that fails.
func TestAuditRedactionKeepsTheFingerprintShape(t *testing.T) {
	fingerprint := "sha256:9f2b7c1e8a4d6305fb1c0e7d92a4b6f81c3d5e7a9b1c3d5e7f9a1b3c5d7e9f1a"
	rawSecret := "ghp_" + strings.Repeat("x", 36) // the cleartext a handler forgot to redact

	var buf bytes.Buffer
	w := NewWriter(Config{}, &buf)
	Audit(w, AuditEvent{
		Event: "config.write", Action: "config.update", Actor: "alice",
		Target: "namespace/cmux-dev", Result: "ok",
		Before: map[string]any{"gh_token": fingerprint},
		After:  map[string]any{"gh_token": fingerprint},
	})
	// The second event: the redaction itself failed upstream and the raw value reached the
	// writer. The line must be able to say it verbatim — the proof that nothing on the path
	// masks or rewrites values, which is what makes the first event's fingerprint meaningful.
	Audit(w, AuditEvent{
		Event: "config.write", Action: "config.update", Actor: "bob",
		Target: "session/cmux-dev-0", Result: "ok",
		Before: map[string]any{"gh_token": rawSecret},
		After:  map[string]any{"gh_token": fingerprint},
	})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("two audit events produced %d lines:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], fingerprint) {
		t.Errorf("the fingerprint did not survive the writer byte-for-byte:\n%s", lines[0])
	}
	if !strings.Contains(lines[0], "gh_token") {
		t.Errorf("the secret's name did not survive — §12.3's record is names + fingerprints:\n%s", lines[0])
	}
	if strings.Contains(lines[0], "…") {
		t.Errorf("truncate()'s ellipsis leaked into the fingerprint — the value was truncated before it reached the record:\n%s", lines[0])
	}
	if !strings.Contains(lines[1], rawSecret) {
		t.Errorf("a leaked raw value was rewritten en route; the line must carry what was handed in:\n%s", lines[1])
	}

	// The parsed form: the after block round-trips exactly on both lines.
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("audit line %d: %v", i, err)
		}
		after, _ := rec["after"].(map[string]any)
		if after["gh_token"] != fingerprint {
			t.Errorf("line %d: after.gh_token = %v after round-trip, want the fingerprint", i, after)
		}
		if i == 1 {
			before, _ := rec["before"].(map[string]any)
			if before["gh_token"] != rawSecret {
				t.Errorf("line 1: before.gh_token = %v after round-trip, want the raw secret", before)
			}
		}
	}
}

// TestAuditNilLogger: Audit(nil, ev) is the wiring path with no logger in hand yet; it must fall
// back to Default rather than panic on the nil receiver.
func TestAuditNilLogger(t *testing.T) {
	out := captureStdout(t, func() { Audit(nil, AuditEvent{Event: "auth.login", Actor: "bob", Action: "login"}) })
	if !strings.Contains(out, `"logger":"audit"`) {
		t.Errorf("Audit(nil, …) did not write an audit line:\n%s", out)
	}
	if !strings.Contains(out, `"dry_run":false`) {
		t.Errorf("Audit(nil, …) dropped the dry_run flag:\n%s", out)
	}
}

// ——— the json contract itself ———

// TestAuditEventJSONTags pins the wire form of the struct the v1.1 Postgres writer also takes:
// snake_case keys throughout, dry_run always present, the optional fields omitted when empty.
func TestAuditEventJSONTags(t *testing.T) {
	dur := int64(42)
	b, err := json.Marshal(AuditEvent{
		ID: "audit_1", At: "2026-01-01T00:00:00Z", Event: "lease.revoke", Actor: "alice",
		ActorMode: "oidc", Session: "cmux-dev-0", RequestID: "req-1", SourceIP: "10.0.0.1",
		UserAgent: "curl/8", Action: "revoke", Target: "lease_1", Result: "ok",
		DryRun:     true,
		DurationMS: &dur,
		Before:     map[string]any{"a": 1},
		After:      map[string]any{"a": 0},
		Extra:      map[string]any{"e": true},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := []string{
		"id", "at", "event", "actor", "actor_mode", "session", "request_id", "source_ip",
		"user_agent", "action", "target", "before", "after", "result", "dry_run", "duration_ms", "extra",
	}
	for _, key := range want {
		if _, ok := rec[key]; !ok {
			t.Errorf("full event lacks the tag %q", key)
		}
	}
	for _, key := range []string{"id", "at", "session", "request_id", "source_ip", "user_agent", "target", "before", "after", "duration_ms", "extra"} {
		if _, ok := rec[key]; !ok {
			t.Errorf("tag %q missing", key)
		}
	}

	// The empty event: only the required fields remain; dry_run is not omitempty so it stays.
	b, err = json.Marshal(AuditEvent{Event: "auth.login", Actor: "bob", Action: "login", Result: "ok"})
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	rec = nil
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatalf("unmarshal empty: %v", err)
	}
	// The six fields without omitempty: event, actor, actor_mode, action, result, dry_run.
	if len(rec) != 6 {
		t.Errorf("sparse event serialized %d keys (%v), want the 6 required fields", len(rec), rec)
	}
	if rec["dry_run"] != false {
		t.Errorf("dry_run = %v, want false on the sparse event", rec["dry_run"])
	}
}

// TestNewAuditIDShapeAndSpread: the id is audit_<8 hex> and 512 mints are all distinct — the
// collision rate of 8 random bytes is the whole reason the id exists.
func TestNewAuditIDShapeAndSpread(t *testing.T) {
	seen := map[string]bool{}
	for range 512 {
		id := NewAuditID()
		if !auditIDRe.MatchString(id) {
			t.Fatalf("NewAuditID() = %q, want audit_<8 hex>", id)
		}
		if seen[id] {
			t.Fatalf("NewAuditID repeated %q", id)
		}
		seen[id] = true
	}
}
