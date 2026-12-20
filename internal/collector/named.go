package collector

import (
	"context"
	"fmt"
	"time"
)

// named.go is the half of the proxy api.md §4.6 describes — "Named-query wrapper over the
// Prometheus proxy (§11): ?range=1h&step=60s returns per-container CPU/memory series for the session
// detail page's sparklines. Same degrade semantics. The generic /query endpoints are for
// Grafana-style deep queries."
//
// The split between the two files is the split in the spec: prometheus.go answers /api/v1/query and
// /api/v1/query_range (a query string in, a result out), and these methods answer
// /api/v1/sessions/{id}/metrics (a query name and a session in, the same result out).

// NamedExpr renders a named query for a session and returns the PromQL the request would run.
//
// The API layer needs the string itself: data-flow.md §4.7 requires "Every response carries the
// original query string so the UI can render an 'open in Prometheus' link", and a handler that only
// had the name could not build that link. It is the string half of Render's RenderedQuery, for a
// caller that wants the text and not the query.
func (c *Client) NamedExpr(name, session string) (string, error) {
	q, err := c.cfg.Allowlist.Render(name, c.cfg.Namespace, session)
	if err != nil {
		return "", err
	}
	return q.Expr, nil
}

// QueryNamed runs a named query at one instant (the /sessions/{id}/metrics shape, and the instant
// half of §11.1). `at` zero means now.
//
// It hands the rendered query to queryRendered rather than to Query: Query's gate looks caller-supplied
// text up in the template-keyed index, and a rendered expression is not a row in it. The named path
// validates the identity instead — by the name the render carries.
func (c *Client) QueryNamed(ctx context.Context, name, session string, at time.Time) (*Result, error) {
	q, err := c.cfg.Allowlist.Render(name, c.cfg.Namespace, session)
	if err != nil {
		return nil, err
	}
	return c.queryRendered(ctx, q, at)
}

// QueryNamedRange runs a named query over an explicit window, on the same rendered path.
func (c *Client) QueryNamedRange(ctx context.Context, name, session string, start, end time.Time, step time.Duration) (*Result, error) {
	q, err := c.cfg.Allowlist.Render(name, c.cfg.Namespace, session)
	if err != nil {
		return nil, err
	}
	return c.queryRenderedRange(ctx, q, start, end, step)
}

// QueryNamedWindow is api.md §4.6's `?range=1h&step=60s`: the window ends now and stretches back
// `window`. It exists because that is the shape the endpoint takes, and a handler computing
// start/end inline is where a "range" and a "step" quietly stop being the same pair the UI asked for.
func (c *Client) QueryNamedWindow(ctx context.Context, name, session string, window, step time.Duration) (*Result, error) {
	if window <= 0 {
		return nil, fmt.Errorf("collector: window must be positive")
	}
	end := time.Now().UTC()
	return c.QueryNamedRange(ctx, name, session, end.Add(-window), end, step)
}
