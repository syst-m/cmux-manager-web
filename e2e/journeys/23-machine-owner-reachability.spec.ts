/**
 * 23-machine-owner-reachability — wp-users-rbac's machine-detail leg: the D8 owner
 * stamp (index rows 50–51) and the reachability derivation, each driven to a
 * consequence and read back through the route underneath.
 *
 * **Reachability is a derivation, and this leg grades the derivation.** The card
 * shows who can reach a machine and why; its inputs are the grant set and the
 * roles `GET /api/v1/users` answers, and its predicate is `sessionScope`'s: admins
 * unscoped, everyone else admitted iff their §9.2 grant set names the machine's
 * namespace. So the leg moves one input — an admin grants alice `ade-sandbox`, the
 * namespace the fixture machines live in — and the card's second row must appear,
 * naming alice and the grant that admits her. A card that rendered a hardcoded
 * list would pass a presence check and fail this.
 *
 * **The owner pair.** The fixture's StatefulSets carry no `cmux.io/owner` stamp —
 * the honest null — so the page shows `—` until the admin reassigns. The write
 * goes through the UI's TypeToConfirm-guarded form; the consequence is read twice:
 * the page after a reload, and `GET /api/v1/sessions/{id}/owner`, which answers
 * from the informer cache — the stamp had to reach the cluster, not just the
 * response body.
 *
 * **The member's machine page.** Alice, granted in, can read the machine (the
 * scope ruling admits her) but sees no reachability and no reassignment control:
 * the user list behind both is `x-role: admin` (§9.1), so neither read is issued
 * for her. 24 carries the API-side of the same ruling.
 *
 * State hygiene: the grant the leg adds is revoked in the same test that adds it;
 * the owner stamp stays — a stamp is additive metadata, and no later leg reads
 * `—` off this machine (the fake cluster is rebuilt per run regardless).
 */

import { expect, test, type Page } from '@playwright/test';
import { credentials, managerMachineIds, member, namespace } from '../lib/fixtures';
import { apiBody, callApi, open, type MeBody } from '../lib/session';

const machine = managerMachineIds[0] ?? 'cmux-dev-0';

interface OwnerBody {
  owner?: string | null;
}
/** The machine page's new section — below the grid, addressed by its heading. */
function accessCard(page: Page) {
  return page.locator('.card', { has: page.locator('.card-head h3', { hasText: /^Machine access$/ }) });
}

async function setGrant(page: Page, username: string, ns: string, grant: boolean): Promise<void> {
  const res = grant
    ? await callApi(page.request, `/api/v1/users/${username}/namespaces`, { method: 'POST', data: { namespace: ns } })
    : await callApi(page.request, `/api/v1/users/${username}/namespaces/${encodeURIComponent(ns)}`, { method: 'DELETE' });
  expect(res.status, `the ${grant ? 'grant' : 'revoke'} lands`).toBe(grant ? 200 : 204);
}

test.describe('23 — machine reachability and the owner stamp', () => {
  test('reachability derives from the grant set: grant a namespace, the row appears', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(machine)}`);

    const card = accessCard(page);
    await expect(card).toBeVisible();
    // The first row is always there: admins are unscoped, by sessionScope's own ruling.
    await expect(card.locator('[data-testid="reach-admins"]')).toContainText('every admin');
    // The machine's namespace is the fixture's managed one; no account holds it yet.
    await expect(card).toContainText(`No account's grant set names ${namespace}`);
    await expect(card.locator('[data-testid^="reach-"]:not([data-testid="reach-admins"])')).toHaveCount(0);

    // Move the input: grant the machine's namespace to alice, through the route.
    await setGrant(page, member.username, namespace, true);
    await page.reload();
    await expect(accessCard(page)).toBeVisible();

    // The derivation's consequence: alice's row, naming the grant that admits her.
    // The role column is deliberately not asserted here: 22 exercises the role
    // write on the same fixture account, and this leg grades the *grant*
    // derivation — pinning alice's role here would couple the two files.
    const row = accessCard(page).locator(`[data-testid="reach-${member.username}"]`);
    await expect(row).toBeVisible();
    await expect(row).toContainText(member.username);
    await expect(row).toContainText(`grant: ${namespace}`);
    await expect(row).toHaveAttribute('data-namespace', namespace);

    // Restore, so the suite's grant sets are the fixture's again.
    await setGrant(page, member.username, namespace, false);
    await page.reload();
    await expect(accessCard(page)).toContainText(`No account's grant set names ${namespace}`);
  });

  test('the owner stamp reads null until reassigned, and the reassignment reaches the cluster', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(machine)}`);

    // The fixture's sets carry no stamp — the honest null, not an error.
    await expect(accessCard(page).locator('[data-testid="machine-owner"]')).toContainText('—');

    // The form is guarded: the machine name must be typed before the write arms.
    await accessCard(page).getByRole('button', { name: 'change…' }).click();
    const reassign = accessCard(page).getByRole('button', { name: 'Reassign owner' });
    await accessCard(page).locator('#owner-new').fill(member.username);
    await expect(reassign).toBeDisabled();
    // The guard's own copy: reassignment moves the stamp, not the ruling — the
    // sentence the admin reads before the write arms.
    await expect(accessCard(page).locator('.owner-change')).toContainText(
      'Reassignment moves the stamp only — access is the grant set (§9.2), unchanged.',
    );
    await accessCard(page).locator('.owner-confirm input[placeholder="' + machine + '"]').fill(machine);
    await expect(reassign).toBeEnabled();
    await reassign.click();
    await expect(page.locator('.toast', { hasText: `Owner is now ${member.username}` })).toBeVisible();

    // Consequence one: the page re-reads the stamp from the route.
    await page.reload();
    await expect(accessCard(page).locator('[data-testid="machine-owner"]')).toContainText(member.username);
    // Consequence two: the cluster — the informer cache answers the new stamp, so
    // the patch reached the store behind the fake API server, not just the response.
    const owner = await apiBody<OwnerBody>(page, `/api/v1/sessions/${encodeURIComponent(machine)}/owner`);
    expect(owner.owner).toBe(member.username);
  });

  test('a member scoped in reads the machine but sees no reachability and no reassignment', async ({ page }) => {
    // Admin grants alice in, so her machine page loads — the scope ruling admits
    // her — and then the admin-only surface must still be absent for her.
    await open(page, `/machines/${encodeURIComponent(machine)}`, credentials.username);
    await setGrant(page, member.username, namespace, true);

    await page.context().clearCookies();
    await open(page, `/machines/${encodeURIComponent(machine)}`, member.username);
    // She can read the machine at all — the page renders, not the error panel.
    await expect(page.locator('h1')).toHaveText(machine);
    const card = accessCard(page);
    await expect(card).toBeVisible();
    // The owner stamp is a read (R): visible to her. The rest is not.
    await expect(card.locator('[data-testid="machine-owner"]')).toBeVisible();
    await expect(card.locator('[data-testid="reachability"]')).toHaveCount(0);
    await expect(card.getByRole('button', { name: 'change…' })).toHaveCount(0);
    const me = await apiBody<MeBody>(page, '/api/v1/me');
    expect(me.role).toBe(member.role);

    await open(page, `/machines/${encodeURIComponent(machine)}`, credentials.username);
    await setGrant(page, member.username, namespace, false);
  });
});