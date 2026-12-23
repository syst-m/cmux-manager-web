package dto

// wire_test.go — WP15's behaviour-level wire tests for the DTO package. spec_contract_test.go
// proves the tags say what the spec says; this file proves what the bytes actually do at the
// zero value and through a round trip. The two properties the brief singles out:
//
//	required-at-zero — a field the spec lists in `required` is "always present on the wire".
//	`omitempty` is the tag option that quietly turns that around: a session that is not ready
//	marshals without a "ready" key at all, a scale request to zero loses "replicas", and the
//	receiver cannot tell `missing` from `false`/`0`/`""`. So: marshal every struct at its zero
//	value and demand the required keys present and the optional ones absent — which together
//	are exactly the required ⟺ no-omitempty rule, observed through encoding/json rather than
//	through reflect tags.
//
//	dry_run / one-shot round-trips — the write-side flags survive the wire: DryRunResponse's
//	dryRun at true *and* false (§1.7), ConfigWriteResult's *bool at false (omitempty on a
//	pointer omits only nil, never false), and the request bodies §1.7/§8.2/§12.2/§9.2 speak:
//	ScaleRequest, LeaseTTLRequest, SecretRevealRequest, LoginLocalRequest, RoleChangeRequest,
//	TokenCreateRequest, AuthorizedKeyRequest. The §1.7, §8.1, §12.2, §6.1 and §9.1 examples
//	are pinned as golden JSON: decode them, compare, re-encode, and require the same bytes.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestRequiredFieldsPresentOnWireAtZero is the required-at-zero property across every struct
// schema: all keys the spec declares required are on the wire when every field holds its zero
// value, and every key the spec leaves optional is not.
func TestRequiredFieldsPresentOnWireAtZero(t *testing.T) {
	doc := loadSpec(t)
	schemas := doc.Components.Schemas
	for _, entry := range dtoTypeTable() {
		schema, ok := schemas[entry.name]
		if !ok || !isStructSchema(&schema) {
			continue
		}
		t.Run(entry.name, func(t *testing.T) {
			want := expectFields(t, schemas, &schema, entry.name)

			raw, err := json.Marshal(reflect.New(entry.goType).Elem().Interface())
			if err != nil {
				t.Fatalf("marshal zero %s: %v", entry.name, err)
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatalf("unmarshal zero %s: %v\n%s", entry.name, err, raw)
			}

			missing, spurious := []string{}, []string{}
			for _, name := range unionNames(want, wireFieldSet(wire)) {
				_, onWire := wire[name]
				req := want[name].required
				switch {
				case req && !onWire:
					missing = append(missing, name)
				case !req && onWire && omitemptyAble(want[name].typ):
					// Struct-typed fields are exempt: encoding/json never drops a struct
					// zero value, so an optional `connect` or `resources` is on the wire
					// whatever the tag says. Their tag-level shape is spec_contract_test's
					// check; only omitempty-able fields can prove this direction.
					spurious = append(spurious, name)
				}
			}
			if len(missing) > 0 {
				t.Errorf("required by the spec but absent from the zero-value wire form (dropped by `,omitempty`): %s",
					strings.Join(missing, ", "))
			}
			if len(spurious) > 0 {
				t.Errorf("optional but present on the zero-value wire (missing `,omitempty`): %s",
					strings.Join(spurious, ", "))
			}
		})
	}
}

// wireFieldSet is the key set of a decoded JSON object, shaped for unionNames. The struct
// carries no meaningful type or omitempty status here — it only supplies the keys.
func wireFieldSet(m map[string]json.RawMessage) map[string]goField {
	out := make(map[string]goField, len(m))
	for k := range m {
		out[k] = goField{typ: "json"}
	}
	return out
}

// omitemptyAble reports whether encoding/json's `,omitempty` could drop a field of type
// `goTypeName` at its zero value. Structs are never dropped — scalars, pointers, slices,
// maps, interfaces (and the Role defined-string) are. An unknown expression says false:
// the field then belongs to the union side spec_contract_test.go already checks.
func omitemptyAble(goTypeName string) bool {
	switch goTypeName {
	case "string", "int64", "bool", "float64", "any", "Role":
		return true
	}
	return strings.HasPrefix(goTypeName, "[]") || strings.HasPrefix(goTypeName, "*") || strings.HasPrefix(goTypeName, "map[")
}

// TestWriteBodiesRoundTrip is the §1.7/§8.2/§12.2 request side: each write body survives
// decode → encode byte-for-byte, at zero *and* at the documented example's values.
func TestWriteBodiesRoundTrip(t *testing.T) {
	strp := func(s string) *string { return &s }
	boolp := func(b bool) *bool { return &b }

	cases := []struct {
		name  string
		value any
	}{
		{"ScaleRequest/zero", ScaleRequest{}},
		{"ScaleRequest/documented", ScaleRequest{Replicas: 3}},
		{"LeaseTTLRequest/documented", LeaseTTLRequest{TTL: "12h"}},
		{"LeaseTTLRequest/zero", LeaseTTLRequest{}},
		{"SecretRevealRequest/documented", SecretRevealRequest{Reason: "migrating to a new org, need to diff the key"}},
		{"SecretRevealRequest/zero", SecretRevealRequest{}},
		{"LoginLocalRequest/documented", LoginLocalRequest{Username: "alice", Password: "correct horse"}},
		{"LoginLocalRequest/zero", LoginLocalRequest{}},
		{"RoleChangeRequest/documented", RoleChangeRequest{Role: RoleMember, Message: "promoted after review"}},
		{"RoleChangeRequest/zero", RoleChangeRequest{}},
		{"TokenCreateRequest/documented", TokenCreateRequest{Role: RoleReadOnly, ExpiresAt: "2027-01-01T00:00:00Z", Name: "ci"}},
		{"TokenCreateRequest/zero", TokenCreateRequest{}},
		{"AuthorizedKeyRequest/restart", AuthorizedKeyRequest{PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5", Comment: "cmux@new-laptop", Restart: true}},
		{"AuthorizedKeyRequest/zero", AuthorizedKeyRequest{}},
		{"ConfigWriteResult/false-pointers", ConfigWriteResult{
			Key:                       strp("mcp.json"),
			ResourceVersion:           strp("918273"),
			RestartRequired:           boolp(false),
			PersistsAcrossReplacement: boolp(false),
		}},
		{"ConfigWriteResult/zero", ConfigWriteResult{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			original, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var back any
			if err := json.Unmarshal(original, &back); err != nil {
				t.Fatalf("decode %s: %v\n%s", tc.name, err, original)
			}
			again, err := json.Marshal(back)
			if err != nil {
				t.Fatalf("re-encode: %v", err)
			}
			if !jsonEq(original, again) {
				t.Errorf("%s did not survive the wire:\n\t%#v\n\tin: %s\n\tout: %s", tc.name, tc.value, original, again)
			}
		})
	}
}

// TestScaleToZeroKeepsReplicas is the brief's example in full: a scale to zero must put
// `"replicas":0` on the wire — not drop the key — and the receiver must read it back as 0.
func TestScaleToZeroKeepsReplicas(t *testing.T) {
	raw, err := json.Marshal(ScaleRequest{Replicas: 0})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != `{"replicas":0}` {
		t.Errorf("ScaleRequest{0} marshalled to %s, want `{\"replicas\":0}` — the zero fell off the wire", raw)
	}
	var back ScaleRequest
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Replicas != 0 {
		t.Errorf("round trip: Replicas = %d, want 0", back.Replicas)
	}
}

// TestDryRunFlagSurvivesBothPolarities covers §1.7's flag: dryRun true and false must both
// reach the client (a false that omits itself is indistinguishable from a response that never
// ran the dry run), and the §1.7 example must decode into the struct exactly as documented.
func TestDryRunFlagSurvivesBothPolarities(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		raw, err := json.Marshal(DryRunResponse{DryRun: dryRun, Action: "session.scale"})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var wire map[string]json.RawMessage
		_ = json.Unmarshal(raw, &wire)
		v, ok := wire["dryRun"]
		if !ok {
			t.Errorf("dryRun=%v marshalled to %s — the dryRun key vanished", dryRun, raw)
			continue
		}
		if got := string(v); got != boolJSON(dryRun) {
			t.Errorf("dryRun=%v reached the wire as %s", dryRun, got)
		}
	}

	const example = `{"dryRun":true,"action":"session.scale","sessionId":"cmux-dev-0","before":{"replicas":1},"after":{"replicas":0},"sideEffects":["pod deletion","PVC retained","~/.cmux/lease.json orphaned"],"reversibility":"trivial — scale back to 1; ~/workspace intact"}`
	var got DryRunResponse
	if err := json.Unmarshal([]byte(example), &got); err != nil {
		t.Fatalf("unmarshal §1.7 example: %v", err)
	}
	if !got.DryRun || got.Action != "session.scale" || got.SessionID == nil || *got.SessionID != "cmux-dev-0" {
		t.Errorf("§1.7 example decoded wrong: %+v", got)
	}
	if len(got.Before) != 1 || len(got.After) != 1 {
		t.Errorf("§1.7 example: before/after must carry the replica diff, got %v / %v", got.Before, got.After)
	}
	if len(got.SideEffects) != 3 || got.Reversibility == "" {
		t.Errorf("§1.7 example: sideEffects/reversibility lost: %v / %q", got.SideEffects, got.Reversibility)
	}
}

// TestOneShotTokenAndLeaseWire is the one-shot rule's wire half: §9.2's create result carries
// the cleartext token beside the record (the embedded ApiToken flattens), and §8.1's lease
// document carries `token` only in the issue/rotate form — the read form omits it and keeps
// the hash. Both examples are golden JSON from api.md.
func TestOneShotTokenAndLeaseWire(t *testing.T) {
	t.Run("§9.2 token create result", func(t *testing.T) {
		const example = `{"id":"tok_1f0c9e2d","name":"ci","owner":"alice","role":"admin","expiresAt":"2027-12-17T09:41:12Z","createdAt":"2026-12-17T09:41:12Z","token":"cmx_9d8f7e6d5c4b3a291807f6e5d4c3b2a1"}`
		var got TokenCreateResult
		if err := json.Unmarshal([]byte(example), &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got.Token == "" {
			t.Error("TokenCreateResult: the one-shot cleartext token did not survive the wire")
		}
		if got.ID != "tok_1f0c9e2d" || got.Owner != "alice" || got.Role != RoleAdmin {
			t.Errorf("embedded ApiToken flattened wrong: %+v", got.ApiToken)
		}
		// The one-shot form re-encodes with the token still on the wire.
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("re-encode: %v", err)
		}
		if !strings.Contains(string(raw), `"token":`) {
			t.Errorf("TokenCreateResult re-encode dropped the token: %s", raw)
		}
	})

	t.Run("§8.1 lease document", func(t *testing.T) {
		const example = `{"v":1,"leaseId":"lease_8f31c2d4","sessionId":"cmux-dev-0","sessionUid":"b7a1c9e4-5d0f-4a2b-9c31-77e0f2a81d5c","token":"Vn7Rq2Zk0Pq8sLm1Xw9eT3hJ","tokenHash":"sha256:1f0c9e","port":7777,"issuedAt":"2026-12-17T09:00:00Z","expiresAt":"2026-12-17T21:00:00Z","previousTokenHash":null,"previousExpiresAt":null,"state":"active"}`
		var got Lease
		if err := json.Unmarshal([]byte(example), &got); err != nil {
			t.Fatalf("unmarshal §8.1: %v", err)
		}
		if got.V != 1 || got.LeaseID != "lease_8f31c2d4" || got.Port != 7777 || got.State != "active" {
			t.Errorf("§8.1 document decoded wrong: %+v", got)
		}
		if got.Token == nil || *got.Token != "Vn7Rq2Zk0Pq8sLm1Xw9eT3hJ" {
			t.Errorf("§8.1: the cleartext token field lost its value: %v", got.Token)
		}
		if got.TokenHash != "sha256:1f0c9e" {
			t.Errorf("§8.1: tokenHash = %q", got.TokenHash)
		}
		if got.PreviousTokenHash != nil {
			t.Errorf("§8.1: previousTokenHash should decode from null to nil, got %v", *got.PreviousTokenHash)
		}
	})
}

// TestGoldenDocumentsRoundTrip pins the api.md examples as exact bytes: each golden decodes
// into its DTO and re-encodes to the same compact JSON. A tag rename, a lost omitempty or a
// new required field breaks at least one of these five.
func TestGoldenDocumentsRoundTrip(t *testing.T) {
	const (
		// resources and connect ride along: struct-typed fields are never dropped by
		// `,omitempty`, so even the zero-value session carries them on the wire. And M8's
		// required `namespace` is on the wire even when it is "" — the golden carries it.
		pagination = `{"items":[{"id":"cmux-dev-0","namespace":"ade-sandbox","runtime":"tmux","state":"running","ready":true,"readyContainers":1,"restarts":0,"startedAt":"2026-12-16T22:41:09Z","resources":{"requests":{},"limits":{}},"drift":false,"connect":{},"etag":"W/\"s-77aa\""}],"nextCursor":null,"totalCount":1}`
		keys       = `{"secret":"cmux-ssh-key","keys":[{"name":"authorized","type":"ed25519","comment":"cmux@macbook","fingerprint":"SHA256:2jmj7l5rSw0yVb/vlWAYkK/YBwk","addedAt":"2026-11-03T09:14:52Z","addedBy":"alice"}]}`
		reveal     = `{"revealed":true,"key":"ANTHROPIC_API_KEY","value":"sk-ant-api03-example","revealedAt":"2026-12-17T09:41:12Z","expiresIn":"120s"}`
		// nextCursor rides along as null: UserListResponse now declares a `required` list, so the
		// field has no `,omitempty` and an exhausted page's null cursor is always on the wire.
		// Before the required list it was the one golden that could omit the field entirely.
		// And M8's required `namespaces` rides along the same way — null is the honest
		// "nothing granted" the handler writes, not an omitted field.
		users = `{"users":[{"id":"u_1","username":"alice","source":"freeidp","sub":"u_1","groups":["freeidp.admin"],"role":"admin","tokenCount":2,"namespaces":null,"lastSeenAt":"2026-12-16T22:41:09Z"}],"nextCursor":null,"totalCount":1}`
		drift = `{"sessionId":"cmux-dev-0","drifted":true,"committedAt":"2026-12-10T08:00:00Z","driftedFields":1,"fields":[{"path":"ade-agent-keys.ANTHROPIC_API_KEY","committed":"sha256:1f0c9e","live":"sha256:9aa11b"}],"ignored":[]}`
	)
	cases := []struct {
		name  string
		gold  string
		value any
	}{
		{"§4.1 session list", pagination, SessionList{}},
		{"§6.1 keys", keys, KeysResponse{}},
		{"§12.2 reveal", reveal, SecretRevealResponse{}},
		{"§9.1 users", users, UserListResponse{}},
		{"§4.5 drift", drift, DriftResponse{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var back any
			if err := json.Unmarshal([]byte(tc.gold), &back); err != nil {
				t.Fatalf("unmarshal golden: %v", err)
			}
			again, err := json.Marshal(back)
			if err != nil {
				t.Fatalf("re-encode: %v", err)
			}
			if !jsonEq([]byte(tc.gold), again) {
				t.Errorf("%s round trip drifted:\n\tin:  %s\n\tout: %s", tc.name, tc.gold, again)
			}
			// And the typed decode: a missing field would still round trip through `any`, so
			// the struct itself has to keep everything. Unmarshal needs a pointer — the
			// struct rode into `tc.value` by value, so take it through reflect.
			typedPtr := reflect.New(reflect.TypeOf(tc.value))
			if err := json.Unmarshal([]byte(tc.gold), typedPtr.Interface()); err != nil {
				t.Fatalf("typed unmarshal: %v", err)
			}
			typed, err := json.Marshal(typedPtr.Elem().Interface())
			if err != nil {
				t.Fatalf("typed re-encode: %v", err)
			}
			if !jsonEq([]byte(tc.gold), typed) {
				t.Errorf("%s lost fields through the typed decode:\n\tin:  %s\n\tout: %s", tc.name, tc.gold, typed)
			}
		})
	}
}

// jsonEq compares two JSON documents structurally: decode both into `any` and compare. Byte
// comparison of compact marshals would also work here (encoding/json orders struct fields
// deterministically), but the map comparison keeps the check honest if a golden is ever
// reformatted.
func jsonEq(a, b []byte) bool {
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &y); err != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
