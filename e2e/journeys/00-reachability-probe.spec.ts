/**
 * 00-reachability-probe — the observation leg F145's Axis 1 asked for.
 *
 * Why this leg exists, in one sentence: `e2e/lib/coverage.py` used to answer "is component X covered
 * by e2e?" by reading strings out of spec files, which cannot answer the question F144 was about —
 * **does an anonymous browser get the login form on the server a leg is actually pointed at?** On the
 * tree that shipped F144's defect, `e2e/COVERAGE.md` said 47 components found, 47 asserted by e2e,
 * 0 asserted by nothing, and `make -s lint` was green.
 *
 * So this file does not infer reachability, it *observes* it. For each profile the harness starts, in
 * a fresh browser context (Playwright gives every test its own, so the previous profile's cookie jar
 * cannot leak into the next one):
 *
 *   1. a real navigation to `<base>/`, read off the response: the status and the content type the
 *      app's own origin answers an anonymous *browser* with. This leg never navigates to `/login` —
 *      on the `oidc` profile that 302s to the issuer over a CA this browser's profile does not trust,
 *      and a probe that chased that hop would grade the issuer's certificate, not the app's
 *      reachability.
 *   2. a count of `.login-card` and of `aside.sidebar` in that document — the two mutually exclusive
 *      renderings the shell can produce. Anonymous, the answer is the login card; a shell here would
 *      mean an authenticated UI rendered for a caller with no session.
 *   3. `GET <base>/api/v1/me` — the XHR half of the same content negotiation (01 and 21 pin it from
 *      the other side): an API caller still gets the 401 envelope where a browser gets the shell.
 *
 * The recorded rows land in `e2e/test-results/reachability.json` (gitignored, per-run) for
 * `python3 e2e/lib/coverage.py --reach` to print as a profile × observable matrix. The **assertions**
 * below are the gate — they are what turns F144's defect red. Revert `isShellRow` in
 * `internal/api/spa.go` and the local and oidc rows answer 401 `application/json` for the
 * navigation, `.login-card` counts 0, and this leg fails naming the profile that regressed, with the
 * status and the content type in the diff.
 *
 * What this leg deliberately does **not** claim: it probes three profiles because three are started
 * (`playwright.config.ts`'s webServer entries). `e2e/server.sh` accepts `oidc|local|token|both|off|
 * none` — six — so `token`, `both` and `none` are unprobed by construction, and coverage.py's
 * reachability axis says so rather than grading a 3-of-6 topology as complete.
 */

import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';

import { BASE_URL, OFF_BASE_URL, OIDC_BASE_URL } from '../lib/topology';

/** The profiles the harness starts, in the order `playwright.config.ts` starts its webServer entries. */
const PROFILES = [
  { profile: 'local', base: BASE_URL },
  { profile: 'off', base: OFF_BASE_URL },
  { profile: 'oidc', base: OIDC_BASE_URL },
] as const;

interface ProbeRow {
  profile: string;
  base: string;
  /** Status of `GET <base>/` with redirects un-followed. */
  nav_status: number;
  /** The navigation's content type — the half of the F144 defect that shows up as raw JSON. */
  nav_content_type: string;
  /** Elements matching `.login-card` in the rendered document. */
  login_card: number;
  /** Elements matching `aside.sidebar`. */
  sidebar: number;
  /** `GET <base>/api/v1/me` — the XHR half of the negotiation. */
  me_status: number;
  me_content_type: string;
  /** The navigation returned an HTML document rather than the error envelope. */
  html: boolean;
}

/**
 * One profile, one navigation. `page` is the test's own context — fresh per test, per profile.
 *
 * The navigation is read off `page.goto`'s response rather than a preceding `page.request.get`, and
 * that choice is load-bearing rather than incidental: F144's exemption in `internal/api/spa.go`
 * serves the shell row anonymously only for a request whose `Accept` names `text/html`. A bare
 * `request.get` sends neither, is answered 401, and would have this leg red on a **fixed** tree —
 * the exact inversion of the failure mode the leg exists to catch. The goto's own response is the
 * browser's navigation, which is the thing being graded.
 */
async function probe(page: Page, profile: string, base: string): Promise<ProbeRow> {
  const resp = await page.goto(`${base}/`, { waitUntil: 'domcontentloaded' });
  const navContentType = ((resp?.headers()['content-type'] ?? '').split(';')[0]).trim();
  const loginCard = await page.locator('.login-card').count();
  const sidebar = await page.locator('aside.sidebar').count();
  const me = await page.request.get(`${base}/api/v1/me`, { maxRedirects: 0 });
  return {
    profile,
    base,
    nav_status: resp?.status() ?? 0,
    nav_content_type: navContentType,
    login_card: loginCard,
    sidebar,
    me_status: me.status(),
    me_content_type: (me.headers()['content-type'] ?? '').split(';')[0],
    html: (resp?.status() ?? 0) < 400 && navContentType.startsWith('text/html'),
    // (see the block above: the goto's response is the graded navigation, the request probe below is
    //  the XHR half only.)
  };
}

/**
 * The record, written the moment a profile is probed rather than in an `afterAll`.
 *
 * The first version wrote once, in `test.afterAll`, and lost rows: Playwright runs a file's
 * after-all hooks more than once when a test fails — measured on the F144-regressed tree, the
 * failing local leg's pass wrote `[local]` and the following pass wrote `[off, oidc]` over it —
 * so the observation for the profile that regressed was the one that disappeared. Per-test
 * append-merge cannot lose a row to that, and it is idempotent per profile.
 */
function record(row: ProbeRow): void {
  const out = process.env.E2E_REACH_OUT ?? join(__dirname, '..', 'test-results', 'reachability.json');
  mkdirSync(dirname(out), { recursive: true });
  let data: { profiles: string[]; rows: ProbeRow[] } = { profiles: [], rows: [] };
  if (existsSync(out)) {
    try {
      data = JSON.parse(readFileSync(out, 'utf-8')) as { profiles: string[]; rows: ProbeRow[] };
    } catch {
      data = { profiles: [], rows: [] };
    }
  }
  data.rows = [...data.rows.filter((r) => r.profile !== row.profile), row].sort((a, b) =>
    PROFILES.findIndex((p) => p.profile === a.profile) - PROFILES.findIndex((p) => p.profile === b.profile),
  );
  data.profiles = data.rows.map((r) => r.profile);
  writeFileSync(out, `${JSON.stringify(data, null, 2)}\n`, 'utf-8');
}

for (const { profile, base } of PROFILES) {
  test(`the ${profile} profile answers an anonymous browser with the login form`, async ({ page }) => {
    const row = await probe(page, profile, base);
    record(row);

    // The F144 witness, per profile: an HTML navigation gets the document, not the envelope.
    expect(row.nav_status, `GET ${base}/ anonymously — status`).toBe(200);
    expect(row.nav_content_type, `GET ${base}/ — content type`).toContain('text/html');
    // And what the document renders: the form. `aside.sidebar` counts 0 because no session exists —
    // a shell here would mean the app rendered an authenticated UI for an anonymous caller.
    expect(row.login_card, `${profile}: the anonymous browser gets the login card`).toBe(1);
    expect(row.sidebar, `${profile}: an anonymous browser gets no shell`).toBe(0);

    // The XHR half is untouched by the shell row's exemption: an API caller still gets 401.
    expect(row.me_status, `GET ${base}/api/v1/me anonymously — status`).toBe(401);
    expect(row.me_content_type, `GET ${base}/api/v1/me — content type`).toContain('application/json');
  });
}
