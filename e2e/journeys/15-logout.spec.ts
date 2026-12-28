/**
 * 15-logout — the sign-out the SPA never had (WP62; the endpoint itself shipped in WP61's ffc3052).
 *
 * POST /api/v1/logout has been row 40 of the index since WP61: declared in openapi.yaml, routed in
 * the app group, answered by a handler that revokes the session and expires the cookie in one call.
 * Its package said so in the one place the SPA is named — *"Ship the endpoint; the button comes next
 * wave"* — and this wave wrote the button: `api.logout()` in web/src/api/client.ts and a Sign out
 * control in the Topbar. This leg proves both halves of that sentence from a real browser.
 *
 * Why the off profile, as in 14-login-form: the sign-out control lives in the authenticated shell,
 * and when this leg was written an anonymous GET / on the **local** profile answered the 401
 * envelope, so the form that mints the session to sign out of was fillable only on the off
 * profile. (wp-login-reach's spaGate made the form fillable in every auth mode since; the off
 * profile remains this leg's subject, and 21 covers the auth-on form.) Every navigation here is the absolute `OFF_BASE_URL` URL for the same reason leg 14 uses
 * it: `page.goto('/…')` would resolve against the local server's baseURL, and the cookie the off
 * server issues is host-scoped — a jar polluted by the wrong server is exactly what the logout
 * assertions would then grade.
 *
 * The two tests split the claim the way the code splits it:
 *
 *   1. the **control**: sign in through the form, click Topbar's Sign out, and the three things the
 *      component owes the user happen — the shell falls to the login card, the cookie the server
 *      expired is gone from the browser's jar, and a reload lands on the form instead of the shell
 *      (the session the reload re-reads with GET /api/v1/me is the one the POST just killed).
 *   2. the **endpoint**: no form and no click — log in through the API into the same jar, POST
 *      /api/v1/logout, and check the contract the openapi operation states: a 200 whose body is the
 *      ended credential's `LoginResult` summary, the expired cookie out of the jar, `/api/v1/me`
 *      answering 401 behind the (now absent) credential, and a second logout answering 401 rather
 *      than 200 — the app-group rule that an open logout would answer 200 to an unauthenticated
 *      request while revoking nothing.
 *
 * The pre-component proof, kept the way WP43's was: written against a tree whose Topbar has no
 * Sign out button, the first test fails on the named assertion — *"the Topbar must carry the
 * WP62 sign-out control"* — rather than on a timeout three lines from the cause. The second test
 * passes before and after the component: it grades the WP61 handler the control now calls.
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, sessionRole } from '../lib/fixtures';
import { callApi, sessionCookie, type LoginBody } from '../lib/session';
import { OFF_BASE_URL } from '../lib/topology';

/** The error envelope failing endpoints answer (api.md §2.2) — leg 15 reads it only for /me's 401. */
interface ErrorBody {
  error?: { code?: string; message?: string };
}

/** Sign in through the form the off profile serves (14-login-form's helper, re-implemented — a
 *  leg is a file, not a module, and the four lines are cheaper than the coupling). */
async function fillAndSubmit(page: Page): Promise<void> {
  await page.getByLabel('Username').fill(credentials.username);
  await page.locator('#login-pass').fill(credentials.password);
  await page.locator('.login-card button[type="submit"]').click();
}

test.describe('15-logout', () => {
  test('the Topbar Sign out control ends the session and drops the browser to the form', async ({ page }) => {
    await page.goto(OFF_BASE_URL + '/');
    await expect(page.locator('.login-stage')).toBeVisible();
    await fillAndSubmit(page);
    await expect(page.locator('aside.sidebar')).toBeVisible();

    // The control itself — the pre-WP62 failure names it here, with the message.
    const signOut = page.getByRole('button', { name: 'Sign out' });
    await expect(signOut, 'the Topbar must carry the WP62 sign-out control').toBeVisible();
    await signOut.click();

    // The component half: sessionStore goes anon, the shell is replaced by the login card.
    await expect(page.locator('.login-card')).toBeVisible();
    await expect(page.locator('aside.sidebar')).toHaveCount(0);

    // The client half of the server's Set-Cookie: Clear's expired cookie is gone from the jar.
    expect(await sessionCookie(page.context()), 'cmxweb_session must be gone from the jar after sign-out').toBeUndefined();

    // And the server half the reload re-checks: the revoked session 401s on /me…
    const me = await callApi<{ username?: string } & ErrorBody>(page.request, OFF_BASE_URL + '/api/v1/me');
    expect(me.status).toBe(401);
    expect(me.body.error?.code).toBe('unauthenticated');

    // …so a cold boot lands on the form, not back on the shell the user signed out of.
    await page.reload();
    await expect(page.locator('.login-stage')).toBeVisible();
    await expect(page.locator('aside.sidebar')).toHaveCount(0);
  });

  test('POST /api/v1/logout answers the ended credential and a second logout 401s', async ({ page }) => {
    // No form and no click: the endpoint through the API, into this context's own jar.
    const login = await callApi<LoginBody & ErrorBody>(page.request, OFF_BASE_URL + '/api/v1/login/local', {
      method: 'POST',
      data: { username: credentials.username, password: credentials.password },
    });
    expect(login.status, 'the session to be logged out of').toBe(200);
    expect(await sessionCookie(page.context()), 'login must have minted cmxweb_session').toBeDefined();

    const out = await callApi<LoginBody & ErrorBody>(page.request, OFF_BASE_URL + '/api/v1/logout', { method: 'POST' });
    // The contract the openapi operation states: 200, the ended credential's own summary.
    expect(out.status).toBe(200);
    expect(out.body.username).toBe(credentials.username);
    expect(out.body.role).toBe(sessionRole);

    // Both halves in one response: the session revoked server-side (the /me behind the dead
    // credential 401s) and the cookie expired client-side (the jar is empty again).
    expect(await sessionCookie(page.context()), 'the expired Set-Cookie must have dropped the cookie').toBeUndefined();
    const me = await callApi<{ username?: string } & ErrorBody>(page.request, OFF_BASE_URL + '/api/v1/me');
    expect(me.status).toBe(401);
    expect(me.body.error?.code).toBe('unauthenticated');

    // The app group's rule: logout is not open. A second call carries no credential, so it is
    // refused with 401 — an open logout would answer 200 here while revoking nothing.
    const again = await callApi<LoginBody & ErrorBody>(page.request, OFF_BASE_URL + '/api/v1/logout', { method: 'POST' });
    expect(again.status).toBe(401);
    expect(again.body.error?.code).toBe('unauthenticated');
  });
});