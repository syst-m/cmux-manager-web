# WP2 — scaffold-root: Dockerfile, Makefile, CI, root docs, scripts

## Goal

Produce the repo's root-level build artifacts. The important fact about this package: **the
Dockerfile, the Makefile, and the CI workflows are already written** — they exist as fenced code
blocks inside `docs/deployment.md`. Your job is to extract them faithfully into real files, not to
redesign them. Rewriting a working spec into your own preferred Makefile style is the failure mode
here.

## You own

- `README.md` (repo root — currently missing; every sibling repo has one)
- `Dockerfile`
- `Makefile`
- `.golangci.yml`
- `.dockerignore`
- `LICENSE` (Apache-2.0)
- `CHANGELOG.md`
- `.github/**` — `workflows/ci.yml`, `workflows/release.yml`, `dependabot.yml`, `renovate.json`
- `scripts/**` — except `scripts/palette-search.mjs`, which exists and is not yours to edit

## You do not touch

- `docs/**` — including `docs/deployment.md`. You are extracting *from* it; do not edit it. If a
  fenced block is malformed or contradicts itself, report it, don't fix it in place.
- `api/**` (WP4), `web/**` (WP5), `deploy/**` (WP3), `cmd/**`, `internal/**` (wave 2).
- `.gitignore` — already written. Read it; note that it deliberately keeps `web/dist/` tracked.

## Read first

1. `docs/deployment.md` §2 Repo layout, **§3 Dockerfile** (the full multi-stage file, including
   the digest-pinning comment block and the `TODO(M2)` note about re-resolving digests),
   **§4 Makefile** (the target list), **§5 CI** (§5.1 `ci.yml`, §5.2 the web job and the
   Dockerfile, §5.3 `release.yml` / `dependabot.yml` / `renovate.json`).
2. `docs/design.md` §7 — specifies `scripts/palette-check.sh` and `scripts/validate_palette.js`,
   and the `make palette-check` target ("six checks, both modes, exit non-zero on FAIL").
3. A sibling repo for house conventions on `.golangci.yml` and `LICENSE` —
   `/home/cmux/workspace/git/pgsql-insights/` and `/home/cmux/workspace/git/freeidp/` are on this
   machine and readable. Match their `.golangci.yml` structure (linter set, settings, exclusions)
   rather than inventing a config from scratch. **Read-only**: do not write anywhere under those
   repos.

## Deliverables

- **`Dockerfile`** — verbatim from deployment.md §3, including all comment lines. The comments are
  load-bearing (they explain why `--platform=$BUILDPLATFORM` avoids QEMU, why `api/` and `web/`
  must both be COPY'd, why distroless forces httpGet probes). Keep the `TODO(M2)` digest block.
- **`Makefile`** — every target from §4, including `build` with the ldflags injection of
  Version/Commit, `lint`, `test`, `palette-check`, `dist-check`, `first-paint-check`, and the
  render-check target for manifests. Targets whose inputs live in another package must still
  exist and must fail loudly rather than silently succeeding when the input is absent.
- **`.dockerignore`** — must **not** exclude `web/dist/` (rule 7: the image build needs no Node
  toolchain because the bundle is a committed artifact). Exclude `docs/`, `.git/`, `node_modules/`,
  `bin/`.
- **`.github/workflows/ci.yml`** — from §5.1, with the jobs §5.1 names. §5.2 explains the two
  halves of the web/dist loop; the workflow must reflect that the image job consumes the committed
  `web/dist` rather than rebuilding it.
- **`.github/workflows/release.yml`**, **`.github/dependabot.yml`**, **`.github/renovate.json`** —
  from §5.3. `pinDigests: true` in renovate.json is required by the Dockerfile's digest comment.
- **`scripts/`** — `gen-licenses.py`, `check-openapi.py`, `kaniko-build.sh` (per deployment.md §2's
  scripts line), plus `palette-check.sh` and `validate_palette.js` from design.md §7.
- **`README.md`** — the repo front page. `docs/README.md` is the docs index and is good source
  material, but the root README is a different document: what the thing is, what it does, how to
  build it (`make build`), how to run it, how to deploy it, and a pointer into `docs/` with the
  reading order. Do not duplicate `docs/README.md` wholesale.
- **`LICENSE`** — Apache-2.0 full text (match the sibling repos' license file).
- **`CHANGELOG.md`** — Keep-a-Changelog format, with a `## [Unreleased]` section describing the
  pre-implementation state honestly. Do not claim a release that has not happened.

## Cross-package dependencies (read, don't create)

Two of your scripts read files that other wave-1 packages are writing right now:

- `scripts/check-openapi.py` validates `api/openapi.yaml` (WP4).
- `scripts/palette-check.sh` extracts hex from `web/src/styles/tokens.css` (WP5).

Both must **skip loudly and non-zero-with-a-message** if their input is missing, and say which
file was absent — never exit 0 on an absent input. A green gate over an absent check proves only
that nothing checked it. In your report, state whether each input existed when you ran it.

## Verification

Run and report real output for each; where a tool is unavailable, say so rather than guessing:

```sh
cd <worktree> && make -n build && make -n lint          # dry-run: proves the Makefile parses
docker build --check . 2>&1 | head -20                   # if docker exists (it does NOT in the
                                                         # cmux pod — report honestly if absent)
python3 -c "import yaml,sys; yaml.safe_load(open('.github/workflows/ci.yml'))" && echo CI_OK
python3 -c "import yaml,sys; yaml.safe_load(open('.github/dependabot.yml'))" && echo DEPS_OK
bash -n scripts/palette-check.sh && bash -n scripts/kaniko-build.sh && echo SH_OK
node --check scripts/validate_palette.js && echo JS_OK
python3 -m py_compile scripts/gen-licenses.py && echo PY_OK
```

Also confirm the Dockerfile's COPY lines name directories that exist in the tree
(`api/`, `web/`, `cmd/`) and list any that don't yet — that is exactly the failure
deployment.md:191-198 warns is invisible to a host `go build`.

## Hand forward

Wave 2's `cmd/cmxweb/main.go` and `internal/version` must agree with the Makefile's ldflags
exactly — quote the ldflags line from your Makefile in your report so wave 2 copies the real
value instead of guessing at `-X main.version=…`.
