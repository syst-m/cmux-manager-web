package api

import (
	"net/http"
	"sync"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// metrics.go — GET /metrics, the Prometheus exposition (api.md §2.1 row 2, observability.md §1.1).
//
// It serves internal/metrics' registry and nothing else: observability.md §1.1's "one mux, three auth
// policies" means one endpoint for the whole surface, and metrics.Registry() is the single registry
// every cmxweb_* family registers itself into at init. The standard Go collectors are not registered
// there, so the endpoint exposes the documented surface rather than a superset of it.
//
// The gate is the metrics group — --auth-metrics, not --auth — so a scrape works with no token while a
// hardened install can still gate it (api.md §2.1). That is a property of the route table, not of this
// handler; the handler only renders.

// metricsHandler is built once: promhttp.HandlerFor returns a fresh handler per call, and building it
// per request would allocate for every scrape. sync.OnceValue gives one instance with no lock on the
// hot path after the first call.
var metricsHandler = sync.OnceValue(func() http.Handler {
	return promhttp.HandlerFor(metrics.Registry(), promhttp.HandlerOpts{
		// A single uncollectable family must not blank the whole endpoint: ContinueOnError skips the
		// broken collector and serves the rest, which is the difference between a partial scrape and a
		// target that looks completely down.
		ErrorHandling: promhttp.ContinueOnError,
	})
})

func (r *Router) handleMetrics(w http.ResponseWriter, req *http.Request) {
	metricsHandler().ServeHTTP(w, req)
}
