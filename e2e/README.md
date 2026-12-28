# e2e — Playwright against the real binary

WP12's layer, re-derived by WP23: a real Chromium driving the real `bin/cmxweb`, against a fixture
cluster whose contents the specs also read directly. It exists for one bug class the other two layers
structurally cannot reach — **a page that renders fine but shows the wrong value** — plus the things
jsdom never checks: that the `go:embed`'d bundle is the one the app serves, that the asset paths
resolve, that the CSS token system survives `vite build`, and that a real `fetch` returns what the
client code expects.

```
e2e/
├── playwright.config.ts     the Playwright config (three projects — `chromium`, WP78's
│                            `chromium-oidc` and WP103's `chromium-tenancy`; 1 worker, 0 retries — the
│                            config's header carries why each of those is a decision, not a default)
├── server.sh                the server harness: build bin/cmxweb, run it on fixtures, wait for /readyz,
│                            and kill the whole process group on every exit path (see "Leaked servers")
├── fake-kube-api.mjs        a Kubernetes API surface: LIST/GET/watch from the fixtures, plus (WP108)
│                            write verbs with an in-memory overlay the watch streams emit, and a
│                            SPDY `pods/exec` bridge to a host tmux server under a PTY
├── fixtures/kube.json       the seed data — pods in two namespaces, ConfigMaps, the auth Secret
│                            (which holds the three local accounts: WP103's member and F114's
│                            read-only one, both beside WP103's admin), the PVCs, and WP108's
│                            `scratchNamespace` — the empty namespace 18 provisions into
├── lib/fixtures.ts          the same data, projected the way the Go handlers project it
├── lib/session.ts           login + API access from a spec (cookie jar, CSRF header, error envelope),
│                            and the single hook that captures the screenshot set
├── lib/screenshots.ts       the tracked artifact set: every page at 1440px and 390px, via E2E_SHOTS=1
├── lib/reap.sh              the leftover reaper (WP47): this checkout's `cmxweb serve` and
│                            `fake-kube-api.mjs` processes and the `/tmp/cmxweb-e2e.*` dirs whose
│                            recorded pid is gone — see "Leaked servers"
├── artifacts/*.png          those images, committed (16 routes × 2 viewports)
├── node_modules             a symlink → ../web/node_modules, tracked on purpose (see "The symlink")
└── journeys/01…19.spec.ts   one file per leg of a day in the life. Two files carry their own project
                             because each reaches for the issuer: 16-oidc-login's `chromium-oidc` and
                             17-tenancy's `chromium-tenancy` (WP103); `chromium` ignores both
```

The coverage this buys, surface by surface, is in **`docs/testing/matrix.md`** — every component and
page in `web/src` with what covers it, and the seven things still uncovered with why.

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
make e2e                          # the whole suite: 70 tests across 19 legs, ~42s once bin/cmxweb is built
make e2e-shots                    # the same run, and refresh e2e/artifacts/ (see "The screenshot set")
npx --prefix web playwright test --config e2e/playwright.config.ts --headed
npx --prefix web playwright test --config e2e/playwright.config.ts 04-machine-detail
npx --prefix web playwright test --config e2e/playwright.config.ts --headed --debug
npx playwright show-report e2e/playwright-report     # the HTML report, after any run
```

In CI the same `make e2e` runs as the `e2e` job in `.github/workflows/ci.yml` (WP23 added it; the
`image` job now needs it). The job's steps are the Makefile's preflight list — `npm ci` from the
committed lockfile, then a **pinned** browser install via `npx --no-install playwright install
--with-deps chromium`, which resolves the `playwright` bin that `web/package.json` pins at 1.66.1
instead of letting `npx` fetch the latest — then `make e2e`. Nothing in CI runs a command the Makefile
lacks, which is the rule the file's header states and the reason the job calls `make` rather than
`playwright test` directly.

Environment:

| Variable | Effect |
|---|---|
| `E2E_PORT` | the port the local-profile `server.sh` binds (default 8090). Moves `baseURL` with it — `e2e/lib/topology.ts` derives every URL from this one value |
| `E2E_AUTH` | the app group's auth mode for a `server.sh` instance: `local` (default — the gated profile the legs log in through the API, and the auth-on server leg 21 fills the login *form* on), `off` (the G4 profile — the app group itself serves unauthenticated; leg 14 fills the form here), or `oidc` (WP78 — the gated profile whose users come from the real issuer). `playwright.config.ts` starts one instance per profile; set it by hand only when running the script alone |
| `E2E_OFF_PORT` | the port the off-profile server binds (default `E2E_PORT` + 1). `make e2e` computes it, probes it free, and exports it — you rarely set it directly |
| `E2E_OFF_BASE_URL` | point a spec's off-profile assertions at an already-running off server instead of the harness's |
| `E2E_OIDC_PORT` | the port the oidc-profile server binds (default `E2E_PORT` + 2). Computed, probed and exported by `make e2e` like the off port |
| `E2E_OIDC_BASE_URL` | point the oidc leg at an already-running oidc server instead of the harness's |
| `E2E_OIDC_ISSUER` | the issuer the oidc profile authenticates against (default `https://10.10.111.140`). Both `server.sh`'s config block and the spec default it identically |
| `E2E_OIDC_REDIRECT_BASE` | the redirect base the issuer accepts for the oidc profile (default `https://10.10.111.144` — the LB origin freeidp's client registration admits) |
| `E2E_OIDC_PASSWORD_FILE` | where the `cmxweb-e2e` fixture user's password file lives (default `~/.secrets-cmux-manager-web-e2e-freeidp-password`, 0600, `password=` / `hash=` lines). Read through this var so the location is configuration; the leg skips, with a printed reason, when it is missing or the issuer is unreachable |
| `E2E_OIDC_CLIENT_SECRET_FILE` | the freeidp client secret file `server.sh` writes into `auth.oidc.client_secret_file` for the oidc profile (default `~/.secrets-cmux-manager-web-oidc-client-secret`, 0600). Only the path is ever echoed |
| `E2E_REUSE_BIN=1` | skip `make build` and run the `bin/cmxweb` already on disk. Fast iteration; CI never sets it, so a stale binary can't be what "passed" |
| `E2E_KEEP_LOGS=1` | keep the scratch dir (server log, fake-API log, generated kubeconfig) instead of `rm -rf`-ing it |
| `E2E_BASE_URL` | point the specs at an already-running server instead of the harness's (the config still starts one unless `reuseExistingServer` finds it) |
| `E2E_SHOTS=1` | capture the tracked screenshot set while running (`make e2e-shots` sets this; see "The screenshot set") |
| `E2E_ARTIFACTS_DIR` | where those images go (default `e2e/artifacts/`) |
| `E2E_CHECK_ONLY=1` | run `server.sh`'s leaked-process check and exit — start nothing, build nothing |
| `E2E_KILL_LEAKED=1` | kill leaked processes the check finds, instead of only reporting them |
| `E2E_LD_LIBRARY_PATH`, `E2E_FONTCONFIG_FILE` | see the rootless section |

### Three servers per run

WP50 gave the harness its second auth profile; WP78 gave it a third. `make e2e` (and Playwright's
`webServer` array) brings up three `server.sh` instances: the **local** profile on `E2E_PORT` — what
every spec navigates through via `baseURL` — the **off** profile on `E2E_OFF_PORT`, the server whose
app group serves the SPA unauthenticated and whose login form a browser can actually fill, and the
**oidc** profile on `E2E_OIDC_PORT`, the server whose users come from the real issuer and which
`16-oidc-login` walks the live authorization-code flow against. The off and oidc instances start
with `E2E_KILL_LEAKED=0` because their pre-start leftover checks run while the earlier servers are
live by design, and the reaper's argv-token match cannot tell the instances apart. All of the URL
derivation lives in `e2e/lib/topology.ts`, which the config and the specs both import, so the two
ends never disagree; the Makefile re-exports `E2E_OFF_PORT` and `E2E_OIDC_PORT` explicitly so its
preflight probe and the config compute the same ports. The full trade-off, including the rejected
single-server mode-switch alternative, is written at the `webServer` block in `playwright.config.ts`.

## What has to be installed

1. **Node + npm** — for `@playwright/test` (pinned in `web/package.json` devDependencies, currently
   `1.66.1`). `cd web && npm ci` (or `npm install`). This is the only Node install the repo needs —
   `e2e/` has no package.json of its own, see the symlink section below.
2. **A Chromium build** — `cd web && npx playwright install chromium`. This downloads to
   `~/.cache/ms-playwright/`; `make e2e` prints the resolved path so a failure names the file it looked for.
3. **Go** — `server.sh` calls `make build`, so the toolchain `go.mod` pins has to be on `PATH`.
4. **Nothing else.** No `web/dist` build step (the embed reads the committed one), no kubeconfig, no
   cluster, no docker.

### The `e2e/node_modules` symlink — and what to do when it dangles

`e2e/node_modules` is not a directory: it is a **tracked symlink** (git mode `120000`) whose content is
the string `../web/node_modules`. The specs live in `e2e/` but resolve `@playwright/test` through `web/`,
and Node's resolution walks up from the importing file — `e2e/lib/session.ts` → `e2e/node_modules` → the
web tree's install. Committing the link is what makes that work on a fresh clone with no extra step, and
`.gitignore`'s `node_modules/` rule does not swallow it (that rule matches directories; a symlink is a
file to git), which the ignore file says out loud so nobody "fixes" it.

Two failure modes are worth naming, because both are fixable in one command:

- **`Cannot find module '@playwright/test'` from a spec, on a fresh clone** — the symlink is fine, its
  target is missing. `web/node_modules` is gitignored, so a clone has `e2e/node_modules ->
  ../web/node_modules` pointing at nothing. Fix: `cd web && npm ci`. (Verify with
  `readlink e2e/node_modules && test -d web/node_modules && echo ok` — a `test -d` on the link itself is
  the check that distinguishes a broken link from a missing target.)
- **The link itself is gone** (a tooling accident, or a merge that deleted it) — recreate it with
  `ln -s ../web/node_modules e2e/node_modules` and commit it. Do not replace it with a real directory or
  with an `e2e/package.json`: the framework deliberately has one dependency set, in `web/`, and the
  Makefile's second preflight check asserts the resolve from there.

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
- kills every process it started on every exit path — normal exit, `exit 1` from a failed check, Ctrl-C,
  SIGTERM — and kills each one's **whole process group**, not just the PID it recorded (see below);
- prints the captured logs when it fails — a failure that doesn't print its log costs a whole extra run
  to reproduce.

### Leaked servers: `set -m`, `kill -- -PID`, and the check that runs on every start

WP12's harness recorded its children's PIDs and killed them. That is not the same as killing what it
started, and WP12's own deleted worktree is the evidence: four processes — the `bash -c` wrapper
Playwright spawns, `server.sh`, `node fake-kube-api.mjs`, and `bin/cmxweb serve` — were still running a
day after the merge. Two separate holes, two separate fixes:

1. **`kill "$pid"` signals one process, never its children.** Fixed with `set -m` (monitor mode), which
   puts every background job in its own process group whose PGID is the job's PID — so
   `kill -- -"$pid"` reaches the whole tree. `kill_job()` in the script does exactly that, with a plain
   `kill "$pid"` fallback for a shell without job control.
2. **`trap … EXIT` cannot fire on SIGKILL** — a signal handler is not runnable for a process that no
   longer exists, so a harness that SIGKILLs the command it started runs no cleanup however well the trap
   is written. WP12 trapped `EXIT INT TERM` and still leaked, which is the proof that trapping more
   signals is not the answer. The fix has to be something the *next* run can do: `server.sh`'s §0 runs
   `pgrep -a -f '[b]in/cmxweb serve|[f]ake-kube-api\.mjs'` before it starts anything and prints every
   match as `LEAKED from an earlier run: <pid> <command line>`. The command line is what makes it
   diagnosable — it carries the checkout path, so a server from a worktree that no longer exists names
   itself. Report-only by default (Playwright's `reuseExistingServer: !CI` makes a warm local server the
   intended state); `E2E_KILL_LEAKED=1` kills what it finds and `E2E_CHECK_ONLY=1` runs the check alone.

Verified on `140462a` by starting the harness, killing it, and diffing `ps`: SIGTERM → 2 processes before,
0 after; SIGKILL → 2 before, 2 after (the hole reproduced), both named by the check, then 0 after
`E2E_KILL_LEAKED=1`.

`fake-kube-api.mjs` exists because `kube.Client.Start()` blocks until every informer syncs, and an informer
syncs only if its LIST succeeds. It answers those LISTs from `fixtures/kube.json` — the same file
`lib/fixtures.ts` reads to know what the pages should show.

WP108 grew it two capabilities the write journeys need (contradiction C6 — both rows' verify clauses
demanded them and the fake had neither):

- **Write verbs.** POST/PUT/DELETE on the collections the write path touches (StatefulSets, Services,
  Namespaces, RoleBindings, pods) mutate an in-memory store seeded from the fixtures, and every write
  **emits to the watch streams** of its (resource, namespace) — the emission is what moves the app's
  informer cache, and a write that persisted silently would leave journey 18's "sees it in the list"
  waiting on a resync. The bodies arrive as client-go's protobuf (the `k8s\0` magic + a
  `runtime.Unknown` envelope — the fake unwraps both), with a JSON fallback for probes. A deleted
  pod whose StatefulSet owner still exists is recreated with the same name, the way a real controller
  recreates it — that is what §4.1's restart promises and what 13's leg reloads behind.
- **A `pods/exec` SPDY bridge.** The fake speaks enough SPDY/3.1 (one shared zlib header stream per
  connection, the fixed v4 channel ids, echoed pings) to carry client-go's exec, and bridges the
  command to a **host tmux server under a PTY** — `script -qec 'tmux …' /dev/null`, because the C6
  measurement settled that a tmux attach through plain pipes produces zero bytes on this box. This
  is what journey 19 types into, reloads, and gets the same tmux-backed session back. It needs
  `tmux` on PATH (server.sh's header says so) and the fake kills its tmux servers on shutdown.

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

## The screenshot set (`e2e/artifacts/`)

WP12's suite produced a pass count and nothing a human could look at: its images went into
`e2e/test-results/`, which is gitignored and exists to debug a failing run. WP23 added a tracked set —
`e2e/artifacts/<route>-desktop.png` and `<route>-mobile.png` for every route the journeys visit (16
routes, 32 images) — so a reviewer can read the as-built UI against `docs/mockups/` without a browser,
and wave 10's UI review has something to diff against.

| | |
|---|---|
| **Widths** | 1440×900 and 390×844 — `docs/design.md`'s two mockup widths, not Playwright's 1280×720 `Desktop Chrome` default. `docs/ux.md` §7's tiers (mobile <768, tablet 768–1023, desktop ≥1024) put 390 in the mobile tier and 1440 in the desktop one |
| **Capture point** | `lib/session.ts`'s `open(page, path)` — every leg already routes through it, so no spec can forget a `page.screenshot()`, and the shot is taken on the fresh load before the test's own clicks mutate the page |
| **Naming** | derived from the route (`/machines/cmux-dev-0/logs` → `machines-cmux-dev-0-logs`), so two legs that open the same page write the same file |
| **On/off** | `E2E_SHOTS=1`, i.e. `make e2e-shots`. `make e2e` writes nothing tracked |

Why opt-in, since that is the part someone will ask about: the pages render relative times (`relTime` →
"5m ago") that change every minute, so a screenshot taken on every run is a PNG that drifts, and the
tree would be permanently dirty — and `git status --porcelain` being empty after a test run is the
definition-of-done check this repo enforces. Capturing deliberately keeps the artifact reviewable: the
images move when someone decides they should, and the diff shows exactly which pages moved.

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
that state plus the endpoint contract rather than real content (gaps G1–G3 in the matrix).

**One engine, and that is a decision (WP23, extended by WP78).** Two projects are configured —
`chromium` and `chromium-oidc`, split by auth profile, both the same engine — and the
question of Firefox and WebKit is now answered in writing rather than inherited. The short version: the
bug class this layer exists for is "the server served the wrong number", which is engine-independent, and
the app's styling surface is one hand-written stylesheet with no UI kit to have engine-specific bugs in.
WebKit on a Linux runner needs GTK/gstreamer system packages that `playwright install-deps` cannot install
on this repo's dev host (uid 1000, no sudo — the rootless section above), and Firefox would double the CI
install step to re-test CSS. **Mobile coverage comes from the viewport, not the engine**: the artifact set
captures at 390px and `11-attention` asserts the mobile tab bar there. Adding a project later is one entry
in `projects`, and `playwright.config.ts` carries the long form of this argument.

**Deliberately not here:** component-level rendering (vitest is faster and gives better diffs), Go handler
logic (`go test ./...`), and visual regression. The three layers are not redundant — each one's blind spot
is the other's subject.
