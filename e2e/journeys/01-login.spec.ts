/**
 * 01-login — the first leg of the day.
 *
 * What this proves that the component layer cannot: the vitest test for Login renders the form against
 * a stubbed api client, so it can prove the component's logic and nothing about whether
 * POST /api/v1/login/local exists, is reachable in this auth mode, and issues a cookie a browser will
 * send back. That distinction is not theoretical — the route was 405-ing in every auth mode until
 * commit 3ef5c9b, with a green web suite over it, and the fix (9191011/5142de1) was about seeding the
 * token store from the auth Secret the fixtures now carry.
 *
 * This leg grades the HTTP contract behind the form: the content-negotiated `/` (first test), the
 * error codes the form's client-side rules derive from, the cookie the endpoint mints, and the
 * shell that cookie unlocks. The form's *fillable* legs live elsewhere: 14 on the off profile,
 * 21-login-form-auth-on on this profile — the auth-on server a real deployment runs.
 */

import { expect, test } from '@playwright/test';
import { credentials, initials, sessionRole } from '../lib/fixtures';
import { SESSION_COOKIE, apiBody, callApi, logInViaApi, sessionCookie, type MeBody } from '../lib/session';

// server.sh's config block sets auth.oidc.issuer and client_id to the manifest's values
// (deploy/plain-yaml/10-config.yaml), which makes the SSO redirect's target predictable. They live
// here, next to the only assertion that uses them, because they describe the harness's config and not
// the cluster fixtures.
const OIDC_ISSUER = 'https://10.10.111.140';
const OIDC_CLIENT_ID = 'cmux-manager-web';

test.describe('01-login', () => {
  test('an anonymous GET / is content-negotiated: an HTML navigation gets the shell, an API caller gets the 401 envelope', async ({
    page,
  }) => {
    // This test used to assert the opposite half only — "an anonymous GET / is the 401 envelope the
    // docs promise, not the SPA" — which codified the defect: the envelope was the *only* answer, so
    // a browser could never reach the login form on an auth-on server (the deployed lockout, and the
    // reason 21-login-form-auth-on now exists). The contract is now the pair, and both halves are
    // asserted here; 21 grades the browser-side consequence of the first.
    //
    // Half one: a document navigation (Accept: text/html, what every browser sends) reaches the shell.
    const nav = await page.request.fetch('/', { headers: { Accept: 'text/html' }, maxRedirects: 0 });
    expect(nav.status(), 'anonymous HTML navigation to / must be the shell').toBe(200);
    expect(nav.headers()['content-type'] ?? '').toContain('text/html');

    // Half two: an API caller (client.ts sends Accept: application/json) still gets the envelope —
    // the shell rows negotiate, the gate itself is untouched.
    const { status, body } = await callApi<{ error?: { code?: string } }>(page.request, '/');
    expect(status).toBe(401);
    expect(body.error?.code).toBe('unauthenticated');
    expect(await sessionCookie(page.context())).toBeUndefined();
  });

  test('a wrong password is a 401 whose code the client maps to its friendly string', async ({ page }) => {
    // Login.tsx:38 renders 'Wrong username or password.' from this code (web/src/lib/errors.ts's map);
    // the component test asserts the string, this asserts the code the string is derived from — which
    // is the half a stubbed client can't fake.
    const { status, body } = await callApi<{ error?: { code?: string; message?: string } }>(page.request, '/api/v1/login/local', {
      method: 'POST',
      data: { username: credentials.username, password: 'not-the-fixture-password' },
    });
    expect(status).toBe(401);
    expect(body.error?.code).toBe('unauthenticated');

    // A failed login must not mint a session: the cookie jar has to be empty afterwards, or every
    // later "authenticated" page would be authenticated by a session the server never granted.
    expect(await sessionCookie(page.context())).toBeUndefined();
  });

  test('the fixture credentials issue a session cookie with the documented attributes', async ({ page, baseURL }) => {
    const { cookie, setCookie } = await logInViaApi(page);
    // logInViaApi already checked the body against the fixture user (username + sessionRole); what's
    // left is the cookie's own shape, which api.md §2.5 fixes and only a real browser can verify.
    expect(cookie?.name).toBe(SESSION_COOKIE);
    expect(cookie?.value).toMatch(/^[0-9a-f]{64}$/); // 32 random bytes, hex — auth/session.go's newSessionID
    expect(cookie?.httpOnly, 'HttpOnly is unconditional (api.md §2.2)').toBe(true);
    expect(cookie?.secure).toBe(true);
    expect(cookie?.sameSite).toBe('Lax');
    expect(cookie?.path).toBe('/');
    expect(cookie?.domain).toBe(new URL(baseURL ?? 'http://127.0.0.1:8090').hostname);
    // Max-Age=43200 (12h idle). A session that expired immediately would otherwise look like a pass
    // here and only fail on the next navigation, after the refresh window had closed.
    expect(cookie!.expires * 1000).toBeGreaterThan(Date.now() + 60 * 60 * 1000);
    expect(setCookie ?? '').toMatch(/^cmxweb_session=[0-9a-f]{64}; Path=\//);

    // The cookie authenticates: /api/v1/me, fetched through the same jar, names the same user.
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    expect(me).toMatchObject({ id: credentials.username, username: credentials.username, role: sessionRole, source: 'local' });
  });

  test('the shell the cookie unlocks renders the identity the API named, and survives a reload', async ({ page }) => {
    const { body } = await logInViaApi(page);
    await page.goto('/');
    await expect(page.locator('aside.sidebar')).toBeVisible();
    await expect(page.locator('.sidebar-foot')).toContainText(body.username);
    await expect(page.locator('.sidebar-foot .avatar')).toHaveText(initials(body.username));
    await expect(page.locator('.sidebar-foot .hint')).toHaveText(body.role);

    // The topbar carries the same identity in its own projection — two components, one subject, and
    // both of them reading a response the fixture predicted.
    await expect(page.locator('.topbar .avatar')).toHaveAttribute('title', `${body.username} · ${body.role}`);

    await page.reload();
    await expect(page.locator('aside.sidebar')).toBeVisible();
    await expect(page.locator('.sidebar-foot')).toContainText(body.username);
  });

  test('GET /login is the server\'s own redirect, not a client-side route', async ({ page }) => {
    // M8: the SSO entry point is a server route (the form's "Continue with SSO" link points at it), and
    // it is open in every auth mode — an anonymous request gets the redirect, not a 401.
    const res = await page.request.fetch('/login', { method: 'GET', maxRedirects: 0 });
    expect(res.status()).toBe(302);
    const location = res.headers()['location'];
    expect(location).toBeTruthy();
    const url = new URL(location);
    expect(`${url.origin}${url.pathname}`).toBe(`${OIDC_ISSUER}/authorize`);
    expect(url.searchParams.get('client_id')).toBe(OIDC_CLIENT_ID);
    expect(url.searchParams.get('redirect_uri')).toBe('/login/callback');
    expect(url.searchParams.get('code_challenge_method')).toBe('S256');
    expect(url.searchParams.get('state')).toBeTruthy();
  });
});
