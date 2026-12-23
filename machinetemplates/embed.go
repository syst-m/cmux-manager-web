// Package machinetemplates embeds the M9 machine bundle templates (WP104).
//
// It is a top-level package directory in the exact shape of api/ and web/: a root package in its
// own directory, the payload living inside it, `go build ./...` walking it. The canonical
// templates are D8's — deploy/machine-templates/{cmux,orca}.yaml.tmpl — and they are not
// reachable from here by go:embed by construction: embed patterns are relative to the declaring
// file's directory and may not cross `..`, so a file under deploy/ could declare the embed only
// from inside deploy/, and a file inside internal/ could never reach either tree. The image
// build agrees from the other direction: .dockerignore excludes deploy/ from the context
// entirely (cluster-side input, applied with kubectl), so the payload this package embeds must
// live under the top level anyway — this directory is, and the Dockerfile COPYs it the way it
// COPYs api/ and web/.
//
// So this directory carries a *mirror* of deploy/machine-templates/, and the mirror has the gate
// of its own D8 allowed: internal/kube/machine_test.go reads the canonical tree off disk and
// fails when the mirror drifts in either direction. Edit one, copy the other, commit both — the
// test names the file that moved. scripts/render-manifests.py is deliberately not involved: it
// globs deploy/templates/ only, and this directory's gate is machine_test.go.
//
// These templates are rendered at runtime by internal/kube/machine.go, which substitutes
// __NAME__, __NAMESPACE__, __IMAGE__, __REPLICAS__, __CPU__, __MEMORY__ and __STORAGE__ and
// stamps the result with cmux.io/rendered-from and cmux.io/owner.
package machinetemplates

import (
	"embed"
	"io/fs"
)

//go:embed *.yaml.tmpl
var templates embed.FS

// Templates returns the machine templates as an fs.FS rooted at the template files —
// cmux.yaml.tmpl and orca.yaml.tmpl at the top level. The root is "." because the embed
// pattern carries no directory; the sub is kept so callers of either embed package see the
// same idiom.
func Templates() (fs.FS, error) {
	return fs.Sub(templates, ".")
}
