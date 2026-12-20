/**
 * playwright.config.ts — the Playwright layer: WP12's framework, re-derived by WP23.
 *
 * What this config decides, and why each choice is the way it is:
 *
 * - **testDir is `journeys/`, not `web/src`.** The component layer (vitest, 39 files / 287 tests)
 *   lives in web/ and is configured by web/vite.config.ts's `test` block; Playwright owns only e2e/.
 *   The two suites must never pick up each other's files — a vitest `*.test.tsx` is not a Playwright
 *   spec and vice versa, and the file-name patterns already keep them apart (`*.spec.ts` vs
 *   `*.test.tsx`).
 * - **One worker, no parallelism — and WP23 kept it that way on purpose.** The reasons stack, and the
 *   config comment now carries them because "we've always done it this way" is not one of them:
 *     - one server, one port. `webServer` starts one `server.sh`, which binds one `E2E_PORT` and owns
 *       one fixture cluster. Playwright's `webServer` is global, so this is not a constraint workers
 *       create — but it is the reason workers buy nothing here: there is one app to talk to.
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
 *   390px. Adding a project later is a one-line change to `projects`, which is why it is a decision
 *   recorded here rather than a framework change.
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

// The port server.sh binds and the URL the specs navigate through. One source for both: an
// E2E_PORT override has to move the server and the baseURL together or the specs talk to a
// different process than the harness started.
const PORT = process.env.E2E_PORT ?? '8090';
const BASE_URL = process.env.E2E_BASE_URL ?? `http://127.0.0.1:${PORT}`;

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

  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],

  webServer: {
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
});
