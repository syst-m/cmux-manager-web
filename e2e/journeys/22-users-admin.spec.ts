/**
 * 22-users-admin — wp-users-rbac's e2e leg on the users admin surface: the three
 * writes an administrator owns (§9.2's role, M8's grants, §9.2's tokens), each
 * driven through the Administration section of Settings and then asserted by *consequence*, read back
 * through the routes a client actually hits.
 *
 * The grading rule this file follows (the grader in e2e/lib/coverage.py grades
 * behaviour now, and rightly so): every leg mutates, then observes the mutation
 * somewhere other than where it happened.
 *
 *   - the role write: the row's chip changes **and** `GET /api/v1/users` answers
 *     the new role — the write lands in the store, not in React state;
 *   - the grant: the panel's row appears **and** §9.2's list route names the
 *     namespace **and** the grantee's own next `/api/v1/me` carries it — grants
 *     resolve per request (M8), so the grantees's view is the consequence, not
 *     the admin's;
 *   - the token: the cleartext appears exactly once, the value *authenticates*
 *     (`GET /api/v1/me` under the bearer answers the owner), and after the
 *     revoke the same call answers 401 — §2.4's "fails bearer auth on its next
 *     request", observed.
 *
 * **State hygiene.** alice and carol are shared fixtures — 17-tenancy and
 * 20-terminal-readonly grade their roles and grant sets, and the suite runs
 * `workers: 1` in file order, but a leg that leaks a mutation would poison any
 * later re-run. Every test restores what it changed in its own body (role back to
 * the fixture's, grant revoked, token revoked), asserted by the same readback the
 * mutation used.
 *
 * **The project.** The `chromium` project (the local server, the local profile) —
 * nothing here visits the issuer, and no leg posts a password through a trace the
 * suite keeps: the logins go through `lib/session`'s helpers like every other
 * local leg's.
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, member, passwordFor } from '../lib/fixtures';
import { apiBody, callApi, logInViaApi, open, type MeBody } from '../lib/session';

/** The shapes the legs read — typed on both sides, because 22 asserts failures too. */
interface UserRow {
  id?: string;
  username?: string;
  role?: string;
  tokenCount?: number;
  namespaces?: string[] | null;
}
interface UserList {
  users?: UserRow[] | null;
  totalCount?: number;
}
interface ErrorBody {
  error?: { code?: string; message?: string };
}
type Failure<T> = T & ErrorBody;
interface NamespaceList {
  namespaces?: { namespace: string; sub: string; username: string }[] | null;
}
interface TokenList {
  tokens?: { id?: string; name?: string | null; role?: string }[] | null;
}
/** The accounts the auth Secret's users list seeds — the table's fixture truth. */
const ACCOUNTS = [credentials.username, member.username];

async function grantNames(page: Page, id: string): Promise<string[]> {
  const body = await apiBody<NamespaceList>(page, `/api/v1/users/${encodeURIComponent(id)}/namespaces`);
  return (body.namespaces ?? []).map((g) => g.namespace);
}

async function roleOf(page: Page, username: string): Promise<string | undefined> {
  const body = await apiBody<UserList>(page, '/api/v1/users');
  return (body.users ?? []).find((u) => u.username === username)?.role;
}

/**
 * The Administration section — UsersAdmin mounted in Settings for an admin (the
 * route table itself belongs to 10-settings' and 12-command-palette's pins, and
 * neither journey is this package's to edit). Everything below scopes to it, so
 * the visitor's own Namespaces panel — same heading, same component — cannot
 * collide with the managed account's.
 */
function adminSection(page: Page) {
  return page.locator('section.users-admin');
}

/** The accounts table's row for one account. */
function userRow(page: Page, username: string) {
  return adminSection(page).locator('tbody tr', { hasText: username });
}

test.describe('22 — the users admin surface drives the three §9.2 writes', () => {
  test('a role change lands in the row and in the store the list reads', async ({ page }) => {
    await open(page, '/settings');

    // The table is the fixture's accounts, and the row says what the store says.
    for (const name of ACCOUNTS) {
      await expect(userRow(page, name)).toBeVisible();
    }
    await expect(userRow(page, member.username).locator('.chip')).toHaveText(member.role);

    // Manage alice, pick read-only, confirm through the server-computed plan.
    await userRow(page, member.username).getByRole('button', { name: 'Manage' }).click();
    await page.getByLabel('Change role').selectOption('read-only');
    await page.getByRole('button', { name: 'Apply…' }).click();

    const dialog = page.locator('.dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog.locator('h2')).toHaveText(`Change ${member.username}'s role`);
    // The plan is the server's: the role write's before/after ride it (users.go's plan).
    await expect(dialog).toContainText('role');
    await dialog.locator('.dialog-actions .btn-primary').click();

    // The dialog closed on the write's answer.
    await expect(page.locator('.dialog')).toHaveCount(0);
    // Consequence one: the management view stays on the account (the page reloads
    // the row in place — leaving the view would be the wrong UX for a single
    // account's edits), and the Identity card's chip is the new role.
    await expect(
      adminSection(page).locator('.kv').filter({ hasText: /^role/ }).locator('.chip'),
    ).toHaveText('read-only');
    // Consequence two: the store — the route the table itself reads — agrees.
    expect(await roleOf(page, member.username)).toBe('read-only');

    // Restore, through the API this time: the write is one route, not one UI.
    const res = await callApi<Failure<UserRow>>(page.request, `/api/v1/users/${member.username}/role`, {
      method: 'PUT',
      data: { role: member.role, message: '22-users-admin restore' },
    });
    expect(res.status).toBe(200);
    expect(await roleOf(page, member.username)).toBe(member.role);
  });

  test("a grant appears in the panel, the list route, and the grantee's own next request", async ({ page }) => {
    const granted = 'ade-sandbox';
    await open(page, '/settings');
    await userRow(page, member.username).getByRole('button', { name: 'Manage' }).click();

    // ——— grant through the reused panel ———
    const panel = adminSection(page).locator('.card', { has: page.locator('.card-head h3', { hasText: /^Namespaces$/ }) });
    await expect(panel.locator('.grant-row', { hasText: granted })).toHaveCount(0);
    await panel.locator('#grant-new-namespace').fill(granted);
    await panel.getByRole('button', { name: 'Grant namespace' }).click();
    await expect(page.locator('.toast', { hasText: `Granted ${granted}` })).toBeVisible();

    // Consequence one: the panel's row — read back from §9.2's own route by the panel's resync.
    await expect(panel.locator(`.grant-row[data-namespace="${granted}"]`)).toBeVisible();
    // Consequence two: the list route names it.
    expect(await grantNames(page, member.username)).toContain(granted);
    // Consequence three — the one that matters: the grantee's *next request*. M8
    // resolves grants per request, so alice's own /me now carries the namespace.
    await logInViaApi(page, passwordFor(member.username), member.username);
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    expect(me.namespaces).toEqual(expect.arrayContaining([granted]));

    // ——— revoke, back as the admin ———
    await logInViaApi(page, credentials.password, credentials.username);
    await page.goto('/settings');
    await userRow(page, member.username).getByRole('button', { name: 'Manage' }).click();
    const row = panel.locator(`.grant-row[data-namespace="${granted}"]`);
    await expect(row).toBeVisible();
    await row.getByRole('button', { name: 'Remove' }).click();
    // The destructive write is TypeToConfirm-guarded: nothing fires until the word is typed.
    const confirmInput = panel.locator('.grant-confirm input');
    await expect(panel.getByRole('button', { name: `Revoke ${granted}` })).toBeDisabled();
    await confirmInput.fill(granted);
    await panel.getByRole('button', { name: `Revoke ${granted}` }).click();
    await expect(page.locator('.toast', { hasText: `Revoked ${granted}` })).toBeVisible();
    await expect(panel.locator(`.grant-row[data-namespace="${granted}"]`)).toHaveCount(0);
    expect(await grantNames(page, member.username)).not.toContain(granted);

    // And alice's next request is back to her seed set — the mirror of the grant leg.
    await logInViaApi(page, passwordFor(member.username), member.username);
    const after = await apiBody<MeBody>(page, '/api/v1/me');
    expect(after.namespaces).toEqual([`cmux-u-${member.username}`]);
  });

  test('an issued token authenticates as its owner, and the revoke ends that', async ({ page }) => {
    await open(page, '/settings');
    await userRow(page, member.username).getByRole('button', { name: 'Manage' }).click();

    const tokens = adminSection(page).locator('.card', { has: page.locator('.card-head h3', { hasText: /^API tokens$/ }) });
    await tokens.locator('#token-name').fill('e2e-22');
    await tokens.getByRole('button', { name: 'Issue token' }).click();

    // §2.4's one-shot: the value is on screen exactly once, with the warning.
    const reveal = tokens.locator('.token-reveal');
    await expect(reveal).toBeVisible();
    const cleartext = (await reveal.locator('code').innerText()).trim();
    expect(cleartext.startsWith('cmxweb_'), 'the value is a bearer credential').toBe(true);

    // Consequence one: the value authenticates — as its owner, not as the admin.
    let res = await page.request.fetch('/api/v1/me', { headers: { Authorization: `Bearer ${cleartext}` } });
    expect(res.status()).toBe(200);
    const authed = (await res.json()) as MeBody;
    expect(authed.username).toBe(member.username);

    // The token's id — the list route's, not the cleartext's (it is not in the body).
    const list = await apiBody<TokenList>(page, `/api/v1/users/${member.username}/tokens`);
    const row = (list.tokens ?? []).find((t) => t.name === 'e2e-22');
    expect(row?.id, 'the issued token is listed by the route').toBeTruthy();

    // Consequence two: the revoke — TypeToConfirm-guarded, then final.
    const rowBtn = tokens.locator('tbody tr', { hasText: row!.id! }).getByRole('button', { name: 'Revoke' });
    await rowBtn.click();
    await expect(tokens.getByRole('button', { name: `Revoke ${row!.id}` })).toBeDisabled();
    await tokens.locator('.grant-confirm input').fill(row!.id!);
    await tokens.getByRole('button', { name: `Revoke ${row!.id}` }).click();
    await expect(page.locator('.toast', { hasText: `Revoked ${row!.id}` })).toBeVisible();

    // The list route no longer holds it…
    const after = await apiBody<TokenList>(page, `/api/v1/users/${member.username}/tokens`);
    expect((after.tokens ?? []).map((t) => t.name)).not.toContain('e2e-22');
    // …and the value fails on its next request — §2.4, observed.
    res = await page.request.fetch('/api/v1/me', { headers: { Authorization: `Bearer ${cleartext}` } });
    expect(res.status()).toBe(401);
    const body = (await res.json()) as Failure<unknown>;
    expect(body.error?.code).toBeTruthy();
  });
});