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
 * The leg covers the four stat tiles, the sessions endpoint behind them, the "Needs attention" inbox,
 * and the fleet grid's cards. The sentence read, until WP55: *"the empty 'Needs attention' inbox …
 * the one number it cannot verify honestly is 'Needs input': the app's attentionItems() wants state
 * `needs`, which a pod-backed API never emits (gap G1)."* True when written — the fixture cluster
 * was all phases, so the inbox only ever rendered its empty branch. WP55 closed G1's fixture half:
 * cmux-web-1 now carries the `cmux.io/NeedsInput` condition the Go's projection reads, so the inbox
 * renders one row, the "Needs input" tile reads `attentionCount`, and this leg's inbox test
 * asserts the row — the empty copy survives only as the absence the populated branch implies.
 */

import { expect, test } from '@playwright/test';
import { attentionCount, machineIds, machines, overviewTileList, pods, relTime } from '../lib/fixtures';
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

  test('the attention inbox names the machine the projection put in needs', async ({ page }) => {
    await open(page, '/overview');
    const inbox = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Needs attention' }) });
    // G1: the tile counts attentionCount because cmux-web-1 carries the cmux.io/NeedsInput condition
    // — see lib/fixtures.ts's stateOf mirror. WP55 added the condition, so the inbox renders
    // Overview.tsx:74-86's populated branch and the empty card ("Nothing is waiting on you") must be
    // gone; asserting its absence is what keeps a page rendering both from passing.
    await expect(inbox.locator('.empty h3')).toHaveCount(0);
    const waiting = machines.filter((m) => m.state === 'needs');
    expect(attentionCount).toBe(waiting.length);
    await expect(inbox.locator('.inbox-row')).toHaveCount(waiting.length);
    // Overview.tsx:75-85: the row's who/what/when cells, from the same projection the tile counts.
    for (const [i, m] of waiting.entries()) {
      await expect(inbox.locator('.inbox-row').nth(i).locator('.who')).toHaveText(m.id);
      await expect(inbox.locator('.inbox-row').nth(i).locator('.what')).toHaveText('agent needs input — waiting on you');
      await expect(inbox.locator('.inbox-row').nth(i).locator('.when')).toHaveText(relTime(m.startedAt));
    }
  });
});
