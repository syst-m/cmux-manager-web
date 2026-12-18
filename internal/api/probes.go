package api

import (
	"net/http"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
)

// probes.go — api.md §2.1 row 1 and row 2: the two liveness/readiness paths and their /api/v1
// mirrors, which the spec lists as four separate routes and one handler each.
//
// They are in the open group for the reason architecture.md §3 gives: the image is distroless, so
// liveness has to be HTTP, and kubelet sends no Authorization header. A gated probe is a broken pod —
// it fails closed on every scrape — which is why the open set is a declared list rather than the
// complement of an exclusion list.

// handleHealthz is liveness: "the process is up and answering". It deliberately does not consult
// Kubernetes — a pod whose API server is briefly unreachable is alive, and a liveness probe that
// consults the cluster gets healthy pods restarted during an API outage.
func (r *Router) handleHealthz(w http.ResponseWriter, req *http.Request) {
	_ = writeDTO(w, req, http.StatusOK, dto.HealthResponse{Status: "ok"})
}

// handleReadyz is readiness, and the spec's one condition for it: "/readyz only 200s when informers
// are synced" (the openapi description of HealthResponse.status, matching architecture.md §3's
// "the cache must be the read path"). Before the informers finish their first list, every cached read
// would return an empty namespace, so the honest answer is 503 — and the details name which informers
// are still catching up rather than leaving the operator to guess.
func (r *Router) handleReadyz(w http.ResponseWriter, req *http.Request) {
	if r.deps.Kube == nil || !r.deps.Kube.HasSynced() {
		details := map[string]any{}
		if r.deps.Kube != nil {
			for name, synced := range r.deps.Kube.Synced() {
				details[name] = synced
			}
		}
		WriteError(w, req, http.StatusServiceUnavailable, "not_ready",
			"informer caches have not finished syncing", details)
		return
	}
	_ = writeDTO(w, req, http.StatusOK, dto.HealthResponse{Status: "ok"})
}
