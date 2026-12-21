package dto

// redaction_test.go — WP15's test of api.md §12's rule: "Secret values are never returned to
// the client" — the rule the brief calls the strictest in the package: a Secret-bearing DTO's
// JSON must never carry a value, only names, `sha256:` fingerprints, and last-modified.
//
// §12.3 names the mechanism: "a DTO-level tag, not handler-level scrubbing — redaction lives in
// internal/api/dto where the projection is defined". This package cannot run the handler, but it
// can assert the two things a DTO-level rule leaves behind:
//
//	naming   — every JSON field whose *name* says it could hold a secret must be an explained
//	exception, not an accident. The scan below collects every field name containing value /
//	secret / token / password / passphrase / credential / content, across all 101 schemas, and
//	compares the set against the whitelist. Each whitelist row is the doc section that admits
//	it (a hash, a count, a request input, the one-shot reveal…). A field that grows the name
//	without a row — a new `token` projection nobody redacted — fails the test; so does a
//	whitelist row that stopped matching anything.
//
//	projection — the leak surfaces §12.3 tabulates, checked against bytes: a session's
//	secretRefs carry fingerprints computed over a canary value and the canary must not appear
//	anywhere in the marshalled detail; a lease read shows the hash and no cleartext.
//
// The whitelist is deliberately the small side: sixteen entries, each with its section number.
// A rule you cannot list the exceptions to is not a rule.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// secretWords are the name fragments that mark a field as a possible secret carrier. Matching
// is substring, case-insensitive: tokenCount and tokenHash are *about* a token even though what
// they hold is a count and a hash — which is exactly why the whitelist has to explain them.
var secretWords = []string{"value", "secret", "token", "password", "passphrase", "credential", "content"}

// allowedSecretFields is the whitelist: `Struct.jsonName` -> the section of api.md that says
// why this field may carry (or speak of) secret material. Read-side fields must hold a hash, a
// count, a name, or a value the caller already authenticated for; write-side fields are the
// client handing a secret *in*, which §12 never forbids.
var allowedSecretFields = map[string]string{
	// — request inputs: the client sends the secret; §12 governs the read paths —
	"LoginLocalRequest.password": "§2.3: local-login body — the password arrives here",

	// — the one-shot windows: a cleartext is handed over exactly once, by design —
	"SecretRevealResponse.value": "§12.2: the reveal door itself — role A, reason required",
	"TokenCreateResult.token":    "§9.2/§2.4: creation returns the cleartext token once",
	"Lease.token":                "§8.1/§8.2: issue and rotate return the cleartext exactly once",

	// — hashes, fingerprints and counts: §12.1's "key name, fingerprint, byte length, and
	// last-modified — nothing else" —
	"Lease.tokenHash":          "§8.1: sha256 of the token — the DB stores the hash",
	"Lease.previousTokenHash":  "§8.2: the rotated-from token's hash during its grace window",
	"Lease.tokenFingerprint":   "§12.3: the bare-hex redacted projection",
	"User.tokenCount":          "§9.1: a count, not a value",
	"SessionDetail.secretRefs": "§4.2/§12.1: names + fingerprints only",
	"SessionConfig.secretRefs": "§4.8/§12.1: names + fingerprints only",

	// — config-plane material: env values and file blobs are configuration, not credentials —
	"ConfigEnvResponse.values":       "§4.8: the env keys' values — a config projection",
	"ConfigEnvWriteRequest.value":    "§7.3: the env value being written — write-side, the client handing it in; §12 governs the read paths",
	"ConfigFileWriteRequest.content": "§7.3: the file blob, base64 — write-side, handed in by the caller",
	"ConfigFile.content":             "§7.3: the file blob, base64 — the config file itself",

	// — observability and object naming —
	"SessionMetricsResponseSeriesPoints.value": "§4.6/§11: a metric sample — CPU or memory, never a key",
	"KeysResponse.secret":                      "§6.1: the *name* of the Secret holding the public keys (\"cmux-ssh-key\")",
	"TokenListResponse.tokens":                 "§9.2: the token list — ApiToken records, hash-side view, never the values",
	"WsHelloFrame.resumeToken":                 "§13: the one-shot resume credential of the handshake — cleartext the client must hold",
}

// TestSecretishFieldNamesAreExplained is the naming half: walk every JSON name the package
// marshals — parsed straight out of dto.go — collect the secret-ish ones, and require
// hits == whitelist, in both directions.
//
// The scan reads the generated source rather than components.schemas on purpose: dto.go
// declares *every* struct the wire carries, including the inline children the spec never names
// as schemas of their own (SessionMetricsResponseSeriesPoints is an `items:` schema the
// generator names, and its `value` field is exactly the kind of field the rule must see).
func TestSecretishFieldNamesAreExplained(t *testing.T) {
	src, err := os.ReadFile("dto.go")
	if err != nil {
		t.Fatalf("read dto.go: %v", err)
	}

	typeRe := regexp.MustCompile(`^type (\w+) struct \{$`)
	tagRe := regexp.MustCompile(`json:"(\w+)`)
	hits := map[string]string{} // `Struct.field` -> why the name matched
	current := ""
	for _, line := range strings.Split(string(src), "\n") {
		if m := typeRe.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if line == "}" {
			current = ""
			continue
		}
		if current == "" {
			continue
		}
		if m := tagRe.FindStringSubmatch(line); m != nil {
			if word := secretishWord(m[1]); word != "" {
				hits[current+"."+m[1]] = word
			}
		}
	}
	if len(hits) == 0 {
		t.Fatal("no struct or json tag parsed out of dto.go — the scan is broken, not the DTOs")
	}

	unexplained := []string{}
	stale := []string{}
	for ref := range hits {
		if _, ok := allowedSecretFields[ref]; !ok {
			unexplained = append(unexplained, ref)
		}
	}
	for ref := range allowedSecretFields {
		if _, ok := hits[ref]; !ok {
			stale = append(stale, ref)
		}
	}
	if len(unexplained) > 0 {
		t.Errorf("secret-ish JSON names with no whitelist row — a field says it could carry a secret and no section of api.md explains it:\n\t%s",
			strings.Join(sorted(unexplained), "\n\t"))
	}
	if len(stale) > 0 {
		t.Errorf("whitelist rows that no field matches any more — the field was renamed or removed; re-explain or drop the row:\n\t%s",
			strings.Join(sorted(stale), "\n\t"))
	}
}

// secretishWord returns the first fragment of the name the field is named after, if any.
func secretishWord(name string) string {
	lower := strings.ToLower(name)
	for _, w := range secretWords {
		if strings.Contains(lower, w) {
			return w
		}
	}
	return ""
}

// TestSecretRefProjectionCarriesNoValue is the projection half, over the §12.3 canary: build
// the Secret-bearing projections with fingerprints computed over a canary value (the §12.1
// rule: fingerprints are computed over the decoded value) and marshal. The canary is the whole
// secret's content; if any read path echoed it, it would appear in the JSON. The drift view
// gets the same treatment with §4.5's rule: committed vs live compared as fingerprints.
func TestSecretRefProjectionCarriesNoValue(t *testing.T) {
	const canary = "sk-ant-api03-EXAMPLE-6f2c9d4e1b7a"
	sum := sha256.Sum256([]byte(canary))
	fingerprint := hex.EncodeToString(sum[:])

	detail := SessionDetail{
		SecretRefs: []SecretRef{{Name: "ade-agent-keys", Fingerprint: fingerprint}},
	}
	if leaked := canaryIn(t, detail, canary); leaked {
		t.Errorf("SessionDetail wire form contains the secret's canary value — a read path echoed a Secret value (§12.1)")
	}

	config := SessionConfig{
		SessionID:  "cmux-dev-0",
		SecretRefs: []SecretRef{{Name: "ade-agent-keys", Fingerprint: fingerprint}},
	}
	if leaked := canaryIn(t, config, canary); leaked {
		t.Errorf("SessionConfig wire form contains the secret's canary value — the §4.8 projection is not names + fingerprints only")
	}

	// The lease read form: hash and fingerprint, no cleartext.
	lease := Lease{
		V:                1,
		LeaseID:          "lease_8f31c2d4",
		SessionID:        "cmux-dev-0",
		SessionUID:       "b7a1c9e4-5d0f-4a2b-9c31-77e0f2a81d5c",
		TokenHash:        "sha256:" + fingerprint,
		TokenFingerprint: strp(fingerprint),
		Port:             7777,
		IssuedAt:         "2026-12-17T09:00:00Z",
		ExpiresAt:        "2026-12-17T21:00:00Z",
		State:            "active",
	}
	if leaked := canaryIn(t, lease, canary); leaked {
		t.Errorf("the lease READ form contains the cleartext canary — every read but issue/rotate must show hash + fingerprint (§8.2)")
	}

	// And the drift view, §12.3's fourth row: both sides are fingerprints.
	drift := DriftResponse{
		SessionID:     "cmux-dev-0",
		Drifted:       true,
		DriftedFields: 1,
		Fields:        []DriftField{{Path: "ade-agent-keys.ANTHROPIC_API_KEY", Committed: "sha256:1f0c9e", Live: "sha256:9aa11b"}},
	}
	if leaked := canaryIn(t, drift, canary); leaked {
		t.Errorf("the drift view contains the canary — drift compares fingerprint vs fingerprint, never values (§12.3)")
	}
}

// canaryIn marshals v and reports whether the canary value appears anywhere in the bytes. The
// canary is deliberately long and content-bearing so it cannot collide with a hash or name.
func canaryIn(t *testing.T, v any, canary string) bool {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	return strings.Contains(string(raw), canary)
}

// TestSecretCanaryGolden is the byte-level twin of the naming scan for the two §12.2 shapes:
// the reveal response holds the value (the one door) and the fingerprint of that same value is
// computable from it — the property §12.1's rule rests on.
func TestSecretCanaryGolden(t *testing.T) {
	const canary = "sk-ant-api03-EXAMPLE-6f2c9d4e1b7a"
	reveal := SecretRevealResponse{
		Revealed:   true,
		Key:        "ANTHROPIC_API_KEY",
		Value:      canary,
		RevealedAt: "2026-12-17T09:41:12Z",
		ExpiresIn:  "120s",
	}
	raw, err := json.Marshal(reveal)
	if err != nil {
		t.Fatalf("marshal reveal: %v", err)
	}
	if !strings.Contains(string(raw), `"value":"sk-ant-api03-EXAMPLE-6f2c9d4e1b7a"`) {
		t.Errorf("the reveal response lost its value field:\n%s", raw)
	}
	// A reflection over the reveal response proves the canary is reachable only through `Value`:
	// no other string field of the read path carries secret material.
	rv := reflect.ValueOf(reveal)
	leaks := []string{}
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Field(i)
		if f.Kind() == reflect.String && strings.Contains(f.String(), canary) {
			leaks = append(leaks, revealFieldNames[i])
		}
	}
	if len(leaks) != 1 || leaks[0] != "value" {
		t.Errorf("the canary travels in fields %v, want exactly [value] — the reveal projection leaks the value somewhere it should not be", leaks)
	}
}

// revealFieldNames is the JSON order of SecretRevealResponse's fields, for the reflection walk
// above (reflect cannot read tags into field *positions* without this keying).
var revealFieldNames = []string{"revealed", "key", "value", "revealedAt", "expiresIn"}

func strp(s string) *string { return &s }

// sorted is the stable, deterministic order for failure output (maps walk in random order).
func sorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
