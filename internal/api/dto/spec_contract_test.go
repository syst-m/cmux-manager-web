package dto

// spec_contract_test.go — the wire contract as a test: every DTO type in the package checked
// against api/openapi.yaml, the document the file was generated from.
//
// WP15's claim about this package is that it is "the wire contract as Go types" — a transcription
// of the spec, not an opinion about it. That claim is only worth testing if the test reads the
// spec rather than restating it: a table of expected shapes written by hand is a second copy of
// the contract, and two copies can drift together. So the harness here parses
// components.schemas out of api.OpenAPIYAML (the same embedded bytes the binary serves and
// internal/api parses, per WP6's contract 1) and compares, for every schema:
//
//	fields    — the set of JSON names the struct marshals equals the spec's property set.
//	            A renamed tag is a wire break a type-check cannot see.
//	types     — `type: integer` is int64, `["string", "null"]` is *string, `{}` is any: the
//	            same type resolution the generator performs, re-derived from the document.
//	required  — the spec's `required` list and the `,omitempty` tag option must say the same
//	            thing. `required` means the property is always present on the wire; `,omitempty`
//	            on a required field silently drops it the moment it holds its zero value
//	            (a session that is not ready has no "ready" key; a scale to 0 loses "replicas").
//
// The Go side is enumerated by dtoTypeTable below — one row per schema, so a schema with no
// table row (or a table row the spec has never heard of) fails loudly. The table is the seam:
// everything else in this file is derived.

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/syst-m/cmux-manager-web/api"
)

// specSchema is one entry of components.schemas, in the shapes this document actually uses:
// scalar or type-list `type`, inline `properties` / `required` / `items`, `allOf` (the SessionDetail
// and Ws*Frame shapes) and `$ref`. `type: [T, "null"]` arrives through `Type` as []any.
type specSchema struct {
	Type        any                  `yaml:"type"`
	Format      string               `yaml:"format"`
	Description string               `yaml:"description"`
	Properties  map[string]yaml.Node `yaml:"properties"`
	Required    []string             `yaml:"required"`
	AllOf       []specSchema         `yaml:"allOf"`
	Ref         string               `yaml:"$ref"`
	Items       *specSchema          `yaml:"items"`
	Enum        []string             `yaml:"enum"`
}

type specDoc struct {
	Components struct {
		Schemas    map[string]specSchema `yaml:"schemas"`
		Parameters map[string]yaml.Node  `yaml:"parameters"`
	} `yaml:"components"`
}

func loadSpec(t *testing.T) specDoc {
	t.Helper()
	var doc specDoc
	if err := yaml.Unmarshal(api.OpenAPIYAML, &doc); err != nil {
		t.Fatalf("dto: parse embedded api/openapi.yaml: %v", err)
	}
	if len(doc.Components.Schemas) == 0 {
		t.Fatal("dto: embedded spec has no components.schemas")
	}
	return doc
}

// specRefName is the trailing schema name of a `#/components/schemas/<Name>` reference.
func specRefName(ref string) string {
	return ref[strings.LastIndex(ref, "/")+1:]
}

// alwaysKeywords are the JSON-Schema keywords that can never be a property name — the generator's
// list, kept here so the two readers of the document agree on what a property is. api/openapi.yaml
// writes `additionalProperties: true` *inside* Error.error's `properties` block; it is a keyword
// written where a property belongs and must be skipped, not invented as a field.
var alwaysKeywords = map[string]bool{
	"additionalProperties": true, "nullable": true, "deprecated": true, "readOnly": true,
	"writeOnly": true, "x-go-name": true, "x-internal": true,
}

// propSchema decodes one entry of a `properties` map. A scalar value (the `additionalProperties:
// true` case) is a keyword, not a property.
func propSchema(t *testing.T, key string, node yaml.Node) *specSchema {
	t.Helper()
	if alwaysKeywords[key] || node.Kind == yaml.ScalarNode || node.Kind == 0 {
		return nil
	}
	var s specSchema
	if err := node.Decode(&s); err != nil {
		t.Fatalf("dto: decode property %q: %v", key, err)
	}
	return &s
}

// specTypes normalises `type` to its list of type names.
func specTypes(s *specSchema) []string {
	switch v := s.Type.(type) {
	case nil:
		return nil
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			out = append(out, fmt.Sprint(e))
		}
		return out
	}
	return nil
}

// specBases splits a type list into its types and whether "null" is among them.
func specBases(s *specSchema) (types []string, nullable bool) {
	for _, ty := range specTypes(s) {
		if ty == "null" {
			nullable = true
		} else {
			types = append(types, ty)
		}
	}
	return types, nullable
}

// isStructSchema reports whether the schema declares an object with properties (directly or via an
// inline allOf member) — the shapes the generator transcribes into a Go struct.
func isStructSchema(s *specSchema) bool {
	if len(s.Properties) > 0 {
		return true
	}
	for _, sub := range s.AllOf {
		if sub.Ref == "" && len(sub.Properties) > 0 {
			return true
		}
	}
	return false
}

// expectGoType derives the Go type expression the generator should emit for `s`, where `ctx` is
// the name the type would get if it must be declared (<Parent><Field>, with the Error.error
// exception). The result is directly comparable to goTypeExpr on the reflect side: aliases
// collapse ("Timestamp" is `= string`, so both sides say "string"), so this checks the wire
// meaning of each field — scalar, pointer, slice, map, any, or which named struct it holds.
func expectGoType(t *testing.T, schemas map[string]specSchema, s *specSchema, ctx string) string {
	t.Helper()
	if s.Ref != "" {
		target, ok := schemas[specRefName(s.Ref)]
		if !ok {
			t.Fatalf("dto: %s: $ref to unknown schema %q", ctx, s.Ref)
		}
		if isStructSchema(&target) {
			return specRefName(s.Ref)
		}
		if len(target.Enum) > 0 {
			return specRefName(s.Ref) // a named string type with an enum (Role)
		}
		return scalarExpectation(t, &target)
	}
	types := specTypes(s)
	if len(types) == 0 {
		return "any" // an empty schema: DriftField.committed/live are any JSON
	}
	if len(types) == 1 && types[0] == "array" {
		return "[]" + expectGoType(t, schemas, s.Items, ctx)
	}
	bases, nullable := specBases(s)
	if len(bases) != 1 {
		t.Fatalf("dto: %s: cannot reduce type list %v", ctx, types)
	}
	var expr string
	switch bases[0] {
	case "string":
		expr = "string"
	case "integer":
		expr = "int64"
	case "boolean":
		expr = "bool"
	case "number":
		expr = "float64"
	case "object":
		if len(s.Properties) > 0 {
			expr = ctx // an inline object becomes a named struct
		} else if _, listForm := s.Type.([]any); listForm {
			expr = "any" // `["object", "null"]` with no properties: free-form (AuditEntry.before)
		} else {
			// Bare `type: object` with no properties is a free-for-all map (ConfigEnv
			// .values, ContainerStatus.probes) — the generator's map branch, while the list
			// form resolves "object" as a string and lands on any.
			expr = "map[string]any"
		}
	default:
		t.Fatalf("dto: %s: unknown type %q", ctx, bases[0])
	}
	if nullable {
		return "*" + expr
	}
	return expr
}

// scalarExpectation is the expression for a bare scalar schema (a `$ref` target or an inline one).
func scalarExpectation(t *testing.T, s *specSchema) string {
	t.Helper()
	bases, _ := specBases(s)
	if len(bases) != 1 {
		t.Fatalf("dto: scalar expectation: type list %v", s.Type)
	}
	switch bases[0] {
	case "string":
		return "string"
	case "integer":
		return "int64"
	case "boolean":
		return "bool"
	case "number":
		return "float64"
	}
	t.Fatalf("dto: scalar expectation: unknown type %q", bases[0])
	return ""
}

// expectedField is one property of a schema as the document declares it.
type expectedField struct {
	name     string // JSON name
	typ      string // expected Go type expression
	required bool   // in the schema's `required` list
}

// expectFields derives the full field set of `s`: its own properties plus the fields promoted
// from its $ref allOf members (SessionSummary inside SessionDetail, WsFrame inside the Ws*Frames).
// Own/inline fields shadow promoted ones exactly as Go embedding does.
func expectFields(t *testing.T, schemas map[string]specSchema, s *specSchema, ctx string) map[string]expectedField {
	t.Helper()
	out := map[string]expectedField{}
	for _, sub := range s.AllOf {
		if sub.Ref == "" {
			continue
		}
		parent, ok := schemas[specRefName(sub.Ref)]
		if !ok {
			t.Fatalf("dto: %s: allOf $ref to unknown schema %q", ctx, sub.Ref)
		}
		for _, f := range expectFields(t, schemas, &parent, specRefName(sub.Ref)) {
			out[f.name] = f
		}
	}
	own := map[string]yaml.Node{}
	for k, n := range s.Properties {
		own[k] = n
	}
	for _, sub := range s.AllOf {
		if sub.Ref != "" {
			continue
		}
		for k, n := range sub.Properties {
			own[k] = n
		}
	}
	req := map[string]bool{}
	for _, r := range s.Required {
		req[r] = true
	}
	for key, node := range own {
		ps := propSchema(t, key, node)
		if ps == nil {
			continue
		}
		out[key] = expectedField{
			name:     key,
			typ:      expectGoType(t, schemas, ps, childName(ctx, key)),
			required: req[key],
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// The Go name side: the same name the generator computes, so expected child-type
// names (ContainerStatusRestarts, ConnectResponseSSH, ErrorDetail, …) are
// derived rather than restated.
// ---------------------------------------------------------------------------

// initialisms — the generator's table, applied to the camel-case parts of a key.
var initialisms = map[string]string{
	"id": "ID", "ip": "IP", "url": "URL", "uri": "URI", "api": "API", "cpu": "CPU",
	"ssh": "SSH", "ws": "WS", "tls": "TLS", "pvc": "PVC", "ttl": "TTL", "etag": "ETag",
	"http": "HTTP", "https": "HTTPS", "uid": "UID", "os": "OS", "k8s": "K8s",
	"json": "JSON", "yaml": "YAML", "oidc": "OIDC", "rbac": "RBAC", "csi": "CSI",
	"ns": "NS", "qos": "QoS", "ipv4": "IPv4", "ipv6": "IPv6", "dns": "DNS",
}

// goName is the generator's go_name: `sessionId` -> `SessionID`, `podIP` -> `PodIP`,
// `sshPort` -> `SSHPort`.
func goName(key string) string {
	isLower := func(b byte) bool { return b >= 'a' && b <= 'z' }
	isUpper := func(b byte) bool { return b >= 'A' && b <= 'Z' }
	isDigit := func(b byte) bool { return b >= '0' && b <= '9' }

	var parts []string
	for i := 0; i < len(key); {
		var part string
		switch b := key[i]; {
		case isUpper(b):
			j := i + 1
			for j < len(key) && isUpper(key[j]) {
				j++
			}
			// Emulate Python's alternation `[A-Z]+(?![a-z]) | [A-Z][a-z]*`. When the caps
			// run is followed by a lowercase letter: a run longer than one letter hands its
			// last letter to the next word ("SSHPort" -> SSH, Port); a one-letter run is an
			// ordinary capitalised word and swallows its lowercase tail ("inCluster" ->
			// "in", "Cluster").
			if j < len(key) && isLower(key[j]) {
				if j-i > 1 {
					j--
				} else {
					for j < len(key) && isLower(key[j]) {
						j++
					}
				}
			}
			part = key[i:j]
		case isLower(b):
			j := i + 1
			for j < len(key) && isLower(key[j]) {
				j++
			}
			part = key[i:j]
		case isDigit(b):
			j := i + 1
			for j < len(key) && isDigit(key[j]) {
				j++
			}
			part = key[i:j]
		default:
			i++
			continue
		}
		parts = append(parts, part)
		i += len(part)
	}
	var out strings.Builder
	for _, p := range parts {
		if v, ok := initialisms[strings.ToLower(p)]; ok {
			out.WriteString(v)
			continue
		}
		out.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	name := out.String()
	if name == "" {
		return "Value"
	}
	if !isUpper(name[0]) && !isLower(name[0]) && name[0] != '_' {
		return "V" + name
	}
	return name
}

// childName is the generator's child_name: the name a type generated from a field gets.
// Error.error is the degenerate case — the field that mirrors its parent gets `<Parent>Detail`.
func childName(parent, key string) string {
	field := goName(key)
	if field == parent {
		return parent + "Detail"
	}
	return parent + field
}

// ---------------------------------------------------------------------------
// The reflect side.
// ---------------------------------------------------------------------------

// goTypeExpr renders a reflect type as the comparable expression expectGoType produces.
func goTypeExpr(ty reflect.Type) string {
	switch ty.Kind() {
	case reflect.Pointer:
		return "*" + goTypeExpr(ty.Elem())
	case reflect.Slice:
		return "[]" + goTypeExpr(ty.Elem())
	case reflect.Map:
		return "map[" + goTypeExpr(ty.Key()) + "]" + goTypeExpr(ty.Elem())
	case reflect.Interface:
		return "any"
	case reflect.Struct:
		return ty.Name()
	default:
		if name := ty.Name(); name != "" {
			return name // a defined type like Role
		}
		switch ty.Kind() {
		case reflect.String:
			return "string"
		case reflect.Int64:
			return "int64"
		case reflect.Bool:
			return "bool"
		}
		return ty.String()
	}
}

// goField is one field of a Go struct as the struct declares it.
type goField struct {
	typ      string
	required bool // no `,omitempty` option in the json tag
	depth    int  // 0 = own field, 1+ = promoted through embedding
}

// goStructFields maps every JSON name of `rt` — own and promoted — to its declared type and
// omitempty status. A shallower declaration wins, exactly as Go field shadowing does: the
// Ws*Frames redeclare `type`, shadowing the WsFrame promotion beside them.
func goStructFields(rt reflect.Type) map[string]goField {
	out := map[string]goField{}
	var walk func(rt reflect.Type, depth int)
	walk = func(rt reflect.Type, depth int) {
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				if f.Anonymous && f.Type.Kind() == reflect.Struct {
					walk(f.Type, depth+1)
				}
				continue
			}
			if prev, ok := out[name]; ok && prev.depth <= depth {
				continue
			}
			out[name] = goField{
				typ:      goTypeExpr(f.Type),
				required: !hasJSONOption(opts, "omitempty"),
				depth:    depth,
			}
		}
	}
	walk(rt, 0)
	return out
}

func hasJSONOption(opts, want string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// The table: one row per components.schemas entry. A row the spec has never heard
// of, or a schema with no row, fails the contract.
// ---------------------------------------------------------------------------

type dtoEntry struct {
	name   string
	goType reflect.Type
}

func dtoTypeTable() []dtoEntry {
	return []dtoEntry{
		{"ApiToken", reflect.TypeOf(ApiToken{})},
		{"AuditActor", reflect.TypeOf(AuditActor{})},
		{"AuditEntry", reflect.TypeOf(AuditEntry{})},
		{"AuditListResponse", reflect.TypeOf(AuditListResponse{})},
		{"AuthorizedKey", reflect.TypeOf(AuthorizedKey{})},
		{"AuthorizedKeyRequest", reflect.TypeOf(AuthorizedKeyRequest{})},
		{"AuthorizedKeyResult", reflect.TypeOf(AuthorizedKeyResult{})},
		{"ConfigDiffResponse", reflect.TypeOf(ConfigDiffResponse{})},
		{"ConfigEnvResponse", reflect.TypeOf(ConfigEnvResponse{})},
		{"ConfigFile", reflect.TypeOf(ConfigFile{})},
		{"ConfigFileMount", reflect.TypeOf(ConfigFileMount{})},
		{"ConfigFilesResponse", reflect.TypeOf(ConfigFilesResponse{})},
		{"ConfigEnvWriteRequest", reflect.TypeOf(ConfigEnvWriteRequest{})},
		{"ConfigFileWriteRequest", reflect.TypeOf(ConfigFileWriteRequest{})},
		{"ConfigHistoryResponse", reflect.TypeOf(ConfigHistoryResponse{})},
		{"ConfigRevision", reflect.TypeOf(ConfigRevision{})},
		{"ConfigWriteResult", reflect.TypeOf(ConfigWriteResult{})},
		{"ConnectResponse", reflect.TypeOf(ConnectResponse{})},
		{"ContainerStatus", reflect.TypeOf(ContainerStatus{})},
		{"ContainerStatusResponse", reflect.TypeOf(ContainerStatusResponse{})},
		{"DryRunResponse", reflect.TypeOf(DryRunResponse{})},
		{"DriftField", reflect.TypeOf(DriftField{})},
		{"DriftResponse", reflect.TypeOf(DriftResponse{})},
		{"Duration", reflect.TypeOf(Duration(""))},
		{"Error", reflect.TypeOf(Error{})},
		{"EventList", reflect.TypeOf(EventList{})},
		{"HealthResponse", reflect.TypeOf(HealthResponse{})},
		{"HostKeyRegenerateResult", reflect.TypeOf(HostKeyRegenerateResult{})},
		{"ImageRef", reflect.TypeOf(ImageRef{})},
		{"K8sEvent", reflect.TypeOf(K8sEvent{})},
		{"KeysResponse", reflect.TypeOf(KeysResponse{})},
		{"Lease", reflect.TypeOf(Lease{})},
		{"LeaseListResponse", reflect.TypeOf(LeaseListResponse{})},
		{"LeaseTTLRequest", reflect.TypeOf(LeaseTTLRequest{})},
		{"LeaseWithToken", reflect.TypeOf(LeaseWithToken{})},
		{"LogLine", reflect.TypeOf(LogLine{})},
		{"LogsResponse", reflect.TypeOf(LogsResponse{})},
		{"LoginLocalRequest", reflect.TypeOf(LoginLocalRequest{})},
		{"LoginResult", reflect.TypeOf(LoginResult{})},
		{"MachineCreateRequest", reflect.TypeOf(MachineCreateRequest{})},
		{"MachineOwnerChangeRequest", reflect.TypeOf(MachineOwnerChangeRequest{})},
		{"MachineOwnerResponse", reflect.TypeOf(MachineOwnerResponse{})},
		{"NamespaceGrant", reflect.TypeOf(NamespaceGrant{})},
		{"NamespaceGrantRequest", reflect.TypeOf(NamespaceGrantRequest{})},
		{"NamespaceListResponse", reflect.TypeOf(NamespaceListResponse{})},
		{"OwnerRef", reflect.TypeOf(OwnerRef{})},
		{"QueryResponse", reflect.TypeOf(QueryResponse{})},
		{"Quantity", reflect.TypeOf(Quantity(""))},
		{"Role", reflect.TypeOf(Role(""))},
		{"RoleChangeRequest", reflect.TypeOf(RoleChangeRequest{})},
		{"ResourceUsage", reflect.TypeOf(ResourceUsage{})},
		{"Resources", reflect.TypeOf(Resources{})},
		{"ScaleRequest", reflect.TypeOf(ScaleRequest{})},
		{"SecretRef", reflect.TypeOf(SecretRef{})},
		{"SecretRevealRequest", reflect.TypeOf(SecretRevealRequest{})},
		{"SecretRevealResponse", reflect.TypeOf(SecretRevealResponse{})},
		{"SessionActionResult", reflect.TypeOf(SessionActionResult{})},
		{"SessionConfig", reflect.TypeOf(SessionConfig{})},
		{"SessionCondition", reflect.TypeOf(SessionCondition{})},
		{"SessionDetail", reflect.TypeOf(SessionDetail{})},
		{"SessionList", reflect.TypeOf(SessionList{})},
		{"SessionListConnect", reflect.TypeOf(SessionListConnect{})},
		{"SessionMetricsResponse", reflect.TypeOf(SessionMetricsResponse{})},
		{"SessionPersistence", reflect.TypeOf(SessionPersistence{})},
		{"SessionStats", reflect.TypeOf(SessionStats{})},
		{"SessionSummary", reflect.TypeOf(SessionSummary{})},
		{"SessionVolume", reflect.TypeOf(SessionVolume{})},
		{"Timestamp", reflect.TypeOf(Timestamp(""))},
		{"TerminalSession", reflect.TypeOf(TerminalSession{})},
		{"TerminalSessionList", reflect.TypeOf(TerminalSessionList{})},
		{"TerminalSessionRequest", reflect.TypeOf(TerminalSessionRequest{})},
		{"TokenCreateRequest", reflect.TypeOf(TokenCreateRequest{})},
		{"TokenCreateResult", reflect.TypeOf(TokenCreateResult{})},
		{"TokenListResponse", reflect.TypeOf(TokenListResponse{})},
		{"User", reflect.TypeOf(User{})},
		{"UserListResponse", reflect.TypeOf(UserListResponse{})},
		{"Version", reflect.TypeOf(Version{})},
		{"WsDeltaFrame", reflect.TypeOf(WsDeltaFrame{})},
		{"WsEndFrame", reflect.TypeOf(WsEndFrame{})},
		{"WsErrorFrame", reflect.TypeOf(WsErrorFrame{})},
		{"WsExecFrame", reflect.TypeOf(WsExecFrame{})},
		{"WsExitFrame", reflect.TypeOf(WsExitFrame{})},
		{"WsFrame", reflect.TypeOf(WsFrame{})},
		{"WsHelloFrame", reflect.TypeOf(WsHelloFrame{})},
		{"WsLinesFrame", reflect.TypeOf(WsLinesFrame{})},
		{"WsResizeFrame", reflect.TypeOf(WsResizeFrame{})},
		{"WsSnapshotFrame", reflect.TypeOf(WsSnapshotFrame{})},
		{"WsSubscribeFrame", reflect.TypeOf(WsSubscribeFrame{})},
		{"WsSwitchFrame", reflect.TypeOf(WsSwitchFrame{})},
		{"WsSwitchedFrame", reflect.TypeOf(WsSwitchedFrame{})},
	}
}

// schemaEntries returns the table as a name-keyed map.
func schemaEntries() map[string]dtoEntry {
	out := make(map[string]dtoEntry, 128)
	for _, e := range dtoTypeTable() {
		out[e.name] = e
	}
	return out
}

// ---------------------------------------------------------------------------
// The checks.
// ---------------------------------------------------------------------------

// TestSpecSchemaSetMatchesTable pins the two lists to each other: every schema in the document
// has exactly one Go type, and no Go type exists that the document never declared.
func TestSpecSchemaSetMatchesTable(t *testing.T) {
	doc := loadSpec(t)
	table := schemaEntries()
	for _, name := range sortedKeys(doc.Components.Schemas) {
		if _, ok := table[name]; !ok {
			t.Errorf("spec schema %q has no dto table entry — the contract gained a type the tests never learned about", name)
		}
	}
	for name := range table {
		if _, ok := doc.Components.Schemas[name]; !ok {
			t.Errorf("dto table entry %q is not a components.schemas entry — a hand-written type with no spec behind it", name)
		}
	}
}

// TestDTOTypeContract is the per-schema comparison: field set, field types, and
// required ⟺ no `,omitempty`.
func TestDTOTypeContract(t *testing.T) {
	doc := loadSpec(t)
	schemas := doc.Components.Schemas
	for _, entry := range dtoTypeTable() {
		schema, ok := schemas[entry.name]
		if !ok {
			continue // reported by TestSpecSchemaSetMatchesTable
		}
		t.Run(entry.name, func(t *testing.T) {
			switch {
			case isAliasSchema(&schema):
				// allOf: [$ref] — the LeaseWithToken shape: a Go type *alias*, so the
				// reflect type must be identical to the target's, not a distinct
				// definition. The target's own row above is the reference.
				targetName := specRefName(schema.AllOf[0].Ref)
				if target, ok := schemas[targetName]; ok && isStructSchema(&target) && !isAliasSchema(&target) {
					want := schemaEntries()[targetName].goType
					if entry.goType != want {
						t.Errorf("%s: allOf alias — expected the target type %s, got %s (a defined type instead of an alias)",
							entry.name, want, entry.goType)
					}
				} else {
					t.Fatalf("%s: allOf alias to unknown or non-struct schema %q", entry.name, targetName)
				}
			case isStructSchema(&schema):
				checkStructContract(t, schemas, &schema, entry)
			case len(schema.Enum) > 0:
				checkEnumContract(t, &schema, entry)
			default:
				want := expectGoType(t, schemas, &schema, entry.name)
				if got := goTypeExpr(entry.goType); got != want {
					t.Errorf("%s: schema type %v — expected Go type %q, got %q", entry.name, schema.Type, want, got)
				}
			}
		})
	}
}

// isAliasSchema is the allOf: [$ref] form — one member, a $ref, nothing inline.
func isAliasSchema(s *specSchema) bool {
	if len(s.AllOf) != 1 || s.AllOf[0].Ref == "" {
		return false
	}
	for _, sub := range s.AllOf {
		if sub.Ref == "" && isStructSchema(&sub) {
			return false
		}
	}
	return !isStructSchema(s)
}

// unionNames is the sorted union of the two field maps' keys.
func unionNames(want map[string]expectedField, got map[string]goField) []string {
	seen := make(map[string]bool, len(want)+len(got))
	var out []string
	for k := range want {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for k := range got {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// checkStructContract compares the derived field set with the struct's declared fields.
func checkStructContract(t *testing.T, schemas map[string]specSchema, s *specSchema, entry dtoEntry) {
	t.Helper()
	want := expectFields(t, schemas, s, entry.name)
	got := goStructFields(entry.goType)

	var problems []string
	for _, name := range unionNames(want, got) {
		w, inWant := want[name]
		g, inGot := got[name]
		switch {
		case inWant && !inGot:
			problems = append(problems, fmt.Sprintf("spec declares %q but the struct has no such field", w.name))
		case !inWant && inGot:
			problems = append(problems, fmt.Sprintf("struct declares %q (type %s) but the spec has no such property", g.typ, name))
		default:
			if g.typ != w.typ {
				problems = append(problems, fmt.Sprintf("%q: spec says Go type %s, struct declares %s", w.name, w.typ, g.typ))
			}
			if g.required != w.required {
				if w.required {
					problems = append(problems, fmt.Sprintf("%q: required by the spec but tagged `,omitempty` — drops off the wire when it holds its zero value", w.name))
				} else {
					problems = append(problems, fmt.Sprintf("%q: optional in the spec but missing `,omitempty` — always on the wire", w.name))
				}
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Errorf("%s diverges from api/openapi.yaml:\n\t%s", entry.name, strings.Join(problems, "\n\t"))
	}
}

// checkEnumContract is the Role shape: a defined string type whose constants must be exactly the
// spec's enum values.
func checkEnumContract(t *testing.T, s *specSchema, entry dtoEntry) {
	t.Helper()
	if entry.goType.Kind() != reflect.String || entry.goType.Name() != entry.name {
		t.Fatalf("%s: expected a defined string type named %s, got %v", entry.name, entry.name, entry.goType)
	}
	consts := enumConstants(entry.name)
	if len(consts) != len(s.Enum) {
		t.Fatalf("%s: spec enum %v has %d values, Go declares %d constants", entry.name, s.Enum, len(s.Enum), len(consts))
	}
	for i, value := range s.Enum {
		if consts[i] != value {
			t.Errorf("%s: enum value %d: spec says %q, Go declares %q", entry.name, i, value, consts[i])
		}
	}
}

// sortedKeys and unionKeys keep failure output deterministic — a map walk alone reshuffles the
// diff on every run.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// enumConstants is the Go side of the Role enum, in the order the spec lists them. reflect cannot
// enumerate constants, so a new enum schema needs a row here — which is the point: the table and
// the document are both sides of the same contract.
func enumConstants(name string) []string {
	switch name {
	case "Role":
		return []string{string(RoleReadOnly), string(RoleMember), string(RoleAdmin)}
	}
	return nil
}
