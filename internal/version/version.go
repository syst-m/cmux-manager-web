// Package version carries the ldflags-injected build identity.
//
// Contract 3 of wave 2 (docs/work-packages/wave2-go-skeleton.md), handed forward from the
// Makefile's build target (WP2, docs/deployment.md §3-4):
//
//	MODULE := github.com/syst-m/cmux-manager-web
//	LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) \
//	           -X $(MODULE)/internal/version.Commit=$(COMMIT)
//
// So the two variables below are declared at exactly that import path, with exactly those names
// and exactly the type `string` — `-X` onto any other type is silently dropped by the linker and
// the binary ships reporting nothing. They are declared without initialisers: the Makefile and
// the Dockerfile are the only writers, which keeps `make build` (git describe --tags --always
// --dirty), the Dockerfile's VERSION/COMMIT build args, and the CI assert on $GITHUB_SHA reading
// the same value through one path.
//
// The same two values are what /api/v1/version returns and what the cmxweb_build_info gauge
// carries as labels (docs/observability.md §1.3) — one source for all three surfaces.
package version

// Version is the build stamp: `git describe --tags --always --dirty` for a local `make build`,
// the OCI VERSION arg in the image, and the release version in the rendered manifests. Not the
// release version per se — the Makefile splits those two roles deliberately (its RELEASE_VERSION
// block): `make build` stamps the binary, `make render` stamps the manifests.
var Version string

// Commit is the full git SHA the binary was built from — never the 7-character short form, which
// `make sha-check` keeps scripts/ from reintroducing.
var Commit string

// Get returns the injected pair. Handlers call this instead of reading the variables so the
// ldflags contract has one accessor to change if M3 needs build time or Go version alongside it.
func Get() (version, commit string) {
	return Version, Commit
}

// String renders the one-line form `cmxweb version (commit)` that `cmxweb version` prints and
// CI greps for the SHA in. An empty Version with a set Commit still prints the commit, so a
// partially-stamped binary is visible rather than blank.
func String() string {
	v, c := Get()
	if v == "" {
		v = "unset"
	}
	if c == "" {
		c = "unknown"
	}
	return "cmxweb " + v + " (" + c + ")"
}
