/**
 * 21-login-form-auth-on — the leg the suite never had: the local login form against an **auth-on**
 * server.
 *
 * Why this file exists, in the suite's own terms. 14-login-form fills the form — but on the
 * `off` profile, where the gate is disabled and `/` serves the SPA freely. 16-oidc-login walks the
 * OIDC leg against the `oidc` profile. Neither ever tests *the local form with auth on* — which is
 * the configuration the deployment runs (`mode: both`, `local_enabled: true`), the one the matrix
 * called the "bootstrap floor: works when freeidp is down", and the one that was **broken**: the
 * gate answered every anonymous navigation to `/` with the 401 JSON envelope, the SPA — which
 * renders <Login /> for an anonymous session — never loaded, and GET /login 302-ed to the issuer
 * unconditionally, so no server path handed a browser the local form. A journey that must navigate
 * to a login page cannot test a build where the login page is unreachable; 14's off-profile design
 * made it structurally incapable of catching the defect, and the matrix closed G4 on that basis.
 *
 * Why the **local** profile is the right server for this leg, and not a fourth profile. The
 * deployed bug is the combination *gate on + local auth enabled + OIDC configured*, and the local
 * profile already is that combination: `auth.mode: local` gates the app group, the fixture Secret
 * seeds the local users, and cmd/cmxweb's default config fills the OIDC endpoint set on **every**
 * profile — so handleLogin's 302 and the gated `/` behave here exactly as they do on the deployed
 * `mode: both` pod. A `both` profile would add a port, a Makefile probe, and a webServer entry to
 * grade a difference (which OIDC sessions are *accepted*) that this leg does not exercise.
 *
 * What it proves, in order:
 *   1. an anonymous browser navigating to `/` gets the shell (200, text/html) and the form on
 *      screen — the live proof of the fix, and the assertion that fails on the unfixed tree;
 *   2. the same server still answers anonymous XHR with the 401 JSON envelope — the fix opens the
 *      shell, not the gate;
 *   3. the form completes a **real login** — fill, submit, the authenticated shell replaces the
 *      screen — and the session survives a reload, against the auth-on server;
 *   4. GET /login is still the OIDC 302 — the local floor was added *next to* the SSO path, not
 *      instead of it.
 *
 * F61 (the issuer's deferred form-action check aborts a real Chromium's cross-origin sign-in) is
 * *why* this leg matters, not a caveat on it: with the OIDC leg blocked in the browser, the local
 * form is the only way in, and it was behind the gate. This leg does not and cannot fix F61 — it
 * grades the floor that works while F61 is open.
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, initials, sessionRole } from '../lib/fixtures';
import { callApi, type MeBody } from '../lib/session';

/** Sign in through the form exactly as a user would — the same shape 14 uses, on this leg's server. */
async function fillAndSubmit(page: Page): Promise<void> {
  await page.getByLabel('Username').fill(credentials.username);
  await page.locator('#login-pass').fill(credentials.password);
  await page.locator('.login-card button[type="submit"]').click();
}

test.describe('21-login-form-auth-on', () => {
  test('an anonymous browser at / on the auth-on server gets the shell and the form, not the 401 envelope', async ({
    page,
  }) => {
    // The defect, asserted from the user's side: the live deployment answered this exact navigation
    // with {"error":{"code":"unauthenticated",…}}. On the unfixed tree the goto lands on raw JSON
    // and .login-stage never appears — this test is the one that says so.
    const res = await page.goto('/');
    expect(res?.status(), 'anonymous navigation to / must be the shell, not the 401 envelope').toBe(200);
    expect(res?.headers()['content-type'] ?? '').toContain('text/html');

    // The SPA booted (its bundle loaded — a gated /assets/* would leave this page inert), loadSession()'s
    // /api/v1/me read 401-ed, and App.tsx's anon branch put the form on screen.
    await expect(page.locator('.login-stage')).toBeVisible();
    await expect(page.locator('.login-card h1')).toHaveText('▚ cmxweb');
    await expect(page.getByLabel('Username')).toBeVisible();
    await expect(page.locator('#login-pass')).toHaveAttribute('type', 'password');
    // No error panel: the anonymous 401 from /me is the *form's* trigger, not a failure the shell
    // reports — B1's error branch is for 5xx/offline, and this is the 401 that means "sign in".
    await expect(page.locator('.error-panel')).toHaveCount(0);
  });

  test('the same server still answers anonymous XHR with the 401 envelope — the shell opens, the gate does not', async ({
    page,
  }) => {
    // The hard constraint from the fix's design: content negotiation opens the *shell rows* only.
    // An API caller (client.ts sends Accept: application/json — callApi's header set) must get the
    // envelope it always got.
    const me = await callApi<{ error?: { code?: string } }>(page.request, '/api/v1/me');
    expect(me.status).toBe(401);
    expect(me.body.error?.code).toBe('unauthenticated');

    const sessions = await callApi<{ error?: { code?: string } }>(page.request, '/api/v1/sessions');
    expect(sessions.status).toBe(401);
    expect(sessions.body.error?.code).toBe('unauthenticated');

    // Even `/` answers the JSON caller the envelope: the negotiation branches on Accept, and
    // application/json is not a document navigation.
    const root = await callApi<{ error?: { code?: string } }>(page.request, '/');
    expect(root.status).toBe(401);
    expect(root.body.error?.code).toBe('unauthenticated');
  });

  test('the form completes a real login against the auth-on server, and the session survives a reload', async ({
    page,
  }) => {
    await page.goto('/');
    await expect(page.locator('.login-stage')).toBeVisible();
    await fillAndSubmit(page);

    // The authenticated shell replaces the screen — the leg 14 proves on the off profile, here
    // against the gated server: POST /api/v1/login/local minted a cookie, and every later request
    // (the /me reload, the assets, the live socket) carries it through the real gate.
    await expect(page.locator('aside.sidebar')).toBeVisible();
    await expect(page.locator('.login-card')).toHaveCount(0);
    await expect(page.locator('.sidebar-foot')).toContainText(credentials.username);
    await expect(page.locator('.sidebar-foot .avatar')).toHaveText(initials(credentials.username));
    await expect(page.locator('.sidebar-foot .hint')).toHaveText(sessionRole);

    // The cold-boot half: the cookie now authenticates a fresh /api/v1/me against the auth-on gate,
    // so loadSession lands on the shell again — the reload that a locked-out user's browser would do.
    const me = await callApi<MeBody>(page.request, '/api/v1/me');
    expect(me.status).toBe(200);
    expect(me.body.username).toBe(credentials.username);

    await page.reload();
    await expect(page.locator('aside.sidebar')).toBeVisible();
    await expect(page.locator('.sidebar-foot')).toContainText(credentials.username);
  });

  test('GET /login is still the OIDC 302 — the local floor sits beside the SSO path, not instead of it', async ({
    page,
  }) => {
    // The fix must not break the OIDC leg: /login remains the server's redirect (01's last test
    // grades its parameters; this one pins the shape on the profile whose /login used to be the
    // only door). BeginLogin builds the URL without contacting the issuer, so no reachability
    // probe is needed here.
    const res = await page.request.fetch('/login', { method: 'GET', maxRedirects: 0 });
    expect(res.status()).toBe(302);
    const location = res.headers()['location'] ?? '';
    expect(location.startsWith('https://10.10.111.140/authorize?')).toBe(true);
    expect(new URL(location).searchParams.get('client_id')).toBe('cmux-manager-web');
  });
});