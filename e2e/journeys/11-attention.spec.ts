/**
 * 11-attention — the page the app is opened for, and the leg WP12 never wrote (gap G10).
 *
 * M8's own commit message is the bug class for this route: `routes.slice(0, 4)` put Config & Keys and
 * Secrets on the mobile tab bar and dropped Attention — the screen ux.md §2 names as the reason a
 * phone opens the app at all ("which agents are waiting on me"). A route can be correct in the router,
 * wrong in the navigation, and invisible to both test layers: the component test renders `Attention`
 * directly and never asks whether a user can reach it, and the e2e suite had no leg here to notice.
 *
 * What the leg covers:
 *
 *   - the head, whose hint number comes from the same derivation the sidebar badge uses (App.tsx:135
 *     passes `attentionItems(machines.items).length` to both), so the two numbers are checked against
 *     each other and against the endpoint, not against a typed literal;
 *   - the **populated** inbox. Through WP52 this leg rendered only the empty state: `needs` is not a
 *     pod phase, so no fixture pod could carry the condition the projection reads, and the
 *     `pending.length > 0` table at Attention.tsx:57-95 stayed a component-test-only surface. WP55
 *     closed G1's fixture half — `cmux-web-1` now carries `cmux.io/NeedsInput: True` — so the row
 *     rendering (the `What` copy, the `Open` link, the `Since` clock) is live markup here, and the
 *     empty branch survives as its inverse: the "Nothing needs you" card must be *gone*.
 *   - the sidebar badge, which with a non-empty inbox is no longer the absence it used to be:
 *     App.tsx:198 renders the `needs > 0` count on the Machines entry, so the badge's number must
 *     equal the head's.
 *   - the mobile tab bar, at the width ux.md §7 puts it in, because that is where the M8 bug lived.
 */

import { expect, test } from '@playwright/test';
import { attentionCount, machines, relTime } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';
import { MOBILE_VIEWPORT } from '../lib/screenshots';

/** GET /api/v1/sessions's list envelope, narrowed to the two fields the projection reads (api.md §4.1). */
interface SessionsPage {
  items: { id: string; state: string }[];
}

test.describe('11-attention', () => {
  test('the head prints the count the endpoint implies, and the inbox names the waiting machine', async ({ page }) => {
    await open(page, '/attention');
    await expect(page.locator('.page-head h1')).toHaveText('Attention');

    // Attention.tsx:41 — `${pending.length} waiting on you`. Derived, not typed: attentionCount is
    // fixtures' own count of pods whose projected state is `needs` (which, since WP55, means pods
    // carrying the cmux.io/NeedsInput condition), and the endpoint list is the same set the page
    // reads through machinesStore. If the projection ever changes, this assertion moves with it
    // instead of going red on a page that is now correct.
    await expect(page.locator('.page-head .hint')).toHaveText(`${attentionCount} waiting on you`);

    // The populated half of the page — the half G1 made unreachable and WP55 opened. The guard is the
    // count itself: attentionCount is 1 because cmux-web-1 carries the condition, and the rows below
    // must be exactly the fixture mirror's `needs` machines.
    const waiting = machines.filter((m) => m.state === 'needs');
    expect(attentionCount).toBe(waiting.length);

    // The empty-state copy is *this* page's, and it is not Overview's. Overview's inbox (which 02
    // asserts) says "Nothing is waiting on you"; Attention says "Nothing needs you". Two strings for
    // one concept is exactly the kind of drift a shared snapshot would have hidden. Since the inbox
    // is populated the correct DOM is *no such card* — a page rendering the empty card alongside the
    // table would still pass the row assertions, so the absence is the load-bearing half here.
    await expect(page.locator('.card .empty h3')).toHaveCount(0);

    // Attention.tsx:57-95's populated branch: the "Waiting on input" table, then the row's cells.
    // Every expectation is fixtures-derived — the id, the State dot's label (the STATE_LABEL mirror
    // of StatusDot.tsx), the `What` copy attentionItems hardcodes (state/app.ts:127), and the Since
    // clock through the same relTime mirror the page applies.
    const card = page.locator('.card', { has: page.locator('.card-head h3', { hasText: 'Waiting on input' }) });
    await expect(card.locator('tbody tr')).toHaveCount(waiting.length);

    const row = card.locator('tbody tr').first();
    await expect(row.locator('[data-k="Machine"]')).toHaveText(waiting[0].id);
    await expect(row.locator('[data-k="State"] .dot .txt')).toHaveText(waiting[0].stateLabel);
    await expect(row.locator('[data-k="What"]')).toHaveText('agent needs input — waiting on you');
    await expect(row.locator('[data-k="Since"]')).toHaveText(relTime(waiting[0].startedAt));
    // The Open link, the row's whole purpose: the deep link into the machine the inbox names.
    await expect(row.locator('a', { hasText: 'Open' })).toHaveAttribute('href', `/machines/${encodeURIComponent(waiting[0].id)}`);
  });

  test('the session list carries exactly the states the mirror says it does', async ({ page }) => {
    await open(page, '/attention');
    const list = await apiBody<SessionsPage>(page, '/api/v1/sessions');

    // The server's own states against the fixture mirror's, element-wise — the assertion the whole
    // mirror rests on. Since WP55 the list spans three states: `running`, `failed`, and `needs`, the
    // last of them exactly the machines the populated inbox above renders. That equality is the fact
    // the inbox rests on: the page filters `state === 'needs'` (state/app.ts:124) out of this list.
    expect(list.items.map((i) => i.state)).toEqual(machines.map((m) => m.state));
    expect(new Set(list.items.map((i) => i.state))).toEqual(new Set(['running', 'failed', 'needs']));
    expect(list.items.filter((i) => i.state === 'needs')).toHaveLength(1);
  });

  test('the sidebar badge and the inbox agree, because they read one number', async ({ page }) => {
    await open(page, '/attention');
    // App.tsx:198 renders the badge on the Machines entry when `needs > 0`, and App.tsx:135 hands it
    // the same `attentionItems(...).length` this page's hint prints. Since WP55 the inbox is
    // non-empty, so the correct DOM is the badge *with* the number — one, the derived count. A badge
    // reading "0", or a hint and a badge that disagree, is the bug.
    const badge = page.locator('aside.sidebar .nav a[href="/machines"] .count');
    await expect(badge).toHaveCount(1);
    await expect(badge).toHaveText(String(attentionCount));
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
