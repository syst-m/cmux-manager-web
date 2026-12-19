/**
 * playwright.config.ts — the Playwright layer of WP12.
 *
 * What this config decides, and why each choice is the way it is:
 *
 * - **testDir is `journeys/`, not `web/src`.** The component layer (vitest, 13 files) lives in web/
 *   and is configured by web/vite.config.ts's `test` block; Playwright owns only e2e/. The two
 *   suites must never pick up each other's files — a vitest `*.test.tsx` is not a Playwright spec and
 *   vice versa, and the file-name patterns already keep them apart (`*.spec.ts` vs `*.test.tsx`).
 * - **One worker, no parallelism.** Every spec drives the same single-server app against the same
 *   fixture set, and the harness (server.sh) owns one port. Parallel workers would each try to start
 *   their own webServer on :8090 and race on the build. `fullyParallel: false` + `workers: 1` also
 *   keeps the journeys in their numbered order, which is the point of numbering the files.
 * - **webServer points at server.sh, not at vite.** The brief's argument: web/dist is embedded by
 *   web/embed.go and served by cmd/cmxweb, so `vite preview` would test a Node server that is not the
 *   shipped artifact. server.sh builds the binary, starts it against the fixture cluster, and only
 *   then prints its URL — so Playwright can never run against a half-started server (see server.sh's
 *   contract block for the failure modes it refuses to paper over).
 * - **Only the chromium project exists.** Firefox/WebKit need their own downloads and the design
 *   system is validated against Chromium in CI; adding them is a one-line change here, not a
 *   framework change.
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
    // Local runs reuse a server already on the port (fast iteration); CI always starts its own, so
    // a stale bin/cmxweb from an earlier job can never be what "passed".
    reuseExistingServer: !process.env.CI,
    stdout: 'pipe',
    stderr: 'pipe',
  },
});
