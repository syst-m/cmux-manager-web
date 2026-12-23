/**
 * 17-tenancy — M8's e2e journey: the grant set, read from both ends.
 *
 * M8 added one per-user attribute and two ways it is enforced. `User.namespaces` (api.md §9.1) is the
 * set §9.2's routes bind the subject to — seeded at every login by `login.go`'s `seedUser` with the
 * account's `cmux-u-<username>` grant — and §4.1's session routes scope against it: a member's
 * session list is the intersection of the pod set with their grant set, `?namespace=` names one of
 * theirs and answers **403** when it falls outside, and a machine the set does not name answers
 * **404** by id (the enumeration-oracle ruling: only the list may say "not yours"). WP101 built the
 * routes and the scoping; WP102 built the panel; this file is the leg that reads the grant set the
 * way a deployment reads it — through the routes a member hits and through the panel the admin uses.
 *
 * **The second fixture user, and the two namespaces.** The cluster is no longer one namespace's: the
 * auth Secret's `users.json` block lists `alice` beside the admin, and `kube.json` carries two pods
 * in her own namespace, `cmux-u-alice`, so the cluster spans two. That second half is what keeps the
 * denial non-vacuous. `?namespace=` answering 403 proves nothing on a cluster whose other namespace
 * holds no machines — but the machines *alice cannot enumerate* are the four in `ade-sandbox`, and
 * test 1 proves they exist by listing them as the admin in the same breath. The assertion is about
 * the grant set, and the fixture guarantees there is something behind it.
 *
 * Worth stating plainly, because it otherwise reads like a bug: alice's own namespace holds no
 * machine the app can see. The informer factory is namespace-scoped (`informers.WithNamespace`), and
 * `internal/kube/cache.go` reads the pod lister through `Pods(cfg.Namespace)` — so the app's cache
 * only ever holds `ade-sandbox`'s pods, and `cmux-sandbox-0/1` are served by the fake but never
 * reach it. `?namespace=cmux-u-alice` therefore answers 200 with zero items while
 * `?namespace=ade-sandbox` answers 403: the parameter is scoped by the grant set on both sides, and
 * the *contents* differ because of which namespace the informer loaded. Tenancy and the lister's
 * scoping are two independent intersections, and the leg states both.
 *
 * **API-first, with one UI assertion.** Six of the seven tests drive endpoints; one opens
 * `/settings` and drives `NamespaceGrantPanel`. That grading is what keeps the file out of a serial
 * chain behind WP102: it grades the same three routes the panel posts to, so it is a leg of the
 * tenancy story that happens to carry this file's only `click()`, not a second take on the Settings
 * page. The panel's read (`me.namespaces` → `data-namespace` rows) is asserted by value on both
 * sides of a write, and the write itself is only asserted through what the store ends up holding —
 * the panel re-syncs its rows from the §9.2 route, so the DOM and the endpoint cannot drift apart
 * unnoticed.
 *
 * **The F64-class trap the brief names.** `me.namespaces` is asserted **by value**, never for
 * truthiness. `expect(me.namespaces).toBeTruthy()` passes against a server answering
 * `["ade-sandbox"]`, against one answering any other list, and against the right answer; it is the
 * assertion that fails to fail. Every `/api/v1/me` reading in this file goes through `toEqual` on
 * the exact list the fixture and `login.go`'s rule between them predict — and `lib/session.ts`'s
 * `MeBody.namespaces` is optional for the same reason the rest of the projection is: null is a real
 * answer, so a missing field must read as a failure here and never as an empty grant set.
 *
 * **The project.** `playwright.config.ts` gives this file `chromium-tenancy` rather than the bare
 * `chromium` project, for the one test that visits the issuer: the OIDC leg walks the real
 * authorization-code flow, and mid-flow the browser stops at the freeidp pages whose certificate the
 * Chromium profile does not trust. The same scoping argument `chromium-oidc` makes for 16 — the
 * setting belongs to the file that visits the issuer, not to every leg — and the same trace scope:
 * the walk posts the 0600 fixture password through `page.request`, so this file's trace is off for
 * exactly the reason F61 made 16's.
 *
 * **What this leg cannot check.** The grant set as a *cache*: M8 resolves grants per request and has
 * no invalidation to test. The concurrency two sessions scoping the same cluster would produce (one
 * worker, by the config's own decision). And the `sub`-versus-username key question F64 blocks on,
 * which needs a second freeidp fixture user whose `preferred_username` differs from its `sub` — both
 * mints are here, so the seeding *rule* is checked on both, but the key is exercised only where the
 * two keys agree.
 */

import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { expect, test, type Locator, type Page } from '@playwright/test';
import {
  adminNamespace,
  credentials,
  foreignMachineId,
  managerMachineIds,
  member,
  memberGrants,
  memberMachineIds,
  namespace as managerNamespace,
  sessionRole,
  userNamespace,
} from '../lib/fixtures';
import { apiBody, callApi, logInViaApi, open, type MeBody } from '../lib/session';
import { OIDC_BASE_URL, OIDC_ISSUER } from '../lib/topology';

// ——— the two local accounts, and the third the issuer mints ————————————————————————————

/** One account of the fixture's two local ones, in the shape `logInViaApi` takes. */
interface Account {
  username: string;
  password: string;
  role: string;
}

const ADMIN: Account = { username: credentials.username, password: credentials.password, role: sessionRole };
const MEMBER: Account = { username: member.username, password: member.password, role: member.role };

/** The freeidp fixture user 16-oidc-login walks with — its name is 16's, but the OIDC leg mints an
 *  account under it and the grant that account seeds is `cmux-u-` that name. */
const OIDC_USER = 'cmxweb-e2e';

/** Where 16 keeps the freeidp password: the 0600 file outside the repo, read here and never logged. */
const PASSWORD_FILE =
  process.env.E2E_OIDC_PASSWORD_FILE ?? `${homedir()}/.secrets-cmux-manager-web-e2e-freeidp-password`;

/** Parse the fixture password out of the 0600 file. Never echo the result. */
function freeidpPassword(): string {
  const line = readFileSync(PASSWORD_FILE, 'utf8')
    .split('\n')
    .map((l) => l.trim())
    .find((l) => l.startsWith('password='));
  if (line === undefined) throw new Error(`17-tenancy: no password= line in ${PASSWORD_FILE}`);
  return line.slice('password='.length).trim();
}

/** Does the issuer answer? The same `-k` liveness probe 16 uses — a trust check is not the question. */
function issuerAnswers(): boolean {
  try {
    const code = execFileSync(
      'curl',
      [
        '-sk',
        '--max-time',
        '5',
        '-o',
        '/dev/null',
        '-w',
        '%{http_code}',
        `${OIDC_ISSUER}/.well-known/openid-configuration`,
      ],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    ).trim();
    return /^[23]\d\d$/.test(code);
  } catch {
    return false;
  }
}

/** The two reasons the OIDC leg cannot run, in the order this file checks them. Empty: it can. */
const OIDC_SKIP_REASON = !existsSync(PASSWORD_FILE)
  ? `17-tenancy: ${PASSWORD_FILE} is absent — the freeidp fixture password file lives outside the repo (WP78)`
  : !issuerAnswers()
    ? `17-tenancy: ${OIDC_ISSUER}/.well-known/openid-configuration did not answer within 5s — the live issuer is not there`
    : '';

// ——— the wire shapes this leg reads ——————————————————————————————————————————————————————

/** §4.1's list projection, the fields tenancy touches. */
interface SessionSummary {
  id: string;
  namespace?: string;
}

interface SessionList {
  items: SessionSummary[];
  totalCount?: number;
}

/** §9.2's grant row — the shape `GET …/namespaces` answers and the panel re-syncs from. */
interface NamespaceGrant {
  namespace: string;
  sub?: string;
  username?: string;
  grantedAt?: string;
}

interface NamespaceList {
  namespaces?: NamespaceGrant[];
  totalCount?: number;
}

/** §9.1's user row as `GET /api/v1/users` answers it. Its `id` is the table's own key — the one the
 *  §9.2 routes resolve — and the fixture is what knows it, so every leg addresses the write through
 *  it rather than through the subject's claim. */
interface UserRow {
  id: string;
  username: string;
  role: string;
  namespaces?: string[];
}

interface UserList {
  users: UserRow[];
}

/** The error envelope §2.2 gives every failing call. This file expects failures — 403 on the
 *  parameter, 404 on the id, 403 on the admin-only table — so the reads below are typed as their
 *  success shape *and* the envelope, which is how the code gets asserted instead of merely present. */
interface ErrorBody {
  error?: { code?: string; message?: string };
}
type Failure<T> = T & ErrorBody;

// ——— the helpers the legs share —————————————————————————————————————————————————————————

/** Log in as one of the two local accounts. Every leg starts here: the cookie names the tenancy set. */
async function logInAs(page: Page, who: Account): Promise<void> {
  await logInViaApi(page, who.password, who.username);
}

/** The user table, read as the admin — the one route that answers both accounts' ids. */
async function userRows(page: Page): Promise<UserRow[]> {
  const body = await apiBody<UserList>(page, '/api/v1/users');
  return body.users ?? [];
}

/** One account's row out of the table — the id its grants are addressed by. */
async function userRow(page: Page, username: string): Promise<UserRow> {
  const found = (await userRows(page)).find((u) => u.username === username);
  if (!found) throw new Error(`17-tenancy: GET /api/v1/users holds no row for ${username}`);
  return found;
}

/** `GET /api/v1/sessions` as the current subject, ids only. */
async function sessionIds(page: Page, query = ''): Promise<string[]> {
  const list = await apiBody<SessionList>(page, `/api/v1/sessions${query}`);
  return list.items.map((i) => i.id);
}

/** `GET /api/v1/users/{id}/namespaces` — the grant set projected row by row. */
async function grantNames(page: Page, id: string): Promise<string[]> {
  const body = await apiBody<NamespaceList>(page, `/api/v1/users/${encodeURIComponent(id)}/namespaces`);
  return (body.namespaces ?? []).map((g) => g.namespace);
}

/**
 * The grant rows the panel renders — the `data-namespace` attribute of each, in DOM order. The panel
 * renders `sessionStore.me.namespaces`, which is `GET /api/v1/me`'s field mirrored through
 * `setMyNamespaces`, so the list it shows and the endpoint's answer are one fact read twice.
 */
async function panelGrants(page: Page): Promise<(string | null)[]> {
  return page.locator('.grant-row').evaluateAll((rows) => rows.map((r) => r.getAttribute('data-namespace')));
}

/** The panel's card, addressed the way every other leg addresses a card on this app. */
function grantPanel(page: Page): Locator {
  return page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Namespaces$/ }) });
}

/**
 * The authorization-code walk, condensed from 16-oidc-login's: the app's own `/login`, the issuer's
 * form read from the DOM, the sign-in through `page.request` (the click path dies under Chromium's
 * deferred form-action check — that file's header carries the diagnosis), and the app's own
 * `/login/callback` committed as the document exactly once. This leg wants the session, not the
 * landing page.
 */
async function signInThroughIssuer(page: Page): Promise<void> {
  await page.goto(`${OIDC_BASE_URL}/login`);
  await expect(page.locator('input[name="username"]'), "the issuer's sign-in form rendered").toBeVisible();
  const csrfToken = await page.locator('input[name="csrf_token"]').inputValue();
  const authRequest = await page.locator('input[name="auth_request"]').inputValue();
  const signin = await page.request.post(`${OIDC_ISSUER}/signin`, {
    form: { csrf_token: csrfToken, auth_request: authRequest, username: OIDC_USER, password: freeidpPassword() },
    maxRedirects: 0,
  });
  expect(signin.status(), 'the issuer accepts the sign-in').toBe(303);
  const authorize = await page.request.fetch(new URL(signin.headers()['location'] ?? '', OIDC_ISSUER).href, {
    maxRedirects: 0,
  });
  expect(authorize.status(), 'the post-sign-in /authorize answers the code').toBe(302);
  const callback = new URL(authorize.headers()['location'] ?? '', OIDC_ISSUER);
  await page.goto(`${OIDC_BASE_URL}/login/callback${callback.search}`);
  expect(new URL(page.url()).origin, 'the landing is the app under test, not the issuer').toBe(OIDC_BASE_URL);
}

// ——— the journey —————————————————————————————————————————————————————————————————————————

test.describe('17-tenancy', () => {
  test('the member\'s session list is the intersection of the cluster with her grant set', async ({ page }) => {
    await logInAs(page, MEMBER);

    // She holds exactly one namespace, and it is not the one the informer loaded — so her list is
    // the intersection of everything with {cmux-u-alice}, which is nothing at all.
    expect(await sessionIds(page), "the member's own namespace holds no machine the app can see").toEqual([]);
    const list = await apiBody<SessionList>(page, '/api/v1/sessions');
    expect(list.totalCount, "the list's own count agrees with its items").toBe(0);

    // The control, in the same test: the admin is never scoped, so the same read answers the whole
    // cluster. This is the line that makes the emptiness above a *denial* — the machines exist, and
    // alice is not one of the subjects who may enumerate them.
    await logInAs(page, ADMIN);
    expect(await sessionIds(page), "the admin's list is the whole cluster").toEqual(managerMachineIds);
  });

  test('?namespace= answers for a namespace she holds and 403s for one she does not', async ({ page }) => {
    await logInAs(page, MEMBER);

    // A namespace inside her set: 200. The grant set is what the parameter is checked against, and it
    // passes — the *contents* are the lister's answer, and her own namespace is the one the
    // namespace-scoped informer never loaded, so the list is empty and `memberMachineIds` is what
    // the fixture says is out there. Two intersections, as the header argues.
    const own = await callApi<SessionList>(page.request, `/api/v1/sessions?namespace=${memberGrants[0]}`);
    expect(own.status, '`?namespace=<held>` is accepted').toBe(200);
    expect(
      own.body.items.map((i) => i.id),
      'a namespace she holds answers — with what the informer loaded from it',
    ).toEqual([]);

    // The manager's namespace: a real one, holding the machines the first test just listed as the
    // admin — and the one her grant set does not name. §9.2's parameter ruling: 403, and the list is
    // the only surface allowed to say so.
    const foreign = await callApi<Failure<SessionList>>(page.request, `/api/v1/sessions?namespace=${managerNamespace}`);
    expect(foreign.status, '`?namespace=<not held>` is refused').toBe(403);
    expect(foreign.body.error?.code, 'the envelope names the refusal').toBe('forbidden');
    expect(foreign.body.error?.message ?? '', 'and it was measured against a grant set').toContain(
      "outside the caller's grant set",
    );

    // The other half of the ruling: an *empty* parameter is not a namespace at all, so it is not
    // checked against the set — the unscoped list answers.
    const bare = await callApi<Failure<SessionList>>(page.request, '/api/v1/sessions?namespace=');
    expect(bare.status, 'an empty ?namespace= is the unscoped list, not a denial').toBe(200);
  });

  test('a machine she holds no grant for is 404 by id — and the admin reads it 200', async ({ page }) => {
    await logInAs(page, MEMBER);

    // The by-id half of the scoping ruling: 404, not 403. A denial on a {id} route would confirm the
    // machine exists and leak which namespaces hold sessions.
    const foreign = await callApi<Failure<SessionSummary>>(page.request, `/api/v1/sessions/${foreignMachineId}`);
    expect(foreign.status, 'a foreign machine by id').toBe(404);
    expect(foreign.body.error?.code, "the envelope is the {id} spine's own 404").toBe('not_found');
    expect(foreign.body.error?.message ?? '').toContain(foreignMachineId);

    // The second flavour, and the reason the 404 above cannot be read as an oracle: a machine that
    // lives *in her namespace* in the fixture and never reaches the informer's cache answers the same
    // "no such session" — the denial and the absence are indistinguishable by design.
    const herOwn = await callApi<Failure<SessionSummary>>(page.request, `/api/v1/sessions/${memberMachineIds[0]}`);
    expect(herOwn.status, 'a machine in her own namespace, never loaded by the informer').toBe(404);

    // The control again: the same id answers for the subject who is never scoped.
    await logInAs(page, ADMIN);
    const asAdmin = await apiBody<SessionSummary>(page, `/api/v1/sessions/${foreignMachineId}`);
    expect(asAdmin.id, 'the admin reads the machine the member cannot').toBe(foreignMachineId);
  });

  test('/api/v1/me answers the grant set by value, and the member may not read the table', async ({ page }) => {
    await logInAs(page, ADMIN);
    const alice = await userRow(page, MEMBER.username);

    await logInAs(page, MEMBER);

    // The subject's own read, and the F64-class assertion: **contents**, not presence. A server
    // answering ["ade-sandbox"], or any other wrong list, fails here — which is the whole point of
    // comparing the list instead of asking whether it is there.
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    expect(me.username, 'the subject is the member').toBe(MEMBER.username);
    expect(me.role, 'and holds the role the auth Secret gave her').toBe(MEMBER.role);
    expect(me.namespaces, "GET /api/v1/me's namespaces, by value").toEqual(memberGrants);

    // §9.2 is admin-only, so the member reads her own grant set one way only: through /me. Addressed
    // by the table's own id, so the 403 below is the *gate* answering and not an id that happens
    // not to resolve.
    const table = await callApi<Failure<NamespaceList>>(page.request, `/api/v1/users/${encodeURIComponent(alice.id)}/namespaces`);
    expect(table.status, 'the member cannot read the grant table').toBe(403);
    expect(table.body.error?.code).toBe('forbidden');

    // The same read as the admin, and the two projections answer the same fact: the grant set, row by
    // row here and bare on /me there.
    await logInAs(page, ADMIN);
    expect(await grantNames(page, alice.id), 'the table answers the same set, row by row').toEqual(memberGrants);
  });

  test('a grant and its revocation take effect on the member\'s next request', async ({ page }) => {
    await logInAs(page, ADMIN);
    const alice = await userRow(page, MEMBER.username);
    expect(alice.namespaces ?? [], 'the premise: her seeded set only').toEqual(memberGrants);

    // §9.2's write route — the one the panel posts to. confirmRequired is false on this family, so
    // there is no plan round trip and the answer is the grant as the store holds it.
    const granted = await callApi<NamespaceGrant>(
      page.request,
      `/api/v1/users/${encodeURIComponent(alice.id)}/namespaces`,
      {
        method: 'POST',
        data: { namespace: managerNamespace, message: "WP103: the manager's namespace, so the tenancy leg has machines to scope" },
      },
    );
    expect(granted.status, 'the grant answers the grant').toBe(200);
    expect(granted.body, 'the stored row quotes the namespace, the account and its sub').toMatchObject({
      namespace: managerNamespace,
      username: MEMBER.username,
      sub: MEMBER.username,
    });
    expect(granted.body.grantedAt ?? '', 'a fresh grant is stamped').toBeTruthy();

    // Grants resolve per request — no cache, no invalidation. Her next request already sees it.
    await logInAs(page, MEMBER);
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    expect(me.namespaces, 'the grant set grew').toEqual([...memberGrants, managerNamespace].sort());
    expect(await sessionIds(page), 'and her list is now the whole cluster').toEqual(managerMachineIds);
    expect(await sessionIds(page, `?namespace=${managerNamespace}`), 'the parameter she just earned').toEqual(
      managerMachineIds,
    );
    expect(
      (await apiBody<SessionSummary>(page, `/api/v1/sessions/${foreignMachineId}`)).id,
      'the machine that was 404 a moment ago',
    ).toBe(foreignMachineId);

    // The revocation, the mirror: 204 and no body (§1.1), then the same three reads collapse back.
    await logInAs(page, ADMIN);
    const revoked = await callApi<null>(
      page.request,
      `/api/v1/users/${encodeURIComponent(alice.id)}/namespaces/${managerNamespace}`,
      { method: 'DELETE' },
    );
    expect(revoked.status, 'DELETE answers 204 with no body').toBe(204);

    await logInAs(page, MEMBER);
    const after = await apiBody<MeBody>(page, '/api/v1/me');
    expect(after.namespaces, 'the revocation is dead when it is revoked (C3: no cache)').toEqual(memberGrants);
    expect(await sessionIds(page), 'her list collapses').toEqual([]);
    expect(
      (await callApi<SessionSummary>(page.request, `/api/v1/sessions/${foreignMachineId}`)).status,
      'and the by-id denial is back',
    ).toBe(404);
  });

  test('the panel grants and revokes through the same routes', async ({ page }) => {
    await open(page, '/settings');

    const panel = grantPanel(page);
    await expect(panel.locator('.card-head h3')).toHaveText('Namespaces');

    // The rows before any write: the admin's own seeded grant and nothing else. By value, for the
    // same reason the /me read is — a panel rendering an empty shell over a missing fetch must fail
    // here rather than pass on a mount alone.
    expect(await panelGrants(page), 'the panel renders me.namespaces by value').toEqual([adminNamespace]);
    await expect(panel.locator('.grant-row span')).toHaveText([adminNamespace]);

    // The add leg: the button waits for a draft, the draft types the manager's namespace, and the
    // write is one POST under one idempotency key followed by a re-sync of the row set.
    const draft = panel.locator('#grant-new-namespace');
    const grantButton = panel.getByRole('button', { name: 'Grant namespace' });
    await expect(grantButton, 'the grant button waits for a draft').toBeDisabled();
    await draft.fill(managerNamespace);
    await expect(grantButton, 'a draft lifts the gate').toBeEnabled();
    await grantButton.click();

    // The re-sync is the route's own answer, so the row set becomes the store's and not the draft's:
    // the store's list is sorted by namespace, and the granted one sorts first.
    const afterGrant = [adminNamespace, managerNamespace].sort();
    await expect
      .poll(async () => (await panelGrants(page)).join(','), "the panel resyncs to the store's rows")
      .toBe(afterGrant.join(','));
    expect(await panelGrants(page), 'the rows, by value').toEqual(afterGrant);
    await expect(draft, 'and the draft clears so the next grant starts clean').toHaveValue('');

    // The write landed in the table too: the panel writes §9.2's route, so the table is the second
    // reader of the same fact.
    const admin = (await userRows(page)).find((u) => u.username === ADMIN.username);
    expect(admin?.namespaces ?? [], 'GET /api/v1/users agrees with the panel').toEqual(afterGrant);

    // The destructive leg. A reload re-reads /api/v1/me, so the confirm block is opened against the
    // store the write just left behind rather than the one the page mounted with.
    await page.reload();
    const grantedRow = page.locator('.grant-row', { hasText: managerNamespace });
    await expect(grantedRow, 'the granted row renders').toBeVisible();
    await grantedRow.getByRole('button', { name: 'Remove' }).click();

    const confirmInput = panel.locator('.grant-confirm input');
    const revokeButton = panel.locator('.grant-confirm').getByRole('button', { name: `Revoke ${managerNamespace}` });
    await expect(revokeButton, 'the revoke waits for the exact word').toBeDisabled();
    await confirmInput.fill(managerNamespace.slice(0, 3));
    await expect(revokeButton, 'a partial word does not enable it').toBeDisabled();
    await confirmInput.fill(managerNamespace);
    await expect(revokeButton, 'the exact word does').toBeEnabled();
    await revokeButton.click();

    await expect
      .poll(async () => (await panelGrants(page)).join(','), "the row collapses to the server's rows")
      .toBe(adminNamespace);
    expect(await panelGrants(page), 'the panel is back to the seeded set').toEqual([adminNamespace]);
    await expect(page.locator('.grant-confirm'), 'and the confirm block unmounts').toHaveCount(0);

    // And the table reads the set back one last time: the revoke is the same DELETE the API leg uses.
    const afterRevoke = await userRows(page);
    expect(
      afterRevoke.find((u) => u.username === ADMIN.username)?.namespaces ?? [],
      'the table agrees again',
    ).toEqual([adminNamespace]);
  });

  test('the OIDC mint seeds the same grant the local one does', async ({ page }) => {
    test.skip(OIDC_SKIP_REASON !== '', OIDC_SKIP_REASON);

    await signInThroughIssuer(page);

    // The OIDC callback is the other mint, and seedUser runs on it too — so an account that never
    // passes through the deployment's local-config loop still enters the table with its own
    // namespace. Asserted by value, on the profile whose users come from the issuer.
    const me = await apiBody<MeBody>(page, `${OIDC_BASE_URL}/api/v1/me`);
    expect(me.source, 'the session source').toBe('oidc');
    expect(me.username, 'the identity /api/v1/me reports').toBe(OIDC_USER);
    expect(me.namespaces, "the OIDC subject's grant set, by value").toEqual([userNamespace(OIDC_USER)]);
  });
});