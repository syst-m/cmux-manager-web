/**
 * 14-login-form — the login leg WP50's harness unblocked and nobody wrote (gap G4).
 *
 * 01-login grades the **local** profile's HTTP contract: the negotiation behind `/`, the codes the
 * form's client-side rules are derived from, the cookie the endpoint mints. When this leg was
 * written 01's header said the form *"is not fillable here"* — an anonymous GET / on `auth.mode:
 * local` answered the envelope, so no form ever reached the screen. (wp-login-reach's spaGate
 * fixed exactly that and leg 21 now fills the form on the auth-on server; this leg keeps grading
 * the off profile, where the gate itself is disabled.) The **off** profile is the one that serves the SPA to an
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
 * What the last test found, and what closed it. When this leg was first written (WP55) the form
 * submitted and the shell replaced the screen — and then the cookie the login minted authenticated
 * nothing. auth.go's `authenticate()` answered `ModeOff` with `Anonymous()` *before* the session
 * lookup every other mode performs (the WP19 stray-bearer rule generalized one step too far: the
 * token path was ignored, and so was the cookie path). So on the off profile the cookie POST
 * /api/v1/login/local mints authenticated no second request: `/api/v1/me` 401'd even with it,
 * `loadSession()` could not restore a session across a reload, and the shell lived on the `authed`
 * status the login response set client-side. WP55 reported it; WP58 fixed it — the ModeOff branch
 * now consults both session stores before falling back to `Anonymous()`. The last test is that fix
 * asserted: the minted cookie authenticates `/api/v1/me`, and a reload lands on the shell instead
 * of the form. It keeps the shape the hole-era version had, inverted — the record of a closed hole.
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, initials, sessionRole } from '../lib/fixtures';
import { callApi, type MeBody } from '../lib/session';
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
    // the login POST returned in sessionStore, and the footer draws from that. The values come from
    // the fixture seed: the username of the local user the config carries, and the role the SPA's
    // session claims. (When this leg was written /me 401'd even with the fresh cookie — the ModeOff
    // hole the next test names — so the login response was the only identity on this profile. The
    // next test now proves /me answers it too; the footer stays a login-render assertion either
    // way.) If the server ever echoes a different identity, this fails.
    await expect(page.locator('.sidebar-foot')).toContainText(credentials.username);
    await expect(page.locator('.sidebar-foot .avatar')).toHaveText(initials(credentials.username));
    await expect(page.locator('.sidebar-foot .hint')).toHaveText(sessionRole);
  });

  test('the minted session authenticates — a reload lands on the shell (the ModeOff hole, closed)', async ({ page }) => {
    await page.goto(OFF_BASE_URL + '/');
    await fillAndSubmit(page);
    await expect(page.locator('aside.sidebar')).toBeVisible();

    // The fix at the wire: the cookie the form just set now authenticates a subsequent /me read and
    // returns the subject. Absolute URL — page.request resolves a relative path against the local
    // server's baseURL. Under ModeOff, authenticate() consults both session stores before falling
    // back to Anonymous() (WP58), so the 401 envelope that once answered *with* the credential in
    // the jar is gone — assert the identity /me returns, not merely the status.
    const me = await callApi<MeBody>(page.request, OFF_BASE_URL + '/api/v1/me');
    expect(me.status).toBe(200);
    expect(me.body.username).toBe(credentials.username);
    expect(me.body.role).toBe(sessionRole);
    expect(me.body.source).toBe('local');

    // And the user-visible half: loadSession()'s /me now succeeds on a cold boot, so the reload
    // lands on the shell the user never left — not on the form they left. This is the assertion
    // WP55 pinned on purpose, in the other direction, and WP58 flipped; it stays pinned so the
    // off profile cannot silently regress to a single-boot shell.
    await page.reload();
    await expect(page.locator('aside.sidebar')).toBeVisible();
    await expect(page.locator('.login-stage')).toHaveCount(0);
  });
});