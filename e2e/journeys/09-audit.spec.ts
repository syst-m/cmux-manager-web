/**
 * 09-audit — the trail, the filters, and what an empty log looks like from the inside.
 *
 * GET /api/v1/audit is implemented (internal/api/audit.go:20) against the store's audit sink, and in
 * this harness the sink has no history: the binary serves the §1.4 envelope of an empty list —
 * `items` empty, `nextCursor` null. It is null and not absent because WP21 gave the five list
 * envelopes a `required` list (docs/api.md §1.4: "responses carry nextCursor (null when exhausted)
 * and totalCount"), the dto lost its `,omitempty`, and every other consumer of the shape —
 * dto/wire_test.go's golden, web/src/api/types.ts's `string | null` — pins null. This leg's
 * `toBeUndefined` was the one copy written against the pre-WP21 tree, and it was the sixth failure
 * of WP26's 32/6 run that no podRuntime fix could reach. The
 * page turns that into its empty state, and that is the state worth asserting: the component tests
 * render Audit with a hand-written list of entries, so the empty branch, the absent `Load older`
 * button, and the exact query string the filters produce are all things only a run against the real
 * server can check.
 *
 * So the leg asserts three things at once: the rendered empty state, the endpoint's body, and the
 * requests the filter inputs cause (Audit.tsx:39 refetches on every filter change with `limit: 50`).
 */

import { expect, test } from '@playwright/test';
import { credentials } from '../lib/fixtures';
import { apiBody, open } from '../lib/session';

interface AuditListBody {
  items?: {
    id?: string;
    action?: string;
    before?: Record<string, unknown>;
    after?: Record<string, unknown>;
  }[];
  totalCount?: number;
  nextCursor?: string | null;
}

/** The audit URL, so the query-string assertions can parse it the same way in both tests. */
const AUDIT_PATH = '/api/v1/audit';

test.describe('09-audit', () => {
  // The store is no longer empty by the time this runs, and that is the 2026-12-20 audit's F-07 fix
  // showing up in the UI: auditing is structural now, so the router writes an event for every write
  // row and each spec's own POST /api/v1/login/local lands in this trail. The test used to assert an
  // empty store, which was only true while login.local was one of the five handlers that audited
  // itself. The empty-state *rendering* — the glyph, the copy, the absent table — is pinned by the
  // second test below, which reaches it with a filter that matches nothing, so nothing is lost here.
  test('the page renders the trail the structural audit produces, and the API behind it', async ({ page }) => {
    await open(page, '/audit');
    await expect(page.locator('.page-head h1')).toHaveText('Audit');

    // The two filters, both by their accessible names and their placeholders — the only place the
    // strings exist is the JSX, so a rename fails here.
    await expect(page.getByLabel('Filter by actor')).toHaveAttribute('placeholder', 'Actor…');
    await expect(page.getByLabel('Filter by action')).toHaveAttribute('placeholder', 'Action…');

    // The endpoint: 200, and the §1.4 cursor rule asserted as a *rule* rather than as one page shape.
    // Pinning `nextCursor === null` outright is no longer possible: since F-07 audits every write
    // row, the store's size now depends on how many logins ran before this one (and, locally, on
    // whether Playwright reused a server a previous run left alive). So: the page never exceeds the
    // requested limit, and the cursor is null exactly when the page is exhausted — an offset string
    // otherwise, never an absent key.
    const body = await apiBody<AuditListBody>(page, AUDIT_PATH);
    const items = body.items ?? [];
    expect(items.length, 'audit page size within the requested limit').toBeLessThanOrEqual(50);
    if (items.length < 50) {
      expect(body.nextCursor, 'audit nextCursor (exhausted page)').toBeNull();
    } else {
      expect(body.nextCursor, 'audit nextCursor (offset of a full page)').toBe(String(items.length));
    }
    const actions = items.map((i) => i.action);
    expect(actions, 'audit trail carries the login that authenticated this page').toContain('login.local');

    // The page renders that body as a table with exactly one row per entry (Audit.tsx:89-96, and
    // EntryRow emits a second <tr> only when a row is expanded, which it is not at mount).
    await expect(page.locator('table.table')).toBeVisible();
    await expect(page.locator('table.table tbody tr')).toHaveCount(items.length);
    // `Load older` renders exactly when a cursor exists (Audit.tsx:98) — so this pins both halves of
    // the rule above against the DOM, not just against the body.
    await expect(page.getByRole('button', { name: 'Load older' })).toHaveCount(body.nextCursor ? 1 : 0);
  });

  test('each filter change refires the query with the parameters the client documents', async ({ page }) => {
    // Every audit response the page produces, recorded from the moment the context exists. Recording
    // beats page.waitForResponse here: the request the mount fires is still in flight when the first
    // fill happens, so a waitForResponse can resolve with *that* one and read an empty query string.
    const seen: { url: string; status: number }[] = [];
    page.on('response', (res) => {
      if (new URL(res.url()).pathname === AUDIT_PATH) seen.push({ url: res.url(), status: res.status() });
    });

    /** How many recorded requests carry every parameter in `params` ({} matches all of them). */
    const countMatching = (params: Record<string, string>) =>
      seen.filter((r) => Object.entries(params).every(([k, v]) => new URL(r.url).searchParams.get(k) === v)).length;

    /** Asserts the page issued exactly `expected` requests with that query string, all of them 200. */
    async function expectQuery(params: Record<string, string>, expected: number): Promise<void> {
      await expect.poll(() => countMatching(params), { timeout: 10_000 }).toBe(expected);
      for (const r of seen.filter((r) => Object.entries(params).every(([k, v]) => new URL(r.url).searchParams.get(k) === v))) {
        expect(r.status, `GET ${r.url}`).toBe(200);
      }
    }

    // Audit.tsx:39 sends `limit: 50` and, on a reset, no cursor — and client.ts's buildUrl drops
    // undefined params entirely rather than sending `actor=`. Both halves are asserted per request.
    await open(page, '/audit');
    await expectQuery({}, 1);
    await expectQuery({ limit: '50' }, 1);

    const actor = page.getByLabel('Filter by actor');
    const action = page.getByLabel('Filter by action');

    await actor.fill(credentials.username);
    await expectQuery({ actor: credentials.username, limit: '50' }, 1);
    await expectQuery({}, 2);

    await action.fill('secret.reveal');
    await expectQuery({ actor: credentials.username, action: 'secret.reveal', limit: '50' }, 1);
    await expectQuery({}, 3);

    // Both filters set, the store still has nothing — and the same query asked directly returns the
    // same empty body, so the page is rendering the server's answer, not its own fallback.
    await expect(page.locator('.empty h3')).toHaveText('No audit entries match');
    const direct = await apiBody<AuditListBody>(
      page,
      `${AUDIT_PATH}?actor=${encodeURIComponent(credentials.username)}&action=secret.reveal&limit=50`,
    );
    expect(direct.items ?? []).toEqual([]);

    // Clearing one filter refires with the other still applied (the second request without
    // `secret.reveal`'s partner), which is what keeps the two inputs independent.
    await actor.fill('');
    await expectQuery({ action: 'secret.reveal', limit: '50' }, 2);
    await expectQuery({ actor: credentials.username, action: 'secret.reveal', limit: '50' }, 1);
    await expectQuery({}, 4);
  });

  // WP90: the audit drawer — the last vitest-only pair on the coverage matrix's first run. The
  // trail was complete; the sheet over the table had never been opened by any leg. EntryRow's
  // toggle is the row's half of the page-level `open` state, and the sheet is the drawer of
  // ux.md §5: same card-head as every page, body of `.diff` / `.ctx` lines.
  test('opening a row opens the audit drawer, and each close path closes it', async ({ page }) => {
    await open(page, '/audit');

    // The trail this harness always carries: every spec's own login lands in it. The page
    // renders the API's order verbatim (Audit.tsx never sorts), so items[0] is the first row.
    const body = await apiBody<AuditListBody>(page, AUDIT_PATH);
    const entry = (body.items ?? [])[0];
    expect(entry, 'the audit trail carries at least the login row').toBeTruthy();
    if (!entry) return; // unreachable when the truthiness check holds; keeps TS happy

    const rows = page.locator('table.table tbody tr');
    const toggle = page.locator('button[aria-label^="Audit detail for "]').first();
    await expect(rows).toHaveCount((body.items ?? []).length);
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');

    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');

    const drawer = page.locator('.drawer[role="dialog"]');
    await expect(drawer).toBeVisible();
    await expect(drawer.locator('.card-head h3')).toHaveText(`Audit · ${entry.action ?? 'entry'}`);

    // The sheet's body is EntryDetail: the ctx line leads with the entry's id, and any
    // before/after the entry carries renders as del/add lines (the login entry may
    // carry neither — the ctx line is the part that is always there).
    await expect(drawer.locator('.diff')).toBeVisible();
    await expect(drawer.locator('.diff .ctx').first()).toContainText('id');
    if (entry.before !== undefined) {
      await expect(drawer.locator('.del').first(), 'the entry\'s before-values render as deletions').toBeVisible();
    }
    if (entry.after !== undefined) {
      await expect(drawer.locator('.add').first(), 'the entry\'s after-values render as additions').toBeVisible();
    }

    // The sheet's three documented close paths — all three asserted, because F74's lesson is that
    // an unasserted close path is an untested one. The drawer's scrim is `.scrim` (z-index 40, one
    // below `.drawer`'s 41 — app.css:326/340). It used to be `.dialog-scrim` (z-index 50): the
    // class ConfirmDialog pairs with a panel it nests *inside* the scrim, and the drawer borrowed
    // the class without the nesting, so the scrim sat over the whole sheet — the ✕ took no clicks
    // and this leg closed the sheet through the scrim's corner "until the button starts taking
    // clicks" (F74, filed by WP90's 60-second timeout). ConfirmDialog's own scrim click
    // (13-confirm-dialog.spec.ts:188) is a different element under a different spec.
    //
    // Close 1: the ✕ button — the assertion F74's fix restores.
    await drawer.getByRole('button', { name: 'Close' }).click();
    await expect(drawer).toHaveCount(0);
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');

    // Close 2: the scrim. Click its corner — the sheet covers the drawer's half of the screen.
    await toggle.click();
    await expect(drawer).toHaveCount(1);
    await page.locator('.scrim').click({ position: { x: 8, y: 8 } });
    await expect(drawer).toHaveCount(0);
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');

    // Close 3: Escape (Drawer.tsx:26-31) — the keyboard-only path a z-index bug survives
    // unnoticed through, which is the kind of path F74 was.
    await toggle.click();
    await expect(drawer).toHaveCount(1);
    await page.keyboard.press('Escape');
    await expect(drawer).toHaveCount(0);
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  });
});
