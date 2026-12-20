package collector

// allowlist_test.go — the allowlist half of api.md §11.2. The proxy accepts a query only when
// the string is on the named-query table (observability.md §1.2: "a metric named here and
// queried there is the contract") and the table itself survives the build intact: 37 entries,
// unique names and expressions, every entry parseable, the lease set marked v1.1.
//
// The Render side is the injection boundary — Render substitutes {{.Session}} and {{.Namespace}}
// into raw PromQL, and without the label-value check before substitution, `{"} OR rate(x[5m])`
// turns a parameter into a query. The Validate side is the structural check: 4096 bytes, no
// statement separator, balanced brackets and quotes. Both halves are pinned here so a "tidy-up"
// of queries.go cannot quietly widen the tunnel.

import (
	"strings"
	"testing"
)

// TestDefaultAllowlistTable: the table's shape. The count is load-bearing — the lease queries
// landed on the allowlist in the same wave as the lease package precisely so M3 does not build
// a second gate, and a dropped or added row must be visible here before it ships.
func TestDefaultAllowlistTable(t *testing.T) {
	list := DefaultAllowlist()
	if list == nil {
		t.Fatal("DefaultAllowlist() returned nil — the package doc says it panics; it did")
	}

	names := list.Names()
	if len(names) != 37 || len(namedQueries) != 37 {
		t.Fatalf("the table holds %d entries (DefaultAllowlist: %d), want 37", len(namedQueries), len(names))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("Names() is not sorted at %q/%q", names[i-1], names[i])
		}
	}

	leaseNames, v11 := 0, 0
	for _, q := range namedQueries {
		if q.Name == "" || q.Expr == "" || q.Description == "" {
			t.Errorf("entry %q has an empty name/expr/description", q.Name)
		}
		switch q.Source {
		case SourceApp, SourceCadvisor, SourceKubeStateMetrics:
		default:
			t.Errorf("%q has unknown source %q", q.Name, q.Source)
		}
		switch q.Version {
		case "v1":
		case "v1.1":
			v11++
			if strings.HasPrefix(q.Name, "lease") {
				leaseNames++
			}
		default:
			t.Errorf("%q has version %q, want v1 or v1.1", q.Name, q.Version)
		}
	}
	if v11 != 4 || leaseNames != 4 {
		t.Errorf("v1.1 entries: %d (lease-named: %d), want the 4 lease queries", v11, leaseNames)
	}
}

// TestAllowlistLookups: by name, and by expression with the whitespace differences normalised —
// the request carries whatever spacing the browser's PromQL editor produced.
func TestAllowlistLookups(t *testing.T) {
	list := DefaultAllowlist()

	q, ok := list.Lookup("session_ready")
	if !ok {
		t.Fatal("Lookup(session_ready) missed")
	}
	if q.Expr != `cmxweb_session_ready{namespace="{{.Namespace}}",session="{{.Session}}"}` {
		t.Errorf("session_ready expr changed: %q", q.Expr)
	}
	if _, ok := list.Lookup("session_restarts_total"); ok {
		t.Error("Lookup found a name not on the table")
	}

	tmpl := `sum by (runtime) (cmxweb_session_ready{namespace="{{.Namespace}}"})`
	padded := "  " + strings.ReplaceAll(tmpl, ") ", ")\n  ") + "  "
	q, ok = list.LookupExpr(padded)
	if !ok || q.Name != "sessions_by_runtime" {
		t.Errorf("LookupExpr(whitespace-variant) = (%+v, %v), want sessions_by_runtime", q, ok)
	}
	if _, ok := list.LookupExpr(`sum by (runtime) (cmxweb_session_ready{namespace="x"})`); ok {
		t.Error("a rendered expression matched — membership is over table entries, not arbitrary PromQL")
	}
}

// TestAllowlistBuildErrors: NewAllowlist refuses the table shapes that mean two entries
// disagree — empty name, duplicate name, duplicate expression under different names.
func TestAllowlistBuildErrors(t *testing.T) {
	good := NamedQuery{Name: "q1", Expr: `up{namespace="{{.Namespace}}"}`}
	if _, err := NewAllowlist(); err != nil {
		t.Fatalf("empty allowlist: %v", err)
	}
	if _, err := NewAllowlist(good, NamedQuery{Name: "", Expr: "up"}); err == nil {
		t.Error("an entry with an empty name was accepted")
	}
	if _, err := NewAllowlist(good, NamedQuery{Name: "q1", Expr: "down"}); err == nil {
		t.Error("a duplicate name was accepted")
	}
	if _, err := NewAllowlist(good, NamedQuery{Name: "q2", Expr: `  up{namespace="{{.Namespace}}"}`}); err == nil {
		t.Error("a duplicate expression under another name was accepted")
	}
	if _, err := NewAllowlist(NamedQuery{Name: "q3", Expr: `sum(rate(`}); err == nil {
		t.Error("an unparseable template was accepted")
	}
}

// TestAllowlistRender: the happy path is the exact string observability.md §3.1's panel reads,
// and the unhappy path is the injection the label-value check exists to stop — braces, quotes
// and a rate() smuggled through the session parameter, refused before substitution.
func TestAllowlistRender(t *testing.T) {
	list := DefaultAllowlist()

	out, err := list.Render("session_ready", "ade-sandbox", "cmux-dev-0")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if want := `cmxweb_session_ready{namespace="ade-sandbox",session="cmux-dev-0"}`; out.Expr != want {
		t.Errorf("Render = %q\nwant     %q", out.Expr, want)
	}
	if out.Name != "session_ready" {
		t.Errorf("Render carried the name %q, want %q — the rendered value has to remember where it came from",
			out.Name, "session_ready")
	}

	// An expression needing only the namespace is validated for the namespace alone.
	out, err = list.Render("build_info", "ade-sandbox", "anything goes!")
	if err != nil {
		t.Fatalf("Render(build_info): %v", err)
	}
	if out.Expr != "cmxweb_build_info" {
		t.Errorf("build_info rendered %q", out.Expr)
	}

	if _, err := list.Render("not_on_the_table", "ns", "s"); err == nil || !IsAllowlisted(err) {
		t.Errorf("Render of an unlisted name: (%v), want the allowlist sentinel", err)
	}

	// The injections.
	for _, args := range [][3]string{
		{"ade-sandbox", "cmux-dev-0"}, // control: valid
		{"ade-sandbox", `cmux-dev-0"}} OR rate(injected[5m])}) //`},
		{`x",session="y"} OR rate(injected[5m])}) //`, "cmux-dev-0"},
		{"", "cmux-dev-0"},
		{strings.Repeat("a", 64), "cmux-dev-0"}, // 64 characters: past the 63-char cap
	} {
		out, err := list.Render("session_ready", args[0], args[1])
		if args[0] == "ade-sandbox" && args[1] == "cmux-dev-0" {
			if err != nil || out.Expr == "" {
				t.Fatalf("control render failed: (%q, %v)", out.Expr, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("Render(%q, %q) produced %q — the injection went through", args[0], args[1], out.Expr)
		}
	}
}

// TestAllowlistValidate: the gate Query runs before any HTTP. Empty, non-member, and the
// structural bound — a 4096-byte ceiling that also bounds the query metric label.
func TestAllowlistValidate(t *testing.T) {
	list := DefaultAllowlist()

	if err := list.Validate(tmplOf("sessions_ready_total")); err != nil {
		t.Errorf("Validate of the raw table expression: %v", err)
	}
	if err := list.Validate("  " + tmplOf("sessions_ready_total") + " "); err != nil {
		t.Errorf("Validate of the padded expression: %v", err)
	}
	if err := list.Validate("rate(nope_total[5m])"); !IsAllowlisted(err) {
		t.Errorf("Validate of a foreign query: %v, want the allowlist sentinel", err)
	}
	if err := list.Validate(""); !IsAllowlisted(err) {
		t.Errorf("Validate(\"\"): %v, want the allowlist sentinel", err)
	}

	// The structural check itself — validateExpr is the parse half, exercised directly because
	// Validate only reaches it for members of the (already-safe) table.
	for _, bad := range []string{
		"",
		strings.Repeat("x", 4097),
		`up; rate(x[5m])`,
		"up\n+ 1",
		`sum(rate(`,
		`)}`,
		`up{namespace="x}`,
	} {
		if err := validateExpr(bad); err == nil {
			t.Errorf("validateExpr accepted a malformed expression (%d bytes): %q…", len(bad), bad[:min(len(bad), 24)])
		}
	}
	if err := validateExpr(tmplOf("sessions_ready_total")); err != nil {
		t.Errorf("validateExpr rejected a good expression: %v", err)
	}
}

// TestAllowlistRenderThenValidate is WP37's reproduction, and it is the test the two above could
// not be. Render substitutes {{.Namespace}} and {{.Session}} into the template, and what it returns
// is therefore a *different string* from the one byExpr is keyed on: the index is built from the
// unrendered template. So a templated entry has to be validated after Render, never on the
// template — and the template is the one form that always passed. A test that used it graded the
// bug green (prometheus_test.go's fixtures passed raw template strings to Query until WP37, which
// is why 37 entries of table coverage never caught this).
//
// Two halves, both required: every entry must survive Render → validation, and non-member text must
// still be refused. The second half is what stops the fix from widening §11.2's tunnel.
func TestAllowlistRenderThenValidate(t *testing.T) {
	list := DefaultAllowlist()
	const ns, session = "ade-sandbox", "cmux-dev-0"

	templated := 0
	for _, q := range namedQueries {
		rendered, err := list.Render(q.Name, ns, session)
		if err != nil {
			t.Fatalf("Render(%q, %q, %q): %v", q.Name, ns, session, err)
		}
		if rendered.Name != q.Name {
			t.Errorf("Render(%q) carried the name %q", q.Name, rendered.Name)
		}
		if rendered.Expr != q.Expr {
			templated++
		}
		if err := list.ValidateNamed(rendered); err != nil {
			t.Errorf("ValidateNamed(Render(%q)) failed: %v — rendered as %q", q.Name, err, truncate(rendered.Expr, 72))
		}
		// The asymmetry that is the defect's shape: the arbitrary-text gate still misses a rendered
		// template, because byExpr holds templates. /stats and /metrics used to arrive here, and
		// after WP37 nothing should.
		if rendered.Expr != q.Expr {
			if err := list.Validate(rendered.Expr); !IsAllowlisted(err) {
				t.Errorf("Validate(%q) passed: a rendered template must not be a row in byExpr — "+
					"the two gates have stopped being the same check", truncate(rendered.Expr, 72))
			}
		}
	}
	if templated == 0 {
		t.Fatal("not one entry changed under Render: the table has no templates, so this proves nothing")
	}
	t.Logf("%d of %d entries are templated — the rest are the vacuous control the template form always passed",
		templated, len(namedQueries))
}

// TestAllowlistRejectsRenderedLookalikes: §11.2's half. The named path stops re-deriving
// membership from text; the arbitrary path (/api/v1/query) must not start accepting it. A
// rendered-looking query is still text, and text is legal only by being on the table.
func TestAllowlistRejectsRenderedLookalikes(t *testing.T) {
	list := DefaultAllowlist()

	control, err := list.Render("session_ready", "ade-sandbox", "cmux-dev-0")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	other, err := list.Render("session_ready", "kube-system", "cmux-dev-0")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if control.Expr == other.Expr {
		t.Fatal("the two renders are the same string; the fixture cannot tell them apart")
	}

	rejects := []struct {
		why  string
		expr string
	}{
		{"a rendered query in another namespace", other.Expr},
		{"a rendered query with the injection smuggled into the tail",
			control.Expr + ` OR rate(injected[5m])`},
		{"the injection on its own", `cmxweb_session_ready{namespace="ade-sandbox",session=""} OR rate(injected[5m])`},
		{"a foreign expression", `rate(nope_total[5m])`},
		{"a bare metric", `up`},
		{"an allowlisted name given as text, without its template", `"session_ready"`},
	}
	for _, r := range rejects {
		if err := list.Validate(r.expr); !IsAllowlisted(err) {
			t.Errorf("Validate(%q) — %s: %v, want the allowlist sentinel", truncate(r.expr, 72), r.why, err)
		}
	}

	// The control the other direction: an untemplated entry is its own template, so the arbitrary
	// path still admits it. Without this the test above could pass on a Validate that rejects
	// everything.
	if err := list.Validate(tmplOf("build_info")); err != nil {
		t.Errorf("Validate(build_info) — an untemplated entry is legal arbitrary text: %v", err)
	}
}

// TestValidateNamedRejects is §11.2's half applied to the *named* path, and it is the mutation the
// reviewer's stub found: `ValidateNamed` with its whole body replaced by `return nil` left the entire
// suite green. The accept direction is covered (TestAllowlistRenderThenValidate) and Validate's
// reject direction is covered (above) — this is the gate the named path actually runs on, refusing a
// query whose *name* is not on the table.
//
// It has to hand over a RenderedQuery a caller assembled. Driving it through QueryNamed cannot reach
// it: named.go renders first, and Render refuses an unknown name before ValidateNamed is ever
// called — which is exactly why TestNamedUnknownName passes with the gate stubbed open. So the
// byName check at allowlist.go has one test behind it and it is this one.
func TestValidateNamedRejects(t *testing.T) {
	list := DefaultAllowlist()

	rejects := []struct {
		why string
		q   RenderedQuery
	}{
		{"a name that is not on the list at all", RenderedQuery{Name: "not_a_name", Expr: `up`}},
		{"no name", RenderedQuery{Name: "", Expr: `up`}},
		{"a listed name and no expression — what an empty render looks like", RenderedQuery{Name: "session_ready"}},
		// The row that separates the two gates: a listed query's own text under a name that is not on
		// the list. Validate admits the text (it is a template, and byExpr holds templates);
		// ValidateNamed must refuse it, because identity is what the named path is checked on.
		{"a name off the list carrying a listed query's own text",
			RenderedQuery{Name: "build_info_renamed", Expr: tmplOf("build_info")}},
		{"a name off the list carrying an oversized expression",
			RenderedQuery{Name: "not_a_name", Expr: strings.Repeat("up", 2049)}},
	}
	for _, r := range rejects {
		if err := list.ValidateNamed(r.q); !IsAllowlisted(err) {
			t.Errorf("ValidateNamed(%q under name %q) — %s: %v, want the allowlist sentinel",
				truncate(r.q.Expr, 48), r.q.Name, r.why, err)
		}
	}

	// The structural half behind the named gate, with a *listed* name so membership cannot be what is
	// being exercised. Without this a mutant that keeps the byName check and drops validateExpr — the
	// obvious refinement of the stub above — survives both tables.
	structural := []RenderedQuery{
		{Name: "session_ready", Expr: strings.Repeat("x", 4097)}, // over the cap
		{Name: "session_ready", Expr: `up; rate(x[5m])`},         // a statement separator
		{Name: "session_ready", Expr: `sum(rate(`},               // unbalanced
	}
	for _, q := range structural {
		if err := list.ValidateNamed(q); err == nil {
			t.Errorf("ValidateNamed(%q under name %q) passed: validateExpr is not running behind the named gate",
				truncate(q.Expr, 48), q.Name)
		}
	}

	// The control: a name on the list with a rendered expression still passes. Without it the table
	// above could pass on a gate that refuses everything.
	rendered, err := list.Render("session_ready", "ade-sandbox", "cmux-dev-0")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := list.ValidateNamed(rendered); err != nil {
		t.Errorf("ValidateNamed(Render(session_ready)): %v, want the named path's own legal query", err)
	}
}

// tmplOf renders a table entry with benign arguments — the template syntax survives, so the
// fixtures elsewhere can quote the raw form.
func tmplOf(name string) string {
	q, _ := DefaultAllowlist().Lookup(name)
	return q.Expr
}

// TestValidLabelValue is the shape the Render guard applies: alphanumerics plus ._- , 1 to 63
// characters — Kubernetes' own label-value character set. Note what it is NOT: a DNS-1123 *name*
// must start and end alphanumeric, but a label *value* need not, so this guard has no
// leading-character check and "-a", "_" and "." pass. WP37's follow-up queue read that as a
// missing check; WP42 kept it, because the property the guard exists for is injection and the
// character set already gives it — neither can smuggle a quote or a brace — while a leading-
// character rule would reject values Kubernetes itself accepts. The test is the record of that
// decision: the good list is the one that would change.
func TestValidLabelValue(t *testing.T) {
	good := []string{"a", "cmux-dev-0", "ade_sandbox", "a.b_c", "Zz9", "-a", "_", ".", strings.Repeat("a", 63)}
	for _, v := range good {
		if !validLabelValue(v) {
			t.Errorf("validLabelValue(%q) = false", v)
		}
	}
	bad := []string{"", strings.Repeat("a", 64), `a"}`, "a b", "a\nb", "a{b", "ünïcode"}
	for _, v := range bad {
		if validLabelValue(v) {
			t.Errorf("validLabelValue(%q) = true", v)
		}
	}
}
