/**
 * 24-users-negative — the negative half of wp-users-rbac, and the file that makes
 * the "does not leak" claims falsifiable.
 *
 * Two rulings, each asserted from both ends:
 *
 *   1. **`GET /api/v1/users` is admin** (§9.1's x-role). alice (member) and
 *      carol (read-only) both answer 403 with the §1.3 envelope, and Settings
 *      mounts no Administration section for them — no mount, no read, which is
 *      what keeps the 403 from ever being needed in the browser.
 *   2. **The reachability display does not leak a machine outside the caller's
 *      grant set.** The owner pair sits behind the by-id ruling (api.md §4.9):
 *      a scoped caller outside the machine's namespace gets **404** on the read —
 *      never 403, never a body that distinguishes "exists but not yours" from
 *      "no such machine" — because a 403 is the enumeration oracle §4.1 exists to
 *      close. The write answers 403, but for a different reason: the role floor
 *      (admin) fires before the path resolves, so the PUT cannot probe existence
 *      at all. And the flip: grant the namespace and the 404 becomes a 200 — the
 *      denial was the grant set, not the route.
 *
 * The UI half of ruling 2 is one leg: alice, outside the grant set, opens a
 * machine page she cannot scope into and gets the error panel — no Machine
 * access card, no owner row, nothing that names the machine's access.
 */

import { expect, test } from '@playwright/test';
import { credentials, managerMachineIds, member, namespace, passwordFor, readOnly, readOnlyRole } from '../lib/fixtures';
import { callApi, logInViaApi, open } from '../lib/session';

const machine = managerMachineIds[0] ?? 'cmux-dev-0';

interface ErrorBody {
  error?: { code?: string; message?: string };
  owner?: string | null;
}
interface UserList {
  users?: unknown[] | null;
}

test.describe('24 — the negatives: no list, no leak, no oracle', () => {
  test('a non-admin cannot see the user list — 403 from the route, the guard from the page', async ({ page }) => {
    for (const who of [
      { username: member.username, role: member.role },
      { username: readOnly.username, role: readOnlyRole },
    ]) {
      await logInViaApi(page, passwordFor(who.username), who.username);
      const res = await callApi<ErrorBody & UserList>(page.request, '/api/v1/users');
      expect(res.status, `${who.username} on the admin-only list`).toBe(403);
      expect(res.body.error?.code).toBeTruthy();
      expect(res.body.users, 'the body carries no rows').toBeUndefined();
    }

    // The page: alice's Settings mounts no Administration section at all — the
    // guard is the absence of the mount, so the admin-only read is never issued.
    await open(page, '/settings', member.username);
    await expect(page.locator('section.users-admin')).toHaveCount(0);
    await expect(page.locator('table.table')).toHaveCount(0);
  });

  test('the owner route is 404 outside the grant set — and 200 the moment the grant lands', async ({ page }) => {
    // Logged in as admin: grant, probe, revoke — the flip observed from one session.
    await open(page, `/machines/${encodeURIComponent(machine)}`, credentials.username);

    // alice, outside the set: the read is "no such session", never "not yours".
    await logInViaApi(page, passwordFor(member.username), member.username);
    let res = await callApi<ErrorBody>(page.request, `/api/v1/sessions/${encodeURIComponent(machine)}/owner`);
    expect(res.status, 'the read outside the grant set').toBe(404);
    expect(res.body.error?.code).toBe('not_found');
    // The write answers the role floor (403) *before* the scope ruling — which is
    // why the PUT is not an existence oracle either: every member, granted or not,
    // is turned away from the row itself.
    res = await callApi<ErrorBody>(page.request, `/api/v1/sessions/${encodeURIComponent(machine)}/owner`, {
      method: 'PUT',
      data: { owner: member.username },
    });
    expect(res.status, 'the write is admin-gated').toBe(403);

    // The machine page for alice: the error panel, and nothing that names access.
    await open(page, `/machines/${encodeURIComponent(machine)}`, member.username);
    await expect(page.locator('.error-panel')).toBeVisible();
    await expect(page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Machine access$/ }) })).toHaveCount(0);
    await expect(page.locator('[data-testid="reachability"]')).toHaveCount(0);

    // The flip: admin grants the namespace; alice's 404 becomes a 200 on her very
    // next request — grants resolve per request (M8), and the route reads the same
    // grant set sessionScope rules on.
    await logInViaApi(page, credentials.password, credentials.username);
    const grant = await callApi(page.request, `/api/v1/users/${member.username}/namespaces`, {
      method: 'POST',
      data: { namespace },
    });
    expect(grant.status).toBe(200);

    await logInViaApi(page, passwordFor(member.username), member.username);
    res = await callApi<{ owner?: string | null }>(page.request, `/api/v1/sessions/${encodeURIComponent(machine)}/owner`);
    expect(res.status, 'the read inside the grant set').toBe(200);
    expect(typeof res.body.owner === 'string' || res.body.owner === null).toBe(true);

    // Restore.
    await logInViaApi(page, credentials.password, credentials.username);
    const revoke = await callApi(page.request, `/api/v1/users/${member.username}/namespaces/${encodeURIComponent(namespace)}`, {
      method: 'DELETE',
    });
    expect(revoke.status).toBe(204);
  });

  test('a read-only caller is turned away from every write the surface owns', async ({ page }) => {
    await logInViaApi(page, passwordFor(readOnly.username), readOnly.username);
    const attempts: { method: string; path: string; data?: unknown }[] = [
      { method: 'PUT', path: `/api/v1/users/${member.username}/role`, data: { role: 'admin' } },
      { method: 'POST', path: `/api/v1/users/${member.username}/namespaces`, data: { namespace } },
      { method: 'DELETE', path: `/api/v1/users/${member.username}/namespaces/${encodeURIComponent(namespace)}` },
      { method: 'POST', path: `/api/v1/users/${member.username}/tokens`, data: { role: 'member', name: 'nope' } },
      {
        method: 'PUT',
        path: `/api/v1/sessions/${encodeURIComponent(machine)}/owner`,
        data: { owner: readOnly.username },
      },
    ];
    for (const a of attempts) {
      const res = await callApi<ErrorBody>(page.request, a.path, { method: a.method, data: a.data });
      expect(res.status, `${readOnly.username} ${a.method} ${a.path}`).toBe(403);
      expect(res.body.error?.code).toBeTruthy();
    }
    // And none of them wrote: the admin still sees the fixture's truth.
    await logInViaApi(page, credentials.password, credentials.username);
    const grants = await callApi<{ namespaces?: { namespace: string }[] | null }>(
      page.request,
      `/api/v1/users/${member.username}/namespaces`,
    );
    expect((grants.body.namespaces ?? []).map((g) => g.namespace)).not.toContain(namespace);
  });
});