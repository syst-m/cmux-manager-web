/**
 * 14-login-form — the login leg WP50's harness unblocked and nobody wrote (gap G4).
 *
 * 01-login grades the **local** profile's HTTP contract: the 401 envelope behind `/`, the codes the
 * form's client-side rules are derived from, the cookie the endpoint mints. Its header says so: *"the
 * form itself is not fillable here"* — in `auth.mode: local` an anonymous GET / answers the envelope,
 * so no form ever reaches the screen. The **off** profile is the one that serves the SPA to an
 * anonymous browser: `/` renders, `loadSession()`'s GET /api/v1/me 401s for the anonymous read
 * (auth.go converts the RequireRole failure into ErrUnauthenticated), and Login is what replaces the
 * screen. This leg fills that form — the three things the component test can prove about it and a
 * stubbed api client cannot: the field wiring (htmlFor/id pairs a component test renders with its
 * own DOM), the submit gate, and a real POST /api/v1/login/local whose Set-Cookie lands in a real
 * browser and unlocks the real shell.
 *
 * Why every navigation here is an absolute URL. playwright.config.ts sets `baseURL: BASE_URL`, so a
 * relative `page.goto('/…')` resolves against the **local** server no matter which profile the test
 * means — G4's own trap, named in the register. The off server is reached only by absolute URL:
 * `OFF_BASE_URL` from lib/topology, the same module the config's second webServer entry was started
 * from. Note the subtlety at the endpoint level too: `page.request` resolves a *relative* path
 * against baseURL, so the `/api/v1/me` probe in the last test must pass `OFF_BASE_URL + '/api/v1/me'`
 * explicitly — the cookie jar is the right jar (cookies are host-scoped, not port-scoped), but a
 * relative path would have asked the wrong server.
 *
 * And the reason this leg never logs in through lib/session's helpers: `cmxweb_session` is scoped to
 * host 127.0.0.1 and path `/`, **not** to a port. A session minted by the local server in this leg's
 * context would be presented to the off server too, and every assertion here would pass against a
 * screen that was already authenticated. The form is the only credential path this leg accepts —
 * which is also the point: the leg exists to prove the form works.
 *
 * What the last test found, and the reason it looks the way it does. The first green run of this leg
 * failed twice: the form submits, the shell replaces the screen — and then the cookie the login minted
 * authenticates nothing. auth.go's `authenticate()` answers `ModeOff` with `Anonymous()` *before* the
 * session lookup every other mode performs (the WP19 stray-bearer rule generalized one step too far:
 * the token path is ignored, and so is the cookie path). So on the off profile the cookie POST
 * /api/v1/login/local mints never authenticates a second request: `/api/v1/me` 401s even with it,
 * `loadSession()` cannot restore a session across a reload, and the shell lives on the `authed` status
 * the login response set client-side. That is an `internal/auth` defect this package may **report but
 * not fix** — internal/** is not owned here — so the last test names the hole on the record, the way
 * 01-login names the 401 envelope behind `/`: the assertion a future fix flips.
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, initials, sessionRole } from '../lib/fixtures';
import { callApi } from '../lib/session';
import { OFF_BASE_URL } from '../lib/topology';

/** Sign in through the form the off profile serves, exactly as a user would. */
async function fillAndSubmit(page: Page): Promise<void> {
  await page.getByLabel('Username').fill(credentials.username);
  await page.locator('#login-pass').fill(credentials.password);
  await page.locator('.login-card button[type="submit"]').click();
}

test.describe('14-login-form', () => {
  test('the off profile serves the SPA to an anonymous browser, and the anonymous browser lands on the form', async ({ page }) => {
    // Absolute URL by necessity — see the header. This is also 01-login's first test inverted: there,
    // anonymous GET / on the local server is the 401 envelope; here the off server answers with
    // index.html, and the SPA's own /me check is what puts the form on screen.
    await page.goto(OFF_BASE_URL + '/');
    await expect(page.locator('.login-stage')).toBeVisible();
    await expect(page.locator('.login-card h1')).toHaveText('▚ cmxweb');

    // The field wiring: the labels' htmlFor pairs resolve to the inputs the component declares, and
    // the submit button carries the gate Login.tsx:67 applies — empty fields mean no credential.
    await expect(page.getByLabel('Username')).toHaveValue('');
    await expect(page.getByLabel('Password')).toHaveValue('');
    await expect(page.locator('#login-pass')).toHaveAttribute('type', 'password');
    await expect(page.locator('.login-card button[type="submit"]')).toBeDisabled();

    // The SSO link points at the server's own /login entry point (client.ts's loginUrl), not at a
    // `/login/oidc` route M8 once invented — on this profile GET /login is the real 302 to the IdP.
    await expect(page.locator('.login-sep + a.btn')).toHaveAttribute('href', '/login');
  });

  test('the submit gate lifts only when both fields hold, and it is the seeded credential that lifts it', async ({ page }) => {
    await page.goto(OFF_BASE_URL + '/');
    await expect(page.locator('.login-stage')).toBeVisible();
    const submit = page.locator('.login-card button[type="submit"]');

    // Login.tsx:67 — `disabled={busy || !username || !password}`. Half-filled is still gated: the
    // assertion between the two fills is the one a checkbox reading of the expression would miss.
    await expect(submit).toBeDisabled();
    await page.getByLabel('Username').fill(credentials.username);
    await expect(submit).toBeDisabled();
    await page.locator('#login-pass').fill(credentials.password);
    await expect(submit).toBeEnabled();
  });

  test('submitting the seeded credential replaces the screen with the authenticated shell', async ({ page }) => {
    await page.goto(OFF_BASE_URL + '/');
    await fillAndSubmit(page);

    // loadSession() remembered the intended path as '/', so the shell lands back on it — and the
    // screen the form occupied is *gone*: no .login-card anywhere in the document. Counting the
    // absence is the load-bearing half; a shell rendered behind a still-mounted form would pass the
    // sidebar assertion alone.
    await expect(page.locator('aside.sidebar')).toBeVisible();
    await expect(page.locator('.login-card')).toHaveCount(0);

    // The identity block is LoginBody rendered, not /me read: App.tsx keeps the `{username, role}`
    // the login POST returned in sessionStore, and the footer draws from that. It is also the only
    // honest read of identity on this profile — /me 401s even with the fresh cookie (next test), so
    // the values come from the fixture seed: the username of the local user the config carries, and
    // the role the SPA's session claims. If the server ever echoes a different identity, this fails.
    await expect(page.locator('.sidebar-foot')).toContainText(credentials.username);
    await expect(page.locator('.sidebar-foot .avatar')).toHaveText(initials(credentials.username));
    await expect(page.locator('.sidebar-foot .hint')).toHaveText(sessionRole);
  });

  test('the session never authenticates again — a reload returns the form (the ModeOff hole)', async ({ page }) => {
    await page.goto(OFF_BASE_URL + '/');
    await fillAndSubmit(page);
    await expect(page.locator('aside.sidebar')).toBeVisible();

    // Name the hole at the wire first: the cookie the form just set does not authenticate a
    // subsequent /me read. Absolute URL — page.request resolves a relative path against the local
    // server's baseURL. Under ModeOff, authenticate() returns Anonymous() before consulting the
    // session store, so the 401 envelope answers *with* the credential in the jar.
    const me = await callApi<{ error?: { code?: string } }>(page.request, OFF_BASE_URL + '/api/v1/me');
    expect(me.status).toBe(401);
    expect(me.body.error?.code).toBe('unauthenticated');

    // And the user-visible half of the same fact: loadSession()'s /me 401s on a cold boot, so the
    // reload lands back on the form the user just left. This is the assertion a future package
    // flips — when internal/auth consults the session store under ModeOff, the reload lands on the
    // shell and the hole is closed. Until then the off profile's shell is single-boot: it renders
    // from the login response, and no reload keeps it.
    await page.reload();
    await expect(page.locator('aside.sidebar')).toHaveCount(0);
    await expect(page.locator('.login-stage')).toBeVisible();
  });
});