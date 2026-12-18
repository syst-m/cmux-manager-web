package api

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/syst-m/cmux-manager-web/web"
)

// spa.go — the two routes api.md's parameter table does not describe, because they are not API calls:
// `/` serves the SPA shell and `/assets/*` serves the bundle (contract 2: `web.Assets()` /
// `web.Index()`, imported and not restyled).
//
// Both go through Deps.Assets / Deps.Index, which default to the web package's functions, so the
// embedded tree is reached through the contract's declared surface rather than a re-derivation of it.
// The mux registers `/` as a rooted subtree, so it is also the SPA fallback — which is correct for a
// client-side route like /sessions/foo and wrong for an unknown /api/v1 path, and handleSPA
// distinguishes the two.

// handleSPA serves the built index.html for `/` and, through the mux's catch-all, for any
// non-API path the SPA wants to route client-side.
func (r *Router) handleSPA(w http.ResponseWriter, req *http.Request) {
	// `/` is the catch-all, so an unregistered /api/... path lands here too. Answering it with the
	// SPA shell would be a 200 full of HTML for a caller that asked for JSON — a 404 in the normal
	// envelope is the honest answer, and it is what makes a typo'd endpoint visible in the metrics.
	if strings.HasPrefix(req.URL.Path, "/api/") {
		notFound(w, req, "route", req.Method+" "+req.URL.Path)
		return
	}
	index, err := r.deps.Index()
	if err != nil {
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "read embedded index: %v", err)
		return
	}
	_ = writeBody(w, req, http.StatusOK, "text/html; charset=utf-8", []byte(index))
}

// handleAssets serves one file out of the embedded bundle for `/assets/*`.
//
// It reads the whole file rather than streaming it: the vite bundle is a handful of files in the
// megabyte range, and fs.ReadFile works for any fs.FS while http.ServeContent needs a ReadSeeker the
// interface does not promise. The ETag comes from the bytes, so an asset that has not changed costs a
// 304 — and because web/vite.config.ts pins filenames without content hashes (deployment.md §5.2),
// `no-store` from writeBody is the right cache posture rather than an immutable year.
func (r *Router) handleAssets(w http.ResponseWriter, req *http.Request) {
	assets, err := r.deps.Assets()
	if err != nil {
		WriteErrorf(w, req, http.StatusInternalServerError, "internal", "open embedded assets: %v", err)
		return
	}
	// The URL mirrors the embed root, so the file name is the path minus its leading slash:
	// /assets/index.css is dist/assets/index.css, and /fonts/x.woff2 would be dist/fonts/x.woff2.
	// Stripping the "/assets/" prefix instead treats the embed as rooted *inside* assets/, where no
	// file lives, and every real asset 404s — which is exactly what the router test now catches.
	name := strings.TrimPrefix(path.Clean(req.URL.Path), "/")
	if name == "" || name == "assets" {
		// /assets/ with no file: the shell is the only sensible answer.
		r.handleSPA(w, req)
		return
	}
	data, err := fs.ReadFile(assets, name)
	if err != nil {
		notFound(w, req, "asset", name)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	_ = writeBody(w, req, http.StatusOK, contentType, data)
}

var _ = web.Assets // documented in the package comment; Deps defaults to these two functions.
