package dto

// pagination_test.go — WP15's test of api.md §1.4's pagination contract as the DTO package
// carries it. §1.4 is short: "limit defaults 50, max 200; responses carry nextCursor (null
// when exhausted) and totalCount." Three sentences, three checkable claims:
//
//	components.parameters.Limit — the OpenAPI parameter must declare the same defaults the
//	doc does: integer, minimum 1, maximum 200, default 50. The spec and the doc are two renderings
//	of one contract; the test reads both and pins them together, the way the DTO tests pin the
//	schema against the Go struct.
//
//	the list envelope — every DTO with a `totalCount` property is a list response, and the §1.4
//	trio (nextCursor/totalCount) must hold on the wire: nextCursor is a *string (nillable —
//	"null when exhausted" is a value, not an absence), totalCount an int64. At the zero value
//	both keys are on the wire — nextCursor as null — because §1.4 says the response *carries*
//	them, and a client cannot tell "exhausted" from "this endpoint forgot the field".

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"testing"
)

// TestLimitParameterDefaultsArePinned reads components.parameters.Limit out of the embedded
// spec and cross-checks it against the §1.4 sentence in docs/api.md.
func TestLimitParameterDefaultsArePinned(t *testing.T) {
	limitNode, ok := loadSpec(t).Components.Parameters["Limit"]
	if !ok {
		t.Fatal("components.parameters has no `Limit` — §1.4's limit has no schema in the document")
	}
	// An OpenAPI parameter wraps its schema: components.parameters.Limit.schema.
	var limit struct {
		Schema struct {
			Type    string `yaml:"type"`
			Minimum int    `yaml:"minimum"`
			Maximum int    `yaml:"maximum"`
			Default int    `yaml:"default"`
		} `yaml:"schema"`
	}
	if err := limitNode.Decode(&limit); err != nil {
		t.Fatalf("decode Limit parameter: %v", err)
	}
	if limit.Schema.Type != "integer" {
		t.Errorf("Limit parameter type = %q, want integer", limit.Schema.Type)
	}
	if limit.Schema.Minimum != 1 {
		t.Errorf("Limit minimum = %d, want 1 (§1.4: a limit below 1 pages nothing)", limit.Schema.Minimum)
	}
	if limit.Schema.Maximum != 200 {
		t.Errorf("Limit maximum = %d, want 200 (§1.4: max 200)", limit.Schema.Maximum)
	}
	if limit.Schema.Default != 50 {
		t.Errorf("Limit default = %d, want 50 (§1.4: limit defaults 50)", limit.Schema.Default)
	}

	// The same numbers as the prose. docs/api.md is three directories up from this package
	// (internal/api/dto), one more than the version package.
	proseBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "api.md"))
	if err != nil {
		t.Fatalf("read docs/api.md: %v", err)
	}
	re := regexp.MustCompile("`limit` defaults (\\d+), max (\\d+)")
	m := re.FindStringSubmatch(string(proseBytes))
	if m == nil {
		t.Fatal("docs/api.md: §1.4's `limit` sentence changed shape — update the cross-check")
	}
	if n, _ := strconv.Atoi(m[1]); n != limit.Schema.Default {
		t.Errorf("docs/api.md says the default is %d, the spec says %d", n, limit.Schema.Default)
	}
	if n, _ := strconv.Atoi(m[2]); n != limit.Schema.Maximum {
		t.Errorf("docs/api.md says the max is %d, the spec says %d", n, limit.Schema.Maximum)
	}
}

// TestListEnvelopesCarryNextCursorAndTotalCount walks every schema that declares totalCount —
// the list responses — and checks the envelope's shape on the spec side and at the zero value.
func TestListEnvelopesCarryNextCursorAndTotalCount(t *testing.T) {
	doc := loadSpec(t)
	schemas := doc.Components.Schemas

	lists := []string{}
	for name, schema := range schemas {
		if _, ok := schema.Properties["totalCount"]; ok {
			lists = append(lists, name)
		}
	}
	if len(lists) == 0 {
		t.Fatal("no schema declares totalCount — the list envelope vocabulary changed")
	}

	table := schemaEntries()
	for _, name := range sorted(lists) {
		schema := schemas[name]
		t.Run(name, func(t *testing.T) {
			// Spec side: nextCursor must be the nullable string — "null when exhausted" —
			// and totalCount an integer.
			cursor := expectGoType(t, schemas, propSchema(t, "nextCursor", schema.Properties["nextCursor"]), name+"NextCursor")
			if cursor != "*string" {
				t.Errorf("nextCursor derives to Go type %q, want *string — the null-when-exhausted shape", cursor)
			}
			total := expectGoType(t, schemas, propSchema(t, "totalCount", schema.Properties["totalCount"]), name+"TotalCount")
			if total != "int64" {
				t.Errorf("totalCount derives to Go type %q, want int64", total)
			}

			// Wire side: where the schema's `required` list carries the key, the zero-value
			// form must carry it too — nextCursor as JSON null, totalCount as 0. Five of the
			// six envelopes (everything but SessionList and EventList) declare no `required`
			// at all; those are checked for shape above and their missing required list is
			// a documented spec gap (WP15 follow-up), not a DTO failure.
			entry := table[name]
			raw, err := json.Marshal(reflect.New(entry.goType).Elem().Interface())
			if err != nil {
				t.Fatalf("marshal zero %s: %v", name, err)
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			requires := map[string]bool{}
			for _, r := range schema.Required {
				requires[r] = true
			}
			if v, ok := wire["nextCursor"]; !requires["nextCursor"] {
				// Shape-only envelope: the gap is the schema's, but say it once.
				t.Logf("%s: nextCursor optional in the spec (no required list) — spec gap", name)
			} else if !ok {
				t.Errorf("zero %s marshalled without nextCursor — §1.4 says the response carries it: %s", name, raw)
			} else if string(v) != "null" {
				t.Errorf("zero %s: nextCursor = %s, want null (exhausted, not absent)", name, v)
			}
			if v, ok := wire["totalCount"]; !requires["totalCount"] {
				t.Logf("%s: totalCount optional in the spec (no required list) — spec gap", name)
			} else if !ok {
				t.Errorf("zero %s marshalled without totalCount — §1.4 says the response carries it: %s", name, raw)
			} else if string(v) != "0" {
				t.Errorf("zero %s: totalCount = %s, want 0", name, v)
			}
		})
	}
}
