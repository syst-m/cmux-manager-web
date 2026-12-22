/**
 * 16-oidc-login — the leg the suite never had, and the reason F58 shipped green (WP78).
 *
 * WP81 note, up top because it changes what the run *writes*: the failing runs of this leg used to
 * carry the 0600 fixture password inside their own artifacts — nine plaintext copies across the
 * trace.zip's five surfaces (F61's secret half). Two changes close it: the redundant password
 * `.fill()` is gone (see the note above `signInThroughIssuer`), and the `chromium-oidc` project
 * scopes its trace so the artifacts stop carrying the secret (playwright.config.ts — the block
 * there records what that scope is and what the measurement decided). The assertion set is
 * untouched; only how the run is recorded changed.
 *
 * The numbered-legs file is 16, not the 11 the package brief guessed: 11-attention.spec.ts took the
 * slot in wave 13, and the set ran to 15 by wave 27. The brief said "confirm the numbering" — this
 * is the confirmation.
 *
 * Every one of the other 53 tests logs in through `POST /api/v1/login/local` or not at all, so the
 * entire OIDC path — `/login`, the state parameter, the redirect to the issuer, `/login/callback`,
 * the `/token` exchange, the session minted from the id_token — had 53 neighbours and zero browser
 * coverage. That is how `internal/auth/jwks.go` verified ES256 with `ecdsa.VerifyASN1` on raw
 * R||S bytes and nobody noticed: `go test` was green, `make e2e` was green, and a real user could
 * not log in. This leg runs the real flow against the real issuer (`OIDC_ISSUER`, freeidp;
 * `deploy/freeidp-ca.pem` is its CA) and asserts the user-visible half of it: the redirect shape,
 * the form, the landing, the identity on screen agreeing with `/api/v1/me`.
 *
 * Four pieces of harness machinery make the walk possible; each closes a hole an earlier version
 * fell into.
 *
 *   - **The project.** playwright.config.ts's `chromium-oidc` project gives this file its own
 *     `baseURL` (OIDC_BASE_URL) and `ignoreHTTPSErrors`: mid-flow the browser stops at the
 *     issuer's pages, and the issuer's certificate is signed by the freeidp CA the Chromium
 *     profile does not trust. Scoped to this project so the other 53 legs keep their TLS
 *     honestly.
 *   - **The redirect base.** freeidp validates `redirect_uri` against the client's *registered*
 *     URIs, and the registered pair is `https://10.10.111.144/login/callback` and the cluster's
 *     Service DNS name — no loopback. A first version aimed the app at `127.0.0.1:8112` and the
 *     issuer answered 400 "The requested redirect_uri is missing in the client configuration."
 *     So `server.sh`'s oidc profile writes `redirect_base: https://10.10.111.144` (the LB, the
 *     registered origin), and the walk never lets the browser load the app under the LB origin:
 *     the one visit the spec makes to `/login/callback` anchors at `OIDC_BASE_URL`, so the code
 *     and state arrive at the app being graded, and the app's own `/token` call re-sends the
 *     registered redirect_uri, which matches again.
 *   - **The walk.** An earlier version filled the form and clicked submit. Chromium kills that
 *     click, and only that click: the POST does leave — freeidp answers it 303 — but the
 *     redirect-follow dies `net::ERR_ABORTED` a few milliseconds later and the deferred violation
 *     fires: "Sending form data to …/signin violates … form-action 'self'. The request has been
 *     blocked." The trigger is freeidp's post-sign-in *shape* — `POST /signin` (303) →
 *     `/authorize` (302) → the app's cross-origin `/login/callback` — not the Go server: a
 *     byte-faithful node mirror reproduced the abort, while the same shape with a same-origin
 *     final hop committed cleanly. The rule is the cross-origin final commit: the compliance
 *     check re-anchors `'self'` to the committed document's origin, and the app
 *     (10.10.111.144) can never be the issuer's form (10.10.111.140). curl never hits it, which
 *     is why the earlier curl proof of the chain held while the browser walk died. So the spec
 *     drives the issuer hop through `page.request` — the context's APIRequestContext, which
 *     shares the page's cookie jar in both directions and carries no renderer to enforce CSP —
 *     and commits the app's own `/login/callback` response as the document exactly once: the
 *     state parameter is single-use and the code is spent on that one `goto`. Success 302s to
 *     `/` (relative), and the walk lands on the authenticated shell.
 *   - **The F58 proof.** Pre-WP77 the exchange fails at signature verification and the failed
 *     exchange answers the callback with the app's 500 envelope — which commits as the document.
 *     F-10 flattens it to "internal error" on the wire, so the spec correlates the envelope's
 *     `error.requestId` against the app log: `server.sh` publishes the oidc profile's scratch dir
 *     at a fixed pointer (`${TMPDIR:-/tmp}/cmxweb-e2e-oidc-scratch`), the spec reads
 *     `cmxweb.log` through it, and the leg's own failure text names the cutter — `auth: oidc:
 *     id_token signature does not verify (ES256, …)`. A failure text that names the signature is
 *     the proof the leg catches F58; the four journey tests failing is the leg working, not
 *     weakening.
 *   - **The gated `/` premise.** The brief narrates the user as "open `/`, get bounced to
 *     `/login`" — but `/` is GroupApp in every mode that gates, so an anonymous GET / on this
 *     profile answers the 401 JSON envelope, not the SPA, and the bounce is the SPA's *client-side*
 *     loadSession redirect after the envelope, not a server one. The real browser entry point that
 *     needs no JS is `GET /login`, which the route table keeps open. The first test pins both
 *     truths; the journey enters at `/login`.
 *
 * **The unreachable-issuer decision** (the one the package forces): this file skips, with the
 * reason printed, when the issuer does not answer or the password file is missing. The other two
 * profiles grade the app's own behaviour hermetically — this leg's whole job is catching what only
 * a real issuer catches, and a printed skip says "not exercised" where a green absence does not.
 * A red `make e2e` because a cluster fifteen minutes away is rebooting is a gate people start
 * ignoring, and the first ignored red is the one that matters. The probe is `curl -sk` against the
 * discovery document: `-k` because it is a liveness probe, not a trust check — TLS verification
 * belongs to the app (`auth.oidc.ca_file`), not to the decision of whether to run at all. The
 * oidc webServer entry still starts unconditionally: the app does no discovery at boot and fetches
 * JWKS lazily, so the profile boots fine with the issuer down; only the leg skips.
 *
 * What the leg cannot check: the token endpoint's failure modes (a bad client secret fails at
 * `/token`, which this leg only exercises on the success path), RS256 issuers, and concurrent
 * logins — one walk per run, same as every other leg here.
 */

import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { expect, test, type Page } from '@playwright/test';
import { initials } from '../lib/fixtures';
import { apiBody, callApi, type MeBody } from '../lib/session';
import { OIDC_BASE_URL, OIDC_ISSUER, OIDC_REDIRECT_BASE } from '../lib/topology';

/** The client id the harness and the issuer know (server.sh's E2E_OIDC_CLIENT_ID default). */
const CLIENT_ID = 'cmux-manager-web';

/** The freeidp fixture user (WP78's credentials block). */
const USERNAME = 'cmxweb-e2e';

/** Where the fixture user's password lives: a `password=` / `hash=` file outside the repo, read
 *  through the env var the package names. It is read here and nowhere logged — the *path* is
 *  configuration and may be printed; the value behind it never is. */
const PASSWORD_FILE =
  process.env.E2E_OIDC_PASSWORD_FILE ?? `${homedir()}/.secrets-cmux-manager-web-e2e-freeidp-password`;

/** Parse the fixture password out of the 0600 file. Never echo the result. */
function fixturePassword(): string {
  const line = readFileSync(PASSWORD_FILE, 'utf8')
    .split('\n')
    .map((l) => l.trim())
    .find((l) => l.startsWith('password='));
  if (line === undefined) {
    throw new Error(`16-oidc-login: no password= line in ${PASSWORD_FILE} (E2E_OIDC_PASSWORD_FILE)`);
  }
  return line.slice('password='.length).trim();
}

/** Does the issuer answer at all? `-k` because this is a liveness probe of the discovery document,
 *  not a trust decision — the CA check belongs to the app via auth.oidc.ca_file. A 2xx/3xx answer
 *  means "run the leg"; anything else (including a refused connection, where curl exits non-zero)
 *  means skip. */
function issuerAnswers(): boolean {
  try {
    const code = execFileSync(
      'curl',
      ['-sk', '--max-time', '5', '-o', '/dev/null', '-w', '%{http_code}', `${OIDC_ISSUER}/.well-known/openid-configuration`],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    ).trim();
    return /^([23]\d\d)$/.test(code);
  } catch {
    return false;
  }
}

const SKIP_REASON = !existsSync(PASSWORD_FILE)
  ? `16-oidc-login: E2E_OIDC_PASSWORD_FILE=${PASSWORD_FILE} does not exist — the fixture user's password file lives outside the repo (WP78)`
  : !issuerAnswers()
    ? `16-oidc-login: ${OIDC_ISSUER}/.well-known/openid-configuration did not answer within 5s — the live issuer is unreachable, so this leg cannot walk the flow`
    : '';

// The package's forced decision, applied: skip with the printed reason, not fail. Every test in
// this file carries the same skip; the run's report is where "not exercised" becomes visible.
test.skip(SKIP_REASON !== '', SKIP_REASON);

/** Where the app log of the oidc-profile instance can be found: the pointer file `server.sh`
 *  publishes when E2E_AUTH=oidc (see its header's Env block), holding the scratch dir's path. A
 *  fixed name, like the scratch dirs it names; best effort in both directions — the spec tolerates
 *  the pointer being absent or stale and the failure text degrades to "read the log yourself". */
const OIDC_SCRATCH_POINTER = `${process.env.TMPDIR ?? '/tmp'}/cmxweb-e2e-oidc-scratch`;

/** The app-log line the failed exchange left behind, found by the envelope's request id. The 500
 *  branch of WriteAuthError flattens its message on the wire (F-10) but logs the raw error under
 *  `request_id` — the same id the envelope carries as `error.requestId`. Returns the logged
 *  message (the F58 cutter line) or null when the pointer/log cannot be read. */
function cutterLineFor(requestId: string): string | null {
  try {
    const logPath = `${readFileSync(OIDC_SCRATCH_POINTER, 'utf8').trim()}/cmxweb.log`;
    for (const line of readFileSync(logPath, 'utf8').split('\n')) {
      if (!line.includes(requestId)) continue;
      try {
        const entry: unknown = JSON.parse(line);
        if (entry !== null && typeof entry === 'object' && 'msg' in entry && typeof entry.msg === 'string') {
          return entry.msg;
        }
      } catch {
        // a non-JSON line that happens to quote the id — skip it
      }
    }
  } catch {
    // no pointer, or the dir it names is gone
  }
  return null;
}

/** Walk the flow the way the deployed app walks it: open `/login` on the app under test, follow
 *  the 302 to the issuer's sign-in form — asserted as the issuer's own document, its two hidden
 *  fields read from the DOM — fill the fixture *username* (the password is never filled; the
 *  request below carries it — WP81), and drive the sign-in through `page.request` (see the
 *  docblock's walk entry: the click path dies under Chromium's deferred form-action check). The redirect chain is followed in the API context; the app's own
 *  `/login/callback` response then commits as the document, once. Success 302s to `/` and the
 *  shell renders. Pre-WP77 the exchange fails at signature verification, the 500 envelope commits,
 *  and the throw below names the cutter line recovered from the app log — the F58 proof. */
async function signInThroughIssuer(page: Page): Promise<URL> {
  await page.goto(`${OIDC_BASE_URL}/login`);
  await expect(page.locator('input[name="username"]'), "the issuer's sign-in form rendered").toBeVisible();

  // The hidden csrf_token / auth_request pair the POST must echo — the double-submit token the
  // issuer planted on the GET /signin 200. Read back from the form itself, not assumed.
  const csrfToken = await page.locator('input[name="csrf_token"]').inputValue();
  const authRequest = await page.locator('input[name="auth_request"]').inputValue();
  expect(csrfToken, 'the sign-in form carries its csrf_token').not.toBe('');
  expect(authRequest, 'the sign-in form carries its auth_request').not.toBe('');

  const password = fixturePassword();

  // The username goes into the form's box; the *password deliberately does not* (WP81). The fill
  // on the password input was a vestige of the F61-era walk that typed the form and clicked
  // submit — the walk today sends through `page.request`, and the request carries the credential
  // in its `form` param, so nothing ever reads the input's value. Every copy the fill left was a
  // copy the failure artifacts kept: the red run's trace.zip carried the 0600 fixture password
  // nine times (F61's secret half) — the fill's own call entries, the post-fill DOM snapshots,
  // the POST's serialized params, the network record and the request-body resource. Dropping the
  // fill removed those surfaces' copies; the config's scoping removed the rest. The scoped form
  // (`{ snapshots: false }`) was measured first and left exactly one — the POST's own params
  // entry, written by `Tracing.onBeforeCall`, which no object-form key gates — so the project's
  // trace settled at `'off'` (playwright.config.ts records the measurement). The fill stays
  // dropped on its own merits either way: it was the vestige all nine copies began from.
  await page.locator('input[name="username"]').fill(USERNAME);

  // The issuer hop, through the context's APIRequestContext: the jar it carries (the freeidp_csrf
  // cookie) is the page's own jar in both directions, and the session Set-Cookie the POST rotates
  // in lands back there — verified live, both directions. maxRedirects keeps the chain explicit:
  // the 303 is the sign-in accepted, and the /authorize it answers is the code minted.
  const signin = await page.request.post(`${OIDC_ISSUER}/signin`, {
    form: { csrf_token: csrfToken, auth_request: authRequest, username: USERNAME, password },
    maxRedirects: 0,
  });
  expect(signin.status(), 'the issuer accepts the sign-in').toBe(303);

  const authorize = await page.request.fetch(new URL(signin.headers()['location'] ?? '', OIDC_ISSUER).href, {
    maxRedirects: 0,
  });
  expect(authorize.status(), 'the post-sign-in /authorize answers the code').toBe(302);

  // ONE exchange, ONE commit: the app's own callback response becomes the document. The state is
  // single-use (TakeState) and the code is spent here — the walk must never fetch this URL twice.
  const callback = new URL(authorize.headers()['location'] ?? '', OIDC_ISSUER);
  await page.goto(`${OIDC_BASE_URL}/login/callback${callback.search}`);
  const landed = new URL(page.url());
  if (landed.pathname !== '/') {
    // The failure path: the app's 500 envelope committed at /login/callback. Name the cutter.
    let message = '?';
    let requestId = '(no request id)';
    try {
      const envelope = JSON.parse((await page.locator('body').textContent()) ?? '') as {
        error?: { message?: string; requestId?: string };
      };
      message = envelope.error?.message ?? '?';
      if (envelope.error?.requestId !== undefined) requestId = envelope.error.requestId;
    } catch {
      // the document was not the envelope after all — the text below says what committed
    }
    const cutter = cutterLineFor(requestId.startsWith('(') ? '' : requestId);
    throw new Error(
      `16-oidc-login: the callback committed the app's error envelope at ${landed.pathname} instead of landing ("${message}") — the token exchange failed. ` +
        (cutter !== null && requestId !== ''
          ? `The app log names the cutter: "${cutter}"`
          : `The app log (via ${OIDC_SCRATCH_POINTER}) carries the line keyed by ${requestId} — read it there.`),
    );
  }
  await expect(page.locator('aside.sidebar'), "the app's shell rendered after the callback").toBeVisible();
  return landed;
}

test.describe('16-oidc-login — the real issuer, the real flow', () => {
  test('the oidc profile: anonymous / is the envelope, and /login is the way in', async ({ page }) => {
    // The gated-profile premise, pinned: `/` is GroupApp, so the anonymous read answers the
    // 401 envelope rather than the SPA — the same contract 01-login asserts on the local profile.
    const root = await page.request.fetch(`${OIDC_BASE_URL}/`);
    expect(root.status(), 'anonymous GET / on the oidc profile').toBe(401);

    // The user's real entry point: the open route the router keeps unauthenticated.
    const res = await page.request.fetch(`${OIDC_BASE_URL}/login`, { maxRedirects: 0 });
    expect(res.status(), 'GET /login redirects').toBe(302);
    const url = new URL(res.headers()['location'] ?? '');
    expect(`${url.origin}${url.pathname}`, 'the redirect targets the issuer').toBe(`${OIDC_ISSUER}/authorize`);
    expect(url.searchParams.get('client_id')).toBe(CLIENT_ID);
    // The registered origin, not the port under test — freeidp rejects anything else.
    expect(url.searchParams.get('redirect_uri')).toBe(`${OIDC_REDIRECT_BASE}/login/callback`);
    expect(url.searchParams.get('response_type')).toBe('code');
    expect(url.searchParams.get('code_challenge_method')).toBe('S256');
    expect(url.searchParams.get('state'), 'the state parameter is minted').toBeTruthy();
    expect(url.searchParams.get('scope') ?? '', 'the scope list carries openid').toContain('openid');
  });

  test('a browser walks the flow and lands back in the app under test', async ({ page }) => {
    const landed = await signInThroughIssuer(page);
    // Not just "a shell rendered": the walk visits the app under test at *this* port, and the app's
    // success 302 is relative (`/`), so the landing stays here. An absolute landing would mean the
    // app echoed the registered LB origin instead — the origin assertion below is what says so.
    expect(landed.origin, 'the landing is the app under test, not the issuer').toBe(OIDC_BASE_URL);
  });

  test('the minted session names the fixture user — on screen and at /api/v1/me', async ({ page }) => {
    await signInThroughIssuer(page);
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    // The session was minted from an id_token, not from the local floor.
    expect(me.source, 'the session source').toBe('oidc');
    // The F58-siblings half: a 200 with the wrong subject is the class this leg exists for.
    // /me's username comes from the id_token's claims — if the mapping ever reads a claim
    // freeidp does not send, this assertion is where it shows.
    expect(me.username, 'the identity /api/v1/me reports').toBe(USERNAME);
    // The rendered identity agrees with the endpoint's — DOM against source, the layer's rule.
    await expect(page.locator('.sidebar-foot')).toContainText(me.username);
    await expect(page.locator('.sidebar-foot .avatar')).toHaveText(initials(me.username));
    await expect(page.locator('.sidebar-foot .hint')).toHaveText(me.role);
    await expect(page.locator('.topbar .avatar')).toHaveAttribute('title', `${me.username} · ${me.role}`);
  });

  test('the OIDC session survives a reload like every other leg\'s', async ({ page }) => {
    await signInThroughIssuer(page);
    await page.reload();
    await expect(page.locator('aside.sidebar'), 'the shell after a reload').toBeVisible();
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    await expect(page.locator('.sidebar-foot .hint')).toHaveText(me.role);
  });

  test('the session authenticates a gated API read — GET /api/v1/sessions', async ({ page }) => {
    await signInThroughIssuer(page);
    // The brief's own suggestion: the read the SPA's sessions page makes, through the page's own
    // request context, so the cookie the flow minted is what the 200 is graded on. RoleReadOnly
    // suffices (auth/routes.go), whatever role the claims resolve to.
    const { status, body } = await callApi<{ items?: unknown[] }>(page.request, '/api/v1/sessions');
    expect(status).toBe(200);
    expect(Array.isArray(body.items), 'the sessions projection carries items').toBe(true);
  });
});