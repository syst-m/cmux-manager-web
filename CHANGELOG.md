# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

A release is cut by bumping the two pins the Makefile carries — `RELEASE_VERSION` and
`CMXW_IMAGE_DIGEST` — re-rendering the five `deploy/plain-yaml/` manifests, and **tagging the
commit that carries them**. `Makefile:427-428` names this file as the release claim that
`make render-check` grades the manifests against, so a version claimed here and not tagged is a
release that never happened; and `.github/workflows/release.yml:20-21` publishes on
`push: tags: ["v*"]`, so an untagged release also publishes nothing.

The first five releases bumped the pins and shipped the images without ever creating the tag —
`v0.1.1`'s own release commit (`c003941`) says "(tag v0.1.1, built from f2a387f by kaniko)"
about a tag that did not exist. The five tags were cut retroactively on 2026-12-22, each pointing
at the commit where the Makefile first carries that version, which is the commit whose built
binary reports it.

## [Unreleased]

### Fixed

- `internal/auth` — **F62** (WP82, `c36bb79`): a §5.2 error body cut on the wire no longer
  reports a code as though the envelope were whole. `tokenRejectedError` now distinguishes four
  outcomes instead of three, and a cut body that did yield a complete `error` member reports the
  code *and* the cut rather than the code alone.
- `internal/auth` — **F67** (WP83, `8e6d0ee`): the salvage walk added at F62's closure ended on
  the first non-string inside any nested value, so `{"meta":{"b":1},"error":"invalid_grant",…`
  salvaged nothing. The invariant is now structural — a token is a member name only at depth 1.
- `deploy/templates/00-rbac.yaml.tmpl` — **F55** (`43f5484`): the Role's "harmless decoration"
  ruling on the `resourceNames` list was true of an unscoped LIST and false of a name-scoped one;
  the template comment now states the real rule and carries the live proof.

### Added

- `web/src/api/client.test-d.ts`, `web/src/test/harness.tsx` — **F26** (`a18dbe9`): the two files
  WP62's own type and route tripwires compile against, which its package ownership list had
  omitted for six waves.
- `docs/work-packages/wave30-token-reject-truncation.md`,
  `docs/work-packages/wave31-salvage-nested-walk.md` — WP82's and WP83's briefs.
- **F66** (filed, not open): `encoding/json`'s `Unmarshal` validates before it fills, so a syntax
  error leaves the struct entirely zero — the "members before the error stay populated" behaviour
  F62 was written against belongs to streaming `Decoder.Decode`. Documented rather than fixed.
- **F64** (open): the e2e OIDC leg's blind spot — it exercises one fixture user, so a second
  identity's mapping is untested. Needs a second fixture user on the shared freeidp instance.

## [v0.1.4] - 2026-12-22

Tagged `c8f5554`; image `sha256:4c198d6b…`, the kaniko build of `9ab05a6`.

### Fixed

- `internal/auth` — **F58** (WP77, merged `d2b4216`): the ES256 verifier checked the DER encoding
  RFC 7518 §4.1.4 forbids and so rejected every token a conformant issuer signed, making
  `/login/callback` answer 500 for every OIDC login while `go test ./...` and `make e2e` were both
  green. Signatures are now verified as the `R || S` form the spec requires.
- `docs/deployment.md` — `ea53ca0`: the embedded manifest copies still said `v0.1.3` after
  `c8f5554` bumped the pins, which broke `make -s lint` with 14 findings. `c8f5554` had bumped the
  Makefile without the docs half; the copy-check gate is what caught it.

## [v0.1.3] - 2026-12-21

Tagged `b31c134`; image `sha256:33ab7e3a…`, the kaniko build of `13c99a9`.

### Fixed

- The pod 401'd an hour after every start — WP57's token-file fix.
- Off-group sessions were not resolvable — WP58's fix.
- `make push-local` printed the render command with `CMXW_IMAGE` and `CMXW_IMAGE_DIGEST` but not
  `CMXW_VERSION`, so the render fell back to the Makefile's stale `RELEASE_VERSION` and put a
  v0.1.3 digest behind a v0.1.2 label. Verified with `make render-check` and no overrides, which
  now reproduces all five committed manifests from the Makefile's own defaults.

## [v0.1.2] - 2026-12-20

Tagged `cc66fa3`; image `sha256:4b1c2d48…`, the kaniko build of `8b9aeeb` (WP32).

### Fixed

- **F-11** — Secrets left the informer set (WP32). The Role scopes Secrets by `resourceNames` and
  a collection LIST is never authorised by a name-scoped rule, so v0.1.1's pod could never pass
  its startup probe; the Deployment kept serving the v0.1.0 pod with a permanently unready v0.1.1
  replica beside it. This is the release that first became Ready.
- The five `deploy/plain-yaml/` manifests re-rendered at v0.1.2.

## [v0.1.1] - 2026-12-20

Tagged `c003941`; image `sha256:83a989d1…`, the kaniko build of `f2a387f`.

### Fixed

- `scripts/kaniko-build.sh` put `subPath` under `volumes[].persistentVolumeClaim`, where the API
  rejects it, so `kubectl` never created the Job — `make push-local` could not build an image at
  all, eight commits after WP25 named the defect. `subPath` now sits on the `volumeMount` and the
  build context is derived from the repo's own path mapped through the PVC instead of a hardcoded
  `dir:///workspace/src` that has no Dockerfile at its root.
- `Makefile`'s `push-local` parsed the digest with a regex requiring whitespace before `sha256:`,
  while kaniko writes `repo@sha256:<hex>` — the build succeeded and the target still exited 2 on
  "no digest parsed". `@` is now an accepted delimiter.

### Added

- WP31's contract deltas, WP30's JWKS verification and the client-secret follow-on, and WP29's
  three §13 sockets.

## [v0.1.0] - 2026-12-18

Tagged `54e2d40`. The first release cut from the merged wave-1 tree.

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
