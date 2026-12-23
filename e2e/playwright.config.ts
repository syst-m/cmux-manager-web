/**
 * playwright.config.ts — the Playwright layer: WP12's framework, re-derived by WP23.
 *
 * What this config decides, and why each choice is the way it is:
 *
 * - **testDir is `journeys/`, not `web/src`.** The component layer (vitest, 38 files / 291 tests)
 *   lives in web/ and is configured by web/vite.config.ts's `test` block; Playwright owns only e2e/.
 *   The two suites must never pick up each other's files — a vitest `*.test.tsx` is not a Playwright
 *   spec and vice versa, and the file-name patterns already keep them apart (`*.spec.ts` vs
 *   `*.test.tsx`).
 * - **Three webServer entries, three profiles — WP50's topology decision, extended by WP78.** The
 *   config used to start one `server.sh` on one `E2E_PORT`; it now starts three: the local-profile
 *   server on `E2E_PORT`, the off-profile server (`E2E_AUTH=off`) on `E2E_PORT + 1`, and the
 *   oidc-profile server (`E2E_AUTH=oidc`) on `E2E_PORT + 2`. The decision and its rejected
 *   alternative live at the `webServer` block below, which is where the trade was written down.
 * - **One worker, no parallelism — and WP23 kept it that way on purpose.** The reasons stack, and the
 *   config comment now carries them because "we've always done it this way" is not one of them:
 *     - servers are global, not per-worker. `webServer` starts before any worker does — two servers
 *       now, but still global — so this is not a constraint workers create; it is the reason workers
 *       buy nothing here: it is one app's day in the life, told on two auth profiles.
 *     - the suite is a *sequence*. The files are numbered 01…11 as a day in the life (log in, read the
 *       overview, open a machine, read its logs, open a terminal, …) and `fullyParallel: false` is
 *       what makes the numbering mean something. `fullyParallel: true` with `workers: 1` would run
 *       them in file order anyway; the pair is what states the intent.
 *     - shared mutable state behind the reads. Sessions are leased through `lease.dir` and the audit
 *       log accumulates writes; legs 06 and 09 both read what earlier legs wrote. Two workers
 *       interleaving writes makes "the audit log's newest entry is the terminal I just opened" false.
 *     - it is not slow enough to be worth it. The whole suite is ~24s. Parallelising a 24-second suite
 *       that shares one server buys seconds and costs determinism, and WP23 also added per-page
 *       screenshot artifacts (lib/screenshots.ts) whose file names are keyed by route — two workers
 *       opening the same route would race on the same PNG.
 *   The honest version of the trade: with one browser and one worker the suite cannot catch a
 *   concurrency bug in the app (two sessions, two sockets on one machine), and it never will from this
 *   config. That is the app's Go test surface, not this layer's.
 * - **webServer points at server.sh, not at vite.** The brief's argument: web/dist is embedded by
 *   web/embed.go and served by cmd/cmxweb, so `vite preview` would test a Node server that is not the
 *   shipped artifact. server.sh builds the binary, starts it against the fixture cluster, and only
 *   then prints its URL — so Playwright can never run against a half-started server (see server.sh's
 *   contract block for the failure modes it refuses to paper over).
 * - **Only the chromium project exists, and it stays that way.** The argument for adding Firefox and
 *   WebKit is real but it is not this layer's: the app's supported surface is a browser rendering one
 *   hand-written stylesheet (no Tailwind, no UI kit), and the class of bug Playwright catches here is
 *   "the server served the wrong number", which is engine-independent. WebKit on a Linux runner needs
 *   GTK/gstreamer system packages that `playwright install-deps` cannot install on this host (uid 1000,
 *   no sudo — see e2e/README.md), and Firefox would double the CI install time to re-test CSS. Mobile
 *   coverage comes from the **viewport**, not the engine: lib/screenshots.ts captures at
 *   `docs/design.md`'s 390px as well as its 1440px, and 11-attention asserts the mobile tab bar at
 *   390px. Adding a project later is a one-line change to `projects` — which is exactly what WP78
 *   did: the second project, `chromium-oidc`, is the same engine on a different `baseURL`, and it
 *   is a *profile* project, not an engine project, so the engine argument above still holds for
 *   both. Firefox and WebKit remain unpurchased.
 *
 * Nothing here can pass vacuously: if @playwright/test is not installed, `require` fails; if the
 * chromium binary is missing, launch errors with the path it looked for; if the server does not
 * answer, webServer times out with server.sh's own log. `make e2e` checks all three up front and
 * names the missing one before Playwright even starts.
 */

import { defineConfig, devices } from '@playwright/test';
import { existsSync } from 'node:fs';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { BASE_URL, OFF_BASE_URL, OFF_PORT, OIDC_BASE_URL, OIDC_PORT } from './lib/topology';

// PORT, BASE_URL, OFF_PORT, OFF_BASE_URL, OIDC_PORT and OIDC_BASE_URL live in lib/topology.ts: the
// derivation (`E2E_PORT`, the off port defaulting to it + 1, the oidc port to + 2 since WP78)
// stayed single-source, but moved out of this file so the specs read the exact same values the
// webServer entries below are started with. The config used to own the derivation inline; WP50
// moved it so there is exactly one place that computes it.

// Chromium's shared libraries and fonts, for the case where the system has neither.
//
// On a workstation with the distro's GUI packages both lookups resolve to nothing and the launch
// environment is left exactly as it is. In a container without them — the case this package was
// built in, where the user is uid 1000 with no sudo, so `playwright install-deps` cannot run apt —
// the downloaded browser fails in two stages, and both failures read as something other than what
// they are:
//
//   1. launch dies at exec: `chrome-headless-shell: error while loading shared libraries:
//      libglib-2.0.so.0 … (exit 127)` — looks like a broken install, is a missing linker path.
//   2. with the libraries present but no fontconfig config, the process renders its first frame and
//      aborts: `FATAL:…/SkFontMgr_FontConfigInterface.cpp:163] Not implemented.` followed by
//      `page.goto: Target page, context or browser has been closed` in every spec.
//
// Both are answered by the unpacked prefix documented in e2e/README.md ("Running on a machine
// without the GUI packages"): LD_LIBRARY_PATH points at its lib dir, FONTCONFIG_FILE at a config
// that names its font dirs. Neither is set when the prefix is absent, so a normal machine gets the
// normal environment; E2E_LD_LIBRARY_PATH / E2E_FONTCONFIG_FILE override them individually.
//
// launchOptions.env *replaces* the browser's environment rather than extending it, so process.env is
// spread and the two variables are merged into whatever is already there.
const LIB_ROOT = join(homedir(), '.cache', 'cmxweb-e2e-libs');
const LIB_PREFIX = join(LIB_ROOT, 'root', 'usr', 'lib', 'x86_64-linux-gnu');
const extraLibPath = process.env.E2E_LD_LIBRARY_PATH ?? (existsSync(LIB_PREFIX) ? LIB_PREFIX : '');
const fontconfigFile = process.env.E2E_FONTCONFIG_FILE ?? (existsSync(join(LIB_ROOT, 'fonts.conf')) ? join(LIB_ROOT, 'fonts.conf') : '');
const launchEnv: Record<string, string> = Object.fromEntries(
  Object.entries({
    ...process.env,
    ...(extraLibPath ? { LD_LIBRARY_PATH: [extraLibPath, process.env.LD_LIBRARY_PATH].filter(Boolean).join(':') } : {}),
    ...(fontconfigFile ? { FONTCONFIG_FILE: fontconfigFile } : {}),
  }),
);

export default defineConfig({
  testDir: join(__dirname, 'journeys'),
  outputDir: join(__dirname, 'test-results'),

  fullyParallel: false,
  workers: 1,
  // No retries: a flaky e2e run is a bug in this layer, and retrying hides it. CI and local runs
  // behave identically, which is the whole reason the suite is deterministic enough to retry nothing.
  retries: 0,
  forbidOnly: !!process.env.CI,

  reporter: [
    ['list'],
    ['html', { outputFolder: join(__dirname, 'playwright-report'), open: 'never' }],
  ],

  // A page load here is a real Go handler serving a real 345 KB bundle, not a jsdom render.
  timeout: 60_000,
  expect: { timeout: 10_000 },

  use: {
    baseURL: BASE_URL,
    trace: 'retain-on-failure',
    // The failure artifacts (trace/screenshot/video) land in `outputDir` and are gitignored: they exist
    // to debug a red test. The *tracked* images — the ones a reviewer reads — are lib/screenshots.ts's
    // job (e2e/artifacts/, every page at both design widths, opt-in via E2E_SHOTS=1 / `make e2e-shots`).
    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
    // The bundled Chromium needs this wherever user namespaces are restricted — which is every
    // container, including the pod this repo's own CI runs in. Without it launch dies with
    // "No usable sandbox!", and that failure looks like a missing browser rather than a flag.
    launchOptions: { args: ['--no-sandbox', '--disable-dev-shm-usage'], env: launchEnv },
  },

  // Three projects since WP103, and the split is by auth profile and by what a file visits, not by
  // engine. `chromium` keeps the sixteen legs on the local server (the top-level `use.baseURL` still
  // points at it) and testIgnore keeps the two files that reach for the issuer out of it;
  // `chromium-oidc` is the same device profile with a `baseURL` of its own, plus
  // `ignoreHTTPSErrors` — the pages it grades are the ones that stop at the issuer mid-flow, and the
  // issuer's certificate is signed by the freeidp CA this browser's profile does not trust.
  // `chromium-tenancy` (WP103) is the third: the local server it grades is the top-level one, and it
  // carries `ignoreHTTPSErrors` plus `trace: 'off'` for the one test in it that walks the flow.
  // `ignoreHTTPSErrors` on the chromium project would be a quieter version of disabling TLS
  // verification for every leg; scoped to the projects that actually visit the issuer, it covers
  // exactly the legs that navigate there.
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
      // Two files now. `chromium-tenancy` (WP103) took 17 out of this project for the same reason
      // `chromium-oidc` took 16: 17's last test walks the authorization-code flow and so visits the
      // issuer over TLS, and `ignoreHTTPSErrors` is a context setting — so the file that visits the
      // issuer carries it, and the sixteen that do not keep their TLS honestly.
      testIgnore: ['**/16-oidc-login.spec.ts', '**/17-tenancy.spec.ts'],
    },
    // ——— WP103: the tenancy journey's own project ————————————————————————————————
    //
    // The third profile-project, and the cheapest of the three: same engine, same device, the
    // top-level `baseURL` (the local server, which is what the file's subject is) plus the two
    // settings 17-tenancy alone needs.
    //
    // `ignoreHTTPSErrors`, because its OIDC leg stops at the issuer's pages mid-flow and the
    // freeidp CA is not in this browser's profile. `trace: 'off'` for the reason F61 established —
    // the walk posts the 0600 fixture password through `page.request`, so the trace would carry it.
    // Neither setting is worth it for the six API-first tests in the same file; both are worth it for
    // the one test that opens a browser at all, and the project is the unit that can carry them.
    {
      name: 'chromium-tenancy',
      use: { ...devices['Desktop Chrome'], ignoreHTTPSErrors: true, trace: 'off' },
      testMatch: '**/17-tenancy.spec.ts',
    },
    {
      name: 'chromium-oidc',
      use: {
        ...devices['Desktop Chrome'],
        baseURL: OIDC_BASE_URL,
        ignoreHTTPSErrors: true,
        // ——— WP81: the trace's secret half of F61 ————————————————————————————————
        //
        // The top-level `trace: 'retain-on-failure'` is right for the fifteen legs that log in
        // with the checked-in fixture password — a secret in the repo's own fixture files, in
        // every trace they ever wrote. This project's leg reads its password from the 0600 file
        // outside the repo and posts it through `page.request`, and Playwright traced *that*: a
        // red OIDC run's trace.zip carried the value nine times in plaintext — the fill call's
        // entries, the post-fill DOM snapshots, the POST's serialized params, the network record
        // and the request-body resource. Gitignored or not, the artifact's job is to be handed
        // to whoever debugs the failure, so the 0600 mode protected the file on disk and
        // nothing else.
        //
        // The measurement chose the setting. `use.trace` accepts, in 1.66.1, either a mode
        // string or the object `{ mode, snapshots, screenshots, sources, attachments }` — and
        // the object form was tried first: `snapshots: false` switches off both the snapshotter
        // and the HAR tracer (the server's `Tracing.start` guards both under `snapshotDom`), and
        // measured against the fixture value read from the 0600 file at runtime, it took this
        // leg's trace.zip from nine plaintext occurrences to one. The survivor was the POST's
        // own call-entry: `Tracing.onBeforeCall` records action params that no key in the object
        // form gates. One copy of the secret is the same leak as nine — so the setting that
        // closes every surface at once is the string:
        //
        //   trace: 'off'   // this leg writes no trace on failure
        //
        // **What the leg loses, said on purpose:** no trace.zip on a red OIDC run. The debugging
        // artifact F58's ES256 defect and F63's empty username both surfaced through is gone for
        // exactly the leg that has produced the repo's two best findings — the brief says the
        // report is where the next reader learns that, and this is where the config learns it too.
        // error-context.md and the failure screenshot still land (top-level `use` settings), and
        // the video survives — and with the spec side of the fix (the redundant password
        // `.fill()`, dropped as an F61-era vestige) the on-screen form the video shows never
        // carries the value either. The fifteen local legs keep their traces untouched; the
        // scoping is project-level because the secret is project-level.
        trace: 'off',
      },
      testMatch: '**/16-oidc-login.spec.ts',
    },
  ],

  // ——— The topology decision (WP50) —————————————————————————————————————————————
  //
  // Two servers, or one server reconfigured? The rejected alternative was a **mode switch**: one
  // webServer, E2E_AUTH set from the environment, the whole suite running on whichever profile it
  // was started with. It fails on day one: leg 01's first test asserts that an anonymous GET / is
  // the 401 envelope of the *gated* app — and every leg's navigation assumes the login screen. Under
  // a suite-wide off run that first assertion is simply wrong, so the switch only works if every
  // leg conditionalises on E2E_AUTH, which is the suite learning which server it is standing on —
  // the app's profile leaking into every spec's structure.
  //
  // **Both up, second port** was chosen instead. Costs, stated plainly:
  //   - a second process pair (fake-kube-api + cmxweb) and its own scratch dir, per run; the run is
  //     ~24s of tests plus two server startups, so the added cost is seconds, not minutes;
  //   - a second port to keep free — and since WP78 a third: `make e2e`'s preflight probe now
  //     checks E2E_PORT, E2E_OFF_PORT and E2E_OIDC_PORT and names the busy one before Playwright
  //     starts;
  //   - E2E_KILL_LEAKED=0 on the off entry (and, since WP78, the oidc entry too), because their §0
  //     leftover checks run *while the earlier servers are live by design* and the reaper's
  //     argv-token match cannot tell the instances apart — none of them may reap a sibling it is
  //     about to be joined by;
  //   - a crash-restart of any entry mid-run (server.sh dying under Playwright's restart loop)
  //     re-runs §0 with E2E_KILL_LEAKED unset — on such a restart the siblings get reaped. Rare,
  //     and the failure is loud rather than silent: the orphaned profile's next request hangs, and
  //     the run goes red.
  //
  // What the switch would have bought: half the startup time and one fewer port. What both-up buys:
  // the eleven legs stay untouched — they keep talking to BASE_URL through `use.baseURL` — and the
  // off profile has an address a future leg can navigate to *by absolute URL* while the login
  // screen's own legs keep passing against the gated server. Neither server knows the other exists.
  //
  // The single-source property survives the move: E2E_PORT and the `+1` derivation now live in
  // lib/topology.ts, which this config and the specs both import — one computation, two readers,
  // and the webServer entries below can never start a server on a port the specs do not navigate.
  webServer: [
    {
      // server.sh resolves its own repo root from BASH_SOURCE, so cwd only matters for the relative
      // path below; naming it explicitly keeps the command working from any caller's directory.
      command: 'bash server.sh',
      cwd: __dirname,
      url: BASE_URL,
      // The build is cached by Go but not instant, and a cold `go build` of this module plus the
      // informer sync is the slow part of a first run.
      timeout: 180_000,
      // Reuse is decided *before* `command` runs, so a server already on the port is adopted without
      // being rebuilt: the run grades whatever binary is resident, prints a pass count, and the
      // `[WebServer] … built …` line that would have named it never prints. `!process.env.CI` — the old
      // rule — made that the normal local experience, and three greens have been retracted here after
      // a run graded a stale bin/cmxweb and reported it as the new one. CI's rule was the correct one.
      //
      // E2E_REUSE is now the knob instead of CI: `make e2e` sets it to 0 (and kills its own checkout's
      // leftover servers first, so the port is free and the build always happens). Set E2E_REUSE=1 to
      // iterate against a server you started on purpose; the CI default stays "never reuse".
      reuseExistingServer: (process.env.E2E_REUSE ?? (process.env.CI ? '0' : '1')) === '1',
      stdout: 'pipe',
      stderr: 'pipe',
    },
    {
      // The off profile: same script, same fixtures, one env line different (auth.mode: off) and a
      // port of its own. Entries start sequentially, so by the time this one runs the local server
      // is up — hence E2E_KILL_LEAKED=0: §0's check must not reap the sibling (see the block's
      // header). The timeout is the same because the build is already warm by now; the informer
      // sync is the slow half and it costs the same on either port.
      command: 'bash server.sh',
      cwd: __dirname,
      url: OFF_BASE_URL,
      env: {
        E2E_AUTH: 'off',
        E2E_PORT: OFF_PORT,
        E2E_KILL_LEAKED: '0',
      },
      timeout: 180_000,
      reuseExistingServer: (process.env.E2E_REUSE ?? (process.env.CI ? '0' : '1')) === '1',
      stdout: 'pipe',
      stderr: 'pipe',
    },
    {
      // The oidc profile (WP78): the same script and fixtures again, E2E_AUTH=oidc and a port of
      // its own — server.sh writes the extra auth.oidc keys (redirect_base, ca_file,
      // client_secret_file) for this entry only. Its §0 check runs while *both* earlier siblings
      // are live by design, hence E2E_KILL_LEAKED=0 exactly as above. Unlike the off server it
      // needs the issuer reachable to serve a *successful* login (server startup does not: the
      // app does no discovery at boot and fetches JWKS lazily), but the entry still always starts
      // — the spec's own reachability probe is what turns an outage into a skip, see 16-oidc-login.
      command: 'bash server.sh',
      cwd: __dirname,
      url: OIDC_BASE_URL,
      env: {
        E2E_AUTH: 'oidc',
        E2E_PORT: OIDC_PORT,
        E2E_KILL_LEAKED: '0',
      },
      timeout: 180_000,
      reuseExistingServer: (process.env.E2E_REUSE ?? (process.env.CI ? '0' : '1')) === '1',
      stdout: 'pipe',
      stderr: 'pipe',
    },
  ],
});
