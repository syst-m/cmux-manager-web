# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

No tagged release exists yet — the first will be cut from the merged wave-1 tree.
Until then this file records the design-set commits and the scaffold as they land.

## [Unreleased]

### Added

- **The M0/M1 design set** (`docs/`): plan, architecture, data flow, UX, design system
  (tokens + the computed categorical palette), API contract, deployment, observability, and the
  static mockups. Drafted for review; M1 is the gate M2+ code must not cross before.
- **Root scaffold** (wave 1, package WP2):
  - `Dockerfile` — multi-stage, `--platform=$BUILDPLATFORM` cross-compile from
    `golang:1.26-alpine` to `gcr.io/distroless/static:nonroot` (uid 65532); version/commit
    ldflags into `internal/version`; extracted verbatim from `docs/deployment.md` §3.
  - `Makefile` — the full target table from `docs/deployment.md` §4; every target mirrors a CI
    step. Targets reading cross-package trees (`web/`, `api/`, `deploy/`) fail loudly on absent
    inputs.
  - `.github/workflows/ci.yml` — build · lint · test · web · manifests · image, per
    `docs/deployment.md` §5; the web job rebuilds and commits back `web/dist` on main.
  - `.github/workflows/release.yml` — tag-triggered: `:vX.Y.Z` + `:latest` to the sandbox
    registry, with the committed license audit attached.
  - `.github/dependabot.yml` (gomod + github-actions) and `.github/renovate.json` (Dockerfile
    digests, `deploy/**`).
  - `.dockerignore`, `.golangci.yml` (v1 schema, pinned to golangci-lint v1.64.8).
  - `scripts/kaniko-build.sh` — image build from inside the sandbox pod (§9.1).
  - `scripts/gen-licenses.py` + `docs/licenses/` — the dependency audit, deterministic output,
    diff-gated by `make licenses-check`.
  - `scripts/check-openapi.py` — duplicate keys, dangling `$ref`s, missing operationIds.
  - `scripts/palette-check.sh` + `scripts/validate_palette.js` — the six-check palette gate
    over `web/src/styles/tokens.css`, both modes.
  - `scripts/render-manifests.py` — `deploy/templates/*.yaml.tmpl` → `deploy/plain-yaml/`.
  - `LICENSE` (Apache-2.0), `README.md`.

[Unreleased]: https://github.com/syst-m/cmux-manager-web/commits/main