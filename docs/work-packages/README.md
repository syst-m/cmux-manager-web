# Work packages — rules every package inherits

Read this before your package file. It restates the binding rules verbatim so you do not have to
guess whether opening `docs/` was optional. It is not.

**Project:** `cmux-manager-web` · Go module `github.com/syst-m/cmux-manager-web` · binary `cmxweb`
**Base commit for this wave:** `ece5703`
**Authoritative layout:** `docs/deployment.md` §2 "Repo layout" — the tree there is the contract.

## Non-negotiables

Violating one of these is a failed package, not a style preference.

1. **One binary, one image, one port.** `cmxweb` embeds the built SPA via `go:embed`, so SPA and
   API share an origin and need exactly one LoadBalancer IP.
2. **v1 is stateless.** Everything on screen comes from Kubernetes informers and the Prometheus
   HTTP API. Postgres (via CloudNativePG) arrives in v1.1 and holds only audit log, config
   history, and leases. Do not add a database to v1 code.
3. **The stack is inherited, not chosen.** Go 1.26 + React 19.3 + TypeScript + Vite 8 +
   hand-written CSS tokens + `@visx` + `d3-scale` + `react-router-dom` 7 — exactly what the
   sibling repos `pgsql-insights` and `freeidp` use. **No Tailwind.** No CSS-in-JS. No UI kit.
4. **Auth is a table of route groups, not one middleware.** `/healthz` and `/readyz` are
   *unconditionally* open — distroless has no shell, so probes cannot carry a token. `/metrics` is
   gated separately for the scraper. Everything else requires a session.
5. **`pods/exec` is a write-equivalent permission.** The terminal is role-gated and every exec is
   audited.
6. **Secrets are never returned raw.** Only names, `sha256:` fingerprints, and last-modified. A
   value is fetched only through the explicit, audited reveal endpoint.
7. **`web/dist/` is committed** (with a `!/web/dist/` negation in `.gitignore`) precisely so that
   neither the Dockerfile nor the CI image job needs a Node toolchain.
8. **`api/` and `web/` are Go packages** (`api/embed.go`, `web/embed.go`). `go build ./...` walks
   them and `internal/api` imports both. Omit either directory and the *build* fails, not the runtime.
9. **The house label set** (`docs/deployment.md` §6.1) goes on every manifest, exactly as written.
10. **Verify, don't assert.** Every claim you make in your report must be backed by a command you
    actually ran, with its real output. `cmd; echo EXIT=$?` and `cmd | tail` both hide failures —
    run the command and read it.

## Working rules

- **Work only inside your assigned worktree.** Use absolute paths in every command; the shell's
  working directory resets between calls in some harnesses, and `go build ./...` run in the wrong
  tree describes someone else's code.
- **Touch only the paths in your `You own` list.** If a file you need is owned by someone else and
  is missing, record it in `FOLLOW-UPS` — do not create it, and do not edit it.
- **You may refuse an instruction.** If something in your package is wrong — a path that doesn't
  exist, a spec that contradicts another doc, an instruction that would break rule 3 — say so in
  your report and explain why, rather than implementing it silently. Conceding a bad instruction
  costs more than reporting it.
- **Commit on your branch** with a message describing what you actually produced, ending with:
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`
- **Report** three things: files written, verifications run (command + real output), and
  `FOLLOW-UPS:` — the specific things you knew you were leaving out. Follow-ups are the highest
  signal thing you produce; the next wave is built from them.

## Wave 1 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave1-mockups](wave1-mockups.md) | 4 new files in `docs/mockups/` | fast |
| [wave1-scaffold-root](wave1-scaffold-root.md) | `README.md` `Dockerfile` `Makefile` `.golangci.yml` `.dockerignore` `LICENSE` `CHANGELOG.md` `.github/**` `scripts/**` | fast |
| [wave1-deploy](wave1-deploy.md) | `deploy/**` | fast |
| [wave1-apicontract](wave1-apicontract.md) | `api/openapi.yaml` `api/embed.go` | strong |
| [wave1-web-app](wave1-web-app.md) | `web/**` | strong |

All five own disjoint path sets. Two of them (`api/`, `web/`) are the Go packages that wave 2's
`internal/api` will import, which is why their file names and package clauses are fixed here and
not left to preference.

## Wave 2 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave2-go-skeleton](wave2-go-skeleton.md) | `cmd/cmxweb/main.go` `internal/**` `internal/api/dto/**` `go.mod` `go.sum` `test/**` `docs/licenses/go-dependencies.txt` `go-licenses-report.csv` | strong |
| [wave7-web-fixes](wave7-web-fixes.md) | `web/**` `docs/licenses/web-dependencies.txt` | strong |

Merged as `f7ef748` (WP6) and `5fb3e4c` + `66e650f` (WP7). The two briefs are disjoint by
construction — WP6's forbids it from editing anything under `web/`, WP7's forbids `cmd/**`,
`internal/**` and `go.mod` — with one exception worth knowing about: `docs/licenses/` holds three
generated files and each brief claimed one half, so `go-dependencies.txt` stayed stale after WP6
until `af00246`. It is stale **twice over** if you regenerate only one half, because
`render_web_manifest(lock_path, go_module_count)` prints the *Go* module count into the *npm*
manifest's header — the npm manifest is not purely a function of `web/package-lock.json`.

## Wave 3 packages

| Pkg | Owns | Model |
|---|---|---|
| [wave8-me-endpoint](wave8-me-endpoint.md) | `api/openapi.yaml` `docs/api.md` `internal/auth/routes.go` `internal/api/**` `web/src/api/client.ts` `web/src/api/client.test.ts` `web/dist/**` | strong |

A **seam** wave, not a feature wave. `GET /api/v1/me` is declared by the SPA client and by nothing
else, so closing B1 means editing five files that four earlier packages own — which is exactly the
case the ownership rule exists for. One agent, all five files, one commit.

## Decision log

Things rejected or superseded from `docs/plan.md`, with the reason — so the reasoning outlives the
session that made it.

| Decision | Why |
|---|---|
| **M2 started before the M1 gate closed** | `plan.md:296`: "M1 is the gate. Nothing in M2+ should start before the architecture and the mockups are approved." Asked directly; the answer was *M1 artifacts + M2 scaffold*. Deliberate and recorded, with the M1 artifacts closed in the same session (`ux.md` at `2c631b4`). |
| **`make cover` left red at 5.2% against the 70% gate** | `ci.yml:128` applies M3's coverage gate to M2's tree. WP6's brief defines M2 as scaffold — "M3 is where handlers get real bodies" — and `internal/api` is the only package with a test file, so `kube`, `collector`, `auth`, `lease`, `store`, `logx` and `metrics` are uncovered by definition. Reaching 70% now means testing stub bodies M3 is about to rewrite. Deferred, not gamed. |
| **`make rules-check` not run** | Needs docker via the `PROMTOOL_IMAGE` fallback (`Makefile:275`); this box has no docker. An unrunnable gate, not a failing one — every other gate ran on the merged tree. |
| **`/api/v1/me` added as index row 39, no renumbering** | Inserting it in section order means renumbering 34 index rows *and* 48 `x-index-row:` back-pointers — an ~82-line diff whose only effect is ordering, which also strands every prose "row N" reference in `docs/`. `x-index-row` is a back-pointer, not an ordering constraint. |
| **`docs/mockups/attention-desktop.html` not created** | `ux.md:42` calls Needs attention a first-class screen, and `overview-desktop.html:207`'s `Open inbox →` links at the *mobile* mockup, so the screen has no desktop rendering. Adding a ninth mockup is a design call, not a mechanical fix — reported rather than invented. |
| **Nothing pushed** | No remote is configured. Committing was authorised; pushing was not. |
