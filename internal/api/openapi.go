package api

import (
	"net/http"
)

// openapi.go — the embedded spec, served from the binary (WP6 contract 1).
//
// The contract says "Serve `api.OpenAPIYAML` at the path api.md specifies", and api.md specifies no
// such path: §2.1's route table has 46 API paths and none of them is the document itself (the spec
// describes the API, not its own description). The path is therefore the one the repo layout implies —
// `/api/openapi.yaml`, the file's own name under the api/ directory it lives in — and the gap is
// recorded in the WP6 FOLLOW-UPS rather than invented silently.
//
// The bytes come from Deps.OpenAPI, which defaults to api.OpenAPIYAML. They are written verbatim:
// re-marshalling YAML through JSON would be the bug the contract warns about ("do not re-read the file
// at runtime and do not re-marshal it"), and the ETag is derived from the same bytes it serves.
func (r *Router) handleOpenAPI(w http.ResponseWriter, req *http.Request) {
	_ = writeBody(w, req, http.StatusOK, "application/yaml; charset=utf-8", r.deps.OpenAPI)
}
