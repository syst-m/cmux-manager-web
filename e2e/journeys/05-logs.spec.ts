/**
 * 05-logs — the log page, and the state its scaffolded endpoints actually leave it in.
 *
 * The page has two data sources: GET /api/v1/sessions/{id}/containers to pick a container, then
 * GET …/logs for the tail and /ws/logs for live lines. Every one of them is the M2 scaffold
 * (internal/api/sessions.go:90, :126 and ws.go:40 → 501 not_implemented), and the interesting part is
 * what the *first* one causes: Logs.tsx:36 turns the failed containers call into an empty list, the
 * selected container stays empty, the tail effect at :38 returns before making its request, and the
 * page sits on its loading skeleton — no log table, no container picker, and no error panel either,
 * because the panel needs `err && !lines` (Logs.tsx:131) and `err` was never set.
 *
 * A component test cannot see this. Its stub answers /containers with two entries and /logs with a
 * fixture log, so it renders the populated branch and passes. The only way to catch "the page never
 * asks" is to run the page against the server that never answers — which is what this leg is for. The
 * leg also records the logs endpoint's contract directly, so the string the panel will show once
 * /containers works is on record (client.ts:76 puts the server's message in ApiError.message).
 */

import { expect, test } from '@playwright/test';
import { machines } from '../lib/fixtures';
import { callApi, open } from '../lib/session';

/** The first fixture pod — the same machine 04 opens first, so the legs line up. */
const target = machines[0];

test.describe('05-logs', () => {
  test('the header renders the machine, and the body is the skeleton the 501 containers list leaves behind', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(target.id)}/logs`);

    await expect(page.locator('.page-head h1')).toHaveText(target.id);
    await expect(page.locator('.page-head .hint')).toHaveText('logs');

    // The page's first move is GET /containers (Logs.tsx:26). It is the M2 scaffold, and the client's
    // catch turns that into an empty list — which is the state that decides everything else on screen.
    const containers = await callApi<{ error?: { code?: string; message?: string } }>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(target.id)}/containers`,
    );
    expect(containers.status).toBe(501);
    expect(containers.body.error?.code).toBe('not_implemented');

    // With no container selected, the tail effect bails out at Logs.tsx:38 (`if (!container) return`),
    // so the page never issues the logs request at all. That is why there is no error panel here: the
    // panel needs `err && !lines` (Logs.tsx:131) and `err` stays null — the page is stuck on its
    // loading skeleton, which is gap G3 in docs/testing/matrix.md and exactly what a stubbed render,
    // whose fake answers /containers with two entries, cannot show.
    await expect(page.locator('.error-panel[role="alert"]')).toHaveCount(0);
    await expect(page.locator('.logtable')).toHaveCount(0);
    await expect(page.getByLabel('Container')).toHaveCount(0);
    await expect(page.locator('.skel-rows[aria-busy="true"]')).toBeVisible();
    await expect(page.locator('.skel-rows .skel-row')).toHaveCount(14); // SkelRows n={14}, Logs.tsx:133

    // The endpoint the page never reached, read directly: 501 with the scaffold's message. Asserting it
    // here keeps the contract on record — the moment /containers works, this string is what the panel
    // will render (client.ts:76 puts the server's message in ApiError.message).
    const logs = await callApi<{ error?: { code?: string; message?: string } }>(
      page.request,
      `/api/v1/sessions/${encodeURIComponent(target.id)}/logs`,
    );
    expect(logs.status).toBe(501);
    expect(logs.body.error?.code).toBe('not_implemented');
    expect(logs.body.error?.message).toContain('handler not implemented');
  });

  test('the follow toggle flips its own state, which is the page\'s only client-side control', async ({ page }) => {
    await open(page, `/machines/${encodeURIComponent(target.id)}/logs`);
    const toggle = page.locator('.page-head button.btn[aria-pressed]');
    await expect(toggle).toHaveText('◉ Following');
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');

    await toggle.click();
    await expect(toggle).toHaveText('○ Paused');
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');

    await toggle.click();
    await expect(toggle).toHaveText('◉ Following');
  });
});
