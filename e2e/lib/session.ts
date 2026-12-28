/**
 * session.ts — how a spec gets an authenticated page, and why it is not a form fill.
 *
 * The obvious version — goto('/'), type the credentials, click Sign in — is what the component layer
 * does against a stubbed api client. These helpers log in through the API instead: the POST is the
 * one the route actually answers, and the Set-Cookie lands in a real browser jar.
 *
 * History, because the suite's shape encodes it: this helper was written when an anonymous GET /
 * answered the 401 envelope in every auth mode but `off` (`/` sat in GroupApp with no negotiation),
 * so the form was unreachable in a browser and only the endpoint behind it was testable — matrix gap
 * G4. That defect (a locked-out user on a live deployment) is fixed: `/`'s gate now content-
 * negotiates (internal/api/spa.go's spaGate), so an HTML navigation reaches the shell and the form
 * in every auth mode. The form-filling legs are 14 (off profile) and 21-login-form-auth-on (auth
 * on); the helpers below remain the faster path for the legs that just need a session, not the form.
 *
 * So the login goes through the API, inside the browser's own context. That choice buys two things a
 * component test can never have: the POST is the one the route actually answers (the route 405-ing in
 * every auth mode until 3ef5c9b is exactly what this layer would have caught), and the Set-Cookie it
 * returns lands in a real cookie jar, so every later request carries it the way a browser carries it.
 *
 * The cookie's attributes are asserted rather than assumed. A `Secure` cookie over plain http is
 * accepted by Chromium on 127.0.0.1 because localhost counts as a secure context — but if a future
 * change broke that, the failure would otherwise surface as "the login page appeared again", three
 * lines and one navigation away from the cause.
 */

import { expect, type APIRequestContext, type BrowserContext, type Page } from '@playwright/test';
import {
  credentials,
  fixtureRole,
  passwordFor,
  type TerminalSessionRow,
} from './fixtures';
import { captureShots } from './screenshots';

/** The cookie internal/auth/session.go:54 issues (name fixed, Path=/). */
export const SESSION_COOKIE = 'cmxweb_session';

/** What context.cookies() reports for one stored cookie — attributes included, not just the value. */
export type StoredCookie = Awaited<ReturnType<BrowserContext['cookies']>>[number];

/** GET /api/v1/me's body — api.md §5's identity projection. */
export interface MeBody {
  id: string;
  username: string;
  role: string;
  source: string;
  sub?: string;
  tokenCount?: number;
  /**
   * M8's grant set (WP101): the namespaces §9.2's routes bind the subject to, null when nothing is
   * granted. It is the same field the tenancy list answers, so a spec asserting it is asserting the
   * thing the panel renders and the session routes scope against. Optional like every other field of
   * a projection whose absent case is a real answer (null), which is why 17 reads it through
   * `expect(...).toEqual([...])` and not through a truthiness test.
   */
  namespaces?: string[];
}

/**
 * POST /api/v1/login/local's body: `{username, role}` and nothing else. It is a narrower shape than
 * /api/v1/me's (no id, no source, no tokenCount), which is why it is its own type — a spec that
 * reaches for MeBody here reads `undefined` and concludes the login is broken.
 */
export interface LoginBody {
  username: string;
  role: string;
}

/** The error envelope every failing endpoint returns (api.md §2.2). */
interface ErrorBody {
  error?: { code?: string; message?: string; requestId?: string };
}

/** One API call through the page's own request context: status, headers, and a parsed body. */
export async function callApi<T>(
  request: APIRequestContext,
  path: string,
  options: { method?: string; data?: unknown } = {},
): Promise<{ status: number; body: T; headers: Record<string, string> }> {
  const method = options.method ?? 'GET';
  // The headers web/src/api/client.ts:138-145 sets on every call. `Accept` is what makes the server
  // answer with the JSON envelope rather than a plain-text variant, and `X-Cmxweb: 1` is api.md §2.5's
  // CSRF marker: internal/auth refuses any cookie-authenticated *write* without it, 403
  // "auth: missing X-Cmxweb header on a cookie-authenticated write". Omitting it here would make every
  // POST/PUT/DELETE the specs probe look broken in a way the browser never sees.
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (method !== 'GET' && method !== 'HEAD') {
    headers['X-Cmxweb'] = '1';
    if (options.data !== undefined) headers['Content-Type'] = 'application/json';
  }
  const res = await request.fetch(path, { method, data: options.data, headers });
  const text = await res.text();
  // An empty body is the answer, not a broken one: §1.1 gives DELETE no response body at all, so a
  // 204 from DELETE …/namespaces/{ns} parses to null rather than throwing. The throw is for a body
  // that is there and is not JSON — the case it was written for.
  let body: unknown = null;
  if (text !== '') {
    try {
      body = JSON.parse(text) as unknown;
    } catch {
      throw new Error(`e2e/lib/session: ${method} ${path} → ${res.status()}, non-JSON body: ${text.slice(0, 200)}`);
    }
  }
  return { status: res.status(), body: body as T, headers: res.headers() };
}

/**
 * An API call that must have succeeded. Every leg uses it: a page's DOM is a rendering of an endpoint
 * the fixture already predicts, so reading the endpoint directly separates "the page rendered the
 * wrong thing" from "the server served the wrong thing".
 */
export async function apiBody<T>(page: Page, path: string): Promise<T> {
  const { status, body } = await callApi<T>(page.request, path);
  if (status >= 400) {
    const err = (body as ErrorBody | null)?.error;
    throw new Error(`e2e/lib/session: GET ${path} → ${status}${err ? ` ${err.code}: ${err.message}` : ''}`);
  }
  return body;
}

/** The session cookie stored in `context`, if any. */
export async function sessionCookie(context: BrowserContext): Promise<StoredCookie | undefined> {
  return (await context.cookies()).find((c) => c.name === SESSION_COOKIE);
}

/** The result of a login attempt: what the server answered, and what the browser kept. */
export interface LoginResult {
  status: number;
  body: LoginBody & ErrorBody;
  cookie?: StoredCookie;
  setCookie?: string;
}

/**
 * POST /api/v1/login/local with the fixture credentials (or `password`, for the negative case) through
 * the page's own request context, so the response's Set-Cookie lands in the browser's jar.
 *
 * `username` names the account: the admin by default, `member.username` (alice) for 17-tenancy's
 * member legs and `readOnly.username` (carol) for F114's. Every one is an account the auth Secret's
 * users list holds, so the same route authenticates all of them — and the login is the mint
 * seedUser re-asserts each account's row and its `cmux-u-<username>` grant on.
 *
 * A non-200 throws rather than returning: every caller that is not deliberately testing the failure
 * path wants to stop at the first line, and a login that silently failed otherwise shows up as a
 * confusing rendering failure later. 01-login's negative case calls callApi directly.
 */
export async function logInViaApi(
  page: Page,
  password: string = credentials.password,
  username: string = credentials.username,
): Promise<LoginResult> {
  const { status, body, headers } = await callApi<LoginBody & ErrorBody>(page.request, '/api/v1/login/local', {
    method: 'POST',
    data: { username, password },
  });
  if (status !== 200) {
    throw new Error(
      `e2e/lib/session: POST /api/v1/login/local as ${username} → ${status}: ` +
        `${JSON.stringify(body).slice(0, 240)} (credentials come from e2e/fixtures/kube.json's ` +
        `.credentials, .member and .readOnly)`,
    );
  }
  const cookie = await sessionCookie(page.context());
  if (!cookie) {
    throw new Error(
      `e2e/lib/session: POST /api/v1/login/local → 200 but no ${SESSION_COOKIE} in the context jar ` +
        `(Set-Cookie: ${headers['set-cookie'] ?? '<none>'})`,
    );
  }
  // The identity the session was issued for, checked here rather than per spec: every leg logs in
  // through this function, so a server that authenticated the wrong user — or the wrong role — fails
  // the leg that noticed, with the fixture's own values in the diff.
  expect(body.username, 'login body username').toBe(username);
  expect(body.role, 'login body role').toBe(fixtureRole(username));
  return { status, body, cookie, setCookie: headers['set-cookie'] };
}

/**
 * Log in through the API, then load `/` and wait for the shell the cookie unlocks.
 *
 * `username` names the account to become — the admin by default. F114 added the parameter so 20's
 * read-only leg reaches its page through the same path every other leg does, rather than re-doing
 * the login and the sidebar wait inline and quietly losing the screenshot capture below.
 */
export async function logIn(page: Page, username: string = credentials.username): Promise<void> {
  await logInViaApi(page, passwordFor(username), username);
  await page.goto('/');
  // The sidebar is the proof the session took: App.tsx renders the login card while anon/checking and
  // the shell only once /api/v1/me has answered for a subject the cookie names.
  await expect(page.locator('aside.sidebar')).toBeVisible();
}

/**
 * logIn, then navigate to `path`. A goto is a real document load — the SPA ships as a real file.
 *
 * Also the suite's one screenshot capture point (WP23 finding 4): every leg reaches its page through
 * here, so `lib/screenshots.ts` hooks this function rather than asking each spec to remember a
 * `page.screenshot()`. The shot is taken on the fresh load, before the test's own clicks change the
 * page, and it is a no-op unless `E2E_SHOTS=1` — see that module for why the artifact set is opt-in.
 */
export async function open(page: Page, path: string, username: string = credentials.username): Promise<void> {
  await logIn(page, username);
  await page.goto(path);
  await captureShots(page, path);
}

/**
 * End every terminal session the subject owns, the way the product ends one: DELETE
 * /api/v1/terminals/{id}, which kills the tmux session on the machine first and then removes the
 * row (terminals.go's order — a failed kill keeps the row).
 *
 * Why a leg needs this: the exec hub's sessions outlive their sockets by design (M10 — a closed tab
 * drops a viewer, the tmux holds the stream), and §14 caps a subject at two *concurrent sessions*.
 * Every terminal page the suite opens before 19 — 06's loop above all — leaves one alive, so without
 * this the cap is already spent by the time 19 dials and its first attach answers 4409. Killing the
 * tmux session is what unwinds the chain: the attach child exits, the fake's bridge reports the
 * exit on the error stream, the hub's pump sees EOF and deregisters — so this also sleeps a beat
 * for that chain to land before the caller dials.
 */
export async function clearTerminalSessions(page: Page): Promise<number> {
  const list = await apiBody<{ items: TerminalSessionRow[] | null }>(page, '/api/v1/terminals');
  const rows = list.items ?? [];
  for (const row of rows) {
    // Best effort, and deliberately not an assertion: a DELETE that fails answers 500 when the
    // tmux session is *already gone* (the kill exits 1, and terminals.go keeps the row on a failed
    // kill) — which is precisely the state where the hub's session has already ended too, because
    // the dead session is what ended it. A failure therefore means "nothing left to free", never
    // "a slot is still held".
    await callApi(page.request, `/api/v1/terminals/${encodeURIComponent(row.id)}`, { method: 'DELETE' });
  }
  // The kill → exit → EOF → deregister chain is asynchronous; a beat keeps the next dial from
  // racing a session the hub has not yet unregistered. (A race that loses still self-heals: the
  // page's 4409 close reconnects every three seconds until a slot frees.)
  await page.waitForTimeout(rows.length ? 1_000 : 0);
  return rows.length;
}

/** Install the fixture session in a bare context (a page-less one, or a second context). */
export async function loggedInContext(context: BrowserContext): Promise<StoredCookie> {
  const res = await context.request.post('/api/v1/login/local', {
    data: { username: credentials.username, password: credentials.password },
  });
  if (!res.ok()) {
    throw new Error(`e2e/lib/session: POST /api/v1/login/local → ${res.status()}: ${(await res.text()).slice(0, 200)}`);
  }
  const cookie = await sessionCookie(context);
  if (!cookie) throw new Error(`e2e/lib/session: no ${SESSION_COOKIE} in the context after a 200 login`);
  return cookie;
}
