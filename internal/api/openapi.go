package api

import (
	"net/http"
)

// openapi.go — the embedded spec, served from the binary (WP6 contract 1).
//
// The contract says "Serve `api.OpenAPIYAML` at the path api.md specifies", and api.md specified no
// such path: when WP6 wired it up, §2.1's route table held 46 API paths and none of them was the
// document itself (the spec described the API, not its own description). The path is therefore the
// one the repo layout implies — `/api/openapi.yaml`, the file's own name under the api/ directory it
// lives in — and the gap went to the WP6 FOLLOW-UPS. WP40 closed it: the spec now declares the route
// (getOpenAPISpec) and §2.1's table names it alongside the SPA shell.
//
// The bytes come from Deps.OpenAPI, which defaults to api.OpenAPIYAML. They are written verbatim:
// re-marshalling YAML through JSON would be the bug the contract warns about ("do not re-read the file
// at runtime and do not re-marshal it"), and the ETag is derived from the same bytes it serves.
func (r *Router) handleOpenAPI(w http.ResponseWriter, req *http.Request) {
	_ = writeBody(w, req, http.StatusOK, "application/yaml; charset=utf-8", r.deps.OpenAPI)
}
