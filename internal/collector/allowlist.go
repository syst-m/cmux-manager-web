package collector

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/template"
)

// Source names where a metric comes from — observability.md §3.1's "Metric source" column. It is
// part of the record because the three sources disagree on purpose ("Do not reconcile them in code;
// put them in the same row and let the gap be visible"), so a query's provenance has to survive into
// the response.
type Source string

const (
	// SourceApp is a cmxweb_* family this process exports.
	SourceApp Source = "app"
	// SourceCadvisor is a container metric scraped under job="kubelet" (observability.md §3.1's
	// panels 4 and 5) — not an app metric, and not supposed to be.
	SourceCadvisor Source = "cadvisor"
	// SourceKubeStateMetrics is a kube-state-metrics series (panels 16-18), the cluster's own truth
	// about restarts and phase.
	SourceKubeStateMetrics Source = "kube-state-metrics"
)

// NamedQuery is one entry of the allowlist api.md §11.2 describes: "The proxy validates `query`
// against an allowlist of named queries plus a structural check (promql parse). A naive tunnel
// re-exposes Prometheus's own API — including its admin surface — behind a login form. Allowlisted
// queries are versioned in the spec."
type NamedQuery struct {
	// Name is the identifier the API and the metrics use (`?query=…` carries the rendered Expr, and
	// cmxweb_prometheus_query_duration_seconds{query=…} is labelled per name).
	Name   string
	Source Source
	// Expr is a Go template over {{.Namespace}} and {{.Session}}. A query that needs neither still
	// declares the fields: it is the argument contract, not an accident of one expression.
	Expr string
	// Version is v1 or v1.1 (plan.md's split). A v1.1 query is on the allowlist now so M3 does not
	// have to invent a second gate when leases land.
	Version string
	// Description is the panel this query serves, so a reviewer can trace a query back to the doc
	// row that required it ("the metric named here and queried there is the contract").
	Description string
}

// Allowlist is the set of queries the proxy will run.
type Allowlist struct {
	byName    map[string]NamedQuery
	byExpr    map[string]NamedQuery
	templates map[string]*template.Template
}

// NewAllowlist builds an allowlist from a query set. A duplicate name or expression is an error rather than
// a last-write-wins: two names for one expression is how a dashboard and an endpoint end up
// disagreeing about the same number.
func NewAllowlist(queries ...NamedQuery) (*Allowlist, error) {
	a := &Allowlist{
		byName:    make(map[string]NamedQuery, len(queries)),
		byExpr:    make(map[string]NamedQuery, len(queries)),
		templates: make(map[string]*template.Template, len(queries)),
	}
	for _, q := range queries {
		if q.Name == "" {
			return nil, fmt.Errorf("collector: allowlist entry with empty name")
		}
		if _, dup := a.byName[q.Name]; dup {
			return nil, fmt.Errorf("collector: duplicate allowlist query %q", q.Name)
		}
		if err := validateExpr(q.Expr); err != nil {
			return nil, fmt.Errorf("collector: allowlist query %q: %w", q.Name, err)
		}
		tmpl, err := template.New(q.Name).Parse(q.Expr)
		if err != nil {
			return nil, fmt.Errorf("collector: allowlist query %q template: %w", q.Name, err)
		}
		expr := normalizeExpr(q.Expr)
		if prev, dup := a.byExpr[expr]; dup {
			return nil, fmt.Errorf("collector: allowlist queries %q and %q have the same expression", prev.Name, q.Name)
		}
		a.byName[q.Name] = q
		a.byExpr[expr] = q
		a.templates[q.Name] = tmpl
	}
	return a, nil
}

// Lookup finds a query by name.
func (a *Allowlist) Lookup(name string) (NamedQuery, bool) {
	q, ok := a.byName[name]
	return q, ok
}

// LookupExpr finds a query by its PromQL — the check api.md §11.2's first half is: the request
// carries a query string, and membership in the allowlist is what makes it legal.
func (a *Allowlist) LookupExpr(expr string) (NamedQuery, bool) {
	q, ok := a.byExpr[normalizeExpr(expr)]
	return q, ok
}

// Names returns every allowlisted query name, sorted.
func (a *Allowlist) Names() []string {
	names := make([]string, 0, len(a.byName))
	for name := range a.byName {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RenderedQuery is a query the allowlist itself produced: the expression with {{.Namespace}} and
// {{.Session}} substituted, and the name it was rendered from.
//
// It is a type rather than a bare string because the fact it carries cannot be recovered from the
// text. Render substitutes the arguments, so the result is not the template — and `byExpr` is keyed
// on the template. A rendered query therefore has no row in that index *by construction*, and
// Validate's membership test can never succeed on one. A string could not tell the two kinds of
// query apart at a call site: caller text from /api/v1/query, which api.md §11.2 makes legal by
// membership, and the collector's own output, which is legal because its name is on the list.
// Running the second through the first is what made /stats and /metrics answer 422 until WP37.
type RenderedQuery struct {
	// Name is the allowlist entry this was rendered from.
	Name string
	// Expr is the rendered PromQL — what goes to Prometheus, and what the API echoes back so the
	// UI can build its "open in Prometheus" link.
	Expr string
}

// Render fills a named query's template with the namespace and session it applies to and returns
// the result as a RenderedQuery: allowlisted by its name, its arguments checked below.
//
// The arguments are validated before substitution, not after: an unvalidated session name is how
// `{"} OR rate(x[5m])` turns a parameter into a query, and the label-value pattern below is
// Kubernetes' own (cited to api.md §1.4 here until WP42 found §1.4 to be Pagination). Nothing needs
// to re-check the rendered text against the table afterwards — that is the category error the type
// exists to end.
func (a *Allowlist) Render(name, namespace, session string) (RenderedQuery, error) {
	q, ok := a.byName[name]
	if !ok {
		return RenderedQuery{}, fmt.Errorf("collector: query %q is not on the allowlist: %w", name, ErrNotAllowlisted)
	}
	tmpl, ok := a.templates[name]
	if !ok {
		return RenderedQuery{}, fmt.Errorf("collector: query %q has no compiled template", name)
	}
	args := struct{ Namespace, Session string }{Namespace: namespace, Session: session}
	if strings.Contains(q.Expr, "{{.Namespace}}") && !validLabelValue(namespace) {
		return RenderedQuery{}, fmt.Errorf("collector: query %q: invalid namespace %q", name, namespace)
	}
	if strings.Contains(q.Expr, "{{.Session}}") && !validLabelValue(session) {
		return RenderedQuery{}, fmt.Errorf("collector: query %q: invalid session %q", name, session)
	}
	var sb strings.Builder
	if err := tmpl.Execute(&sb, args); err != nil {
		return RenderedQuery{}, fmt.Errorf("collector: render query %q: %w", name, err)
	}
	return RenderedQuery{Name: name, Expr: sb.String()}, nil
}

// Validate is api.md §11.2's gate for a query string arriving on /api/v1/query: it must be an
// allowlisted expression, and it must parse.
//
// It is the *arbitrary-text* gate — the caller supplied the string, so membership is the only thing
// that makes it legal. The collector's named path does not come through here; ValidateNamed is its
// gate, and a RenderedQuery must not be run through Validate (WP37: it answered 422).
//
// The allowlist half is exact membership. The parse half is structural here — balanced brackets and
// quotes, no stray semicolons, a length bound — because a real PromQL parser means depending on
// prometheus/prometheus, which is a heavy module for a scaffold. The structural check rejects the
// class of input that matters (a truncated or hand-mangled template), and the allowlist rejects
// everything else: an expression that is not on the list has already failed, however well it parses.
func (a *Allowlist) Validate(query string) error {
	query = strings.TrimSpace(query)
	if query == "" {
		return fmt.Errorf("collector: empty query: %w", ErrNotAllowlisted)
	}
	if _, ok := a.LookupExpr(query); !ok {
		return fmt.Errorf("collector: query %s is not on the allowlist: %w", truncate(query, 128), ErrNotAllowlisted)
	}
	return validateExpr(query)
}

// ValidateNamed is Validate's named twin: the same two halves, but membership is checked by the name
// the render carries rather than by looking the text up in byExpr.
//
// The distinction is the whole of WP37. Validate answers "is this *text* on the allowlist", which is
// the right question for a query a caller typed and the wrong one for a query the allowlist itself
// rendered — byExpr is keyed on the unrendered template, so a substituted expression is not a row in
// it, and every templated named query came back ErrNotAllowlisted and answered 422. Validating by
// name asks the question that has an answer: is `session_ready` on the table? It is.
//
// It re-checks the name Render already checked, and that is deliberate rather than redundant: it is
// what makes the collector's hand-forward contract hold on its own — "a query the collector returns
// was validated by the allowlist" — instead of resting on the Render call one line above it.
func (a *Allowlist) ValidateNamed(q RenderedQuery) error {
	expr := strings.TrimSpace(q.Expr)
	if _, ok := a.byName[q.Name]; !ok {
		return fmt.Errorf("collector: query %q is not on the allowlist: %w", q.Name, ErrNotAllowlisted)
	}
	if expr == "" {
		return fmt.Errorf("collector: query %q rendered empty: %w", q.Name, ErrNotAllowlisted)
	}
	return validateExpr(expr)
}

// ErrNotAllowlisted is the "query is not on the allowlist" sentinel. api.md maps it to a 422
// (`422 Query not on the allowlist / failed promql parse`), which is why it is a distinct error and
// not part of UpstreamError: an unallowlisted query is the client's mistake, not Prometheus's.
var ErrNotAllowlisted = errAllowlisted{}

type errAllowlisted struct{}

func (errAllowlisted) Error() string { return "collector: query not on the allowlist" }

// IsAllowlisted reports whether err is the allowlist rejection.
func IsAllowlisted(err error) bool {
	var target errAllowlisted
	return errors.As(err, &target)
}

// validateExpr is the structural half of the check: brackets and quotes balanced, no semicolon
// (PromQL has no statement separator, so one always means a pasted query), and a length bound that
// keeps a pathological input from becoming a metric label.
func validateExpr(expr string) error {
	if expr == "" {
		return fmt.Errorf("empty expression")
	}
	if len(expr) > 4096 {
		return fmt.Errorf("expression longer than 4096 bytes")
	}
	if strings.ContainsAny(expr, ";\n") {
		return fmt.Errorf("expression contains a statement separator")
	}
	var depth int
	var quote byte
	for i := 0; i < len(expr); i++ {
		switch c := expr[i]; c {
		case '\'', '"':
			switch {
			case quote == 0:
				quote = c
			case quote == c:
				quote = 0
			}
		case '(', '{', '[':
			if quote == 0 {
				depth++
			}
		case ')', '}', ']':
			if quote == 0 {
				depth--
				if depth < 0 {
					return fmt.Errorf("unbalanced bracket at offset %d", i)
				}
			}
		}
	}
	if quote != 0 {
		return fmt.Errorf("unterminated string literal")
	}
	if depth != 0 {
		return fmt.Errorf("unbalanced brackets")
	}
	return nil
}

// validLabelValue is the guard Render applies to the namespace and session it substitutes into a
// template: the Kubernetes label-value shape — alphanumerics plus `-` `.` `_`, 1-63 characters —
// which is Kubernetes' own IsValidLabelValue character set, ASCII subset.
//
// Two things it is deliberately not.
//
// It is not api.md §1.4's rule. This guard cited §1.4 until WP42 opened §1.4, found Pagination,
// and found that no document in docs/ states a label-value shape at all: the rule came from the
// Kubernetes grammar and the citation was the thing that was wrong, not the rule. The shape stays
// as it is; the sentence that belongs in api.md is handed to the doc owner (§11.2 is where it fits,
// next to the allowlist rule the guard protects).
//
// It has no leading-character rule, and should not grow one. DNS-1123 *names* must begin and end
// alphanumeric; label *values* need not, so `-a`, `_` and `.dev` are legal here exactly as they are
// legal to Kubernetes. The guard's job is injection, and the character set already closes that: it
// admits no quote, brace, space or bracket, so nothing can close a selector and open a new one
// whatever the first character is. A leading-character check would reject values Kubernetes accepts
// and buy nothing the set does not.
//
// It does reject what Kubernetes allows — any UTF-8 up to 63 characters — on purpose: the arguments
// it guards are ASCII session ids and namespaces, and a multi-byte argument into a PromQL selector
// is not one this proxy has ever been asked for.
func validLabelValue(v string) bool {
	if v == "" || len(v) > 63 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '.', c == '_':
		default:
			return false
		}
	}
	return true
}

// normalizeExpr collapses the whitespace differences that make two identical queries look different
// to a map lookup.
func normalizeExpr(expr string) string {
	return strings.Join(strings.Fields(expr), " ")
}
