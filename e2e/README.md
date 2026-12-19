# e2e — Playwright against the real binary

WP12's layer: a real Chromium driving the real `bin/cmxweb`, against a fixture cluster whose contents the
specs also read directly. It exists for one bug class the other two layers structurally cannot reach —
**a page that renders fine but shows the wrong value** — plus the things jsdom never checks: that the
`go:embed`'d bundle is the one the app serves, that the asset paths resolve, that the CSS token system
survives `vite build`, and that a real `fetch` returns what the client code expects.

```
e2e/
├── playwright.config.ts     the Playwright config (one chromium project, 1 worker, 0 retries)
├── server.sh                the server harness: build bin/cmxweb, run it on fixtures, wait for /readyz
├── fake-kube-api.mjs        a minimal Kubernetes API surface, answering LIST from the fixtures
├── fixtures/kube.json       the seed data — pods, ConfigMaps, the auth Secret, the PVCs
├── lib/fixtures.ts          the same data, projected the way the Go handlers project it
├── lib/session.ts           login + API access from a spec (cookie jar, CSRF header, error envelope)
└── journeys/01…10.spec.ts   one file per leg of a day in the life
```

The coverage this buys, surface by surface, is in **`docs/testing/matrix.md`** — including the eleven
things it does not cover and why.

## Running it

```sh
make e2e                                     # from the repo root — the canonical entry point
# or, equivalently:
cd web && npm run e2e
npx --prefix web playwright test --config e2e/playwright.config.ts
```

All three run the same config. `make e2e` adds a preflight that refuses to run — loudly, naming the
missing input — when `e2e/` is absent, when `@playwright/test` does not resolve from `web/`, or when the
Chromium binary the config points at does not exist. That gate exists because the worst thing a test
framework can do is report green having run nothing: `playwright test` with no browser and no specs exits
0, and so does a suite of zero tests.

Useful invocations:

```sh
make e2e                          # the whole suite (~11s warm, ~40s cold: the Go build dominates)
npx --prefix web playwright test --config e2e/playwright.config.ts --headed
npx --prefix web playwright test --config e2e/playwright.config.ts 04-machine-detail
npx --prefix web playwright test --config e2e/playwright.config.ts --headed --debug
npx playwright show-report e2e/playwright-report     # the HTML report, after any run
```

Environment:

| Variable | Effect |
|---|---|
| `E2E_PORT` | the port `server.sh` binds (default 8090). Moves `baseURL` with it — the config derives both from one value |
| `E2E_REUSE_BIN=1` | skip `make build` and run the `bin/cmxweb` already on disk. Fast iteration; CI never sets it, so a stale binary can't be what "passed" |
| `E2E_KEEP_LOGS=1` | keep the scratch dir (server log, fake-API log, generated kubeconfig) instead of `rm -rf`-ing it |
| `E2E_BASE_URL` | point the specs at an already-running server instead of the harness's (the config still starts one unless `reuseExistingServer` finds it) |
| `E2E_LD_LIBRARY_PATH`, `E2E_FONTCONFIG_FILE` | see the rootless section |

## What has to be installed

1. **Node + npm** — for `@playwright/test` (pinned in `web/package.json` devDependencies, currently
   `1.66.1`). `cd web && npm install`.
2. **A Chromium build** — `cd web && npx playwright install chromium`. This downloads to
   `~/.cache/ms-playwright/`; `make e2e` prints the resolved path so a failure names the file it looked for.
3. **Go** — `server.sh` calls `make build`, so the toolchain `go.mod` pins has to be on `PATH`.
4. **Nothing else.** No `web/dist` build step (the embed reads the committed one), no kubeconfig, no
   cluster, no docker.

### Running on a machine without the GUI packages (containers, CI pods)

On a slim image the downloaded Chromium fails in two stages, and both read as something other than what
they are:

1. **Missing shared libraries** — `chrome-headless-shell: error while loading shared libraries:
   libglib-2.0.so.0 … (exit 127)`. Looks like a broken install; it is a linker path.
2. **No fontconfig configuration** — with the libraries present but no config file, the process renders
   its first frame and aborts: `FATAL:…/SkFontMgr_FontConfigInterface.cpp:163] Not implemented.`, which
   surfaces in every spec as `page.goto: Target page, context or browser has been closed`.

The usual fix, `npx playwright install-deps`, runs `apt` and therefore needs root. On a machine where you
are uid 1000 with no sudo, the alternative used here is a **root-free prefix**: download the `.deb` closure
Chromium needs, extract it with `dpkg-deb -x` into a prefix, and point two variables at it.

```sh
LIBDIR=~/.cache/cmxweb-e2e-libs
# 1. resolve the closure: read the package index, join it against the wanted package list, and
#    refuse to continue if the join resolves fewer paths than it was asked for (a partial closure
#    "succeeds" 129 downloads while writing nothing — that bug cost two attempts here).
# 2. download each path from the Ubuntu pool into $LIBDIR/debs, then:
dpkg-deb -x "$LIBDIR/debs/<pkg>.deb" "$LIBDIR/root"
# 3. Chromium also needs a fontconfig config naming its font dirs. Absolute paths only:
#    fontconfig warns on and ignores $HOME inside <dir>.
```

`playwright.config.ts` picks the prefix up automatically when it exists — `LD_LIBRARY_PATH` gets
`~/.cache/cmxweb-e2e-libs/root/usr/lib/x86_64-linux-gnu`, `FONTCONFIG_FILE` gets
`~/.cache/cmxweb-e2e-libs/fonts.conf` — and sets neither when it does not, so a normal workstation gets
its normal environment. `E2E_LD_LIBRARY_PATH` / `E2E_FONTCONFIG_FILE` override each one individually.
Note that `launchOptions.env` **replaces** the browser's environment rather than extending it, which is
why the config spreads `process.env` into it before adding the two keys.

Two more container necessities, both already in the config: `--no-sandbox` (user namespaces are restricted
in every container, and without the flag launch dies with "No usable sandbox!", which reads like a missing
browser) and `--disable-dev-shm-usage`.

## How the server harness works (`server.sh`)

Playwright's `webServer` points at `server.sh`, not at `vite preview`. The reason is the repo's shape:
`api/embed.go` + `web/embed.go` embed `web/dist/` into `bin/cmxweb`, and `web/dist` is **committed** so
Docker and CI need no Node toolchain. Serving the bundle from a Node server would test a process that is
not the shipped artifact — it cannot catch an asset path the Go handler resolves wrongly, a bundle the
embed dropped, or a fetch that works through vite's dev proxy and not against the real router.

The script's contract, with `make e2e` and with Playwright alike:

- builds `bin/cmxweb` (unless `E2E_REUSE_BIN=1`), and on a build failure prints the compiler's own output
  rather than just exiting 2;
- starts `fake-kube-api.mjs` on **port 0** and reads the URL it prints from a `READY` line — polling, not
  sleeping, because an ephemeral port is only knowable from the process's own output;
- writes a kubeconfig and a config file into a `mktemp -d` scratch dir. The kubeconfig is not optional:
  `kube.Config.RESTConfig()` reads kubeconfig → api → in-cluster in that order, so on any machine that is
  itself inside a cluster an omitted key silently points the informers at *that* cluster. The first run of
  this harness did exactly that — it synced against the pod's own API server, found no
  `cmux-manager-web-auth`, and served an empty dashboard while the fixtures sat unread;
- starts `cmxweb serve`, polls `/readyz` until it returns 200, and only then prints `SERVING <url>`. It
  never exits 0 while not serving, and never serves while not ready;
- kills every child it started on every exit path (including on failure and on Ctrl-C) and prints the
  captured logs when it fails — a failure that doesn't print its log costs a whole extra run to reproduce.

`fake-kube-api.mjs` exists because `kube.Client.Start()` blocks until every informer syncs, and an informer
syncs only if its LIST succeeds. It answers those LISTs from `fixtures/kube.json` — the same file
`lib/fixtures.ts` reads to know what the pages should show.

## The fixture triangle

Three files describe the same cluster, and that redundancy is the whole test strategy:

```
fixtures/kube.json ──served by──> fake-kube-api.mjs ──LISTed by──> the real Go handlers
        │                                                                │
        └──projected by──> lib/fixtures.ts  <──compared against─────────┘
```

`lib/fixtures.ts` is a TypeScript mirror of the Go projections — `humanQuantity`, `parseQuantity`, `gib`,
`relTime`, `initials`, `uiState`, the `omitempty` rules — so a spec can say "this table's seventh column
must read `['', '3', '1', '']`" without hardcoding a string. When the two disagree, the failure names
which side moved: the fixture's projection, or the server's. A component test cannot make that distinction,
because its fixture and its expectation are the same object.

`lib/session.ts` is the auth seam. `logIn()` posts `POST /api/v1/login/local` and the resulting cookie is
what every later request in that context carries — including `page.request`, which shares the browser's
cookie jar. Its `callApi` mirrors `web/src/api/client.ts`'s headers exactly, including the
**`X-Cmxweb: 1` CSRF marker on every write** (`api.md` §2.5): `internal/auth` refuses a cookie-authenticated
write without it, 403 `auth: missing X-Cmxweb header on a cookie-authenticated write`, and a spec that
forgets it gets 403 on every POST while every GET passes.

## Adding a journey

1. Add `e2e/journeys/NN-name.spec.ts`. The number is the order in the day-in-the-life sequence and
   `workers: 1` + `fullyParallel: false` preserve it; add at the end.
2. Import from `../lib/session` (`open`, `logIn`, `apiBody`, `callApi`) and `../lib/fixtures` — never
   retype a value a spec could derive.
3. Assert the **rendered** value and the **endpoint's** value in the same test. `open(page, '/route')` then
   `expect(locator).toHaveText(...)` for the DOM, `apiBody(page, '/api/v1/...')` for the source. A test
   that only checks the DOM cannot tell a wrong projection from a wrong render.
4. Prefer `toHaveText([...])` with one locator per column over looping rows: it asserts a whole column in
   one comparison and the diff shows which cell moved. (`toHaveAttribute` takes a single value, not an
   array, so attribute checks do need a per-element loop.)
5. Document what the leg cannot check, in the file's docblock, and add the row to
   **`docs/testing/matrix.md`** — every cell there is filled or a numbered gap.

## What this layer catches, and what it cannot

**Catches:** the embedded bundle being stale or wrong; asset paths the Go router resolves badly; CSS that
survives `vite build` (the token system's classes are asserted by class name in the journeys); the lazy
`assets/Terminal.js` chunk actually loading; real HTTP status codes, error envelopes and headers; the
query parameters the client builds; the CSRF header; cookie attributes; and any value on screen that
disagrees with the fixture it came from.

**Cannot catch:** anything a fixture cluster cannot produce. The M2 scaffold answers 501 on
`/containers`, `/logs`, `/connect`, `/stats`, `/drift`, `/sessions/{id}/events`, `/sessions/{id}/keys` and
all three websocket routes, so the pages behind them render their pre-data state and the journeys assert
that state plus the endpoint contract rather than real content (gaps G1–G3 in the matrix). It cannot catch
a browser-specific rendering bug either — only the `chromium` project is configured, and adding Firefox or
WebKit is a one-line change in `playwright.config.ts`, not a framework change.

**Deliberately not here:** component-level rendering (vitest is faster and gives better diffs), Go handler
logic (`go test ./...`), and visual regression. The three layers are not redundant — each one's blind spot
is the other's subject.
