/**
 * 11-attention — the page the app is opened for, and the leg WP12 never wrote (gap G10).
 *
 * M8's own commit message is the bug class for this route: `routes.slice(0, 4)` put Config & Keys and
 * Secrets on the mobile tab bar and dropped Attention — the screen ux.md §2 names as the reason a
 * phone opens the app at all ("which agents are waiting on me"). A route can be correct in the router,
 * wrong in the navigation, and invisible to both test layers: the component test renders `Attention`
 * directly and never asks whether a user can reach it, and the e2e suite had no leg here to notice.
 *
 * What the leg covers, and the one thing it cannot:
 *
 *   - the head, whose hint number comes from the same derivation the sidebar badge uses (App.tsx:135
 *     passes `attentionItems(machines.items).length` to both), so the two numbers are checked against
 *     each other and against the endpoint, not against a typed literal;
 *   - the **empty** branch. `attentionCount` is 0 against e2e/fixtures/kube.json — the state the
 *     projection looks for (`needs`) is not a pod phase, so no fixture pod can produce it (gap G1) —
 *     which means the `pending.length > 0` table at Attention.tsx:57-95 is unreachable here and the
 *     row rendering (the `What` copy, the `Open` link) stays a component-test-only surface. Saying so
 *     is the honest version of "the page is covered"; the alternative is a spec that screenshots an
 *     inbox it never actually renders.
 *   - the mobile tab bar, at the width ux.md §7 puts it in, because that is where the M8 bug lived.
 */

import { expect, test } from '@playwright/test';
import { attentionCount, machines } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';
import { MOBILE_VIEWPORT } from '../lib/screenshots';

/** GET /api/v1/sessions's list envelope, narrowed to the two fields the projection reads (api.md §4.1). */
interface SessionsPage {
  items: { id: string; state: string }[];
}

test.describe('11-attention', () => {
  test('the head prints the count the endpoint implies, and the empty inbox says so', async ({ page }) => {
    await open(page, '/attention');
    await expect(page.locator('.page-head h1')).toHaveText('Attention');

    // Attention.tsx:41 — `${pending.length} waiting on you`. Derived, not typed: attentionCount is
    // fixtures' own count of pods whose projected state is `needs`, and the endpoint list is the same
    // set the page reads through machinesStore. If the projection ever starts matching a phase, this
    // assertion moves with it instead of going red on a page that is now correct.
    await expect(page.locator('.page-head .hint')).toHaveText(`${attentionCount} waiting on you`);
    expect(attentionCount).toBe(0); // G1: `needs` is not a pod phase — see lib/fixtures.ts's note

    // The empty-state copy is *this* page's, and it is not Overview's. Overview's inbox (which 02
    // asserts) says "Nothing is waiting on you"; Attention says "Nothing needs you". Two strings for
    // one concept is exactly the kind of drift a shared snapshot would have hidden.
    await expect(page.locator('.card .empty h3')).toHaveText('Nothing needs you');
  });

  test('no machine in the session list is in a state that waits on a human', async ({ page }) => {
    await open(page, '/attention');
    const list = await apiBody<SessionsPage>(page, '/api/v1/sessions');

    // The server's own states, not the fixture file's: `needs` is what attentionItems filters on
    // (state/app.ts:124), and a pod-backed API projects phases — so the list this page renders from is
    // provably empty, which is the fact the empty state rests on.
    expect(list.items.map((i) => i.state)).toEqual(machines.map((m) => m.state));
    expect(new Set(list.items.map((i) => i.state))).toEqual(new Set(['running', 'failed']));
    expect(list.items.filter((i) => i.state === 'needs')).toHaveLength(0);
  });

  test('the sidebar badge and the inbox agree, because they read one number', async ({ page }) => {
    await open(page, '/attention');
    // App.tsx:198 renders the badge on the Machines entry only when `needs > 0`, and App.tsx:135 hands
    // it the same `attentionItems(...).length` this page's hint prints. So with an empty inbox the
    // correct DOM is *no badge at all* — a badge reading "0" would be the bug, not the absence.
    await expect(page.locator('aside.sidebar .nav a[href="/machines"] .count')).toHaveCount(0);
    // And the route the badge's page and this one share: the nav lists Attention as a destination,
    // which is the half of M8 the routes table fixed (the other half is the tab bar, next test). The
    // anchor's text is the glyph and the title (`✦Attention`), so the match is on the title.
    await expect(page.locator('aside.sidebar .nav a[href="/attention"]')).toHaveText(/✦\s*Attention/);
  });

  test('the mobile tab bar lists Attn, at a mobile width', async ({ page }) => {
    await open(page, '/attention');
    // ux.md §7's mobile tier (<768px) is where `.sidebar { display: none }` and `.tabbar { display:
    // grid }` swap over (app.css:387-392), so this is the only viewport at which the M8 fix is visible.
    // The viewport is set *after* open(): logIn() proves the session took by waiting on the sidebar,
    // and at 390px the sidebar is display:none — a viewport set first would fail the login check.
    await page.setViewportSize(MOBILE_VIEWPORT);
    const tabs = page.locator('nav.tabbar a');
    // The four (href, tab-label) pairs routes.ts's `tab` fields produce, in order. The set and the
    // order are the contract — the bug was `slice(0, 4)` picking the wrong four — so the loop asserts
    // every entry rather than only the Attention one.
    const expected = [
      { href: '/overview', tab: 'Over' },
      { href: '/machines', tab: 'Mach' },
      { href: '/attention', tab: 'Attn' },
      { href: '/settings', tab: 'You' },
    ];
    await expect(tabs).toHaveCount(expected.length);
    for (const [i, tab] of expected.entries()) {
      await expect(tabs.nth(i)).toHaveAttribute('href', tab.href);
      await expect(tabs.nth(i)).toHaveText(new RegExp(tab.tab));
    }
    // The current-route marker: NavLink marks the tab you are on, which is how a phone user sees that
    // the screen they opened is the one they asked for.
    await expect(tabs.nth(2)).toHaveAttribute('aria-current', 'page');
  });
});
