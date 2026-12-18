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
