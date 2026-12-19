/**
 * 02-overview — the landing page, and the bug class this layer exists for.
 *
 * A page that renders fine but shows the wrong number is invisible to a component test that renders a
 * component against a fixture of its own choosing: the vitest Overview test feeds the component a list
 * it wrote and asserts the count it computed from that list. Here the number on screen comes from the
 * real Go handler answering a real request against e2e/fixtures/kube.json, and the expectation comes
 * from the same file through lib/fixtures.ts — so a projection that changes in Go (a pod counted
 * twice, a resource string formatted differently) fails a spec instead of shipping.
 *
 * The leg covers the four stat tiles, the sessions endpoint behind them, the empty "Needs attention"
 * inbox, and the fleet grid's cards. The one number it cannot verify honestly is "Needs input": the
 * app's attentionItems() wants state `needs`, which a pod-backed API never emits (gap G1).
 */

import { expect, test } from '@playwright/test';
import { attentionCount, machineIds, machines, overviewTileList, pods } from '../lib/fixtures';
import { apiBody, logIn, open } from '../lib/session';

/** GET /api/v1/sessions's list envelope (api.md §4.1). */
interface SessionsPage {
  items: { id: string }[];
  totalCount?: number;
  nextCursor?: string;
}

test.describe('02-overview', () => {
  test('the four stat tiles print the counts the fixtures imply', async ({ page }) => {
    await open(page, '/overview');
    await expect(page.locator('.page-head h1')).toHaveText('Overview');

    // One assertion per tile, in DOM order, straight from fixtures' derivation of the same pods:
    // label text, the string it prints as the value, and the class (tone-warning/tone-drift only
    // appear when their count is non-zero, so the class list is part of the expectation).
    const tiles = page.locator('.statgrid .stat');
    await expect(tiles).toHaveCount(overviewTileList.length);
    for (const [i, tile] of overviewTileList.entries()) {
      await expect(tiles.nth(i)).toHaveClass(tile.className);
      await expect(tiles.nth(i).locator('.label')).toHaveText(tile.label);
      await expect(tiles.nth(i).locator('.value')).toHaveText(tile.value);
    }
  });

  test('the endpoint behind the tiles lists exactly the fixture pods, in the order the app sorts them', async ({ page }) => {
    // page.request shares the page's cookie jar, and a fresh context has no session — an anonymous
    // GET /api/v1/sessions is a 401 envelope (gap G4), not the list. logIn puts the cookie there
    // through the endpoint, which is the only route reachable without one.
    await logIn(page);
    const list = await apiBody<SessionsPage>(page, '/api/v1/sessions');
    // The app sorts by id (Overview.tsx:29); machineIds is the fixture pod names sorted the same way.
    expect(list.items.map((i) => i.id)).toEqual(machineIds);
    expect(pods).toHaveLength(machines.length); // the fixture and the expectation set are one set
    if (list.totalCount !== undefined) expect(list.totalCount).toBe(pods.length);
  });

  test('the fleet grid renders one card per machine, each carrying its own projected data', async ({ page }) => {
    await open(page, '/overview');
    // Overview renders at most 12 cards (Overview.tsx:97) and the "View all" link only past that.
    const cards = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Fleet' }) }).locator('.grid article.mcard');
    await expect(cards).toHaveCount(Math.min(12, machines.length));
    await expect(cards.locator('.mcard-top a.name')).toHaveText(machines.slice(0, 12).map((m) => m.id));

    // Per-card content, from the fixtures: the runtime/node line and the two resource rows. Checking
    // the first card in full and every card's name is the balance this leg strikes — the detail page
    // (04) checks each machine exhaustively.
    const first = machines[0];
    const meta = cards.first().locator('.mcard-meta');
    await expect(meta.locator('.rt')).toHaveText(first.runtime);
    await expect(meta).toContainText(first.node);
    await expect(cards.first().locator('.mcard-res .row').first().locator('.v')).toHaveText(`${first.cpuCell} req`);
    await expect(cards.first().locator('.mcard-res .row').nth(1).locator('.v')).toHaveText(`${first.memCell} limit`);
    // MachineCard.tsx:61 prints the footer chip from parseQuantity, which agrees with the fixture's
    // humanQuantity rendering for every shape the fixtures use (`2` → "2 vCPU", `500m` → "500m vCPU").
    await expect(cards.first().locator('.mcard-foot .chip').first()).toHaveText(`${first.cpuCell} vCPU`);
  });

  test('the attention inbox is empty, and says so in the app\'s own words', async ({ page }) => {
    await open(page, '/overview');
    const inbox = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Needs attention' }) });
    await expect(inbox.locator('.empty h3')).toHaveText('Nothing is waiting on you');
    // G1: the tile counts 0 because no fixture pod can be in state `needs` — see lib/fixtures.ts:481.
    expect(attentionCount).toBe(0);
  });
});
