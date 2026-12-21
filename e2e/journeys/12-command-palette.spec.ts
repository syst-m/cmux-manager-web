/**
 * 12-command-palette — the shell's one interactable component.
 *
 * CommandPalette.tsx is the only component rendered by App.tsx rather than by a page: it hangs off the
 * `paletteStore` slice, opens on ⌘K/Ctrl+K, and offers two kinds of entry — every machine in
 * `machinesStore`, then every entry of the route table. Its vitest counterpart renders it against a
 * stubbed store and a stubbed `useNavigate`, so it can prove the JSX is well-formed and cannot prove
 * either half of the list is real: the stub supplies the routes, so a palette that offers a route the
 * router no longer serves passes every component test, and so does a palette whose ⌘K handler never
 * fires at all (App.tsx:71-81 binds that listener itself; a test that calls `setPaletteOpen(true)`
 * never exercises it).
 *
 * WP49 audited this leg against gap G11 and the shortcut question. All five things G11 asked of it
 * are here — open by shortcut, rendered over the shell, typed query, filtered list, selection that
 * navigates — with one gap the audit closed: the binding is `(ev.metaKey || ev.ctrlKey)`
 * (App.tsx:74) but the docs (design.md:295, ux.md:284) and the top bar's hint (App.tsx:229) name
 * only **⌘K**, and every chord this file sent was `Control+k` — the implementation's arm, not the
 * documented one. `openPalette` now sends the documented `Meta+k` everywhere, and the dismiss test
 * grades the `Control+k` arm separately, so the leg now tests the contract rather than whichever
 * arm happened to be wired.
 *
 * The first run after that edit lost one test — and the loss was the leg's own latent bug, not the
 * edit's: `open()` resolves when the document is up, not when the live socket has filled the
 * machines store, and a palette opened in that gap lists the pages alone. `openPalette` now waits
 * for the full count, and the barrier is documented where it lives.
 *
 * So this leg grades the palette against three sources that are not it:
 *
 *   - **the route table, transcribed below** — not imported from `web/src/routes.ts`. Importing it
 *     would make the expectation move with any edit to the file the palette reads, so the mutation
 *     this package exists to catch would be invisible by construction. Same reasoning as
 *     `lib/fixtures.ts` re-deriving the Go projections in TypeScript instead of asking the server.
 *   - **the sidebar** — App.tsx:181 renders the same `routes` array as `NavLink`s. A second render of
 *     the same table, and the one a user can see without opening anything. The palette's page half
 *     must match it exactly; if the palette drops or invents an entry the sidebar still shows the
 *     original, and the diff names the row.
 *   - **the router** — every path the palette offers is followed and the page it lands on is read
 *     back out of the DOM (`.page-head h1`, the breadcrumb, the URL). That is the "a route that no
 *     longer exists" claim, checked from the other end: the route must serve the page the palette
 *     names it after.
 *
 * The machine half is checked the way 08 checks its table — the fixture mirror and the live
 * `/api/v1/sessions` list must agree before either is compared with the DOM — because the palette
 * reads `machinesStore` and the promise in its own header is that it never shows a machine the table
 * has lost.
 */

import type { Locator, Page } from '@playwright/test';
import { expect, test } from '@playwright/test';
import { attentionCount, machineIds, machines } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';

/**
 * `web/src/routes.ts`'s `routes`, transcribed. Read it as a mirror with a citation, not as a second
 * copy to keep in sync by hand: if the palette and this list disagree, one of them is wrong and the
 * assertion says which.
 */
const ROUTES = [
  { path: '/overview', title: 'Overview', ico: '◎' },
  { path: '/machines', title: 'Machines', ico: '▣' },
  { path: '/attention', title: 'Attention', ico: '✦' },
  { path: '/config', title: 'Config & Keys', ico: '⚙' },
  { path: '/secrets', title: 'Secrets', ico: '⚿' },
  { path: '/audit', title: 'Audit', ico: '☰' },
  { path: '/settings', title: 'Settings', ico: '⚒' },
] as const;

/** One row as the palette renders it: glyph, label, hint. */
interface Item {
  ico: string;
  label: string;
  hint: string;
}

/**
 * The whole list, in the order the component builds it: `[...machines, ...pages]`
 * (CommandPalette.tsx:47). The machine entries take their glyph and hint from the component's own
 * literals — '▣' and `STATE_LABEL[uiState(m.state)]` — which for the hint is the fixture mirror's
 * `stateLabel`; the page entries take `r.ico` and the constant 'Go'.
 */
const EXPECTED: Item[] = [
  ...machines.map((m): Item => ({ ico: '▣', label: m.id, hint: m.stateLabel })),
  ...ROUTES.map((r): Item => ({ ico: r.ico, label: r.title, hint: 'Go' })),
];

const items = (page: Locator | Page): Locator => page.locator('.palette-item');

/**
 * Assert one row's three spans separately rather than its textContent. The row is three spans with no
 * separator between them, so a single string comparison would fail on the join as easily as on the
 * value; per span, the failure names the field that moved.
 */
async function expectItem(at: number, want: Item, page: Page): Promise<void> {
  const row = items(page).nth(at);
  const where = `palette row #${at} (${want.label})`;
  await expect(row.locator('.ico'), `${where}: glyph`).toHaveText(want.ico);
  await expect(row.locator('> span:nth-of-type(2)'), `${where}: label`).toHaveText(want.label);
  await expect(row.locator('.hint'), `${where}: hint`).toHaveText(want.hint);
}

/** The no-matches block. It carries the `palette-item` class, so it is an item like any other. */
const noMatches = (page: Page): Locator =>
  page.locator('.palette-item', { hasText: /^No matches/ });

/**
 * Open it with the keyboard.
 *
 * The chord is the one the docs name, not merely the one that happens to work. The binding is
 * `App.tsx:74` — `(ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === 'k'` — while the docs
 * (design.md:295, ux.md:284) and the top bar's own hint (`<kbd>⌘K</kbd>`, App.tsx:229) promise only
 * **⌘K**. This helper sends the Meta arm so every journey here exercises the documented shortcut;
 * the Ctrl arm — the one every earlier version of this leg pressed — is graded on its own in the
 * dismiss test below, rather than the suite quietly testing whichever arm was convenient.
 *
 * The focus assertion here is load-bearing rather than decorative. The palette's ⌘K handler, its
 * Escape handler and its `focus()` all live in effects, and the input cannot receive a keystroke
 * until the mount effect has run — so a key sent in the gap between the dialog mounting and that
 * effect flushing reaches a document with no listener on it. Every test below types or presses a key
 * after this helper, and the focus is the barrier that makes each one deterministic.
 *
 * The second barrier is the one the suite actually lost a run to. The machine half of the list
 * comes from the live socket's first snapshot, and `open()` resolves the moment the document is
 * up — it does not wait for the store to be filled. Open the palette in that gap and it offers the
 * pages alone, 7 rows and no fleet: the arrows then walk a list whose row 1 is *Machines*, not the
 * machine `EXPECTED` names, and Enter navigates to `/machines` where the assertion wants
 * `/machines/{id}`. Waiting for the full count before anything is graded makes every test below
 * grade the list only once the fleet has landed — the same discipline the header applies to the
 * mirror before the DOM, applied to time instead of source.
 */
async function openPalette(page: Page): Promise<void> {
  await page.keyboard.press('Meta+k');
  await expect(page.locator('.palette[role="dialog"]')).toBeVisible();
  await expect(page.locator('.palette input'), 'the open effect focuses the search box').toBeFocused();
  await expect(items(page), 'the fleet has landed before the list is graded').toHaveCount(EXPECTED.length);
}

test.describe('12-command-palette', () => {
  test('⌘K opens it, and the list it offers is the route table plus the fleet — nothing else', async ({ page }) => {
    await open(page, '/overview');

    // The route table's second render, read before the palette exists: the sidebar. Since WP55 the
    // Machines entry carries the attention badge *inside* the anchor, so its textContent is title +
    // count; the count rides on the same derived value 11's badge test grades it against.
    await expect(
      page.locator('aside.sidebar .nav a'),
      'the sidebar is the route table rendered by App.tsx — the palette must offer the same set',
    ).toHaveText(ROUTES.map((r) => `${r.ico}${r.title}${r.path === '/machines' ? attentionCount : ''}`));

    await openPalette(page);
    const dialog = page.locator('.palette[role="dialog"]');
    await expect(dialog).toHaveAttribute('aria-modal', 'true');
    await expect(dialog).toHaveAttribute('aria-label', 'Command palette');

    // The keyboard-only surface is the whole point of the component, so the input has the focus.
    const input = page.locator('.palette input');
    await expect(input).toBeFocused();
    await expect(input).toHaveAttribute('placeholder', 'Search machines and pages…');
    await expect(input, 'the open effect clears the query').toHaveValue('');

    await expect(items(page), 'the palette holds one row per machine plus one per route').toHaveCount(EXPECTED.length);
    for (const [i, want] of EXPECTED.entries()) await expectItem(i, want, page);

    // The fleet half, checked against the endpoint the store was filled from — the mirror and the
    // server must agree before either is worth comparing with the DOM.
    const live = await apiBody<{ items: { id: string }[] }>(page, '/api/v1/sessions');
    expect(
      live.items.map((m) => m.id).sort(),
      'the session list and the fixture mirror disagree — the palette cannot be graded until they do',
    ).toEqual(machineIds);
    expect(
      EXPECTED.slice(0, machines.length).map((i) => i.label),
      'the fixture mirror and the live session list disagree',
    ).toEqual(machineIds);
  });

  test('typing filters by substring, and "no query yet" is not the same state as "no matches"', async ({ page }) => {
    await open(page, '/secrets');
    await openPalette(page);
    const input = page.locator('.palette input');

    // The empty-search state: the entire list, and no no-matches block. They are different states in
    // the component (`q ? all.filter(…) : all`), and the difference is only observable through the box.
    await expect(items(page), 'an unfiltered palette shows every entry').toHaveCount(EXPECTED.length);
    await expect(noMatches(page), 'the no-matches block is not the empty-search state').toHaveCount(0);

    // A query that matches only from its second character. 'ux' is inside every `cmux-*` id and in
    // none of the page titles, so a filter that tested the *start* of the label returns the
    // no-matches block here — which is exactly what a vitest run against a two-item stub cannot see.
    const q = 'ux';
    const survivors = machines.filter((m) => m.id.toLowerCase().includes(q));
    expect(
      survivors.map((m) => m.id),
      'the filter test must distinguish substring from prefix — these ids contain the query but do not start with it',
    ).toEqual(['cmux-api-2', 'cmux-dev-0', 'cmux-web-1']);
    expect(
      ROUTES.filter((r) => r.title.toLowerCase().includes(q)).map((r) => r.title),
      'no page title contains the query, so every surviving row must be a machine',
    ).toEqual([]);

    await input.fill(q);
    await expect(items(page), `filtering on "${q}" leaves the machines that contain it`).toHaveCount(survivors.length);
    for (const [i, m] of survivors.entries()) {
      await expectItem(i, { ico: '▣', label: m.id, hint: m.stateLabel }, page);
    }
    await expect(noMatches(page)).toHaveCount(0);

    // The no-matches state, its own string and its own row.
    await input.fill('zzz');
    await expect(items(page), 'a query nothing contains leaves one row').toHaveCount(1);
    await expect(noMatches(page)).toHaveCount(1);
    await expect(noMatches(page).locator('.hint')).toHaveText('No matches — the machine may still be starting.');
    await expect(noMatches(page).locator('.ico'), 'the no-matches row carries no glyph or label span').toHaveCount(0);

    // Clearing the box restores the list rather than leaving the empty state up.
    await input.fill('');
    await expect(items(page)).toHaveCount(EXPECTED.length);
    await expect(noMatches(page)).toHaveCount(0);
  });

  test('the arrows move the selection and Enter navigates to the route it names', async ({ page }) => {
    await open(page, '/attention');
    await openPalette(page);
    const rows = items(page);

    await expect(rows.nth(0)).toHaveAttribute('aria-selected', 'true');
    await expect(rows.nth(1)).toHaveAttribute('aria-selected', 'false');

    await page.keyboard.press('ArrowDown');
    await expect(rows.nth(0), 'ArrowDown moves the selection off the first row').toHaveAttribute('aria-selected', 'false');
    await expect(rows.nth(1), 'ArrowDown selects the second row').toHaveAttribute('aria-selected', 'true');

    // ArrowUp clamps at zero (`Math.max(s - 1, 0)`); pressed twice it must not wrap to the bottom.
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('ArrowUp');
    await expect(rows.nth(0), 'ArrowUp clamps at the first row instead of wrapping').toHaveAttribute('aria-selected', 'true');

    await page.keyboard.press('ArrowDown');
    const target = EXPECTED[1];
    await page.keyboard.press('Enter');

    await expect(page.locator('.palette-scrim'), 'Enter navigates and the palette closes with it').toHaveCount(0);
    expect(new URL(page.url()).pathname, `Enter must land on the selected entry's target`).toBe(
      `/machines/${encodeURIComponent(target.label)}`,
    );
    await expect(page.locator('.page-head h1'), 'the machine page the palette named is the page it landed on').toHaveText(
      target.label,
    );
    // The crumbs on a machine page are two deep — Machines › cmux-dev-0 — so the link is the table's
    // own title and the `<b>` is the machine the palette navigated to.
    await expect(page.locator('.crumbs a')).toHaveText('Machines');
    await expect(page.locator('.crumbs b')).toHaveText(target.label);
  });

  test('Escape, the scrim and ⌘K again all close it — and reopening forgets the query', async ({ page }) => {
    await open(page, '/settings');
    const scrim = page.locator('.palette-scrim');
    const input = page.locator('.palette input');

    // Escape. The handler lives on the input, which is why the open effect's focus matters.
    await openPalette(page);
    await input.fill('Audit');
    await expect(items(page), 'a filter narrows the list before it is dismissed').not.toHaveCount(EXPECTED.length);
    await page.keyboard.press('Escape');
    await expect(scrim, 'Escape closes the palette').toHaveCount(0);

    // ⌘K reopens it, and the open effect has reset the query (CommandPalette.tsx:53 `setQuery('')`).
    await openPalette(page);
    await expect(input, 'a reopened palette starts empty, not where the last one left off').toHaveValue('');
    await expect(items(page)).toHaveCount(EXPECTED.length);

    // ⌘K again toggles it shut with no click anywhere — the binding is `setPaletteOpen(!open)`.
    await page.keyboard.press('Meta+k');
    await expect(scrim, '⌘K toggles the palette').toHaveCount(0);

    // The Ctrl arm of the same binding (App.tsx:74 `ev.metaKey || ev.ctrlKey`). The docs name only
    // ⌘K, so the other arm is graded here on its own: both directions, and the same focus barrier
    // as the helper above, so the key lands after the mount effect has registered its listener.
    await page.keyboard.press('Control+k');
    await expect(page.locator('.palette[role="dialog"]'), 'Ctrl+K opens the palette').toBeVisible();
    await expect(input, 'Ctrl+K passes the same open effect — the search box is focused').toBeFocused();
    await page.keyboard.press('Control+k');
    await expect(scrim, 'Ctrl+K toggles the palette shut too').toHaveCount(0);

    // The top bar's own trigger opens it without the keyboard, and the scrim closes it. The click
    // lands at the scrim's own top-left, which is above the sheet at any viewport: the scrim is a
    // fixed inset:0 grid with 14vh of padding above the panel.
    await page.locator('button.search').click();
    await expect(scrim).toBeVisible();
    await scrim.click({ position: { x: 6, y: 6 } });
    await expect(scrim, 'a click on the scrim closes the palette').toHaveCount(0);

    // A click inside the sheet must not: the panel stops propagation.
    await page.locator('button.search').click();
    await page.locator('.palette').click({ position: { x: 6, y: 6 } });
    await expect(scrim, 'a click inside the sheet is stopped by the panel, not passed to the scrim').toBeVisible();
  });

  test('every route the palette offers is a route the app actually serves', async ({ page }) => {
    // The other end of the same claim: instead of asking the palette what it offers, walk the route
    // table and make each path render the page it is named after. A route the router dropped fails
    // here even if the palette still offers it.
    for (const r of ROUTES) {
      await open(page, '/overview');
      await openPalette(page);
      await page.locator('.palette input').fill(r.title);
      // The filter is a substring test and no machine id contains a whole page title, so exactly one
      // row survives — and it must be the page entry, not a machine.
      await expect(items(page), `"${r.title}" matches exactly one entry`).toHaveCount(1);
      await expectItem(0, { ico: r.ico, label: r.title, hint: 'Go' }, page);

      await page.keyboard.press('Enter');
      await expect(page.locator('.palette-scrim'), `selecting ${r.title} closes the palette`).toHaveCount(0);
      expect(new URL(page.url()).pathname, `${r.title} navigates where the route table says`).toBe(r.path);
      await expect(page.locator('.crumbs b'), `${r.title}'s breadcrumb is the route title`).toHaveText(r.title);
      await expect(page.locator('.page-head h1'), `${r.path} renders the page the palette calls ${r.title}`).toHaveText(
        r.title,
      );
    }
  });
});