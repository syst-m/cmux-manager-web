package api

import (
	"net/http"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/version"
)

// version.go — GET /api/v1/version (api.md §2.1 row 5): the ldflags-injected identity, served so the
// SPA can show "which build am I looking at" and so contract 3 has a runtime proof beyond
// `cmxweb version`.
//
// The handler reads internal/version's two vars through version.Get() rather than formatting them
// itself, which is the same accessor the CLI's `version` subcommand uses — one source for the string
// the Makefile stamps and the string the API returns.

func (r *Router) handleVersion(w http.ResponseWriter, req *http.Request) {
	v, commit := version.Get()
	_ = writeDTO(w, req, http.StatusOK, dto.Version{Version: v, Commit: commit})
}
