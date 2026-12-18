# WP4 — apicontract: `api/openapi.yaml`, `api/embed.go`, `go.mod`

## Goal

Turn `docs/api.md` (826 lines, 38 endpoints) into the committed OpenAPI document that
`internal/api` imports, and make `api/` a real Go package. This is the wire contract the whole
product is built against, so fidelity to `api.md` matters more than elegance.

## You own

- `api/openapi.yaml`
- `api/embed.go`
- `go.mod` — **you are this wave's owner of the module file.** `api/embed.go` is a Go file and
  cannot be compiled or vetted without it, so it ships with this package. Wave 2's Go package
  inherits it and adds the `require` block; you declare `module` + `go` only.

## You do not touch

- `cmd/**` and `internal/**` — wave 2. Do not create them, even though `go build ./...` at the
  root would then have nothing to build. Verify `./api/` specifically.
- `web/**` (WP5), `deploy/**` (WP3), `docs/**`, and every root file except `go.mod` (yours) —
  `Dockerfile`/`Makefile`/`.golangci.yml`/.github/scripts belong to WP2.
- `scripts/palette-search.mjs`.

## Read first

1. `docs/api.md` — all of it. The parts you must encode, not just summarise:
   - **§1.1** base path, JSON conventions, versioning · **§1.2** time format · **§1.3** the error
     envelope · **§1.4** pagination · **§1.5** ETag and `If-None-Match` · **§1.6** `?watch=true` ·
     **§1.7** idempotency and `dryRun` · **§1.8** how v1 vs v1.1 is marked.
   - **§2.1 the route-group table** — `open` / `metrics` / `app`. This is the auth model
     (rule 4: three auth policies on one mux), and it must be expressible in the spec, not just
     described in prose.
   - **§3 the endpoint index** — all 38 rows, with each row's Method, Path, Role (`R`/`M`/`A`),
     Group, and Ver. Every row in that table must exist in the spec.
   - **§4–§12** — request/response shapes for the endpoints that have detailed sections.
   - **§13.4 "Spec coverage"** — read this before deciding how the three WebSocket endpoints are
     represented. It states what the spec is expected to cover; do not invent a representation the
     doc already settled.
   - **§15 Open questions** — if an open question blocks you from specifying a schema, implement
     the doc's leaning and record it in FOLLOW-UPS.
2. `docs/architecture.md` §3 Backend layout — for how `internal/api` consumes `api/`.

## Deliverables

- **`api/openapi.yaml`** — OpenAPI 3.1. Requirements:
  - All 38 endpoints from the §3 index present, each carrying its role and its v1/v1.1 marking per
    §1.8's convention.
  - The error envelope from §1.3 as a reusable component (`components.schemas`), referenced by
    every operation's error responses — not re-typed per endpoint.
  - Pagination params from §1.4 as a reusable component on every list endpoint.
  - `securitySchemes` expressing the §2.1 route groups, with each operation assigned its group.
  - Query params, path params, and status codes taken from the detailed §4–§12 sections where they
    exist; from the index's stated purpose where a section doesn't exist.
  - The `dryRun` / idempotency-key parameters from §1.7 on the write operations.
- **`api/embed.go`** — `package api`, `import "embed"`, `//go:embed openapi.yaml`, exporting the
  spec bytes under the name `internal/api` will import. Keep it minimal; it exists to make `api/`
  a Go package (rule 8).
- **`go.mod`** — `module github.com/syst-m/cmux-manager-web` and the `go` directive matching the
  toolchain here (Go 1.26). No `require` block — wave 2 adds the dependencies and will report any
  it needs.

## Fidelity rule

Where `api.md` and your judgement disagree, `api.md` wins. Where `api.md` is silent, prefer the
sibling repos' conventions. Where both are silent, choose the boring option and **list every such
decision in your report** — an agent that designs a contract silently becomes the seam wave 2 has
to redesign.

## Verification

```sh
cd <worktree>
go build ./api/ && echo BUILD_OK          # you own go.mod, so this must work in your worktree
gofmt -l api/                             # must print nothing
go vet ./api/ && echo VET_OK
python3 -c "import yaml;d=yaml.safe_load(open('api/openapi.yaml'));print('OPENAPI',d.get('openapi'));print('PATHS',len(d.get('paths',{})))"
```

Then validate the document against the OpenAPI schema and report which tool you got to run:

```sh
npx -y @apidevtools/swagger-cli validate api/openapi.yaml   # or:
python3 -c "import openapi_spec_validator,sys;openapi_spec_validator.validate_yaml(open('api/openapi.yaml'));print('VALID')"
```

If neither is available offline, say so plainly rather than claiming validation.

**Then prove the count.** Extract every `Method + Path` row from the `docs/api.md` §3 table and
diff it against the operations present in your `paths:`. Report the diff explicitly — a missing
endpoint is the single most likely defect in this package, and the count in your report must come
from the file, not from your intent. Note that `/healthz` and `/api/v1/healthz` (and the
`/readyz` pair) are single rows covering two paths: account for how you represented both.

## Hand forward

The exact Go identifier `internal/api` will use for the spec bytes (e.g. `api.OpenAPIYAML`) and
its type. Quote the `embed.go` declaration verbatim in your report — wave 2 imports it and must not
guess.
