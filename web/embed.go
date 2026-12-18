// Package web embeds the built SPA. web/ is a Go package by contract: `go build
// ./...` walks it and internal/api imports it — the SPA ships inside the cmxweb
// binary, one image on one port (docs/deployment.md §2).
//
// The embedded tree is the committed vite build in web/dist. The declaration
// uses `all:dist`, not `dist`, so dotfiles are not dropped from the embed.
// Filenames inside dist/ are pinned without content hashes by web/vite.config.ts
// so the committed bundle stays a reviewable diff (docs/deployment.md §5.2).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets returns the built SPA as an fs.FS rooted at the contents of dist/ —
// index.html and assets/ at the top level — ready to be served under / and
// /assets/*.
func Assets() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}

// Index returns the built index.html source. The SPA server reads it and
// rewrites the /assets/*.js|css references before serving.
func Index() (string, error) {
	assets, err := Assets()
	if err != nil {
		return "", err
	}
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
