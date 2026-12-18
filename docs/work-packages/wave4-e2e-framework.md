# WP12 — the e2e testing framework: Playwright against the real binary, plus the component-coverage matrix

Wave 4. The repo has two test layers today — `go test ./...` and `web/`'s vitest suite (11 page tests,
0 component tests) — and neither of them ever opens a browser. Nothing currently verifies that the
`go:embed`'d `web/dist` served by the Go binary actually renders, that the asset paths resolve, that the
CSS token system survives the build, or that clicking through the app as a user does anything. This
package builds that missing layer.

The other packages in this wave (WP9/10/11 = Go tests, WP13/14 = component tests) are leaf work. This one
is the **seam**: you are the only agent in Wave 4 allowed to touch `web/package.json`, and the framework
you build is the one WP13/14's tests run inside.

## You own

- `web/package.json` — **you are the sole owner of this file in Wave 4.** Add devDependencies as needed
  (`@playwright/test`). Do not add `@testing-library/react` unless you also migrate the harness — the
  existing hand-rolled `web/src/test/harness.tsx` is what the 11 page tests use, and WP13/14 build on it.
- `web/package-lock.json` — follows from the above. Run `npm install` in `web/` and commit the lockfile
  change; do not hand-edit it.
- `e2e/**` — the whole new directory: `playwright.config.ts`, the server harness, the spec files, the
  README.
- `Makefile` — add an `e2e` target (and whatever it shells out to). No other Wave 4 package touches the
  Makefile.
- `docs/testing/matrix.md` — the coverage matrix, described below. This is the deliverable that makes the
  "100% of every UI component" claim checkable rather than asserted.

## You do not touch

- `web/src/**` — not a single file. The harness, the pages, the components and the 11 existing page tests
  belong to the merged tree; WP13 and WP14 own the new component test files. If the harness needs a change
  for Playwright to work, put it in `e2e/` and say so in `FOLLOW-UPS`.
- `web/vite.config.ts` — read it (its `test` block defines what vitest picks up) but do not edit it.
- All Go files, `docs/**` other than `docs/testing/matrix.md`.

## What to build

**1. The browser layer.** `@playwright/test` (npm reports 1.66.1 available; the registry is reachable
from this machine — verified). `npx playwright install chromium` will need to download a browser; if that
download fails in this environment, build the framework so it is *correct and one command away*, prove the
non-browser parts work, and report the download failure explicitly rather than quietly dropping the layer.

**2. The server harness.** Playwright needs a real server to point at. Write `e2e/server.sh` (or
`e2e/server.ts`) that:
- builds `bin/cmxweb` from the current tree,
- runs it with a fixture config — the fake/informer-backed path, not a live cluster — on a free port,
- waits for `/readyz` (or `/healthz`) to answer before handing the URL to Playwright,
- shuts the process down on exit, including on failure.

Use the `webui`/fixture config the repo already ships (`deploy/plain-yaml/10-config.yaml` is the
reference shape; `cmd/cmxweb/config.go`'s `defaultConfig()` is the code one). Seed it with fixture
machines so the dashboard has something to render — an empty dashboard and a broken dashboard look the
same in a screenshot.

**3. The journey specs.** `e2e/journeys/*.spec.ts`, one file per leg of a day in the life, in order:
`01-login` → `02-overview` → `03-machines` → `04-machine-detail` (each of the six tabs) → `05-logs` →
`06-terminal` → `07-config-keys` → `08-secrets` → `09-audit` → `10-settings`. Each spec asserts the leg
rendered *and* that the data it shows matches what the fixture seeded — a page that renders but shows the
wrong number is the bug class this catches that a component test cannot.

**4. `docs/testing/matrix.md`.** One row per UI surface — every one of the 20 `web/src/components/*`,
every one of the 11 pages, plus `App.tsx` and `routes.ts` — with columns for: which test file covers it,
which states of it are covered (default / loading / empty / error / populated), and which journey leg
exercises it. **Every cell must be filled or explicitly marked as a gap with a reason.** This is the
artifact the user's "100% of every UI component that is either user-interactable or presents data" is
judged against, so an empty cell has to be a decision, not an oversight.

**5. `e2e/README.md`** — how to run it, what needs installing, how to add a journey, and what the layer
does and does not catch (jsdom never caught CSS; Playwright does).

## Verification

```sh
cd <worktree>/web && npm install && npm run build && npm run test     # existing suite still green
cd <worktree> && make e2e                                             # the new target
make lint-go && make cover                                            # you touched no Go, so unchanged
```

Report the *actual* output of each. If Playwright cannot install a browser here, say so with the error and
show that `make e2e` fails loudly rather than passing vacuously — a test framework that reports green when
it ran nothing is worse than no framework.
